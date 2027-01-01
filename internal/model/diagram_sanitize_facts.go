package model

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/fmind/go-claims/internal/sanitize"
)

func sanitizeBoundaryFact(bf BoundaryFact, includeProv bool, scrubber *sanitize.PathScrubber, secrets map[string]struct{}) (BoundaryFact, error) {
	if !isValidBoundaryKind(bf.Kind) {
		return BoundaryFact{}, fmt.Errorf("invalid boundary kind %q", bf.Kind)
	}
	name := sanitizeDiagramText(bf.Name, scrubber, sanitize.MaxKeyLen, secrets)
	peer := sanitizeDiagramText(bf.Peer, scrubber, sanitize.MaxKeyLen, secrets)
	if name == "" || peer == "" {
		return BoundaryFact{}, errors.New("boundary requires non-empty name and peer")
	}
	if len(bf.Capabilities) > sanitize.MaxBoundaryCapabilities {
		return BoundaryFact{}, fmt.Errorf("boundary capabilities count %d exceeds limit %d", len(bf.Capabilities), sanitize.MaxBoundaryCapabilities)
	}
	caps := sanitizeUniqueStrings(bf.Capabilities, scrubber, sanitize.MaxKeyLen, secrets)
	rules, err := sanitizeRules(bf.Rules, scrubber, secrets)
	if err != nil {
		return BoundaryFact{}, err
	}
	if len(rules) == 0 {
		return BoundaryFact{}, fmt.Errorf("boundary %q requires at least one verified rule", name)
	}
	var prov []Provenance
	if includeProv {
		prov, err = sanitizeProvenanceSlice(bf.Provenance)
		if err != nil {
			return BoundaryFact{}, err
		}
	}
	return BoundaryFact{
		Capabilities: caps,
		Kind:         bf.Kind,
		Name:         name,
		Peer:         peer,
		Provenance:   prov,
		Rules:        rules,
		Transport:    sanitizeDiagramText(bf.Transport, scrubber, sanitize.MaxKeyLen, secrets),
	}, nil
}

func sanitizeWireBoundaries(raw []WireBoundary, modSlug string, scrubber *sanitize.PathScrubber, secrets map[string]struct{}) ([]WireBoundary, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > sanitize.MaxBoundariesPerCase {
		return nil, fmt.Errorf("boundaries count %d exceeds limit %d", len(raw), sanitize.MaxBoundariesPerCase)
	}
	out := make([]WireBoundary, 0, len(raw))
	for _, wb := range raw {
		group, err := sanitize.SanitizeDiagramGroup(wb.Group, modSlug)
		if err != nil {
			return nil, err
		}
		fact, err := sanitizeBoundaryFact(wb.Boundary, false, scrubber, secrets)
		if err != nil {
			return nil, err
		}
		sysName := sanitizeDiagramText(wb.System, scrubber, sanitize.MaxKeyLen, secrets)
		if strings.TrimSpace(wb.System) != "" && sysName == "" {
			return nil, fmt.Errorf("boundary %q has empty system name after sanitization", fact.Name)
		}
		out = append(out, WireBoundary{
			Boundary: fact,
			Group:    group,
			System:   sysName,
		})
	}
	return out, nil
}

func sanitizeReportBoundaries(raw []BoundaryFact) ([]BoundaryFact, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]BoundaryFact, 0, len(raw))
	for _, bf := range raw {
		clean, err := sanitizeBoundaryFact(bf, true, nil, nil)
		if err != nil {
			return nil, err
		}
		out = append(out, clean)
	}
	return out, nil
}

func sanitizeEntityKey(k string) (string, error) {
	switch k {
	case KeyPK, KeyFK, KeyUK:
		return k, nil
	default:
		return "", fmt.Errorf("invalid entity key %q", k)
	}
}

func sanitizeEntityFact(e EntityFact, strict bool, scrubber *sanitize.PathScrubber, secrets map[string]struct{}) (EntityFact, error) {
	name := sanitizeDiagramText(e.Name, scrubber, sanitize.MaxKeyLen, secrets)
	if name == "" {
		return EntityFact{}, errors.New("entity name is required")
	}
	if len(e.Attributes) > sanitize.MaxEntityAttributes {
		return EntityFact{}, fmt.Errorf("entity %q attributes count %d exceeds limit %d", name, len(e.Attributes), sanitize.MaxEntityAttributes)
	}
	attrs := make([]EntityAttribute, 0, len(e.Attributes))
	for _, a := range e.Attributes {
		aname := sanitizeDiagramText(a.Name, scrubber, sanitize.MaxKeyLen, secrets)
		atype := sanitizeDiagramText(a.Type, scrubber, sanitize.MaxKeyLen, secrets)
		if aname == "" || atype == "" {
			if strict {
				return EntityFact{}, fmt.Errorf("entity %q has attribute with empty name or type", name)
			}
			continue
		}
		keySet := make(map[string]struct{}, len(a.Keys))
		for _, k := range a.Keys {
			ck, kerr := sanitizeEntityKey(k)
			if kerr != nil {
				return EntityFact{}, kerr
			}
			keySet[ck] = struct{}{}
		}
		keys := slices.Sorted(maps.Keys(keySet))
		if len(keys) == 0 {
			keys = nil
		}
		attrs = append(attrs, EntityAttribute{
			Keys:     keys,
			Name:     aname,
			Nullable: a.Nullable,
			Type:     atype,
		})
	}
	if len(attrs) == 0 {
		return EntityFact{}, fmt.Errorf("entity %q requires at least one attribute", name)
	}
	if len(e.Relationships) > sanitize.MaxEntityRelationships {
		return EntityFact{}, fmt.Errorf("entity %q relationships count %d exceeds limit %d", name, len(e.Relationships), sanitize.MaxEntityRelationships)
	}
	rels := make([]EntityRelationship, 0, len(e.Relationships))
	for _, r := range e.Relationships {
		from := sanitizeDiagramText(r.From, scrubber, sanitize.MaxKeyLen, secrets)
		to := sanitizeDiagramText(r.To, scrubber, sanitize.MaxKeyLen, secrets)
		label := sanitizeDiagramText(r.Label, scrubber, sanitize.MaxKeyLen, secrets)
		if from == "" {
			from = name
		}
		if to == "" {
			if strict {
				return EntityFact{}, fmt.Errorf("entity %q relationship missing target", name)
			}
			continue
		}
		if label == "" {
			label = "references"
		}
		rels = append(rels, EntityRelationship{
			ForeignKey:  r.ForeignKey,
			From:        from,
			FromField:   sanitizeDiagramText(r.FromField, scrubber, sanitize.MaxKeyLen, secrets),
			Label:       label,
			Many:        r.Many,
			Optional:    r.Optional,
			TargetField: sanitizeDiagramText(r.TargetField, scrubber, sanitize.MaxKeyLen, secrets),
			To:          to,
			ToNamespace: sanitizeDiagramText(r.ToNamespace, scrubber, sanitize.MaxStringLen, secrets),
		})
	}
	if len(rels) == 0 {
		rels = nil
	}
	constraints, err := sanitizeEntityConstraints(e.Constraints, scrubber, secrets)
	if err != nil {
		return EntityFact{}, err
	}
	if len(constraints) == 0 {
		return EntityFact{}, fmt.Errorf("entity %q requires at least one verified constraint", name)
	}
	var prov []Provenance
	if strict {
		prov, err = sanitizeProvenanceSlice(e.Provenance)
		if err != nil {
			return EntityFact{}, err
		}
	}
	return EntityFact{
		Attributes:    attrs,
		Constraints:   constraints,
		Description:   sanitizeDiagramText(e.Description, scrubber, sanitize.MaxStringLen, secrets),
		Name:          name,
		Namespace:     sanitizeDiagramText(e.Namespace, scrubber, sanitize.MaxStringLen, secrets),
		Provenance:    prov,
		Relationships: rels,
	}, nil
}

func sanitizeWireEntities(raw []WireEntity, modSlug string, scrubber *sanitize.PathScrubber, secrets map[string]struct{}) ([]WireEntity, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > sanitize.MaxEntitiesPerCase {
		return nil, fmt.Errorf("entities count %d exceeds limit %d", len(raw), sanitize.MaxEntitiesPerCase)
	}
	out := make([]WireEntity, 0, len(raw))
	for _, we := range raw {
		group, err := sanitize.SanitizeDiagramGroup(we.Group, modSlug)
		if err != nil {
			return nil, err
		}
		fact, err := sanitizeEntityFact(we.Entity, false, scrubber, secrets)
		if err != nil {
			return nil, err
		}
		out = append(out, WireEntity{Entity: fact, Group: group})
	}
	return out, nil
}

func sanitizeReportEntities(raw []EntityFact) ([]EntityFact, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]EntityFact, 0, len(raw))
	for _, e := range raw {
		clean, err := sanitizeEntityFact(e, true, nil, nil)
		if err != nil {
			return nil, err
		}
		out = append(out, clean)
	}
	return out, nil
}

func sanitizeStateFact(sm StateFact, strict bool, scrubber *sanitize.PathScrubber, secrets map[string]struct{}) (StateFact, bool, error) {
	name := sanitizeDiagramText(sm.Name, scrubber, sanitize.MaxKeyLen, secrets)
	if name == "" {
		return StateFact{}, false, errors.New("state name is required")
	}
	if len(sm.Transitions) == 0 {
		if strict {
			return StateFact{}, false, fmt.Errorf("state %q requires at least one transition", name)
		}
		return StateFact{}, false, nil
	}
	maxTr := sanitize.MaxTransitionsPerCase
	if strict {
		maxTr = sanitize.MaxTransitionsPerCase * sanitize.MaxStatesPerCase
	}
	if len(sm.Transitions) > maxTr {
		return StateFact{}, false, fmt.Errorf("state %q transitions count %d exceeds limit %d", name, len(sm.Transitions), maxTr)
	}
	trs := make([]StateTransition, 0, len(sm.Transitions))
	for _, tr := range sm.Transitions {
		from := sanitizeDiagramText(tr.From, scrubber, sanitize.MaxKeyLen, secrets)
		to := sanitizeDiagramText(tr.To, scrubber, sanitize.MaxKeyLen, secrets)
		trigger := sanitizeDiagramText(tr.Trigger, scrubber, sanitize.MaxStringLen, secrets)
		if from == "" || to == "" || trigger == "" {
			return StateFact{}, false, errors.New("state transition requires non-empty from, trigger, and to")
		}
		if tr.Terminal && to != "[*]" {
			return StateFact{}, false, fmt.Errorf("terminal transition in %q must target [*], got %q", name, to)
		}
		var tprov []Provenance
		if strict {
			var err error
			tprov, err = sanitizeProvenanceSlice(tr.Provenance)
			if err != nil {
				return StateFact{}, false, err
			}
		}
		trs = append(trs, StateTransition{
			From:       from,
			Provenance: tprov,
			Rejected:   tr.Rejected,
			Terminal:   tr.Terminal,
			To:         to,
			Trigger:    trigger,
		})
	}
	var prov []Provenance
	var unreached []string
	if strict {
		var err error
		prov, err = sanitizeProvenanceSlice(sm.Provenance)
		if err != nil {
			return StateFact{}, false, err
		}
		if len(sm.UnreachedStates) > sanitize.MaxDeclaredStates {
			return StateFact{}, false, fmt.Errorf("unreached states count %d exceeds limit %d", len(sm.UnreachedStates), sanitize.MaxDeclaredStates)
		}
		unreached = sanitizeUniqueStrings(sm.UnreachedStates, nil, sanitize.MaxKeyLen, nil)
	}
	return StateFact{
		Name:            name,
		Namespace:       sanitizeDiagramText(sm.Namespace, scrubber, sanitize.MaxStringLen, secrets),
		Provenance:      prov,
		Transitions:     trs,
		UnreachedStates: unreached,
	}, true, nil
}

func sanitizeWireStates(raw []WireState, modSlug string, scrubber *sanitize.PathScrubber, secrets map[string]struct{}) ([]WireState, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > sanitize.MaxStatesPerCase {
		return nil, fmt.Errorf("states count %d exceeds limit %d", len(raw), sanitize.MaxStatesPerCase)
	}
	out := make([]WireState, 0, len(raw))
	for _, ws := range raw {
		group, err := sanitize.SanitizeDiagramGroup(ws.Group, modSlug)
		if err != nil {
			return nil, err
		}
		if len(ws.DeclaredStates) > sanitize.MaxDeclaredStates {
			return nil, fmt.Errorf("declared states count %d exceeds limit %d", len(ws.DeclaredStates), sanitize.MaxDeclaredStates)
		}
		declared := sanitizeUniqueStrings(ws.DeclaredStates, scrubber, sanitize.MaxKeyLen, secrets)
		fact, keep, err := sanitizeStateFact(ws.State, false, scrubber, secrets)
		if err != nil {
			return nil, err
		}
		if !keep {
			continue
		}
		out = append(out, WireState{
			DeclaredStates: declared,
			Group:          group,
			State:          fact,
		})
	}
	return out, nil
}

func sanitizeReportStates(raw []StateFact) ([]StateFact, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]StateFact, 0, len(raw))
	for _, sm := range raw {
		clean, keep, err := sanitizeStateFact(sm, true, nil, nil)
		if err != nil {
			return nil, err
		}
		if keep {
			out = append(out, clean)
		}
	}
	return out, nil
}

func sanitizeSequenceFact(seq SequenceFact, strict bool, scrubber *sanitize.PathScrubber, secrets map[string]struct{}) (SequenceFact, bool, error) {
	title := sanitizeDiagramText(seq.Title, scrubber, sanitize.MaxStringLen, secrets)
	if title == "" {
		return SequenceFact{}, false, errors.New("sequence title is required")
	}
	if seq.OmittedMessages < 0 {
		return SequenceFact{}, false, fmt.Errorf("sequence %q has negative omitted_messages %d", title, seq.OmittedMessages)
	}
	omitted := seq.OmittedMessages
	rawMsgs := seq.Messages
	if len(rawMsgs) > sanitize.MaxMessagesPerSequence {
		if strict {
			return SequenceFact{}, false, fmt.Errorf("sequence %q messages count %d exceeds limit %d", title, len(rawMsgs), sanitize.MaxMessagesPerSequence)
		}
		omitted += len(rawMsgs) - sanitize.MaxMessagesPerSequence
		rawMsgs = rawMsgs[:sanitize.MaxMessagesPerSequence]
	}
	msgs := make([]SequenceMessage, 0, len(rawMsgs))
	for _, m := range rawMsgs {
		if m.Kind != MessageKindCall && m.Kind != MessageKindReturn {
			return SequenceFact{}, false, fmt.Errorf("invalid sequence message kind %q", m.Kind)
		}
		if m.Status != "" && m.Status != string(StepFailed) {
			return SequenceFact{}, false, fmt.Errorf("invalid sequence message status %q", m.Status)
		}
		from := sanitizeDiagramText(m.From, scrubber, sanitize.MaxKeyLen, secrets)
		to := sanitizeDiagramText(m.To, scrubber, sanitize.MaxKeyLen, secrets)
		label := sanitizeDiagramText(m.Label, scrubber, sanitize.MaxStringLen, secrets)
		if from == "" {
			from = "caller"
		}
		if to == "" {
			to = "target"
		}
		if label == "" {
			label = "message"
		}
		msgs = append(msgs, SequenceMessage{
			From:   from,
			Kind:   m.Kind,
			Label:  label,
			Status: m.Status,
			To:     to,
		})
	}
	if len(msgs) == 0 {
		if strict {
			return SequenceFact{}, false, fmt.Errorf("sequence %q requires at least one message", title)
		}
		return SequenceFact{}, false, nil
	}
	var prov []Provenance
	if strict {
		var err error
		prov, err = sanitizeProvenanceSlice(seq.Provenance)
		if err != nil {
			return SequenceFact{}, false, err
		}
	}
	return SequenceFact{
		Messages:        msgs,
		OmittedMessages: omitted,
		Provenance:      prov,
		Title:           title,
	}, true, nil
}

func sanitizeWireSequences(raw []WireSequence, modSlug string, scrubber *sanitize.PathScrubber, secrets map[string]struct{}) ([]WireSequence, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > sanitize.MaxSequencesPerCase {
		return nil, fmt.Errorf("sequences count %d exceeds limit %d", len(raw), sanitize.MaxSequencesPerCase)
	}
	out := make([]WireSequence, 0, len(raw))
	for _, ws := range raw {
		group, err := sanitize.SanitizeDiagramGroup(ws.Group, modSlug)
		if err != nil {
			return nil, err
		}
		fact, keep, err := sanitizeSequenceFact(ws.Sequence, false, scrubber, secrets)
		if err != nil {
			return nil, err
		}
		if !keep {
			continue
		}
		out = append(out, WireSequence{Group: group, Sequence: fact})
	}
	return out, nil
}

func sanitizeReportSequences(raw []SequenceFact) ([]SequenceFact, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]SequenceFact, 0, len(raw))
	for _, seq := range raw {
		clean, keep, err := sanitizeSequenceFact(seq, true, nil, nil)
		if err != nil {
			return nil, err
		}
		if keep {
			out = append(out, clean)
		}
	}
	return out, nil
}

func sanitizePackageEdgesStrict(raw []PackageEdge, label string, maxItems int, pkgSet map[string]struct{}, allowSelf, strict bool, scrubber *sanitize.PathScrubber, secrets map[string]struct{}) ([]PackageEdge, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > maxItems {
		return nil, fmt.Errorf("%s count %d exceeds limit %d", label, len(raw), maxItems)
	}
	seen := make(map[PackageEdge]struct{}, len(raw))
	out := make([]PackageEdge, 0, len(raw))
	for _, e := range raw {
		from := sanitizeDiagramText(e.From, scrubber, sanitize.MaxStringLen, secrets)
		to := sanitizeDiagramText(e.To, scrubber, sanitize.MaxStringLen, secrets)
		if from == "" || to == "" || (!allowSelf && from == to) {
			if strict {
				return nil, fmt.Errorf("%s contains invalid or self-loop edge %q -> %q", label, e.From, e.To)
			}
			continue
		}
		if len(pkgSet) > 0 {
			if _, ok := pkgSet[from]; !ok {
				if strict {
					return nil, fmt.Errorf("%s references unknown source package %q", label, from)
				}
				continue
			}
			if _, ok := pkgSet[to]; !ok {
				if strict {
					return nil, fmt.Errorf("%s references unknown target package %q", label, to)
				}
				continue
			}
		}
		edge := PackageEdge{From: from, To: to}
		if _, dup := seen[edge]; dup {
			continue
		}
		seen[edge] = struct{}{}
		out = append(out, edge)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func sanitizePackagesFact(pf PackagesFact, strict bool, scrubber *sanitize.PathScrubber, secrets map[string]struct{}) (PackagesFact, bool, error) {
	title := sanitizeDiagramText(pf.Title, scrubber, sanitize.MaxStringLen, secrets)
	if title == "" {
		if strict {
			return PackagesFact{}, false, errors.New("packages title is required")
		}
		title = "Package Architecture"
	}
	if len(pf.Packages) > sanitize.MaxLayerPackages {
		return PackagesFact{}, false, fmt.Errorf("packages %q count %d exceeds limit %d", title, len(pf.Packages), sanitize.MaxLayerPackages)
	}
	pkgs := make([]PackageInfo, 0, len(pf.Packages))
	pkgSet := make(map[string]struct{}, len(pf.Packages))
	for _, p := range pf.Packages {
		pkgPath := sanitizeDiagramText(p.Path, scrubber, sanitize.MaxStringLen, secrets)
		if pkgPath == "" {
			if strict {
				return PackagesFact{}, false, fmt.Errorf("packages %q contains empty package path", title)
			}
			continue
		}
		if _, dup := pkgSet[pkgPath]; dup {
			continue
		}
		pkgSet[pkgPath] = struct{}{}
		pkgs = append(pkgs, PackageInfo{
			Description: sanitizeDiagramText(p.Description, scrubber, sanitize.MaxStringLen, secrets),
			Layer:       p.Layer,
			LayerName:   sanitizeDiagramText(p.LayerName, scrubber, sanitize.MaxKeyLen, secrets),
			Path:        pkgPath,
		})
	}
	if len(pkgs) == 0 {
		if strict {
			return PackagesFact{}, false, fmt.Errorf("packages %q requires at least one package", title)
		}
		return PackagesFact{}, false, nil
	}
	if len(pf.Policies) > sanitize.MaxPackagePolicies {
		return PackagesFact{}, false, fmt.Errorf("package policies count %d exceeds limit %d", len(pf.Policies), sanitize.MaxPackagePolicies)
	}
	policies := sanitizeUniqueStrings(pf.Policies, scrubber, sanitize.MaxStringLen, secrets)
	directEdges, err := sanitizePackageEdgesStrict(pf.DirectEdges, "packages direct_edges", sanitize.MaxPackageEdges, pkgSet, false, strict, scrubber, secrets)
	if err != nil {
		return PackagesFact{}, false, err
	}
	reducedEdges, err := sanitizePackageEdgesStrict(pf.ReducedEdges, "packages reduced_edges", sanitize.MaxPackageEdges, pkgSet, false, strict, scrubber, secrets)
	if err != nil {
		return PackagesFact{}, false, err
	}
	if strict {
		if _, err := ReducePackageEdgesAcyclic(pkgs, directEdges); err != nil {
			return PackagesFact{}, false, fmt.Errorf("packages %q: %w", title, err)
		}
	}
	allowedEdges, err := sanitizePackageEdgesStrict(pf.AllowedEdges, "packages allowed_edges", sanitize.MaxPackageExceptions, nil, true, strict, scrubber, secrets)
	if err != nil {
		return PackagesFact{}, false, err
	}
	layerExceptions, err := sanitizePackageEdgesStrict(pf.LayerExceptions, "packages layer_exceptions", sanitize.MaxPackageExceptions, nil, true, strict, scrubber, secrets)
	if err != nil {
		return PackagesFact{}, false, err
	}
	extDeps, err := sanitizePackageEdgesStrict(pf.ExternalDeps, "packages external_deps", sanitize.MaxExternalDeps, nil, false, strict, scrubber, secrets)
	if err != nil {
		return PackagesFact{}, false, err
	}
	if len(pf.IgnoredPackages) > sanitize.MaxPackageExceptions {
		return PackagesFact{}, false, fmt.Errorf("packages ignored_packages count %d exceeds limit %d", len(pf.IgnoredPackages), sanitize.MaxPackageExceptions)
	}
	ignoredPkgs := sanitizeUniqueStrings(pf.IgnoredPackages, scrubber, sanitize.MaxStringLen, secrets)
	if len(pf.SkippedDirs) > sanitize.MaxPackageExceptions {
		return PackagesFact{}, false, fmt.Errorf("packages skipped_dirs count %d exceeds limit %d", len(pf.SkippedDirs), sanitize.MaxPackageExceptions)
	}
	skippedDirs := sanitizeUniqueStrings(pf.SkippedDirs, scrubber, sanitize.MaxStringLen, secrets)
	if len(pf.NestedModules) > sanitize.MaxPackageExceptions {
		return PackagesFact{}, false, fmt.Errorf("packages nested_modules count %d exceeds limit %d", len(pf.NestedModules), sanitize.MaxPackageExceptions)
	}
	nestedMods := sanitizeUniqueStrings(pf.NestedModules, scrubber, sanitize.MaxStringLen, secrets)
	var prov []Provenance
	if strict {
		prov, err = sanitizeProvenanceSlice(pf.Provenance)
		if err != nil {
			return PackagesFact{}, false, err
		}
		if directEdges == nil {
			directEdges = []PackageEdge{}
		}
		if reducedEdges == nil {
			reducedEdges = []PackageEdge{}
		}
	}
	return PackagesFact{
		AllowedEdges:    allowedEdges,
		DirectEdges:     directEdges,
		ExternalDeps:    extDeps,
		IgnoredPackages: ignoredPkgs,
		LayerExceptions: layerExceptions,
		NestedModules:   nestedMods,
		Packages:        pkgs,
		Policies:        policies,
		Provenance:      prov,
		ReducedEdges:    reducedEdges,
		SkippedDirs:     skippedDirs,
		Title:           title,
	}, true, nil
}

func sanitizeWirePackages(raw []WirePackages, modSlug string, scrubber *sanitize.PathScrubber, secrets map[string]struct{}) ([]WirePackages, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > sanitize.MaxPackagesPerCase {
		return nil, fmt.Errorf("packages facts count %d exceeds limit %d", len(raw), sanitize.MaxPackagesPerCase)
	}
	out := make([]WirePackages, 0, len(raw))
	for _, wp := range raw {
		group, err := sanitize.SanitizeDiagramGroup(wp.Group, modSlug)
		if err != nil {
			return nil, err
		}
		fact, keep, err := sanitizePackagesFact(wp.Packages, false, scrubber, secrets)
		if err != nil {
			return nil, err
		}
		if !keep {
			continue
		}
		out = append(out, WirePackages{Group: group, Packages: fact})
	}
	return out, nil
}

func sanitizeReportPackages(raw []PackagesFact) ([]PackagesFact, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]PackagesFact, 0, len(raw))
	for _, pf := range raw {
		clean, keep, err := sanitizePackagesFact(pf, true, nil, nil)
		if err != nil {
			return nil, err
		}
		if keep {
			out = append(out, clean)
		}
	}
	return out, nil
}
