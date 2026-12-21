package storage

import (
	"strconv"
	"strings"
)

type diffPair struct {
	name   string
	actual string
	want   string
}

func splitLines(s string) []string {
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func formatUnifiedDiff(pairs []diffPair, maxLines int) string {
	if len(pairs) == 0 {
		return ""
	}
	var out []string
	appendLine := func(line string) bool {
		if len(out) >= maxLines {
			out = append(out, "... (diff truncated; rerun generate to update)")
			return false
		}
		out = append(out, line)
		return true
	}
	for _, p := range pairs {
		if !formatDiffPair(p, appendLine) {
			break
		}
	}
	return strings.Join(out, "\n")
}

func formatDiffPair(p diffPair, appendLine func(string) bool) bool {
	a := splitLines(p.actual)
	b := splitLines(p.want)
	aHasNL := strings.HasSuffix(p.actual, "\n")
	bHasNL := strings.HasSuffix(p.want, "\n")
	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(a)-prefix && suffix < len(b)-prefix && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}
	if prefix == len(a) && prefix == len(b) && aHasNL != bHasNL {
		if len(a) == 0 {
			return formatEmptyNewlineDiff(p.name, aHasNL, appendLine)
		}
		prefix = len(a) - 1
		suffix = 0
	}
	ctxStart := max(0, prefix-1)
	aEnd := len(a) - suffix
	bEnd := len(b) - suffix
	ctxEnd := min(len(a), aEnd+1) - aEnd

	aCount := (aEnd + ctxEnd) - ctxStart
	bCount := (bEnd + ctxEnd) - ctxStart
	header := "@@ -" + strconv.Itoa(ctxStart+1) + "," + strconv.Itoa(aCount) + " +" + strconv.Itoa(ctxStart+1) + "," + strconv.Itoa(bCount) + " @@"
	for _, line := range []string{"--- a/" + p.name, "+++ b/" + p.name, header} {
		if !appendLine(line) {
			return false
		}
	}
	for i := ctxStart; i < prefix; i++ {
		if !appendLine(" " + a[i]) {
			return false
		}
	}
	if !emitDiffLines("-", a[prefix:aEnd], aEnd == len(a) && len(a) > 0 && !aHasNL && aEnd > prefix, appendLine) {
		return false
	}
	if !emitDiffLines("+", b[prefix:bEnd], bEnd == len(b) && len(b) > 0 && !bHasNL && bEnd > prefix, appendLine) {
		return false
	}
	for i := aEnd; i < aEnd+ctxEnd; i++ {
		if !appendLine(" " + a[i]) {
			return false
		}
	}
	return true
}

func emitDiffLines(marker string, lines []string, noNewline bool, appendLine func(string) bool) bool {
	for _, line := range lines {
		if !appendLine(marker + line) {
			return false
		}
	}
	if noNewline {
		return appendLine(`\ No newline at end of file`)
	}
	return true
}

func formatEmptyNewlineDiff(name string, aHasNL bool, appendLine func(string) bool) bool {
	header := "@@ -0,0 +1,1 @@"
	change := "+"
	if aHasNL {
		header = "@@ -1,1 +0,0 @@"
		change = "-"
	}
	for _, line := range []string{"--- a/" + name, "+++ b/" + name, header, change} {
		if !appendLine(line) {
			return false
		}
	}
	return true
}
