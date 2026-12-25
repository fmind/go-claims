package claims

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/runner"
	"github.com/fmind/go-claims/internal/sanitize"
)

var defaultVersion = "0.0.0-dev"

// Version returns the normalized module version without a leading "v" prefix.
func Version() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		if info.Main.Path == runner.ModulePath && info.Main.Version != "" && info.Main.Version != "(devel)" {
			return strings.TrimPrefix(info.Main.Version, "v")
		}
		for _, dep := range info.Deps {
			if dep.Path == runner.ModulePath && dep.Version != "" && dep.Version != "(devel)" {
				return strings.TrimPrefix(dep.Version, "v")
			}
		}
	}
	return strings.TrimPrefix(defaultVersion, "v")
}

// Status represents a claim's declared lifecycle status.
// Both the zero value ("") and Implemented denote an active claim.
type Status string

const (
	// Implemented is the default active claim status (the zero value "" is also accepted).
	Implemented Status = "implemented"
	//nolint:godox // Todo is the exported Status constant name
	// Todo marks a planned claim that runs as a strict expected failure.
	Todo Status = "todo"
	// Skipped marks deferred behavior without executing the test body.
	Skipped Status = "skipped"
)

// Params holds deterministic key-value parameters for a parameterized claim case.
type Params map[string]any

// MaskedValue wraps a sensitive value so it always renders as "***" and scrubs matching text.
type MaskedValue struct {
	raw any
}

// Mask wraps a sensitive value so it renders as "***" and scrubs errors, notes, steps, and params.
func Mask(v any) MaskedValue {
	return MaskedValue{raw: v}
}

func unwrapMaskedValue(v any) (any, bool) {
	switch m := v.(type) {
	case MaskedValue:
		return m.raw, true
	case *MaskedValue:
		if m == nil {
			return nil, true
		}
		return m.raw, true
	default:
		return nil, false
	}
}

// String always returns "***" so fmt formatting never leaks secrets.
func (m MaskedValue) String() string {
	return sanitize.RedactedPlaceholder
}

// GoString always returns a redacted representation.
func (m MaskedValue) GoString() string {
	return `MaskedValue("***")`
}

// MarshalText always emits "***" so text and JSON encoders never expose secrets or empty objects.
func (m MaskedValue) MarshalText() ([]byte, error) {
	return []byte(sanitize.RedactedPlaceholder), nil
}

// Module defines report-level metadata shared across claims in a test file.
type Module struct {
	Slug        string
	Title       string
	Description string
}

// Section optionally groups related claims inside a module report.
type Section struct {
	Title       string
	Description string
}

// Spec declares metadata for a single behavioral claim test.
type Spec struct {
	Module      Module
	Section     Section
	ID          string
	Title       string
	Description string
	Status      Status
	Reason      string
	Tags        []string
}

// Case configures one sub-case inside a parameterized claim test.
type Case struct {
	Name   string
	Params Params
	Status Status
	Reason string
	Tags   []string
}

type claimMeta struct {
	moduleSlug  string
	moduleTitle string
	moduleDesc  string
	section     *string
	sectionDesc string
	claimID     string
	idExplicit  bool
	title       string
	summary     string
	source      *model.SourceLocation
	qualname    string
}

func normalizeDeclaredStatus(s Status) (model.DeclaredStatus, error) {
	switch s {
	case "", Implemented:
		return model.DeclaredImplemented, nil
	case Todo:
		return model.DeclaredTodo, nil
	case Skipped:
		return model.DeclaredSkipped, nil
	default:
		return "", fmt.Errorf("invalid claim status %q; expected \"\", \"implemented\", \"todo\", or \"skipped\"", s)
	}
}

// Test executes a black-box behavioral claim test under m, filling empty Spec.Module fields from m.
func (m Module) Test(t *testing.T, spec Spec, fn func(c *C)) {
	t.Helper()
	if spec.Module.Slug == "" {
		spec.Module.Slug = m.Slug
	}
	if spec.Module.Title == "" {
		spec.Module.Title = m.Title
	}
	if spec.Module.Description == "" {
		spec.Module.Description = m.Description
	}
	runTest(t, spec, fn, 2)
}

// Test executes a black-box behavioral claim test and emits a redacted testing.TB.Attr event.
func Test(t *testing.T, spec Spec, fn func(c *C)) {
	t.Helper()
	runTest(t, spec, fn, 2)
}

func runTest(t *testing.T, spec Spec, fn func(c *C), callerSkip int) {
	t.Helper()

	if strings.TrimSpace(spec.Title) == "" {
		t.Fatal("claims.Test: Spec.Title is required")
	}
	if strings.TrimSpace(spec.Module.Title) == "" {
		t.Fatal("claims.Test: Spec.Module.Title is required")
	}
	declared, err := normalizeDeclaredStatus(spec.Status)
	if err != nil {
		t.Fatalf("claims.Test: %v", err)
	}
	if fn == nil && declared != model.DeclaredSkipped {
		t.Fatal("claims.Test: callback fn is required")
	}

	callerFile, callerLine, ok := resolveCallerFrame(callerSkip)
	if !ok {
		t.Fatal("claims.Test: failed to determine caller source location")
	}
	repoRoot, relSource := resolveSourceLocation(callerFile)
	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{
		RepoRoot: repoRoot,
	})

	if sanitize.HasUnsafeUnicode(relSource) {
		t.Fatalf("claims.Test: source path %q contains unsafe Unicode", relSource)
	}

	modSlug := spec.Module.Slug
	if modSlug == "" {
		modSlug, err = sanitize.DeriveModuleSlug(filepath.Base(callerFile))
		if err != nil {
			t.Fatalf("claims.Test: %v", err)
		}
	} else {
		modSlug = strings.ToLower(strings.TrimSpace(modSlug))
		if !sanitize.ValidSlugRe.MatchString(modSlug) || sanitize.IsReservedSlug(modSlug) {
			t.Fatalf("claims.Test: invalid or reserved module slug %q", modSlug)
		}
	}

	topTestName := topLevelTestName(t.Name())
	claimID := spec.ID
	idExplicit := claimID != ""
	if idExplicit {
		if !sanitize.ValidIDRe.MatchString(claimID) {
			t.Fatalf("claims.Test: invalid claim ID %q", claimID)
		}
	} else {
		claimID, err = sanitize.DeriveClaimID(modSlug, spec.Section.Title, topTestName)
		if err != nil {
			t.Fatalf("claims.Test: %v", err)
		}
	}

	var secPtr *string
	secDesc := ""
	if strings.TrimSpace(spec.Section.Title) != "" {
		s := sanitize.SanitizeHeadingText(spec.Section.Title, scrubber, sanitize.MaxStringLen)
		if s == "" {
			t.Fatal("claims.Test: Spec.Section.Title is empty after sanitization")
		}
		secPtr = &s
		secDesc = sanitize.SanitizeDocstring(spec.Section.Description, scrubber)
	}

	modTitle := sanitize.SanitizeHeadingText(spec.Module.Title, scrubber, sanitize.MaxStringLen)
	if modTitle == "" {
		t.Fatal("claims.Test: Spec.Module.Title is empty after sanitization")
	}
	title := sanitize.SanitizeHeadingText(spec.Title, scrubber, sanitize.MaxStringLen)
	if title == "" {
		t.Fatal("claims.Test: Spec.Title is empty after sanitization")
	}

	meta := claimMeta{
		moduleSlug:  modSlug,
		moduleTitle: modTitle,
		moduleDesc:  sanitize.SanitizeDocstring(spec.Module.Description, scrubber),
		section:     secPtr,
		sectionDesc: secDesc,
		claimID:     claimID,
		idExplicit:  idExplicit,
		title:       title,
		summary:     sanitize.SanitizeDocstring(spec.Description, scrubber),
		source:      &model.SourceLocation{Path: relSource, Line: callerLine},
		qualname:    t.Name(),
	}

	col := newCollector(scrubber, nil)
	c := &C{
		TB:             t,
		t:              t,
		col:            col,
		meta:           meta,
		params:         map[string]any{},
		declaredStatus: declared,
		baseStatus:     declared,
		reason:         spec.Reason,
		tags:           sanitize.SanitizeTags(spec.Tags, scrubber, sanitize.MaxRawCaptureLen, nil),
	}

	runClaimBody(t, c, false, fn)
}

func scrubFallbackReason(c *C, reason, fallback string) string {
	clean := sanitize.SanitizeSingleLine(reason, c.col.scrubber, sanitize.MaxStringLen, c.col.snapshotSecrets())
	if clean == "" {
		return fallback
	}
	return clean
}

func runClaimBody(t *testing.T, c *C, isSubCase bool, fn func(c *C)) {
	t.Helper()

	if c.declaredStatus == model.DeclaredSkipped {
		reason := c.reason
		if reason == "" {
			reason = "skipped"
		}
		emitEvent(t, c, model.StatusSkipped, reason)
		t.Skip(scrubFallbackReason(c, reason, "skipped"))
		return
	}

	if c.declaredStatus == model.DeclaredTodo {
		status, reason := runTodoIsolated(c, fn)
		emitEvent(t, c, status, reason)
		if status == model.StatusBroken {
			t.Fatal(scrubFallbackReason(c, reason, "claim failed"))
		}
		return
	}

	t.Cleanup(func() {
		// If this claim spawned sub-cases via c.Case, each sub-case emitted its own event.
		// Still emit a broken event when the parent body itself failed (e.g. second-case validation or parent Fatal).
		if !isSubCase && c.hasCases {
			c.col.mu.Lock()
			parentFailed := c.col.failed
			firstErr := c.col.firstErr
			c.col.mu.Unlock()
			if parentFailed {
				if firstErr == "" {
					firstErr = "claim failed"
				}
				emitEvent(t, c, model.StatusBroken, firstErr)
			}
			return
		}
		status, reason := foldImplementedOutcome(t, c)
		emitEvent(t, c, status, reason)
	})
	finished := false
	defer func() {
		if r := recover(); r != nil {
			c.col.recordError("panic: " + fmt.Sprint(r))
			panic(r)
		}
		c.col.mu.Lock()
		colSkipped := c.col.skipped
		c.col.mu.Unlock()
		if !finished && !t.Skipped() && !colSkipped {
			c.col.recordError("claim failed")
		}
	}()
	fn(c)
	finished = true
}

func runTodoIsolated(c *C, fn func(c *C)) (model.ClaimStatus, string) {
	var panicked bool
	todoCtx, todoCancel := context.WithCancel(c.TB.Context())
	defer todoCancel()
	c.todoMu.Lock()
	c.todoCtx = todoCtx
	c.todoMu.Unlock()

	done := make(chan struct{})

	go func() {
		defer close(done)
		defer func() {
			// Cancel c.Context() before draining Todo cleanups to match testing.TB.Context().
			todoCancel()
			// Drain cleanups LIFO in isolated goroutines so Fatal/Goexit in one
			// cleanup never aborts earlier cleanups and nested cleanups still execute.
			for {
				c.todoMu.Lock()
				n := len(c.todoCleanups)
				if n == 0 {
					c.todoMu.Unlock()
					return
				}
				cleanup := c.todoCleanups[n-1]
				c.todoCleanups = c.todoCleanups[:n-1]
				c.todoMu.Unlock()

				cdone := make(chan struct{})
				go func() {
					defer close(cdone)
					defer func() {
						if cr := recover(); cr != nil {
							c.recordFailMsg(fmt.Sprint(cr))
						}
					}()
					cleanup()
				}()
				<-cdone
			}
		}()
		defer func() {
			if r := recover(); r != nil {
				panicked = true
				c.recordFailMsg(fmt.Sprint(r))
			}
		}()
		fn(c)
	}()
	<-done

	c.todoMu.Lock()
	misuse := c.todoMisuse
	failed := c.todoFailed || panicked
	skipped := c.todoSkipped
	errMsg := c.todoErr
	c.todoMu.Unlock()

	if misuse != "" {
		return model.StatusBroken, misuse
	}
	if skipped {
		return model.StatusBroken, "todo claim must not call Skip; use Status: claims.Skipped instead"
	}
	if !failed {
		return model.StatusBroken, "todo claim unexpectedly passed; remove Status: claims.Todo"
	}
	if c.reason != "" {
		return model.StatusTodo, c.reason
	}
	if errMsg != "" {
		return model.StatusTodo, errMsg
	}
	return model.StatusTodo, "todo"
}

func foldImplementedOutcome(t *testing.T, c *C) (model.ClaimStatus, string) {
	t.Helper()
	c.col.mu.Lock()
	firstErr := c.col.firstErr
	firstSkip := c.col.firstSkip
	colFailed := c.col.failed
	colSkipped := c.col.skipped
	c.col.mu.Unlock()

	switch {
	case t.Failed() || colFailed:
		if firstErr != "" {
			return model.StatusBroken, firstErr
		}
		return model.StatusBroken, "claim failed"
	case t.Skipped() || colSkipped:
		if firstSkip != "" {
			return model.StatusSkipped, firstSkip
		}
		if c.reason != "" {
			return model.StatusSkipped, c.reason
		}
		return model.StatusSkipped, "skipped"
	default:
		return model.StatusImplemented, ""
	}
}

func emitEvent(t *testing.T, c *C, status model.ClaimStatus, rawReason string) {
	t.Helper()
	secrets := c.col.snapshotSecrets()
	scrubber := c.col.scrubber

	var reasonPtr *string
	if rawReason != "" {
		clean := sanitize.SanitizeSingleLine(rawReason, scrubber, sanitize.MaxStringLen, secrets)
		if clean != "" {
			reasonPtr = &clean
		}
	}

	ev := model.WireEvent{
		BaseDeclaredStatus: c.baseStatus,
		ClaimID:            c.meta.claimID,
		DeclaredStatus:     c.declaredStatus,
		IDExplicit:         c.meta.idExplicit,
		IsParametrized:     c.isCase,
		ModuleDescription:  c.meta.moduleDesc,
		ModuleSlug:         c.meta.moduleSlug,
		ModuleTitle:        c.meta.moduleTitle,
		Params:             sanitize.ScrubJSONMap(c.params, secrets, scrubber, sanitize.MaxStringLen),
		Qualname:           c.meta.qualname,
		Reason:             reasonPtr,
		Records:            c.col.freezeRecords(),
		Section:            c.meta.section,
		SectionDescription: c.meta.sectionDesc,
		Source:             c.meta.source,
		Status:             status,
		Steps:              c.col.freezeSteps(),
		Summary:            c.meta.summary,
		Tags:               sanitize.SanitizeTags(c.tags, scrubber, 64, secrets),
		Title:              c.meta.title,
	}

	payload, err := json.Marshal(ev, json.Deterministic(true), jsontext.EscapeForHTML(false))
	if err != nil {
		t.Errorf("claims: marshal claim event: %v", err)
		return
	}
	// Strip any stray CR/LF defensively because testing.TB.Attr forbids newlines.
	cleanPayload := strings.NewReplacer("\r", " ", "\n", " ").Replace(string(payload))
	// Keep every `=== ATTR` line safely under Go's 4096-byte test2json lineBuffer limit.
	const maxAttrLine = 3800
	maxSingle := maxAttrLine - len(t.Name()) - len(model.AttrName) - 20
	if len(cleanPayload) <= maxSingle {
		t.Attr(model.AttrName, cleanPayload)
		return
	}
	chunkSize := min(3072, max(256, maxAttrLine-len(t.Name())-len(model.AttrPartName)-32))
	var chunks []string
	for rest := cleanPayload; rest != ""; {
		chunk := sanitize.ClipUTF8(rest, chunkSize)
		if chunk == "" {
			chunk = rest
		}
		chunks = append(chunks, chunk)
		rest = rest[len(chunk):]
	}
	for i, chunk := range chunks {
		t.Attr(model.AttrPartName, fmt.Sprintf("%d/%d:%s", i+1, len(chunks), chunk))
	}
}

func normalizeEntry(key string, value any, scrubber *sanitize.PathScrubber, secrets map[string]struct{}) (cleanKey string, normVal any, ok bool, err error) {
	cleanKey = sanitize.SanitizeSingleLine(key, scrubber, sanitize.MaxRawCaptureLen, nil)
	if cleanKey == "" {
		sanitize.HarvestSecrets(value, secrets, key, unwrapMaskedValue)
		return "", nil, false, nil
	}
	forceMask := sanitize.ShouldMaskEntry(key, value, unwrapMaskedValue)
	normVal, err = sanitize.NormalizeValue(value, scrubber, forceMask, secrets, sanitize.MaxRawCaptureLen, unwrapMaskedValue)
	if err != nil {
		sanitize.HarvestSecrets(value, secrets, key, unwrapMaskedValue)
		return "", nil, false, err
	}
	return cleanKey, normVal, true, nil
}

func normalizeParams(params Params, scrubber *sanitize.PathScrubber) (map[string]any, map[string]struct{}, error) {
	out := make(map[string]any, len(params))
	secrets := make(map[string]struct{})
	var firstErr error
	for _, k := range slices.Sorted(maps.Keys(params)) {
		raw := params[k]
		if firstErr != nil {
			sanitize.HarvestSecrets(raw, secrets, k, unwrapMaskedValue)
			continue
		}
		cleanKey, norm, ok, err := normalizeEntry(k, raw, scrubber, secrets)
		if err != nil {
			firstErr = fmt.Errorf("param %q: %w", k, err)
			continue
		}
		if ok {
			out[cleanKey] = norm
		}
	}
	if firstErr != nil {
		return nil, secrets, firstErr
	}
	return out, secrets, nil
}

func mergeTags(base, extra []string) []string {
	merged := make([]string, 0, len(base)+len(extra))
	merged = append(merged, base...)
	merged = append(merged, extra...)
	return merged
}

func formatParamName(params map[string]any) string {
	if len(params) == 0 {
		return "case"
	}
	keys := slices.Sorted(maps.Keys(params))
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + sanitize.FormatValueDisplay(params[k])
	}
	return strings.Join(parts, ",")
}

func topLevelTestName(full string) string {
	top, _, _ := strings.Cut(full, "/")
	return top
}

var (
	repoRootCache sync.Map // map[string]string
	modPathCache  sync.Map // map[string]string
)

func resolveCallerFrame(callerSkip int) (file string, line int, ok bool) {
	var pcs [32]uintptr
	// Add 2 to account for runtime.Callers and resolveCallerFrame itself.
	n := runtime.Callers(callerSkip+2, pcs[:])
	if n == 0 {
		return "", 0, false
	}
	frames := runtime.CallersFrames(pcs[:n])
	firstFile, firstLine, hasFirst := "", 0, false
	for {
		frame, more := frames.Next()
		if frame.Function == "testing.tRunner" {
			break
		}
		if !hasFirst && frame.File != "" {
			firstFile, firstLine, hasFirst = frame.File, frame.Line, true
		}
		if isClaimTestFilename(filepath.ToSlash(frame.File)) {
			return frame.File, frame.Line, true
		}
		if !more {
			break
		}
	}
	if hasFirst {
		return firstFile, firstLine, true
	}
	return "", 0, false
}

func resolveSourceLocation(callerFile string) (repoRoot, relSource string) {
	if filepath.IsAbs(callerFile) {
		repoRoot = findRepoRoot(filepath.Dir(callerFile))
		relSource = filepath.Base(callerFile)
		if repoRoot != "" {
			if rel, err := filepath.Rel(repoRoot, callerFile); err == nil && !strings.HasPrefix(rel, "..") {
				relSource = filepath.ToSlash(rel)
			}
		}
		return repoRoot, relSource
	}

	// Under `go test -trimpath`, runtime.Caller returns a virtual module-relative path.
	slashCaller := filepath.ToSlash(callerFile)
	relSource = filepath.Base(slashCaller)
	wd, err := os.Getwd()
	if err != nil {
		return "", relSource
	}
	repoRoot = findRepoRoot(wd)
	if repoRoot == "" {
		return "", relSource
	}
	if modPath := readModulePath(repoRoot); modPath != "" {
		if trimmed, ok := strings.CutPrefix(slashCaller, modPath+"/"); ok && trimmed != "" {
			return repoRoot, trimmed
		}
	}
	if rel, relErr := filepath.Rel(repoRoot, filepath.Join(wd, filepath.Base(slashCaller))); relErr == nil && !strings.HasPrefix(rel, "..") {
		return repoRoot, filepath.ToSlash(rel)
	}
	return repoRoot, relSource
}

func readModulePath(repoRoot string) string {
	if cached, ok := modPathCache.Load(repoRoot); ok {
		s, _ := cached.(string)
		return s
	}
	root, err := os.OpenRoot(repoRoot)
	if err != nil {
		modPathCache.Store(repoRoot, "")
		return ""
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat("go.mod")
	if err != nil || !info.Mode().IsRegular() {
		modPathCache.Store(repoRoot, "")
		return ""
	}
	f, err := root.Open("go.mod")
	if err != nil {
		modPathCache.Store(repoRoot, "")
		return ""
	}
	defer func() { _ = f.Close() }()
	const maxGoModBytes = 1 << 20
	data, err := io.ReadAll(io.LimitReader(f, maxGoModBytes))
	if err != nil {
		modPathCache.Store(repoRoot, "")
		return ""
	}
	modPath := ""
	for line := range strings.SplitSeq(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		fields := strings.Fields(trimmed)
		if len(fields) >= 2 && fields[0] == "module" {
			modPath = strings.Trim(fields[1], `"`)
			break
		}
	}
	modPathCache.Store(repoRoot, modPath)
	return modPath
}

func findRepoRoot(startDir string) string {
	if cached, ok := repoRootCache.Load(startDir); ok {
		s, _ := cached.(string)
		return s
	}
	cur := startDir
	found := ""
	for {
		if exists(filepath.Join(cur, "go.mod")) || exists(filepath.Join(cur, ".git")) {
			found = cur
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	repoRootCache.Store(startDir, found)
	return found
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
