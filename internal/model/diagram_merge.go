package model

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"github.com/fmind/go-claims/internal/sanitize"
)

type typeKey struct {
	namespace string
	name      string
}

type boundaryKey struct {
	kind string
	name string
}

type transitionKey struct {
	from     string
	trigger  string
	to       string
	rejected bool
	terminal bool
}

type stateBuilder struct {
	fact        StateFact
	declared    map[string]struct{}
	transitions map[transitionKey]*StateTransition
}

type groupBuilder struct {
	slug       string
	system     string
	boundaries map[boundaryKey]*BoundaryFact
	entities   map[typeKey]*EntityFact
	states     map[typeKey]*stateBuilder
	sequences  map[string]*SequenceFact
	packages   map[string]*PackagesFact
}

func newGroupBuilder(slug string) *groupBuilder {
	return &groupBuilder{
		slug:       slug,
		boundaries: make(map[boundaryKey]*BoundaryFact),
		entities:   make(map[typeKey]*EntityFact),
		states:     make(map[typeKey]*stateBuilder),
		sequences:  make(map[string]*SequenceFact),
		packages:   make(map[string]*PackagesFact),
	}
}

func makeEventProvenance(ev WireEvent, includeLines bool) Provenance {
	var src *SourceLocation
	if ev.Source != nil {
		line := 0
		if includeLines {
			line = ev.Source.Line
		}
		src = &SourceLocation{Path: ev.Source.Path, Line: line}
	}
	return Provenance{
		ClaimID:    ev.ClaimID,
		ModuleSlug: ev.ModuleSlug,
		Source:     src,
	}
}

func appendProvenance(list []Provenance, p Provenance) []Provenance {
	for i, existing := range list {
		if existing.ModuleSlug == p.ModuleSlug && existing.ClaimID == p.ClaimID {
			if existing.Source == nil && p.Source != nil {
				list[i].Source = p.Source
			}
			return list
		}
	}
	return append(list, p)
}

func sortProvenance(list []Provenance) {
	slices.SortFunc(list, func(a, b Provenance) int {
		if c := cmp.Compare(a.ModuleSlug, b.ModuleSlug); c != 0 {
			return c
		}
		return cmp.Compare(a.ClaimID, b.ClaimID)
	})
}

func compareDiagramEvents(a, b WireEvent) int {
	if c := cmp.Compare(a.ModuleSlug, b.ModuleSlug); c != 0 {
		return c
	}
	if c := cmp.Compare(a.ClaimID, b.ClaimID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.CaseID, b.CaseID); c != 0 {
		return c
	}
	if c := cmp.Compare(compactDeterministicJSON(a.Params), compactDeterministicJSON(b.Params)); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Qualname, b.Qualname); c != 0 {
		return c
	}
	aPath, bPath := "", ""
	aLine, bLine := 0, 0
	if a.Source != nil {
		aPath, aLine = a.Source.Path, a.Source.Line
	}
	if b.Source != nil {
		bPath, bLine = b.Source.Path, b.Source.Line
	}
	if c := cmp.Compare(aPath, bPath); c != 0 {
		return c
	}
	return cmp.Compare(aLine, bLine)
}

func buildDiagramsFromClean(events []WireEvent, implementedClaims map[[2]string]bool, opts BuildOptions) (*DiagramsReport, []DiagramSummary, error) {
	sortedEvents := slices.Clone(events)
	slices.SortFunc(sortedEvents, compareDiagramEvents)

	builders := make(map[string]*groupBuilder)
	getGroup := func(slug string) *groupBuilder {
		gb, ok := builders[slug]
		if !ok {
			gb = newGroupBuilder(slug)
			builders[slug] = gb
		}
		return gb
	}

	for _, ev := range sortedEvents {
		// Strictly exclude todo, skipped, and broken claims from proven diagrams.
		if ev.Semantics == nil || ev.Status != StatusImplemented {
			continue
		}
		if !implementedClaims[[2]string{ev.ModuleSlug, ev.ClaimID}] {
			continue
		}
		prov := makeEventProvenance(ev, opts.IncludeSourceLines)
		if err := ingestEventSemantics(ev.Semantics, prov, getGroup); err != nil {
			return nil, nil, err
		}
	}

	if len(builders) == 0 {
		return nil, nil, nil
	}

	slugs := slices.Sorted(maps.Keys(builders))
	groups := make([]DiagramGroup, 0, len(slugs))
	summaries := make([]DiagramSummary, 0, len(slugs))

	for _, slug := range slugs {
		dg, claimCount, err := finalizeDiagramGroup(builders[slug])
		if err != nil {
			return nil, nil, err
		}
		if len(dg.Kinds) == 0 {
			continue
		}
		groups = append(groups, dg)
		mdPath := ""
		if opts.Markdown {
			mdPath = "diagrams/" + dg.Slug + ".md"
		}
		summaries = append(summaries, DiagramSummary{
			Claims:   claimCount,
			Kinds:    dg.Kinds,
			Markdown: mdPath,
			Slug:     dg.Slug,
			Title:    dg.Title,
		})
	}
	if len(groups) == 0 {
		return nil, nil, nil
	}

	return &DiagramsReport{
		Groups:        groups,
		SchemaVersion: SchemaVersion,
	}, summaries, nil
}

func ingestEventSemantics(sem *EventSemantics, prov Provenance, getGroup func(string) *groupBuilder) error {
	for _, wb := range sem.Boundaries {
		bf := wb.Boundary
		bkey := boundaryKey{kind: bf.Kind, name: bf.Name}
		gb := getGroup(wb.Group)
		if wb.System != "" {
			if gb.system != "" && gb.system != wb.System {
				return fmt.Errorf("conflicting system name in group %q: %q vs %q", wb.Group, gb.system, wb.System)
			}
			gb.system = wb.System
		}
		if existing, ok := gb.boundaries[bkey]; ok {
			if err := mergeBoundaryFact(existing, bf, prov); err != nil {
				return err
			}
		} else {
			copyB := bf
			copyB.Capabilities = slices.Clone(bf.Capabilities)
			copyB.Rules = slices.Clone(bf.Rules)
			copyB.Provenance = []Provenance{prov}
			gb.boundaries[bkey] = &copyB
		}
	}
	for _, we := range sem.Entities {
		e := we.Entity
		gb := getGroup(we.Group)
		key := typeKey{namespace: e.Namespace, name: e.Name}
		if existing, ok := gb.entities[key]; ok {
			if err := mergeEntityFact(existing, e, prov); err != nil {
				return err
			}
		} else {
			copyE := e
			copyE.Attributes = slices.Clone(e.Attributes)
			rels, err := dedupSortEntityRelationships(e.Name, e.Relationships)
			if err != nil {
				return err
			}
			copyE.Relationships = rels
			copyE.Constraints = slices.Clone(e.Constraints)
			copyE.Provenance = []Provenance{prov}
			gb.entities[key] = &copyE
		}
	}
	for _, ws := range sem.States {
		sm := ws.State
		gb := getGroup(ws.Group)
		key := typeKey{namespace: sm.Namespace, name: sm.Name}
		sb, ok := gb.states[key]
		if !ok {
			sb = &stateBuilder{
				fact:        StateFact{Name: sm.Name, Namespace: sm.Namespace},
				declared:    make(map[string]struct{}),
				transitions: make(map[transitionKey]*StateTransition),
			}
			gb.states[key] = sb
		}
		for _, ds := range ws.DeclaredStates {
			sb.declared[ds] = struct{}{}
		}
		if len(sb.declared) > sanitize.MaxDeclaredStates {
			return fmt.Errorf("state %q exceeds %d declared states across claims", sm.Name, sanitize.MaxDeclaredStates)
		}
		sb.fact.Provenance = appendProvenance(sb.fact.Provenance, prov)
		maxTr := sanitize.MaxTransitionsPerCase * sanitize.MaxStatesPerCase
		for _, tr := range sm.Transitions {
			tkey := transitionKey{from: tr.From, trigger: tr.Trigger, to: tr.To, rejected: tr.Rejected, terminal: tr.Terminal}
			if existing, dup := sb.transitions[tkey]; dup {
				existing.Provenance = appendProvenance(existing.Provenance, prov)
			} else {
				if len(sb.transitions) >= maxTr {
					return fmt.Errorf("state %q exceeds %d transitions across claims", sm.Name, maxTr)
				}
				copyT := tr
				copyT.Provenance = []Provenance{prov}
				sb.transitions[tkey] = &copyT
			}
		}
	}
	for _, wseq := range sem.Sequences {
		seq := wseq.Sequence
		gb := getGroup(wseq.Group)
		if existing, ok := gb.sequences[seq.Title]; ok {
			if compactDeterministicJSON(existing.Messages) != compactDeterministicJSON(seq.Messages) || existing.OmittedMessages != seq.OmittedMessages {
				return fmt.Errorf("conflicting sequence %q in group %q (use distinct titles for distinct scenarios)", seq.Title, wseq.Group)
			}
			existing.Provenance = appendProvenance(existing.Provenance, prov)
		} else {
			copyS := seq
			copyS.Messages = slices.Clone(seq.Messages)
			copyS.Provenance = []Provenance{prov}
			gb.sequences[seq.Title] = &copyS
		}
	}
	for _, wp := range sem.Packages {
		pf := wp.Packages
		gb := getGroup(wp.Group)
		if existing, ok := gb.packages[pf.Title]; ok {
			if err := mergePackagesFact(existing, pf, prov); err != nil {
				return err
			}
		} else {
			copyP := pf
			copyP.Packages = slices.Clone(pf.Packages)
			copyP.DirectEdges = slices.Clone(pf.DirectEdges)
			copyP.ReducedEdges = nil
			copyP.AllowedEdges = slices.Clone(pf.AllowedEdges)
			copyP.ExternalDeps = slices.Clone(pf.ExternalDeps)
			copyP.LayerExceptions = slices.Clone(pf.LayerExceptions)
			copyP.Policies = slices.Clone(pf.Policies)
			copyP.IgnoredPackages = slices.Clone(pf.IgnoredPackages)
			copyP.SkippedDirs = slices.Clone(pf.SkippedDirs)
			copyP.NestedModules = slices.Clone(pf.NestedModules)
			copyP.Provenance = []Provenance{prov}
			gb.packages[pf.Title] = &copyP
		}
	}
	return nil
}

func finalizeStates(gb *groupBuilder, trackProv func([]Provenance)) ([]StateFact, error) {
	if len(gb.states) == 0 {
		return nil, nil
	}
	keys := slices.Collect(maps.Keys(gb.states))
	slices.SortFunc(keys, compareTypeKey)
	out := make([]StateFact, 0, len(keys))
	for _, k := range keys {
		sb := gb.states[k]
		trs := make([]StateTransition, 0, len(sb.transitions))
		terminalStates := make(map[string]bool)
		reached := make(map[string]bool)
		for _, tr := range sb.transitions {
			sortProvenance(tr.Provenance)
			trackProv(tr.Provenance)
			trs = append(trs, *tr)
			if tr.Terminal && !tr.Rejected {
				terminalStates[tr.From] = true
			}
			if !tr.Rejected {
				if tr.From != "[*]" {
					reached[tr.From] = true
				}
				if tr.To != "[*]" {
					reached[tr.To] = true
				}
			}
		}
		for _, tr := range trs {
			if !tr.Rejected && !tr.Terminal && terminalStates[tr.From] {
				return nil, fmt.Errorf("state %q has outgoing transition %s -> %s from terminal state %q", sb.fact.Name, tr.From, tr.To, tr.From)
			}
		}
		slices.SortFunc(trs, compareTransitions)
		var unreached []string
		for ds := range sb.declared {
			if !reached[ds] {
				unreached = append(unreached, ds)
			}
		}
		slices.Sort(unreached)
		sortProvenance(sb.fact.Provenance)
		trackProv(sb.fact.Provenance)
		out = append(out, StateFact{
			Name:            sb.fact.Name,
			Namespace:       sb.fact.Namespace,
			Provenance:      sb.fact.Provenance,
			Transitions:     trs,
			UnreachedStates: unreached,
		})
	}
	return out, nil
}

const defaultSystemName = "System"

func finalizeDiagramGroup(gb *groupBuilder) (DiagramGroup, int, error) {
	claimSet := make(map[[2]string]struct{})
	trackProv := func(list []Provenance) {
		for _, p := range list {
			claimSet[[2]string{p.ModuleSlug, p.ClaimID}] = struct{}{}
		}
	}

	var kinds []string

	var pkgs []PackagesFact
	if len(gb.packages) > 0 {
		kinds = append(kinds, KindPackages)
		titles := slices.Sorted(maps.Keys(gb.packages))
		pkgs = make([]PackagesFact, 0, len(titles))
		for _, title := range titles {
			pf := gb.packages[title]
			if err := sortPackagesFact(pf); err != nil {
				return DiagramGroup{}, 0, err
			}
			trackProv(pf.Provenance)
			pkgs = append(pkgs, *pf)
		}
	}

	var boundaries []BoundaryFact
	if len(gb.boundaries) > 0 {
		kinds = append(kinds, KindBoundaries)
		bkeys := slices.Collect(maps.Keys(gb.boundaries))
		slices.SortFunc(bkeys, func(a, b boundaryKey) int {
			if c := cmp.Compare(a.kind, b.kind); c != 0 {
				return c
			}
			return cmp.Compare(a.name, b.name)
		})
		boundaries = make([]BoundaryFact, 0, len(bkeys))
		for _, bk := range bkeys {
			bf := gb.boundaries[bk]
			sortRules(bf.Rules)
			sortProvenance(bf.Provenance)
			trackProv(bf.Provenance)
			boundaries = append(boundaries, *bf)
		}
	}

	var entities []EntityFact
	if len(gb.entities) > 0 {
		kinds = append(kinds, KindEntities)
		ekeys := slices.Collect(maps.Keys(gb.entities))
		slices.SortFunc(ekeys, compareTypeKey)
		entities = make([]EntityFact, 0, len(ekeys))
		for _, ek := range ekeys {
			e := gb.entities[ek]
			sortEntityConstraints(e.Constraints)
			sortProvenance(e.Provenance)
			trackProv(e.Provenance)
			entities = append(entities, *e)
		}
	}

	states, err := finalizeStates(gb, trackProv)
	if err != nil {
		return DiagramGroup{}, 0, err
	}
	if len(states) > 0 {
		kinds = append(kinds, KindStates)
	}

	var sequences []SequenceFact
	if len(gb.sequences) > 0 {
		kinds = append(kinds, KindSequences)
		titles := slices.Sorted(maps.Keys(gb.sequences))
		sequences = make([]SequenceFact, 0, len(titles))
		for _, title := range titles {
			seq := gb.sequences[title]
			sortProvenance(seq.Provenance)
			trackProv(seq.Provenance)
			sequences = append(sequences, *seq)
		}
	}

	var sysName string
	if len(boundaries) > 0 {
		sysName = gb.system
		if sysName == "" {
			sysName = defaultSystemName
		}
	}

	slices.Sort(kinds)
	return DiagramGroup{
		Boundaries: boundaries,
		Entities:   entities,
		Kinds:      kinds,
		Packages:   pkgs,
		Sequences:  sequences,
		Slug:       gb.slug,
		States:     states,
		System:     sysName,
		Title:      sanitize.TitleFromSlug(gb.slug),
	}, len(claimSet), nil
}
