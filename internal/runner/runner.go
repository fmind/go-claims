// Package runner executes go test -json, extracts claim attributes, and enforces full-run safety.
package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"maps"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/sanitize"
)

const (
	maxLineBytes          = 4 << 20 // 4 MiB per NDJSON event line
	maxAttrParts          = 2048
	maxStderrBytes        = 64 << 10
	maxGoListOutput       = 32 << 20
	maxStreamEvents       = 500_000
	maxStreamBytes        = 64 << 20
	maxDecodedEventsBytes = 32 << 20
	maxPendingAttrStreams = 1024
	maxPendingAttrBytes   = 16 << 20
	maxTestKeyLen         = 2048
	maxDiagLinesPerKey    = 64
	maxDiagBytesPerKey    = 8 << 10
	maxPendingDiagBytes   = 256 << 10
	maxDiagnosticsLines   = 120
	maxDiagnosticsBytes   = 16 << 10
	maxBuildDiagLines     = 80
	maxDiagBuffers        = 2048
	maxInAttrEntries      = 2048
	maxStderrDiagLines    = 24
	maxStderrDiagBytes    = 4 << 10
	maxCoverageEntries    = 512
)

// TestEvent matches Go's cmd/test2json TestEvent struct including Go 1.25+ Attr fields.
type TestEvent struct {
	Action      string `json:"Action"`
	ImportPath  string `json:"ImportPath"`
	Package     string `json:"Package"`
	Test        string `json:"Test"`
	Output      string `json:"Output"`
	OutputType  string `json:"OutputType"`
	FailedBuild string `json:"FailedBuild"`
	Key         string `json:"Key"`
	Value       string `json:"Value"`
}

// StreamResult holds parsed claim events and execution health signals from go test -json.
type StreamResult struct {
	Events             []model.WireEvent
	PackagesStarted    []string
	PackagesPassed     []string
	PackagesFailed     []string
	PackagesSkipped    []string
	IncompletePackages []string
	ExecutedTopTests   map[string]map[string]struct{}
	EmittedTopTests    map[string]map[string]struct{}
	FailedTests        []string
	Coverage           []string
	Diagnostics        string
	FailureSummary     string
	HasFailure         bool
	HasBuildFailure    bool
}

type testKey struct {
	pkg  string
	test string
}

type indexedWireEvent struct {
	pkg  string
	test string
	ev   model.WireEvent
}

type pendingAttrPart struct {
	total   int
	nextIdx int
	buf     strings.Builder
}

type diagBuffer struct {
	lines     []string
	bytes     int
	truncated bool
}

type streamParser struct {
	scrubber           *sanitize.PathScrubber
	started            map[string]struct{}
	finished           map[string]string
	execTop            map[string]map[string]struct{}
	emittedTop         map[string]map[string]struct{}
	events             []indexedWireEvent
	decodedEventBytes  int
	attrParts          map[testKey]*pendingAttrPart
	pendingAttrBytes   int
	eventCount         int
	firstErr           map[testKey]string
	testFailed         map[testKey]bool
	failedTestSet      map[string]struct{}
	coverage           map[string]string
	buildOutputLines   []string
	buildOutputBytes   int
	buildTruncated     bool
	diagBuf            map[testKey]*diagBuffer
	inAttrOutput       map[testKey]bool
	pendingDiagBytes   int
	diagTruncated      bool
	buildOutputSummary string
	failureSummary     string
	hasFailure         bool
	hasBuildFailure    bool
}

func newStreamParser(repoRoot string) *streamParser {
	return &streamParser{
		scrubber:      sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: repoRoot}),
		started:       make(map[string]struct{}),
		finished:      make(map[string]string),
		execTop:       make(map[string]map[string]struct{}),
		emittedTop:    make(map[string]map[string]struct{}),
		attrParts:     make(map[testKey]*pendingAttrPart),
		firstErr:      make(map[testKey]string),
		testFailed:    make(map[testKey]bool),
		failedTestSet: make(map[string]struct{}),
		coverage:      make(map[string]string),
		diagBuf:       make(map[testKey]*diagBuffer),
		inAttrOutput:  make(map[testKey]bool),
	}
}

func (p *streamParser) handleEvent(te TestEvent) error {
	p.eventCount++
	if p.eventCount > maxStreamEvents {
		return fmt.Errorf("go test JSON stream exceeded %d events", maxStreamEvents)
	}
	if te.FailedBuild != "" {
		p.recordFailedBuild(te)
		return nil
	}
	switch te.Action {
	case "build-output":
		p.recordBuildOutput(te.Output)
	case "build-fail":
		p.hasBuildFailure = true
		p.hasFailure = true
		if p.failureSummary == "" && p.buildOutputSummary != "" {
			p.failureSummary = p.buildOutputSummary
		}
	case "start":
		if te.Package != "" {
			p.started[te.Package] = struct{}{}
		}
	case "run":
		p.recordRun(te)
	case "attr":
		return p.recordAttr(te)
	case "output":
		p.recordOutput(te)
	case "fail":
		p.recordFail(te)
	case "pass", "skip":
		p.dropDiagBuf(testKey{pkg: te.Package, test: te.Test})
		if te.Test == "" && te.Package != "" {
			p.finished[te.Package] = te.Action
		}
	}
	return nil
}

func (p *streamParser) dropDiagBuf(tk testKey) {
	delete(p.inAttrOutput, tk)
	if buf, ok := p.diagBuf[tk]; ok {
		p.pendingDiagBytes -= buf.bytes
		delete(p.diagBuf, tk)
	}
}

func (p *streamParser) sanitizeIdent(s string) string {
	return sanitize.SanitizeSingleLine(s, p.scrubber, sanitize.MaxStringLen, nil)
}

func (p *streamParser) formatTestRef(pkg, test string) string {
	cleanPkg := p.sanitizeIdent(pkg)
	cleanTest := p.sanitizeIdent(test)
	switch {
	case cleanPkg != "" && cleanTest != "":
		return cleanPkg + "." + cleanTest
	case cleanPkg != "":
		return cleanPkg
	case cleanTest != "":
		return cleanTest
	default:
		return "<unknown>"
	}
}

func (p *streamParser) sanitizeDiagLine(line string) string {
	clean := sanitize.StripCodeSpanUnsafe(line)
	clean = p.scrubber.Scrub(sanitize.ScrubDSNCredentials(clean))
	clean = strings.TrimRight(clean, " ")
	if strings.TrimSpace(clean) == "" {
		return ""
	}
	return sanitize.TruncateText(clean, sanitize.MaxStringLen)
}

func sanitizeStderr(raw string, truncated bool, repoRoot string) string {
	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: repoRoot})
	var lines []string
	total := 0
	for line := range strings.SplitSeq(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if len(lines) >= maxStderrDiagLines || total >= maxStderrDiagBytes {
			truncated = true
			break
		}
		clean := sanitize.StripCodeSpanUnsafe(line)
		clean = scrubber.Scrub(sanitize.ScrubDSNCredentials(clean))
		clean = strings.TrimRight(clean, " ")
		if strings.TrimSpace(clean) == "" {
			continue
		}
		clean = sanitize.TruncateText(clean, sanitize.MaxStringLen)
		if total+len(clean)+1 > maxStderrDiagBytes {
			truncated = true
			break
		}
		lines = append(lines, clean)
		total += len(clean) + 1
	}
	if len(lines) == 0 {
		return ""
	}
	if truncated {
		lines = append(lines, sanitize.TruncationMarker)
	}
	return strings.Join(lines, "\n")
}

func isDiagNoiseLine(trimmed, outputType string, isTestScoped bool) bool {
	switch outputType {
	case "attr":
		return true
	case "error", "error-continue", "log", "log-continue":
		return false
	case "frame":
		if trimmed == "FAIL" || trimmed == "PASS" {
			return true
		}
	}
	for _, prefix := range []string{
		"=== RUN",
		"=== PAUSE",
		"=== CONT",
		"=== ATTR",
		"=== NAME",
		"--- PASS:",
		"--- SKIP:",
	} {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	if !isTestScoped {
		for _, prefix := range []string{
			"ok\t",
			"ok ",
			"?\t",
			"? ",
			"coverage: ",
		} {
			if strings.HasPrefix(trimmed, prefix) {
				return true
			}
		}
		return trimmed == "PASS"
	}
	return false
}

func (p *streamParser) recordFailedBuild(te TestEvent) {
	p.hasBuildFailure = true
	p.hasFailure = true
	if te.Package != "" {
		p.finished[te.Package] = "fail"
	}
	if p.failureSummary != "" {
		return
	}
	if p.buildOutputSummary != "" {
		p.failureSummary = p.buildOutputSummary
		return
	}
	p.failureSummary = sanitize.SanitizeSingleLine("build failed: "+te.FailedBuild, p.scrubber, sanitize.MaxStringLen, nil)
}

func (p *streamParser) recordBuildOutput(output string) {
	if p.buildOutputSummary != "" && (len(p.buildOutputLines) >= maxBuildDiagLines || p.buildOutputBytes >= maxDiagnosticsBytes) {
		p.buildTruncated = true
		return
	}
	for line := range strings.SplitSeq(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if p.buildOutputSummary == "" && !strings.HasPrefix(trimmed, "# ") {
			p.buildOutputSummary = sanitize.SanitizeSingleLine(trimmed, p.scrubber, sanitize.MaxStringLen, nil)
		}
		if len(p.buildOutputLines) >= maxBuildDiagLines || p.buildOutputBytes >= maxDiagnosticsBytes {
			p.buildTruncated = true
			if p.buildOutputSummary != "" {
				return
			}
			continue
		}
		clean := p.sanitizeDiagLine(line)
		if clean == "" {
			continue
		}
		if p.buildOutputBytes+len(clean)+1 > maxDiagnosticsBytes {
			p.buildTruncated = true
			if p.buildOutputSummary != "" {
				return
			}
			continue
		}
		p.buildOutputLines = append(p.buildOutputLines, clean)
		p.buildOutputBytes += len(clean) + 1
	}
}

func (p *streamParser) recordRun(te TestEvent) {
	if te.Package == "" || te.Test == "" || strings.Contains(te.Test, "/") {
		return
	}
	if p.execTop[te.Package] == nil {
		p.execTop[te.Package] = make(map[string]struct{})
	}
	p.execTop[te.Package][te.Test] = struct{}{}
}

func topTestName(test string) string {
	top, _, _ := strings.Cut(test, "/")
	return top
}

func (p *streamParser) decodeAndAppendWireEvent(pkg, test, raw string) error {
	if p.decodedEventBytes+len(raw) > maxDecodedEventsBytes {
		return fmt.Errorf("decoded claim events exceeded %d bytes", maxDecodedEventsBytes)
	}
	var ev model.WireEvent
	if err := json.Unmarshal([]byte(raw), &ev, json.WithUnmarshalers(model.ExactNumberUnmarshalers())); err != nil {
		return fmt.Errorf("decode %s attribute on %s: %s", model.AttrName, p.formatTestRef(pkg, test), p.sanitizeIdent(err.Error()))
	}
	p.decodedEventBytes += len(raw)
	p.events = append(p.events, indexedWireEvent{pkg: pkg, test: test, ev: ev})
	if top := topTestName(test); pkg != "" && top != "" {
		if p.emittedTop[pkg] == nil {
			p.emittedTop[pkg] = make(map[string]struct{})
		}
		p.emittedTop[pkg][top] = struct{}{}
	}
	return nil
}

func (p *streamParser) recordAttr(te TestEvent) error {
	switch te.Key {
	case model.AttrName:
		return p.decodeAndAppendWireEvent(te.Package, te.Test, te.Value)
	case model.AttrPartName:
		return p.recordAttrPart(te)
	default:
		return nil
	}
}

func (p *streamParser) recordAttrPart(te TestEvent) error {
	if len(te.Package) > maxTestKeyLen || len(te.Test) > maxTestKeyLen {
		return fmt.Errorf("%s package/test identifier exceeded %d bytes", model.AttrPartName, maxTestKeyLen)
	}
	ref := p.formatTestRef(te.Package, te.Test)
	header, chunk, ok := strings.Cut(te.Value, ":")
	if !ok {
		return fmt.Errorf("malformed %s header on %s", model.AttrPartName, ref)
	}
	idxStr, totalStr, ok := strings.Cut(header, "/")
	if !ok {
		return fmt.Errorf("malformed %s index on %s", model.AttrPartName, ref)
	}
	idx, err := strconv.Atoi(idxStr)
	if err != nil {
		return fmt.Errorf("invalid %s index %q on %s", model.AttrPartName, p.sanitizeIdent(idxStr), ref)
	}
	total, err := strconv.Atoi(totalStr)
	if err != nil {
		return fmt.Errorf("invalid %s total %q on %s", model.AttrPartName, p.sanitizeIdent(totalStr), ref)
	}
	if total < 1 || total > maxAttrParts {
		return fmt.Errorf("invalid %s total %d on %s (must be 1..%d)", model.AttrPartName, total, ref, maxAttrParts)
	}
	if idx < 1 || idx > total {
		return fmt.Errorf("out-of-range %s index %d/%d on %s", model.AttrPartName, idx, total, ref)
	}

	tk := testKey{pkg: te.Package, test: te.Test}
	part, err := p.ensureAttrPart(tk, idx, total)
	if err != nil {
		return err
	}
	if part.buf.Len()+len(chunk) > maxLineBytes {
		return fmt.Errorf("%s payload exceeded %d bytes on %s", model.AttrPartName, maxLineBytes, ref)
	}
	if p.pendingAttrBytes+len(chunk) > maxPendingAttrBytes {
		return fmt.Errorf("%s pending bytes exceeded %d", model.AttrPartName, maxPendingAttrBytes)
	}
	part.buf.WriteString(chunk)
	p.pendingAttrBytes += len(chunk)
	part.nextIdx++
	if idx == total {
		raw := part.buf.String()
		p.pendingAttrBytes -= part.buf.Len()
		delete(p.attrParts, tk)
		return p.decodeAndAppendWireEvent(te.Package, te.Test, raw)
	}
	return nil
}

func (p *streamParser) ensureAttrPart(tk testKey, idx, total int) (*pendingAttrPart, error) {
	part := p.attrParts[tk]
	ref := p.formatTestRef(tk.pkg, tk.test)
	if idx == 1 {
		if part != nil {
			return nil, fmt.Errorf("overlapping %s stream on %s", model.AttrPartName, ref)
		}
		if len(p.attrParts) >= maxPendingAttrStreams {
			return nil, fmt.Errorf("too many concurrent %s streams (limit %d)", model.AttrPartName, maxPendingAttrStreams)
		}
		part = &pendingAttrPart{total: total, nextIdx: 1}
		p.attrParts[tk] = part
		return part, nil
	}
	if part == nil {
		return nil, fmt.Errorf("unexpected %s chunk %d/%d without part 1 on %s", model.AttrPartName, idx, total, ref)
	}
	if part.total != total {
		return nil, fmt.Errorf("mismatched %s total %d (want %d) on %s", model.AttrPartName, total, part.total, ref)
	}
	if part.nextIdx != idx {
		return nil, fmt.Errorf("out-of-order %s chunk %d/%d (want %d) on %s", model.AttrPartName, idx, total, part.nextIdx, ref)
	}
	return part, nil
}

func (p *streamParser) recordCoverage(te TestEvent, trimmed string) {
	if te.Test != "" || te.Package == "" {
		return
	}
	if strings.HasPrefix(trimmed, "coverage: ") {
		if _, exists := p.coverage[te.Package]; exists || len(p.coverage) < maxCoverageEntries {
			p.coverage[te.Package] = sanitize.SanitizeSingleLine(trimmed, p.scrubber, sanitize.MaxStringLen, nil)
		}
		return
	}
	if _, exists := p.coverage[te.Package]; exists {
		return
	}
	if strings.HasPrefix(trimmed, "ok\t") || strings.HasPrefix(trimmed, "ok ") {
		if idx := strings.Index(trimmed, "coverage: "); idx >= 0 && len(p.coverage) < maxCoverageEntries {
			p.coverage[te.Package] = sanitize.SanitizeSingleLine(trimmed[idx:], p.scrubber, sanitize.MaxStringLen, nil)
		}
	}
}

func (p *streamParser) filterAttrOutput(tk testKey, output, outputType string) string {
	if !p.inAttrOutput[tk] && outputType != "attr" && !strings.Contains(output, "=== ATTR") {
		return output
	}
	var kept strings.Builder
	rem := output
	for rem != "" {
		seg, after, hasNL := strings.Cut(rem, "\n")
		rem = after
		if p.inAttrOutput[tk] {
			if hasNL {
				delete(p.inAttrOutput, tk)
			}
			continue
		}
		trimmed := strings.TrimSpace(seg)
		if outputType == "attr" || strings.HasPrefix(trimmed, "=== ATTR") {
			if !hasNL && len(p.inAttrOutput) < maxInAttrEntries {
				p.inAttrOutput[tk] = true
			}
			continue
		}
		kept.WriteString(seg)
		if hasNL {
			kept.WriteByte('\n')
		}
	}
	return kept.String()
}

func (p *streamParser) bufferDiagOutput(tk testKey, output, outputType string) {
	if p.pendingDiagBytes >= maxPendingDiagBytes {
		p.diagTruncated = true
		return
	}
	buf := p.diagBuf[tk]
	if buf != nil && (len(buf.lines) >= maxDiagLinesPerKey || buf.bytes >= maxDiagBytesPerKey) {
		buf.truncated = true
		return
	}
	if buf == nil && len(p.diagBuf) >= maxDiagBuffers {
		p.diagTruncated = true
		return
	}
	for line := range strings.SplitSeq(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || isDiagNoiseLine(trimmed, outputType, tk.test != "") {
			continue
		}
		if p.pendingDiagBytes >= maxPendingDiagBytes {
			if buf != nil {
				buf.truncated = true
			}
			p.diagTruncated = true
			return
		}
		if buf != nil && (len(buf.lines) >= maxDiagLinesPerKey || buf.bytes >= maxDiagBytesPerKey) {
			buf.truncated = true
			return
		}
		clean := p.sanitizeDiagLine(line)
		if clean == "" {
			continue
		}
		if buf == nil {
			if len(p.diagBuf) >= maxDiagBuffers {
				p.diagTruncated = true
				return
			}
			buf = &diagBuffer{}
			p.diagBuf[tk] = buf
		}
		if buf.bytes+len(clean)+1 > maxDiagBytesPerKey {
			buf.truncated = true
			return
		}
		if p.pendingDiagBytes+len(clean)+1 > maxPendingDiagBytes {
			buf.truncated = true
			p.diagTruncated = true
			return
		}
		buf.lines = append(buf.lines, clean)
		buf.bytes += len(clean) + 1
		p.pendingDiagBytes += len(clean) + 1
	}
}

func (p *streamParser) recordOutput(te TestEvent) {
	if te.Output == "" {
		return
	}
	tk := testKey{pkg: te.Package, test: te.Test}
	output := p.filterAttrOutput(tk, te.Output, te.OutputType)
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return
	}
	p.recordCoverage(te, trimmed)
	p.bufferDiagOutput(tk, output, te.OutputType)
	isUrgent := te.OutputType == "" && (strings.HasPrefix(trimmed, "panic:") || strings.HasPrefix(trimmed, "fatal error:") || strings.HasPrefix(trimmed, "WARNING: DATA RACE"))
	if te.OutputType != "error" && !isUrgent {
		return
	}
	if te.Test != "" {
		if _, exists := p.firstErr[tk]; !exists {
			p.firstErr[tk] = sanitize.SanitizeSingleLine(trimmed, p.scrubber, sanitize.MaxStringLen, nil)
		}
	}
	if p.failureSummary == "" {
		p.failureSummary = sanitize.SanitizeSingleLine(trimmed, p.scrubber, sanitize.MaxStringLen, nil)
	}
}

func (p *streamParser) recordFail(te TestEvent) {
	p.hasFailure = true
	if te.Test == "" {
		if te.Package != "" {
			p.finished[te.Package] = "fail"
		}
		return
	}
	p.testFailed[testKey{pkg: te.Package, test: te.Test}] = true
	label := te.Test
	if te.Package != "" {
		label = te.Package + "." + te.Test
	}
	if clean := p.sanitizeIdent(label); clean != "" {
		p.failedTestSet[clean] = struct{}{}
	}
}

func (p *streamParser) result() StreamResult {
	outEvents := make([]model.WireEvent, len(p.events))
	for i, ie := range p.events {
		ev := ie.ev
		tk := testKey{pkg: ie.pkg, test: ie.test}
		if p.testFailed[tk] && ev.Status != model.StatusBroken {
			ev.Status = model.StatusBroken
			p.applyFailureReason(&ev, tk)
		}
		outEvents[i] = ev
	}

	var passed, failed, skipped, incomplete []string
	for _, pkg := range slices.Sorted(maps.Keys(p.finished)) {
		switch p.finished[pkg] {
		case "pass":
			passed = append(passed, pkg)
		case "fail":
			failed = append(failed, pkg)
		case "skip":
			skipped = append(skipped, pkg)
		}
	}
	for _, pkg := range slices.Sorted(maps.Keys(p.started)) {
		if _, done := p.finished[pkg]; !done {
			clean := p.sanitizeIdent(pkg)
			if clean == "" {
				clean = "<invalid>"
			}
			incomplete = append(incomplete, clean)
		}
	}
	slices.Sort(incomplete)
	incomplete = slices.Compact(incomplete)

	return StreamResult{
		Events:             outEvents,
		PackagesStarted:    slices.Sorted(maps.Keys(p.started)),
		PackagesPassed:     passed,
		PackagesFailed:     failed,
		PackagesSkipped:    skipped,
		IncompletePackages: incomplete,
		ExecutedTopTests:   p.execTop,
		EmittedTopTests:    p.emittedTop,
		FailedTests:        slices.Sorted(maps.Keys(p.failedTestSet)),
		Coverage:           p.formatCoverage(),
		Diagnostics:        p.buildDiagnostics(),
		FailureSummary:     p.failureSummary,
		HasFailure:         p.hasFailure,
		HasBuildFailure:    p.hasBuildFailure,
	}
}

func (p *streamParser) formatCoverage() []string {
	if len(p.coverage) == 0 {
		return nil
	}
	pkgs := slices.Sorted(maps.Keys(p.coverage))
	out := make([]string, 0, len(pkgs))
	for _, pkg := range pkgs {
		cleanPkg := p.sanitizeIdent(pkg)
		if cleanPkg == "" {
			continue
		}
		out = append(out, cleanPkg+"\t"+p.coverage[pkg])
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (p *streamParser) buildDiagnostics() string {
	if !p.hasFailure && !p.hasBuildFailure {
		return ""
	}
	var out []string
	totalBytes := 0
	truncated := p.buildTruncated || p.diagTruncated
	appendLine := func(line string) bool {
		if len(out) >= maxDiagnosticsLines || totalBytes+len(line)+1 > maxDiagnosticsBytes {
			truncated = true
			return false
		}
		out = append(out, line)
		totalBytes += len(line) + 1
		return true
	}

	for _, line := range p.buildOutputLines {
		if !appendLine(line) {
			break
		}
	}

	var failedKeys []testKey
	for tk := range p.diagBuf {
		if p.testFailed[tk] || p.finished[tk.pkg] == "fail" {
			failedKeys = append(failedKeys, tk)
		}
	}
	slices.SortFunc(failedKeys, func(a, b testKey) int {
		if c := strings.Compare(a.pkg, b.pkg); c != 0 {
			return c
		}
		return strings.Compare(a.test, b.test)
	})

	for _, tk := range failedKeys {
		buf := p.diagBuf[tk]
		if buf.truncated {
			truncated = true
		}
		if len(buf.lines) == 0 {
			continue
		}
		if tk.test != "" && !strings.HasPrefix(strings.TrimSpace(buf.lines[0]), "--- FAIL:") {
			label := tk.test
			if tk.pkg != "" {
				label = tk.pkg + "." + tk.test
			}
			if clean := p.sanitizeIdent(label); clean != "" {
				if !appendLine("--- FAIL: " + clean) {
					break
				}
			}
		}
		for _, line := range buf.lines {
			if !appendLine(line) {
				break
			}
		}
	}
	if len(out) == 0 {
		if truncated {
			return sanitize.TruncationMarker
		}
		return ""
	}
	if truncated {
		out = append(out, sanitize.TruncationMarker)
	}
	return strings.Join(out, "\n")
}

func (p *streamParser) applyFailureReason(ev *model.WireEvent, tk testKey) {
	if ev.Reason != nil && *ev.Reason != "" {
		return
	}
	if msg, ok := p.firstErr[tk]; ok {
		ev.Reason = &msg
		return
	}
	fallback := "test failed"
	ev.Reason = &fallback
}

// ParseStream reads a go test -json NDJSON stream, honoring ctx cancellation and scrubbing fallback errors against repoRoot.
func ParseStream(ctx context.Context, r io.Reader, repoRoot string) (StreamResult, error) {
	if err := ctx.Err(); err != nil {
		return StreamResult{}, err
	}
	p := newStreamParser(repoRoot)
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), maxLineBytes)

	var readBytes int
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return p.result(), err
		}
		readBytes += len(scanner.Bytes()) + 1
		if readBytes > maxStreamBytes {
			return StreamResult{}, fmt.Errorf("go test JSON stream exceeded %d bytes", maxStreamBytes)
		}
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var te TestEvent
		if err := json.Unmarshal(line, &te); err != nil {
			return StreamResult{}, fmt.Errorf("decode go test JSON event: %w", err)
		}
		if err := p.handleEvent(te); err != nil {
			return StreamResult{}, err
		}
	}
	if err := scanner.Err(); err != nil {
		return StreamResult{}, fmt.Errorf("read go test JSON stream: %w", err)
	}
	if len(p.attrParts) > 0 {
		keys := slices.Collect(maps.Keys(p.attrParts))
		slices.SortFunc(keys, func(a, b testKey) int {
			if c := strings.Compare(a.pkg, b.pkg); c != 0 {
				return c
			}
			return strings.Compare(a.test, b.test)
		})
		first := keys[0]
		return StreamResult{}, fmt.Errorf("incomplete %s stream on %s", model.AttrPartName, p.formatTestRef(first.pkg, first.test))
	}
	return p.result(), nil
}

// RunGoTest runs `go test -json -count=1` in repoRoot, optionally tees raw NDJSON to tee, and parses the stream.
func RunGoTest(ctx context.Context, repoRoot string, patterns, extraArgs []string, tee io.Writer) (StreamResult, error) {
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	if err := ValidatePatterns(patterns); err != nil {
		return StreamResult{}, err
	}
	args := make([]string, 0, 3+len(patterns)+len(extraArgs))
	args = append(args, "test", "-json", "-count=1")
	args = append(args, patterns...)
	args = append(args, extraArgs...)

	cmdCtx, cancelCmd := context.WithCancel(ctx)
	defer cancelCmd()

	cmd := exec.CommandContext(cmdCtx, "go", args...) //nolint:gosec // invokes the local Go toolchain with fixed binary name and validated argv slices
	cmd.Dir = repoRoot
	cmd.WaitDelay = 5 * time.Second
	ConfigureProcessTree(cmd)
	var stderr BoundedBuffer
	stderr.Limit = maxStderrBytes
	cmd.Stderr = &stderr

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return StreamResult{}, fmt.Errorf("pipe go test stdout: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return StreamResult{}, fmt.Errorf("start go test: %w", err)
	}

	var r io.Reader = stdout
	if tee != nil {
		r = io.TeeReader(stdout, tee)
	}
	// cmdCtx terminates the child process on cancellation; drain buffered events so res reflects prior failures.
	res, parseErr := ParseStream(context.WithoutCancel(cmdCtx), r, repoRoot)
	if parseErr != nil {
		cancelCmd()
	}
	_, _ = io.Copy(io.Discard, stdout)
	waitErr := cmd.Wait()

	if err := ctx.Err(); err != nil {
		return res, fmt.Errorf("go test interrupted: %w", err)
	}
	if parseErr != nil {
		return StreamResult{}, parseErr
	}
	if waitErr != nil && !res.HasFailure {
		msg := sanitizeStderr(stderr.String(), stderr.truncated, repoRoot)
		if msg != "" {
			return res, fmt.Errorf("go test failed: %w: %s", waitErr, msg)
		}
		return res, fmt.Errorf("go test failed: %w", waitErr)
	}
	return res, nil
}

// BoundedBuffer captures up to Limit bytes and records whether output was truncated.
type BoundedBuffer struct {
	buf       bytes.Buffer
	Limit     int
	truncated bool
}

// Write appends up to Limit bytes, discarding excess and recording truncation.
func (b *BoundedBuffer) Write(p []byte) (int, error) {
	rem := b.Limit - b.buf.Len()
	if len(p) > rem {
		b.truncated = true
		if rem > 0 {
			b.buf.Write(p[:rem])
		}
		return len(p), nil
	}
	if rem > 0 {
		b.buf.Write(p)
	}
	return len(p), nil
}

// String returns the captured bytes.
func (b *BoundedBuffer) String() string {
	return b.buf.String()
}

// Truncated reports whether any written bytes exceeded Limit.
func (b *BoundedBuffer) Truncated() bool {
	return b.truncated
}
