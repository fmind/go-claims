package claims

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/sanitize"
)

// SequenceSpec configures one single-branch runtime sequence diagram created via [C.Sequence].
// When Group is empty, it defaults to the active claim module slug.
type SequenceSpec struct {
	Group string
	Title string
}

// Sequence records single-branch, execution-grounded sequence messages between participants.
// Build protocol adapters (such as HTTP, MCP, gRPC, or CLI) cleanly on top of [Sequence.Call].
// A nil *Sequence is safe to use as a no-op across [Sequence.Call], [Sequence.Stop],
// [Sequence.Redact], and [Sequence.Harvest].
type Sequence struct {
	c        *C
	group    string
	title    string
	mu       sync.Mutex
	messages []model.SequenceMessage
	reserved int
	omitted  int
	stopped  bool
	disabled bool
}

func (s *Sequence) beginCall(msg model.SequenceMessage) (callIdx int, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return -1, false
	}
	if s.reserved+2 > sanitize.MaxMessagesPerSequence {
		s.omitted += 2
		return -1, false
	}
	callIdx = len(s.messages)
	s.messages = append(s.messages, msg)
	s.reserved += 2
	return callIdx, true
}

func (s *Sequence) finishCall(callIdx int, msg model.SequenceMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if msg.Status != "" && callIdx >= 0 && callIdx < len(s.messages) {
		s.messages[callIdx].Status = msg.Status
	}
	s.messages = append(s.messages, msg)
}

func (s *Sequence) snapshot(scrubber *sanitize.PathScrubber, secrets map[string]struct{}) model.WireSequence {
	s.mu.Lock()
	raw := slices.Clone(s.messages)
	omitted := s.omitted
	s.mu.Unlock()

	msgs := make([]model.SequenceMessage, 0, len(raw))
	for _, m := range raw {
		from := sanitize.SanitizeSingleLine(sanitize.StripHTMLComments(sanitize.StripUnsafeUnicode(m.From, false)), scrubber, sanitize.MaxKeyLen, secrets)
		to := sanitize.SanitizeSingleLine(sanitize.StripHTMLComments(sanitize.StripUnsafeUnicode(m.To, false)), scrubber, sanitize.MaxKeyLen, secrets)
		label := sanitize.SanitizeSingleLine(sanitize.StripHTMLComments(sanitize.StripUnsafeUnicode(m.Label, false)), scrubber, sanitize.MaxStringLen, secrets)
		if from == "" {
			from = "caller"
		}
		if to == "" {
			to = "target"
		}
		if label == "" {
			label = "message"
		}
		msgs = append(msgs, model.SequenceMessage{
			From:   from,
			Kind:   m.Kind,
			Label:  label,
			Status: m.Status,
			To:     to,
		})
	}
	return model.WireSequence{
		Group: s.group,
		Sequence: model.SequenceFact{
			Messages:        msgs,
			OmittedMessages: omitted,
			Title:           sanitize.SanitizeSingleLine(sanitize.StripHTMLComments(sanitize.StripUnsafeUnicode(s.title, false)), scrubber, sanitize.MaxStringLen, secrets),
		},
	}
}

// Stop freezes the sequence so subsequent [Sequence.Call] invocations become no-ops
// without incrementing omitted message counts. In-flight calls still complete cleanly
// and [Sequence.Redact] remains active for the lifetime of the claim. Calling Stop on
// a nil *Sequence is a safe no-op.
func (s *Sequence) Stop() {
	if s == nil || s.disabled {
		return
	}
	s.mu.Lock()
	s.stopped = true
	s.mu.Unlock()
}

// Redact registers sensitive values observed by protocol adapters (such as
// auth headers or cookies) so matching text is scrubbed across the active claim.
// Exceeding secret-harvesting bounds fails the claim closed without panicking on foreign goroutines.
func (s *Sequence) Redact(values ...any) {
	if s == nil || s.disabled {
		return
	}
	if s.c.col.redact(values...) {
		s.c.recordGoroutineSafeMisuse("claims.Sequence.Redact: value exceeded secret-harvesting depth, node, byte, or line limit; pass individual secret values instead")
	}
}

// Harvest selectively harvests sensitive values observed by protocol adapters (such as *url.URL
// userinfo/query/fragment credentials, sensitive map or header entries, MaskedValue wrappers,
// or structured credential errors) using the core sanitizer without force-redacting non-secret
// hosts, paths, or metadata keys. Exceeding secret-harvesting bounds on a sensitive branch fails
// the claim closed without panicking on foreign goroutines.
func (s *Sequence) Harvest(values ...any) {
	if s == nil || s.disabled || len(values) == 0 {
		return
	}
	if s.c.col.harvestStrict(values...) {
		s.c.recordGoroutineSafeMisuse("claims.Sequence.Harvest: value exceeded secret-harvesting depth, node, byte, or line limit; pass individual values instead")
	}
}

// Call records an outgoing call message (from ->>+ to : message) and returns an idempotent
// completion callback that records the matching return (to -->> from : outcome) or failed
// return (to --x from : outcome) when err is non-nil. Calling Call on a nil *Sequence is
// a safe no-op returning an empty completion callback.
//
// When err is non-nil, its contents are harvested for secret redaction and outcome overrides
// err.Error() if non-empty. Call is the single composable bracket primitive for building
// protocol adapters (HTTP, MCP, gRPC, SQL, or CLI) outside the core SDK.
func (s *Sequence) Call(from, to, message string) (done func(outcome string, err error)) {
	if s == nil || s.disabled {
		return func(string, error) {}
	}
	s.c.Helper()
	s.c.col.harvestText(from)
	s.c.col.harvestText(to)
	s.c.col.harvestText(message)
	if !s.c.isCase && s.c.hasCases.Load() {
		s.c.recordGoroutineSafeMisuse("claims.Sequence.Call: called on parent *claims.C after c.Case; use the sub-case *claims.C handle instead")
		return func(string, error) {}
	}
	if strings.TrimSpace(from) == "" || strings.TrimSpace(to) == "" || strings.TrimSpace(message) == "" {
		s.c.recordGoroutineSafeMisuse("claims.Sequence.Call: from, to, and message are required")
		return func(string, error) {}
	}

	callIdx, recorded := s.beginCall(model.SequenceMessage{
		From:  from,
		Kind:  model.MessageKindCall,
		Label: message,
		To:    to,
	})
	var once sync.Once
	return func(outcome string, err error) {
		once.Do(func() {
			if err != nil {
				s.c.col.harvestEntry("", err)
			}
			s.c.col.harvestText(outcome)
			if !recorded {
				return
			}
			label := strings.TrimSpace(outcome)
			status := ""
			if err != nil {
				status = string(model.StepFailed)
				if label == "" {
					label = strings.TrimSpace(err.Error())
				}
				if label == "" {
					label = "failed"
				}
			} else if label == "" {
				label = "ok"
			}
			s.finishCall(callIdx, model.SequenceMessage{
				From:   to,
				Kind:   model.MessageKindReturn,
				Label:  label,
				Status: status,
				To:     from,
			})
		})
	}
}

// Sequence creates a single-branch sequence recorder bound to the active claim and diagram group.
func (c *C) Sequence(spec SequenceSpec) *Sequence {
	c.Helper()
	if !c.isCase && c.hasCases.Load() {
		c.col.harvestText(spec.Group)
		c.col.harvestText(spec.Title)
		c.Error("claims.Sequence: called on parent *claims.C after c.Case; use the sub-case *claims.C handle instead")
		return &Sequence{c: c, disabled: true}
	}
	c.col.harvestText(spec.Title)
	cleanGroup, err := sanitize.SanitizeDiagramGroup(spec.Group, c.meta.moduleSlug)
	if err != nil {
		c.fatalMisuse(fmt.Sprintf("claims.Sequence: %v", err))
		return &Sequence{c: c, disabled: true}
	}
	title := strings.TrimSpace(spec.Title)
	if title == "" {
		c.fatalMisuse("claims.Sequence: SequenceSpec.Title is required")
		return &Sequence{c: c, disabled: true}
	}
	seq := &Sequence{
		c:     c,
		group: cleanGroup,
		title: title,
	}
	if !c.col.addSequence(seq) {
		c.fatalMisuse(fmt.Sprintf("claims.Sequence: exceeded limit of %d sequences per claim", sanitize.MaxSequencesPerCase))
		return &Sequence{c: c, disabled: true}
	}
	return seq
}
