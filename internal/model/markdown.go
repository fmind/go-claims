package model

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/fmind/go-claims/internal/sanitize"
)

// ExtractModuleSummary returns a clean single-line UTF-8-safe summary from the first paragraph of description.
func ExtractModuleSummary(description string, maxLen int) string {
	trimmed := strings.TrimSpace(description)
	if trimmed == "" {
		return ""
	}
	firstBlock, _, _ := strings.Cut(trimmed, "\n\n")
	fields := strings.Fields(firstBlock)
	collapsed := strings.Join(fields, " ")
	if maxLen <= 0 || len(collapsed) <= maxLen {
		return collapsed
	}
	cut := max(0, maxLen-3)
	return strings.TrimRight(sanitize.ClipUTF8(collapsed, cut), " \t") + "..."
}

// CodeSpanSegment represents one prose or inline-code slice of a line.
type CodeSpanSegment struct {
	IsCode bool
	Text   string
}

// SplitInlineCodeSpans splits a line into (isCodeSpan, segment) pairs per CommonMark §6.1.
func SplitInlineCodeSpans(line string) []CodeSpanSegment {
	var segs []CodeSpanSegment
	n := len(line)
	proseStart := 0
	for i := 0; i < n; {
		if line[i] != '`' || countPrecedingBackslashes(line, i)%2 == 1 {
			i++
			continue
		}
		runEnd := i
		for runEnd < n && line[runEnd] == '`' {
			runEnd++
		}
		tickLen := runEnd - i
		closeStart := findClosingBackticks(line, runEnd, tickLen)
		if closeStart == -1 {
			i = runEnd
			continue
		}
		if i > proseStart {
			segs = append(segs, CodeSpanSegment{Text: line[proseStart:i]})
		}
		closeEnd := closeStart + tickLen
		segs = append(segs, CodeSpanSegment{IsCode: true, Text: line[i:closeEnd]})
		proseStart = closeEnd
		i = closeEnd
	}
	if proseStart < n {
		segs = append(segs, CodeSpanSegment{Text: line[proseStart:]})
	}
	return segs
}

func countPrecedingBackslashes(text string, idx int) int {
	count := 0
	for pos := idx - 1; pos >= 0 && text[pos] == '\\'; pos-- {
		count++
	}
	return count
}

func findClosingBackticks(line string, start, tickLen int) int {
	n := len(line)
	for s := start; s < n; {
		if line[s] != '`' {
			s++
			continue
		}
		end := s
		for end < n && line[end] == '`' {
			end++
		}
		if end-s == tickLen {
			return s
		}
		s = end
	}
	return -1
}

// ClaimHeadingPlain returns status-free heading text so anchors stay stable across lifecycle transitions.
func ClaimHeadingPlain(c ClaimRecord) string {
	if c.IDExplicit {
		return c.ID + ": " + c.Title
	}
	return c.Title
}

type headingSlugger struct {
	seen map[string]int
}

func (s *headingSlugger) slug(plain string) string {
	stripped := strings.ToLower(stripInlineCodeTicks(plain))
	var b strings.Builder
	for _, r := range stripped {
		switch {
		case unicode.IsLetter(r) || unicode.IsNumber(r) || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	base := b.String()
	count := s.seen[base]
	s.seen[base] = count + 1
	if count == 0 {
		return base
	}
	return fmt.Sprintf("%s-%d", base, count)
}

func stripInlineCodeTicks(text string) string {
	var b strings.Builder
	for _, seg := range SplitInlineCodeSpans(text) {
		if !seg.IsCode {
			b.WriteString(seg.Text)
			continue
		}
		tickLen := 0
		for tickLen < len(seg.Text) && seg.Text[tickLen] == '`' {
			tickLen++
		}
		inner := seg.Text[tickLen : len(seg.Text)-tickLen]
		if len(inner) >= 2 && inner[0] == ' ' && inner[len(inner)-1] == ' ' && strings.TrimSpace(inner) != "" {
			inner = inner[1 : len(inner)-1]
		}
		b.WriteString(inner)
	}
	return b.String()
}

// ComputeModuleClaimAnchors computes GitHub-compatible heading anchors for every claim in a module report.
func ComputeModuleClaimAnchors(report ModuleReport) map[string]string {
	sl := headingSlugger{seen: make(map[string]int)}
	sl.slug(report.Title)
	if len(report.Claims) > 0 {
		sl.slug("Overview")
	}
	unsectioned, sectionOrder, sectionClaims, _ := GroupModuleSections(report.Claims)
	anchors := make(map[string]string, len(report.Claims))
	for _, cl := range unsectioned {
		anchors[cl.ID] = sl.slug(ClaimHeadingPlain(cl))
	}
	for _, sec := range sectionOrder {
		sl.slug(sec)
		for _, cl := range sectionClaims[sec] {
			anchors[cl.ID] = sl.slug(ClaimHeadingPlain(cl))
		}
	}
	return anchors
}
