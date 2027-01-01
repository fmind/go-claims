package model

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/fmind/go-claims/internal/sanitize"
)

const (
	// RequirementsGroupSlug is the canonical diagram group slug for claims/diagrams/requirements.md.
	RequirementsGroupSlug = "requirements"
	// RequirementsDefaultTitle is the default section heading for requirement diagrams.
	RequirementsDefaultTitle = "Claim Requirements"
)

type indexedReqNode struct {
	id         string
	moduleSlug string
	status     ClaimStatus
}

func validateRequirementsAcyclic(nodes []RequirementNode) error {
	n := len(nodes)
	if n == 0 {
		return nil
	}
	idxByID := make(map[string]int, n)
	for i, node := range nodes {
		idxByID[node.ID] = i
	}
	adj := make([][]int, n)
	inDeg := make([]int, n)
	for u, node := range nodes {
		for _, reqID := range node.Requires {
			v, ok := idxByID[reqID]
			if !ok {
				continue
			}
			adj[u] = append(adj[u], v)
			inDeg[v]++
		}
	}
	queue := make([]int, 0, n)
	for i := range n {
		if inDeg[i] == 0 {
			queue = append(queue, i)
		}
	}
	visited := 0
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		visited++
		for _, v := range adj[u] {
			inDeg[v]--
			if inDeg[v] == 0 {
				queue = append(queue, v)
			}
		}
	}
	if visited != n {
		var cyclic []string
		for i, deg := range inDeg {
			if deg > 0 {
				cyclic = append(cyclic, nodes[i].ID)
			}
		}
		slices.Sort(cyclic)
		return fmt.Errorf("claim requirement graph contains a cycle involving: %v", cyclic)
	}
	return nil
}

func sanitizeReportRequires(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > sanitize.MaxRequiresPerClaim {
		return nil, fmt.Errorf("requires count %d exceeds limit %d", len(raw), sanitize.MaxRequiresPerClaim)
	}
	reqs, err := sanitize.SanitizeRequires(raw)
	if err != nil {
		return nil, err
	}
	if len(reqs) != len(raw) {
		return nil, errors.New("duplicate required claim ID in report")
	}
	return reqs, nil
}

// ValidateAndBuildRequirements validates claim Requires edges across modules (global ID uniqueness,
// existence, acyclicity, and grounded status prerequisites) without capping total suite size, and
// compiles a deterministic RequirementsFact bounded by Mermaid diagram budgets.
func ValidateAndBuildRequirements(modules []ModuleReport, opts BuildOptions) (*RequirementsFact, error) {
	if len(modules) == 0 {
		return nil, nil //nolint:nilnil // empty draft suite emits no requirements diagram
	}

	reqMods := make([]RequirementModule, 0, len(modules))
	byID := make(map[string]indexedReqNode)
	var nodes []RequirementNode

	for _, mod := range modules {
		reqMods = append(reqMods, RequirementModule{
			Slug:  mod.Slug,
			Title: mod.Title,
		})
		for _, cl := range mod.Claims {
			if prev, dup := byID[cl.ID]; dup {
				return nil, fmt.Errorf("duplicate claim ID %q across modules %q and %q", cl.ID, prev.moduleSlug, mod.Slug)
			}
			byID[cl.ID] = indexedReqNode{
				id:         cl.ID,
				moduleSlug: mod.Slug,
				status:     cl.Status,
			}
			var src *SourceLocation
			if cl.Source != nil {
				cp := *cl.Source
				src = &cp
			}
			nodes = append(nodes, RequirementNode{
				ID:         cl.ID,
				ModuleSlug: mod.Slug,
				Requires:   slices.Clone(cl.Requires),
				Source:     src,
				Status:     cl.Status,
				Title:      cl.Title,
			})
		}
	}
	if len(nodes) == 0 {
		return nil, nil //nolint:nilnil // empty suite emits no requirements diagram
	}

	slices.SortFunc(reqMods, func(a, b RequirementModule) int {
		return cmp.Compare(a.Slug, b.Slug)
	})
	slices.SortFunc(nodes, func(a, b RequirementNode) int {
		if c := cmp.Compare(a.ModuleSlug, b.ModuleSlug); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})

	totalEdges := 0
	linkedIDs := make(map[string]struct{})
	for i := range nodes {
		node := &nodes[i]
		if len(node.Requires) == 0 {
			continue
		}
		var resolved []string
		for _, reqID := range node.Requires {
			if reqID == node.ID {
				return nil, fmt.Errorf("claim %q cannot require itself", node.ID)
			}
			target, ok := byID[reqID]
			if !ok {
				if opts.AllowPartialRequires {
					continue
				}
				return nil, fmt.Errorf("claim %q requires unknown claim %q", node.ID, reqID)
			}
			if node.Status == StatusImplemented && target.status != StatusImplemented && (!opts.AllowPartialRequires || target.status != StatusBroken) {
				return nil, fmt.Errorf("implemented claim %q cannot require %s claim %q", node.ID, target.status, reqID)
			}
			totalEdges++
			linkedIDs[node.ID] = struct{}{}
			linkedIDs[reqID] = struct{}{}
			resolved = append(resolved, reqID)
		}
		if opts.AllowPartialRequires {
			node.Requires = resolved
		}
	}

	if err := validateRequirementsAcyclic(nodes); err != nil {
		return nil, err
	}

	// Suites exceeding the Mermaid node cap still pass full Requires validation: omit the
	// auto-generated diagram when zero Requires edges exist, or project only the linked subgraph.
	if len(nodes) > sanitize.MaxRequirementNodes {
		if totalEdges == 0 {
			return nil, nil //nolint:nilnil // unlinked large suite omits requirements diagram rather than failing
		}
		if len(linkedIDs) > sanitize.MaxRequirementNodes {
			return nil, fmt.Errorf("linked requirement claims count %d exceeds requirements diagram limit %d", len(linkedIDs), sanitize.MaxRequirementNodes)
		}
		filteredNodes := make([]RequirementNode, 0, len(linkedIDs))
		usedMods := make(map[string]struct{})
		for _, node := range nodes {
			if _, ok := linkedIDs[node.ID]; !ok {
				continue
			}
			filteredNodes = append(filteredNodes, node)
			usedMods[node.ModuleSlug] = struct{}{}
		}
		filteredMods := make([]RequirementModule, 0, len(usedMods))
		for _, m := range reqMods {
			if _, ok := usedMods[m.Slug]; ok {
				filteredMods = append(filteredMods, m)
			}
		}
		nodes = filteredNodes
		reqMods = filteredMods
	}

	if totalEdges > sanitize.MaxRequirementEdges {
		return nil, fmt.Errorf("claim requirement edges count %d exceeds limit %d", totalEdges, sanitize.MaxRequirementEdges)
	}

	return &RequirementsFact{
		Modules:      reqMods,
		Requirements: nodes,
		Title:        RequirementsDefaultTitle,
	}, nil
}

// ValidateSnapshotConsistency validates cross-module claim ID uniqueness and Requires invariants
// across loaded module reports and verifies that any persisted requirements diagram matches them.
func ValidateSnapshotConsistency(modules map[string]ModuleReport, diag *DiagramsReport) error {
	modList := make([]ModuleReport, 0, len(modules))
	for _, slug := range slices.Sorted(maps.Keys(modules)) {
		modList = append(modList, modules[slug])
	}
	expectedReq, err := ValidateAndBuildRequirements(modList, BuildOptions{})
	if err != nil {
		return fmt.Errorf("inconsistent claims snapshot: %w", err)
	}
	if diag == nil {
		return nil
	}
	for _, g := range diag.Groups {
		if g.Requirements == nil {
			continue
		}
		if expectedReq == nil {
			return errors.New("diagrams.json contains requirements section without matching module claims")
		}
		if !requirementsFactMatches(g.Requirements, expectedReq) {
			return errors.New("diagrams.json requirements section does not match loaded module reports")
		}
	}
	return nil
}

func requirementsFactMatches(got, want *RequirementsFact) bool {
	if !slices.Equal(got.Modules, want.Modules) {
		return false
	}
	if len(got.Requirements) != len(want.Requirements) {
		return false
	}
	for i := range got.Requirements {
		a, b := got.Requirements[i], want.Requirements[i]
		if a.ID != b.ID || a.ModuleSlug != b.ModuleSlug || a.Status != b.Status || a.Title != b.Title {
			return false
		}
		if !slices.Equal(a.Requires, b.Requires) {
			return false
		}
		if (a.Source == nil) != (b.Source == nil) {
			return false
		}
		if a.Source != nil && *a.Source != *b.Source {
			return false
		}
	}
	return true
}

func sanitizeReportRequirements(rf *RequirementsFact) (*RequirementsFact, error) {
	if rf == nil {
		return nil, nil //nolint:nilnil // optional requirements section absent
	}
	title := sanitizeDiagramText(rf.Title, nil, sanitize.MaxStringLen, nil)
	if title == "" {
		return nil, errors.New("requirements title is required")
	}
	if len(rf.Modules) == 0 {
		return nil, errors.New("requirements requires at least one module")
	}
	if len(rf.Modules) > sanitize.MaxRequirementNodes {
		return nil, fmt.Errorf("requirements modules count %d exceeds limit %d", len(rf.Modules), sanitize.MaxRequirementNodes)
	}
	modSet := make(map[string]struct{}, len(rf.Modules))
	mods := make([]RequirementModule, 0, len(rf.Modules))
	for _, m := range rf.Modules {
		if !sanitize.ValidSlugRe.MatchString(m.Slug) || sanitize.IsReservedSlug(m.Slug) {
			return nil, fmt.Errorf("invalid or reserved requirements module slug %q", m.Slug)
		}
		if _, dup := modSet[m.Slug]; dup {
			return nil, fmt.Errorf("duplicate requirements module slug %q", m.Slug)
		}
		modTitle := sanitize.SanitizeHeadingText(m.Title, nil, sanitize.MaxStringLen)
		if modTitle == "" {
			return nil, fmt.Errorf("missing title for requirements module %q", m.Slug)
		}
		modSet[m.Slug] = struct{}{}
		mods = append(mods, RequirementModule{Slug: m.Slug, Title: modTitle})
	}
	slices.SortFunc(mods, func(a, b RequirementModule) int {
		return cmp.Compare(a.Slug, b.Slug)
	})

	if len(rf.Requirements) == 0 {
		return nil, errors.New("requirements requires at least one requirement node")
	}
	if len(rf.Requirements) > sanitize.MaxRequirementNodes {
		return nil, fmt.Errorf("requirements nodes count %d exceeds limit %d", len(rf.Requirements), sanitize.MaxRequirementNodes)
	}
	byID := make(map[string]indexedReqNode, len(rf.Requirements))
	nodes := make([]RequirementNode, 0, len(rf.Requirements))
	for _, node := range rf.Requirements {
		if !sanitize.ValidIDRe.MatchString(node.ID) {
			return nil, fmt.Errorf("invalid requirement id %q", node.ID)
		}
		if _, dup := byID[node.ID]; dup {
			return nil, fmt.Errorf("duplicate requirement id %q", node.ID)
		}
		if _, ok := modSet[node.ModuleSlug]; !ok {
			return nil, fmt.Errorf("requirement %q references unknown module %q", node.ID, node.ModuleSlug)
		}
		if !isValidReportClaimStatus(node.Status) {
			return nil, fmt.Errorf("requirement %q has invalid status %q", node.ID, node.Status)
		}
		nodeTitle := sanitize.SanitizeHeadingText(node.Title, nil, sanitize.MaxStringLen)
		if nodeTitle == "" {
			return nil, fmt.Errorf("requirement %q missing title", node.ID)
		}
		var src *SourceLocation
		if node.Source != nil {
			validated, err := validateSourceLocation(*node.Source)
			if err != nil {
				return nil, fmt.Errorf("requirement %q source: %w", node.ID, err)
			}
			src = &validated
		}
		reqs, err := sanitizeReportRequires(node.Requires)
		if err != nil {
			return nil, fmt.Errorf("requirement %q: %w", node.ID, err)
		}
		if slices.Contains(reqs, node.ID) {
			return nil, fmt.Errorf("requirement %q cannot require itself", node.ID)
		}
		byID[node.ID] = indexedReqNode{id: node.ID, moduleSlug: node.ModuleSlug, status: node.Status}
		nodes = append(nodes, RequirementNode{
			ID:         node.ID,
			ModuleSlug: node.ModuleSlug,
			Requires:   reqs,
			Source:     src,
			Status:     node.Status,
			Title:      nodeTitle,
		})
	}
	slices.SortFunc(nodes, func(a, b RequirementNode) int {
		if c := cmp.Compare(a.ModuleSlug, b.ModuleSlug); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})

	totalEdges := 0
	for _, node := range nodes {
		for _, reqID := range node.Requires {
			target, ok := byID[reqID]
			if !ok {
				return nil, fmt.Errorf("requirement %q requires unknown requirement %q", node.ID, reqID)
			}
			if node.Status == StatusImplemented && target.status != StatusImplemented {
				return nil, fmt.Errorf("implemented requirement %q cannot require %s requirement %q", node.ID, target.status, reqID)
			}
			totalEdges++
			if totalEdges > sanitize.MaxRequirementEdges {
				return nil, fmt.Errorf("requirements edges count exceeds limit %d", sanitize.MaxRequirementEdges)
			}
		}
	}
	if err := validateRequirementsAcyclic(nodes); err != nil {
		return nil, err
	}

	return &RequirementsFact{
		Modules:      mods,
		Requirements: nodes,
		Title:        title,
	}, nil
}

func attachRequirementsDiagram(diagrams *DiagramsReport, summaries []DiagramSummary, reqFact *RequirementsFact, includeMD bool) (*DiagramsReport, []DiagramSummary) {
	if reqFact == nil {
		return diagrams, summaries
	}
	if diagrams == nil {
		diagrams = &DiagramsReport{SchemaVersion: SchemaVersion}
	}

	merged := false
	for i := range diagrams.Groups {
		if diagrams.Groups[i].Slug != RequirementsGroupSlug {
			continue
		}
		diagrams.Groups[i].Requirements = reqFact
		if !slices.Contains(diagrams.Groups[i].Kinds, KindRequirements) {
			diagrams.Groups[i].Kinds = append(diagrams.Groups[i].Kinds, KindRequirements)
			slices.Sort(diagrams.Groups[i].Kinds)
		}
		merged = true
		for j := range summaries {
			if summaries[j].Slug == RequirementsGroupSlug {
				summaries[j].Kinds = diagrams.Groups[i].Kinds
				summaries[j].Claims = len(reqFact.Requirements)
				break
			}
		}
		break
	}
	if !merged {
		mdPath := ""
		if includeMD {
			mdPath = "diagrams/" + RequirementsGroupSlug + ".md"
		}
		group := DiagramGroup{
			Kinds:        []string{KindRequirements},
			Requirements: reqFact,
			Slug:         RequirementsGroupSlug,
			Title:        sanitize.TitleFromSlug(RequirementsGroupSlug),
		}
		diagrams.Groups = append(diagrams.Groups, group)
		slices.SortFunc(diagrams.Groups, func(a, b DiagramGroup) int {
			return cmp.Compare(a.Slug, b.Slug)
		})
		summaries = append(summaries, DiagramSummary{
			Claims:   len(reqFact.Requirements),
			Kinds:    []string{KindRequirements},
			Markdown: mdPath,
			Slug:     RequirementsGroupSlug,
			Title:    group.Title,
		})
		slices.SortFunc(summaries, func(a, b DiagramSummary) int {
			return cmp.Compare(a.Slug, b.Slug)
		})
	}
	return diagrams, summaries
}

// RequirementEdges returns deterministic sorted [fromID, toID] dependency edges for rf.
func RequirementEdges(rf RequirementsFact) [][2]string {
	edgeSet := make(map[[2]string]struct{})
	for _, node := range rf.Requirements {
		for _, reqID := range node.Requires {
			edgeSet[[2]string{node.ID, reqID}] = struct{}{}
		}
	}
	if len(edgeSet) == 0 {
		return nil
	}
	edges := slices.Collect(maps.Keys(edgeSet))
	slices.SortFunc(edges, func(a, b [2]string) int {
		if c := cmp.Compare(a[0], b[0]); c != 0 {
			return c
		}
		return cmp.Compare(a[1], b[1])
	})
	return edges
}
