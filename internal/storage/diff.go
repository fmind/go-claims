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
	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(a)-prefix && suffix < len(b)-prefix && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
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
	for i := prefix; i < aEnd; i++ {
		if !appendLine("-" + a[i]) {
			return false
		}
	}
	for i := prefix; i < bEnd; i++ {
		if !appendLine("+" + b[i]) {
			return false
		}
	}
	for i := aEnd; i < aEnd+ctxEnd; i++ {
		if !appendLine(" " + a[i]) {
			return false
		}
	}
	return true
}
