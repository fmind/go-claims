package claims

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/sanitize"
)

// Version returns the normalized module version without a leading "v" prefix.
func Version() string {
	return model.Version()
}

// Status represents a claim's declared lifecycle status.
// Both the zero value ("") and [Implemented] denote an active claim, [Todo]
// marks a planned claim that runs as a strict expected failure, and [Skipped]
// marks deferred behavior without executing the test body.
type Status string

// Declared claim lifecycle statuses.
const (
	Implemented Status = "implemented"
	Todo        Status = "todo"
	Skipped     Status = "skipped"
)

// Params holds deterministic key-value parameters for a parameterized claim case.
type Params map[string]any //allow:dynamic-map public API for arbitrary parameterized claim inputs

// MaskedValue wraps a sensitive value so it always renders as "***" and scrubs matching text.
type MaskedValue struct {
	secret any
}

// Mask wraps a sensitive value so it renders as "***" and scrubs errors, notes, steps, and params.
func Mask(v any) MaskedValue {
	return MaskedValue{secret: v}
}

func unwrapMaskedValue(v any) (any, bool) {
	switch m := v.(type) {
	case MaskedValue:
		return m.secret, true
	case *MaskedValue:
		if m == nil {
			return nil, true
		}
		return m.secret, true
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
// When Slug is empty, it derives automatically from claim_<domain>_test.go.
type Module struct {
	Slug        string
	Title       string
	Description string
}

// Section groups related claims inside a Module report.
// Construct sections with [Module.Section].
type Section struct {
	module      Module
	title       string
	description string
}

// Section returns a Section bound to m for organizing related claims.
func (m Module) Section(title, description string) Section {
	return Section{
		module:      m,
		title:       title,
		description: description,
	}
}

// Spec declares metadata for a single behavioral claim test.
type Spec struct {
	ID          string
	Title       string
	Description string
	Status      Status
	Reason      string
	Tags        []string
	Requires    []string
}

// Case configures one sub-case inside a parameterized claim test.
// Omit Params when Name already identifies the case, or omit Name when Params
// columns tell the story, to avoid duplicate columns in rendered tables.
// Register any secret appearing in Name (or unmasked Params and Tags) via
// [C.Redact] on the parent handle before calling [C.Case] so go test subtest
// names are scrubbed before the callback runs.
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
	requires    []string
	source      *model.SourceLocation
	repoRoot    string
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

// Test executes a black-box behavioral claim test under m and emits a redacted testing.TB.Attr event.
func (m Module) Test(t *testing.T, spec Spec, fn func(c *C)) {
	t.Helper()
	runTest(t, "claims.Module.Test", m, nil, spec, fn, 2)
}

// Test executes a black-box behavioral claim test under s and emits a redacted testing.TB.Attr event.
func (s Section) Test(t *testing.T, spec Spec, fn func(c *C)) {
	t.Helper()
	if strings.TrimSpace(s.module.Title) == "" {
		t.Fatal("claims.Section.Test: Section must be created with Module.Section (Module.Title is required)")
	}
	if strings.TrimSpace(s.title) == "" {
		t.Fatal("claims.Section.Test: section title is required")
	}
	runTest(t, "claims.Section.Test", s.module, &s, spec, fn, 2)
}

func buildClaimMeta(tName string, mod Module, sec *Section, spec Spec, callerFile string, callerLine int, repoRoot, relSource string, scrubber *sanitize.PathScrubber) (claimMeta, error) {
	if sanitize.HasUnsafeUnicode(relSource) {
		return claimMeta{}, fmt.Errorf("source path %q contains unsafe Unicode", relSource)
	}

	modSlug := mod.Slug
	var err error
	if modSlug == "" {
		modSlug, err = sanitize.DeriveModuleSlug(filepath.Base(callerFile))
		if err != nil {
			return claimMeta{}, err
		}
	} else {
		modSlug = strings.ToLower(strings.TrimSpace(modSlug))
		if !sanitize.ValidSlugRe.MatchString(modSlug) || sanitize.IsReservedSlug(modSlug) {
			return claimMeta{}, fmt.Errorf("invalid or reserved module slug %q", modSlug)
		}
	}

	var secPtr *string
	secTitle := ""
	secDesc := ""
	if sec != nil && strings.TrimSpace(sec.title) != "" {
		s := sanitize.SanitizeHeadingText(sec.title, scrubber, sanitize.MaxStringLen)
		if s == "" {
			return claimMeta{}, errors.New("section title is empty after sanitization")
		}
		secPtr = &s
		secTitle = s
		secDesc = sanitize.SanitizeDocstring(sec.description, scrubber)
	}

	claimID := spec.ID
	idExplicit := claimID != ""
	if idExplicit {
		if !sanitize.ValidIDRe.MatchString(claimID) {
			return claimMeta{}, fmt.Errorf("invalid claim ID %q", claimID)
		}
	} else {
		claimID, err = sanitize.DeriveClaimID(modSlug, secTitle, tName)
		if err != nil {
			return claimMeta{}, err
		}
	}

	modTitle := sanitize.SanitizeHeadingText(mod.Title, scrubber, sanitize.MaxStringLen)
	if modTitle == "" {
		return claimMeta{}, errors.New("Module.Title is empty after sanitization")
	}
	title := sanitize.SanitizeHeadingText(spec.Title, scrubber, sanitize.MaxStringLen)
	if title == "" {
		return claimMeta{}, errors.New("Spec.Title is empty after sanitization")
	}
	requires, err := sanitize.SanitizeRequires(spec.Requires)
	if err != nil {
		return claimMeta{}, err
	}
	if slices.Contains(requires, claimID) {
		return claimMeta{}, fmt.Errorf("claim %q cannot require itself", claimID)
	}

	return claimMeta{
		moduleSlug:  modSlug,
		moduleTitle: modTitle,
		moduleDesc:  sanitize.SanitizeDocstring(mod.Description, scrubber),
		section:     secPtr,
		sectionDesc: secDesc,
		claimID:     claimID,
		idExplicit:  idExplicit,
		title:       title,
		summary:     sanitize.SanitizeDocstring(spec.Description, scrubber),
		requires:    requires,
		source:      &model.SourceLocation{Path: relSource, Line: callerLine},
		repoRoot:    repoRoot,
		qualname:    tName,
	}, nil
}

func runTest(t *testing.T, caller string, mod Module, sec *Section, spec Spec, fn func(c *C), callerSkip int) {
	t.Helper()

	if strings.TrimSpace(spec.Title) == "" {
		t.Fatalf("%s: Spec.Title is required", caller)
	}
	if strings.TrimSpace(mod.Title) == "" {
		t.Fatalf("%s: Module.Title is required", caller)
	}
	declared, err := normalizeDeclaredStatus(spec.Status)
	if err != nil {
		t.Fatalf("%s: %v", caller, err)
	}
	if fn == nil && declared != model.DeclaredSkipped {
		t.Fatalf("%s: callback fn is required", caller)
	}

	callerFile, callerLine, ok := resolveCallerFrame(callerSkip)
	if !ok {
		t.Fatalf("%s: failed to determine caller source location", caller)
	}
	repoRoot, relSource := resolveSourceLocation(callerFile)
	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{
		RepoRoot: repoRoot,
	})

	meta, err := buildClaimMeta(t.Name(), mod, sec, spec, callerFile, callerLine, repoRoot, relSource, scrubber)
	if err != nil {
		t.Fatalf("%s: %v", caller, err)
	}

	col := newCollector(scrubber, nil)
	c := &C{
		testingTB:      t,
		t:              t,
		col:            col,
		meta:           meta,
		params:         map[string]any{}, //allow:dynamic-map public Params storage for arbitrary claim inputs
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

	unregisterSink := model.RegisterSemanticSink(c, claimSink{c: c})
	// Register sink cleanup before emitEvent so LIFO t.Cleanup unregisters after emitEvent finishes.
	t.Cleanup(unregisterSink)

	t.Cleanup(func() {
		// If this claim spawned sub-cases via c.Case, each sub-case emitted its own event.
		// Still emit a broken event when the parent body itself failed (e.g. second-case validation or parent Fatal).
		if !isSubCase && c.hasCases.Load() {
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
			c.col.harvestEntry("", r)
			msg := fmt.Sprint(r)
			c.col.recordError("panic: " + msg)
			t.Fatalf("panic: %s\n%s", c.scrubTestMessage(msg), c.scrubTestMessage(string(debug.Stack())))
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
	unregisterSink := model.RegisterSemanticSink(c, claimSink{c: c})
	defer unregisterSink()

	todoCtx, todoCancel := context.WithCancel(c.testingTB.Context())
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
							c.col.harvestEntry("", cr)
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
				c.col.harvestEntry("", r)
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

	caseID := ""
	if c.isCase && c.caseName != "" {
		caseID = sanitize.SanitizeSingleLine(c.caseName, scrubber, sanitize.MaxStringLen, secrets)
	}

	sem, _, semErr := c.col.freezeSemantics(c.meta.moduleSlug, status == model.StatusImplemented)
	if semErr != nil {
		msg := sanitize.SanitizeSingleLine("claims: invalid semantic diagram data: "+semErr.Error(), scrubber, sanitize.MaxStringLen, secrets)
		if status != model.StatusBroken {
			status = model.StatusBroken
			reasonPtr = &msg
		}
		t.Error(msg)
	}

	ev := model.WireEvent{
		BaseDeclaredStatus: c.baseStatus,
		CaseID:             caseID,
		ClaimID:            c.meta.claimID,
		DeclaredStatus:     c.declaredStatus,
		IDExplicit:         c.meta.idExplicit,
		IsParameterized:    c.isCase,
		ModuleDescription:  c.meta.moduleDesc,
		ModuleSlug:         c.meta.moduleSlug,
		ModuleTitle:        c.meta.moduleTitle,
		Params:             sanitize.ScrubJSONMap(c.params, secrets, scrubber, sanitize.MaxStringLen),
		Qualname:           c.meta.qualname,
		Reason:             reasonPtr,
		Records:            c.col.freezeRecords(),
		Requires:           c.meta.requires,
		Section:            c.meta.section,
		SectionDescription: c.meta.sectionDesc,
		Semantics:          sem,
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
		// Keep chunk boundaries off trailing whitespace because cmd/test2json trims === ATTR lines.
		if len(chunk) < len(rest) {
			trimmed := strings.TrimRight(chunk, " \t")
			if trimmed != "" {
				chunk = trimmed
			}
		}
		chunks = append(chunks, chunk)
		rest = rest[len(chunk):]
	}
	for i, chunk := range chunks {
		t.Attr(model.AttrPartName, fmt.Sprintf("%d/%d:%s", i+1, len(chunks), chunk))
	}
}

func normalizeEntry(key string, value any, scrubber *sanitize.PathScrubber, secrets map[string]struct{}) (cleanKey string, normVal any, ok bool, err error) {
	unclippedKey := sanitize.StripHTMLComments(sanitize.StripUnsafeUnicode(key, false))
	cleanKey = sanitize.SanitizeSingleLine(unclippedKey, scrubber, sanitize.MaxRawCaptureLen, nil)
	if cleanKey == "" {
		sanitize.HarvestSecrets(value, secrets, unclippedKey, unwrapMaskedValue)
		return "", nil, false, nil
	}
	clippedKey := sanitize.SanitizeSingleLine(unclippedKey, scrubber, sanitize.MaxKeyLen, nil)
	forceMask := sanitize.ShouldMaskEntry(key, value, unwrapMaskedValue) ||
		sanitize.ShouldMaskEntry(unclippedKey, value, unwrapMaskedValue) ||
		sanitize.ShouldMaskEntry(clippedKey, value, unwrapMaskedValue)
	normVal, err = sanitize.NormalizeValue(value, scrubber, forceMask, secrets, sanitize.MaxRawCaptureLen, unwrapMaskedValue)
	if err != nil {
		sanitize.HarvestSecrets(value, secrets, unclippedKey, unwrapMaskedValue)
		return "", nil, false, err
	}
	return cleanKey, normVal, true, nil
}

func normalizeParams(params Params, scrubber *sanitize.PathScrubber) (map[string]any, map[string]struct{}, error) { //allow:dynamic-map normalizes arbitrary public Params
	out := make(map[string]any, len(params)) //allow:dynamic-map normalizes arbitrary public Params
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

func formatParamName(params map[string]any) string { //allow:dynamic-map formats arbitrary public Params keys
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
