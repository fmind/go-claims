package claims

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/sanitize"
)

type ruleMode uint8

const (
	ruleModeInvalid ruleMode = iota
	ruleModeAssert
	ruleModeAcceptErr
	ruleModeRejectErr
)

// Rule is a pure, composable, execution-grounded behavioral proof constructed via
// [Accept], [AcceptErr], [Reject], or [RejectErr].
type Rule struct {
	kind  string
	mode  ruleMode
	label string
	fn    func()
	errFn func() error
	want  []error
}

// Accept constructs a positive behavioral proof verified by assertions inside fn.
// Fails if fn calls c.Error, c.Fatal, c.Skip, or panics.
func Accept(label string, fn func()) Rule {
	return Rule{
		kind:  model.RuleKindAccept,
		mode:  ruleModeAssert,
		label: strings.TrimSpace(label),
		fn:    fn,
	}
}

// AcceptErr constructs a positive behavioral proof that passes when fn returns a nil error.
func AcceptErr(label string, fn func() error) Rule {
	return Rule{
		kind:  model.RuleKindAccept,
		mode:  ruleModeAcceptErr,
		label: strings.TrimSpace(label),
		errFn: fn,
	}
}

// Reject constructs a negative behavioral proof verified by assertions inside fn
// (such as asserting a non-zero CLI exit code, HTTP 4xx/5xx status, or MCP error).
// Write label as the rejected condition without a leading "rejects " prefix because
// rendered steps prefix "reject: ". Fails if fn calls c.Error, c.Fatal, c.Skip, or panics.
func Reject(label string, fn func()) Rule {
	return Rule{
		kind:  model.RuleKindReject,
		mode:  ruleModeAssert,
		label: strings.TrimSpace(label),
		fn:    fn,
	}
}

// RejectErr constructs a negative behavioral proof that passes when fn returns a non-nil error
// matching want (or any sentinel in more) via errors.Is. A non-nil want sentinel is required.
// Write label as the rejected condition without a leading "rejects " prefix.
func RejectErr(label string, fn func() error, want error, more ...error) Rule {
	wants := make([]error, 0, 1+len(more))
	wants = append(wants, want)
	wants = append(wants, more...)
	return Rule{
		kind:  model.RuleKindReject,
		mode:  ruleModeRejectErr,
		label: strings.TrimSpace(label),
		errFn: fn,
		want:  wants,
	}
}

func (r Rule) isZero() bool {
	return r.kind == "" && r.mode == ruleModeInvalid && r.label == "" && r.fn == nil && r.errFn == nil && len(r.want) == 0
}

// Rules executes one or more composable [Accept], [AcceptErr], [Reject], or [RejectErr] rules
// as visible claim steps.
func (c *C) Rules(rules ...Rule) {
	c.Helper()
	if !c.isCase && c.hasCases.Load() {
		for _, r := range rules {
			c.col.harvestText(r.label)
		}
		c.Error("claims.Rules: called on parent *claims.C after c.Case; use the sub-case *claims.C handle instead")
		return
	}
	if len(rules) == 0 {
		c.fatalMisuse("claims.Rules: at least one rule is required")
		return
	}
	_, _ = runVerifiedRules(c, "claims.Rules", rules)
}

func matchesAnyWantError(got error, wants []error) bool {
	if len(wants) == 0 {
		return false
	}
	return slices.ContainsFunc(wants, func(w error) bool {
		return errors.Is(got, w)
	})
}

func validateRule(caller string, r Rule) string {
	if (r.kind != model.RuleKindAccept && r.kind != model.RuleKindReject) || r.mode == ruleModeInvalid {
		return caller + ": invalid or zero-value Rule; construct with claims.Accept, claims.AcceptErr, claims.Reject, or claims.RejectErr"
	}
	if r.label == "" {
		return caller + ": Rule label is required"
	}
	switch r.mode {
	case ruleModeAssert:
		if r.fn == nil {
			return caller + ": Rule callback fn is required (unverified rules are forbidden)"
		}
	case ruleModeAcceptErr:
		if r.errFn == nil {
			return caller + ": Rule callback fn is required (unverified rules are forbidden)"
		}
	case ruleModeRejectErr:
		if r.errFn == nil {
			return caller + ": Rule callback fn is required (unverified rules are forbidden)"
		}
		if len(r.want) == 0 {
			return caller + ": RejectErr requires at least one expected error sentinel"
		}
		for _, w := range r.want {
			if w == nil {
				return caller + ": RejectErr expected error sentinel must not be nil"
			}
		}
	default:
		return caller + ": invalid Rule mode"
	}
	return ""
}

func runSingleRule(c *C, caller string, r Rule) (model.VerifiedRule, bool) {
	c.Helper()
	c.col.harvestText(r.label)
	if msg := validateRule(caller, r); msg != "" {
		c.fatalMisuse(msg)
		return model.VerifiedRule{}, false
	}

	c.col.mu.Lock()
	prevErrCount := c.col.errorCount
	prevFailed := c.Failed()
	prevSkipped := c.Skipped()
	c.col.mu.Unlock()

	passed := false
	c.Step(r.kind+": "+r.label, func() {
		defer func() {
			if rcv := recover(); rcv != nil {
				c.col.harvestEntry("", rcv)
				panic(rcv)
			}
		}()

		switch r.mode {
		case ruleModeInvalid:
			c.fatalMisuse(caller + ": invalid Rule value")
			return
		case ruleModeAssert:
			r.fn()
			c.col.mu.Lock()
			sideFailed := c.col.errorCount > prevErrCount || (c.Failed() && !prevFailed)
			sideSkipped := c.Skipped() && !prevSkipped
			c.col.mu.Unlock()
			if sideFailed || sideSkipped {
				return
			}
			passed = true
			return
		case ruleModeAcceptErr:
			fnErr := r.errFn()
			if fnErr != nil {
				c.col.harvestEntry("", fnErr)
			}
			c.col.mu.Lock()
			sideFailed := c.col.errorCount > prevErrCount || (c.Failed() && !prevFailed)
			sideSkipped := c.Skipped() && !prevSkipped
			c.col.mu.Unlock()
			if sideFailed || sideSkipped {
				return
			}
			if fnErr != nil {
				c.Fatalf("%s: accept %q failed: %v", caller, r.label, fnErr)
				return
			}
			passed = true
			return
		case ruleModeRejectErr:
			fnErr := r.errFn()
			if fnErr != nil {
				c.col.harvestEntry("", fnErr)
			}
			c.col.mu.Lock()
			sideFailed := c.col.errorCount > prevErrCount || (c.Failed() && !prevFailed)
			sideSkipped := c.Skipped() && !prevSkipped
			c.col.mu.Unlock()
			if sideFailed || sideSkipped {
				return
			}
			if fnErr == nil {
				c.Fatalf("%s: reject %q expected non-nil error, got nil", caller, r.label)
				return
			}
			if !matchesAnyWantError(fnErr, r.want) {
				c.Fatalf("%s: reject %q returned unexpected error %v (did not match expected sentinel)", caller, r.label, fnErr)
				return
			}
			passed = true
			return
		}
	})
	if !passed {
		return model.VerifiedRule{}, false
	}
	return model.VerifiedRule{
		Kind:  r.kind,
		Label: r.label,
	}, true
}

func runVerifiedRules(c *C, caller string, rules []Rule) ([]model.VerifiedRule, bool) {
	c.Helper()
	if len(rules) > sanitize.MaxRulesPerItem {
		for _, r := range rules {
			c.col.harvestText(r.label)
		}
		c.fatalMisuse(fmt.Sprintf("%s: rules count %d exceeds limit %d", caller, len(rules), sanitize.MaxRulesPerItem))
		return nil, false
	}
	verified := make([]model.VerifiedRule, 0, len(rules))
	for _, r := range rules {
		vr, ok := runSingleRule(c, caller, r)
		if !ok {
			return nil, false
		}
		verified = append(verified, vr)
	}
	return verified, true
}
