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
	// RequirementsMarkdownRel is the relative output path for the generated requirements overview page.
	RequirementsMarkdownRel = "diagrams/requirements.md"
	// RequirementsDefaultTitle is the default section heading for requirement overview views.
	RequirementsDefaultTitle = "Claim Requirements"
)

// RequirementModule describes one module grouping claims in an in-memory requirements view.
type RequirementModule struct {
	Slug  string
	Title string
}

// RequirementNode describes one claim node and its verified dependency edges in an in-memory view.
type RequirementNode struct {
	ID         string
	ModuleSlug string
	Requires   []string
	Status     ClaimStatus
	Title      string
}

// RequirementsFact is an in-memory view compiled from loaded module reports (never persisted in diagrams.json).
type RequirementsFact struct {
	Modules      []RequirementModule
	Requirements []RequirementNode
	Title        string
}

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

// HasRequirementEdges reports whether at least one claim across modules declares a Requires link.
func HasRequirementEdges(modules []ModuleReport) bool {
	for _, mod := range modules {
		for _, cl := range mod.Claims {
			if len(cl.Requires) > 0 {
				return true
			}
		}
	}
	return false
}

// HasResolvedRequirementEdges reports whether at least one Requires link resolves to a claim in modules.
func HasResolvedRequirementEdges(modules []ModuleReport) bool {
	byID := make(map[string]struct{})
	for _, mod := range modules {
		for _, cl := range mod.Claims {
			byID[cl.ID] = struct{}{}
		}
	}
	for _, mod := range modules {
		for _, cl := range mod.Claims {
			for _, reqID := range cl.Requires {
				if _, ok := byID[reqID]; ok {
					return true
				}
			}
		}
	}
	return false
}

// ValidateRequirements validates claim Requires edges across modules (global ID uniqueness,
// self-links, target existence, grounded status prerequisites, and acyclicity) without imposing
// Mermaid diagram size limits on suite validation.
func ValidateRequirements(modules []ModuleReport, opts BuildOptions) error {
	if len(modules) == 0 {
		return nil
	}

	byID := make(map[string]indexedReqNode)
	var nodes []RequirementNode
	for _, mod := range modules {
		for _, cl := range mod.Claims {
			if prev, dup := byID[cl.ID]; dup {
				return fmt.Errorf("duplicate claim ID %q across modules %q and %q", cl.ID, prev.moduleSlug, mod.Slug)
			}
			byID[cl.ID] = indexedReqNode{
				id:         cl.ID,
				moduleSlug: mod.Slug,
				status:     cl.Status,
			}
			nodes = append(nodes, RequirementNode{
				ID:         cl.ID,
				ModuleSlug: mod.Slug,
				Requires:   slices.Clone(cl.Requires),
				Status:     cl.Status,
				Title:      cl.Title,
			})
		}
	}
	if len(nodes) == 0 {
		return nil
	}

	slices.SortFunc(nodes, func(a, b RequirementNode) int {
		if c := cmp.Compare(a.ModuleSlug, b.ModuleSlug); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})

	for i := range nodes {
		node := &nodes[i]
		for _, reqID := range node.Requires {
			if reqID == node.ID {
				return fmt.Errorf("claim %q cannot require itself", node.ID)
			}
			target, ok := byID[reqID]
			if !ok {
				if opts.AllowPartialRequires {
					continue
				}
				return fmt.Errorf("claim %q requires unknown claim %q", node.ID, reqID)
			}
			if node.Status == StatusImplemented && target.status != StatusImplemented && (!opts.AllowPartialRequires || target.status != StatusBroken) {
				return fmt.Errorf("implemented claim %q cannot require %s claim %q", node.ID, target.status, reqID)
			}
		}
	}

	return validateRequirementsAcyclic(nodes)
}

// BuildRequirementsView compiles an in-memory RequirementsFact directly from module reports.
// It returns nil when zero Requires edges exist so no empty requirements page is emitted.
func BuildRequirementsView(modules []ModuleReport) *RequirementsFact {
	if !HasRequirementEdges(modules) {
		return nil
	}

	reqMods := make([]RequirementModule, 0, len(modules))
	byID := make(map[string]struct{})
	var nodes []RequirementNode
	for _, mod := range modules {
		reqMods = append(reqMods, RequirementModule{
			Slug:  mod.Slug,
			Title: mod.Title,
		})
		for _, cl := range mod.Claims {
			byID[cl.ID] = struct{}{}
			nodes = append(nodes, RequirementNode{
				ID:         cl.ID,
				ModuleSlug: mod.Slug,
				Requires:   slices.Clone(cl.Requires),
				Status:     cl.Status,
				Title:      cl.Title,
			})
		}
	}
	if len(nodes) == 0 {
		return nil
	}

	// Filter unresolved targets in partial previews while keeping ClaimRecord.Requires untouched.
	hasResolvedEdge := false
	for i := range nodes {
		if len(nodes[i].Requires) == 0 {
			continue
		}
		var resolved []string
		for _, reqID := range nodes[i].Requires {
			if _, ok := byID[reqID]; ok {
				resolved = append(resolved, reqID)
			}
		}
		nodes[i].Requires = resolved
		if len(resolved) > 0 {
			hasResolvedEdge = true
		}
	}
	if !hasResolvedEdge {
		return nil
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

	return &RequirementsFact{
		Modules:      reqMods,
		Requirements: nodes,
		Title:        RequirementsDefaultTitle,
	}
}

// ValidateSnapshotConsistency validates cross-module claim ID uniqueness, Requires invariants,
// and index ownership metadata across loaded module reports.
func ValidateSnapshotConsistency(modules map[string]ModuleReport, idx IndexReport) error {
	modList := make([]ModuleReport, 0, len(modules))
	for _, slug := range slices.Sorted(maps.Keys(modules)) {
		modList = append(modList, modules[slug])
	}
	if err := ValidateRequirements(modList, BuildOptions{}); err != nil {
		return fmt.Errorf("inconsistent claims snapshot: %w", err)
	}
	wantReqMD := ""
	if idx.Markdown && HasResolvedRequirementEdges(modList) {
		wantReqMD = RequirementsMarkdownRel
	}
	if idx.RequirementsMarkdown != wantReqMD {
		return fmt.Errorf("inconsistent claims snapshot: index.json requirements_markdown = %q, want %q", idx.RequirementsMarkdown, wantReqMD)
	}
	return nil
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
