package claims

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/sanitize"
)

const (
	maxOutputLineBuf    = 8192
	maxPendingDSNWindow = maxOutputLineBuf
	minOutputOverlap    = 256
)

// C is the testing.TB-compatible handle passed to claim test callbacks.
type C struct {
	testing.TB

	t              *testing.T
	col            *collector
	meta           claimMeta
	params         map[string]any
	declaredStatus model.DeclaredStatus
	baseStatus     model.DeclaredStatus
	reason         string
	tags           []string
	isCase         bool
	hasCases       bool
	todoMu         sync.Mutex
	todoCtx        context.Context //nolint:containedctx // implements testing.TB.Context() cancellation lifecycle before Todo cleanups drain
	todoFailed     bool
	todoSkipped    bool
	todoMisuse     string
	todoCleanups   []func()
	todoErr        string
	outMu          sync.Mutex
	outWriter      *scrubbingWriter
}

// Log records a scrubbed message to the underlying testing.TB.
func (c *C) Log(args ...any) {
	c.Helper()
	c.TB.Log(c.scrubTestMessage(fmt.Sprint(args...)))
}

// Logf records a scrubbed formatted message to the underlying testing.TB.
func (c *C) Logf(format string, args ...any) {
	c.Helper()
	c.TB.Log(c.scrubTestMessage(fmt.Sprintf(format, args...)))
}

// Error marks the claim as failed and logs args.
func (c *C) Error(args ...any) {
	c.Helper()
	msg := fmt.Sprint(args...)
	c.recordFailMsg(msg)
	if c.todoMode() {
		return
	}
	c.TB.Error(c.scrubTestMessage(msg))
}

// Errorf marks the claim as failed and logs the formatted message.
func (c *C) Errorf(format string, args ...any) {
	c.Helper()
	msg := fmt.Sprintf(format, args...)
	c.recordFailMsg(msg)
	if c.todoMode() {
		return
	}
	c.TB.Error(c.scrubTestMessage(msg))
}

// Fail marks the claim as failed.
func (c *C) Fail() {
	c.Helper()
	c.recordFailMsg("claim failed")
	if c.todoMode() {
		return
	}
	c.TB.Fail()
}

// FailNow marks the claim as failed and aborts execution of the current claim goroutine.
func (c *C) FailNow() {
	c.Helper()
	c.recordFailMsg("claim failed")
	if c.todoMode() {
		runtime.Goexit()
	}
	c.TB.FailNow()
}

// Fatal marks the claim as failed, logs args, and aborts execution.
func (c *C) Fatal(args ...any) {
	c.Helper()
	msg := fmt.Sprint(args...)
	c.recordFailMsg(msg)
	if c.todoMode() {
		runtime.Goexit()
	}
	c.TB.Fatal(c.scrubTestMessage(msg))
}

// Fatalf marks the claim as failed, logs the formatted message, and aborts execution.
func (c *C) Fatalf(format string, args ...any) {
	c.Helper()
	msg := fmt.Sprintf(format, args...)
	c.recordFailMsg(msg)
	if c.todoMode() {
		runtime.Goexit()
	}
	c.TB.Fatal(c.scrubTestMessage(msg))
}

// Failed reports whether the claim has failed.
func (c *C) Failed() bool {
	if c.todoMode() {
		c.todoMu.Lock()
		defer c.todoMu.Unlock()
		return c.todoFailed
	}
	return c.TB.Failed()
}

// Skip marks the claim as skipped, logs args, and aborts execution.
func (c *C) Skip(args ...any) {
	c.Helper()
	msg := fmt.Sprint(args...)
	c.recordSkipMsg(msg)
	if c.todoMode() {
		runtime.Goexit()
	}
	c.TB.Skip(c.scrubTestMessage(msg))
}

// Skipf marks the claim as skipped, logs the formatted message, and aborts execution.
func (c *C) Skipf(format string, args ...any) {
	c.Helper()
	msg := fmt.Sprintf(format, args...)
	c.recordSkipMsg(msg)
	if c.todoMode() {
		runtime.Goexit()
	}
	c.TB.Skip(c.scrubTestMessage(msg))
}

// SkipNow marks the claim as skipped and aborts execution.
func (c *C) SkipNow() {
	c.Helper()
	c.recordSkipMsg("skipped")
	if c.todoMode() {
		runtime.Goexit()
	}
	c.TB.SkipNow()
}

// Skipped reports whether the claim has been skipped.
func (c *C) Skipped() bool {
	if c.todoMode() {
		c.todoMu.Lock()
		defer c.todoMu.Unlock()
		return c.todoSkipped
	}
	return c.TB.Skipped()
}

// Cleanup registers a function to run when the claim completes (LIFO order).
func (c *C) Cleanup(f func()) {
	if c.todoMode() {
		c.todoMu.Lock()
		c.todoCleanups = append(c.todoCleanups, f)
		c.todoMu.Unlock()
		return
	}
	c.TB.Cleanup(f)
}

// Context returns a context canceled before cleanups run, including in Todo mode.
func (c *C) Context() context.Context {
	if c.todoMode() {
		c.todoMu.Lock()
		ctx := c.todoCtx
		c.todoMu.Unlock()
		if ctx != nil {
			return ctx
		}
	}
	return c.TB.Context()
}

// Attr records a scrubbed test attribute while rejecting reserved go-claims keys.
func (c *C) Attr(key, value string) {
	c.Helper()
	if key == model.AttrName || key == model.AttrPartName {
		c.fatalMisuse("claims.Attr: reserved attribute key " + key)
		return
	}
	c.TB.Attr(c.scrubTestMessage(key), c.scrubTestMessage(value))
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
	dir := c.TB.TempDir()
	c.col.scrubber.AddTempDir(dir)
	return dir
}

// ArtifactDir returns a per-test artifact directory and registers it for deterministic path scrubbing.
func (c *C) ArtifactDir() string {
	c.Helper()
	dir := c.TB.ArtifactDir()
	c.col.scrubber.AddTempDir(dir)
	return dir
}

// Output returns a writer to the test output stream that scrubs harvested secrets and local paths.
func (c *C) Output() io.Writer {
	c.outMu.Lock()
	defer c.outMu.Unlock()
	if c.outWriter == nil {
		w := &scrubbingWriter{c: c, w: c.TB.Output()}
		c.outWriter = w
		c.Cleanup(w.flush)
	}
	return c.outWriter
}

type scrubbingWriter struct {
	mu        sync.Mutex
	c         *C
	w         io.Writer
	buf       []byte
	inLongDSN bool
}

func isDSNUserinfoTerminator(r rune) bool {
	switch r {
	case '@', ' ', '\t', '\r', '\n', '/', '?', '#', '"', '\'', '<', '>', '\\', '`':
		return true
	default:
		return false
	}
}

func isASCIISchemeLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIISchemeChar(b byte) bool {
	return isASCIISchemeLetter(b) || (b >= '0' && b <= '9') || b == '+' || b == '-' || b == '.'
}

func findPendingDSN(scrubbed string, cut int) (schemeStart, sep int, ok bool) {
	searchEnd := len(scrubbed)
	for searchEnd > 0 {
		idx := strings.LastIndex(scrubbed[:searchEnd], "://")
		if idx <= 0 {
			return 0, 0, false
		}
		start := idx
		for start > 0 && isASCIISchemeChar(scrubbed[start-1]) {
			start--
		}
		for start < idx && !isASCIISchemeLetter(scrubbed[start]) {
			start++
		}
		if start == idx || start >= cut {
			searchEnd = idx
			continue
		}
		if idx+3 < len(scrubbed) && strings.IndexFunc(scrubbed[idx+3:], isDSNUserinfoTerminator) != -1 {
			searchEnd = idx
			continue
		}
		return start, idx, true
	}
	return 0, 0, false
}

func (s *scrubbingWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	origLen := len(p)
	if s.inLongDSN {
		idx := bytes.IndexFunc(p, isDSNUserinfoTerminator)
		if idx < 0 {
			return origLen, nil
		}
		s.inLongDSN = false
		p = p[idx:]
	}
	s.buf = append(s.buf, p...)
	if idx := bytes.LastIndexByte(s.buf, '\n'); idx >= 0 {
		chunk := string(s.buf[:idx+1])
		s.buf = append(s.buf[:0], s.buf[idx+1:]...)
		if err := s.flushChunkLocked(chunk); err != nil {
			return 0, err
		}
	}
	overlap := s.overlapLen()
	if len(s.buf) > max(maxOutputLineBuf, overlap*2) {
		return s.flushOverflowLocked(origLen, overlap)
	}
	return origLen, nil
}

func (s *scrubbingWriter) flushOverflowLocked(origLen, overlap int) (int, error) {
	// Scrub complete matches on the full buffer before splitting so secrets, DSNs,
	// and paths straddling the cut boundary never leak across adjacent chunks.
	scrubbed := sanitize.ScrubTextMultilineComplete(string(s.buf), s.c.col.scrubber, s.c.col.snapshotSecrets())
	if len(scrubbed) <= overlap {
		s.buf = append(s.buf[:0], scrubbed...)
		return origLen, nil
	}
	cut := len(sanitize.ClipUTF8(scrubbed, len(scrubbed)-overlap))
	if schemeStart, sep, pending := findPendingDSN(scrubbed, cut); pending {
		if len(scrubbed)-schemeStart > maxPendingDSNWindow {
			if _, err := io.WriteString(s.w, scrubbed[:sep+3]+sanitize.RedactedPlaceholder); err != nil {
				return 0, err
			}
			s.buf = s.buf[:0]
			s.inLongDSN = true
			return origLen, nil
		}
		cut = schemeStart
	}
	if cut <= 0 {
		s.buf = append(s.buf[:0], scrubbed...)
		return origLen, nil
	}
	if _, err := io.WriteString(s.w, scrubbed[:cut]); err != nil {
		return 0, err
	}
	s.buf = append(s.buf[:0], scrubbed[cut:]...)
	return origLen, nil
}

func (s *scrubbingWriter) overlapLen() int {
	overlap := max(minOutputOverlap, s.c.col.scrubber.MaxPrefixLen())
	for sec := range s.c.col.snapshotSecrets() {
		overlap = max(overlap, len(sec))
	}
	return overlap
}

func (s *scrubbingWriter) flushChunkLocked(chunk string) error {
	if chunk == "" {
		return nil
	}
	_, err := io.WriteString(s.w, s.c.scrubTestMessage(chunk))
	return err
}

func (s *scrubbingWriter) flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.buf) == 0 {
		return
	}
	chunk := string(s.buf)
	s.buf = s.buf[:0]
	_ = s.flushChunkLocked(chunk)
}

// Step records a named, optionally nested execution step inside the active claim.
// In parameterized claims using [C.Case], call Step on the sub-case handle so it
// is recorded on that case's event.
func (c *C) Step(title string, fn func()) {
	c.Helper()
	if fn == nil {
		c.fatalMisuse("claims.Step: callback fn is required")
		return
	}
	raw := sanitize.ClipUTF8(title, sanitize.MaxRawCaptureLen)

	c.col.mu.Lock()
	if c.col.stepCount >= maxStepsPerCase {
		c.col.stepsTruncated = true
		c.col.mu.Unlock()
		fn()
		return
	}
	if len(c.col.stepStack) >= maxStepDepth {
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
// In parameterized claims using [C.Case], call Note on the sub-case handle so it
// is recorded on that case's event.
func (c *C) Note(text string) {
	c.col.addNote(text)
}

// Record records a deterministic key-value fact on the active claim.
// Sensitive keys and MaskedValue inputs are redacted automatically.
// In parameterized claims using [C.Case], call Record on the sub-case handle so
// facts are emitted; secrets harvested on the parent still propagate into sub-cases.
func (c *C) Record(key string, value any) {
	c.Helper()
	if err := c.col.addRecord(key, value); err != nil {
		c.fatalMisuse(fmt.Sprintf("claims.Record(%q): %v", key, err))
	}
}

// Case executes a parameterized sub-case under the active claim test.
// Each sub-case emits its own claim event, so record steps, notes, and facts on
// the sub-case handle (`sub`); parent steps, notes, and records are not emitted
// on success (harvested parent secrets and TempDir paths still propagate to sub-cases).
func (c *C) Case(cs Case, fn func(sub *C)) {
	c.Helper()
	if c.todoMode() {
		c.fatalMisuse("claims.Case: cannot call Case inside a top-level Todo claim; mark individual cases with Status: claims.Todo")
		return
	}
	if c.isCase {
		c.Fatal("claims.Case: nested cases are not supported")
	}

	caseStatus := c.declaredStatus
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

	name := sanitize.SanitizeSingleLine(cs.Name, c.col.scrubber, sanitize.MaxStringLen, mergedSecrets)
	if name == "" {
		name = formatParamName(sanitize.ScrubJSONMap(normParams, mergedSecrets, c.col.scrubber, sanitize.MaxStringLen))
	}

	c.hasCases = true
	c.t.Run(name, func(subT *testing.T) {
		subT.Helper()
		subCol := newCollector(c.col.scrubber.Clone(), mergedSecrets)
		sub := &C{
			TB:             subT,
			t:              subT,
			col:            subCol,
			meta:           c.meta,
			params:         normParams,
			declaredStatus: caseStatus,
			baseStatus:     c.baseStatus,
			reason:         reason,
			tags:           tags,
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
