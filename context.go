package claims

import (
	"context"
	"fmt"
	"io"
	"maps"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/sanitize"
)

const maxCaseSubtestNameLen = 128

// testingTB hides the embedded testing.TB field from external packages so c.TB
// is a compile-time error while *C still satisfies testing.TB and promotes all methods.
type testingTB = testing.TB

// C is the testing.TB-compatible handle passed to claim test callbacks.
type C struct {
	testingTB

	t              *testing.T
	col            *collector
	meta           claimMeta
	params         map[string]any //allow:dynamic-map public Params storage for arbitrary claim inputs
	declaredStatus model.DeclaredStatus
	baseStatus     model.DeclaredStatus
	reason         string
	tags           []string
	caseName       string
	isCase         bool
	hasCases       atomic.Bool
	todoMu         sync.Mutex
	todoCtx        context.Context //nolint:containedctx // implements testing.TB.Context() cancellation lifecycle before Todo cleanups drain
	todoFailed     bool
	todoSkipped    bool
	todoMisuse     string
	todoCleanups   []func()
	todoErr        string
	outMu          sync.Mutex
	outWriter      *sanitize.ScrubbingWriter
}

func (c *C) harvestArgs(args ...any) {
	for _, arg := range args {
		c.col.harvestEntry("", arg)
	}
}

// Log records a scrubbed message to the underlying testing.TB.
func (c *C) Log(args ...any) {
	c.Helper()
	c.harvestArgs(args...)
	c.testingTB.Log(c.scrubTestMessage(fmt.Sprint(args...)))
}

// Logf records a scrubbed formatted message to the underlying testing.TB.
func (c *C) Logf(format string, args ...any) {
	c.Helper()
	c.harvestArgs(args...)
	c.testingTB.Log(c.scrubTestMessage(fmt.Sprintf(format, args...)))
}

// Error marks the claim as failed and logs args.
func (c *C) Error(args ...any) {
	c.Helper()
	c.harvestArgs(args...)
	msg := fmt.Sprint(args...)
	c.recordFailMsg(msg)
	if c.todoMode() {
		return
	}
	c.testingTB.Error(c.scrubTestMessage(msg))
}

// Errorf marks the claim as failed and logs the formatted message.
func (c *C) Errorf(format string, args ...any) {
	c.Helper()
	c.harvestArgs(args...)
	msg := fmt.Sprintf(format, args...)
	c.recordFailMsg(msg)
	if c.todoMode() {
		return
	}
	c.testingTB.Error(c.scrubTestMessage(msg))
}

// Fail marks the claim as failed.
func (c *C) Fail() {
	c.Helper()
	c.recordFailMsg("claim failed")
	if c.todoMode() {
		return
	}
	c.testingTB.Fail()
}

// FailNow marks the claim as failed and aborts execution of the current claim goroutine.
func (c *C) FailNow() {
	c.Helper()
	c.recordFailMsg("claim failed")
	if c.todoMode() {
		runtime.Goexit()
	}
	c.testingTB.FailNow()
}

// Fatal marks the claim as failed, logs args, and aborts execution.
func (c *C) Fatal(args ...any) {
	c.Helper()
	c.harvestArgs(args...)
	msg := fmt.Sprint(args...)
	c.recordFailMsg(msg)
	if c.todoMode() {
		runtime.Goexit()
	}
	c.testingTB.Fatal(c.scrubTestMessage(msg))
}

// Fatalf marks the claim as failed, logs the formatted message, and aborts execution.
func (c *C) Fatalf(format string, args ...any) {
	c.Helper()
	c.harvestArgs(args...)
	msg := fmt.Sprintf(format, args...)
	c.recordFailMsg(msg)
	if c.todoMode() {
		runtime.Goexit()
	}
	c.testingTB.Fatal(c.scrubTestMessage(msg))
}

// Failed reports whether the claim has failed.
func (c *C) Failed() bool {
	if c.todoMode() {
		c.todoMu.Lock()
		defer c.todoMu.Unlock()
		return c.todoFailed
	}
	return c.testingTB.Failed()
}

// Skip marks the claim as skipped, logs args, and aborts execution.
func (c *C) Skip(args ...any) {
	c.Helper()
	c.harvestArgs(args...)
	msg := fmt.Sprint(args...)
	c.recordSkipMsg(msg)
	if c.todoMode() {
		runtime.Goexit()
	}
	c.testingTB.Skip(c.scrubTestMessage(msg))
}

// Skipf marks the claim as skipped, logs the formatted message, and aborts execution.
func (c *C) Skipf(format string, args ...any) {
	c.Helper()
	c.harvestArgs(args...)
	msg := fmt.Sprintf(format, args...)
	c.recordSkipMsg(msg)
	if c.todoMode() {
		runtime.Goexit()
	}
	c.testingTB.Skip(c.scrubTestMessage(msg))
}

// SkipNow marks the claim as skipped and aborts execution.
func (c *C) SkipNow() {
	c.Helper()
	c.recordSkipMsg("skipped")
	if c.todoMode() {
		runtime.Goexit()
	}
	c.testingTB.SkipNow()
}

// Skipped reports whether the claim has been skipped.
func (c *C) Skipped() bool {
	if c.todoMode() {
		c.todoMu.Lock()
		defer c.todoMu.Unlock()
		return c.todoSkipped
	}
	return c.testingTB.Skipped()
}

// Cleanup registers a function to run when the claim completes (LIFO order).
func (c *C) Cleanup(f func()) {
	if c.todoMode() {
		c.todoMu.Lock()
		c.todoCleanups = append(c.todoCleanups, f)
		c.todoMu.Unlock()
		return
	}
	c.testingTB.Cleanup(func() {
		defer func() {
			if r := recover(); r != nil {
				c.col.harvestEntry("", r)
				msg := fmt.Sprint(r)
				c.col.recordError("panic: " + msg)
				c.testingTB.Fatalf("panic: %s\n%s", c.scrubTestMessage(msg), c.scrubTestMessage(string(debug.Stack())))
			}
		}()
		f()
	})
}

type claimSink struct {
	c *C
}

func (s claimSink) AddPackages(pf model.WirePackages) bool {
	return s.c.col.addPackages(pf)
}

func (s claimSink) FatalMisuse(msg string) {
	s.c.Helper()
	s.c.fatalMisuse(msg)
}

func (s claimSink) IsParentAfterCase() bool {
	return !s.c.isCase && s.c.hasCases.Load()
}

func (s claimSink) ModuleSlug() string {
	return s.c.meta.moduleSlug
}

func (s claimSink) RepoRoot() string {
	return s.c.meta.repoRoot
}

// Context returns a pure cancellation context canceled before cleanups run, including in Todo mode.
func (c *C) Context() context.Context {
	if c.todoMode() {
		c.todoMu.Lock()
		base := c.todoCtx
		c.todoMu.Unlock()
		if base != nil {
			return base
		}
	}
	return c.testingTB.Context()
}

// recordGoroutineSafeMisuse records a fail-closed misuse failure safely from any goroutine
// (including HTTP handler goroutines where calling runtime.Goexit/T.FailNow is invalid).
func (c *C) recordGoroutineSafeMisuse(msg string) {
	c.col.recordError(msg)
	if c.todoMode() {
		c.todoMu.Lock()
		c.todoFailed = true
		if c.todoMisuse == "" {
			c.todoMisuse = msg
		}
		c.todoMu.Unlock()
		return
	}
	c.testingTB.Error(c.scrubTestMessage(msg))
}

// Attr records a scrubbed test attribute while rejecting reserved go-claims keys.
// Sensitive keys mask to "***" and embedded credentials are harvested into the claim collector.
func (c *C) Attr(key, value string) {
	c.Helper()
	cleanKey := c.scrubTestMessage(key)
	c.col.harvestEntry(key, value)
	if cleanKey != key {
		c.col.harvestEntry(cleanKey, value)
	}
	if key == model.AttrName || key == model.AttrPartName || cleanKey == model.AttrName || cleanKey == model.AttrPartName {
		badKey := key
		if cleanKey == model.AttrName || cleanKey == model.AttrPartName {
			badKey = cleanKey
		}
		c.fatalMisuse("claims.Attr: reserved attribute key " + badKey)
		return
	}
	if sanitize.ShouldMaskEntry(key, value, nil) || sanitize.ShouldMaskEntry(cleanKey, value, nil) {
		c.testingTB.Attr(cleanKey, sanitize.RedactedPlaceholder)
		return
	}
	c.testingTB.Attr(cleanKey, c.scrubTestMessage(value))
}

// Chdir changes the working directory for the test, failing loudly as misuse inside Todo claims.
func (c *C) Chdir(dir string) {
	c.Helper()
	if c.todoMode() {
		c.fatalMisuse("claims.Chdir: cannot call Chdir inside a Todo claim")
		return
	}
	c.testingTB.Chdir(dir)
}

// Setenv sets an environment variable for the test, failing loudly as misuse inside Todo claims.
func (c *C) Setenv(key, value string) {
	c.Helper()
	if c.todoMode() {
		c.fatalMisuse("claims.Setenv: cannot call Setenv inside a Todo claim")
		return
	}
	c.testingTB.Setenv(key, value)
}

// Parallel signals that this claim can run in parallel with other parallel tests.
func (c *C) Parallel() {
	if c.todoMode() {
		return
	}
	c.t.Parallel()
}

// TempDir returns a temporary directory for the test and registers it for deterministic path scrubbing.
func (c *C) TempDir() string {
	c.Helper()
	dir := c.testingTB.TempDir()
	c.col.scrubber.AddTempDir(dir)
	return dir
}

// ArtifactDir returns a per-test artifact directory and registers it for deterministic path scrubbing.
func (c *C) ArtifactDir() string {
	c.Helper()
	dir := c.testingTB.ArtifactDir()
	c.col.scrubber.AddTempDir(dir)
	return dir
}

// Output returns a writer to the test output stream that scrubs harvested secrets and local paths.
func (c *C) Output() io.Writer {
	c.outMu.Lock()
	defer c.outMu.Unlock()
	if c.outWriter == nil {
		w := sanitize.NewScrubbingWriter(c.testingTB.Output(), c.col.scrubber, c.col.snapshotSecrets)
		c.outWriter = w
		c.Cleanup(w.Flush)
	}
	return c.outWriter
}

// Step records a named, optionally nested execution step inside the active claim.
// In parameterized claims using [C.Case], call Step on the sub-case handle;
// calling Step on the parent handle before or after [C.Case] fails the test.
func (c *C) Step(title string, fn func()) {
	c.Helper()
	if fn == nil {
		c.fatalMisuse("claims.Step: callback fn is required")
		return
	}
	if !c.isCase && c.hasCases.Load() {
		c.col.harvestText(title)
		c.Error("claims.Step: called on parent *claims.C after c.Case; use the sub-case *claims.C handle instead")
		return
	}

	c.col.mu.Lock()
	raw := c.col.prepareStepTitleLocked(title)
	if c.col.stepCount >= sanitize.MaxStepsPerCase {
		c.col.stepsTruncated = true
		c.col.mu.Unlock()
		fn()
		return
	}
	if len(c.col.stepStack) >= sanitize.MaxStepDepth {
		c.col.mu.Unlock()
		fn()
		return
	}
	node := &mutableStep{rawTitle: raw, status: model.StepPassed}
	c.col.stepCount++
	if n := len(c.col.stepStack); n > 0 {
		parent := c.col.stepStack[n-1]
		parent.children = append(parent.children, node)
	} else {
		c.col.topSteps = append(c.col.topSteps, node)
	}
	c.col.stepStack = append(c.col.stepStack, node)
	prevErrCount := c.col.errorCount
	prevFailed := c.Failed()
	prevSkipped := c.Skipped()
	c.col.mu.Unlock()

	finished := false
	defer func() {
		r := recover()
		c.col.mu.Lock()
		if len(c.col.stepStack) > 0 {
			c.col.stepStack = c.col.stepStack[:len(c.col.stepStack)-1]
		}
		switch {
		case r != nil:
			node.status = model.StepFailed
		case !finished:
			if c.Skipped() && !prevSkipped {
				node.status = model.StepSkipped
			} else {
				node.status = model.StepFailed
			}
		case c.col.errorCount > prevErrCount || (c.Failed() && !prevFailed):
			node.status = model.StepFailed
		default:
			node.status = model.StepPassed
		}
		c.col.mu.Unlock()
		if r != nil {
			panic(r)
		}
	}()
	fn()
	finished = true
}

// Note records a deterministic plain-text note on the active claim.
// In parameterized claims using [C.Case], call Note on the sub-case handle;
// calling Note on the parent handle before or after [C.Case] fails the test.
func (c *C) Note(text string) {
	c.Helper()
	if !c.isCase && c.hasCases.Load() {
		c.col.harvestText(text)
		c.Error("claims.Note: called on parent *claims.C after c.Case; use the sub-case *claims.C handle instead")
		return
	}
	c.col.addNote(text)
}

// Record records a deterministic key-value fact on the active claim.
// Sensitive keys and MaskedValue inputs are redacted automatically.
// In parameterized claims using [C.Case], call Record on the sub-case handle;
// calling Record on the parent handle before or after [C.Case] fails the test.
// Use [C.Redact] to register shared secrets on the parent handle before [C.Case].
func (c *C) Record(key string, value any) {
	c.Helper()
	if !c.isCase && c.hasCases.Load() {
		c.col.harvestEntry(key, value)
		c.Error("claims.Record: called on parent *claims.C after c.Case; use the sub-case *claims.C handle instead")
		return
	}
	if err := c.col.addRecord(key, value); err != nil {
		c.fatalMisuse(fmt.Sprintf("claims.Record(%q): %v", key, err))
	}
}

// Redact registers sensitive values for scrubbing across logs, output streams,
// notes, steps, records, reasons, and subsequent sub-cases without emitting a
// record entry.
//
// Each argument is traversed up to depth 6, 256 nodes, 64 KiB of text or bytes,
// and 64 lines. Exceeding any bound fails the test loudly so secrets are never
// dropped silently; pass individual secret values instead. Register secrets that
// appear in [Case.Name] (or unmasked [Case.Params] and [Case.Tags]) on the
// parent handle before calling [C.Case] so go test subtest names stay scrubbed.
func (c *C) Redact(values ...any) {
	c.Helper()
	if c.col.redact(values...) {
		c.fatalMisuse("claims.Redact: value exceeded secret-harvesting depth, node, byte, or line limit; pass individual secret values instead")
	}
}

// Case executes a parameterized sub-case under the active claim test.
// Each sub-case emits its own claim event, so record steps, notes, and facts on
// the sub-case handle (`sub`). Calling [C.Step], [C.Note], or [C.Record] on the
// parent handle before or after Case fails the test; use [C.Redact] before Case
// for shared secrets (including any secret appearing in Case.Name) and
// [C.TempDir] or [C.ArtifactDir] for shared temp paths.
func (c *C) Case(cs Case, fn func(sub *C)) {
	c.Helper()
	if c.todoMode() {
		c.fatalMisuse("claims.Case: cannot call Case inside a top-level Todo claim; mark individual cases with Status: claims.Todo")
		return
	}
	if c.isCase {
		c.Fatal("claims.Case: nested cases are not supported")
	}
	if c.col.hasEvidence() {
		harvestCaseParamSecrets(c, cs.Params)
		c.Fatal("claims.Case: cannot call Case after parent Step, Note, or Record; record evidence on sub-cases or use c.Redact for shared secrets")
	}

	caseStatus := model.DeclaredImplemented
	if cs.Status != "" {
		st, err := normalizeDeclaredStatus(cs.Status)
		if err != nil {
			harvestCaseParamSecrets(c, cs.Params)
			c.Fatalf("claims.Case(%q): %v", cs.Name, err)
		}
		caseStatus = st
	}
	if fn == nil && caseStatus != model.DeclaredSkipped {
		harvestCaseParamSecrets(c, cs.Params)
		c.Fatalf("claims.Case(%q): callback fn is required", cs.Name)
	}
	reason := c.reason
	if cs.Reason != "" {
		reason = cs.Reason
	}

	normParams, paramSecrets, err := normalizeParams(cs.Params, c.col.scrubber)
	if err != nil {
		c.col.addSecrets(paramSecrets)
		c.Fatalf("claims.Case(%q): %v", cs.Name, err)
	}
	mergedSecrets := c.col.snapshotSecrets()
	maps.Copy(mergedSecrets, paramSecrets)
	tags := sanitize.SanitizeTags(mergeTags(c.tags, cs.Tags), c.col.scrubber, sanitize.MaxRawCaptureLen, mergedSecrets)

	name := sanitize.SanitizeSingleLine(cs.Name, c.col.scrubber, maxCaseSubtestNameLen, mergedSecrets)
	if name == "" {
		name = formatParamName(sanitize.ScrubJSONMap(normParams, mergedSecrets, c.col.scrubber, sanitize.MaxStringLen))
	}
	name = strings.TrimSpace(sanitize.ClipUTF8(name, maxCaseSubtestNameLen))
	if name == "" {
		name = "case"
	}

	c.hasCases.Store(true)
	c.t.Run(name, func(subT *testing.T) {
		subT.Helper()
		subCol := newCollector(c.col.scrubber.Clone(), mergedSecrets)
		sub := &C{
			testingTB:      subT,
			t:              subT,
			col:            subCol,
			meta:           c.meta,
			params:         normParams,
			declaredStatus: caseStatus,
			baseStatus:     c.baseStatus,
			reason:         reason,
			tags:           tags,
			caseName:       cs.Name,
			isCase:         true,
		}
		runClaimBody(subT, sub, true, fn)
	})
}

func (c *C) todoMode() bool {
	return c.declaredStatus == model.DeclaredTodo
}

func (c *C) fatalMisuse(msg string) {
	c.Helper()
	if c.todoMode() {
		c.todoMu.Lock()
		if c.todoMisuse == "" {
			c.todoMisuse = msg
		}
		c.todoMu.Unlock()
		runtime.Goexit()
	}
	c.Fatal(msg)
}

func (c *C) recordFailMsg(msg string) {
	if c.todoMode() {
		c.todoMu.Lock()
		c.todoFailed = true
		if c.todoErr == "" && strings.TrimSpace(msg) != "" {
			c.todoErr = strings.TrimSpace(msg)
		}
		c.todoMu.Unlock()
	}
	c.col.recordError(msg)
}

func (c *C) recordSkipMsg(msg string) {
	if c.todoMode() {
		c.todoMu.Lock()
		c.todoSkipped = true
		c.todoMu.Unlock()
	}
	c.col.recordSkip(msg)
}

func (c *C) scrubTestMessage(msg string) string {
	return sanitize.ScrubTextMultiline(msg, c.col.scrubber, c.col.snapshotSecrets())
}

func harvestCaseParamSecrets(c *C, params Params) {
	if len(params) == 0 {
		return
	}
	paramSecrets := make(map[string]struct{})
	for k, v := range params {
		sanitize.HarvestSecrets(v, paramSecrets, k, unwrapMaskedValue)
	}
	c.col.addSecrets(paramSecrets)
}
