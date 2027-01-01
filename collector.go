package claims

import (
	"errors"
	"fmt"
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

type mutableState struct {
	group          string
	name           string
	namespace      string
	declaredStates []string
	transitions    []*model.StateTransition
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
	boundaries       []model.WireBoundary
	entities         []model.WireEntity
	states           []*mutableState
	sequences        []*Sequence
	packages         []model.WirePackages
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

func (col *collector) harvestStrict(values ...any) bool {
	if len(values) == 0 {
		return false
	}
	col.mu.Lock()
	defer col.mu.Unlock()
	truncated := false
	for _, v := range values {
		if sanitize.HarvestSecretsStrict(v, col.secrets, "", unwrapMaskedValue) {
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

func (col *collector) harvestTruncatedRecordLocked(key string, value any) error {
	unclippedKey := sanitize.StripHTMLComments(sanitize.StripUnsafeUnicode(key, false))
	clippedKey := sanitize.SanitizeSingleLine(unclippedKey, col.scrubber, sanitize.MaxKeyLen, nil)
	forceMask := sanitize.ShouldMaskEntry(key, value, unwrapMaskedValue) ||
		sanitize.ShouldMaskEntry(unclippedKey, value, unwrapMaskedValue) ||
		sanitize.ShouldMaskEntry(clippedKey, value, unwrapMaskedValue)
	var truncated bool
	if forceMask {
		truncated = sanitize.RecordSecret(value, col.secrets, unwrapMaskedValue)
	} else {
		truncated = sanitize.HarvestSecretsStrict(value, col.secrets, unclippedKey, unwrapMaskedValue)
	}
	if truncated {
		return errors.New("secret value exceeded secret-harvesting depth, node, byte, or line limit; pass individual secret values instead")
	}
	return nil
}

func (col *collector) addRecord(key string, value any) error {
	col.mu.Lock()
	defer col.mu.Unlock()
	col.recordedEvidence = true
	if col.recordsTruncated {
		return col.harvestTruncatedRecordLocked(key, value)
	}
	if len(col.records) >= sanitize.MaxRecordsPerCase {
		col.records = append(col.records, pendingRecord{kind: "text_str", rawVal: sanitize.TruncationMarker})
		col.recordsTruncated = true
		return col.harvestTruncatedRecordLocked(key, value)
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

func (col *collector) addBoundary(b model.WireBoundary) bool {
	col.mu.Lock()
	defer col.mu.Unlock()
	col.recordedEvidence = true
	if len(col.boundaries) >= sanitize.MaxBoundariesPerCase {
		return false
	}
	col.boundaries = append(col.boundaries, b)
	return true
}

func (col *collector) addEntity(e model.WireEntity) bool {
	col.mu.Lock()
	defer col.mu.Unlock()
	col.recordedEvidence = true
	if len(col.entities) >= sanitize.MaxEntitiesPerCase {
		return false
	}
	col.entities = append(col.entities, e)
	return true
}

func (col *collector) addState(sm *mutableState) bool {
	col.mu.Lock()
	defer col.mu.Unlock()
	col.recordedEvidence = true
	if len(col.states) >= sanitize.MaxStatesPerCase {
		return false
	}
	col.states = append(col.states, sm)
	return true
}

func (col *collector) addTransition(sm *mutableState, tr *model.StateTransition) bool {
	col.mu.Lock()
	defer col.mu.Unlock()
	col.recordedEvidence = true
	if len(sm.transitions) >= sanitize.MaxTransitionsPerCase {
		return false
	}
	sm.transitions = append(sm.transitions, tr)
	return true
}

func (col *collector) addSequence(seq *Sequence) bool {
	col.mu.Lock()
	defer col.mu.Unlock()
	col.recordedEvidence = true
	if len(col.sequences) >= sanitize.MaxSequencesPerCase {
		return false
	}
	col.sequences = append(col.sequences, seq)
	return true
}

func (col *collector) addPackages(pf model.WirePackages) bool {
	col.mu.Lock()
	defer col.mu.Unlock()
	col.recordedEvidence = true
	if len(col.packages) >= sanitize.MaxPackagesPerCase {
		return false
	}
	col.packages = append(col.packages, pf)
	return true
}

func (col *collector) freezeSemantics(modSlug string, requireNonEmpty bool) (sem *model.EventSemantics, hasSemantics bool, err error) {
	col.mu.Lock()
	boundaries := append([]model.WireBoundary(nil), col.boundaries...)
	entities := append([]model.WireEntity(nil), col.entities...)
	states := make([]model.WireState, 0, len(col.states))
	var emptyStateName string
	for _, sm := range col.states {
		if len(sm.transitions) == 0 {
			if requireNonEmpty && emptyStateName == "" {
				emptyStateName = sm.name
			}
			continue
		}
		trs := make([]model.StateTransition, len(sm.transitions))
		for i, tr := range sm.transitions {
			trs[i] = *tr
		}
		states = append(states, model.WireState{
			DeclaredStates: append([]string(nil), sm.declaredStates...),
			Group:          sm.group,
			State: model.StateFact{
				Name:        sm.name,
				Namespace:   sm.namespace,
				Transitions: trs,
			},
		})
	}
	sequences := append([]*Sequence(nil), col.sequences...)
	pkgs := append([]model.WirePackages(nil), col.packages...)
	secrets := maps.Clone(col.secrets)
	scrubber := col.scrubber
	col.mu.Unlock()

	if emptyStateName != "" {
		return nil, false, fmt.Errorf("state %q recorded zero transitions (unused state diagrams are forbidden on passing claims)", emptyStateName)
	}

	var outSeqs []model.WireSequence
	for _, seq := range sequences {
		snap := seq.snapshot(scrubber, secrets)
		if len(snap.Sequence.Messages) == 0 {
			if requireNonEmpty {
				return nil, false, fmt.Errorf("sequence %q recorded zero messages (unused sequences are forbidden on passing claims)", snap.Sequence.Title)
			}
			continue
		}
		outSeqs = append(outSeqs, snap)
	}

	if len(boundaries) == 0 && len(entities) == 0 && len(states) == 0 && len(outSeqs) == 0 && len(pkgs) == 0 {
		return nil, false, nil
	}

	raw := &model.EventSemantics{
		Boundaries: boundaries,
		Entities:   entities,
		Packages:   pkgs,
		Sequences:  outSeqs,
		States:     states,
	}
	clean, serr := model.SanitizeEventSemantics(raw, modSlug, scrubber, secrets)
	if serr != nil {
		return nil, false, serr
	}
	return clean, clean != nil, nil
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
