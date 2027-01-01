// Package sanitize provides eager secret redaction, path scrubbing, Unicode stripping, and value normalization.
package sanitize

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	TruncationMarker        = "... [truncated]"
	MaxStringLen            = 400
	MaxRawCaptureLen        = 4096
	MaxSummaryLen           = 4000
	MaxStepsPerCase         = 100
	MaxStepDepth            = 8
	MaxRecordsPerCase       = 50
	MaxTagsPerEvent         = 64
	MaxKeyLen               = 128
	MaxEntitiesPerCase      = 32
	MaxEntityAttributes     = 64
	MaxEntityRelationships  = 64
	MaxRulesPerItem         = 32
	MaxTransitionsPerCase   = 64
	MaxStatesPerCase        = 16
	MaxDeclaredStates       = 64
	MaxBoundariesPerCase    = 32
	MaxBoundaryCapabilities = 64
	MaxSequencesPerCase     = 16
	MaxMessagesPerSequence  = 64
	MaxPackagesPerCase      = 8
	MaxLayerPackages        = 128
	MaxPackageEdges         = 512
	MaxPackagePolicies      = 64
	MaxExternalDeps         = 128
	MaxPackageExceptions    = 64
	MaxRequiresPerClaim     = 32
	MaxRequirementNodes     = 256
	MaxRequirementEdges     = 512
	MaxDiagramGroupLen      = 64
	MaxGeneratedBaseLen     = 180
)

var (
	ValidIDRe   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	ValidSlugRe = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

	reservedSlugs = map[string]struct{}{
		"context":  {},
		"diagrams": {},
		"index":    {},
		"readme":   {},
	}

	mermaidReservedIDs = map[string]struct{}{
		"accdescr":    {},
		"acctitle":    {},
		"activate":    {},
		"actor":       {},
		"alt":         {},
		"and":         {},
		"as":          {},
		"autonumber":  {},
		"box":         {},
		"break":       {},
		"call":        {},
		"callback":    {},
		"class":       {},
		"classdef":    {},
		"click":       {},
		"create":      {},
		"critical":    {},
		"cssclass":    {},
		"deactivate":  {},
		"default":     {},
		"destroy":     {},
		"direction":   {},
		"else":        {},
		"end":         {},
		"flowchart":   {},
		"graph":       {},
		"href":        {},
		"left":        {},
		"link":        {},
		"links":       {},
		"linkstyle":   {},
		"loop":        {},
		"namespace":   {},
		"note":        {},
		"o":           {},
		"of":          {},
		"opt":         {},
		"option":      {},
		"over":        {},
		"par":         {},
		"participant": {},
		"rect":        {},
		"right":       {},
		"state":       {},
		"style":       {},
		"subgraph":    {},
		"title":       {},
		"x":           {},
	}

	ansiRe          = regexp.MustCompile(`\x1b(?:\[[0-?]*[\x20-\x2f]*[\x40-\x7e]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[\x40-\x5a\\-_])`)
	camelBoundaryRe = regexp.MustCompile(`([a-z0-9])([A-Z])|([A-Z]+)([A-Z][a-z])`)
	nonAlnumRe      = regexp.MustCompile(`[^A-Za-z0-9]+`)
	multiSpaceRe    = regexp.MustCompile(`[ ]{2,}`)
	multiDashRe     = regexp.MustCompile(`-{2,}`)
	multiNewlineRe  = regexp.MustCompile(`\n{3,}`)
)

// HasUnsafeUnicode reports whether text contains ANSI escapes or Unicode Cc, Cf, Cs, Zl, or Zp runes.
func HasUnsafeUnicode(text string) bool {
	if strings.ContainsRune(text, '\x1b') {
		return true
	}
	for _, r := range text {
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Cs, r) ||
			unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return true
		}
	}
	return false
}

// StripUnsafeUnicode strips ANSI escapes and hostile control/format/surrogate/separator characters.
func StripUnsafeUnicode(text string, multiline bool) string {
	res := stripUnsafe(text, multiline, true)
	if !multiline {
		res = strings.TrimSpace(multiSpaceRe.ReplaceAllString(res, " "))
	}
	return res
}

// StripCodeSpanUnsafe strips ANSI escapes, newlines, and hostile Unicode while preserving spaces.
func StripCodeSpanUnsafe(text string) string {
	return stripUnsafe(text, false, false)
}

func stripUnsafe(text string, multiline, expandTab bool) string {
	cleaned := ansiRe.ReplaceAllString(text, "")
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")

	var out strings.Builder
	out.Grow(len(cleaned))
	for _, r := range cleaned {
		writeSafeRune(&out, r, multiline, expandTab)
	}
	return out.String()
}

func writeSafeRune(out *strings.Builder, r rune, multiline, expandTab bool) {
	if unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Cs, r) {
		return
	}
	if unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
		if multiline {
			out.WriteByte('\n')
		} else {
			out.WriteByte(' ')
		}
		return
	}
	if unicode.Is(unicode.Cc, r) {
		writeSafeControlRune(out, r, multiline, expandTab)
		return
	}
	out.WriteRune(r)
}

func writeSafeControlRune(out *strings.Builder, r rune, multiline, expandTab bool) {
	switch r {
	case '\n':
		if multiline {
			out.WriteByte('\n')
		} else {
			out.WriteByte(' ')
		}
	case '\t':
		if multiline && expandTab {
			out.WriteString("    ")
		} else {
			out.WriteByte(' ')
		}
	}
}

// StripHTMLComments removes HTML comments (including nested wrappers) in linear time and neutralizes residual openers.
func StripHTMLComments(text string) string {
	if !strings.Contains(text, "<!--") {
		return text
	}
	out := make([]byte, 0, len(text))
	var opens []int
	for i := range len(text) {
		out = append(out, text[i])
		n := len(out)
		if len(opens) > 0 && n >= 3 && out[n-3] == '-' && out[n-2] == '-' && out[n-1] == '>' {
			top := opens[len(opens)-1]
			if n-top >= 7 {
				opens = opens[:len(opens)-1]
				out = out[:top]
				continue
			}
		}
		if n >= 4 && out[n-4] == '<' && out[n-3] == '!' && out[n-2] == '-' && out[n-1] == '-' {
			opens = append(opens, n-4)
		}
	}
	if len(opens) > 0 {
		out = out[:opens[0]]
	}
	return strings.ReplaceAll(string(out), "<!--", "&lt;!--")
}

// ClipUTF8 returns the longest prefix of s whose byte length does not exceed maxBytes without splitting a UTF-8 rune.
func ClipUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// TruncateText deterministically bounds string length with an explicit marker on a UTF-8 rune boundary.
func TruncateText(text string, maxLen int) string {
	if maxLen <= 0 || len(text) <= maxLen {
		return text
	}
	keep := max(0, maxLen-len(TruncationMarker))
	return strings.TrimRightFunc(ClipUTF8(text, keep), unicode.IsSpace) + TruncationMarker
}

func addDSNScrubbedVariant(candidate string, scrubber *PathScrubber, augmented map[string]struct{}) {
	dsnScrubbed := ScrubDSNCredentials(candidate)
	if dsnScrubbed == candidate {
		return
	}
	if _, rest, ok := strings.Cut(dsnScrubbed, "://"); ok {
		rest = strings.TrimPrefix(rest, RedactedPlaceholder+"@")
		if rest != "" {
			augmented[dsnScrubbed] = struct{}{}
			if pathScrubbed := scrubber.Scrub(dsnScrubbed); pathScrubbed != dsnScrubbed && len(pathScrubbed) >= MinTransientSecretLen {
				if _, isBare := barePathPlaceholders[pathScrubbed]; !isBare {
					augmented[pathScrubbed] = struct{}{}
				}
			}
		}
	}
}

func augmentSecrets(secrets map[string]struct{}, scrubber *PathScrubber) map[string]struct{} {
	if len(secrets) == 0 {
		return nil
	}
	augmented := make(map[string]struct{}, len(secrets))
	for s := range secrets {
		augmented[s] = struct{}{}
		addDSNScrubbedVariant(s, scrubber, augmented)
		scrubbed := scrubber.Scrub(s)
		if scrubbed != s && len(scrubbed) >= MinTransientSecretLen {
			if _, isBare := barePathPlaceholders[scrubbed]; !isBare {
				augmented[scrubbed] = struct{}{}
				addDSNScrubbedVariant(scrubbed, scrubber, augmented)
			}
		}
	}
	return augmented
}

// ScrubTextMultiline scrubs configured paths, embedded DSN credentials, and harvested secrets while preserving newlines.
func ScrubTextMultiline(text string, scrubber *PathScrubber, secrets map[string]struct{}) string {
	return redactTextMultiline(text, scrubber, secrets, true)
}

// ScrubTextMultilineComplete scrubs paths, DSN credentials, and complete secret matches without truncated-prefix guessing.
func ScrubTextMultilineComplete(text string, scrubber *PathScrubber, secrets map[string]struct{}) string {
	return redactTextMultiline(text, scrubber, secrets, false)
}

func redactTextMultiline(text string, scrubber *PathScrubber, secrets map[string]struct{}, matchTruncated bool) string {
	value := scrubber.Scrub(ScrubDSNCredentials(text))
	if len(secrets) > 0 {
		value = redactOrderedSecrets(value, prepareOrderedSecrets(secrets, scrubber), matchTruncated)
	}
	return value
}

func sanitizeSingleLineOrdered(text string, scrubber *PathScrubber, maxLen int, ordered []string) string {
	value := scrubber.Scrub(ScrubDSNCredentials(StripUnsafeUnicode(text, false)))
	if len(ordered) > 0 {
		value = redactOrderedSecrets(value, ordered, true)
	}
	return TruncateText(value, maxLen)
}

// SanitizeSingleLine strips unsafe Unicode, scrubs paths and secrets, and bounds length.
func SanitizeSingleLine(text string, scrubber *PathScrubber, maxLen int, secrets map[string]struct{}) string {
	value := ScrubTextMultiline(StripUnsafeUnicode(text, false), scrubber, secrets)
	return TruncateText(value, maxLen)
}

// SanitizeHeadingText sanitizes authored heading text before JSON and Markdown emission.
func SanitizeHeadingText(text string, scrubber *PathScrubber, maxLen int) string {
	cleaned := StripHTMLComments(StripUnsafeUnicode(text, false))
	return TruncateText(strings.TrimSpace(scrubber.Scrub(ScrubDSNCredentials(cleaned))), maxLen)
}

// SanitizeDocstring sanitizes a multiline doc description for the data model and JSON.
func SanitizeDocstring(raw string, scrubber *PathScrubber) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	text := StripHTMLComments(StripUnsafeUnicode(trimmed, true))
	text = scrubber.Scrub(ScrubDSNCredentials(text))
	text = strings.TrimSpace(multiNewlineRe.ReplaceAllString(text, "\n\n"))
	return TruncateText(text, MaxSummaryLen)
}

// SanitizeTags deduplicates, scrubs, bounds, and sorts tag values (returning []string{} when empty).
func SanitizeTags(raw []string, scrubber *PathScrubber, maxLen int, secrets map[string]struct{}) []string {
	set := make(map[string]struct{}, len(raw))
	for _, tag := range raw {
		if clean := SanitizeSingleLine(tag, scrubber, maxLen, secrets); clean != "" {
			set[clean] = struct{}{}
		}
	}
	if len(set) == 0 {
		return []string{}
	}
	tags := slices.Sorted(maps.Keys(set))
	if len(tags) > MaxTagsPerEvent {
		tags = tags[:MaxTagsPerEvent]
	}
	return tags
}

// SanitizeRequires validates, deduplicates, bounds, and sorts required claim IDs.
func SanitizeRequires(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	set := make(map[string]struct{}, min(len(raw), MaxRequiresPerClaim+1))
	for _, item := range raw {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" || !ValidIDRe.MatchString(trimmed) {
			return nil, fmt.Errorf("invalid required claim ID %q", item)
		}
		set[trimmed] = struct{}{}
		if len(set) > MaxRequiresPerClaim {
			return nil, fmt.Errorf("requires count exceeds limit %d", MaxRequiresPerClaim)
		}
	}
	return slices.Sorted(maps.Keys(set)), nil
}

// FormatValueDisplay formats a JSON-safe value deterministically without scientific notation for integers.
func FormatValueDisplay(val any) string {
	if s, ok := val.(string); ok {
		return s
	}
	b, err := json.Marshal(val, json.Deterministic(true), jsontext.EscapeForHTML(false))
	if err != nil {
		return fmt.Sprint(val)
	}
	return string(b)
}

// IsReservedSlug reports whether slug collides with reserved report filenames.
func IsReservedSlug(slug string) bool {
	_, reserved := reservedSlugs[slug]
	return reserved
}

// Slugify converts arbitrary text into a lowercase kebab-case slug safe for filenames.
func Slugify(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "_", "-")
	s = nonAlnumRe.ReplaceAllString(s, "-")
	s = multiDashRe.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

// SanitizeDiagramGroup normalizes and validates a diagram group slug, falling back to fallback when raw is blank.
func SanitizeDiagramGroup(raw, fallback string) (string, error) {
	candidate := strings.TrimSpace(raw)
	if candidate == "" {
		candidate = strings.TrimSpace(fallback)
	}
	candidate = Slugify(candidate)
	if candidate == "" || !ValidSlugRe.MatchString(candidate) {
		return "", fmt.Errorf("invalid diagram group slug %q", raw)
	}
	if len(candidate) > MaxDiagramGroupLen {
		return "", fmt.Errorf("diagram group slug %q exceeds %d bytes", candidate, MaxDiagramGroupLen)
	}
	if IsReservedSlug(candidate) {
		return "", fmt.Errorf("reserved diagram group slug %q", candidate)
	}
	return candidate, nil
}

var titleAcronyms = map[string]string{
	"api":  "API",
	"cli":  "CLI",
	"dag":  "DAG",
	"er":   "ER",
	"http": "HTTP",
	"id":   "ID",
	"json": "JSON",
	"mcp":  "MCP",
	"sdk":  "SDK",
	"sql":  "SQL",
	"ui":   "UI",
	"url":  "URL",
}

// TitleFromSlug converts a kebab-case slug like "runtime-flows" into "Runtime Flows".
func TitleFromSlug(slug string) string {
	parts := strings.Split(slug, "-")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		if acr, ok := titleAcronyms[p]; ok {
			out = append(out, acr)
			continue
		}
		runes := []rune(p)
		runes[0] = unicode.ToUpper(runes[0])
		out = append(out, string(runes))
	}
	if len(out) == 0 {
		return "Diagrams"
	}
	return strings.Join(out, " ")
}

// MermaidID produces a deterministic ASCII identifier safe for Mermaid flowcharts, ER, and state diagrams.
func MermaidID(raw string) string {
	var b strings.Builder
	b.Grow(len(raw) + 4)
	lastUnderscore := false
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastUnderscore = false
			continue
		}
		if b.Len() > 0 && !lastUnderscore {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	id := strings.Trim(b.String(), "_")
	if id == "" {
		return "n_item"
	}
	if id[0] >= '0' && id[0] <= '9' {
		id = "n_" + id
	}
	if _, reserved := mermaidReservedIDs[strings.ToLower(id)]; reserved {
		id += "_node"
	}
	return id
}

// TruncateMermaidText bounds label text without bracketed markers that conflict with Mermaid syntax.
func TruncateMermaidText(text string, maxLen int) string {
	const ellipsis = "..."
	if maxLen <= 0 || len(text) <= maxLen {
		return text
	}
	keep := max(0, maxLen-len(ellipsis))
	return strings.TrimRightFunc(ClipUTF8(text, keep), unicode.IsSpace) + ellipsis
}

func sanitizeMermaidText(raw string, scrubber *PathScrubber, maxLen int, secrets map[string]struct{}, keepBraces bool) string {
	clean := StripHTMLComments(StripUnsafeUnicode(raw, false))
	clean = ScrubTextMultiline(clean, scrubber, secrets)
	repl := []string{
		`\`, `/`,
		`"`, `'`,
		"|", "/",
		"&", " and ",
		"#", "",
		"<", "",
		">", "",
		"`", "",
		";", ",",
	}
	if !keepBraces {
		repl = append(repl, "{", "", "}", "")
	}
	clean = strings.NewReplacer(repl...).Replace(clean)
	for strings.Contains(clean, "%%") {
		clean = strings.ReplaceAll(clean, "%%", "% %")
	}
	clean = strings.Join(strings.Fields(clean), " ")
	if maxLen > 0 {
		clean = TruncateMermaidText(clean, maxLen)
	}
	return clean
}

// MermaidLabel sanitizes text for safe rendering inside Mermaid node labels, titles, and notes.
func MermaidLabel(raw string, scrubber *PathScrubber, maxLen int, secrets map[string]struct{}) string {
	return sanitizeMermaidText(raw, scrubber, maxLen, secrets, false)
}

// MermaidEdgeLabel sanitizes text for Mermaid edge, transition, and sequence labels without syntax breakers,
// preserving curly braces for Go 1.22 route templates (such as GET /items/{id}) while neutralizing %% directives.
// Scrubbing runs before replacing colons so DSN credentials and Windows paths redact accurately.
func MermaidEdgeLabel(raw string, scrubber *PathScrubber, maxLen int, secrets map[string]struct{}) string {
	scrubbed := ScrubTextMultiline(StripHTMLComments(StripUnsafeUnicode(raw, false)), scrubber, secrets)
	pre := strings.NewReplacer(
		"-.->", " to ",
		"-->", " to ",
		":", " - ",
	).Replace(scrubbed)
	return sanitizeMermaidText(pre, nil, maxLen, nil, true)
}

// IsClaimTestFilename reports whether sourcePath has a claim_<domain>_test.go basename.
func IsClaimTestFilename(sourcePath string) bool {
	base := filepath.Base(filepath.FromSlash(sourcePath))
	rest, ok := strings.CutPrefix(base, "claim_")
	if !ok {
		return false
	}
	domain, ok := strings.CutSuffix(rest, "_test.go")
	if !ok {
		return false
	}
	return strings.Trim(domain, "_") != ""
}

func stripTestAffixes(name string) string {
	name = strings.TrimSuffix(name, ".go")
	switch {
	case strings.HasSuffix(name, "_claims_test") && len(name) > len("_claims_test"):
		name = strings.TrimSuffix(name, "_claims_test")
	case strings.HasSuffix(name, "_test") && len(name) > len("_test"):
		name = strings.TrimSuffix(name, "_test")
	case strings.HasSuffix(name, "_claims") && len(name) > len("_claims"):
		name = strings.TrimSuffix(name, "_claims")
	}
	switch {
	case strings.HasPrefix(name, "claim_") && len(name) > len("claim_"):
		name = strings.TrimPrefix(name, "claim_")
	case strings.HasPrefix(name, "Test") && len(name) > len("Test"):
		name = strings.TrimPrefix(name, "Test")
	case strings.HasPrefix(name, "test_") && len(name) > len("test_"):
		name = strings.TrimPrefix(name, "test_")
	}
	return name
}

func camelToUpperHyphen(s string) string {
	expanded := camelBoundaryRe.ReplaceAllString(s, "${1}${3}-${2}${4}")
	return strings.Trim(nonAlnumRe.ReplaceAllString(strings.ToUpper(expanded), "-"), "-")
}

// DeriveModuleSlug derives a validated flat slug from a relative test filename or path.
func DeriveModuleSlug(relPath string) (string, error) {
	cleaned := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(relPath)), "./")
	cleaned = strings.TrimSuffix(cleaned, ".go")
	if cleaned == "" || cleaned == "." {
		return "", fmt.Errorf("cannot derive module slug from empty path %q", relPath)
	}
	parts := strings.Split(cleaned, "/")
	parts[len(parts)-1] = stripTestAffixes(parts[len(parts)-1])
	var normParts []string
	for _, p := range parts {
		p = strings.ReplaceAll(strings.ToLower(p), "_", "-")
		p = strings.Trim(nonAlnumRe.ReplaceAllString(p, "-"), "-")
		if p != "" {
			normParts = append(normParts, p)
		}
	}
	slug := strings.Trim(multiDashRe.ReplaceAllString(strings.Join(normParts, "-"), "-"), "-")
	if slug == "" || !ValidSlugRe.MatchString(slug) {
		return "", fmt.Errorf("invalid claim module slug %q derived from %q", slug, relPath)
	}
	if IsReservedSlug(slug) {
		return "", fmt.Errorf("reserved claim module slug %q derived from %q", slug, relPath)
	}
	return slug, nil
}

// DeriveClaimID derives an uppercase-hyphen claim ID from module slug, optional section, and test function name.
func DeriveClaimID(moduleSlug, section, funcName string) (string, error) {
	prefix := strings.Trim(multiDashRe.ReplaceAllString(strings.ReplaceAll(strings.ToUpper(moduleSlug), "_", "-"), "-"), "-")
	body := camelToUpperHyphen(stripTestAffixes(funcName))
	secPart := ""
	if section != "" {
		rawSec := section
		if strings.HasPrefix(rawSec, "Test") && len(rawSec) > 4 {
			rawSec = rawSec[4:]
		}
		secPart = camelToUpperHyphen(rawSec)
	}

	combined := body
	if secPart != "" && secPart != prefix && body != secPart && !strings.HasPrefix(body, secPart+"-") {
		if body != "" {
			combined = secPart + "-" + body
		} else {
			combined = secPart
		}
	}
	claimID := combined
	if combined != prefix && !strings.HasPrefix(combined, prefix+"-") {
		if combined == "" {
			claimID = prefix
		} else {
			claimID = prefix + "-" + combined
		}
	}
	if !ValidIDRe.MatchString(claimID) {
		return "", fmt.Errorf("derived claim ID %q exceeds bounds or contains invalid characters", claimID)
	}
	return claimID, nil
}
