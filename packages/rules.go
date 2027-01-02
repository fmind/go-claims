package packages

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
)

// Layer defines one named tier of Go packages for [Check] and [Analyze].
// Higher Level values may import lower Level values; upward imports fail closed unless
// explicitly granted via [Spec.LayerExceptions].
type Layer struct {
	// Level ranks the architectural tier (higher layers may depend on lower layers).
	Level int
	// Name labels the tier in rendered Markdown tables (optional).
	Name string
	// Packages lists exact module-relative package paths (use "." for the module root)
	// or "/..." subtree patterns (such as "internal/ops/...").
	Packages []string
}

// EdgeRule matches a directed import or dependency edge from one package (or "*" / segment-boundary
// subtree ending in "/...") to a target package or import path (also supporting "/..." subtree matching).
// On ForbidImports, ForbidDeps, and AllowExternal rules, Except excludes matching importing packages
// or subtrees from From.
type EdgeRule struct {
	// From matches the importing module-relative package path ("*", ".", "pkg", or "pkg/...").
	From string
	// Except excludes exact module-relative package paths or "pkg/..." subtrees from From
	// on ForbidImports, ForbidDeps, and AllowExternal rules.
	Except []string
	// To matches the target module-relative package or external/stdlib import path.
	To string
}

// Result holds the verified Go package dependency graph produced by [Analyze].
// Returned [EdgeRule] entries represent concrete resolved edges with empty Except slices.
type Result struct {
	Title           string
	Packages        []string
	DirectEdges     []EdgeRule
	ReducedEdges    []EdgeRule
	ExternalDeps    []EdgeRule
	Policies        []string
	IgnoredPackages []string
	SkippedDirs     []string
	NestedModules   []string
}

// Spec configures [Check] and [Analyze] package graph verification and Mermaid flowchart emission.
// At least one layer or policy rule is required so empty checks fail closed.
type Spec struct {
	// Group selects the diagram group slug under claims/diagrams/ (defaults to the active Module.Slug).
	Group string
	// Title sets the diagram heading (defaults to "Package Architecture").
	Title string
	// RootDir overrides the Go module or multi-module go.work root directory
	// (defaults to the enclosing go.mod root). When RootDir contains go.work, all in-repo
	// workspace modules are verified together in one unified package graph.
	RootDir string
	// Layers partitions module production packages into strictly ordered architectural tiers.
	Layers []Layer
	// AllowPeerImports permits direct imports between distinct packages in the same Layer.Level.
	AllowPeerImports bool
	// LayerExceptions grants targeted intra-module exceptions when Layers is set.
	// Cannot be used when Layers is empty.
	LayerExceptions []EdgeRule
	// AllowOnlyEdges acts as a complete intra-module import allowlist when Layers is empty.
	// Cannot be combined with Layers.
	AllowOnlyEdges []EdgeRule
	// ForbidImports rejects direct imports matching any rule (internal, stdlib, or external).
	ForbidImports []EdgeRule
	// ForbidDeps rejects direct or transitive dependencies matching any rule across active and build-tagged files.
	ForbidDeps []EdgeRule
	// ForbidExternal rejects direct and transitive third-party (domain-qualified) and nested-module
	// dependencies in matching packages: use "./..." or "*" for the whole module, or exact paths
	// and "/..." subtrees (such as ".", "cmd/tasks", "internal/core/...").
	// Whole-module ("./..." or "*") cannot be combined with AllowExternal.
	ForbidExternal []string
	// AllowExternal restricts third-party and nested-module imports to explicit From -> To rules.
	AllowExternal []EdgeRule
	// SkipDirs omits exact relative directory subtrees from scanning (importing them still fails closed unless ignored).
	SkipDirs []string
	// IgnorePackages omits exact module-relative packages from verification and diagram emission.
	IgnorePackages []string
}

func normRulePath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "*" || trimmed == "" {
		return trimmed
	}
	slashed := strings.ReplaceAll(trimmed, "\\", "/")
	if prefix, isSubtree := strings.CutSuffix(slashed, "/..."); isSubtree {
		cleaned := path.Clean(prefix)
		if cleaned == "" || cleaned == "." {
			return "./..."
		}
		return cleaned + "/..."
	}
	return path.Clean(slashed)
}

func isWholeModulePattern(norm string) bool {
	return norm == "*" || norm == "./..."
}

func isASCIIAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// isExternalImportPath reports whether raw begins with a valid domain-style first path segment
// (requiring a dot between valid non-empty domain labels and rejecting ".", "..", and whitespace).
func isExternalImportPath(raw string) bool {
	first, _, _ := strings.Cut(raw, "/")
	if first == "" || first == "." || first == ".." || !strings.Contains(first, ".") {
		return false
	}
	if strings.HasPrefix(first, ".") || strings.HasSuffix(first, ".") || strings.Contains(first, "..") {
		return false
	}
	labels := strings.Split(first, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if label == "" {
			return false
		}
		hasAlnum := false
		for i := range len(label) {
			ch := label[i]
			if isASCIIAlnum(ch) {
				hasAlnum = true
				continue
			}
			if ch != '-' && ch != '_' {
				return false
			}
		}
		if !hasAlnum {
			return false
		}
	}
	return true
}

func validateRuleEndpoint(caller, kind, field, raw string, allowBareStar bool) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fmt.Errorf("%s: %s rule requires non-empty %s", caller, kind, field)
	}
	if trimmed == "*" {
		if !allowBareStar {
			return fmt.Errorf("%s: %s %s %q must be an exact path or end in '/...' (no wildcards)", caller, kind, field, raw)
		}
		return nil
	}
	if trimmed == "**" || trimmed == "..." || strings.Contains(trimmed, "*") {
		return fmt.Errorf("%s: %s %s %q must be an exact path or end in '/...' (no wildcards)", caller, kind, field, raw)
	}
	slashed := strings.ReplaceAll(trimmed, "\\", "/")
	if prefix, isSubtree := strings.CutSuffix(slashed, "/..."); isSubtree {
		if strings.TrimSpace(prefix) == "" {
			return fmt.Errorf("%s: %s %s %q requires a prefix before '/...'", caller, kind, field, raw)
		}
	}
	return nil
}

func validateRuleExcept(caller, kind, from, rawFrom string, except []string) error {
	if !isWholeModulePattern(from) && !strings.HasSuffix(from, "/...") {
		return fmt.Errorf("%s: %s Except requires wildcard or '/...' From pattern, got %q", caller, kind, rawFrom)
	}
	for _, rawEx := range except {
		if err := validateRuleEndpoint(caller, kind, "Except", rawEx, false); err != nil {
			return err
		}
		normEx := normRulePath(rawEx)
		if isWholeModulePattern(normEx) {
			return fmt.Errorf("%s: %s Except %q cannot exclude the entire module", caller, kind, rawEx)
		}
		if normEx == "" || normEx == ".." || strings.HasPrefix(normEx, "../") || strings.HasPrefix(normEx, "/") {
			return fmt.Errorf("%s: invalid %s Except path %q", caller, kind, rawEx)
		}
		if normEx == from || matchesPathPattern(normEx, from) {
			return fmt.Errorf("%s: %s Except %q cannot equal or cover From %q", caller, kind, rawEx, rawFrom)
		}
		exBase := strings.TrimSuffix(normEx, "/...")
		if !matchesPathPattern(from, exBase) {
			return fmt.Errorf("%s: %s Except %q is not within From %q", caller, kind, rawEx, rawFrom)
		}
	}
	return nil
}

func validateEdgeRules(caller, kind string, rules []EdgeRule, forbidWildcardAll, allowExcept bool) error {
	for _, r := range rules {
		if err := validateRuleEndpoint(caller, kind, "From", r.From, true); err != nil {
			return err
		}
		if err := validateRuleEndpoint(caller, kind, "To", r.To, !forbidWildcardAll); err != nil {
			return err
		}
		from := normRulePath(r.From)
		to := normRulePath(r.To)
		if forbidWildcardAll && isWholeModulePattern(from) && isWholeModulePattern(to) {
			return fmt.Errorf("%s: %s rule cannot use wildcard From=%q To=%q", caller, kind, r.From, r.To)
		}
		if len(r.Except) > 0 {
			if !allowExcept {
				return fmt.Errorf("%s: %s does not support Except", caller, kind)
			}
			if err := validateRuleExcept(caller, kind, from, r.From, r.Except); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateAllowExternalRules(caller string, rules []EdgeRule) error {
	for _, r := range rules {
		if err := validateRuleEndpoint(caller, "AllowExternal", "From", r.From, true); err != nil {
			return err
		}
		if err := validateRuleEndpoint(caller, "AllowExternal", "To", r.To, false); err != nil {
			return err
		}
		from := normRulePath(r.From)
		if len(r.Except) > 0 {
			if err := validateRuleExcept(caller, "AllowExternal", from, r.From, r.Except); err != nil {
				return err
			}
		}
		normTo := normRulePath(r.To)
		if isWholeModulePattern(normTo) {
			return fmt.Errorf("%s: AllowExternal To %q cannot match all external imports", caller, r.To)
		}
		base := strings.TrimSuffix(normTo, "/...")
		if !isExternalImportPath(base) {
			return fmt.Errorf("%s: AllowExternal To %q must be an external import path (domain in first path segment)", caller, r.To)
		}
	}
	return nil
}

func validateExactPackagePath(kind, raw string, allowRoot bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%s contains blank package path", kind)
	}
	if strings.Contains(trimmed, "*") || strings.HasSuffix(strings.ReplaceAll(trimmed, "\\", "/"), "/...") || trimmed == "..." {
		return "", fmt.Errorf("%s path %q must be an exact package path (no wildcards)", kind, raw)
	}
	clean := normRulePath(trimmed)
	if clean == "" || clean == ".." || strings.HasPrefix(clean, "../") || (!allowRoot && clean == ".") {
		return "", fmt.Errorf("invalid %s path %q", kind, raw)
	}
	return clean, nil
}

func validateLayerPackagePattern(raw string) (norm string, isSubtree bool, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false, errors.New("layers contains blank package path")
	}
	if strings.Contains(trimmed, "*") || trimmed == "..." {
		return "", false, fmt.Errorf("layers path %q must be an exact package path or '<dir>/...'", raw)
	}
	norm = normRulePath(trimmed)
	if norm == "./..." {
		return "", false, fmt.Errorf("layers path %q cannot match the entire module", raw)
	}
	if norm == "" || norm == ".." || strings.HasPrefix(norm, "../") {
		return "", false, fmt.Errorf("invalid Layers path %q", raw)
	}
	if prefix, ok := strings.CutSuffix(norm, "/..."); ok {
		if prefix == "" || prefix == "." || prefix == ".." || strings.HasPrefix(prefix, "../") {
			return "", false, fmt.Errorf("invalid Layers subtree pattern %q", raw)
		}
		return norm, true, nil
	}
	return norm, false, nil
}

func validateForbidExternalRules(caller string, rules []string) (forbidAll bool, scoped []string, err error) {
	seen := make(map[string]bool, len(rules))
	for _, raw := range rules {
		if err := validateRuleEndpoint(caller, "ForbidExternal", "package", raw, true); err != nil {
			return false, nil, err
		}
		norm := normRulePath(raw)
		if isWholeModulePattern(norm) {
			forbidAll = true
			continue
		}
		if norm == "" || norm == ".." || strings.HasPrefix(norm, "../") {
			return false, nil, fmt.Errorf("%s: invalid ForbidExternal path %q", caller, raw)
		}
		if !seen[norm] {
			seen[norm] = true
			scoped = append(scoped, norm)
		}
	}
	return forbidAll, scoped, nil
}

func matchesAnyPathPattern(patterns []string, target string) bool {
	for _, raw := range patterns {
		if matchesPathPattern(normRulePath(raw), target) {
			return true
		}
	}
	return false
}

func matchesPathPattern(pattern, target string) bool {
	if isWholeModulePattern(pattern) {
		return true
	}
	if prefix, isSubtree := strings.CutSuffix(pattern, "/..."); isSubtree {
		return target == prefix || strings.HasPrefix(target, prefix+"/")
	}
	return pattern == target
}

func matchesRuleSource(r EdgeRule, src string) bool {
	if !matchesPathPattern(normRulePath(r.From), src) {
		return false
	}
	for _, rawEx := range r.Except {
		if matchesPathPattern(normRulePath(rawEx), src) {
			return false
		}
	}
	return true
}

func matchesEdgeRule(rules []EdgeRule, src, target string) bool {
	for _, r := range rules {
		if !matchesRuleSource(r, src) {
			continue
		}
		rawTo := strings.TrimSpace(r.To)
		normTo := normRulePath(rawTo)
		if matchesPathPattern(rawTo, target) || matchesPathPattern(normTo, target) {
			return true
		}
	}
	return false
}

func matchesExternalRule(rules []EdgeRule, src, imp string) bool {
	for _, r := range rules {
		if !matchesRuleSource(r, src) {
			continue
		}
		to := normRulePath(r.To)
		if isWholeModulePattern(to) {
			continue
		}
		if prefix, isSubtree := strings.CutSuffix(to, "/..."); isSubtree {
			if imp == prefix || strings.HasPrefix(imp, prefix+"/") {
				return true
			}
			continue
		}
		if to == imp {
			return true
		}
	}
	return false
}

func formatRuleFrom(r EdgeRule) string {
	from := normRulePath(r.From)
	if len(r.Except) == 0 {
		return from
	}
	ex := make([]string, 0, len(r.Except))
	for _, raw := range r.Except {
		if n := normRulePath(raw); n != "" {
			ex = append(ex, n)
		}
	}
	slices.Sort(ex)
	ex = slices.Compact(ex)
	if len(ex) == 0 {
		return from
	}
	return fmt.Sprintf("%s (except %s)", from, strings.Join(ex, ", "))
}

func buildVerifiedPolicies(spec Spec, forbidAllExternal bool, scopedForbidExt []string, layerExceptionCount int) []string {
	var policies []string
	if len(spec.Layers) > 0 {
		switch {
		case spec.AllowPeerImports:
			policies = append(policies, "layered tiers (peer imports allowed)")
		case layerExceptionCount > 0:
			policies = append(policies, fmt.Sprintf("layered tiers with %d edge exception(s)", layerExceptionCount))
		default:
			policies = append(policies, "strict acyclic layers")
		}
	}
	if len(spec.AllowOnlyEdges) > 0 {
		policies = append(policies, "explicit package import allowlist")
	}
	if forbidAllExternal {
		policies = append(policies, "zero external dependencies")
	} else {
		if len(spec.AllowExternal) > 0 {
			policies = append(policies, "scoped external dependencies")
		}
		for _, p := range scopedForbidExt {
			policies = append(policies, "forbid external in "+p)
		}
	}
	for _, r := range spec.ForbidImports {
		from := formatRuleFrom(r)
		to := strings.TrimSpace(r.To)
		if from != "" && to != "" {
			policies = append(policies, fmt.Sprintf("forbid %s -> %s", from, to))
		}
	}
	for _, r := range spec.ForbidDeps {
		from := formatRuleFrom(r)
		to := strings.TrimSpace(r.To)
		if from != "" && to != "" {
			policies = append(policies, fmt.Sprintf("forbid deps %s -> %s", from, to))
		}
	}
	slices.Sort(policies)
	return slices.Compact(policies)
}
