package render

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/sanitize"
)

const (
	maxPaddedRowWidth   = 240
	maxPaddedTableBytes = 256 << 10
)

func formatStatus(status model.ClaimStatus) string {
	return "[" + string(status) + "]"
}

func renderCompactTable(headers []string, rows [][]string, rightAlign map[int]bool) []string {
	seps := make([]string, len(headers))
	for i := range headers {
		if rightAlign[i] {
			seps[i] = "--:"
		} else {
			seps[i] = "---"
		}
	}
	lines := make([]string, 0, len(rows)+2)
	lines = append(lines, "| "+strings.Join(headers, " | ")+" |", "| "+strings.Join(seps, " | ")+" |")
	for _, r := range rows {
		lines = append(lines, "| "+strings.Join(r, " | ")+" |")
	}
	return lines
}

func renderTable(headers []string, rows [][]string, rightAlign map[int]bool) []string {
	widths := make([]int, len(headers))
	rowWidth := len(headers)*3 + 1
	for i, h := range headers {
		widths[i] = max(3, utf8.RuneCountInString(h))
		for _, r := range rows {
			widths[i] = max(widths[i], utf8.RuneCountInString(r[i]))
		}
		rowWidth += widths[i]
	}
	if rowWidth > maxPaddedRowWidth || (len(rows)+2)*rowWidth > maxPaddedTableBytes {
		return renderCompactTable(headers, rows, rightAlign)
	}
	formatRow := func(cells []string, padRight bool) string {
		parts := make([]string, len(cells))
		for i, c := range cells {
			pad := max(widths[i]-utf8.RuneCountInString(c), 0)
			if padRight && rightAlign[i] {
				parts[i] = strings.Repeat(" ", pad) + c
			} else {
				parts[i] = c + strings.Repeat(" ", pad)
			}
		}
		return "| " + strings.Join(parts, " | ") + " |"
	}
	seps := make([]string, len(headers))
	for i := range headers {
		if rightAlign[i] {
			seps[i] = strings.Repeat("-", widths[i]-1) + ":"
		} else {
			seps[i] = strings.Repeat("-", widths[i])
		}
	}
	lines := make([]string, 0, len(rows)+2)
	lines = append(lines, formatRow(headers, false), "| "+strings.Join(seps, " | ")+" |")
	for _, r := range rows {
		lines = append(lines, formatRow(r, true))
	}
	return lines
}

func renderCountsTable(counts model.StatusCounts) []string {
	return renderTable(
		[]string{"Total", "Implemented", "Todo", "Skipped", "Broken"},
		[][]string{{
			strconv.Itoa(counts.Total),
			strconv.Itoa(counts.Implemented),
			strconv.Itoa(counts.Todo),
			strconv.Itoa(counts.Skipped),
			strconv.Itoa(counts.Broken),
		}},
		map[int]bool{0: true, 1: true, 2: true, 3: true, 4: true},
	)
}

func renderSteps(steps []model.StepRecord, indent int) []string {
	var lines []string
	prefix := strings.Repeat("  ", indent)
	for _, st := range steps {
		mark := " "
		if st.Status == model.StepPassed {
			mark = "x"
		}
		suffix := ""
		if st.Status != model.StepPassed {
			suffix = " [" + string(st.Status) + "]"
		}
		line := strings.TrimRight(prefix+"- ["+mark+"] "+EscapeMDItemText(st.Title)+suffix, " \t")
		lines = append(lines, line)
		if len(st.Children) > 0 {
			lines = append(lines, renderSteps(st.Children, indent+1)...)
		}
	}
	return lines
}

func renderStepsBlock(steps []model.StepRecord) []string {
	if len(steps) == 0 {
		return nil
	}
	rendered := renderSteps(steps, 0)
	out := make([]string, 0, 2+len(rendered))
	out = append(out, "Steps:", "")
	return append(out, rendered...)
}

func renderRecordsBlock(records []model.RecordEntry) []string {
	items := make([]string, 0, len(records))
	for _, entry := range records {
		if entry.Key != "" {
			items = append(items, "- "+FormatCodeSpan(entry.Key, false)+": "+FormatCodeSpan(sanitize.FormatValueDisplay(entry.Value), false))
		} else if entry.Text != "" {
			items = append(items, "- "+EscapeMDItemText(entry.Text))
		}
	}
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, 2+len(items))
	out = append(out, "Records:", "")
	return append(out, items...)
}

func formatSourceLink(source *model.SourceLocation, rootPath, claimsDir string) string {
	if source == nil {
		return ""
	}
	cleanSource, err := sanitize.CleanRepoRelativePath(source.Path)
	if err != nil {
		return ""
	}
	target := filepath.Join(rootPath, filepath.FromSlash(cleanSource))
	rel, err := filepath.Rel(claimsDir, target)
	if err != nil {
		rel = cleanSource
	}
	relSlash := filepath.ToSlash(rel)
	if !strings.HasPrefix(relSlash, "../") && !strings.HasPrefix(relSlash, "/") {
		relSlash = "./" + relSlash
	}
	encoded := EncodeMDLinkPath(relSlash)
	if source.Line > 0 {
		return encoded + "#L" + strconv.Itoa(source.Line)
	}
	return encoded
}

func formatSourceLabel(source *model.SourceLocation) string {
	clean := sanitize.StripUnsafeUnicode(path.Clean(source.Path), false)
	if source.Line > 0 {
		return clean + "#L" + strconv.Itoa(source.Line)
	}
	return clean
}

func formatSourceMarkdownLink(source *model.SourceLocation, rootPath, claimsDir string, inTable bool) string {
	link := formatSourceLink(source, rootPath, claimsDir)
	if link == "" {
		return ""
	}
	return "[" + FormatCodeSpan(formatSourceLabel(source), inTable) + "](" + link + ")"
}

func formatSourceWithQualname(source *model.SourceLocation, qualname, rootPath, claimsDir string, inTable bool) string {
	link := formatSourceMarkdownLink(source, rootPath, claimsDir, inTable)
	if link == "" {
		return ""
	}
	if qualname == "" {
		return link
	}
	return link + " (" + FormatCodeSpan(qualname, inTable) + ")"
}

func formatReasonLine(status model.ClaimStatus, reason string) string {
	label := "Reason"
	if status == model.StatusBroken {
		label = "Error"
	}
	return label + ": " + EscapeMDInline(reason)
}

func renderMetadataBlock(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, 2+len(items))
	out = append(out, "Metadata:", "")
	for _, item := range items {
		out = append(out, "- "+item)
	}
	return out
}

// ClaimRef identifies a claim's owning module, status, and heading anchor for cross-module Requires links and dependency diagrams.
type ClaimRef struct {
	Anchor      string
	ModuleSlug  string
	ModuleTitle string
	Status      model.ClaimStatus
}

// ComputeClaimRefs maps claimID -> ClaimRef across all modules in the suite.
func ComputeClaimRefs(mods []model.ModuleReport, anchorsByModule map[string]map[string]string) map[string]ClaimRef {
	refs := make(map[string]ClaimRef)
	for _, mod := range mods {
		modAnchors := anchorsByModule[mod.Slug]
		for _, cl := range mod.Claims {
			refs[cl.ID] = ClaimRef{
				Anchor:      modAnchors[cl.ID],
				ModuleSlug:  mod.Slug,
				ModuleTitle: mod.Title,
				Status:      cl.Status,
			}
		}
	}
	return refs
}

func formatRequiresMetadataLinks(currentModSlug string, requires []string, claimRefs map[string]ClaimRef) string {
	links := make([]string, len(requires))
	for i, reqID := range requires {
		if ref, ok := claimRefs[reqID]; ok {
			var target string
			switch {
			case ref.ModuleSlug == currentModSlug && ref.Anchor != "":
				target = "#" + ref.Anchor
			case ref.Anchor != "":
				target = EncodeMDLinkPath(ref.ModuleSlug+".md") + "#" + ref.Anchor
			default:
				target = EncodeMDLinkPath(ref.ModuleSlug + ".md")
			}
			links[i] = "[" + EscapeMDHeading(reqID, false) + "](" + target + ")"
			continue
		}
		links[i] = FormatCodeSpan(reqID, false)
	}
	return strings.Join(links, ", ")
}

func renderClaimMetadata(currentModSlug string, cl model.ClaimRecord, rootPath, claimsDir string, diagrams []DiagramRef, claimRefs map[string]ClaimRef) []string {
	items := []string{"Status: " + formatStatus(cl.Status)}
	if src := formatSourceWithQualname(cl.Source, cl.Qualname, rootPath, claimsDir, false); src != "" {
		items = append(items, "Source: "+src)
	}
	if len(cl.Requires) > 0 {
		items = append(items, "Requires: "+formatRequiresMetadataLinks(currentModSlug, cl.Requires, claimRefs))
	}
	if len(cl.Tags) > 0 {
		spans := make([]string, len(cl.Tags))
		for i, t := range cl.Tags {
			spans[i] = FormatCodeSpan(t, false)
		}
		items = append(items, "Tags: "+strings.Join(spans, " "))
	}
	if len(diagrams) > 0 {
		links := make([]string, len(diagrams))
		for i, d := range diagrams {
			links[i] = "[" + EscapeMDHeading(d.Title, false) + "](" + EncodeMDLinkPath("diagrams/"+d.Slug+".md") + ")"
		}
		items = append(items, "Diagrams: "+strings.Join(links, ", "))
	}
	return renderMetadataBlock(items)
}

func renderSingleCase(cs model.CaseRecord) []string {
	var lines []string
	if steps := renderStepsBlock(cs.Steps); len(steps) > 0 {
		lines = append(lines, "")
		lines = append(lines, steps...)
	}
	if cs.Reason != nil && *cs.Reason != "" && (cs.Status == model.StatusTodo || cs.Status == model.StatusSkipped || cs.Status == model.StatusBroken) {
		lines = append(lines, "", formatReasonLine(cs.Status, *cs.Reason))
	}
	if recs := renderRecordsBlock(cs.Records); len(recs) > 0 {
		lines = append(lines, "")
		lines = append(lines, recs...)
	}
	return lines
}

func renderParameterizedCaseDetails(cases []model.CaseRecord, omitted int) []string {
	type detail struct {
		cs    model.CaseRecord
		steps []string
		recs  []string
	}
	var nonEmpty []detail
	for _, cs := range cases {
		st := renderStepsBlock(cs.Steps)
		rc := renderRecordsBlock(cs.Records)
		if len(st) > 0 || len(rc) > 0 {
			nonEmpty = append(nonEmpty, detail{cs: cs, steps: st, recs: rc})
		}
	}
	if len(nonEmpty) == 0 {
		return nil
	}
	if omitted == 0 && len(cases) > 1 && len(nonEmpty) == len(cases) {
		same := true
		for _, d := range nonEmpty[1:] {
			if !slices.Equal(d.steps, nonEmpty[0].steps) || !slices.Equal(d.recs, nonEmpty[0].recs) {
				same = false
				break
			}
		}
		if same {
			return appendCaseBlocks(nil, nonEmpty[0].steps, nonEmpty[0].recs)
		}
	}
	var lines []string
	for _, d := range nonEmpty {
		lines = append(lines, "", "Case "+FormatCodeSpan(formatCaseLabel(d.cs), false)+":")
		lines = appendCaseBlocks(lines, d.steps, d.recs)
	}
	return lines
}

func formatCaseLabel(cs model.CaseRecord) string {
	if cs.CaseID != "" {
		return cs.CaseID
	}
	if len(cs.Params) == 0 {
		return string(cs.Status)
	}
	keys := slices.Sorted(maps.Keys(cs.Params))
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + sanitize.FormatValueDisplay(cs.Params[k])
	}
	return strings.Join(parts, ", ")
}

func appendCaseBlocks(lines, steps, recs []string) []string {
	if len(steps) > 0 {
		lines = append(lines, "")
		lines = append(lines, steps...)
	}
	if len(recs) > 0 {
		lines = append(lines, "")
		lines = append(lines, recs...)
	}
	return lines
}

func collectParamCaseMeta(cases []model.CaseRecord) (keys []string, hasNames, hasReasons bool) {
	keySet := make(map[string]struct{})
	for _, cs := range cases {
		if cs.CaseID != "" {
			hasNames = true
		}
		for k := range cs.Params {
			keySet[k] = struct{}{}
		}
		if cs.Reason != nil && *cs.Reason != "" && (cs.Status == model.StatusTodo || cs.Status == model.StatusSkipped || cs.Status == model.StatusBroken) {
			hasReasons = true
		}
	}
	return slices.Sorted(maps.Keys(keySet)), hasNames, hasReasons
}

func parameterizedCaseRow(cs model.CaseRecord, keys []string, hasNames, hasReasons bool, colCount int) []string {
	row := make([]string, 0, colCount)
	if hasNames {
		nameCell := ""
		if cs.CaseID != "" {
			nameCell = EscapeMDHeading(cs.CaseID, true)
		}
		row = append(row, nameCell)
	}
	for _, k := range keys {
		if v, ok := cs.Params[k]; ok {
			row = append(row, FormatCodeSpan(sanitize.TruncateText(sanitize.FormatValueDisplay(v), sanitize.MaxStringLen), true))
		} else {
			row = append(row, "")
		}
	}
	row = append(row, formatStatus(cs.Status))
	if hasReasons {
		details := ""
		if cs.Reason != nil && *cs.Reason != "" && cs.Status != model.StatusImplemented {
			details = EscapeMDInline(*cs.Reason)
		}
		row = append(row, details)
	}
	return row
}

func renderParameterizedCases(cases []model.CaseRecord, omitted int) []string {
	keys, hasNames, hasReasons := collectParamCaseMeta(cases)
	headers := make([]string, 0, len(keys)+3)
	if hasNames {
		headers = append(headers, "Case")
	}
	for _, k := range keys {
		headers = append(headers, EscapeMDInline(k))
	}
	headers = append(headers, "Status")
	if hasReasons {
		headers = append(headers, "Details")
	}

	rows := make([][]string, len(cases))
	for i, cs := range cases {
		rows[i] = parameterizedCaseRow(cs, keys, hasNames, hasReasons, len(headers))
	}
	lines := []string{""}
	lines = append(lines, renderTable(headers, rows, nil)...)
	if omitted > 0 {
		lines = append(lines, "", fmt.Sprintf("... and %d more case(s) omitted.", omitted))
	}
	lines = append(lines, renderParameterizedCaseDetails(cases, omitted)...)
	return lines
}

func linkIfAnchor(label, anchor string) string {
	if anchor == "" {
		return label
	}
	return "[" + label + "](#" + anchor + ")"
}

func overviewRow(cl model.ClaimRecord, anchor, srcCell string, hasSections, hasExplicitID bool) []string {
	row := make([]string, 0, 5)
	row = append(row, formatStatus(cl.Status))
	if hasSections {
		secCell := ""
		if cl.Section != nil {
			secCell = EscapeMDHeading(*cl.Section, true)
		}
		row = append(row, secCell)
	}
	titleText := EscapeMDHeading(cl.Title, true)
	if !hasExplicitID {
		return append(row, linkIfAnchor(titleText, anchor), srcCell)
	}
	if cl.IDExplicit {
		return append(row, linkIfAnchor(EscapeMDHeading(cl.ID, true), anchor), titleText, srcCell)
	}
	return append(row, "", linkIfAnchor(titleText, anchor), srcCell)
}

func renderOverviewTable(claims []model.ClaimRecord, anchors map[string]string, rootPath, claimsDir string) []string {
	sectionSet := make(map[string]struct{})
	hasExplicitID := false
	for _, cl := range claims {
		if cl.Section != nil && *cl.Section != "" {
			sectionSet[*cl.Section] = struct{}{}
		}
		if cl.IDExplicit {
			hasExplicitID = true
		}
	}
	hasSections := len(sectionSet) >= 2
	headers := make([]string, 0, 5)
	headers = append(headers, "Status")
	if hasSections {
		headers = append(headers, "Section")
	}
	if hasExplicitID {
		headers = append(headers, "ID")
	}
	headers = append(headers, "Title", "Source")

	rows := make([][]string, len(claims))
	for i, cl := range claims {
		srcCell := formatSourceWithQualname(cl.Source, cl.Qualname, rootPath, claimsDir, true)
		rows[i] = overviewRow(cl, anchors[cl.ID], srcCell, hasSections, hasExplicitID)
	}
	table := renderTable(headers, rows, nil)
	out := make([]string, 0, 2+len(table))
	out = append(out, "## Overview", "")
	return append(out, table...)
}

func renderClaim(currentModSlug string, cl model.ClaimRecord, headingLevel, rootPath, claimsDir string, diagrams []DiagramRef, claimRefs map[string]ClaimRef) []string {
	heading := headingLevel + " " + formatClaimHeadingLabel(cl.IDExplicit, cl.ID, cl.Title, false)
	lines := []string{"", heading}
	if cl.Summary != "" {
		if mdSummary := SanitizeMarkdownBody(cl.Summary); mdSummary != "" {
			lines = append(lines, "", mdSummary)
		}
	}
	if cl.IsParameterized || len(cl.Cases) > 1 || (len(cl.Cases) == 1 && (len(cl.Cases[0].Params) > 0 || cl.Cases[0].CaseID != "")) {
		lines = append(lines, renderParameterizedCases(cl.Cases, cl.OmittedCases)...)
	} else if len(cl.Cases) == 1 {
		lines = append(lines, renderSingleCase(cl.Cases[0])...)
	}
	lines = append(lines, "")
	return append(lines, renderClaimMetadata(currentModSlug, cl, rootPath, claimsDir, diagrams, claimRefs)...)
}

// RenderModuleMarkdown renders deterministic GFM for a single module report without diagram links.
// When anchors is nil, heading anchors are computed from report.
func RenderModuleMarkdown(report model.ModuleReport, rootPath, claimsDir string, anchors map[string]string) string {
	return RenderModuleMarkdownWithLinks(report, rootPath, claimsDir, anchors, nil, nil)
}

// RenderModuleMarkdownWithDiagrams renders deterministic GFM for a single module report with optional
// forward links in each claim's Metadata block to diagram groups proven by that claim.
func RenderModuleMarkdownWithDiagrams(report model.ModuleReport, rootPath, claimsDir string, anchors map[string]string, claimDiagrams map[string][]DiagramRef) string {
	return RenderModuleMarkdownWithLinks(report, rootPath, claimsDir, anchors, claimDiagrams, nil)
}

func renderModuleDepsSection(report model.ModuleReport, claimRefs map[string]ClaimRef) []string {
	src, note := renderModuleDepsMermaid(report, claimRefs)
	if src == "" && note == "" {
		return nil
	}
	lines := []string{"", "## Dependencies"}
	if note != "" {
		lines = append(lines, "", note)
	}
	return append(lines, wrapMermaidFence(src)...)
}

// RenderModuleMarkdownWithLinks renders deterministic GFM for a single module report with diagram links
// and cross-module Requires claim links.
func RenderModuleMarkdownWithLinks(report model.ModuleReport, rootPath, claimsDir string, anchors map[string]string, claimDiagrams map[string][]DiagramRef, claimRefs map[string]ClaimRef) string {
	lines := []string{
		"# " + EscapeMDHeading(report.Title, false),
	}
	if report.Description != "" {
		if mdDesc := SanitizeMarkdownBody(report.Description); mdDesc != "" {
			lines = append(lines, "", mdDesc)
		}
	}
	lines = append(lines, "")
	lines = append(lines, renderCountsTable(report.Counts)...)

	if anchors == nil {
		anchors = ComputeModuleClaimAnchors(report)
	}
	if len(report.Claims) > 0 {
		lines = append(lines, "")
		lines = append(lines, renderOverviewTable(report.Claims, anchors, rootPath, claimsDir)...)
	}
	if deps := renderModuleDepsSection(report, claimRefs); len(deps) > 0 {
		lines = append(lines, deps...)
	}

	unsectioned, sectionOrder, sectionClaims, sectionDescs := model.GroupModuleSections(report.Claims)
	for _, cl := range unsectioned {
		lines = append(lines, renderClaim(report.Slug, cl, "##", rootPath, claimsDir, claimDiagrams[cl.ID], claimRefs)...)
	}
	for _, sec := range sectionOrder {
		lines = append(lines, "", "## "+EscapeMDHeading(sec, false))
		if desc := sectionDescs[sec]; desc != "" {
			if mdSec := SanitizeMarkdownBody(desc); mdSec != "" {
				lines = append(lines, "", mdSec)
			}
		}
		for _, cl := range sectionClaims[sec] {
			lines = append(lines, renderClaim(report.Slug, cl, "###", rootPath, claimsDir, claimDiagrams[cl.ID], claimRefs)...)
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// RenderIndexMarkdown renders deterministic GFM for claims/README.md without diagram sections.
func RenderIndexMarkdown(report model.IndexReport, anchorsByModule map[string]map[string]string, hasContext bool) string {
	return RenderIndexMarkdownWithDiagrams(report, nil, nil, anchorsByModule, hasContext, "")
}

// RenderIndexMarkdownWithDiagrams renders deterministic GFM for claims/README.md with optional
// CONTEXT.md lead summary, semantic diagram groups, and requirement overview links.
func RenderIndexMarkdownWithDiagrams(report model.IndexReport, diagrams *model.DiagramsReport, reqFact *model.RequirementsFact, anchorsByModule map[string]map[string]string, hasContext bool, contextSummary string) string {
	lines := []string{
		"# Claims",
	}
	if cleanSummary := formatSafeLeadParagraph(contextSummary); cleanSummary != "" {
		lines = append(lines, "", cleanSummary)
	}
	if hasContext {
		lines = append(lines, "", "See [CONTEXT.md](CONTEXT.md) for background context and agreed assumptions.")
	}
	lines = append(lines, "")
	lines = append(lines, renderCountsTable(report.Counts)...)
	lines = append(lines, renderIndexModulesTable(report.Modules)...)
	lines = append(lines, renderIndexOpenItemsTable(report.OpenItems, anchorsByModule)...)
	lines = append(lines, renderIndexDiagramsSection(diagrams, reqFact)...)
	lines = append(lines, renderIndexTagsTable(report.Tags)...)
	return strings.Join(lines, "\n") + "\n"
}

func formatSafeLeadParagraph(summary string) string {
	single := sanitize.SanitizeSingleLine(summary, nil, 240, nil)
	if single == "" {
		return ""
	}
	escaped := strings.TrimSpace(EscapeMDItemText(single))
	if escaped == "" {
		return ""
	}
	// Neutralize remaining block-start characters (blockquotes, list items, thematic breaks, ordered lists).
	if strings.HasPrefix(escaped, ">") || strings.HasPrefix(escaped, "-") || strings.HasPrefix(escaped, "+") {
		escaped = `\` + escaped
	} else {
		i := 0
		for i < len(escaped) && escaped[i] >= '0' && escaped[i] <= '9' {
			i++
		}
		if i > 0 && i < len(escaped) && (escaped[i] == '.' || escaped[i] == ')') {
			escaped = escaped[:i] + `\` + escaped[i:]
		}
	}
	return escaped
}

func renderIndexModulesTable(modules []model.ModuleSummary) []string {
	if len(modules) == 0 {
		return nil
	}
	hasSummary := slices.ContainsFunc(modules, func(m model.ModuleSummary) bool { return m.Summary != "" })
	headers := []string{"Module", "Total", "Implemented", "Todo", "Skipped", "Broken"}
	rightAlign := map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true}
	if hasSummary {
		headers = []string{"Module", "Summary", "Total", "Implemented", "Todo", "Skipped", "Broken"}
		rightAlign = map[int]bool{2: true, 3: true, 4: true, 5: true, 6: true}
	}
	rows := make([][]string, len(modules))
	for i, m := range modules {
		link := "[" + EscapeMDHeading(m.Title, true) + "](" + EncodeMDLinkPath(m.Slug+".md") + ")"
		counts := []string{
			strconv.Itoa(m.Counts.Total),
			strconv.Itoa(m.Counts.Implemented),
			strconv.Itoa(m.Counts.Todo),
			strconv.Itoa(m.Counts.Skipped),
			strconv.Itoa(m.Counts.Broken),
		}
		if hasSummary {
			rows[i] = append([]string{link, EscapeMDHeading(m.Summary, true)}, counts...)
		} else {
			rows[i] = append([]string{link}, counts...)
		}
	}
	return append([]string{"", "## Modules", ""}, renderTable(headers, rows, rightAlign)...)
}

func renderIndexOpenItemsTable(items []model.OpenItem, anchorsByModule map[string]map[string]string) []string {
	if len(items) == 0 {
		return nil
	}
	hasDetails := slices.ContainsFunc(items, func(item model.OpenItem) bool { return item.Reason != nil && *item.Reason != "" })
	headers := []string{"Status", "Module", "Claim"}
	if hasDetails {
		headers = append(headers, "Details")
	}
	rows := make([][]string, len(items))
	for i, item := range items {
		modFile := EncodeMDLinkPath(item.ModuleSlug + ".md")
		modLink := "[" + EscapeMDHeading(item.ModuleTitle, true) + "](" + modFile + ")"
		label := formatClaimHeadingLabel(item.IDExplicit, item.ID, item.Title, true)
		target := modFile
		if anchor := anchorsByModule[item.ModuleSlug][item.ID]; anchor != "" {
			target = modFile + "#" + anchor
		}
		row := []string{formatStatus(item.Status), modLink, "[" + label + "](" + target + ")"}
		if hasDetails {
			detail := ""
			if item.Reason != nil {
				detail = EscapeMDInline(*item.Reason)
			}
			row = append(row, detail)
		}
		rows[i] = row
	}
	return append([]string{"", "## Open Items", ""}, renderTable(headers, rows, nil)...)
}

func renderIndexTagsTable(tags []model.TagSummary) []string {
	if len(tags) == 0 {
		return nil
	}
	rows := make([][]string, len(tags))
	for i, tag := range tags {
		rows[i] = []string{
			FormatCodeSpan(tag.Tag, true),
			strconv.Itoa(tag.Counts.Total),
			strconv.Itoa(tag.Counts.Implemented),
			strconv.Itoa(tag.Counts.Todo),
			strconv.Itoa(tag.Counts.Skipped),
			strconv.Itoa(tag.Counts.Broken),
		}
	}
	table := renderTable(
		[]string{"Tag", "Total", "Implemented", "Todo", "Skipped", "Broken"},
		rows,
		map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true},
	)
	return append([]string{"", "## Tags", ""}, table...)
}

// SortedPreviewFiles orders preview entries deterministically (index files first, then diagrams, then module files).
func SortedPreviewFiles(files map[string]string) []string {
	keys := slices.Collect(maps.Keys(files))
	rank := func(name string) int {
		switch {
		case name == "README.md" || name == "json/index.json":
			return 0
		case name == "json/diagrams.json":
			return 1
		case strings.HasPrefix(name, "diagrams/"):
			return 2
		default:
			return 3
		}
	}
	slices.SortFunc(keys, func(a, b string) int {
		if c := cmp.Compare(rank(a), rank(b)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	return keys
}
