package model

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/fmind/go-claims/internal/sanitize"
)

func sanitizeDiagramText(raw string, scrubber *sanitize.PathScrubber, maxLen int, secrets map[string]struct{}) string {
	// Strip unsafe Unicode before HTML comments so split comment openers cannot bypass stripping.
	cleaned := sanitize.StripUnsafeUnicode(raw, false)
	cleaned = sanitize.StripHTMLComments(cleaned)
	return sanitize.SanitizeSingleLine(cleaned, scrubber, maxLen, secrets)
}

func isValidBoundaryKind(kind string) bool {
	switch kind {
	case BoundaryKindInbound, BoundaryKindOutbound, BoundaryKindStore:
		return true
	default:
		return false
	}
}

func isValidDiagramKind(kind string) bool {
	switch kind {
	case KindBoundaries, KindEntities, KindPackages, KindRequirements, KindSequences, KindStates:
		return true
	default:
		return false
	}
}

// SanitizeEventSemantics validates, bounds (fail-closed), strips HTML comments and unsafe Unicode,
// and scrubs paths and secrets from semantic wire facts before emission or report aggregation.
func SanitizeEventSemantics(sem *EventSemantics, modSlug string, scrubber *sanitize.PathScrubber, secrets map[string]struct{}) (*EventSemantics, error) {
	if sem == nil {
		return nil, nil //nolint:nilnil // nil represents absent optional semantics
	}
	boundaries, err := sanitizeWireBoundaries(sem.Boundaries, modSlug, scrubber, secrets)
	if err != nil {
		return nil, err
	}
	entities, err := sanitizeWireEntities(sem.Entities, modSlug, scrubber, secrets)
	if err != nil {
		return nil, err
	}
	states, err := sanitizeWireStates(sem.States, modSlug, scrubber, secrets)
	if err != nil {
		return nil, err
	}
	sequences, err := sanitizeWireSequences(sem.Sequences, modSlug, scrubber, secrets)
	if err != nil {
		return nil, err
	}
	pkgs, err := sanitizeWirePackages(sem.Packages, modSlug, scrubber, secrets)
	if err != nil {
		return nil, err
	}
	if len(boundaries) == 0 && len(entities) == 0 && len(states) == 0 && len(sequences) == 0 && len(pkgs) == 0 {
		return nil, nil //nolint:nilnil // empty semantics omitted
	}
	return &EventSemantics{
		Boundaries: boundaries,
		Entities:   entities,
		Packages:   pkgs,
		Sequences:  sequences,
		States:     states,
	}, nil
}

// ValidateAndSanitizeDiagramsReport validates a decoded claims/json/diagrams.json report against
// Schema v4 invariants and re-sanitizes all strings.
func ValidateAndSanitizeDiagramsReport(diag DiagramsReport) (DiagramsReport, error) {
	if diag.SchemaVersion != SchemaVersion {
		return DiagramsReport{}, fmt.Errorf("diagrams.json has schema_version %d, want %d", diag.SchemaVersion, SchemaVersion)
	}
	if len(diag.Groups) == 0 {
		return DiagramsReport{}, errors.New("diagrams.json requires at least one diagram group")
	}

	seenGroups := make(map[string]struct{}, len(diag.Groups))
	groups := make([]DiagramGroup, 0, len(diag.Groups))
	for _, g := range diag.Groups {
		dg, err := sanitizeReportDiagramGroup(g, seenGroups)
		if err != nil {
			return DiagramsReport{}, err
		}
		groups = append(groups, dg)
	}

	return DiagramsReport{
		Groups:        groups,
		SchemaVersion: SchemaVersion,
	}, nil
}

func sanitizeReportDiagramGroup(g DiagramGroup, seenGroups map[string]struct{}) (DiagramGroup, error) {
	if len(g.Slug) > sanitize.MaxDiagramGroupLen || !sanitize.ValidSlugRe.MatchString(g.Slug) || sanitize.IsReservedSlug(g.Slug) {
		return DiagramGroup{}, fmt.Errorf("invalid diagram group slug %q in diagrams.json", g.Slug)
	}
	if _, dup := seenGroups[g.Slug]; dup {
		return DiagramGroup{}, fmt.Errorf("duplicate diagram group slug %q in diagrams.json", g.Slug)
	}
	seenGroups[g.Slug] = struct{}{}

	title := sanitizeDiagramText(g.Title, nil, sanitize.MaxStringLen, nil)
	if title == "" {
		return DiagramGroup{}, fmt.Errorf("diagram group %q missing title in diagrams.json", g.Slug)
	}
	if len(g.Kinds) == 0 {
		return DiagramGroup{}, fmt.Errorf("diagram group %q missing kinds in diagrams.json", g.Slug)
	}
	kindSet := make(map[string]struct{}, len(g.Kinds))
	for _, k := range g.Kinds {
		if !isValidDiagramKind(k) {
			return DiagramGroup{}, fmt.Errorf("invalid diagram kind %q in group %q", k, g.Slug)
		}
		if _, dup := kindSet[k]; dup {
			return DiagramGroup{}, fmt.Errorf("duplicate diagram kind %q in group %q", k, g.Slug)
		}
		kindSet[k] = struct{}{}
	}

	boundaries, err := sanitizeReportBoundaries(g.Boundaries)
	if err != nil {
		return DiagramGroup{}, fmt.Errorf("diagrams.json group %q: %w", g.Slug, err)
	}
	entities, err := sanitizeReportEntities(g.Entities)
	if err != nil {
		return DiagramGroup{}, fmt.Errorf("diagrams.json group %q: %w", g.Slug, err)
	}
	states, err := sanitizeReportStates(g.States)
	if err != nil {
		return DiagramGroup{}, fmt.Errorf("diagrams.json group %q: %w", g.Slug, err)
	}
	sequences, err := sanitizeReportSequences(g.Sequences)
	if err != nil {
		return DiagramGroup{}, fmt.Errorf("diagrams.json group %q: %w", g.Slug, err)
	}
	pkgs, err := sanitizeReportPackages(g.Packages)
	if err != nil {
		return DiagramGroup{}, fmt.Errorf("diagrams.json group %q: %w", g.Slug, err)
	}
	if g.Requirements != nil && g.Slug != RequirementsGroupSlug {
		return DiagramGroup{}, fmt.Errorf("diagrams.json group %q cannot contain requirements (reserved for group %q)", g.Slug, RequirementsGroupSlug)
	}
	reqs, err := sanitizeReportRequirements(g.Requirements)
	if err != nil {
		return DiagramGroup{}, fmt.Errorf("diagrams.json group %q: %w", g.Slug, err)
	}

	var expectedKinds []string
	if len(boundaries) > 0 {
		expectedKinds = append(expectedKinds, KindBoundaries)
	}
	if len(entities) > 0 {
		expectedKinds = append(expectedKinds, KindEntities)
	}
	if len(pkgs) > 0 {
		expectedKinds = append(expectedKinds, KindPackages)
	}
	if reqs != nil {
		expectedKinds = append(expectedKinds, KindRequirements)
	}
	if len(sequences) > 0 {
		expectedKinds = append(expectedKinds, KindSequences)
	}
	if len(states) > 0 {
		expectedKinds = append(expectedKinds, KindStates)
	}
	slices.Sort(expectedKinds)
	gotKinds := slices.Sorted(maps.Keys(kindSet))
	if !slices.Equal(expectedKinds, gotKinds) {
		return DiagramGroup{}, fmt.Errorf("diagrams.json group %q kinds %v do not match populated sections %v", g.Slug, gotKinds, expectedKinds)
	}

	sysName := sanitizeDiagramText(g.System, nil, sanitize.MaxKeyLen, nil)
	if g.System != "" && sysName == "" {
		return DiagramGroup{}, fmt.Errorf("diagrams.json group %q has invalid system name", g.Slug)
	}
	if len(boundaries) == 0 && sysName != "" {
		return DiagramGroup{}, fmt.Errorf("diagrams.json group %q sets system without boundaries", g.Slug)
	}

	return DiagramGroup{
		Boundaries:   boundaries,
		Entities:     entities,
		Kinds:        gotKinds,
		Packages:     pkgs,
		Requirements: reqs,
		Sequences:    sequences,
		Slug:         g.Slug,
		States:       states,
		System:       sysName,
		Title:        title,
	}, nil
}

func sanitizeProvenanceSlice(raw []Provenance) ([]Provenance, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]Provenance, 0, len(raw))
	for _, p := range raw {
		if !sanitize.ValidIDRe.MatchString(p.ClaimID) {
			return nil, fmt.Errorf("invalid provenance claim_id %q", p.ClaimID)
		}
		if !sanitize.ValidSlugRe.MatchString(p.ModuleSlug) || sanitize.IsReservedSlug(p.ModuleSlug) {
			return nil, fmt.Errorf("invalid provenance module_slug %q", p.ModuleSlug)
		}
		var src *SourceLocation
		if p.Source != nil {
			validated, err := validateSourceLocation(*p.Source)
			if err != nil {
				return nil, fmt.Errorf("invalid provenance source: %w", err)
			}
			src = &validated
		}
		out = append(out, Provenance{
			ClaimID:    p.ClaimID,
			ModuleSlug: p.ModuleSlug,
			Source:     src,
		})
	}
	return out, nil
}

func ruleIdentityKey(r VerifiedRule) string {
	return r.Kind + "\x00" + r.Label
}

func constraintIdentityKey(c EntityConstraintFact) string {
	return c.Kind + "\x00" + c.Key + "\x00" + compactDeterministicJSON(c.Fields) + "\x00" + c.Label
}

func sanitizeRules(raw []VerifiedRule, scrubber *sanitize.PathScrubber, secrets map[string]struct{}) ([]VerifiedRule, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > sanitize.MaxRulesPerItem {
		return nil, fmt.Errorf("verified rules count %d exceeds limit %d", len(raw), sanitize.MaxRulesPerItem)
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]VerifiedRule, 0, len(raw))
	for _, r := range raw {
		if r.Kind != RuleKindAccept && r.Kind != RuleKindReject {
			return nil, fmt.Errorf("invalid rule kind %q", r.Kind)
		}
		label := sanitizeDiagramText(r.Label, scrubber, sanitize.MaxStringLen, secrets)
		if label == "" {
			return nil, errors.New("verified rule label is required")
		}
		clean := VerifiedRule{Kind: r.Kind, Label: label}
		rk := ruleIdentityKey(clean)
		if _, dup := seen[rk]; dup {
			continue
		}
		seen[rk] = struct{}{}
		out = append(out, clean)
	}
	if len(out) == 0 {
		return nil, nil
	}
	sortRules(out)
	return out, nil
}

func sanitizeEntityConstraints(raw []EntityConstraintFact, scrubber *sanitize.PathScrubber, secrets map[string]struct{}) ([]EntityConstraintFact, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > sanitize.MaxRulesPerItem {
		return nil, fmt.Errorf("entity constraints count %d exceeds limit %d", len(raw), sanitize.MaxRulesPerItem)
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]EntityConstraintFact, 0, len(raw))
	for _, c := range raw {
		if c.Kind != RuleKindAccept && c.Kind != RuleKindReject {
			return nil, fmt.Errorf("invalid constraint kind %q", c.Kind)
		}
		label := sanitizeDiagramText(c.Label, scrubber, sanitize.MaxStringLen, secrets)
		if label == "" {
			return nil, errors.New("entity constraint label is required")
		}
		if c.Key != "" {
			if c.Key != KeyPK && c.Key != KeyUK && c.Key != KeyFK {
				return nil, fmt.Errorf("invalid constraint key %q", c.Key)
			}
			if c.Kind != RuleKindReject {
				return nil, fmt.Errorf("constraint key %q requires a reject rule", c.Key)
			}
		}
		var cleanFields []string
		if len(c.Fields) > 0 {
			fset := make(map[string]struct{}, len(c.Fields))
			for _, f := range c.Fields {
				if cf := sanitizeDiagramText(f, scrubber, sanitize.MaxKeyLen, secrets); cf != "" {
					fset[cf] = struct{}{}
				}
			}
			if len(fset) > 0 {
				cleanFields = slices.Sorted(maps.Keys(fset))
			}
		}
		if c.Key != "" && len(cleanFields) == 0 {
			return nil, fmt.Errorf("constraint key %q requires at least one bound field", c.Key)
		}
		clean := EntityConstraintFact{
			Fields: cleanFields,
			Key:    c.Key,
			Kind:   c.Kind,
			Label:  label,
		}
		ck := constraintIdentityKey(clean)
		if _, dup := seen[ck]; dup {
			continue
		}
		seen[ck] = struct{}{}
		out = append(out, clean)
	}
	if len(out) == 0 {
		return nil, nil
	}
	sortEntityConstraints(out)
	return out, nil
}

func sortRules(rules []VerifiedRule) {
	slices.SortFunc(rules, func(a, b VerifiedRule) int {
		if c := cmp.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		return cmp.Compare(a.Label, b.Label)
	})
}

func sortEntityConstraints(constraints []EntityConstraintFact) {
	slices.SortFunc(constraints, func(a, b EntityConstraintFact) int {
		if c := cmp.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Key, b.Key); c != 0 {
			return c
		}
		if c := cmp.Compare(compactDeterministicJSON(a.Fields), compactDeterministicJSON(b.Fields)); c != 0 {
			return c
		}
		return cmp.Compare(a.Label, b.Label)
	})
}

func mergeRules(dst, src []VerifiedRule) ([]VerifiedRule, error) {
	if len(dst) == 0 && len(src) == 0 {
		return nil, nil
	}
	seen := make(map[string]VerifiedRule, len(dst)+len(src))
	for _, r := range dst {
		seen[ruleIdentityKey(r)] = r
	}
	for _, r := range src {
		seen[ruleIdentityKey(r)] = r
	}
	if len(seen) > sanitize.MaxRulesPerItem {
		return nil, fmt.Errorf("merged rules count %d exceeds limit %d", len(seen), sanitize.MaxRulesPerItem)
	}
	out := slices.Collect(maps.Values(seen))
	sortRules(out)
	return out, nil
}

func mergeEntityConstraints(dst, src []EntityConstraintFact) ([]EntityConstraintFact, error) {
	if len(dst) == 0 && len(src) == 0 {
		return nil, nil
	}
	seen := make(map[string]EntityConstraintFact, len(dst)+len(src))
	for _, c := range dst {
		seen[constraintIdentityKey(c)] = c
	}
	for _, c := range src {
		seen[constraintIdentityKey(c)] = c
	}
	if len(seen) > sanitize.MaxRulesPerItem {
		return nil, fmt.Errorf("merged constraints count %d exceeds limit %d", len(seen), sanitize.MaxRulesPerItem)
	}
	out := slices.Collect(maps.Values(seen))
	sortEntityConstraints(out)
	return out, nil
}

func sanitizeUniqueStrings(raw []string, scrubber *sanitize.PathScrubber, maxLen int, secrets map[string]struct{}) []string {
	if len(raw) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(raw))
	for _, s := range raw {
		if clean := sanitizeDiagramText(s, scrubber, maxLen, secrets); clean != "" {
			set[clean] = struct{}{}
		}
	}
	if len(set) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(set))
}
