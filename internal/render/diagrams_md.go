package render

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/fmind/go-claims/internal/model"
)

// DiagramRef identifies one generated diagram group page linked from proving claims.
type DiagramRef struct {
	Slug  string
	Title string
}

// ComputeClaimDiagrams maps moduleSlug -> claimID -> deterministically ordered diagram groups
// proven by that claim.
func ComputeClaimDiagrams(diagrams *model.DiagramsReport) map[string]map[string][]DiagramRef {
	if diagrams == nil || len(diagrams.Groups) == 0 {
		return nil
	}
	out := make(map[string]map[string][]DiagramRef)
	for _, g := range diagrams.Groups {
		if len(g.Boundaries) == 0 && len(g.Packages) == 0 && len(g.Entities) == 0 && len(g.States) == 0 && len(g.Sequences) == 0 {
			continue
		}
		_, prov := summarizeDiagramGroup(g)
		ref := DiagramRef{Slug: g.Slug, Title: g.Title}
		for _, p := range prov {
			if out[p.ModuleSlug] == nil {
				out[p.ModuleSlug] = make(map[string][]DiagramRef)
			}
			out[p.ModuleSlug][p.ClaimID] = append(out[p.ModuleSlug][p.ClaimID], ref)
		}
	}
	for _, byClaim := range out {
		for cid, refs := range byClaim {
			slices.SortFunc(refs, func(a, b DiagramRef) int {
				return cmp.Compare(a.Slug, b.Slug)
			})
			byClaim[cid] = slices.CompactFunc(refs, func(a, b DiagramRef) bool {
				return a.Slug == b.Slug
			})
		}
	}
	return out
}

func formatProvenanceLinks(list []model.Provenance, anchorsByModule map[string]map[string]string, rootPath, baseDir string, inTable bool) string {
	if len(list) == 0 {
		return ""
	}
	parts := make([]string, 0, len(list))
	for _, p := range list {
		modFile := EncodeMDLinkPath("../" + p.ModuleSlug + ".md")
		target := modFile
		if anchor := anchorsByModule[p.ModuleSlug][p.ClaimID]; anchor != "" {
			target = modFile + "#" + anchor
		}
		entry := "[" + EscapeMDHeading(p.ClaimID, inTable) + "](" + target + ")"
		if !inTable && p.Source != nil && rootPath != "" && baseDir != "" {
			if srcLink := formatSourceMarkdownLink(p.Source, rootPath, baseDir, inTable); srcLink != "" {
				entry += " (" + srcLink + ")"
			}
		}
		parts = append(parts, entry)
	}
	return strings.Join(parts, ", ")
}

func pluralize(n int, singular, plural string) string {
	if n == 1 {
		return "1 " + singular
	}
	return strconv.Itoa(n) + " " + plural
}

func mergeGroupProvenance(lists ...[]model.Provenance) []model.Provenance {
	seen := make(map[[2]string]bool)
	var out []model.Provenance
	for _, list := range lists {
		for _, p := range list {
			key := [2]string{p.ModuleSlug, p.ClaimID}
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, p)
		}
	}
	return out
}

func summarizeDiagramGroup(g model.DiagramGroup) (summary string, prov []model.Provenance) {
	var parts []string
	for _, pf := range g.Packages {
		s := pluralize(len(pf.Packages), "package", "packages") + ", " + pluralize(len(pf.DirectEdges), "import", "imports")
		if len(pf.ExternalDeps) > 0 {
			s += ", " + pluralize(len(pf.ExternalDeps), "external dep", "external deps")
		}
		if len(pf.Policies) > 0 {
			s += ", " + pluralize(len(pf.Policies), "policy", "policies")
		}
		parts = append(parts, s)
		prov = mergeGroupProvenance(prov, pf.Provenance)
	}
	if len(g.Boundaries) > 0 {
		parts = append(parts, pluralize(len(g.Boundaries), "boundary", "boundaries"))
		for _, bf := range g.Boundaries {
			prov = mergeGroupProvenance(prov, bf.Provenance)
		}
	}
	if len(g.Entities) > 0 {
		conCount := 0
		for _, e := range g.Entities {
			conCount += len(e.Constraints)
			prov = mergeGroupProvenance(prov, e.Provenance)
		}
		s := pluralize(len(g.Entities), "entity", "entities")
		if conCount > 0 {
			s += ", " + pluralize(conCount, "constraint", "constraints")
		}
		parts = append(parts, s)
	}
	if len(g.States) > 0 {
		validCount, rejCount, unreachedCount := 0, 0, 0
		for _, sm := range g.States {
			prov = mergeGroupProvenance(prov, sm.Provenance)
			unreachedCount += len(sm.UnreachedStates)
			for _, tr := range sm.Transitions {
				if tr.Rejected {
					rejCount++
				} else {
					validCount++
				}
				prov = mergeGroupProvenance(prov, tr.Provenance)
			}
		}
		s := pluralize(len(g.States), "state diagram", "state diagrams") + " (" + pluralize(validCount, "transition", "transitions")
		if rejCount > 0 {
			s += ", " + pluralize(rejCount, "rejected guard", "rejected guards")
		}
		if unreachedCount > 0 {
			s += ", " + pluralize(unreachedCount, "unreached state", "unreached states")
		}
		s += ")"
		parts = append(parts, s)
	}
	if len(g.Sequences) > 0 {
		msgCount := 0
		for _, seq := range g.Sequences {
			msgCount += len(seq.Messages)
			prov = mergeGroupProvenance(prov, seq.Provenance)
		}
		parts = append(parts, pluralize(len(g.Sequences), "sequence", "sequences")+" ("+pluralize(msgCount, "message", "messages")+")")
	}
	return strings.Join(parts, ", "), prov
}

func formatKindsSpans(kinds []string) string {
	spans := make([]string, len(kinds))
	for i, k := range kinds {
		spans[i] = FormatCodeSpan(k, true)
	}
	return strings.Join(spans, ", ")
}

func renderIndexDiagramsSection(diagrams *model.DiagramsReport, reqFact *model.RequirementsFact) []string {
	type indexDiagRow struct {
		slug  string
		cells []string
	}
	var entries []indexDiagRow
	if diagrams != nil {
		for _, g := range diagrams.Groups {
			summary, prov := summarizeDiagramGroup(g)
			target := EncodeMDLinkPath("diagrams/" + g.Slug + ".md")
			entries = append(entries, indexDiagRow{
				slug: g.Slug,
				cells: []string{
					"[" + EscapeMDHeading(g.Title, true) + "](" + target + ")",
					formatKindsSpans(g.Kinds),
					summary,
					strconv.Itoa(len(prov)),
				},
			})
		}
	}
	if reqFact != nil {
		rf := *reqFact
		summary := pluralize(len(rf.Requirements), "claim", "claims") + ", " + pluralize(len(rf.Modules), "module", "modules")
		if deps := len(model.RequirementEdges(rf)); deps > 0 {
			summary += ", " + pluralize(deps, "dependency", "dependencies")
		}
		entries = append(entries, indexDiagRow{
			slug: "requirements",
			cells: []string{
				"[Requirements](" + EncodeMDLinkPath(model.RequirementsMarkdownRel) + ")",
				FormatCodeSpan("requirements", true),
				summary,
				strconv.Itoa(len(rf.Requirements)),
			},
		})
	}
	if len(entries) == 0 {
		return nil
	}
	slices.SortFunc(entries, func(a, b indexDiagRow) int {
		return cmp.Compare(a.slug, b.slug)
	})
	rows := make([][]string, len(entries))
	for i, e := range entries {
		rows[i] = e.cells
	}
	table := renderTable([]string{"Group", "Kinds", "Summary", "Claims"}, rows, map[int]bool{3: true})
	lines := make([]string, 0, len(table)+5)
	lines = append(lines,
		"",
		"## Diagrams",
		"",
		"Visual diagrams compiled from verified claims and requirement links.",
		"",
	)
	return append(lines, table...)
}

// RenderRequirementsMarkdown renders claims/diagrams/requirements.md directly from an in-memory
// RequirementsFact compiled from loaded module reports.
func RenderRequirementsMarkdown(rf model.RequirementsFact, anchorsByModule map[string]map[string]string, hasContext bool) string {
	lines := make([]string, 0, 16)
	lines = append(lines, "# Requirements")
	nav := "See [Claims](../README.md)"
	if hasContext {
		nav += " and [CONTEXT.md](../CONTEXT.md)"
	}
	nav += "."
	lines = append(lines, "", nav)
	lines = append(lines, renderRequirementsSection(rf, anchorsByModule)...)
	return strings.Join(lines, "\n") + "\n"
}

// RenderDiagramGroupMarkdown renders one focused claims/diagrams/<slug>.md page with depth-2 relative
// links to ../README.md, ../<module>.md, and direct source links to verifying test files.
func RenderDiagramGroupMarkdown(g model.DiagramGroup, rootPath, claimsDir string, anchorsByModule map[string]map[string]string, hasContext bool) string {
	diagramsDir := ""
	if claimsDir != "" {
		diagramsDir = filepath.Join(claimsDir, "diagrams")
	}
	lines := make([]string, 0, 16)
	lines = append(lines, "# "+EscapeMDHeading(g.Title, false))
	nav := "See [Claims](../README.md)"
	if hasContext {
		nav += " and [CONTEXT.md](../CONTEXT.md)"
	}
	nav += "."
	lines = append(lines, "", nav)
	lines = append(lines, renderGroupBoundariesMarkdown(g, rootPath, diagramsDir, anchorsByModule)...)
	lines = append(lines, renderGroupPackagesMarkdown(g, rootPath, diagramsDir, anchorsByModule)...)
	lines = append(lines, renderGroupEntitiesMarkdown(g, rootPath, diagramsDir, anchorsByModule)...)
	lines = append(lines, renderGroupStatesMarkdown(g, rootPath, diagramsDir, anchorsByModule)...)
	lines = append(lines, renderGroupSequencesMarkdown(g, rootPath, diagramsDir, anchorsByModule)...)
	return strings.Join(lines, "\n") + "\n"
}

func renderGroupBoundariesMarkdown(g model.DiagramGroup, rootPath, diagramsDir string, anchorsByModule map[string]map[string]string) []string {
	if len(g.Boundaries) == 0 {
		return nil
	}
	lines := []string{"", "## Boundaries"}
	lines = append(lines, wrapMermaidFence(renderSystemContextMermaid(g.Title+" boundaries", g.System, g.Boundaries))...)

	hasTransport := slices.ContainsFunc(g.Boundaries, func(bf model.BoundaryFact) bool { return bf.Transport != "" })
	hasCaps := slices.ContainsFunc(g.Boundaries, func(bf model.BoundaryFact) bool { return len(bf.Capabilities) > 0 })

	headers := []string{"Kind", "Name", "Peer"}
	if hasTransport {
		headers = append(headers, "Transport")
	}
	if hasCaps {
		headers = append(headers, "Capabilities")
	}
	headers = append(headers, "Proven by")

	rows := make([][]string, len(g.Boundaries))
	var ruleRows [][]string
	for i, bf := range g.Boundaries {
		row := []string{
			FormatCodeSpan(bf.Kind, true),
			EscapeMDHeading(bf.Name, true),
			EscapeMDHeading(bf.Peer, true),
		}
		if hasTransport {
			row = append(row, FormatCodeSpan(bf.Transport, true))
		}
		if hasCaps {
			caps := make([]string, len(bf.Capabilities))
			for j, capName := range bf.Capabilities {
				caps[j] = FormatCodeSpan(capName, true)
			}
			row = append(row, strings.Join(caps, ", "))
		}
		row = append(row, formatProvenanceLinks(bf.Provenance, anchorsByModule, rootPath, diagramsDir, true))
		rows[i] = row
		for _, r := range bf.Rules {
			ruleRows = append(ruleRows, []string{
				EscapeMDHeading(bf.Name, true),
				FormatCodeSpan(r.Kind, true),
				EscapeMDHeading(r.Label, true),
			})
		}
	}
	lines = append(lines, "")
	lines = append(lines, renderTable(headers, rows, nil)...)
	if len(ruleRows) > 0 {
		lines = append(lines, "", "### Verified Rules", "")
		lines = append(lines, renderTable([]string{"Boundary", "Kind", "Rule"}, ruleRows, nil)...)
	}
	return lines
}

func formatEdgeCodeSpans(edges []model.PackageEdge) string {
	spans := make([]string, len(edges))
	for i, e := range edges {
		spans[i] = FormatCodeSpan(e.From+" -> "+e.To, false)
	}
	return strings.Join(spans, ", ")
}

func formatPathCodeSpans(paths []string) string {
	spans := make([]string, len(paths))
	for i, p := range paths {
		spans[i] = FormatCodeSpan(p, false)
	}
	return strings.Join(spans, ", ")
}

func renderGroupPackagesMarkdown(g model.DiagramGroup, rootPath, diagramsDir string, anchorsByModule map[string]map[string]string) []string {
	var lines []string
	for _, pf := range g.Packages {
		lines = append(lines, "", "## "+EscapeMDHeading(pf.Title, false))
		meta := []string{
			"Packages: " + strconv.Itoa(len(pf.Packages)),
		}
		if len(pf.DirectEdges) > len(pf.ReducedEdges) {
			meta = append(meta, fmt.Sprintf("Direct imports: %d (%d shown after transitive reduction)", len(pf.DirectEdges), len(pf.ReducedEdges)))
		} else {
			meta = append(meta, "Direct imports: "+strconv.Itoa(len(pf.DirectEdges)))
		}
		if len(pf.ExternalDeps) > 0 {
			meta = append(meta, "External deps: "+strconv.Itoa(len(pf.ExternalDeps)))
		}
		if prov := formatProvenanceLinks(pf.Provenance, anchorsByModule, rootPath, diagramsDir, false); prov != "" {
			meta = append(meta, "Proven by: "+prov)
		}
		if len(pf.Policies) > 0 {
			spans := make([]string, len(pf.Policies))
			for j, pol := range pf.Policies {
				spans[j] = FormatCodeSpan(pol, false)
			}
			inline := "Verified policies: " + strings.Join(spans, ", ")
			if len(pf.Policies) <= 4 && len(inline) <= 160 {
				meta = append(meta, inline)
			} else {
				meta = append(meta, "Verified policies:\n  - "+strings.Join(spans, "\n  - "))
			}
		}
		if len(pf.LayerExceptions) > 0 {
			meta = append(meta, "Allowed edge exceptions: "+formatEdgeCodeSpans(pf.LayerExceptions))
		}
		if len(pf.AllowedEdges) > 0 {
			meta = append(meta, "Allowed edges: "+formatEdgeCodeSpans(pf.AllowedEdges))
		}
		if len(pf.IgnoredPackages) > 0 {
			meta = append(meta, "Ignored packages: "+formatPathCodeSpans(pf.IgnoredPackages))
		}
		if len(pf.SkippedDirs) > 0 {
			meta = append(meta, "Skipped directories: "+formatPathCodeSpans(pf.SkippedDirs))
		}
		if len(pf.NestedModules) > 0 {
			meta = append(meta, "Nested modules: "+formatPathCodeSpans(pf.NestedModules))
		}
		lines = append(lines, "")
		lines = append(lines, renderMetadataBlock(meta)...)
		lines = append(lines, wrapMermaidFence(renderPackagesMermaid(pf))...)
		showLayer := hasPackageLayers(pf.Packages)
		rows := make([][]string, len(pf.Packages))
		for j, pkg := range pf.Packages {
			if showLayer {
				layerLabel := "L" + strconv.Itoa(pkg.Layer)
				if pkg.LayerName != "" {
					layerLabel += " (" + EscapeMDHeading(pkg.LayerName, true) + ")"
				}
				rows[j] = []string{
					layerLabel,
					FormatCodeSpan(pkg.Path, true),
					EscapeMDHeading(pkg.Description, true),
				}
			} else {
				rows[j] = []string{
					FormatCodeSpan(pkg.Path, true),
					EscapeMDHeading(pkg.Description, true),
				}
			}
		}
		headers := []string{"Package", "Description"}
		if showLayer {
			headers = []string{"Layer", "Package", "Description"}
		}
		lines = append(lines, "")
		lines = append(lines, renderTable(headers, rows, nil)...)
		if len(pf.ExternalDeps) > 0 {
			extRows := make([][]string, len(pf.ExternalDeps))
			for j, e := range pf.ExternalDeps {
				extRows[j] = []string{FormatCodeSpan(e.From, true), FormatCodeSpan(e.To, true)}
			}
			lines = append(lines, "", "### External Dependencies", "")
			lines = append(lines, renderTable([]string{"Package", "External Import"}, extRows, nil)...)
		}
	}
	return lines
}

func formatRequirementClaimLink(id, moduleSlug string, anchorsByModule map[string]map[string]string) string {
	modFile := EncodeMDLinkPath("../" + moduleSlug + ".md")
	target := modFile
	if anchor := anchorsByModule[moduleSlug][id]; anchor != "" {
		target = modFile + "#" + anchor
	}
	return "[" + EscapeMDHeading(id, true) + "](" + target + ")"
}

func renderRequirementsSection(rf model.RequirementsFact, anchorsByModule map[string]map[string]string) []string {
	edges := model.RequirementEdges(rf)

	statuses := make([]model.ClaimStatus, len(rf.Requirements))
	modTitles := make(map[string]string, len(rf.Modules))
	for _, m := range rf.Modules {
		modTitles[m.Slug] = m.Title
	}
	nodeMod := make(map[string]string, len(rf.Requirements))
	for i, r := range rf.Requirements {
		statuses[i] = r.Status
		nodeMod[r.ID] = r.ModuleSlug
	}
	counts := model.CountStatuses(statuses)
	claimsMeta := strconv.Itoa(counts.Total)
	if counts.Implemented != counts.Total {
		var parts []string
		if counts.Implemented > 0 {
			parts = append(parts, strconv.Itoa(counts.Implemented)+" implemented")
		}
		if counts.Todo > 0 {
			parts = append(parts, strconv.Itoa(counts.Todo)+" todo")
		}
		if counts.Skipped > 0 {
			parts = append(parts, strconv.Itoa(counts.Skipped)+" skipped")
		}
		if counts.Broken > 0 {
			parts = append(parts, strconv.Itoa(counts.Broken)+" broken")
		}
		if len(parts) > 0 {
			claimsMeta += " (" + strings.Join(parts, ", ") + ")"
		}
	}

	meta := []string{
		"Modules: " + strconv.Itoa(len(rf.Modules)),
		"Claims: " + claimsMeta,
		"Dependencies: " + strconv.Itoa(len(edges)),
	}
	lines := []string{"", "## " + EscapeMDHeading(rf.Title, false), ""}
	lines = append(lines, renderMetadataBlock(meta)...)
	overviewSrc, overviewNote := renderRequirementsOverviewMermaid(rf)
	if overviewNote != "" {
		lines = append(lines, "", overviewNote)
	}
	lines = append(lines, wrapMermaidFence(overviewSrc)...)

	requiredBy := make(map[string][]string)
	for _, edge := range edges {
		requiredBy[edge[1]] = append(requiredBy[edge[1]], edge[0])
	}
	for k := range requiredBy {
		slices.Sort(requiredBy[k])
	}

	hasDeps := len(edges) > 0
	headers := []string{"Status", "Claim", "Module", "Title"}
	if hasDeps {
		headers = append(headers, "Requires", "Required by")
	}

	formatIDList := func(ids []string) string {
		if len(ids) == 0 {
			return ""
		}
		parts := make([]string, len(ids))
		for i, id := range ids {
			if mSlug, ok := nodeMod[id]; ok {
				parts[i] = formatRequirementClaimLink(id, mSlug, anchorsByModule)
			} else {
				parts[i] = FormatCodeSpan(id, true)
			}
		}
		return strings.Join(parts, ", ")
	}

	rows := make([][]string, len(rf.Requirements))
	for i, r := range rf.Requirements {
		modTitle := modTitles[r.ModuleSlug]
		if modTitle == "" {
			modTitle = r.ModuleSlug
		}
		modLink := "[" + EscapeMDHeading(modTitle, true) + "](" + EncodeMDLinkPath("../"+r.ModuleSlug+".md") + ")"
		row := []string{
			formatStatus(r.Status),
			formatRequirementClaimLink(r.ID, r.ModuleSlug, anchorsByModule),
			modLink,
			EscapeMDHeading(r.Title, true),
		}
		if hasDeps {
			row = append(row, formatIDList(r.Requires), formatIDList(requiredBy[r.ID]))
		}
		rows[i] = row
	}
	lines = append(lines, "")
	lines = append(lines, renderTable(headers, rows, nil)...)
	return lines
}

func renderGroupEntitiesMarkdown(g model.DiagramGroup, rootPath, diagramsDir string, anchorsByModule map[string]map[string]string) []string {
	if len(g.Entities) == 0 {
		return nil
	}
	lines := []string{"", "## Entities"}
	lines = append(lines, wrapMermaidFence(renderEntitiesMermaid(g.Title, g.Entities))...)

	hasDesc := slices.ContainsFunc(g.Entities, func(e model.EntityFact) bool { return e.Description != "" })
	headers := []string{"Entity"}
	if hasDesc {
		headers = append(headers, "Description")
	}
	headers = append(headers, "Proven by")

	nameCounts := make(map[string]int, len(g.Entities))
	hasFields, hasKey := false, false
	for _, e := range g.Entities {
		nameCounts[e.Name]++
		for _, c := range e.Constraints {
			if len(c.Fields) > 0 {
				hasFields = true
			}
			if c.Key != "" {
				hasKey = true
			}
		}
	}
	rows := make([][]string, len(g.Entities))
	var constraintRows [][]string
	for i, e := range g.Entities {
		display := e.Name
		if nameCounts[e.Name] > 1 && e.Namespace != "" {
			display = shortNamespaceSegment(e.Namespace) + "." + e.Name
		}
		row := []string{FormatCodeSpan(display, true)}
		if hasDesc {
			row = append(row, EscapeMDHeading(e.Description, true))
		}
		row = append(row, formatProvenanceLinks(e.Provenance, anchorsByModule, rootPath, diagramsDir, true))
		rows[i] = row

		for _, c := range e.Constraints {
			crow := []string{FormatCodeSpan(display, true)}
			if hasFields {
				spans := make([]string, len(c.Fields))
				for j, f := range c.Fields {
					spans[j] = FormatCodeSpan(f, true)
				}
				crow = append(crow, strings.Join(spans, ", "))
			}
			if hasKey {
				keyCell := ""
				if c.Key != "" {
					keyCell = FormatCodeSpan(c.Key, true)
				}
				crow = append(crow, keyCell)
			}
			crow = append(crow, FormatCodeSpan(c.Kind, true), EscapeMDHeading(c.Label, true))
			constraintRows = append(constraintRows, crow)
		}
	}
	lines = append(lines, "")
	lines = append(lines, renderTable(headers, rows, nil)...)
	if len(constraintRows) > 0 {
		conHeaders := []string{"Entity"}
		if hasFields {
			conHeaders = append(conHeaders, "Fields")
		}
		if hasKey {
			conHeaders = append(conHeaders, "Key")
		}
		conHeaders = append(conHeaders, "Kind", "Rule")
		lines = append(lines, "", "### Verified Constraints", "")
		lines = append(lines, renderTable(conHeaders, constraintRows, nil)...)
	}
	return lines
}

func renderGroupStatesMarkdown(g model.DiagramGroup, rootPath, diagramsDir string, anchorsByModule map[string]map[string]string) []string {
	if len(g.States) == 0 {
		return nil
	}
	lines := []string{"", "## States"}
	for _, sm := range g.States {
		lines = append(lines, "", "### "+EscapeMDHeading(sm.Name, false))
		if mmd := renderStateMermaid(sm); mmd != "" {
			lines = append(lines, wrapMermaidFence(mmd)...)
		}
		if len(sm.UnreachedStates) > 0 {
			spans := make([]string, len(sm.UnreachedStates))
			for i, st := range sm.UnreachedStates {
				spans[i] = FormatCodeSpan(st, false)
			}
			lines = append(lines, "", "Unreached declared states: "+strings.Join(spans, ", "))
		}
		rows := make([][]string, len(sm.Transitions))
		for i, tr := range sm.Transitions {
			outcome := "transition"
			switch {
			case tr.Rejected:
				outcome = "rejected (unchanged)"
			case tr.Terminal:
				outcome = "terminal"
			}
			rows[i] = []string{
				FormatCodeSpan(tr.From, true),
				EscapeMDHeading(tr.Trigger, true),
				FormatCodeSpan(tr.To, true),
				outcome,
				formatProvenanceLinks(tr.Provenance, anchorsByModule, rootPath, diagramsDir, true),
			}
		}
		lines = append(lines, "")
		lines = append(lines, renderTable([]string{"From", "Trigger", "To", "Outcome", "Proven by"}, rows, nil)...)
	}
	return lines
}

func renderGroupSequencesMarkdown(g model.DiagramGroup, rootPath, diagramsDir string, anchorsByModule map[string]map[string]string) []string {
	if len(g.Sequences) == 0 {
		return nil
	}
	lines := []string{"", "## Sequences"}
	for _, seq := range g.Sequences {
		lines = append(lines, "", "### "+EscapeMDHeading(seq.Title, false))
		lines = append(lines, wrapMermaidFence(renderSequenceMermaid(seq))...)
		seen := make(map[string]bool)
		var parts []string
		failedCount := 0
		for _, m := range seq.Messages {
			for _, p := range []string{m.From, m.To} {
				if !seen[p] {
					seen[p] = true
					parts = append(parts, FormatCodeSpan(p, false))
				}
			}
			if m.Kind == model.MessageKindReturn && m.Status == string(model.StepFailed) {
				failedCount++
			}
		}
		meta := []string{
			"Participants: " + strings.Join(parts, ", "),
			"Messages: " + strconv.Itoa(len(seq.Messages)),
		}
		if seq.OmittedMessages > 0 {
			meta = append(meta, "Omitted: "+strconv.Itoa(seq.OmittedMessages))
		}
		if failedCount > 0 {
			meta = append(meta, "Errors observed: "+strconv.Itoa(failedCount))
		}
		if prov := formatProvenanceLinks(seq.Provenance, anchorsByModule, rootPath, diagramsDir, false); prov != "" {
			meta = append(meta, "Proven by: "+prov)
		}
		lines = append(lines, "")
		lines = append(lines, renderMetadataBlock(meta)...)
	}
	return lines
}
