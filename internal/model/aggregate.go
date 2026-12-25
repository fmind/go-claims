package model

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/fmind/go-claims/internal/sanitize"
)

const (
	maxSanitizedStepDepth      = 8
	maxSanitizedStepsPerCase   = 100
	maxSanitizedRecordsPerCase = 50
	maxSanitizedTagsPerEvent   = 64
)

// ExtractModuleSummary returns a clean single-line UTF-8-safe summary from the first paragraph of description.
func ExtractModuleSummary(description string, maxLen int) string {
	trimmed := strings.TrimSpace(description)
	if trimmed == "" {
		return ""
	}
	firstBlock, _, _ := strings.Cut(trimmed, "\n\n")
	fields := strings.Fields(firstBlock)
	collapsed := strings.Join(fields, " ")
	if maxLen <= 0 || len(collapsed) <= maxLen {
		return collapsed
	}
	cut := max(0, maxLen-3)
	return strings.TrimRight(sanitize.ClipUTF8(collapsed, cut), " \t") + "..."
}

type ownerKey struct {
	sourcePath string
	qualname   string
}

type caseSortKey struct {
	params  string
	status  string
	reason  string
	steps   string
	records string
}

func compactDeterministicJSON(v any) string {
	b, err := json.Marshal(v, json.Deterministic(true), jsontext.EscapeForHTML(false))
	if err != nil {
		return ""
	}
	return string(b)
}

func makeCaseSortKey(c CaseRecord) caseSortKey {
	params := c.Params
	if params == nil {
		params = map[string]any{}
	}
	steps := c.Steps
	if steps == nil {
		steps = []StepRecord{}
	}
	records := c.Records
	if records == nil {
		records = []RecordEntry{}
	}
	reason := ""
	if c.Reason != nil {
		reason = *c.Reason
	}
	return caseSortKey{
		params:  compactDeterministicJSON(params),
		status:  string(c.Status),
		reason:  reason,
		steps:   compactDeterministicJSON(steps),
		records: compactDeterministicJSON(records),
	}
}

func compareCaseSortKey(a, b caseSortKey) int {
	if c := cmp.Compare(a.params, b.params); c != 0 {
		return c
	}
	if c := cmp.Compare(a.status, b.status); c != 0 {
		return c
	}
	if c := cmp.Compare(a.reason, b.reason); c != 0 {
		return c
	}
	if c := cmp.Compare(a.steps, b.steps); c != 0 {
		return c
	}
	return cmp.Compare(a.records, b.records)
}

func validateDeclaredStatus(s DeclaredStatus) error {
	switch s {
	case "", DeclaredImplemented, DeclaredTodo, DeclaredSkipped:
		return nil
	default:
		return fmt.Errorf("invalid declared status %q", s)
	}
}

func validateClaimStatus(s ClaimStatus) (ClaimStatus, error) {
	switch s {
	case "", StatusImplemented:
		return StatusImplemented, nil
	case StatusSkipped, StatusTodo, StatusBroken:
		return s, nil
	default:
		return "", fmt.Errorf("invalid claim status %q", s)
	}
}

func validateSourceLocation(src SourceLocation) (SourceLocation, error) {
	if src.Line < 0 {
		return SourceLocation{}, fmt.Errorf("invalid negative source line %d", src.Line)
	}
	clean, err := sanitize.CleanRepoRelativePath(src.Path)
	if err != nil {
		return SourceLocation{}, err
	}
	return SourceLocation{Path: clean, Line: src.Line}, nil
}

type stepBudget struct {
	count     int
	truncated bool
}

func sanitizeSteps(steps []StepRecord, scrubber *sanitize.PathScrubber, depth int, budget *stepBudget) []StepRecord {
	if len(steps) == 0 || depth >= maxSanitizedStepDepth {
		return []StepRecord{}
	}
	out := make([]StepRecord, 0, min(len(steps), maxSanitizedStepsPerCase+1))
	for _, st := range steps {
		if budget.count >= maxSanitizedStepsPerCase {
			budget.truncated = true
			break
		}
		status := st.Status
		switch status {
		case StepFailed, StepSkipped:
		default:
			status = StepPassed
		}
		title := sanitize.SanitizeSingleLine(st.Title, scrubber, sanitize.MaxStringLen, nil)
		if title == "" && len(st.Children) == 0 {
			continue
		}
		budget.count++
		children := sanitizeSteps(st.Children, scrubber, depth+1, budget)
		if title == "" && len(children) == 0 {
			budget.count--
			continue
		}
		if title == "" {
			title = "(unnamed step)"
		}
		if len(children) == 0 {
			children = nil
		}
		out = append(out, StepRecord{Children: children, Status: status, Title: title})
	}
	if depth == 0 && budget.truncated {
		out = append(out, StepRecord{Status: StepPassed, Title: sanitize.TruncationMarker})
	}
	return out
}

func sanitizeRecords(records []RecordEntry, scrubber *sanitize.PathScrubber) []RecordEntry {
	out := make([]RecordEntry, 0, min(len(records), maxSanitizedRecordsPerCase+1))
	for _, r := range records {
		if len(out) >= maxSanitizedRecordsPerCase {
			out = append(out, RecordEntry{Text: sanitize.TruncationMarker})
			break
		}
		if r.Key != "" {
			ck := sanitize.SanitizeSingleLine(r.Key, scrubber, 128, nil)
			if ck == "" {
				continue
			}
			val := sanitize.ScrubJSONValue(r.Value, nil, scrubber, sanitize.MaxStringLen)
			out = append(out, RecordEntry{Key: ck, Value: val})
			continue
		}
		if clean := sanitize.SanitizeSingleLine(r.Text, scrubber, sanitize.MaxStringLen, nil); clean != "" {
			out = append(out, RecordEntry{Text: clean})
		}
	}
	return out
}

// ValidateAndSanitizeWireEvent validates identifiers/paths and strips unsafe content from decoded WireEvents.
func ValidateAndSanitizeWireEvent(ev WireEvent, scrubber *sanitize.PathScrubber) (WireEvent, error) {
	if !sanitize.ValidSlugRe.MatchString(ev.ModuleSlug) || sanitize.IsReservedSlug(ev.ModuleSlug) {
		return WireEvent{}, fmt.Errorf("invalid or reserved module slug %q", ev.ModuleSlug)
	}
	if !sanitize.ValidIDRe.MatchString(ev.ClaimID) {
		return WireEvent{}, fmt.Errorf("invalid claim ID %q", ev.ClaimID)
	}
	qualname := sanitize.SanitizeSingleLine(ev.Qualname, scrubber, sanitize.MaxStringLen, nil)
	if qualname == "" {
		return WireEvent{}, errors.New("claim qualname is required")
	}
	if err := validateDeclaredStatus(ev.DeclaredStatus); err != nil {
		return WireEvent{}, err
	}
	if err := validateDeclaredStatus(ev.BaseDeclaredStatus); err != nil {
		return WireEvent{}, err
	}
	status, err := validateClaimStatus(ev.Status)
	if err != nil {
		return WireEvent{}, err
	}
	var src *SourceLocation
	if ev.Source != nil {
		validated, err := validateSourceLocation(*ev.Source)
		if err != nil {
			return WireEvent{}, err
		}
		src = &validated
	}

	modTitle := sanitize.SanitizeHeadingText(ev.ModuleTitle, scrubber, sanitize.MaxStringLen)
	if modTitle == "" {
		return WireEvent{}, fmt.Errorf("module title is required for slug %q", ev.ModuleSlug)
	}
	title := sanitize.SanitizeHeadingText(ev.Title, scrubber, sanitize.MaxStringLen)
	if title == "" {
		return WireEvent{}, fmt.Errorf("claim title is required for %q", ev.ClaimID)
	}

	var secPtr *string
	if ev.Section != nil {
		if s := sanitize.SanitizeHeadingText(*ev.Section, scrubber, sanitize.MaxStringLen); s != "" {
			secPtr = &s
		}
	}

	var reasonPtr *string
	if ev.Reason != nil {
		if r := sanitize.SanitizeSingleLine(*ev.Reason, scrubber, sanitize.MaxStringLen, nil); r != "" {
			reasonPtr = &r
		}
	}

	tags := sanitize.SanitizeTags(ev.Tags, scrubber, 64, nil)
	if len(tags) > maxSanitizedTagsPerEvent {
		tags = tags[:maxSanitizedTagsPerEvent]
	}
	params := sanitize.ScrubJSONMap(ev.Params, nil, scrubber, sanitize.MaxStringLen)

	return WireEvent{
		BaseDeclaredStatus: ev.BaseDeclaredStatus,
		ClaimID:            ev.ClaimID,
		DeclaredStatus:     ev.DeclaredStatus,
		IDExplicit:         ev.IDExplicit,
		IsParametrized:     ev.IsParametrized,
		ModuleDescription:  sanitize.SanitizeDocstring(ev.ModuleDescription, scrubber),
		ModuleSlug:         ev.ModuleSlug,
		ModuleTitle:        modTitle,
		Params:             params,
		Qualname:           qualname,
		Reason:             reasonPtr,
		Records:            sanitizeRecords(ev.Records, scrubber),
		Section:            secPtr,
		SectionDescription: sanitize.SanitizeDocstring(ev.SectionDescription, scrubber),
		Source:             src,
		Status:             status,
		Steps:              sanitizeSteps(ev.Steps, scrubber, 0, &stepBudget{}),
		Summary:            sanitize.SanitizeDocstring(ev.Summary, scrubber),
		Tags:               tags,
		Title:              title,
	}, nil
}

// BuildReports aggregates validated, sanitized wire events into deterministic module and index reports.
func BuildReports(events []WireEvent, formats []OutputFormat, opts BuildOptions) ([]ModuleReport, IndexReport, error) {
	sortedFormats, err := ParseFormats(formats)
	if err != nil {
		return nil, IndexReport{}, err
	}

	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: opts.RepoRoot})
	cleanEvents := make([]WireEvent, len(events))
	for i, ev := range events {
		clean, err := ValidateAndSanitizeWireEvent(ev, scrubber)
		if err != nil {
			return nil, IndexReport{}, fmt.Errorf("invalid claim event %q: %w", ev.ClaimID, err)
		}
		cleanEvents[i] = clean
	}

	grouped, err := groupEvents(cleanEvents)
	if err != nil {
		return nil, IndexReport{}, err
	}

	keys := slices.Collect(maps.Keys(grouped))
	slices.SortFunc(keys, func(a, b ownerKey) int {
		if c := cmp.Compare(a.sourcePath, b.sourcePath); c != 0 {
			return c
		}
		return cmp.Compare(a.qualname, b.qualname)
	})

	byModule := make(map[string][]ClaimRecord)
	moduleMeta := make(map[string][2]string)
	for _, ok := range keys {
		slug, modTitle, modDesc, rec, err := buildClaimRecord(ok, grouped[ok], opts)
		if err != nil {
			return nil, IndexReport{}, err
		}
		if err := mergeModuleMeta(moduleMeta, slug, modTitle, modDesc); err != nil {
			return nil, IndexReport{}, err
		}
		byModule[slug] = append(byModule[slug], rec)
	}

	slugs := slices.Sorted(maps.Keys(byModule))
	modules := make([]ModuleReport, 0, len(slugs))
	for _, slug := range slugs {
		claims := byModule[slug]
		slices.SortFunc(claims, compareClaims)
		statuses := make([]ClaimStatus, len(claims))
		for i, c := range claims {
			statuses[i] = c.Status
		}
		meta := moduleMeta[slug]
		modules = append(modules, ModuleReport{
			Claims:        claims,
			Counts:        CountStatuses(statuses),
			Description:   meta[1],
			SchemaVersion: SchemaVersion,
			Slug:          slug,
			Title:         meta[0],
		})
	}

	index := buildIndexReport(modules, sortedFormats, opts.AnchorFunc)
	return modules, index, nil
}

// ParseFormats validates and returns output formats in canonical sorted order.
func ParseFormats[S ~string](in []S) ([]OutputFormat, error) {
	if len(in) == 0 {
		return DefaultFormats(), nil
	}
	hasJSON, hasMD := false, false
	for _, f := range in {
		switch strings.ToLower(strings.TrimSpace(string(f))) {
		case string(FormatJSON):
			hasJSON = true
		case string(FormatMarkdown):
			hasMD = true
		default:
			return nil, fmt.Errorf("invalid format %q; expected \"markdown\" or \"json\"", f)
		}
	}
	var out []OutputFormat
	if hasJSON {
		out = append(out, FormatJSON)
	}
	if hasMD {
		out = append(out, FormatMarkdown)
	}
	return out, nil
}

func groupEvents(events []WireEvent) (map[ownerKey][]WireEvent, error) {
	grouped := make(map[ownerKey][]WireEvent)
	idOwners := make(map[string]ownerKey)
	for _, ev := range events {
		sourcePath := ev.ModuleSlug
		if ev.Source != nil && ev.Source.Path != "" {
			sourcePath = ev.Source.Path
		}
		ok := ownerKey{sourcePath: sourcePath, qualname: ev.Qualname}
		if prev, exists := idOwners[ev.ClaimID]; exists && prev != ok {
			return nil, fmt.Errorf("duplicate claim ID %q shared by %s.%s and %s.%s",
				ev.ClaimID, prev.sourcePath, prev.qualname, ok.sourcePath, ok.qualname)
		}
		idOwners[ev.ClaimID] = ok
		grouped[ok] = append(grouped[ok], ev)
	}
	return grouped, nil
}

type keyedCase struct {
	c    CaseRecord
	ev   WireEvent
	skey caseSortKey
}

func buildSortedCases(events []WireEvent) []keyedCase {
	items := make([]keyedCase, 0, len(events))
	for _, ev := range events {
		params := ev.Params
		if params == nil {
			params = map[string]any{}
		}
		records := ev.Records
		if records == nil {
			records = []RecordEntry{}
		}
		steps := ev.Steps
		if steps == nil {
			steps = []StepRecord{}
		}
		status := ev.Status
		if status == "" {
			status = StatusImplemented
		}
		cr := CaseRecord{
			Params:  params,
			Reason:  ev.Reason,
			Records: records,
			Status:  status,
			Steps:   steps,
		}
		items = append(items, keyedCase{c: cr, ev: ev, skey: makeCaseSortKey(cr)})
	}
	slices.SortFunc(items, func(a, b keyedCase) int {
		return compareCaseSortKey(a.skey, b.skey)
	})
	return items
}

func boundCases(items []keyedCase) ([]CaseRecord, int) {
	if len(items) <= MaxCasesPerClaim {
		out := make([]CaseRecord, len(items))
		for i, p := range items {
			out[i] = p.c
		}
		return out, 0
	}
	prioritized := slices.Clone(items)
	slices.SortFunc(prioritized, func(a, b keyedCase) int {
		if c := cmp.Compare(StatusSeverity(b.c.Status), StatusSeverity(a.c.Status)); c != 0 {
			return c
		}
		return compareCaseSortKey(a.skey, b.skey)
	})
	prioritized = prioritized[:MaxCasesPerClaim]
	slices.SortFunc(prioritized, func(a, b keyedCase) int {
		return compareCaseSortKey(a.skey, b.skey)
	})
	out := make([]CaseRecord, len(prioritized))
	for i, p := range prioritized {
		out[i] = p.c
	}
	return out, len(items) - MaxCasesPerClaim
}

func mergeModuleMeta(moduleMeta map[string][2]string, slug, modTitle, modDesc string) error {
	prev, exists := moduleMeta[slug]
	if !exists {
		moduleMeta[slug] = [2]string{modTitle, modDesc}
		return nil
	}
	if prev[0] != modTitle {
		return fmt.Errorf("conflicting module title for slug %q: %q vs %q", slug, prev[0], modTitle)
	}
	if prev[1] != "" && modDesc != "" && prev[1] != modDesc {
		return fmt.Errorf("conflicting module description for slug %q", slug)
	}
	if prev[1] == "" && modDesc != "" {
		moduleMeta[slug] = [2]string{prev[0], modDesc}
	}
	return nil
}

func buildClaimRecord(ok ownerKey, events []WireEvent, opts BuildOptions) (slug, modTitle, modDesc string, rec ClaimRecord, err error) {
	items := buildSortedCases(events)
	first := items[0].ev
	firstSec := derefString(first.Section)
	for _, p := range items[1:] {
		if p.ev.ClaimID != first.ClaimID || p.ev.Title != first.Title || p.ev.Summary != first.Summary || derefString(p.ev.Section) != firstSec {
			return "", "", "", ClaimRecord{}, fmt.Errorf("conflicting per-case claim metadata for %s.%s", ok.sourcePath, ok.qualname)
		}
	}

	statuses := make([]ClaimStatus, len(items))
	tagSet := make(map[string]struct{})
	isParam := false
	secDesc := ""
	for i, p := range items {
		statuses[i] = p.c.Status
		if p.ev.IsParametrized {
			isParam = true
		}
		if secDesc == "" && p.ev.SectionDescription != "" {
			secDesc = p.ev.SectionDescription
		}
		for _, tag := range p.ev.Tags {
			if tag != "" {
				tagSet[tag] = struct{}{}
			}
		}
	}

	bounded, omitted := boundCases(items)
	tags := slices.Sorted(maps.Keys(tagSet))
	if tags == nil {
		tags = []string{}
	}

	var src *SourceLocation
	if first.Source != nil {
		line := 0
		if opts.IncludeSourceLines {
			line = first.Source.Line
		}
		src = &SourceLocation{Path: first.Source.Path, Line: line}
	}

	declared := first.BaseDeclaredStatus
	if declared == "" {
		declared = first.DeclaredStatus
	}
	if declared == "" {
		declared = DeclaredImplemented
	}

	rec = ClaimRecord{
		Cases:              bounded,
		DeclaredStatus:     declared,
		ID:                 first.ClaimID,
		IDExplicit:         first.IDExplicit,
		IsParametrized:     isParam,
		OmittedCases:       omitted,
		Qualname:           first.Qualname,
		Section:            first.Section,
		SectionDescription: secDesc,
		Source:             src,
		Status:             WorstStatus(statuses),
		Summary:            first.Summary,
		Tags:               tags,
		Title:              first.Title,
	}
	return first.ModuleSlug, first.ModuleTitle, first.ModuleDescription, rec, nil
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func compareClaims(a, b ClaimRecord) int {
	aHasSec, bHasSec := 0, 0
	aSec, bSec := "", ""
	if a.Section != nil {
		aHasSec, aSec = 1, *a.Section
	}
	if b.Section != nil {
		bHasSec, bSec = 1, *b.Section
	}
	if c := cmp.Compare(aHasSec, bHasSec); c != 0 {
		return c
	}
	if c := cmp.Compare(aSec, bSec); c != 0 {
		return c
	}
	if c := cmp.Compare(a.ID, b.ID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Title, b.Title); c != 0 {
		return c
	}
	aPath, bPath := "", ""
	if a.Source != nil {
		aPath = a.Source.Path
	}
	if b.Source != nil {
		bPath = b.Source.Path
	}
	if c := cmp.Compare(aPath, bPath); c != 0 {
		return c
	}
	return cmp.Compare(a.Qualname, b.Qualname)
}

func findOpenItemReason(cl ClaimRecord) *string {
	for _, cs := range cl.Cases {
		if cs.Status == cl.Status && cs.Reason != nil && *cs.Reason != "" {
			return cs.Reason
		}
	}
	for _, cs := range cl.Cases {
		if cs.Reason != nil && *cs.Reason != "" {
			return cs.Reason
		}
	}
	return nil
}

func buildIndexReport(modules []ModuleReport, formats []OutputFormat, anchorFn func(ModuleReport) map[string]string) IndexReport {
	includeMD := slices.Contains(formats, FormatMarkdown)
	var allStatuses []ClaimStatus
	modSummaries := make([]ModuleSummary, 0, len(modules))
	openItems := make([]OpenItem, 0)
	byTag := make(map[string][]ClaimStatus)

	for _, mod := range modules {
		md := ""
		if includeMD {
			md = mod.Slug + ".md"
		}
		modSummaries = append(modSummaries, ModuleSummary{
			Counts:   mod.Counts,
			JSON:     "json/" + mod.Slug + ".json",
			Markdown: md,
			Slug:     mod.Slug,
			Summary:  ExtractModuleSummary(mod.Description, 140),
			Title:    mod.Title,
		})
		var anchors map[string]string
		if anchorFn != nil {
			anchors = anchorFn(mod)
		}
		for _, cl := range mod.Claims {
			allStatuses = append(allStatuses, cl.Status)
			for _, tag := range cl.Tags {
				byTag[tag] = append(byTag[tag], cl.Status)
			}
			if cl.Status != StatusBroken && cl.Status != StatusTodo {
				continue
			}
			openItems = append(openItems, OpenItem{
				Anchor:      anchors[cl.ID],
				ID:          cl.ID,
				IDExplicit:  cl.IDExplicit,
				ModuleSlug:  mod.Slug,
				ModuleTitle: mod.Title,
				Reason:      findOpenItemReason(cl),
				Status:      cl.Status,
				Title:       cl.Title,
			})
		}
	}

	slices.SortFunc(openItems, func(a, b OpenItem) int {
		if c := cmp.Compare(StatusSeverity(b.Status), StatusSeverity(a.Status)); c != 0 {
			return c
		}
		if c := cmp.Compare(a.ModuleSlug, b.ModuleSlug); c != 0 {
			return c
		}
		if c := cmp.Compare(a.ID, b.ID); c != 0 {
			return c
		}
		return cmp.Compare(a.Title, b.Title)
	})

	tagNames := slices.Sorted(maps.Keys(byTag))
	tags := make([]TagSummary, 0, len(tagNames))
	for _, t := range tagNames {
		tags = append(tags, TagSummary{Counts: CountStatuses(byTag[t]), Tag: t})
	}

	return IndexReport{
		Counts:        CountStatuses(allStatuses),
		Formats:       formats,
		Modules:       modSummaries,
		OpenItems:     openItems,
		SchemaVersion: SchemaVersion,
		Tags:          tags,
	}
}

// GroupModuleSections partitions claims into unsectioned claims and ordered sections.
func GroupModuleSections(claims []ClaimRecord) ([]ClaimRecord, []string, map[string][]ClaimRecord, map[string]string) {
	var unsectioned []ClaimRecord
	var sectionOrder []string
	sectionClaims := make(map[string][]ClaimRecord)
	sectionDescs := make(map[string]string)

	for _, cl := range claims {
		if cl.Section == nil {
			unsectioned = append(unsectioned, cl)
			continue
		}
		sec := *cl.Section
		if _, ok := sectionClaims[sec]; !ok {
			sectionOrder = append(sectionOrder, sec)
			sectionDescs[sec] = cl.SectionDescription
		} else if sectionDescs[sec] == "" && cl.SectionDescription != "" {
			sectionDescs[sec] = cl.SectionDescription
		}
		sectionClaims[sec] = append(sectionClaims[sec], cl)
	}
	return unsectioned, sectionOrder, sectionClaims, sectionDescs
}
