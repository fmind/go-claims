package model

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// ReportSnapshot bundles a full decoded claims/json report set for semantic diffing.
type ReportSnapshot struct {
	Diagrams *DiagramsReport
	Index    IndexReport
	Modules  map[string]ModuleReport
}

// ClaimDiffEntry summarizes a single added, removed, status-changed, or content-changed claim.
type ClaimDiffEntry struct {
	Detail     string      `json:"detail,omitzero"`
	FromStatus ClaimStatus `json:"from_status,omitzero"`
	ID         string      `json:"id"`
	ModuleSlug string      `json:"module_slug"`
	Status     ClaimStatus `json:"status,omitzero"`
	Title      string      `json:"title"`
}

// DiagramChange summarizes one semantic addition, removal, or edit inside diagrams.json.
type DiagramChange struct {
	Action string `json:"action"` // "added", "removed", "changed"
	Detail string `json:"detail,omitzero"`
	Group  string `json:"group"`
	Item   string `json:"item"`
	Kind   string `json:"kind"`
}

// SemanticDiff summarizes high-level intent changes between two claims/json snapshots.
type SemanticDiff struct {
	ClaimsAdded         []ClaimDiffEntry `json:"claims_added,omitzero"`
	ClaimsChanged       []ClaimDiffEntry `json:"claims_changed,omitzero"`
	ClaimsRemoved       []ClaimDiffEntry `json:"claims_removed,omitzero"`
	ClaimsStatusChanged []ClaimDiffEntry `json:"claims_status_changed,omitzero"`
	DiagramChanges      []DiagramChange  `json:"diagram_changes,omitzero"`
	HasChanges          bool             `json:"has_changes"`
}

type indexedClaim struct {
	moduleSlug string
	record     ClaimRecord
}

func indexClaims(mods map[string]ModuleReport) map[[2]string]indexedClaim {
	out := make(map[[2]string]indexedClaim)
	for slug, mod := range mods {
		for _, cl := range mod.Claims {
			out[[2]string{slug, cl.ID}] = indexedClaim{
				moduleSlug: slug,
				record:     cl,
			}
		}
	}
	return out
}

func describeClaimChanges(a, b ClaimRecord) string {
	var parts []string
	if a.Title != b.Title {
		parts = append(parts, "title")
	}
	if a.Summary != b.Summary {
		parts = append(parts, "summary")
	}
	if derefString(a.Section) != derefString(b.Section) {
		parts = append(parts, "section")
	}
	if !slices.Equal(a.Tags, b.Tags) {
		parts = append(parts, "tags")
	}
	if !slices.Equal(a.Requires, b.Requires) {
		parts = append(parts, "requires")
	}
	if compactDeterministicJSON(a.Cases) != compactDeterministicJSON(b.Cases) || a.OmittedCases != b.OmittedCases {
		parts = append(parts, "cases")
	}
	return strings.Join(parts, ", ")
}

func compareClaimDiffEntry(a, b ClaimDiffEntry) int {
	if c := cmp.Compare(a.ModuleSlug, b.ModuleSlug); c != 0 {
		return c
	}
	return cmp.Compare(a.ID, b.ID)
}

type diagramSnapshotItem struct {
	digest string
	val    any
}

func countSetDelta[T comparable](base, head []T) (added, removed int) {
	bset := make(map[T]struct{}, len(base))
	for _, x := range base {
		bset[x] = struct{}{}
	}
	hset := make(map[T]struct{}, len(head))
	for _, x := range head {
		hset[x] = struct{}{}
		if _, ok := bset[x]; !ok {
			added++
		}
	}
	for _, x := range base {
		if _, ok := hset[x]; !ok {
			removed++
		}
	}
	return added, removed
}

func formatSetDelta[T comparable](label string, base, head []T) string {
	added, removed := countSetDelta(base, head)
	if added == 0 && removed == 0 {
		return ""
	}
	return fmt.Sprintf("%s (+%d/-%d)", label, added, removed)
}

func countMultisetDelta[T comparable](base, head []T) (added, removed int) {
	bcount := make(map[T]int, len(base))
	for _, x := range base {
		bcount[x]++
	}
	hcount := make(map[T]int, len(head))
	for _, x := range head {
		hcount[x]++
	}
	for x, hn := range hcount {
		if bn := bcount[x]; hn > bn {
			added += hn - bn
		}
	}
	for x, bn := range bcount {
		if hn := hcount[x]; bn > hn {
			removed += bn - hn
		}
	}
	return added, removed
}

func formatMultisetDelta[T comparable](label string, base, head []T) string {
	added, removed := countMultisetDelta(base, head)
	if added == 0 && removed == 0 {
		return ""
	}
	return fmt.Sprintf("%s (+%d/-%d)", label, added, removed)
}

func describeBoundaryChange(a, b BoundaryFact) string {
	var parts []string
	if a.Peer != b.Peer {
		parts = append(parts, "peer")
	}
	if a.Transport != b.Transport {
		parts = append(parts, "transport")
	}
	if d := formatSetDelta("capabilities", a.Capabilities, b.Capabilities); d != "" {
		parts = append(parts, d)
	}
	if d := formatSetDelta("rules", a.Rules, b.Rules); d != "" {
		parts = append(parts, d)
	}
	return strings.Join(parts, ", ")
}

func describePackagesChange(a, b PackagesFact) string {
	var parts []string
	aPkgs := make([]string, len(a.Packages))
	for i, p := range a.Packages {
		aPkgs[i] = p.Path
	}
	bPkgs := make([]string, len(b.Packages))
	for i, p := range b.Packages {
		bPkgs[i] = p.Path
	}
	if d := formatSetDelta("packages", aPkgs, bPkgs); d != "" {
		parts = append(parts, d)
	} else if compactDeterministicJSON(a.Packages) != compactDeterministicJSON(b.Packages) {
		parts = append(parts, "package metadata")
	}
	if d := formatSetDelta("edges", a.DirectEdges, b.DirectEdges); d != "" {
		parts = append(parts, d)
	}
	if d := formatSetDelta("allowed_edges", a.AllowedEdges, b.AllowedEdges); d != "" {
		parts = append(parts, d)
	}
	if d := formatSetDelta("layer_exceptions", a.LayerExceptions, b.LayerExceptions); d != "" {
		parts = append(parts, d)
	}
	if d := formatSetDelta("external_deps", a.ExternalDeps, b.ExternalDeps); d != "" {
		parts = append(parts, d)
	}
	if d := formatSetDelta("policies", a.Policies, b.Policies); d != "" {
		parts = append(parts, d)
	}
	if !slices.Equal(a.IgnoredPackages, b.IgnoredPackages) || !slices.Equal(a.SkippedDirs, b.SkippedDirs) || !slices.Equal(a.NestedModules, b.NestedModules) {
		parts = append(parts, "exclusions")
	}
	return strings.Join(parts, ", ")
}

func describeEntityChange(a, b EntityFact) string {
	var parts []string
	if a.Description != b.Description {
		parts = append(parts, "description")
	}
	aAttrs := make([]string, len(a.Attributes))
	for i, at := range a.Attributes {
		aAttrs[i] = compactDeterministicJSON(at)
	}
	bAttrs := make([]string, len(b.Attributes))
	for i, at := range b.Attributes {
		bAttrs[i] = compactDeterministicJSON(at)
	}
	if d := formatSetDelta("attributes", aAttrs, bAttrs); d != "" {
		parts = append(parts, d)
	} else if compactDeterministicJSON(a.Attributes) != compactDeterministicJSON(b.Attributes) {
		parts = append(parts, "attribute order")
	}
	if d := formatSetDelta("relationships", a.Relationships, b.Relationships); d != "" {
		parts = append(parts, d)
	}
	aCons := make([]string, len(a.Constraints))
	for i, c := range a.Constraints {
		aCons[i] = constraintIdentityKey(c)
	}
	bCons := make([]string, len(b.Constraints))
	for i, c := range b.Constraints {
		bCons[i] = constraintIdentityKey(c)
	}
	if d := formatSetDelta("constraints", aCons, bCons); d != "" {
		parts = append(parts, d)
	}
	return strings.Join(parts, ", ")
}

func describeStateChange(a, b StateFact) string {
	var parts []string
	aTr := make([]string, len(a.Transitions))
	for i, tr := range a.Transitions {
		tr.Provenance = nil
		aTr[i] = compactDeterministicJSON(tr)
	}
	bTr := make([]string, len(b.Transitions))
	for i, tr := range b.Transitions {
		tr.Provenance = nil
		bTr[i] = compactDeterministicJSON(tr)
	}
	if d := formatSetDelta("transitions", aTr, bTr); d != "" {
		parts = append(parts, d)
	}
	if d := formatSetDelta("unreached", a.UnreachedStates, b.UnreachedStates); d != "" {
		parts = append(parts, d)
	}
	return strings.Join(parts, ", ")
}

func describeSequenceChange(a, b SequenceFact) string {
	var parts []string
	if d := formatMultisetDelta("messages", a.Messages, b.Messages); d != "" {
		parts = append(parts, d)
	} else if compactDeterministicJSON(a.Messages) != compactDeterministicJSON(b.Messages) {
		parts = append(parts, "message order")
	}
	if a.OmittedMessages != b.OmittedMessages {
		parts = append(parts, "omitted")
	}
	return strings.Join(parts, ", ")
}

func describeRequirementsChange(a, b RequirementsFact) string {
	var parts []string
	aMods := make([]string, len(a.Modules))
	for i, m := range a.Modules {
		aMods[i] = m.Slug
	}
	bMods := make([]string, len(b.Modules))
	for i, m := range b.Modules {
		bMods[i] = m.Slug
	}
	if d := formatSetDelta("modules", aMods, bMods); d != "" {
		parts = append(parts, d)
	}
	aClaims := make([]string, len(a.Requirements))
	for i, r := range a.Requirements {
		aClaims[i] = r.ModuleSlug + "/" + r.ID + ":" + string(r.Status)
	}
	bClaims := make([]string, len(b.Requirements))
	for i, r := range b.Requirements {
		bClaims[i] = r.ModuleSlug + "/" + r.ID + ":" + string(r.Status)
	}
	if d := formatSetDelta("claims", aClaims, bClaims); d != "" {
		parts = append(parts, d)
	}
	if d := formatSetDelta("dependencies", RequirementEdges(a), RequirementEdges(b)); d != "" {
		parts = append(parts, d)
	}
	if len(parts) == 0 && compactDeterministicJSON(a) != compactDeterministicJSON(b) {
		parts = append(parts, "metadata")
	}
	return strings.Join(parts, ", ")
}

func describeDiagramItemChange(baseVal, headVal any) string {
	switch a := baseVal.(type) {
	case BoundaryFact:
		if b, ok := headVal.(BoundaryFact); ok {
			return describeBoundaryChange(a, b)
		}
	case PackagesFact:
		if b, ok := headVal.(PackagesFact); ok {
			return describePackagesChange(a, b)
		}
	case RequirementsFact:
		if b, ok := headVal.(RequirementsFact); ok {
			return describeRequirementsChange(a, b)
		}
	case EntityFact:
		if b, ok := headVal.(EntityFact); ok {
			return describeEntityChange(a, b)
		}
	case StateFact:
		if b, ok := headVal.(StateFact); ok {
			return describeStateChange(a, b)
		}
	case SequenceFact:
		if b, ok := headVal.(SequenceFact); ok {
			return describeSequenceChange(a, b)
		}
	}
	return ""
}

func indexDiagramItems(diag *DiagramsReport) map[[3]string]diagramSnapshotItem {
	items := make(map[[3]string]diagramSnapshotItem)
	if diag == nil {
		return items
	}
	for _, g := range diag.Groups {
		for _, pf := range g.Packages {
			cp := pf
			cp.Provenance = nil
			items[[3]string{g.Slug, KindPackages, pf.Title}] = diagramSnapshotItem{digest: compactDeterministicJSON(cp), val: cp}
		}
		if g.Requirements != nil {
			cp := *g.Requirements
			cp.Modules = slices.Clone(g.Requirements.Modules)
			cp.Requirements = make([]RequirementNode, len(g.Requirements.Requirements))
			for i, r := range g.Requirements.Requirements {
				r.Source = nil
				cp.Requirements[i] = r
			}
			items[[3]string{g.Slug, KindRequirements, cp.Title}] = diagramSnapshotItem{digest: compactDeterministicJSON(cp), val: cp}
		}
		for _, bf := range g.Boundaries {
			cp := bf
			cp.Provenance = nil
			items[[3]string{g.Slug, KindBoundaries, bf.Kind + ":" + bf.Name}] = diagramSnapshotItem{digest: compactDeterministicJSON(cp), val: cp}
		}
		for _, e := range g.Entities {
			cp := e
			cp.Provenance = nil
			label := e.Name
			if e.Namespace != "" {
				label = e.Namespace + "." + e.Name
			}
			items[[3]string{g.Slug, KindEntities, label}] = diagramSnapshotItem{digest: compactDeterministicJSON(cp), val: cp}
		}
		for _, sm := range g.States {
			cp := sm
			cp.Provenance = nil
			cp.Transitions = slices.Clone(sm.Transitions)
			for i := range cp.Transitions {
				cp.Transitions[i].Provenance = nil
			}
			label := sm.Name
			if sm.Namespace != "" {
				label = sm.Namespace + "." + sm.Name
			}
			items[[3]string{g.Slug, KindStates, label}] = diagramSnapshotItem{digest: compactDeterministicJSON(cp), val: cp}
		}
		for _, seq := range g.Sequences {
			cp := seq
			cp.Provenance = nil
			items[[3]string{g.Slug, KindSequences, seq.Title}] = diagramSnapshotItem{digest: compactDeterministicJSON(cp), val: cp}
		}
	}
	return items
}

// ComputeSemanticDiff computes deterministic intent-level differences between base and head snapshots.
func ComputeSemanticDiff(base, head ReportSnapshot) SemanticDiff {
	baseClaims := indexClaims(base.Modules)
	headClaims := indexClaims(head.Modules)

	var diff SemanticDiff
	for k, h := range headClaims {
		b, ok := baseClaims[k]
		if !ok {
			diff.ClaimsAdded = append(diff.ClaimsAdded, ClaimDiffEntry{
				ID:         h.record.ID,
				ModuleSlug: h.moduleSlug,
				Status:     h.record.Status,
				Title:      h.record.Title,
			})
			continue
		}
		if b.record.Status != h.record.Status {
			diff.ClaimsStatusChanged = append(diff.ClaimsStatusChanged, ClaimDiffEntry{
				Detail:     describeClaimChanges(b.record, h.record),
				FromStatus: b.record.Status,
				ID:         h.record.ID,
				ModuleSlug: h.moduleSlug,
				Status:     h.record.Status,
				Title:      h.record.Title,
			})
			continue
		}
		if detail := describeClaimChanges(b.record, h.record); detail != "" {
			diff.ClaimsChanged = append(diff.ClaimsChanged, ClaimDiffEntry{
				Detail:     detail,
				ID:         h.record.ID,
				ModuleSlug: h.moduleSlug,
				Status:     h.record.Status,
				Title:      h.record.Title,
			})
		}
	}
	for k, b := range baseClaims {
		if _, ok := headClaims[k]; !ok {
			diff.ClaimsRemoved = append(diff.ClaimsRemoved, ClaimDiffEntry{
				ID:         b.record.ID,
				ModuleSlug: b.moduleSlug,
				Status:     b.record.Status,
				Title:      b.record.Title,
			})
		}
	}
	slices.SortFunc(diff.ClaimsAdded, compareClaimDiffEntry)
	slices.SortFunc(diff.ClaimsChanged, compareClaimDiffEntry)
	slices.SortFunc(diff.ClaimsRemoved, compareClaimDiffEntry)
	slices.SortFunc(diff.ClaimsStatusChanged, compareClaimDiffEntry)

	baseDiag := indexDiagramItems(base.Diagrams)
	headDiag := indexDiagramItems(head.Diagrams)
	allKeys := make(map[[3]string]struct{}, len(baseDiag)+len(headDiag))
	for k := range baseDiag {
		allKeys[k] = struct{}{}
	}
	for k := range headDiag {
		allKeys[k] = struct{}{}
	}
	sortedKeys := slices.Collect(maps.Keys(allKeys))
	slices.SortFunc(sortedKeys, func(a, b [3]string) int {
		if c := cmp.Compare(a[0], b[0]); c != 0 {
			return c
		}
		if c := cmp.Compare(a[1], b[1]); c != 0 {
			return c
		}
		return cmp.Compare(a[2], b[2])
	})
	for _, k := range sortedKeys {
		bv, inBase := baseDiag[k]
		hv, inHead := headDiag[k]
		switch {
		case !inBase && inHead:
			diff.DiagramChanges = append(diff.DiagramChanges, DiagramChange{Action: "added", Group: k[0], Kind: k[1], Item: k[2]})
		case inBase && !inHead:
			diff.DiagramChanges = append(diff.DiagramChanges, DiagramChange{Action: "removed", Group: k[0], Kind: k[1], Item: k[2]})
		case bv.digest != hv.digest:
			diff.DiagramChanges = append(diff.DiagramChanges, DiagramChange{
				Action: "changed",
				Detail: describeDiagramItemChange(bv.val, hv.val),
				Group:  k[0],
				Kind:   k[1],
				Item:   k[2],
			})
		}
	}
	baseSys := indexGroupSystems(base.Diagrams)
	headSys := indexGroupSystems(head.Diagrams)
	for _, slug := range slices.Sorted(maps.Keys(headSys)) {
		bSys := baseSys[slug]
		hSys := headSys[slug]
		if bSys != "" && hSys != "" && bSys != hSys {
			diff.DiagramChanges = append(diff.DiagramChanges, DiagramChange{
				Action: "changed",
				Detail: bSys + " -> " + hSys,
				Group:  slug,
				Kind:   KindBoundaries,
				Item:   "system",
			})
		}
	}
	slices.SortFunc(diff.DiagramChanges, func(a, b DiagramChange) int {
		if c := cmp.Compare(a.Group, b.Group); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		return cmp.Compare(a.Item, b.Item)
	})

	diff.HasChanges = len(diff.ClaimsAdded) > 0 || len(diff.ClaimsChanged) > 0 || len(diff.ClaimsRemoved) > 0 || len(diff.ClaimsStatusChanged) > 0 || len(diff.DiagramChanges) > 0
	return diff
}

func indexGroupSystems(dr *DiagramsReport) map[string]string {
	if dr == nil {
		return nil
	}
	out := make(map[string]string, len(dr.Groups))
	for _, g := range dr.Groups {
		if g.Slug == "" {
			continue
		}
		sys := g.System
		if sys == "" && len(g.Boundaries) > 0 {
			sys = defaultSystemName
		}
		if sys != "" {
			out[g.Slug] = sys
		}
	}
	return out
}
