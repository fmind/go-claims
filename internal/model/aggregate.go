package model

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/fmind/go-claims/internal/sanitize"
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
	name    string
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
		params = map[string]any{} //allow:dynamic-map arbitrary claim Params map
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
		name:    c.CaseID,
		params:  compactDeterministicJSON(params),
		status:  string(c.Status),
		reason:  reason,
		steps:   compactDeterministicJSON(steps),
		records: compactDeterministicJSON(records),
	}
}

func compareCaseSortKey(a, b caseSortKey) int {
	if c := cmp.Compare(a.name, b.name); c != 0 {
		return c
	}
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

// BuildReports aggregates validated, sanitized wire events into deterministic module and index reports.
func BuildReports(events []WireEvent, opts BuildOptions) ([]ModuleReport, IndexReport, error) {
	mods, idx, _, err := BuildReportsWithDiagrams(events, opts)
	return mods, idx, err
}

// BuildReportsWithDiagrams aggregates validated wire events into module, index, and optional diagram reports.
func BuildReportsWithDiagrams(events []WireEvent, opts BuildOptions) ([]ModuleReport, IndexReport, *DiagramsReport, error) {
	scrubber := sanitize.NewPathScrubber(sanitize.PathConfig{RepoRoot: opts.RepoRoot})
	cleanEvents := make([]WireEvent, len(events))
	for i, ev := range events {
		clean, err := ValidateAndSanitizeWireEvent(ev, scrubber)
		if err != nil {
			return nil, IndexReport{}, nil, fmt.Errorf("invalid claim event %q: %w", sanitizeWireErrToken(ev.ClaimID, scrubber), err)
		}
		cleanEvents[i] = clean
	}

	grouped, err := groupEvents(cleanEvents)
	if err != nil {
		return nil, IndexReport{}, nil, err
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
	sectionMeta := make(map[[2]string]string)
	for _, ok := range keys {
		slug, modTitle, modDesc, rec, err := buildClaimRecord(ok, grouped[ok], opts)
		if err != nil {
			return nil, IndexReport{}, nil, err
		}
		if err := mergeModuleMeta(moduleMeta, slug, modTitle, modDesc); err != nil {
			return nil, IndexReport{}, nil, err
		}
		if err := mergeSectionMeta(sectionMeta, slug, rec.Section, rec.SectionDescription); err != nil {
			return nil, IndexReport{}, nil, err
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

	implementedClaims := make(map[[2]string]bool)
	for _, mod := range modules {
		for _, cl := range mod.Claims {
			if cl.Status == StatusImplemented {
				implementedClaims[[2]string{mod.Slug, cl.ID}] = true
			}
		}
	}

	if err := ValidateRequirements(modules, opts); err != nil {
		return nil, IndexReport{}, nil, err
	}

	diagrams, diagramSummaries, err := buildDiagramsFromClean(cleanEvents, implementedClaims, opts)
	if err != nil {
		return nil, IndexReport{}, nil, err
	}
	reqMD := ""
	if opts.Markdown && HasResolvedRequirementEdges(modules) {
		reqMD = RequirementsMarkdownRel
	}
	index := buildIndexReport(modules, diagramSummaries, reqMD, opts.Markdown)
	return modules, index, diagrams, nil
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
			params = map[string]any{} //allow:dynamic-map arbitrary claim Params map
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
			CaseID:  ev.CaseID,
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

func mergeSectionMeta(sectionMeta map[[2]string]string, slug string, section *string, desc string) error {
	if section == nil || *section == "" || desc == "" {
		return nil
	}
	key := [2]string{slug, *section}
	if prev, exists := sectionMeta[key]; exists && prev != desc {
		return fmt.Errorf("conflicting section description for %q in module %q", *section, slug)
	}
	sectionMeta[key] = desc
	return nil
}

func buildClaimRecord(ok ownerKey, events []WireEvent, opts BuildOptions) (slug, modTitle, modDesc string, rec ClaimRecord, err error) {
	items := buildSortedCases(events)
	first := items[0].ev
	firstSec := derefString(first.Section)
	for _, p := range items[1:] {
		if p.ev.ClaimID != first.ClaimID || p.ev.Title != first.Title || p.ev.Summary != first.Summary || derefString(p.ev.Section) != firstSec || !slices.Equal(p.ev.Requires, first.Requires) {
			return "", "", "", ClaimRecord{}, fmt.Errorf("conflicting per-case claim metadata for %s.%s", ok.sourcePath, ok.qualname)
		}
	}

	statuses := make([]ClaimStatus, len(items))
	tagSet := make(map[string]struct{})
	isParam := false
	secDesc := ""
	for i, p := range items {
		statuses[i] = p.c.Status
		if p.ev.IsParameterized {
			isParam = true
		}
		if p.ev.SectionDescription != "" {
			if secDesc != "" && secDesc != p.ev.SectionDescription {
				return "", "", "", ClaimRecord{}, fmt.Errorf("conflicting per-case section description for %s.%s", ok.sourcePath, ok.qualname)
			}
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
		IsParameterized:    isParam,
		OmittedCases:       omitted,
		Qualname:           first.Qualname,
		Requires:           slices.Clone(first.Requires),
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

func buildIndexReport(modules []ModuleReport, diagrams []DiagramSummary, requirementsMD string, includeMD bool) IndexReport {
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
		for _, cl := range mod.Claims {
			allStatuses = append(allStatuses, cl.Status)
			for _, tag := range cl.Tags {
				byTag[tag] = append(byTag[tag], cl.Status)
			}
			if cl.Status != StatusBroken && cl.Status != StatusTodo && cl.Status != StatusSkipped {
				continue
			}
			openItems = append(openItems, OpenItem{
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

	var diagJSON string
	if len(diagrams) > 0 {
		diagJSON = "json/diagrams.json"
	}

	return IndexReport{
		Counts:               CountStatuses(allStatuses),
		Diagrams:             diagrams,
		DiagramsJSON:         diagJSON,
		Markdown:             includeMD,
		Modules:              modSummaries,
		OpenItems:            openItems,
		RequirementsMarkdown: requirementsMD,
		SchemaVersion:        SchemaVersion,
		Tags:                 tags,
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
