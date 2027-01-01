package claims

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/sanitize"
)

// StateMachine is a reusable state diagram descriptor for a typed state S.
// Declare once at package scope and bind a live observer per test scenario with [StateMachine.Observe].
// Builtin or unnamed state types (such as string or int) require an explicit Name.
// Optional States lists the closed state space so transitions to undeclared states fail closed
// and unreached states surface automatically.
type StateMachine[S comparable] struct {
	Group  string
	Name   string
	States []S
}

// State verifies live state transitions, terminal states, and rejected guards for a typed state S.
// Every recorded transition checks the observed state via the bound observer before and after executing fn.
type State[S comparable] struct {
	c           *C
	record      *mutableState
	observe     func() S
	declaredSet map[S]struct{}
	disabled    bool
}

// Observe binds a live state observer to c and returns a [State] handle for strictly verified
// Mermaid state diagrams.
func (m StateMachine[S]) Observe(c *C, observe func() S) *State[S] {
	if c == nil {
		panic("claims.StateMachine.Observe: *claims.C must not be nil")
	}
	c.Helper()
	if !c.isCase && c.hasCases.Load() {
		c.col.harvestText(m.Group)
		c.col.harvestText(m.Name)
		c.Error("claims.StateMachine.Observe: called on parent *claims.C after c.Case; use the sub-case *claims.C handle instead")
		return &State[S]{c: c, disabled: true}
	}
	if observe == nil {
		c.fatalMisuse("claims.StateMachine.Observe: observe callback is required")
		return &State[S]{c: c, disabled: true}
	}
	cleanGroup, err := sanitize.SanitizeDiagramGroup(m.Group, c.meta.moduleSlug)
	if err != nil {
		c.fatalMisuse(fmt.Sprintf("claims.StateMachine.Observe: %v", err))
		return &State[S]{c: c, disabled: true}
	}

	t := reflect.TypeFor[S]()
	smNamespace := t.PkgPath()
	smName := shortTypeName(t.Name())
	if trimmed := strings.TrimSpace(m.Name); trimmed != "" {
		smName = trimmed
		c.col.harvestText(smName)
	} else if smNamespace == "" {
		c.fatalMisuse(fmt.Sprintf("claims.StateMachine.Observe: builtin or unnamed state type %v requires StateMachine.Name", t))
		return &State[S]{c: c, disabled: true}
	}
	if smName == "" {
		c.fatalMisuse("claims.StateMachine.Observe: state name is required")
		return &State[S]{c: c, disabled: true}
	}

	var declared []string
	if len(m.States) > sanitize.MaxDeclaredStates {
		c.fatalMisuse(fmt.Sprintf("claims.StateMachine.Observe(%s): declared states count %d exceeds limit %d", smName, len(m.States), sanitize.MaxDeclaredStates))
		return &State[S]{c: c, disabled: true}
	}
	seenStates := make(map[string]struct{}, len(m.States))
	var declaredSet map[S]struct{}
	if len(m.States) > 0 {
		declaredSet = make(map[S]struct{}, len(m.States))
	}
	for _, st := range m.States {
		c.col.harvestEntry("", st)
		label := formatStateLabel(st)
		if label == "" {
			c.fatalMisuse(fmt.Sprintf("claims.StateMachine.Observe(%s): declared state must not be empty", smName))
			return &State[S]{c: c, disabled: true}
		}
		if _, dup := seenStates[label]; dup {
			c.fatalMisuse(fmt.Sprintf("claims.StateMachine.Observe(%s): duplicate declared state %q", smName, label))
			return &State[S]{c: c, disabled: true}
		}
		seenStates[label] = struct{}{}
		declaredSet[st] = struct{}{}
		declared = append(declared, label)
	}

	rec := &mutableState{
		group:          cleanGroup,
		name:           smName,
		namespace:      smNamespace,
		declaredStates: declared,
	}
	if !c.col.addState(rec) {
		c.fatalMisuse(fmt.Sprintf("claims.StateMachine.Observe: exceeded limit of %d state diagrams per claim", sanitize.MaxStatesPerCase))
		return &State[S]{c: c, disabled: true}
	}
	return &State[S]{
		c:           c,
		record:      rec,
		observe:     observe,
		declaredSet: declaredSet,
	}
}

func (sm *State[S]) checkDeclared(caller string, st S) bool {
	if len(sm.declaredSet) == 0 {
		return true
	}
	if _, ok := sm.declaredSet[st]; ok {
		return true
	}
	sm.c.Helper()
	sm.c.fatalMisuse(fmt.Sprintf("%s: state %q is not in StateMachine.States", caller, formatStateLabel(st)))
	return false
}

func formatStateLabel(v any) string {
	return strings.TrimSpace(fmt.Sprint(v))
}

func (sm *State[S]) recordVerifiedTransition(from, trigger, to string, rejected, terminal bool, stepTitle string, fn func() bool) {
	sm.c.Helper()
	sm.c.col.harvestText(from)
	sm.c.col.harvestText(trigger)
	sm.c.col.harvestText(to)

	sm.c.col.mu.Lock()
	prevErrCount := sm.c.col.errorCount
	prevFailed := sm.c.Failed()
	prevSkipped := sm.c.Skipped()
	sm.c.col.mu.Unlock()

	passed := false
	sm.c.Step(stepTitle, func() {
		if !fn() {
			return
		}
		sm.c.col.mu.Lock()
		ok := sm.c.col.errorCount == prevErrCount && (!sm.c.Failed() || prevFailed) && (!sm.c.Skipped() || prevSkipped)
		sm.c.col.mu.Unlock()
		passed = ok
	})
	if !passed {
		return
	}
	if !sm.c.col.addTransition(sm.record, &model.StateTransition{
		From:     from,
		Rejected: rejected,
		Terminal: terminal,
		To:       to,
		Trigger:  trigger,
	}) {
		sm.c.fatalMisuse(fmt.Sprintf("claims.State(%s): exceeded limit of %d transitions", sm.record.name, sanitize.MaxTransitionsPerCase))
	}
}

// Start executes fn, requires nil error, and asserts observe() == wantTo, recording [*] --> wantTo : trigger.
func (sm *State[S]) Start(trigger string, wantTo S, fn func() error) {
	if sm == nil || sm.disabled {
		return
	}
	sm.c.Helper()
	sm.c.col.harvestEntry("", wantTo)
	if !sm.c.isCase && sm.c.hasCases.Load() {
		sm.c.col.harvestText(trigger)
		sm.c.Error("claims.State.Start: called on parent *claims.C after c.Case; use the sub-case *claims.C handle instead")
		return
	}
	if fn == nil {
		sm.c.fatalMisuse("claims.State.Start: callback fn is required")
		return
	}
	toLabel := formatStateLabel(wantTo)
	if strings.TrimSpace(trigger) == "" || toLabel == "" {
		sm.c.fatalMisuse("claims.State.Start: trigger and non-empty target state are required")
		return
	}
	if !sm.checkDeclared("claims.State.Start", wantTo) {
		return
	}
	stepTitle := "state start to `" + toLabel + "` (" + trigger + ")"
	sm.recordVerifiedTransition("[*]", trigger, toLabel, false, false, stepTitle, func() bool {
		if err := fn(); err != nil {
			sm.c.col.harvestEntry("", err)
			sm.c.Fatalf("state start %q failed: %v", trigger, err)
			return false
		}
		got := sm.observe()
		sm.c.col.harvestEntry("", got)
		if got != wantTo {
			sm.c.Fatalf("state after start %q = %q, want %q", trigger, formatStateLabel(got), toLabel)
			return false
		}
		return true
	})
}

// Transition asserts observe() == wantFrom before fn, executes fn requiring nil error, and asserts observe() == wantTo.
func (sm *State[S]) Transition(wantFrom S, trigger string, wantTo S, fn func() error) {
	if sm == nil || sm.disabled {
		return
	}
	sm.c.Helper()
	sm.c.col.harvestEntry("", wantFrom)
	sm.c.col.harvestEntry("", wantTo)
	if !sm.c.isCase && sm.c.hasCases.Load() {
		sm.c.col.harvestText(trigger)
		sm.c.Error("claims.State.Transition: called on parent *claims.C after c.Case; use the sub-case *claims.C handle instead")
		return
	}
	if fn == nil {
		sm.c.fatalMisuse("claims.State.Transition: callback fn is required")
		return
	}
	fromLabel := formatStateLabel(wantFrom)
	toLabel := formatStateLabel(wantTo)
	if fromLabel == "" || strings.TrimSpace(trigger) == "" || toLabel == "" {
		sm.c.fatalMisuse("claims.State.Transition: non-empty from, trigger, and to are required")
		return
	}
	if !sm.checkDeclared("claims.State.Transition", wantFrom) || !sm.checkDeclared("claims.State.Transition", wantTo) {
		return
	}
	stepTitle := "state `" + fromLabel + "` to `" + toLabel + "` (" + trigger + ")"
	sm.recordVerifiedTransition(fromLabel, trigger, toLabel, false, false, stepTitle, func() bool {
		before := sm.observe()
		sm.c.col.harvestEntry("", before)
		if before != wantFrom {
			sm.c.Fatalf("state before %q = %q, want %q", trigger, formatStateLabel(before), fromLabel)
			return false
		}
		if err := fn(); err != nil {
			sm.c.col.harvestEntry("", err)
			sm.c.Fatalf("state transition %q failed: %v", trigger, err)
			return false
		}
		after := sm.observe()
		sm.c.col.harvestEntry("", after)
		if after != wantTo {
			sm.c.Fatalf("state after %q = %q, want %q", trigger, formatStateLabel(after), toLabel)
			return false
		}
		return true
	})
}

// End asserts observe() == wantFrom, runs optional fn if non-nil (requiring nil error), and records wantFrom --> [*] : trigger.
// Terminal states cannot have non-rejected outgoing transitions to other states.
func (sm *State[S]) End(wantFrom S, trigger string, fn func() error) {
	if sm == nil || sm.disabled {
		return
	}
	sm.c.Helper()
	sm.c.col.harvestEntry("", wantFrom)
	if !sm.c.isCase && sm.c.hasCases.Load() {
		sm.c.col.harvestText(trigger)
		sm.c.Error("claims.State.End: called on parent *claims.C after c.Case; use the sub-case *claims.C handle instead")
		return
	}
	fromLabel := formatStateLabel(wantFrom)
	if fromLabel == "" || strings.TrimSpace(trigger) == "" {
		sm.c.fatalMisuse("claims.State.End: non-empty state and trigger are required")
		return
	}
	if !sm.checkDeclared("claims.State.End", wantFrom) {
		return
	}
	stepTitle := "state end `" + fromLabel + "` (" + trigger + ")"
	sm.recordVerifiedTransition(fromLabel, trigger, "[*]", false, true, stepTitle, func() bool {
		before := sm.observe()
		sm.c.col.harvestEntry("", before)
		if before != wantFrom {
			sm.c.Fatalf("state before end %q = %q, want %q", trigger, formatStateLabel(before), fromLabel)
			return false
		}
		if fn != nil {
			if err := fn(); err != nil {
				sm.c.col.harvestEntry("", err)
				sm.c.Fatalf("state end %q failed: %v", trigger, err)
				return false
			}
		}
		return true
	})
}

// Reject asserts observe() == wantState before fn, executes assertion callback fn (failing on
// c.Error/c.Fatal/c.Skip or panic), and asserts observe() remains wantState.
func (sm *State[S]) Reject(wantState S, trigger string, fn func()) {
	if sm == nil || sm.disabled {
		return
	}
	sm.c.Helper()
	sm.c.col.harvestEntry("", wantState)
	if !sm.c.isCase && sm.c.hasCases.Load() {
		sm.c.col.harvestText(trigger)
		sm.c.Error("claims.State.Reject: called on parent *claims.C after c.Case; use the sub-case *claims.C handle instead")
		return
	}
	if fn == nil {
		sm.c.fatalMisuse("claims.State.Reject: callback fn is required")
		return
	}
	stateLabel := formatStateLabel(wantState)
	if stateLabel == "" || strings.TrimSpace(trigger) == "" {
		sm.c.fatalMisuse("claims.State.Reject: non-empty state and trigger are required")
		return
	}
	if !sm.checkDeclared("claims.State.Reject", wantState) {
		return
	}
	stepTitle := "state reject " + trigger + " in `" + stateLabel + "`"
	sm.recordVerifiedTransition(stateLabel, trigger, stateLabel, true, false, stepTitle, func() bool {
		before := sm.observe()
		sm.c.col.harvestEntry("", before)
		if before != wantState {
			sm.c.Fatalf("state before rejected %q = %q, want %q", trigger, formatStateLabel(before), stateLabel)
			return false
		}
		fn()
		after := sm.observe()
		sm.c.col.harvestEntry("", after)
		if after != wantState {
			sm.c.Fatalf("state after rejected %q changed to %q, want unchanged %q", trigger, formatStateLabel(after), stateLabel)
			return false
		}
		return true
	})
}

// RejectErr asserts observe() == wantState before fn, executes fn requiring a non-nil error return
// matching want (or any sentinel in more) via errors.Is, and asserts observe() remains wantState.
func (sm *State[S]) RejectErr(wantState S, trigger string, fn func() error, want error, more ...error) {
	if sm == nil || sm.disabled {
		return
	}
	sm.c.Helper()
	sm.c.col.harvestEntry("", wantState)
	if !sm.c.isCase && sm.c.hasCases.Load() {
		sm.c.col.harvestText(trigger)
		sm.c.Error("claims.State.RejectErr: called on parent *claims.C after c.Case; use the sub-case *claims.C handle instead")
		return
	}
	if fn == nil {
		sm.c.fatalMisuse("claims.State.RejectErr: callback fn is required")
		return
	}
	wants := make([]error, 0, 1+len(more))
	wants = append(wants, want)
	wants = append(wants, more...)
	for _, w := range wants {
		if w == nil {
			sm.c.fatalMisuse("claims.State.RejectErr: expected error sentinel must not be nil")
			return
		}
	}
	stateLabel := formatStateLabel(wantState)
	if stateLabel == "" || strings.TrimSpace(trigger) == "" {
		sm.c.fatalMisuse("claims.State.RejectErr: non-empty state and trigger are required")
		return
	}
	if !sm.checkDeclared("claims.State.RejectErr", wantState) {
		return
	}
	stepTitle := "state reject " + trigger + " in `" + stateLabel + "`"
	sm.recordVerifiedTransition(stateLabel, trigger, stateLabel, true, false, stepTitle, func() bool {
		before := sm.observe()
		sm.c.col.harvestEntry("", before)
		if before != wantState {
			sm.c.Fatalf("state before rejected %q = %q, want %q", trigger, formatStateLabel(before), stateLabel)
			return false
		}
		err := fn()
		if err != nil {
			sm.c.col.harvestEntry("", err)
		}
		if err == nil {
			sm.c.Fatalf("rejected transition %q in %q expected non-nil error, got nil", trigger, stateLabel)
			return false
		}
		if !matchesAnyWantError(err, wants) {
			sm.c.Fatalf("rejected transition %q in %q returned unexpected error %v", trigger, stateLabel, err)
			return false
		}
		after := sm.observe()
		sm.c.col.harvestEntry("", after)
		if after != wantState {
			sm.c.Fatalf("state after rejected %q changed to %q, want unchanged %q", trigger, formatStateLabel(after), stateLabel)
			return false
		}
		return true
	})
}
