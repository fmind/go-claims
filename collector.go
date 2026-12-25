package claims

import (
	"maps"
	"strings"
	"sync"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/sanitize"
)

type mutableStep struct {
	rawTitle string
	status   model.StepStatus
	children []*mutableStep
}

func (s *mutableStep) freeze(secrets map[string]struct{}, scrubber *sanitize.PathScrubber) *model.StepRecord {
	title := sanitize.SanitizeSingleLine(s.rawTitle, scrubber, sanitize.MaxStringLen, secrets)
	var children []model.StepRecord
	for _, ch := range s.children {
		if fc := ch.freeze(secrets, scrubber); fc != nil {
			children = append(children, *fc)
		}
	}
	if title == "" && len(children) == 0 {
		return nil
	}
	if title == "" {
		title = "(unnamed step)"
	}
	return &model.StepRecord{
		Children: children,
		Status:   s.status,
		Title:    title,
	}
}

type pendingRecord struct {
	kind   string // "text_str", "kw"
	rawKey string
	rawVal any
}

type collector struct {
	mu               sync.Mutex
	scrubber         *sanitize.PathScrubber
	topSteps         []*mutableStep
	stepStack        []*mutableStep
	stepCount        int
	stepsTruncated   bool
	records          []pendingRecord
	recordsTruncated bool
	recordedEvidence bool
	secrets          map[string]struct{}
	firstErr         string
	firstSkip        string
	errorCount       int
	failed           bool
	skipped          bool
}

func newCollector(scrubber *sanitize.PathScrubber, initialSecrets map[string]struct{}) *collector {
	secrets := make(map[string]struct{}, len(initialSecrets))
	maps.Copy(secrets, initialSecrets)
	return &collector{
		scrubber: scrubber,
		secrets:  secrets,
	}
}

func (col *collector) recordError(msg string) {
	col.mu.Lock()
	defer col.mu.Unlock()
	col.failed = true
	col.errorCount++
	trimmed := strings.TrimSpace(msg)
	if col.firstErr == "" && trimmed != "" {
		col.firstErr = trimmed
	}
}

func (col *collector) recordSkip(msg string) {
	col.mu.Lock()
	defer col.mu.Unlock()
	col.skipped = true
	trimmed := strings.TrimSpace(msg)
	if col.firstSkip == "" && trimmed != "" {
		col.firstSkip = trimmed
	}
}

func (col *collector) harvestText(text string) {
	col.mu.Lock()
	defer col.mu.Unlock()
	sanitize.HarvestSecrets(text, col.secrets, "", unwrapMaskedValue)
}

func (col *collector) harvestEntry(key string, value any) {
	col.mu.Lock()
	defer col.mu.Unlock()
	sanitize.HarvestSecrets(value, col.secrets, key, unwrapMaskedValue)
}

func (col *collector) redact(values ...any) bool {
	if len(values) == 0 {
		return false
	}
	col.mu.Lock()
	defer col.mu.Unlock()
	truncated := false
	for _, v := range values {
		if sanitize.RecordSecret(v, col.secrets, unwrapMaskedValue) {
			truncated = true
		}
	}
	return truncated
}

func (col *collector) hasEvidence() bool {
	col.mu.Lock()
	defer col.mu.Unlock()
	return col.recordedEvidence
}

func (col *collector) prepareStepTitleLocked(title string) string {
	col.recordedEvidence = true
	sanitize.HarvestSecrets(title, col.secrets, "", unwrapMaskedValue)
	scrubbed := sanitize.ScrubTextMultiline(sanitize.StripUnsafeUnicode(title, false), col.scrubber, col.secrets)
	return sanitize.ClipUTF8(strings.Join(strings.Fields(scrubbed), " "), sanitize.MaxRawCaptureLen)
}

func (col *collector) addNote(text string) {
	col.mu.Lock()
	defer col.mu.Unlock()
	col.recordedEvidence = true
	sanitize.HarvestSecrets(text, col.secrets, "", unwrapMaskedValue)
	if col.recordsTruncated {
		return
	}
	if len(col.records) >= sanitize.MaxRecordsPerCase {
		col.records = append(col.records, pendingRecord{kind: "text_str", rawVal: sanitize.TruncationMarker})
		col.recordsTruncated = true
		return
	}
	scrubbed := sanitize.ScrubTextMultiline(sanitize.StripUnsafeUnicode(text, false), col.scrubber, col.secrets)
	bounded := sanitize.ClipUTF8(strings.Join(strings.Fields(scrubbed), " "), sanitize.MaxRawCaptureLen)
	if bounded == "" {
		return
	}
	col.records = append(col.records, pendingRecord{kind: "text_str", rawVal: bounded})
}

func (col *collector) addRecord(key string, value any) error {
	col.mu.Lock()
	defer col.mu.Unlock()
	col.recordedEvidence = true
	if col.recordsTruncated {
		sanitize.HarvestSecrets(value, col.secrets, key, unwrapMaskedValue)
		return nil
	}
	if len(col.records) >= sanitize.MaxRecordsPerCase {
		sanitize.HarvestSecrets(value, col.secrets, key, unwrapMaskedValue)
		col.records = append(col.records, pendingRecord{kind: "text_str", rawVal: sanitize.TruncationMarker})
		col.recordsTruncated = true
		return nil
	}
	cleanKey, norm, ok, err := normalizeEntry(key, value, col.scrubber, col.secrets)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	col.records = append(col.records, pendingRecord{kind: "kw", rawKey: cleanKey, rawVal: norm})
	return nil
}

func (col *collector) freezeSteps() []model.StepRecord {
	col.mu.Lock()
	defer col.mu.Unlock()
	out := make([]model.StepRecord, 0, len(col.topSteps)+1)
	for _, s := range col.topSteps {
		if fs := s.freeze(col.secrets, col.scrubber); fs != nil {
			out = append(out, *fs)
		}
	}
	if col.stepsTruncated {
		out = append(out, model.StepRecord{Status: model.StepPassed, Title: sanitize.TruncationMarker})
	}
	return out
}

func (col *collector) freezeRecords() []model.RecordEntry {
	col.mu.Lock()
	defer col.mu.Unlock()
	out := make([]model.RecordEntry, 0, len(col.records))
	for _, r := range col.records {
		switch r.kind {
		case "text_str":
			s, _ := r.rawVal.(string)
			if clean := sanitize.SanitizeSingleLine(s, col.scrubber, sanitize.MaxStringLen, col.secrets); clean != "" {
				out = append(out, model.RecordEntry{Text: clean})
			}
		case "kw":
			ck := sanitize.SanitizeSingleLine(r.rawKey, col.scrubber, sanitize.MaxKeyLen, col.secrets)
			if ck == "" {
				continue
			}
			val := sanitize.ScrubJSONValue(r.rawVal, col.secrets, col.scrubber, sanitize.MaxStringLen)
			out = append(out, model.RecordEntry{Key: ck, Value: val})
		}
	}
	return out
}

func (col *collector) addSecrets(extra map[string]struct{}) {
	if len(extra) == 0 {
		return
	}
	col.mu.Lock()
	defer col.mu.Unlock()
	maps.Copy(col.secrets, extra)
}

func (col *collector) snapshotSecrets() map[string]struct{} {
	col.mu.Lock()
	defer col.mu.Unlock()
	return maps.Clone(col.secrets)
}
