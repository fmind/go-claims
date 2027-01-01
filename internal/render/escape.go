// Package render implements pure deterministic Markdown and JSON report renderers.
package render

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/fmind/go-claims/internal/sanitize"
)

var (
	htmlOpenRe            = regexp.MustCompile(`<([A-Za-z/?!])`)
	safeHTTPSLinkRe       = regexp.MustCompile(`\[([^\]\[!\\<` + "`" + `]+)\]\((https://[^\s()<>"'\\` + "`" + `]+)\)`)
	atxHeadingRe          = regexp.MustCompile(`^( {0,3})(#{1,6})(\s+)`)
	bareATXHeadingRe      = regexp.MustCompile(`^( {0,3})(#{1,6})([ \t]*)$`)
	setextUnderlineRe     = regexp.MustCompile(`^( {0,3})(=+|-+)[ \t]*$`)
	anyIndentATXHeadingRe = regexp.MustCompile(`^([ \t]+)(#{1,6})(\s+)`)
	anyIndentBareATXRe    = regexp.MustCompile(`^([ \t]+)(#{1,6})([ \t]*)$`)
	anyIndentSetextRe     = regexp.MustCompile(`^([ \t]+)(=+|-+)[ \t]*$`)
	anyIndentFenceRe      = regexp.MustCompile("^([ \t]+)(`{3,}|~{3,})")
	blockquotePrefixRe    = regexp.MustCompile(`^[ \t]*>[ \t]*`)
	listItemLineRe        = regexp.MustCompile(`^ {0,3}(?:[-*+]|\d{1,9}[.)])(?:[ \t]+|$)`)
	col0FenceRe           = regexp.MustCompile("^(`{3,}|~{3,})")
	closingFenceRe        = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")
	indentedFenceRe       = regexp.MustCompile("^( {1,3})(`{3,}|~{3,})")
	containerFenceRe      = regexp.MustCompile("^( {0,3})(`{3,}|~{3,})")
	blockStartRe          = regexp.MustCompile(`^(?:\s{0,3}(?:[-*+](?:\s|$)|\d+[.)](?:\s|$)|>\s?|#{1,6}\s|\[[^\]]+\]:|\||` + "`{3,}" + `|~{3,})|\s{4,})`)
	mdContainerPrefixRe   = regexp.MustCompile(`^[ \t]*(?:>[ \t]*|(?:[-*+]|\d{1,9}[.)])[ \t]+)`)
	gfmTableDelimRe       = regexp.MustCompile(`^[ \t]*[\s|:-]+$`)
	pipeBackslashRe       = regexp.MustCompile(`(\\*)\|`)
	multiNewlineRe        = regexp.MustCompile(`\n{3,}`)
	safeFenceLangRe       = regexp.MustCompile(`[^A-Za-z0-9_.+-]+`)

	// Blocked active-renderer fence info strings so untrusted docstrings cannot inject
	// ungrounded Mermaid diagrams or active GitHub rich renderers into module Markdown.
	blockedFenceLangs = map[string]struct{}{
		"d2":       {},
		"dot":      {},
		"geojson":  {},
		"graphviz": {},
		"html":     {},
		"latex":    {},
		"math":     {},
		"mermaid":  {},
		"plantuml": {},
		"stl":      {},
		"svg":      {},
		"tex":      {},
		"topojson": {},
	}
)

func sanitizeFenceOpenerLine(line, opener string) string {
	rest := strings.TrimSpace(line[len(opener):])
	if rest == "" {
		return opener
	}
	lang, _, _ := strings.Cut(rest, " ")
	lang = safeFenceLangRe.ReplaceAllString(lang, "")
	if lang == "" {
		return opener
	}
	if _, blocked := blockedFenceLangs[strings.ToLower(lang)]; blocked {
		return opener + "text"
	}
	return opener + lang
}

func escapeUntrustedProseChunk(chunk string) string {
	escaped := strings.ReplaceAll(chunk, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, "`", "\\`")
	escaped = htmlOpenRe.ReplaceAllString(escaped, "&lt;$1")
	escaped = strings.ReplaceAll(escaped, "![", `\![`)
	escaped = strings.ReplaceAll(escaped, "](", `]\(`)
	escaped = strings.ReplaceAll(escaped, "][", `]\[`)
	escaped = strings.ReplaceAll(escaped, "]:", `]\:`)
	return escaped
}

func sanitizeProseSegment(segment string) string {
	var b strings.Builder
	pos := 0
	for _, loc := range safeHTTPSLinkRe.FindAllStringIndex(segment, -1) {
		start, end := loc[0], loc[1]
		if start > 0 && (segment[start-1] == '\\' || segment[start-1] == '!') {
			continue
		}
		if start > pos {
			b.WriteString(escapeUntrustedProseChunk(segment[pos:start]))
		}
		b.WriteString(segment[start:end])
		pos = end
	}
	if pos < len(segment) {
		b.WriteString(escapeUntrustedProseChunk(segment[pos:]))
	}
	return b.String()
}

func isGFMTableDelimiterRow(line string) bool {
	return strings.Contains(line, "|") && strings.Contains(line, "-") && gfmTableDelimRe.MatchString(line)
}

func escapeFenceMarker(marker string) string {
	var esc strings.Builder
	esc.Grow(len(marker) * 2)
	for i := range len(marker) {
		esc.WriteByte('\\')
		esc.WriteByte(marker[i])
	}
	return esc.String()
}

func splitBlockquotePrefix(line string) (bqPrefix, rest string) {
	var b strings.Builder
	rest = line
	for {
		loc := blockquotePrefixRe.FindStringIndex(rest)
		if loc == nil {
			break
		}
		b.WriteString(rest[:loc[1]])
		rest = rest[loc[1]:]
	}
	return b.String(), rest
}

func updateListDepths(inListAtDepth, blankSinceListAtDepth map[int]bool, bqDepth int, rest string) bool {
	for d := range inListAtDepth {
		if d > bqDepth {
			delete(inListAtDepth, d)
			delete(blankSinceListAtDepth, d)
		}
	}
	trimmed := strings.TrimSpace(rest)
	switch {
	case listItemLineRe.MatchString(rest):
		inListAtDepth[bqDepth] = true
		blankSinceListAtDepth[bqDepth] = false
	case trimmed == "":
		if inListAtDepth[bqDepth] {
			blankSinceListAtDepth[bqDepth] = true
		}
	case rest[0] == ' ' || rest[0] == '\t':
		if inListAtDepth[bqDepth] {
			blankSinceListAtDepth[bqDepth] = false
		}
	default:
		// Under CommonMark §5.2, any non-indented line without a preceding blank line
		// (including pre-escaped `#`, `===`, `---`, or fence lines that sanitize into plain text)
		// remains a lazy continuation inside the active list.
		if blankSinceListAtDepth[bqDepth] {
			inListAtDepth[bqDepth] = false
			blankSinceListAtDepth[bqDepth] = false
		}
	}
	return inListAtDepth[bqDepth]
}

func rebuildProseSpans(text string) string {
	var rebuilt strings.Builder
	for _, seg := range SplitInlineCodeSpans(text) {
		if seg.IsCode {
			rebuilt.WriteString(seg.Text)
		} else {
			rebuilt.WriteString(sanitizeProseSegment(seg.Text))
		}
	}
	return rebuilt.String()
}

func stripMDContainerPrefix(line string) (prefix, inner string) {
	var b strings.Builder
	inner = line
	for {
		loc := mdContainerPrefixRe.FindStringIndex(inner)
		if loc == nil {
			return b.String(), inner
		}
		b.WriteString(inner[:loc[1]])
		inner = inner[loc[1]:]
	}
}

func escapeBlockHeadingsAndTables(res string, includeIndented bool) string {
	res = atxHeadingRe.ReplaceAllString(res, `$1\$2$3`)
	res = bareATXHeadingRe.ReplaceAllString(res, `$1\$2$3`)
	res = setextUnderlineRe.ReplaceAllString(res, `$1\$2`)
	if includeIndented {
		res = anyIndentATXHeadingRe.ReplaceAllString(res, `$1\$2$3`)
		res = anyIndentBareATXRe.ReplaceAllString(res, `$1\$2$3`)
		res = anyIndentSetextRe.ReplaceAllString(res, `$1\$2`)
	}
	if isGFMTableDelimiterRow(res) {
		res = strings.ReplaceAll(res, "|", `\|`)
	}
	return res
}

func sanitizeListContinuationLine(bqPrefix, afterBQ string) string {
	nestedPrefix, inner := stripMDContainerPrefix(afterBQ)
	if nestedPrefix != "" {
		if m := containerFenceRe.FindStringSubmatch(inner); m != nil {
			return bqPrefix + nestedPrefix + m[1] + escapeFenceMarker(m[2]) + sanitizeProseSegment(inner[len(m[0]):])
		}
		if m := anyIndentFenceRe.FindStringSubmatch(inner); m != nil {
			return bqPrefix + nestedPrefix + m[1] + escapeFenceMarker(m[2]) + sanitizeProseSegment(inner[len(m[0]):])
		}
		return bqPrefix + nestedPrefix + escapeBlockHeadingsAndTables(rebuildProseSpans(inner), true)
	}
	if m := anyIndentFenceRe.FindStringSubmatch(afterBQ); m != nil {
		return bqPrefix + m[1] + escapeFenceMarker(m[2]) + sanitizeProseSegment(afterBQ[len(m[0]):])
	}
	return bqPrefix + escapeBlockHeadingsAndTables(rebuildProseSpans(afterBQ), true)
}

func sanitizeMarkdownLine(line string, inList bool) string {
	bqPrefix, afterBQ := splitBlockquotePrefix(line)
	if inList && !listItemLineRe.MatchString(afterBQ) && afterBQ != "" && (afterBQ[0] == ' ' || afterBQ[0] == '\t') {
		return sanitizeListContinuationLine(bqPrefix, afterBQ)
	}

	prefix, inner := stripMDContainerPrefix(line)
	if prefix != "" {
		if m := containerFenceRe.FindStringSubmatch(inner); m != nil {
			return prefix + m[1] + escapeFenceMarker(m[2]) + sanitizeProseSegment(inner[len(m[0]):])
		}
		if m := anyIndentFenceRe.FindStringSubmatch(inner); m != nil {
			return prefix + m[1] + escapeFenceMarker(m[2]) + sanitizeProseSegment(inner[len(m[0]):])
		}
	} else {
		if m := indentedFenceRe.FindStringSubmatch(inner); m != nil {
			return m[1] + escapeFenceMarker(m[2]) + sanitizeProseSegment(inner[len(m[0]):])
		}
		if m := anyIndentFenceRe.FindStringSubmatch(inner); m != nil {
			return m[1] + escapeFenceMarker(m[2]) + sanitizeProseSegment(inner[len(m[0]):])
		}
	}
	return prefix + escapeBlockHeadingsAndTables(rebuildProseSpans(inner), inList)
}

func isFenceOpener(line string) string {
	m := col0FenceRe.FindStringSubmatch(line)
	if m == nil {
		return ""
	}
	marker := m[1]
	if marker[0] == '`' && strings.Contains(line[len(m[0]):], "`") {
		return ""
	}
	return marker
}

func isFenceCloser(line, openFence string) bool {
	m := closingFenceRe.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	marker := m[1]
	return marker[0] == openFence[0] && len(marker) >= len(openFence) && strings.Trim(line[len(m[0]):], " \t") == ""
}

func unwrapSoftParagraphs(lines []string) []string {
	merged := make([]string, 0, len(lines))
	openFence := ""
	inPara := false
	for _, line := range lines {
		rtrimmed := strings.TrimRight(line, " \t")
		if openFence != "" {
			if isFenceCloser(line, openFence) {
				openFence = ""
			}
			merged = append(merged, rtrimmed)
			continue
		}
		if opener := isFenceOpener(line); opener != "" {
			openFence = opener
			inPara = false
			merged = append(merged, rtrimmed)
			continue
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			inPara = false
			merged = append(merged, "")
			continue
		}
		if blockStartRe.MatchString(line) || setextUnderlineRe.MatchString(line) {
			inPara = false
			merged = append(merged, rtrimmed)
			continue
		}
		if inPara && len(merged) > 0 && !strings.HasSuffix(merged[len(merged)-1], `\`) {
			merged[len(merged)-1] = merged[len(merged)-1] + " " + trimmed
		} else {
			merged = append(merged, rtrimmed)
			inPara = true
		}
	}
	return merged
}

// SanitizeMarkdownBody escapes untrusted Markdown/HTML in scrubbed docstring bodies for .md output.
func SanitizeMarkdownBody(text string) string {
	if text == "" {
		return ""
	}
	unwrapped := unwrapSoftParagraphs(strings.Split(text, "\n"))
	out := make([]string, 0, len(unwrapped)+1)
	openFence := ""
	inListAtDepth := make(map[int]bool)
	blankSinceListAtDepth := make(map[int]bool)
	for _, line := range unwrapped {
		if openFence == "" {
			if opener := isFenceOpener(line); opener != "" {
				openFence = opener
				clear(inListAtDepth)
				clear(blankSinceListAtDepth)
				out = append(out, sanitizeFenceOpenerLine(strings.TrimRight(line, " \t"), opener))
				continue
			}
			bqPrefix, rest := splitBlockquotePrefix(line)
			inList := updateListDepths(inListAtDepth, blankSinceListAtDepth, strings.Count(bqPrefix, ">"), rest)
			out = append(out, strings.TrimRight(sanitizeMarkdownLine(line, inList), " \t"))
		} else {
			if isFenceCloser(line, openFence) {
				openFence = ""
			}
			out = append(out, strings.TrimRight(line, " \t"))
		}
	}
	if openFence != "" {
		out = append(out, openFence)
	}
	return strings.Trim(multiNewlineRe.ReplaceAllString(strings.Join(out, "\n"), "\n\n"), "\n")
}

func isRuneAlnum(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}

func escapeInlineChars(text, escapeChars string, escapeLeadingHash bool) string {
	runes := []rune(text)
	var b strings.Builder
	b.Grow(len(text))
	for i, r := range runes {
		switch {
		case r == '_':
			intraword := i > 0 && i+1 < len(runes) && isRuneAlnum(runes[i-1]) && isRuneAlnum(runes[i+1])
			if intraword {
				b.WriteRune(r)
			} else {
				b.WriteString(`\_`)
			}
		case escapeLeadingHash && r == '#':
			if strings.TrimSpace(string(runes[:i])) == "" {
				b.WriteString(`\#`)
			} else {
				b.WriteRune(r)
			}
		case strings.ContainsRune(escapeChars, r):
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// EscapeMDItemText escapes Markdown/HTML in bullet text while preserving inline code spans and mid-line #.
func EscapeMDItemText(text string) string {
	cleaned := sanitize.StripHTMLComments(text)
	var b strings.Builder
	for i, seg := range SplitInlineCodeSpans(cleaned) {
		if seg.IsCode {
			b.WriteString(seg.Text)
		} else {
			b.WriteString(escapeInlineChars(seg.Text, "\\`[]<>!*~", i == 0))
		}
	}
	return b.String()
}

// EscapeMDInline escapes active Markdown/HTML characters while keeping intraword underscores readable.
func EscapeMDInline(text string) string {
	return escapeInlineChars(text, "\\`[]<>!#*~|", false)
}

// EscapeMDHeading escapes heading/table-cell text while preserving inline code spans.
func EscapeMDHeading(text string, escapePipes bool) string {
	cleaned := sanitize.StripHTMLComments(text)
	var b strings.Builder
	for _, seg := range SplitInlineCodeSpans(cleaned) {
		if seg.IsCode {
			if escapePipes {
				b.WriteString(escapeTablePipes(seg.Text))
			} else {
				b.WriteString(seg.Text)
			}
			continue
		}
		esc := strings.ReplaceAll(seg.Text, `\`, `\\`)
		esc = strings.ReplaceAll(esc, "`", "\\`")
		esc = htmlOpenRe.ReplaceAllString(esc, "&lt;$1")
		esc = strings.ReplaceAll(esc, "!", `\!`)
		esc = strings.ReplaceAll(esc, "[", `\[`)
		esc = strings.ReplaceAll(esc, "]", `\]`)
		if escapePipes {
			esc = strings.ReplaceAll(esc, "|", `\|`)
		}
		b.WriteString(esc)
	}
	return b.String()
}

func escapeTablePipes(text string) string {
	return pipeBackslashRe.ReplaceAllStringFunc(text, func(m string) string {
		bs := m[:len(m)-1]
		return bs + bs + `\|`
	})
}

// FormatCodeSpan wraps single-line sanitized text in a CommonMark-safe variable-length backtick span.
func FormatCodeSpan(text string, inTable bool) string {
	content := sanitize.StripCodeSpanUnsafe(text)
	if content == "" {
		if inTable {
			return ""
		}
		return "`\"\"`"
	}
	if inTable {
		content = escapeTablePipes(content)
	}
	maxRun, cur := 0, 0
	for i := range len(content) {
		if content[i] == '`' {
			cur++
			maxRun = max(maxRun, cur)
		} else {
			cur = 0
		}
	}
	fence := strings.Repeat("`", maxRun+1)
	if content[0] == '`' || content[0] == ' ' || content[len(content)-1] == '`' || content[len(content)-1] == ' ' {
		return fence + " " + content + " " + fence
	}
	return fence + content + fence
}

// EncodeMDLinkPath percent-encodes POSIX path segments safely for Markdown links, including colons.
func EncodeMDLinkPath(posixPath string) string {
	parts := strings.Split(posixPath, "/")
	for i, p := range parts {
		parts[i] = encodeSegment(p)
	}
	return strings.Join(parts, "/")
}

func encodeSegment(seg string) string {
	escaped := url.PathEscape(seg)
	escaped = strings.ReplaceAll(escaped, ":", "%3A")
	escaped = strings.ReplaceAll(escaped, "(", "%28")
	escaped = strings.ReplaceAll(escaped, ")", "%29")
	escaped = strings.ReplaceAll(escaped, "%7E", "~")
	escaped = strings.ReplaceAll(escaped, "%2E", ".")
	return escaped
}
