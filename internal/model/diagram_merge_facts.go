package model

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"github.com/fmind/go-claims/internal/sanitize"
)

func mergeBoundaryFact(dst *BoundaryFact, src BoundaryFact, prov Provenance) error {
	if dst.Peer != src.Peer {
		return fmt.Errorf("conflicting peer for %s boundary %q: %q vs %q", dst.Kind, dst.Name, dst.Peer, src.Peer)
	}
	if dst.Transport != "" && src.Transport != "" && dst.Transport != src.Transport {
		return fmt.Errorf("conflicting transport for %s boundary %q: %q vs %q", dst.Kind, dst.Name, dst.Transport, src.Transport)
	}
	if dst.Transport == "" && src.Transport != "" {
		dst.Transport = src.Transport
	}
	if len(src.Capabilities) > 0 {
		capSet := make(map[string]struct{}, len(dst.Capabilities)+len(src.Capabilities))
		for _, c := range dst.Capabilities {
			capSet[c] = struct{}{}
		}
		for _, c := range src.Capabilities {
			capSet[c] = struct{}{}
		}
		if len(capSet) > sanitize.MaxBoundaryCapabilities {
			return fmt.Errorf("merged capabilities count %d for boundary %q exceeds limit %d", len(capSet), dst.Name, sanitize.MaxBoundaryCapabilities)
		}
		dst.Capabilities = slices.Sorted(maps.Keys(capSet))
	}
	mergedRules, err := mergeRules(dst.Rules, src.Rules)
	if err != nil {
		return err
	}
	dst.Rules = mergedRules
	dst.Provenance = appendProvenance(dst.Provenance, prov)
	return nil
}

func mergeEntityFact(dst *EntityFact, src EntityFact, prov Provenance) error {
	if dst.Description == "" && src.Description != "" {
		dst.Description = src.Description
	}
	attrIdx := make(map[string]int, len(dst.Attributes))
	for i, a := range dst.Attributes {
		attrIdx[a.Name] = i
	}
	for _, sa := range src.Attributes {
		if idx, ok := attrIdx[sa.Name]; ok {
			da := &dst.Attributes[idx]
			if da.Type != sa.Type {
				return fmt.Errorf("conflicting type for entity attribute %s.%s: %q vs %q", dst.Name, da.Name, da.Type, sa.Type)
			}
			da.Nullable = da.Nullable || sa.Nullable
			if len(sa.Keys) > 0 {
				ks := make(map[string]struct{}, len(da.Keys)+len(sa.Keys))
				for _, k := range da.Keys {
					ks[k] = struct{}{}
				}
				for _, k := range sa.Keys {
					ks[k] = struct{}{}
				}
				da.Keys = slices.Sorted(maps.Keys(ks))
			}
		} else {
			if len(dst.Attributes) >= sanitize.MaxEntityAttributes {
				return fmt.Errorf("merged attributes for entity %q exceed limit %d", dst.Name, sanitize.MaxEntityAttributes)
			}
			attrIdx[sa.Name] = len(dst.Attributes)
			dst.Attributes = append(dst.Attributes, sa)
		}
	}
	rels, err := dedupSortEntityRelationships(dst.Name, dst.Relationships, src.Relationships)
	if err != nil {
		return err
	}
	dst.Relationships = rels
	constraints, err := mergeEntityConstraints(dst.Constraints, src.Constraints)
	if err != nil {
		return err
	}
	dst.Constraints = constraints
	dst.Provenance = appendProvenance(dst.Provenance, prov)
	return nil
}

type entityRelIdentity struct {
	from        string
	fromField   string
	toNamespace string
	to          string
	label       string
	targetField string
}

func dedupSortEntityRelationships(entityName string, lists ...[]EntityRelationship) ([]EntityRelationship, error) {
	byID := make(map[entityRelIdentity]EntityRelationship)
	for _, list := range lists {
		for _, r := range list {
			id := entityRelIdentity{
				from:        r.From,
				fromField:   r.FromField,
				toNamespace: r.ToNamespace,
				to:          r.To,
				label:       r.Label,
				targetField: r.TargetField,
			}
			if prev, exists := byID[id]; exists {
				prev.ForeignKey = prev.ForeignKey || r.ForeignKey
				prev.Many = prev.Many || r.Many
				prev.Optional = prev.Optional || r.Optional
				byID[id] = prev
			} else {
				byID[id] = r
			}
		}
	}
	if len(byID) == 0 {
		return nil, nil
	}
	if len(byID) > sanitize.MaxEntityRelationships {
		return nil, fmt.Errorf("merged relationships for entity %q count %d exceeds limit %d", entityName, len(byID), sanitize.MaxEntityRelationships)
	}
	out := slices.Collect(maps.Values(byID))
	slices.SortFunc(out, compareEntityRelationships)
	return out, nil
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case !a:
		return -1
	default:
		return 1
	}
}

func compareTypeKey(a, b typeKey) int {
	if c := cmp.Compare(a.name, b.name); c != 0 {
		return c
	}
	return cmp.Compare(a.namespace, b.namespace)
}

func compareTransitions(a, b StateTransition) int {
	if c := compareBool(a.Rejected, b.Rejected); c != 0 {
		return c
	}
	aStart, bStart := 1, 1
	if a.From == "[*]" {
		aStart = 0
	}
	if b.From == "[*]" {
		bStart = 0
	}
	if c := cmp.Compare(aStart, bStart); c != 0 {
		return c
	}
	if c := compareBool(a.Terminal, b.Terminal); c != 0 {
		return c
	}
	if c := cmp.Compare(a.From, b.From); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Trigger, b.Trigger); c != 0 {
		return c
	}
	return cmp.Compare(a.To, b.To)
}

func compareEntityRelationships(a, b EntityRelationship) int {
	if c := cmp.Compare(a.From, b.From); c != 0 {
		return c
	}
	if c := cmp.Compare(a.FromField, b.FromField); c != 0 {
		return c
	}
	if c := cmp.Compare(a.ToNamespace, b.ToNamespace); c != 0 {
		return c
	}
	if c := cmp.Compare(a.To, b.To); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Label, b.Label); c != 0 {
		return c
	}
	if c := cmp.Compare(a.TargetField, b.TargetField); c != 0 {
		return c
	}
	if c := compareBool(a.ForeignKey, b.ForeignKey); c != 0 {
		return c
	}
	if c := compareBool(a.Many, b.Many); c != 0 {
		return c
	}
	return compareBool(a.Optional, b.Optional)
}

func mergeSortedStrings(a, b []string) []string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(a)+len(b))
	for _, s := range a {
		set[s] = struct{}{}
	}
	for _, s := range b {
		set[s] = struct{}{}
	}
	return slices.Sorted(maps.Keys(set))
}

func mergePackageEdgesStrict(a, b []PackageEdge, label string, maxItems int, pkgMap map[string]PackageInfo, allowSelf bool) ([]PackageEdge, error) {
	set := make(map[PackageEdge]struct{}, len(a)+len(b))
	for _, list := range [][]PackageEdge{a, b} {
		for _, e := range list {
			if !allowSelf && e.From == e.To {
				continue
			}
			if len(pkgMap) > 0 {
				if _, ok := pkgMap[e.From]; !ok {
					continue
				}
				if _, ok := pkgMap[e.To]; !ok {
					continue
				}
			}
			set[e] = struct{}{}
		}
	}
	if len(set) > maxItems {
		return nil, fmt.Errorf("merged %s count %d exceeds limit %d", label, len(set), maxItems)
	}
	if len(set) == 0 {
		return nil, nil
	}
	merged := slices.Collect(maps.Keys(set))
	slices.SortFunc(merged, func(x, y PackageEdge) int {
		if c := cmp.Compare(x.From, y.From); c != 0 {
			return c
		}
		return cmp.Compare(x.To, y.To)
	})
	return merged, nil
}

func mergePackagesFact(dst *PackagesFact, src PackagesFact, prov Provenance) error {
	pkgMap := make(map[string]PackageInfo, len(dst.Packages))
	for _, p := range dst.Packages {
		pkgMap[p.Path] = p
	}
	for _, p := range src.Packages {
		if prev, exists := pkgMap[p.Path]; exists {
			if prev.Layer != p.Layer {
				return fmt.Errorf("conflicting layer for package %q: %d vs %d", p.Path, prev.Layer, p.Layer)
			}
			if prev.LayerName != "" && p.LayerName != "" && prev.LayerName != p.LayerName {
				return fmt.Errorf("conflicting layer name for package %q: %q vs %q", p.Path, prev.LayerName, p.LayerName)
			}
			if prev.Description == "" && p.Description != "" {
				prev.Description = p.Description
			}
			if prev.LayerName == "" && p.LayerName != "" {
				prev.LayerName = p.LayerName
			}
			pkgMap[p.Path] = prev
		} else {
			if len(pkgMap) >= sanitize.MaxLayerPackages {
				return fmt.Errorf("merged packages for %q exceed limit %d", dst.Title, sanitize.MaxLayerPackages)
			}
			pkgMap[p.Path] = p
		}
	}
	dst.Packages = slices.Collect(maps.Values(pkgMap))
	var err error
	if dst.DirectEdges, err = mergePackageEdgesStrict(dst.DirectEdges, src.DirectEdges, "direct_edges", sanitize.MaxPackageEdges, pkgMap, false); err != nil {
		return err
	}
	if dst.AllowedEdges, err = mergePackageEdgesStrict(dst.AllowedEdges, src.AllowedEdges, "allowed_edges", sanitize.MaxPackageExceptions, nil, true); err != nil {
		return err
	}
	if dst.LayerExceptions, err = mergePackageEdgesStrict(dst.LayerExceptions, src.LayerExceptions, "layer_exceptions", sanitize.MaxPackageExceptions, nil, true); err != nil {
		return err
	}
	if dst.ExternalDeps, err = mergePackageEdgesStrict(dst.ExternalDeps, src.ExternalDeps, "external_deps", sanitize.MaxExternalDeps, nil, false); err != nil {
		return err
	}
	dst.Policies = mergeSortedStrings(dst.Policies, src.Policies)
	if len(dst.Policies) > sanitize.MaxPackagePolicies {
		return fmt.Errorf("merged policies count %d exceeds limit %d", len(dst.Policies), sanitize.MaxPackagePolicies)
	}
	dst.IgnoredPackages = mergeSortedStrings(dst.IgnoredPackages, src.IgnoredPackages)
	if len(dst.IgnoredPackages) > sanitize.MaxPackageExceptions {
		return fmt.Errorf("merged ignored_packages count %d exceeds limit %d", len(dst.IgnoredPackages), sanitize.MaxPackageExceptions)
	}
	dst.SkippedDirs = mergeSortedStrings(dst.SkippedDirs, src.SkippedDirs)
	if len(dst.SkippedDirs) > sanitize.MaxPackageExceptions {
		return fmt.Errorf("merged skipped_dirs count %d exceeds limit %d", len(dst.SkippedDirs), sanitize.MaxPackageExceptions)
	}
	dst.NestedModules = mergeSortedStrings(dst.NestedModules, src.NestedModules)
	if len(dst.NestedModules) > sanitize.MaxPackageExceptions {
		return fmt.Errorf("merged nested_modules count %d exceeds limit %d", len(dst.NestedModules), sanitize.MaxPackageExceptions)
	}
	dst.Provenance = appendProvenance(dst.Provenance, prov)
	return nil
}

func sortPackagesFact(pf *PackagesFact) error {
	layerOf := make(map[string]int, len(pf.Packages))
	for _, p := range pf.Packages {
		layerOf[p.Path] = p.Layer
	}
	slices.SortFunc(pf.Packages, func(a, b PackageInfo) int {
		if c := cmp.Compare(b.Layer, a.Layer); c != 0 {
			return c
		}
		return cmp.Compare(a.Path, b.Path)
	})
	reduced, err := ReducePackageEdgesAcyclic(pf.Packages, pf.DirectEdges)
	if err != nil {
		return fmt.Errorf("packages %q: %w", pf.Title, err)
	}
	pf.ReducedEdges = reduced
	if pf.DirectEdges == nil {
		pf.DirectEdges = []PackageEdge{}
	}
	if pf.ReducedEdges == nil {
		pf.ReducedEdges = []PackageEdge{}
	}
	cmpEdge := func(a, b PackageEdge) int {
		if c := cmp.Compare(layerOf[b.From], layerOf[a.From]); c != 0 {
			return c
		}
		if c := cmp.Compare(a.From, b.From); c != 0 {
			return c
		}
		return cmp.Compare(a.To, b.To)
	}
	slices.SortFunc(pf.DirectEdges, cmpEdge)
	slices.SortFunc(pf.ReducedEdges, cmpEdge)
	slices.SortFunc(pf.AllowedEdges, cmpEdge)
	slices.SortFunc(pf.LayerExceptions, cmpEdge)
	slices.SortFunc(pf.ExternalDeps, cmpEdge)
	slices.Sort(pf.Policies)
	slices.Sort(pf.IgnoredPackages)
	slices.Sort(pf.SkippedDirs)
	slices.Sort(pf.NestedModules)
	sortProvenance(pf.Provenance)
	return nil
}
