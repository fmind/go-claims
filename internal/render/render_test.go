package render_test

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/render"
	"github.com/fmind/go-claims/internal/sanitize"
)

func TestSanitizeMarkdownBody(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "escapes HTML and unsafe links while preserving https",
			in:   "See [docs](https://example.com/a) and [bad](javascript:alert(1)) and <script>x</script> and ![img](https://evil.example/a.png).",
			want: "See [docs](https://example.com/a) and [bad]\\(javascript:alert(1)) and &lt;script>x&lt;/script> and \\![img]\\(https://evil.example/a.png).",
		},
		{
			name: "escapes ATX heading and setext underline",
			in:   "# Fake heading\n\nTitle\n---",
			want: "\\# Fake heading\n\nTitle\n\\---",
		},
		{
			name: "closes unclosed code fence",
			in:   "```go\nfmt.Println(1)",
			want: "```go\nfmt.Println(1)\n```",
		},
		{
			name: "escapes indented fence",
			in:   "  ```js\nalert(1)",
			want: "  \\`\\`\\`js\nalert(1)",
		},
		{
			name: "escapes GFM table delimiter row",
			in:   "| --- | --- |",
			want: "\\| --- \\| --- \\|",
		},
		{
			name: "unwraps soft paragraph lines",
			in:   "first line\nsecond line",
			want: "first line second line",
		},
		{
			name: "preserves inline code spans",
			in:   "Use `map[string]int` and `<tag>` literally.",
			want: "Use `map[string]int` and `<tag>` literally.",
		},
		{
			name: "downgrades active renderer code fences to text",
			in:   "```mermaid\nflowchart LR\n  A-->B\n```\n\n~~~SVG title\n<svg/>\n~~~",
			want: "```text\nflowchart LR\n  A-->B\n```\n\n~~~text\n<svg/>\n~~~",
		},
		{
			name: "downgrades math and html fences while preserving go fence",
			in:   "```math\nx^2\n```\n\n```html\n<b>x</b>\n```\n\n```go\nvar x = 1\n```",
			want: "```text\nx^2\n```\n\n```text\n<b>x</b>\n```\n\n```go\nvar x = 1\n```",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := render.SanitizeMarkdownBody(tc.in); got != tc.want {
				t.Errorf("SanitizeMarkdownBody() mismatch:\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}

func TestSanitizeMarkdownBodyNeutralizesContainerHeadingsAndFences(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "blockquote ATX heading",
			in:   "> # Injected Heading",
			want: "> \\# Injected Heading",
		},
		{
			name: "list bare ATX heading",
			in:   "- ##",
			want: "- \\##",
		},
		{
			name: "blockquote setext underline",
			in:   "> Title\n> ===",
			want: "> Title\n> \\===",
		},
		{
			name: "list tilde fence",
			in:   "- ~~~",
			want: "- \\~\\~\\~",
		},
		{
			name: "ordered list 4-space continuation heading",
			in:   "1. item\n\n    # Fake Heading",
			want: "1. item\n\n    \\# Fake Heading",
		},
		{
			name: "ordered list 4-space continuation tilde fence",
			in:   "1. item\n\n    ~~~",
			want: "1. item\n\n    \\~\\~\\~",
		},
		{
			name: "unordered list continuation setext underline",
			in:   "- item\n\n    ---",
			want: "- item\n\n    \\---",
		},
		{
			name: "blockquote nested list continuation heading",
			in:   "> - item\n>\n>     # Fake Heading",
			want: "> - item\n>\n>     \\# Fake Heading",
		},
		{
			name: "blockquote nested ordered list continuation tilde fence",
			in:   "> 1. item\n>\n>     ~~~",
			want: "> 1. item\n>\n>     \\~\\~\\~",
		},
		{
			name: "standalone 4-space indented code block stays untouched",
			in:   "    - flag\n    # comment",
			want: "    - flag\n    # comment",
		},
		{
			name: "empty list marker continuation heading",
			in:   "*\n    # Overview",
			want: "*\n    \\# Overview",
		},
		{
			name: "empty ordered list marker continuation tilde fence",
			in:   "1.\n    ~~~",
			want: "1.\n    \\~\\~\\~",
		},
		{
			name: "empty list marker continuation setext underline",
			in:   "*\n    Spoof\n    ===",
			want: "*\n    Spoof\n    \\===",
		},
		{
			name: "nested list heading inside active list",
			in:   "10. outer\n    - # AUTH-1: Spoofed",
			want: "10. outer\n    - \\# AUTH-1: Spoofed",
		},
		{
			name: "nested list tilde fence inside active list",
			in:   "10. outer\n    - ~~~",
			want: "10. outer\n    - \\~\\~\\~",
		},
		{
			name: "lazy continuation inside list escapes 4-space tilde mermaid fence and heading",
			in:   "- item\nlazy\n    ~~~mermaid\n    flowchart LR\n    A --> B\n    ~~~\n    # Fake Heading",
			want: "- item\nlazy\n    \\~\\~\\~mermaid\n    flowchart LR\n    A --> B\n    \\~\\~\\~\n    \\# Fake Heading",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := render.SanitizeMarkdownBody(tc.in); got != tc.want {
				t.Errorf("SanitizeMarkdownBody(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestFormatCodeSpanStripsUnsafeUnicodeAndNewlines(t *testing.T) {
	t.Parallel()

	got := render.FormatCodeSpan("ok`\n\n<script>alert(1)</script>\u202e", false)
	if strings.ContainsAny(got, "\r\n") || strings.ContainsRune(got, '\u202e') {
		t.Fatalf("FormatCodeSpan leaked newline or unsafe unicode: %q", got)
	}
}

func TestEncodeMDLinkPathEscapesColonAndRejectsEscapingSource(t *testing.T) {
	t.Parallel()

	if got := render.EncodeMDLinkPath("claims/javascript:alert(1)"); strings.Contains(got, ":") {
		t.Fatalf("EncodeMDLinkPath left colon unescaped: %q", got)
	}
	if got := render.EncodeMDLinkPath("dir(1)/file)2.go"); got != "dir%281%29/file%292.go" {
		t.Fatalf("EncodeMDLinkPath parentheses = %q, want %q", got, "dir%281%29/file%292.go")
	}

	mod := model.ModuleReport{
		Claims: []model.ClaimRecord{
			{
				Cases:          []model.CaseRecord{{Params: map[string]any{}, Records: []model.RecordEntry{}, Status: model.StatusImplemented, Steps: []model.StepRecord{}}},
				DeclaredStatus: model.DeclaredImplemented,
				ID:             "ESC-1",
				IDExplicit:     true,
				Qualname:       "TestEsc",
				Source:         &model.SourceLocation{Path: "../outside/evil.go"},
				Status:         model.StatusImplemented,
				Tags:           []string{},
				Title:          "Escaping source",
			},
			{
				Cases:          []model.CaseRecord{{Params: map[string]any{}, Records: []model.RecordEntry{}, Status: model.StatusImplemented, Steps: []model.StepRecord{}}},
				DeclaredStatus: model.DeclaredImplemented,
				ID:             "ESC-2",
				IDExplicit:     true,
				Qualname:       "TestAbs",
				Source:         &model.SourceLocation{Path: "/etc/passwd"},
				Status:         model.StatusImplemented,
				Tags:           []string{},
				Title:          "Absolute source",
			},
		},
		Counts:        model.StatusCounts{Total: 2, Implemented: 2},
		SchemaVersion: model.SchemaVersion,
		Slug:          "esc",
		Title:         "Esc",
	}
	md := render.RenderModuleMarkdown(mod, "/repo", "/repo/claims", nil)
	if strings.Contains(md, "outside/evil.go") || strings.Contains(md, "/etc/passwd") {
		t.Fatalf("RenderModuleMarkdown emitted escaping/absolute source link:\n%s", md)
	}
}

func TestFormatCodeSpan(t *testing.T) {
	t.Parallel()

	cases := []struct {
		text    string
		inTable bool
		want    string
	}{
		{text: "", inTable: false, want: "`\"\"`"},
		{text: "", inTable: true, want: ""},
		{text: "plain", inTable: false, want: "`plain`"},
		{text: "a`b", inTable: false, want: "``a`b``"},
		{text: " padded ", inTable: false, want: "`  padded  `"},
		{text: "a|b", inTable: true, want: "`a\\|b`"},
	}

	for _, tc := range cases {
		t.Run(tc.text, func(t *testing.T) {
			t.Parallel()
			if got := render.FormatCodeSpan(tc.text, tc.inTable); got != tc.want {
				t.Errorf("FormatCodeSpan(%q, %v) = %q, want %q", tc.text, tc.inTable, got, tc.want)
			}
		})
	}
}

func TestRenderModuleAndIndexMarkdownAndJSON(t *testing.T) {
	t.Parallel()

	mod := model.ModuleReport{
		Claims: []model.ClaimRecord{
			{
				Cases: []model.CaseRecord{
					{
						Params: map[string]any{},
						Records: []model.RecordEntry{
							{Text: "Verified output"},
							{Key: "role", Value: "editor"},
							{Key: "secret_token", Value: "***"},
						},
						Status: model.StatusImplemented,
						Steps: []model.StepRecord{
							{
								Status: model.StepPassed,
								Title:  "Sign in as admin",
								Children: []model.StepRecord{
									{Status: model.StepPassed, Title: "Grant `editor` role"},
								},
							},
						},
					},
				},
				DeclaredStatus: model.DeclaredImplemented,
				ID:             "RBAC-ADMIN",
				IDExplicit:     true,
				Qualname:       "TestAdminPermissions",
				Source:         &model.SourceLocation{Path: "rbac_test.go"},
				Status:         model.StatusImplemented,
				Summary:        "When signed in, admins can grant editor.",
				Tags:           []string{"rbac", "security"},
				Title:          "Admin can assign roles",
			},
		},
		Counts:        model.StatusCounts{Total: 1, Implemented: 1},
		Description:   "Role-based access control rules.",
		SchemaVersion: model.SchemaVersion,
		Slug:          "rbac",
		Title:         "RBAC",
	}

	gotMD := render.RenderModuleMarkdown(mod, "/repo", "/repo/claims", nil)
	for _, want := range []string{
		"# RBAC\n",
		"Role-based access control rules.\n",
		"| Total | Implemented | Todo | Skipped | Broken |",
		"|     1 |           1 |    0 |       0 |      0 |",
		"## Overview",
		"| Status        | ID",
		"| [implemented] | [RBAC-ADMIN](#rbac-admin-admin-can-assign-roles) | Admin can assign roles |",
		"## RBAC-ADMIN: Admin can assign roles",
		"- [x] Sign in as admin",
		"  - [x] Grant `editor` role",
		"- Verified output",
		"- `role`: `editor`",
		"- `secret_token`: `***`",
		"Metadata:\n\n- Status: [implemented]\n- Source: [`rbac_test.go`](../rbac_test.go) (`TestAdminPermissions`)\n- Tags: `rbac` `security`",
	} {
		if !strings.Contains(gotMD, want) {
			t.Errorf("module markdown missing %q\nfull:\n%s", want, gotMD)
		}
	}
	if strings.Contains(gotMD, "Status: [implemented] |") {
		t.Errorf("module markdown should use Metadata block instead of pipe-separated footer:\n%s", gotMD)
	}

	claimDiags := render.ComputeClaimDiagrams(&model.DiagramsReport{
		SchemaVersion: model.SchemaVersion,
		Groups: []model.DiagramGroup{
			{
				Slug:  "system",
				Title: "System",
				Kinds: []string{"boundaries"},
				Boundaries: []model.BoundaryFact{{
					Kind:       model.BoundaryKindInbound,
					Name:       "API",
					Peer:       "Client",
					Rules:      []model.VerifiedRule{{Kind: model.RuleKindAccept, Label: "ok"}},
					Provenance: []model.Provenance{{ModuleSlug: "rbac", ClaimID: "RBAC-ADMIN"}},
				}},
			},
			{
				Slug:  "auth",
				Title: "Auth",
				Kinds: []string{"sequences"},
				Sequences: []model.SequenceFact{{
					Title:      "Assign role",
					Messages:   []model.SequenceMessage{{From: "A", Kind: model.MessageKindCall, Label: "call", To: "B"}},
					Provenance: []model.Provenance{{ModuleSlug: "rbac", ClaimID: "RBAC-ADMIN"}},
				}},
			},
		},
	})
	gotMDWithDiags := render.RenderModuleMarkdownWithDiagrams(mod, "/repo", "/repo/claims", nil, claimDiags["rbac"])
	if !strings.Contains(gotMDWithDiags, "- Diagrams: [Auth](diagrams/auth.md), [System](diagrams/system.md)\n") {
		t.Errorf("module markdown missing sorted forward Diagrams metadata links:\n%s", gotMDWithDiags)
	}

	idx := model.IndexReport{
		Counts:        model.StatusCounts{Total: 1, Implemented: 1},
		Markdown:      true,
		Modules:       []model.ModuleSummary{{Counts: mod.Counts, JSON: "json/rbac.json", Markdown: "rbac.md", Slug: "rbac", Summary: "Role-based access control rules.", Title: "RBAC"}},
		OpenItems:     []model.OpenItem{},
		SchemaVersion: model.SchemaVersion,
		Tags:          []model.TagSummary{{Counts: mod.Counts, Tag: "rbac"}, {Counts: mod.Counts, Tag: "security"}},
	}

	gotIdxMD := render.RenderIndexMarkdown(idx, nil, true)
	if !strings.Contains(gotIdxMD, "See [CONTEXT.md](CONTEXT.md) for background context and agreed assumptions.") {
		t.Errorf("index markdown missing CONTEXT.md link:\n%s", gotIdxMD)
	}
	if !strings.Contains(gotIdxMD, "[RBAC](rbac.md)") {
		t.Errorf("index markdown missing module link:\n%s", gotIdxMD)
	}

	gotJSON, err := render.RenderJSON(mod)
	if err != nil {
		t.Fatalf("RenderJSON(mod) error: %v", err)
	}
	if !strings.HasSuffix(gotJSON, "\n") {
		t.Error("expected trailing newline on JSON output")
	}
	if strings.Contains(gotJSON, `\u003c`) {
		t.Error("expected non-HTML-escaped JSON output")
	}
	var roundTrip model.ModuleReport
	if err := json.Unmarshal([]byte(gotJSON), &roundTrip, json.RejectUnknownMembers(true)); err != nil {
		t.Fatalf("JSON round-trip failed: %v\njson:\n%s", err, gotJSON)
	}
	// Compare key fields.
	if mod.Counts != roundTrip.Counts {
		t.Errorf("round-trip counts mismatch: got %+v, want %+v", roundTrip.Counts, mod.Counts)
	}
	if !reflect.DeepEqual(mod.Claims[0].Cases[0].Records, roundTrip.Claims[0].Cases[0].Records) {
		t.Errorf("round-trip records mismatch: got %#v, want %#v", roundTrip.Claims[0].Cases[0].Records, mod.Claims[0].Cases[0].Records)
	}

	// Verify deterministic sorted top-level keys in module JSON.
	claimsPos := strings.Index(gotJSON, "\n  \"claims\":")
	countsPos := strings.Index(gotJSON, "\n  \"counts\":")
	descPos := strings.Index(gotJSON, "\n  \"description\":")
	svPos := strings.Index(gotJSON, "\n  \"schema_version\":")
	slugPos := strings.Index(gotJSON, "\n  \"slug\":")
	titlePos := strings.Index(gotJSON, "\n  \"title\":")
	if claimsPos <= 0 || claimsPos >= countsPos || countsPos >= descPos || descPos >= svPos || svPos >= slugPos || slugPos >= titlePos {
		t.Errorf("JSON top-level keys not alphabetically sorted:\n%s", gotJSON)
	}
}

func TestRenderJSONDoesNotEscapeHTML(t *testing.T) {
	t.Parallel()

	payload := map[string]any{"expr": "a < b && c > d"}
	got, err := render.RenderJSON(payload)
	if err != nil {
		t.Fatalf("RenderJSON() error: %v", err)
	}
	want := "{\n  \"expr\": \"a < b && c > d\"\n}\n"
	if got != want {
		t.Errorf("RenderJSON() mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestRenderModuleMarkdownFormatsLargeFloatIntegerPlainly(t *testing.T) {
	t.Parallel()

	mod := model.ModuleReport{
		Claims: []model.ClaimRecord{
			{
				Cases: []model.CaseRecord{
					{
						Params:  map[string]any{"limit": float64(1_000_000)},
						Records: []model.RecordEntry{{Key: "rows", Value: float64(1_000_000)}},
						Status:  model.StatusImplemented,
						Steps:   []model.StepRecord{},
					},
				},
				DeclaredStatus:  model.DeclaredImplemented,
				ID:              "NUM-1",
				IDExplicit:      true,
				IsParameterized: true,
				Qualname:        "TestNum",
				Source:          &model.SourceLocation{Path: "claim_num_test.go"},
				Status:          model.StatusImplemented,
				Tags:            []string{},
				Title:           "Large integer",
			},
		},
		Counts:        model.StatusCounts{Total: 1, Implemented: 1},
		SchemaVersion: model.SchemaVersion,
		Slug:          "num",
		Title:         "Num",
	}
	md := render.RenderModuleMarkdown(mod, "/repo", "/repo/claims", nil)
	if strings.Contains(md, "1e+06") {
		t.Fatalf("RenderModuleMarkdown emitted scientific notation 1e+06:\n%s", md)
	}
	if !strings.Contains(md, "| `1000000` |") || !strings.Contains(md, "- `rows`: `1000000`") {
		t.Fatalf("RenderModuleMarkdown missing plain 1000000:\n%s", md)
	}
}

func FuzzSanitizeMarkdownBody(f *testing.F) {
	f.Add("hello <script>alert(1)</script>")
	f.Add("```go\nx := 1")
	f.Add("[bad](javascript:alert(1)) [ok](https://example.com)")
	f.Add("````\n```\n<script>\n````")
	f.Add("`<script>`")
	f.Fuzz(func(t *testing.T, s string) {
		out := render.SanitizeMarkdownBody(s)
		inFence := ""
		for line := range strings.SplitSeq(out, "\n") {
			if inFence == "" {
				if opener := fuzzFenceOpener(line); opener != "" {
					inFence = opener
					continue
				}
				for _, seg := range render.SplitInlineCodeSpans(line) {
					if !seg.IsCode && strings.Contains(strings.ToLower(seg.Text), "<script") {
						t.Fatalf("unescaped <script outside code in %q (line %q)", out, line)
					}
				}
			} else if fuzzFenceCloser(line, inFence) {
				inFence = ""
			}
		}
	})
}

func fuzzFenceOpener(line string) string {
	if len(line) < 3 || (line[0] != '`' && line[0] != '~') {
		return ""
	}
	ch := line[0]
	n := 0
	for n < len(line) && line[n] == ch {
		n++
	}
	if n < 3 {
		return ""
	}
	if ch == '`' && strings.Contains(line[n:], "`") {
		return ""
	}
	return line[:n]
}

func fuzzFenceCloser(line, openFence string) bool {
	spaces := 0
	for spaces < len(line) && line[spaces] == ' ' {
		spaces++
	}
	if spaces > 3 {
		return false
	}
	trimmed := line[spaces:]
	if len(trimmed) < len(openFence) || trimmed[0] != openFence[0] {
		return false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == openFence[0] {
		n++
	}
	return n >= len(openFence) && strings.Trim(trimmed[n:], " \t") == ""
}

func FuzzFormatCodeSpan(f *testing.F) {
	f.Add("plain", false)
	f.Add("a``b`c", false)
	f.Add("x|y\\|z", true)
	f.Add("\x00", true)
	f.Add("\u200b", false)
	f.Fuzz(func(t *testing.T, text string, inTable bool) {
		out := render.FormatCodeSpan(text, inTable)
		if sanitize.StripCodeSpanUnsafe(text) == "" && inTable {
			if out != "" {
				t.Fatalf("expected empty table code span for %q, got %q", text, out)
			}
			return
		}
		if !strings.HasPrefix(out, "`") || !strings.HasSuffix(out, "`") {
			t.Fatalf("invalid code span %q for %q", out, text)
		}
	})
}

func TestRenderTableAlignsUTF8RuneWidths(t *testing.T) {
	t.Parallel()

	report := model.ModuleReport{
		SchemaVersion: model.SchemaVersion,
		Slug:          "utf8",
		Title:         "UTF-8",
		Counts:        model.StatusCounts{Total: 2, Implemented: 2},
		Claims: []model.ClaimRecord{
			{
				ID:             "UTF-1",
				IDExplicit:     true,
				Title:          "Café €10 → OK",
				DeclaredStatus: model.DeclaredImplemented,
				Status:         model.StatusImplemented,
				Source:         &model.SourceLocation{Path: "claim_utf8_test.go"},
				Cases:          []model.CaseRecord{{Status: model.StatusImplemented}},
			},
			{
				ID:             "UTF-2",
				IDExplicit:     true,
				Title:          "Plain ASCII row",
				DeclaredStatus: model.DeclaredImplemented,
				Status:         model.StatusImplemented,
				Source:         &model.SourceLocation{Path: "claim_utf8_test.go"},
				Cases:          []model.CaseRecord{{Status: model.StatusImplemented}},
			},
		},
	}

	md := render.RenderModuleMarkdown(report, t.TempDir(), filepath.Join(t.TempDir(), "claims"), nil)
	_, overview, ok := strings.Cut(md, "## Overview\n\n")
	if !ok {
		t.Fatalf("missing Overview section:\n%s", md)
	}
	var rows []string
	for line := range strings.SplitSeq(overview, "\n") {
		if !strings.HasPrefix(line, "| ") {
			break
		}
		rows = append(rows, line)
	}
	if len(rows) != 4 {
		t.Fatalf("got %d overview table rows, want 4:\n%s", len(rows), overview)
	}
	wantWidth := utf8.RuneCountInString(rows[0])
	for i, row := range rows {
		if got := utf8.RuneCountInString(row); got != wantWidth {
			t.Errorf("row %d rune width = %d, want %d:\n%s\nfull table:\n%s", i, got, wantWidth, row, strings.Join(rows, "\n"))
		}
	}
}

func TestRenderIndexJSONReasonLineAndSortedPreviewFiles(t *testing.T) {
	t.Parallel()

	t.Run("RenderIndexJSON emits deterministic JSON", func(t *testing.T) {
		t.Parallel()
		idx := model.IndexReport{
			SchemaVersion: model.SchemaVersion,
			Markdown:      true,
			Counts:        model.StatusCounts{Total: 1, Implemented: 1},
			Modules:       []model.ModuleSummary{},
			OpenItems:     []model.OpenItem{},
			Tags:          []model.TagSummary{},
		}
		got, err := render.RenderJSON(idx)
		if err != nil {
			t.Fatalf("RenderJSON(idx) error: %v", err)
		}
		if !strings.HasSuffix(got, "\n") || !strings.Contains(got, `"schema_version": 5`) {
			t.Errorf("unexpected index JSON:\n%s", got)
		}
	})

	t.Run("SortedPreviewFiles puts README.md or json/index.json first", func(t *testing.T) {
		t.Parallel()
		got := render.SortedPreviewFiles(map[string]string{
			"zulu.md":   "",
			"alpha.md":  "",
			"README.md": "",
		})
		wantFiles := []string{"README.md", "alpha.md", "zulu.md"}
		if !slices.Equal(wantFiles, got) {
			t.Errorf("SortedPreviewFiles(md) mismatch: got %v, want %v", got, wantFiles)
		}
		gotJSON := render.SortedPreviewFiles(map[string]string{
			"json/zulu.json":  "",
			"json/alpha.json": "",
			"json/index.json": "",
		})
		wantJSON := []string{"json/index.json", "json/alpha.json", "json/zulu.json"}
		if !slices.Equal(wantJSON, gotJSON) {
			t.Errorf("SortedPreviewFiles(json) mismatch: got %v, want %v", gotJSON, wantJSON)
		}
	})

	t.Run("single-case Reason vs Error lines", func(t *testing.T) {
		t.Parallel()
		todoReason := "pending milestone"
		brokenReason := "assertion failed"
		report := model.ModuleReport{
			SchemaVersion: model.SchemaVersion,
			Slug:          "states",
			Title:         "States",
			Counts:        model.StatusCounts{Total: 2, Todo: 1, Broken: 1},
			Claims: []model.ClaimRecord{
				{
					ID:             "ST-1",
					IDExplicit:     true,
					Title:          "Todo claim",
					DeclaredStatus: model.DeclaredTodo,
					Status:         model.StatusTodo,
					Source:         &model.SourceLocation{Path: "claim_states_test.go"},
					Cases:          []model.CaseRecord{{Status: model.StatusTodo, Reason: &todoReason}},
				},
				{
					ID:             "ST-2",
					IDExplicit:     true,
					Title:          "Broken claim",
					DeclaredStatus: model.DeclaredImplemented,
					Status:         model.StatusBroken,
					Source:         &model.SourceLocation{Path: "claim_states_test.go"},
					Cases:          []model.CaseRecord{{Status: model.StatusBroken, Reason: &brokenReason}},
				},
			},
		}
		md := render.RenderModuleMarkdown(report, t.TempDir(), filepath.Join(t.TempDir(), "claims"), nil)
		if !strings.Contains(md, "Reason: pending milestone") {
			t.Errorf("missing todo Reason line in markdown:\n%s", md)
		}
		if !strings.Contains(md, "Error: assertion failed") {
			t.Errorf("missing broken Error line in markdown:\n%s", md)
		}
	})
}

func TestRenderIndexOpenItemsTable(t *testing.T) {
	t.Parallel()

	t.Run("with reasons includes Details column anchors and escaping", func(t *testing.T) {
		t.Parallel()
		reason := "wait for `v2` | <tag>"
		idx := model.IndexReport{
			SchemaVersion: model.SchemaVersion,
			Markdown:      true,
			Counts:        model.StatusCounts{Total: 2, Todo: 1, Skipped: 1},
			Modules:       []model.ModuleSummary{},
			OpenItems: []model.OpenItem{
				{
					ID:          "AUTH-1",
					IDExplicit:  true,
					ModuleSlug:  "auth",
					ModuleTitle: "Auth",
					Reason:      &reason,
					Status:      model.StatusTodo,
					Title:       "Pending *check*",
				},
				{
					ID:          "AUTO-1",
					IDExplicit:  false,
					ModuleSlug:  "ops",
					ModuleTitle: "Ops",
					Reason:      nil,
					Status:      model.StatusSkipped,
					Title:       "Derived skipped",
				},
			},
			Tags: []model.TagSummary{},
		}
		anchors := map[string]map[string]string{
			"auth": {"AUTH-1": "auth-1-pending-check"},
		}

		got := render.RenderIndexMarkdown(idx, anchors, false)
		_, openSection, ok := strings.Cut(got, "## Open Items\n\n")
		if !ok {
			t.Fatalf("missing Open Items section:\n%s", got)
		}
		headerLine, _, _ := strings.Cut(openSection, "\n")
		if !strings.Contains(headerLine, "Status") || !strings.Contains(headerLine, "Module") || !strings.Contains(headerLine, "Claim") || !strings.Contains(headerLine, "Details") {
			t.Fatalf("unexpected Open Items header %q", headerLine)
		}
		for _, want := range []string{
			`[AUTH-1: Pending *check*](auth.md#auth-1-pending-check)`,
			`[Derived skipped](ops.md)`,
			"wait for \\`v2\\` \\| \\<tag\\>",
		} {
			if !strings.Contains(openSection, want) {
				t.Errorf("Open Items missing %q:\n%s", want, openSection)
			}
		}
		if strings.Contains(openSection, "<tag>") {
			t.Errorf("Open Items leaked unescaped <tag>:\n%s", openSection)
		}
	})

	t.Run("without reasons omits Details column", func(t *testing.T) {
		t.Parallel()
		empty := ""
		idx := model.IndexReport{
			SchemaVersion: model.SchemaVersion,
			Markdown:      true,
			Counts:        model.StatusCounts{Total: 2, Todo: 1, Skipped: 1},
			Modules:       []model.ModuleSummary{},
			OpenItems: []model.OpenItem{
				{
					ID:          "AUTH-1",
					IDExplicit:  true,
					ModuleSlug:  "auth",
					ModuleTitle: "Auth",
					Reason:      nil,
					Status:      model.StatusTodo,
					Title:       "No reason",
				},
				{
					ID:          "OPS-1",
					IDExplicit:  true,
					ModuleSlug:  "ops",
					ModuleTitle: "Ops",
					Reason:      &empty,
					Status:      model.StatusSkipped,
					Title:       "Empty reason",
				},
			},
			Tags: []model.TagSummary{},
		}

		got := render.RenderIndexMarkdown(idx, nil, false)
		_, openSection, ok := strings.Cut(got, "## Open Items\n\n")
		if !ok {
			t.Fatalf("missing Open Items section:\n%s", got)
		}
		headerLine, _, _ := strings.Cut(openSection, "\n")
		if strings.Contains(headerLine, "Details") {
			t.Fatalf("expected Details column to be omitted, got header %q", headerLine)
		}
	})
}

func TestRenderParametrizedCaseDetailsAndOmitted(t *testing.T) {
	t.Parallel()

	t.Run("shared identical steps and records collapse once", func(t *testing.T) {
		t.Parallel()
		sharedSteps := []model.StepRecord{{Status: model.StepPassed, Title: "Common step"}}
		sharedRecs := []model.RecordEntry{{Key: "ok", Value: true}}
		mod := model.ModuleReport{
			SchemaVersion: model.SchemaVersion,
			Slug:          "shared",
			Title:         "Shared",
			Counts:        model.StatusCounts{Total: 1, Implemented: 1},
			Claims: []model.ClaimRecord{
				{
					ID:              "SH-1",
					IDExplicit:      true,
					IsParameterized: true,
					Title:           "Shared details",
					DeclaredStatus:  model.DeclaredImplemented,
					Status:          model.StatusImplemented,
					Source:          &model.SourceLocation{Path: "claim_shared_test.go"},
					Cases: []model.CaseRecord{
						{Params: map[string]any{"env": "dev"}, Status: model.StatusImplemented, Steps: sharedSteps, Records: sharedRecs},
						{Params: map[string]any{"env": "prod"}, Status: model.StatusImplemented, Steps: sharedSteps, Records: sharedRecs},
					},
				},
			},
		}

		md := render.RenderModuleMarkdown(mod, "/repo", "/repo/claims", nil)
		if count := strings.Count(md, "- [x] Common step"); count != 1 {
			t.Errorf("Common step count = %d, want 1:\n%s", count, md)
		}
		if count := strings.Count(md, "- `ok`: `true`"); count != 1 {
			t.Errorf("shared record count = %d, want 1:\n%s", count, md)
		}
		if strings.Contains(md, "Case `") {
			t.Errorf("expected shared details without per-case headings:\n%s", md)
		}
	})

	t.Run("distinct case details omitted note and reason column", func(t *testing.T) {
		t.Parallel()
		todoReason := "pending | fix"
		mod := model.ModuleReport{
			SchemaVersion: model.SchemaVersion,
			Slug:          "distinct",
			Title:         "Distinct",
			Counts:        model.StatusCounts{Total: 1, Todo: 1},
			Claims: []model.ClaimRecord{
				{
					ID:              "DS-1",
					IDExplicit:      true,
					IsParameterized: true,
					OmittedCases:    2,
					Title:           "Distinct details",
					DeclaredStatus:  model.DeclaredImplemented,
					Status:          model.StatusTodo,
					Source:          &model.SourceLocation{Path: "claim_distinct_test.go"},
					Cases: []model.CaseRecord{
						{
							Params:  map[string]any{"env": "prod"},
							Status:  model.StatusImplemented,
							Steps:   []model.StepRecord{{Status: model.StepPassed, Title: "Prod step"}},
							Records: []model.RecordEntry{{Key: "region", Value: "eu"}},
						},
						{
							Params:  map[string]any{},
							Status:  model.StatusTodo,
							Reason:  &todoReason,
							Records: []model.RecordEntry{{Key: "note", Value: "later"}},
						},
					},
				},
			},
		}

		md := render.RenderModuleMarkdown(mod, "/repo", "/repo/claims", nil)
		for _, want := range []string{
			"Details",
			`pending \| fix`,
			"... and 2 more case(s) omitted.",
			"Case `env=prod`:",
			"- [x] Prod step",
			"- `region`: `eu`",
			"Case `todo`:",
			"- `note`: `later`",
		} {
			if !strings.Contains(md, want) {
				t.Errorf("missing %q in markdown:\n%s", want, md)
			}
		}
	})
}

func TestEscapeMDInlineAndItemText(t *testing.T) {
	t.Parallel()

	t.Run("EscapeMDInline", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name string
			in   string
			want string
		}{
			{name: "preserves intraword underscores", in: "foo_bar_1", want: "foo_bar_1"},
			{name: "escapes boundary underscores", in: "_foo_", want: `\_foo\_`},
			{name: "escapes standalone underscore", in: "a _ b", want: `a \_ b`},
			{name: "escapes special chars", in: "a*b|c#d<e>", want: `a\*b\|c\#d\<e\>`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				if got := render.EscapeMDInline(tc.in); got != tc.want {
					t.Errorf("EscapeMDInline(%q) = %q, want %q", tc.in, got, tc.want)
				}
			})
		}
	})

	t.Run("EscapeMDItemText", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name string
			in   string
			want string
		}{
			{name: "escapes leading hash", in: "  # heading", want: `  \# heading`},
			{name: "keeps mid-line hash", in: "issue #42", want: "issue #42"},
			{name: "preserves inline code spans", in: "keep `a_b <x>` and _em_", want: "keep `a_b <x>` and \\_em\\_"},
			{name: "strips html comments", in: "hi <!-- hidden --> there", want: "hi  there"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				if got := render.EscapeMDItemText(tc.in); got != tc.want {
					t.Errorf("EscapeMDItemText(%q) = %q, want %q", tc.in, got, tc.want)
				}
			})
		}
	})
}

func TestComputeModuleClaimAnchorsMatchesRenderedHeading(t *testing.T) {
	t.Parallel()

	sec := "Core"
	mod := model.ModuleReport{
		SchemaVersion: model.SchemaVersion,
		Slug:          "life",
		Title:         "Life",
		Counts:        model.StatusCounts{Total: 2, Todo: 1, Implemented: 1},
		Claims: []model.ClaimRecord{
			{
				ID:             "LIFE-TODO",
				IDExplicit:     true,
				Title:          "Planned `todo` check",
				DeclaredStatus: model.DeclaredTodo,
				Status:         model.StatusTodo,
				Source:         &model.SourceLocation{Path: "claim_life_test.go"},
				Cases:          []model.CaseRecord{{Status: model.StatusTodo}},
			},
			{
				ID:             "LIFE-DUP",
				IDExplicit:     false,
				Section:        &sec,
				Title:          "Overview",
				DeclaredStatus: model.DeclaredImplemented,
				Status:         model.StatusImplemented,
				Source:         &model.SourceLocation{Path: "claim_life_test.go"},
				Cases:          []model.CaseRecord{{Status: model.StatusImplemented}},
			},
		},
	}
	anchors := render.ComputeModuleClaimAnchors(mod)
	if got := anchors["LIFE-TODO"]; got != "life-todo-planned-todo-check" {
		t.Errorf("LIFE-TODO anchor = %q, want %q", got, "life-todo-planned-todo-check")
	}
	if got := anchors["LIFE-DUP"]; got != "overview-1" {
		t.Errorf("LIFE-DUP anchor = %q, want %q", got, "overview-1")
	}
	md := render.RenderModuleMarkdown(mod, "/repo", "/repo/claims", nil)
	if !strings.Contains(md, "(#life-todo-planned-todo-check)") || !strings.Contains(md, "(#overview-1)") {
		t.Fatalf("rendered markdown missing matching anchors:\n%s", md)
	}
}

func TestRenderParametrizedCaseNameColumnAndLabels(t *testing.T) {
	t.Parallel()

	t.Run("mixed named and unnamed cases show Case column and prefer name in details", func(t *testing.T) {
		t.Parallel()
		mod := model.ModuleReport{
			SchemaVersion: model.SchemaVersion,
			Slug:          "named",
			Title:         "Named",
			Counts:        model.StatusCounts{Total: 1, Implemented: 1},
			Claims: []model.ClaimRecord{
				{
					ID:              "NM-1",
					IDExplicit:      true,
					IsParameterized: true,
					Title:           "Named matrix",
					DeclaredStatus:  model.DeclaredImplemented,
					Status:          model.StatusImplemented,
					Source:          &model.SourceLocation{Path: "claim_named_test.go"},
					Cases: []model.CaseRecord{
						{
							CaseID: "admin-allowed",
							Params: map[string]any{"role": "admin"},
							Status: model.StatusImplemented,
							Steps:  []model.StepRecord{{Status: model.StepPassed, Title: "Admin step"}},
						},
						{
							Params: map[string]any{"role": "guest"},
							Status: model.StatusImplemented,
							Steps:  []model.StepRecord{{Status: model.StepPassed, Title: "Guest step"}},
						},
					},
				},
			},
		}
		md := render.RenderModuleMarkdown(mod, "/repo", "/repo/claims", nil)
		for _, want := range []string{
			"| Case          | role    | Status",
			"| admin-allowed | `admin` | [implemented] |",
			"|               | `guest` | [implemented] |",
			"Case `admin-allowed`:",
			"Case `role=guest`:",
		} {
			if !strings.Contains(md, want) {
				t.Errorf("missing %q in markdown:\n%s", want, md)
			}
		}
	})

	t.Run("single named case without params renders Case table", func(t *testing.T) {
		t.Parallel()
		mod := model.ModuleReport{
			SchemaVersion: model.SchemaVersion,
			Slug:          "single",
			Title:         "Single",
			Counts:        model.StatusCounts{Total: 1, Implemented: 1},
			Claims: []model.ClaimRecord{
				{
					ID:             "SN-1",
					IDExplicit:     true,
					Title:          "Single named case",
					DeclaredStatus: model.DeclaredImplemented,
					Status:         model.StatusImplemented,
					Source:         &model.SourceLocation{Path: "claim_single_test.go"},
					Cases: []model.CaseRecord{
						{CaseID: "smoke", Status: model.StatusImplemented},
					},
				},
			},
		}
		md := render.RenderModuleMarkdown(mod, "/repo", "/repo/claims", nil)
		if !strings.Contains(md, "| Case  | Status") || !strings.Contains(md, "| smoke | [implemented] |") {
			t.Fatalf("expected Case table for single named case:\n%s", md)
		}
	})

	t.Run("unnamed cases omit Case column", func(t *testing.T) {
		t.Parallel()
		mod := model.ModuleReport{
			SchemaVersion: model.SchemaVersion,
			Slug:          "anon",
			Title:         "Anon",
			Counts:        model.StatusCounts{Total: 1, Implemented: 1},
			Claims: []model.ClaimRecord{
				{
					ID:              "AN-1",
					IDExplicit:      true,
					IsParameterized: true,
					Title:           "Anon matrix",
					DeclaredStatus:  model.DeclaredImplemented,
					Status:          model.StatusImplemented,
					Source:          &model.SourceLocation{Path: "claim_anon_test.go"},
					Cases: []model.CaseRecord{
						{Params: map[string]any{"x": 1}, Status: model.StatusImplemented},
					},
				},
			},
		}
		md := render.RenderModuleMarkdown(mod, "/repo", "/repo/claims", nil)
		if strings.Contains(md, "| Case") {
			t.Fatalf("expected Case column to be omitted for unnamed cases:\n%s", md)
		}
	})
}

func TestRenderOverviewColumnsAndCompactFooter(t *testing.T) {
	t.Parallel()

	secA := "Alpha"
	secB := "Beta"

	t.Run("single section hides Section column and footer omits missing Source and Tags", func(t *testing.T) {
		t.Parallel()
		mod := model.ModuleReport{
			SchemaVersion: model.SchemaVersion,
			Slug:          "one",
			Title:         "One",
			Counts:        model.StatusCounts{Total: 2, Implemented: 2},
			Claims: []model.ClaimRecord{
				{ID: "O-1", IDExplicit: true, Section: &secA, Title: "First", DeclaredStatus: model.DeclaredImplemented, Status: model.StatusImplemented, Cases: []model.CaseRecord{{Status: model.StatusImplemented}}},
				{ID: "O-2", IDExplicit: true, Title: "Second", DeclaredStatus: model.DeclaredImplemented, Status: model.StatusImplemented, Cases: []model.CaseRecord{{Status: model.StatusImplemented}}},
			},
		}
		md := render.RenderModuleMarkdown(mod, "/repo", "/repo/claims", nil)
		_, overview, _ := strings.Cut(md, "## Overview\n\n")
		header, _, _ := strings.Cut(overview, "\n")
		if strings.Contains(header, "Section") {
			t.Fatalf("expected Section column hidden when < 2 distinct sections, got %q", header)
		}
		if !strings.Contains(md, "\nMetadata:\n\n- Status: [implemented]\n") || strings.Contains(md, "- Source:") || strings.Contains(md, "- Tags:") {
			t.Fatalf("expected Metadata block with bare Status without Source/Tags:\n%s", md)
		}
	})

	t.Run("two distinct sections show Section column and mixed IDs preserve anchors", func(t *testing.T) {
		t.Parallel()
		mod := model.ModuleReport{
			SchemaVersion: model.SchemaVersion,
			Slug:          "two",
			Title:         "Two",
			Counts:        model.StatusCounts{Total: 2, Implemented: 2},
			Claims: []model.ClaimRecord{
				{ID: "T-1", IDExplicit: true, Section: &secA, Title: "Explicit", DeclaredStatus: model.DeclaredImplemented, Status: model.StatusImplemented, Source: &model.SourceLocation{Path: "claim_two_test.go"}, Cases: []model.CaseRecord{{Status: model.StatusImplemented}}},
				{ID: "TWO-DER", IDExplicit: false, Section: &secB, Title: "Derived", DeclaredStatus: model.DeclaredImplemented, Status: model.StatusImplemented, Source: &model.SourceLocation{Path: "claim_two_test.go"}, Tags: []string{"t"}, Cases: []model.CaseRecord{{Status: model.StatusImplemented}}},
			},
		}
		md := render.RenderModuleMarkdown(mod, "/repo", "/repo/claims", nil)
		for _, want := range []string{
			"| Status        | Section | ID",
			"| [implemented] | Alpha   | [T-1](#t-1-explicit) | Explicit            |",
			"| [implemented] | Beta    |                      | [Derived](#derived) |",
			"Metadata:\n\n- Status: [implemented]\n- Source: [`claim_two_test.go`](../claim_two_test.go)\n- Tags: `t`",
		} {
			if !strings.Contains(md, want) {
				t.Errorf("missing %q in markdown:\n%s", want, md)
			}
		}
	})

	t.Run("all derived IDs omit ID column", func(t *testing.T) {
		t.Parallel()
		mod := model.ModuleReport{
			SchemaVersion: model.SchemaVersion,
			Slug:          "der",
			Title:         "Der",
			Counts:        model.StatusCounts{Total: 1, Implemented: 1},
			Claims: []model.ClaimRecord{
				{ID: "DER-1", IDExplicit: false, Title: "Derived only", DeclaredStatus: model.DeclaredImplemented, Status: model.StatusImplemented, Source: &model.SourceLocation{Path: "claim_der_test.go"}, Cases: []model.CaseRecord{{Status: model.StatusImplemented}}},
			},
		}
		md := render.RenderModuleMarkdown(mod, "/repo", "/repo/claims", nil)
		_, overview, _ := strings.Cut(md, "## Overview\n\n")
		header, _, _ := strings.Cut(overview, "\n")
		if strings.Contains(header, "| ID") {
			t.Fatalf("expected ID column omitted when no explicit IDs, got %q", header)
		}
		if !strings.Contains(overview, "[Derived only](#derived-only)") {
			t.Fatalf("expected Title link in derived-only overview:\n%s", overview)
		}
	})
}

func TestRenderTableBoundsWideAndLargeParamCells(t *testing.T) {
	t.Parallel()

	// 100 cases with 16 disjoint keys each -> 1600 columns; compact fallback keeps output small.
	cases := make([]model.CaseRecord, 100)
	for i := range cases {
		params := make(map[string]any, 16)
		for j := range 16 {
			params[strings.Repeat("k", 20)+string(rune('a'+i%26))+string(rune('a'+j))] = i*16 + j
		}
		cases[i] = model.CaseRecord{
			CaseID: "case",
			Params: params,
			Status: model.StatusImplemented,
		}
	}
	// Also test composite param truncation.
	largeList := make([]any, 32)
	for i := range largeList {
		largeList[i] = strings.Repeat("v", 30)
	}
	cases[0].Params["big"] = largeList

	mod := model.ModuleReport{
		SchemaVersion: model.SchemaVersion,
		Slug:          "wide",
		Title:         "Wide",
		Counts:        model.StatusCounts{Total: 1, Implemented: 1},
		Claims: []model.ClaimRecord{
			{
				ID:              "WIDE-1",
				IDExplicit:      true,
				IsParameterized: true,
				Title:           "Wide matrix",
				DeclaredStatus:  model.DeclaredImplemented,
				Status:          model.StatusImplemented,
				Cases:           cases,
			},
		},
	}
	md := render.RenderModuleMarkdown(mod, "/repo", "/repo/claims", nil)
	if !strings.Contains(md, sanitize.TruncationMarker) {
		t.Fatal("expected large composite param cell to truncate with TruncationMarker")
	}
	if len(md) > 2<<20 {
		t.Fatalf("wide matrix Markdown grew unexpectedly large: %d bytes", len(md))
	}
}

func TestRenderDiagramsMarkdownSanitizesAdversarialMermaidLabels(t *testing.T) {
	t.Parallel()

	group := model.DiagramGroup{
		Slug:  "hostile",
		Title: "Hostile",
		Kinds: []string{"boundaries", "entities", "packages", "sequences", "states"},
		Boundaries: []model.BoundaryFact{
			{
				Kind:      model.BoundaryKindInbound,
				Name:      `API | "x"; %%{init:{}}%%`,
				Peer:      `Client <script>`,
				Transport: "HTTP",
				Rules:     []model.VerifiedRule{{Kind: model.RuleKindAccept, Label: "accepts valid request"}},
			},
			{
				Kind:      model.BoundaryKindOutbound,
				Name:      "Webhook",
				Peer:      `Client <script>`,
				Transport: "HTTP",
				Rules:     []model.VerifiedRule{{Kind: model.RuleKindAccept, Label: "delivers event"}},
			},
			{
				Kind:      model.BoundaryKindStore,
				Name:      "Store",
				Peer:      "Postgres",
				Transport: "SQL",
				Rules:     []model.VerifiedRule{{Kind: model.RuleKindReject, Label: "rejects bad row"}},
			},
		},
		Packages: []model.PackagesFact{
			{
				Title: `Arch "x"; %%{init:{'theme':'dark'}}%% <script>alert(1)</script><!-- hidden -->`,
				Packages: []model.PackageInfo{
					{Path: ".", Layer: 2, LayerName: "Root"},
					{Path: "internal/a-b", Layer: 1, LayerName: "Mid"},
					{Path: "internal/a_b", Layer: 1, LayerName: "Mid"},
					{Path: "subgraph", Layer: 0, LayerName: "Reserved"},
				},
				ReducedEdges: []model.PackageEdge{
					{From: ".", To: "internal/a-b"},
					{From: ".", To: "internal/a_b"},
					{From: "internal/a-b", To: "subgraph"},
				},
			},
		},
		Entities: []model.EntityFact{
			{
				Name:      "Record",
				Namespace: "domain",
				Attributes: []model.EntityAttribute{
					{Name: "123-bad", Type: "string"},
				},
				Relationships: []model.EntityRelationship{
					{From: "Record", To: "Address", Label: "billing_address", Optional: true},
					{From: "Record", To: "ExternalAccount", Label: "account", ForeignKey: true},
				},
			},
		},
		States: []model.StateFact{
			{
				Name: "Mode",
				Transitions: []model.StateTransition{
					{From: "end", Trigger: `go; %%{init:{}}%% <script>`, To: "subgraph"},
					{From: "###", Trigger: "<>", To: "a_b"},
				},
			},
		},
		Sequences: []model.SequenceFact{
			{
				Title: `Seq "1"; %%{init:{}}%% <img src=x>`,
				Messages: []model.SequenceMessage{
					{From: "loop", Kind: model.MessageKindCall, Label: "POST /x; <!-- c -->`tick` %%{init:{}}%%", To: "actor"},
					{From: "actor", Kind: model.MessageKindReturn, Label: "###", To: "loop"},
					{From: "loop", Kind: model.MessageKindCall, Label: "GET /fail", To: "actor"},
					{From: "actor", Kind: model.MessageKindReturn, Label: "500", Status: string(model.StepFailed), To: "loop"},
				},
				OmittedMessages: 2,
			},
		},
	}

	group.System = "HostileApp"
	groupMD := render.RenderDiagramGroupMarkdown(group, "/repo", "/repo/claims", nil, true)
	reqMD := render.RenderRequirementsMarkdown(model.RequirementsFact{
		Title: `Reqs "x"; %%{init:{}}%% <script>alert(1)</script><!-- hidden -->`,
		Modules: []model.RequirementModule{
			{Slug: "auth", Title: "AUTH-1"},
			{Slug: "core", Title: `Core "Mod"; %%{init:{}}%%`},
		},
		Requirements: []model.RequirementNode{
			{ID: "AUTH-1", ModuleSlug: "auth", Status: model.StatusImplemented, Title: `Auth "ok"; <script><!-- hidden -->`, Requires: []string{"CORE-1"}},
			{ID: "AUTH-TODO", ModuleSlug: "auth", Status: model.StatusTodo, Title: "Pending auth check", Requires: []string{"AUTH-1"}},
			{ID: "CORE-1", ModuleSlug: "core", Status: model.StatusImplemented, Title: `Core "1" %%{init:{}}%%`},
		},
	}, nil, true)

	blocks := render.ExtractMermaidBlocks(groupMD)
	reqBlocks := render.ExtractMermaidBlocks(reqMD)
	if len(blocks) != 5 || len(reqBlocks) != 1 {
		t.Fatalf("got %d group blocks and %d req blocks, want 5 and 1:\n%s", len(blocks), len(reqBlocks), groupMD)
	}
	blockMap := map[string]string{
		"boundaries":   blocks[0],
		"packages":     blocks[1],
		"requirements": reqBlocks[0],
		"entities":     blocks[2],
		"states":       blocks[3],
		"sequence":     blocks[4],
	}
	for name, content := range blockMap {
		for _, forbidden := range []string{"```", "<script>", "<!--", "hidden", "%%"} {
			if strings.Contains(content, forbidden) {
				t.Fatalf("%s block leaked %q:\n%s", name, forbidden, content)
			}
		}
	}
	// Boundaries diagram uses configured system name, cylinder store, and merges bidirectional peers into one node.
	if !strings.Contains(blockMap["boundaries"], "flowchart LR") || !strings.Contains(blockMap["boundaries"], `system["HostileApp"]`) || !strings.Contains(blockMap["boundaries"], `[("Postgres")]`) {
		t.Fatalf("boundaries block missing LR custom system or cylinder store:\n%s", blockMap["boundaries"])
	}
	if strings.Count(blockMap["boundaries"], `["Client script"]`) != 1 {
		t.Fatalf("boundaries block should merge bidirectional peer into 1 node:\n%s", blockMap["boundaries"])
	}
	pkgMMD := blockMap["packages"]
	for _, want := range []string{
		`root_pkg["L2: root (.)"]`,
		`internal_a_b["L1: internal/a-b"]`,
		`internal_a_b_2["L1: internal/a_b"]`,
		`subgraph_node["L0: subgraph"]`,
		`internal_a_b --> subgraph_node`,
	} {
		if !strings.Contains(pkgMMD, want) {
			t.Fatalf("packages diagram missing %q:\n%s", want, pkgMMD)
		}
	}
	if strings.Contains(pkgMMD, "subgraph layer_") {
		t.Fatalf("packages diagram should use flat layer-labeled nodes instead of TB subgraphs:\n%s", pkgMMD)
	}
	entityMMD := blockMap["entities"]
	for _, want := range []string{
		"string f_123_bad",
		`Record ||..o| Address : "billing_address"`,
		`Record }o..|| ExternalAccount : "account"`,
	} {
		if !strings.Contains(entityMMD, want) {
			t.Fatalf("entities diagram missing %q:\n%s", want, entityMMD)
		}
	}
	if strings.Contains(entityMMD, "ExternalAccount account") {
		t.Fatalf("entities diagram leaked duplicate attribute:\n%s", entityMMD)
	}
	seqMMD := blockMap["sequence"]
	for _, want := range []string{
		"participant loop_node as loop",
		"participant actor_node as actor",
		"loop_node->>+actor_node:",
		"actor_node-->>loop_node: message",
		"actor_node--xloop_node: 500",
		"deactivate actor_node",
	} {
		if !strings.Contains(seqMMD, want) {
			t.Fatalf("sequence diagram missing %q:\n%s", want, seqMMD)
		}
	}
	if !strings.Contains(groupMD, "\nMetadata:\n\n- Packages:") || !strings.Contains(groupMD, "- Omitted: 2") {
		t.Fatalf("group markdown missing Metadata blocks or Omitted message count:\n%s", groupMD)
	}
	validateMermaidWithCLI(t, blockMap)
}

func TestRenderIndexMarkdownWithDiagramsLinksWithoutDuplication(t *testing.T) {
	t.Parallel()

	idx := model.IndexReport{
		SchemaVersion: model.SchemaVersion,
		Markdown:      true,
		DiagramsJSON:  "json/diagrams.json",
		Counts:        model.StatusCounts{Total: 1, Implemented: 1},
		Modules: []model.ModuleSummary{
			{Slug: "arch", Title: "Arch", JSON: "json/arch.json", Markdown: "arch.md", Counts: model.StatusCounts{Total: 1, Implemented: 1}},
		},
		Diagrams: []model.DiagramSummary{
			{Slug: "packages", Title: "Packages", Claims: 1, Kinds: []string{"packages"}, Markdown: "diagrams/packages.md"},
		},
	}
	diag := &model.DiagramsReport{
		SchemaVersion: model.SchemaVersion,
		Groups: []model.DiagramGroup{
			{
				Slug:  "packages",
				Title: "Packages",
				Kinds: []string{"packages"},
				Packages: []model.PackagesFact{
					{
						Title:      "Package Architecture",
						Packages:   []model.PackageInfo{{Path: ".", Layer: 0, LayerName: "Core", Description: "Core SDK."}},
						Policies:   []string{"zero external dependencies"},
						Provenance: []model.Provenance{{ModuleSlug: "arch", ClaimID: "ARCH-1"}},
					},
				},
			},
		},
	}
	anchors := map[string]map[string]string{
		"arch": {"ARCH-1": "arch-1-core"},
	}

	got := render.RenderIndexMarkdownWithDiagrams(idx, diag, nil, anchors, true, "Order service living specs.")
	if !strings.Contains(got, "Order service living specs.\n\nSee [CONTEXT.md](CONTEXT.md)") {
		t.Fatalf("missing context lead summary in claims/README.md:\n%s", got)
	}
	unsafeLead := render.RenderIndexMarkdownWithDiagrams(idx, diag, nil, anchors, true, "<!--x-->~~~mermaid")
	if strings.Contains(unsafeLead, "~~~mermaid") {
		t.Fatalf("active fence leaked into claims/README.md lead summary:\n%s", unsafeLead)
	}
	if strings.Contains(got, "```mermaid") {
		t.Fatalf("README must link to diagrams/<group>.md without duplicating Mermaid fences:\n%s", got)
	}
	for _, want := range []string{
		"## Diagrams",
		"| Group",
		"| Claims |",
		"[Packages](diagrams/packages.md)",
		"`packages`",
		"1 package, 0 imports, 1 policy",
		"|      1 |",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("README missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "[ARCH-1](arch.md#arch-1-core)") {
		t.Fatalf("README diagrams table should use compact Claims counts instead of inline provenance links:\n%s", got)
	}
}

func validateMermaidWithCLI(t *testing.T, files map[string]string) {
	t.Helper()
	mermaidBin, err := exec.LookPath("mermaid")
	if err != nil {
		t.Skip("mermaid CLI not found in PATH")
	}
	for name, src := range files {
		cmd := exec.CommandContext(t.Context(), mermaidBin, "render", "--format", "svg", "--warnings")
		cmd.Stdin = strings.NewReader(src)
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		if runErr := cmd.Run(); runErr != nil {
			t.Fatalf("mermaid render failed for %s: %v\nstderr:\n%s\nsource:\n%s", name, runErr, errBuf.String(), src)
		}
		if warn := strings.TrimSpace(errBuf.String()); warn != "" {
			t.Fatalf("mermaid render emitted warnings for %s:\n%s\nsource:\n%s", name, warn, src)
		}
		if !strings.Contains(outBuf.String(), "<svg") {
			t.Fatalf("mermaid render did not emit SVG for %s", name)
		}
	}
}

func TestCommittedDiagramsPassMermaidCLI(t *testing.T) {
	t.Parallel()

	claimsDir := filepath.Join("..", "..", "claims")
	diagPaths, err := filepath.Glob(filepath.Join(claimsDir, "diagrams", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	modPaths, err := filepath.Glob(filepath.Join(claimsDir, "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	mdPaths := slices.Concat(diagPaths, modPaths)
	if len(mdPaths) == 0 {
		t.Fatalf("no markdown files found under %s", claimsDir)
	}

	files := make(map[string]string)
	for _, p := range mdPaths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		blocks := render.ExtractMermaidBlocks(string(raw))
		for i, blk := range blocks {
			rel, _ := filepath.Rel(claimsDir, p)
			files[filepath.ToSlash(rel)+"#block-"+strconv.Itoa(i+1)] = blk
		}
	}
	if len(files) == 0 {
		t.Fatalf("no mermaid blocks found across %v", mdPaths)
	}
	validateMermaidWithCLI(t, files)
}

func TestRenderIndexAndDiagramsMarkdownWithAllViewDetails(t *testing.T) {
	t.Parallel()

	prov := []model.Provenance{{ModuleSlug: "orders", ClaimID: "ORD-1", Source: &model.SourceLocation{Path: "claim_orders_test.go"}}}
	idx := model.IndexReport{
		SchemaVersion: model.SchemaVersion,
		Markdown:      true,
		DiagramsJSON:  "json/diagrams.json",
		Counts:        model.StatusCounts{Total: 1, Implemented: 1},
		Modules: []model.ModuleSummary{
			{Slug: "orders", Title: "Orders", JSON: "json/orders.json", Markdown: "orders.md", Counts: model.StatusCounts{Total: 1, Implemented: 1}},
		},
	}
	group := model.DiagramGroup{
		Slug:  "orders",
		Title: "Orders",
		Kinds: []string{"boundaries", "entities", "sequences", "states"},
		Boundaries: []model.BoundaryFact{
			{
				Kind:         model.BoundaryKindInbound,
				Name:         "Orders API",
				Peer:         "Client",
				Transport:    "HTTP",
				Capabilities: []string{"POST /orders"},
				Rules:        []model.VerifiedRule{{Kind: model.RuleKindAccept, Label: "creates order"}},
				Provenance:   prov,
			},
		},
		Entities: []model.EntityFact{
			{
				Name:        "User",
				Description: "Customer account.",
				Attributes:  []model.EntityAttribute{{Name: "id", Type: "string", Keys: []string{"PK"}}},
				Provenance:  prov,
			},
			{
				Name: "Order",
				Attributes: []model.EntityAttribute{
					{Name: "id", Type: "string", Keys: []string{"PK"}},
					{Name: "user_id", Type: "string", Keys: []string{"FK"}},
				},
				Relationships: []model.EntityRelationship{
					{From: "Order", FromField: "user_id", To: "User", Label: "owner", TargetField: "id", Optional: true},
					{From: "Order", FromField: "user_id", To: "User", Label: "watchers", TargetField: "id", Many: true},
					{From: "Order", FromField: "user_id", To: "User", Label: "creator", TargetField: "id"},
				},
				Constraints: []model.EntityConstraintFact{{Kind: model.RuleKindReject, Label: "blank id", Fields: []string{"id"}, Key: "PK"}},
				Provenance:  prov,
			},
			{
				Name: "UserProfile",
				Attributes: []model.EntityAttribute{
					{Name: "user_id", Type: "string", Keys: []string{"FK", "PK"}},
				},
				Relationships: []model.EntityRelationship{
					{From: "UserProfile", FromField: "user_id", To: "User", Label: "extends", TargetField: "id", ForeignKey: true},
				},
				Constraints: []model.EntityConstraintFact{{Kind: model.RuleKindReject, Label: "dup user_id", Fields: []string{"user_id"}, Key: "PK"}},
				Provenance:  prov,
			},
			{
				Name: "UserBadge",
				Attributes: []model.EntityAttribute{
					{Name: "id", Type: "string", Keys: []string{"PK"}},
					{Name: "user_id", Type: "string", Keys: []string{"FK", "UK"}, Nullable: true},
				},
				Relationships: []model.EntityRelationship{
					{From: "UserBadge", FromField: "user_id", To: "User", Label: "assigned to", TargetField: "id", ForeignKey: true, Optional: true},
				},
				Constraints: []model.EntityConstraintFact{{Kind: model.RuleKindReject, Label: "dup badge user", Fields: []string{"user_id"}, Key: "UK"}},
				Provenance:  prov,
			},
			{
				Name: "TeamMember",
				Attributes: []model.EntityAttribute{
					{Name: "team_id", Type: "string", Keys: []string{"PK"}},
					{Name: "user_id", Type: "string", Keys: []string{"FK", "PK"}},
				},
				Relationships: []model.EntityRelationship{
					{From: "TeamMember", FromField: "user_id", To: "User", Label: "member", TargetField: "id", ForeignKey: true},
				},
				Constraints: []model.EntityConstraintFact{{Kind: model.RuleKindReject, Label: "dup membership", Fields: []string{"team_id", "user_id"}, Key: "PK"}},
				Provenance:  prov,
			},
		},
		States: []model.StateFact{
			{
				Name:            "Status",
				UnreachedStates: []string{"cancelled"},
				Transitions: []model.StateTransition{
					{From: "[*]", Trigger: "create", To: "draft", Provenance: prov},
					{From: "draft", Trigger: "pay", To: "paid", Provenance: prov},
					{From: "paid", Trigger: "cancel", To: "paid", Rejected: true, Provenance: prov},
					{From: "paid", Trigger: "archive", To: "[*]", Terminal: true, Provenance: prov},
				},
				Provenance: prov,
			},
		},
		Sequences: []model.SequenceFact{
			{
				Title: "Checkout",
				Messages: []model.SequenceMessage{
					{From: "Client", Kind: model.MessageKindCall, Label: "POST /orders", To: "API"},
					{From: "API", Kind: model.MessageKindReturn, Label: "500", Status: string(model.StepFailed), To: "Client"},
				},
				Provenance: prov,
			},
		},
	}
	group.System = "OrderApp"
	diag := &model.DiagramsReport{
		SchemaVersion: model.SchemaVersion,
		Groups:        []model.DiagramGroup{group},
	}
	anchors := map[string]map[string]string{"orders": {"ORD-1": "ord-1-checkout"}}
	readme := render.RenderIndexMarkdownWithDiagrams(idx, diag, nil, anchors, false, "")
	if strings.Contains(readme, "```mermaid") {
		t.Fatalf("README must not duplicate Mermaid blocks:\n%s", readme)
	}
	for _, want := range []string{
		"[Orders](diagrams/orders.md)",
		"1 boundary, 5 entities, 4 constraints, 1 state diagram (3 transitions, 1 rejected guard, 1 unreached state), 1 sequence (2 messages)",
	} {
		if !strings.Contains(readme, want) {
			t.Fatalf("README missing %q:\n%s", want, readme)
		}
	}

	groupMD := render.RenderDiagramGroupMarkdown(group, "/repo", "/repo/claims", anchors, true)
	for _, want := range []string{
		"# Orders",
		"[Claims](../README.md)",
		"[CONTEXT.md](../CONTEXT.md)",
		`system["OrderApp"]`,
		"[ORD-1](../orders.md#ord-1-checkout)",
		"[`claim_orders_test.go`](../../claim_orders_test.go)",
		"### Verified Rules",
		"### Verified Constraints",
		"Unreached declared states: `cancelled`",
		"rejected (unchanged)",
		"terminal",
		"- Errors observed: 1",
		"participant Client",
		`Order }o..o| User : "owner (id)"`,
		`Order }o..o{ User : "watchers (id)"`,
		`Order }o..|| User : "creator (id)"`,
		`UserProfile |o..|| User : "extends (id)"`,
		`UserBadge |o..o| User : "assigned to (id)"`,
		`TeamMember }o..|| User : "member (id)"`,
	} {
		if !strings.Contains(groupMD, want) {
			t.Fatalf("diagrams/orders.md missing %q:\n%s", want, groupMD)
		}
	}
	if strings.Contains(groupMD, "| [ORD-1](../orders.md#ord-1-checkout) ([`claim_orders_test.go`](../../claim_orders_test.go)) |") {
		t.Fatalf("table Proven by cell should omit redundant source file suffix:\n%s", groupMD)
	}
	if strings.Contains(groupMD, "participant Client as Client") {
		t.Fatalf("diagrams/orders.md emitted redundant participant alias:\n%s", groupMD)
	}
	blocks := render.ExtractMermaidBlocks(groupMD)
	if len(blocks) != 4 {
		t.Fatalf("got %d mermaid blocks in diagrams/orders.md, want 4", len(blocks))
	}
	blockMap := make(map[string]string, len(blocks))
	for i, blk := range blocks {
		blockMap["block-"+strconv.Itoa(i+1)] = blk
	}
	validateMermaidWithCLI(t, blockMap)

	// RenderDiffMarkdown escapes hostile HTML in Title, Status, and Detail cleanly, and renders ClaimsChanged + Detail column.
	diffMD := render.RenderDiffMarkdown(model.SemanticDiff{
		HasChanges: true,
		ClaimsAdded: []model.ClaimDiffEntry{
			{ModuleSlug: "orders", ID: "ORD-2", Status: model.ClaimStatus("implemented](javascript:alert(1))<script>"), Title: "Pay <script>alert(1)</script>"},
		},
		ClaimsChanged: []model.ClaimDiffEntry{
			{ModuleSlug: "orders", ID: "ORD-1", Status: model.StatusImplemented, Title: "Checkout", Detail: "title, tags (+1)"},
		},
		DiagramChanges: []model.DiagramChange{
			{Action: "changed", Group: "orders", Kind: "entities", Item: "Order", Detail: "attributes (+1)"},
		},
	})
	for _, want := range []string{"## Claims", "**Added**", "**Changed**", "title, tags (+1)", "## Diagrams", "| Detail", "attributes (+1)", `implemented\](`} {
		if !strings.Contains(diffMD, want) {
			t.Fatalf("RenderDiffMarkdown missing %q:\n%s", want, diffMD)
		}
	}
	if strings.Contains(diffMD, "<script>") {
		t.Fatalf("RenderDiffMarkdown leaked raw script tag:\n%s", diffMD)
	}
}

func TestRenderIndentedFenceEscapeAndOpenItemsBeforeDiagrams(t *testing.T) {
	t.Parallel()

	// Lazy-list lines starting with | or [ref]: followed by a blank line and 4/5-space fences
	// must never emit unescaped ~~~mermaid/~~~html fences or unescaped indented headings.
	mod := model.ModuleReport{
		SchemaVersion: model.SchemaVersion,
		Slug:          "esc",
		Title:         "Escape",
		Counts:        model.StatusCounts{Total: 1, Implemented: 1},
		Claims: []model.ClaimRecord{
			{
				ID:             "ESC-1",
				IDExplicit:     true,
				Title:          "List fence hardening",
				DeclaredStatus: model.DeclaredImplemented,
				Status:         model.StatusImplemented,
				Summary:        "- list item\n| lazy line\n\n    ~~~mermaid\n    flowchart LR\n      A-->B\n    ~~~\n\n- second item\n[ref]: https://example.com\n\n     # Injected Heading\n     ~~~html\n     <script>alert(1)</script>\n     ~~~\n\n-   third item\n# pre-escaped lazy line\n\n    # Injected Lazy Heading",
				Cases:          []model.CaseRecord{{Status: model.StatusImplemented}},
			},
		},
	}
	md := render.RenderModuleMarkdown(mod, "/repo", "/repo/claims", nil)
	for _, bad := range []string{"~~~mermaid", "~~~html", "<script>alert(1)</script>", "\n     # Injected Heading", "\n    # Injected Lazy Heading"} {
		if strings.Contains(md, bad) {
			t.Fatalf("rendered markdown leaked %q:\n%s", bad, md)
		}
	}

	// Open Items must appear ABOVE Diagrams in claims/README.md.
	reason := "wip"
	idx := model.IndexReport{
		SchemaVersion: model.SchemaVersion,
		Markdown:      true,
		DiagramsJSON:  "json/diagrams.json",
		Counts:        model.StatusCounts{Total: 2, Implemented: 1, Todo: 1},
		Modules: []model.ModuleSummary{
			{Slug: "esc", Title: "Escape", JSON: "json/esc.json", Markdown: "esc.md", Counts: model.StatusCounts{Total: 2, Implemented: 1, Todo: 1}},
		},
		OpenItems: []model.OpenItem{
			{ID: "ESC-TODO", IDExplicit: true, ModuleSlug: "esc", ModuleTitle: "Escape", Status: model.StatusTodo, Title: "Pending", Reason: &reason},
		},
		Diagrams: []model.DiagramSummary{
			{Slug: "sys", Title: "System", Claims: 1, Kinds: []string{"boundaries"}, Markdown: "diagrams/sys.md"},
		},
	}
	diag := &model.DiagramsReport{
		SchemaVersion: model.SchemaVersion,
		Groups: []model.DiagramGroup{
			{
				Slug:  "sys",
				Title: "System",
				Kinds: []string{"boundaries"},
				Boundaries: []model.BoundaryFact{
					{Kind: model.BoundaryKindInbound, Name: "CLI", Peer: "User", Transport: "CLI", Rules: []model.VerifiedRule{{Kind: model.RuleKindAccept, Label: "ok"}}},
				},
			},
		},
	}
	readme := render.RenderIndexMarkdownWithDiagrams(idx, diag, nil, nil, false, "")
	openPos := strings.Index(readme, "## Open Items")
	diagPos := strings.Index(readme, "## Diagrams")
	if openPos < 0 || diagPos < 0 || openPos >= diagPos {
		t.Fatalf("expected ## Open Items before ## Diagrams in README (open=%d diag=%d):\n%s", openPos, diagPos, readme)
	}

	// Layerless AllowOnlyEdges renders "Allowed edges:" and omits the Layer table column,
	// while layered LayerExceptions renders "Allowed edge exceptions:" and keeps the Layer column.
	pkgGroup := model.DiagramGroup{
		Slug:  "pkgs",
		Title: "Packages",
		Kinds: []string{model.KindPackages},
		Packages: []model.PackagesFact{
			{
				Title:        "Flat Allowlist",
				Packages:     []model.PackageInfo{{Path: "a", Description: "Pkg A."}, {Path: "b", Description: "Pkg B."}},
				DirectEdges:  []model.PackageEdge{{From: "a", To: "b"}},
				ReducedEdges: []model.PackageEdge{{From: "a", To: "b"}},
				AllowedEdges: []model.PackageEdge{{From: "a", To: "b"}},
			},
			{
				Title:           "Layered With Exception",
				Packages:        []model.PackageInfo{{Path: "app", Layer: 1, LayerName: "App"}, {Path: "legacy", Layer: 0, LayerName: "Legacy"}},
				DirectEdges:     []model.PackageEdge{{From: "legacy", To: "app"}},
				ReducedEdges:    []model.PackageEdge{{From: "legacy", To: "app"}},
				LayerExceptions: []model.PackageEdge{{From: "legacy", To: "app"}},
			},
		},
	}
	pkgMD := render.RenderDiagramGroupMarkdown(pkgGroup, "/repo", "/repo/claims", nil, false)
	for _, want := range []string{
		"- Allowed edges: `a -> b`",
		"| Package | Description |",
		"- Allowed edge exceptions: `legacy -> app`",
		"| Layer       | Package  | Description |",
	} {
		if !strings.Contains(pkgMD, want) {
			t.Fatalf("diagrams/pkgs.md missing %q:\n%s", want, pkgMD)
		}
	}
	flatPart, layeredPart, found := strings.Cut(pkgMD, "## Layered With Exception")
	if !found {
		t.Fatalf("missing layered section in:\n%s", pkgMD)
	}
	if strings.Contains(flatPart, "| Layer") || strings.Contains(flatPart, "Allowed edge exceptions") {
		t.Fatalf("flat allowlist section unexpectedly emitted Layer column or exception wording:\n%s", flatPart)
	}
	if strings.Contains(layeredPart, "- Allowed edges:") {
		t.Fatalf("layered section unexpectedly emitted Allowed edges wording:\n%s", layeredPart)
	}
}

func TestRenderRequirementsMermaidAndCrossModuleLinks(t *testing.T) {
	t.Parallel()

	rf := model.RequirementsFact{
		Title: "Claim Requirements",
		Modules: []model.RequirementModule{
			{Slug: "api", Title: "API"},
			{Slug: "core", Title: "CORE-1"},
		},
		Requirements: []model.RequirementNode{
			{ID: "API-1", ModuleSlug: "api", Status: model.StatusImplemented, Title: "Serves requests", Requires: []string{"CORE-1"}},
			{ID: "API-TODO", ModuleSlug: "api", Status: model.StatusTodo, Title: "Streams updates", Requires: []string{"API-1"}},
			{ID: "API-SKIP", ModuleSlug: "api", Status: model.StatusSkipped, Title: "Optional feature"},
			{ID: "CORE-1", ModuleSlug: "core", Status: model.StatusImplemented, Title: "Validates input"},
		},
	}
	mods := []model.ModuleReport{
		{
			SchemaVersion: model.SchemaVersion,
			Slug:          "api",
			Title:         "API",
			Claims: []model.ClaimRecord{
				{ID: "API-1", IDExplicit: true, Title: "Serves requests", DeclaredStatus: model.DeclaredImplemented, Status: model.StatusImplemented, Requires: []string{"CORE-1"}, Cases: []model.CaseRecord{{Status: model.StatusImplemented}}},
				{ID: "API-TODO", IDExplicit: true, Title: "Streams updates", DeclaredStatus: model.DeclaredTodo, Status: model.StatusTodo, Requires: []string{"API-1", "EXT-1"}, Cases: []model.CaseRecord{{Status: model.StatusTodo}}},
				{ID: "API-SKIP", IDExplicit: true, Title: "Optional feature", DeclaredStatus: model.DeclaredSkipped, Status: model.StatusSkipped, Cases: []model.CaseRecord{{Status: model.StatusSkipped}}},
			},
		},
		{
			SchemaVersion: model.SchemaVersion,
			Slug:          "core",
			Title:         "CORE-1",
			Claims: []model.ClaimRecord{
				{ID: "CORE-1", IDExplicit: true, Title: "Validates input", DeclaredStatus: model.DeclaredImplemented, Status: model.StatusImplemented, Cases: []model.CaseRecord{{Status: model.StatusImplemented}}},
			},
		},
	}
	anchors := map[string]map[string]string{
		"api":  render.ComputeModuleClaimAnchors(mods[0]),
		"core": render.ComputeModuleClaimAnchors(mods[1]),
	}
	claimRefs := render.ComputeClaimRefs(mods, anchors)

	// Verify ## Dependencies reserves the heading slug so an auto-ID claim titled "Dependencies" gets #dependencies-1.
	collisionMod := model.ModuleReport{
		Slug:  "dep",
		Title: "Dep",
		Claims: []model.ClaimRecord{
			{ID: "DEP-1", Title: "Base", Status: model.StatusImplemented},
			{ID: "DEP-2", Title: "Dependencies", Status: model.StatusImplemented, Requires: []string{"DEP-1"}},
		},
	}
	collisionAnchors := render.ComputeModuleClaimAnchors(collisionMod)
	if got := collisionAnchors["DEP-2"]; got != "dependencies-1" {
		t.Fatalf("expected Dependencies claim anchor #dependencies-1, got %q", got)
	}

	reqMD := render.RenderRequirementsMarkdown(rf, anchors, true)
	blocks := render.ExtractMermaidBlocks(reqMD)
	if len(blocks) != 1 {
		t.Fatalf("expected 1 mermaid block in requirements.md, got %d:\n%s", len(blocks), reqMD)
	}
	mmd := blocks[0]
	for _, want := range []string{
		"flowchart LR",
		`api["API"]`,
		`core["CORE-1"]`,
		`api -->|"1"| core`,
	} {
		if !strings.Contains(mmd, want) {
			t.Fatalf("requirements overview Mermaid missing %q:\n%s", want, mmd)
		}
	}
	if strings.Contains(mmd, "API-1") || strings.Contains(mmd, "requirementDiagram") {
		t.Fatalf("requirements overview must aggregate by module instead of listing individual claims:\n%s", mmd)
	}
	validateMermaidWithCLI(t, map[string]string{"requirements": mmd})

	for _, want := range []string{
		"- Modules: 2",
		"- Claims: 4 (2 implemented, 1 todo, 1 skipped)",
		"- Dependencies: 2",
		"| Status",
		"| Requires",
		"| Required by",
		"[CORE-1](../core.md#core-1-validates-input)",
		"[API-TODO](../api.md#api-todo-streams-updates)",
	} {
		if !strings.Contains(reqMD, want) {
			t.Fatalf("requirements.md missing %q:\n%s", want, reqMD)
		}
	}

	// Module Markdown renders a compact local dependency graph plus clickable Requires links.
	apiMD := render.RenderModuleMarkdownWithLinks(mods[0], "/repo", "/repo/claims", anchors["api"], nil, claimRefs)
	for _, want := range []string{
		"- Requires: [CORE-1](core.md#core-1-validates-input)",
		"- Requires: [API-1](#api-1-serves-requests), `EXT-1`",
		"## Dependencies",
	} {
		if !strings.Contains(apiMD, want) {
			t.Fatalf("api.md missing %q:\n%s", want, apiMD)
		}
	}
	apiBlocks := render.ExtractMermaidBlocks(apiMD)
	if len(apiBlocks) != 1 {
		t.Fatalf("expected 1 dependency mermaid block in api.md, got %d:\n%s", len(apiBlocks), apiMD)
	}
	for _, want := range []string{
		"flowchart LR",
		`API_1["API-1"]`,
		`API_TODO["[todo] API-TODO"]`,
		`subgraph ext_core["CORE-1"]`,
		`CORE_1(["CORE-1"])`,
		`subgraph ext_unresolved["External"]`,
		`EXT_1(["EXT-1"])`,
		`API_TODO --> API_1`,
		`API_1 -.-> CORE_1`,
		`API_TODO -.-> EXT_1`,
		`style API_TODO fill:none,stroke-dasharray:5 3`,
	} {
		if !strings.Contains(apiBlocks[0], want) {
			t.Fatalf("api.md Dependencies Mermaid missing %q:\n%s", want, apiBlocks[0])
		}
	}
	if strings.Contains(apiBlocks[0], "API-SKIP") {
		t.Fatalf("api.md Dependencies Mermaid should omit isolated claim API-SKIP:\n%s", apiBlocks[0])
	}
	validateMermaidWithCLI(t, map[string]string{"api_deps": apiBlocks[0]})

	// Module with no Requires edges omits ## Dependencies.
	coreMD := render.RenderModuleMarkdownWithLinks(mods[1], "/repo", "/repo/claims", anchors["core"], nil, claimRefs)
	if strings.Contains(coreMD, "## Dependencies") {
		t.Fatalf("core.md with no Requires edges should omit ## Dependencies:\n%s", coreMD)
	}

	// Zero-dependency requirements view omits both overview diagram and Requires columns.
	noDepRF := model.RequirementsFact{
		Title:        "Claim Requirements",
		Modules:      []model.RequirementModule{{Slug: "core", Title: "Core"}},
		Requirements: []model.RequirementNode{{ID: "CORE-1", ModuleSlug: "core", Status: model.StatusImplemented, Title: "Validates input"}},
	}
	noDepMD := render.RenderRequirementsMarkdown(noDepRF, anchors, false)
	if len(render.ExtractMermaidBlocks(noDepMD)) != 0 {
		t.Fatalf("zero-dependency requirements.md should omit Mermaid block:\n%s", noDepMD)
	}
	if strings.Contains(noDepMD, "| Requires") || strings.Contains(noDepMD, "| Required by") {
		t.Fatalf("zero-dependency requirements.md should omit Requires and Required by columns:\n%s", noDepMD)
	}

	// Disconnected modules are hidden from the overview graph while noted plainly.
	partialRF := model.RequirementsFact{
		Title: "Claim Requirements",
		Modules: []model.RequirementModule{
			{Slug: "api", Title: "API"},
			{Slug: "core", Title: "Core"},
			{Slug: "solo", Title: "Solo"},
		},
		Requirements: []model.RequirementNode{
			{ID: "API-1", ModuleSlug: "api", Status: model.StatusImplemented, Title: "Serves", Requires: []string{"CORE-1"}},
			{ID: "CORE-1", ModuleSlug: "core", Status: model.StatusImplemented, Title: "Validates"},
			{ID: "SOLO-1", ModuleSlug: "solo", Status: model.StatusImplemented, Title: "Standalone"},
		},
	}
	partialMD := render.RenderRequirementsMarkdown(partialRF, anchors, false)
	if !strings.Contains(partialMD, "Showing 2 of 3 modules with cross-module dependencies.") {
		t.Fatalf("expected disconnected-module note in requirements.md:\n%s", partialMD)
	}
	if pBlocks := render.ExtractMermaidBlocks(partialMD); len(pBlocks) != 1 || strings.Contains(pBlocks[0], "Solo") {
		t.Fatalf("expected Solo omitted from overview graph, got:\n%s", partialMD)
	}

	// Oversized module overview (>20 connected modules) falls back to table cleanly.
	manyMods := make([]model.RequirementModule, 22)
	manyReqs := make([]model.RequirementNode, 22)
	for i := range 22 {
		slug := fmt.Sprintf("m%02d", i)
		id := fmt.Sprintf("M%02d-1", i)
		manyMods[i] = model.RequirementModule{Slug: slug, Title: slug}
		var reqs []string
		if i > 0 {
			reqs = []string{fmt.Sprintf("M%02d-1", i-1)}
		}
		manyReqs[i] = model.RequirementNode{ID: id, ModuleSlug: slug, Status: model.StatusImplemented, Title: "Claim", Requires: reqs}
	}
	bigRF := model.RequirementsFact{Title: "Claim Requirements", Modules: manyMods, Requirements: manyReqs}
	bigMD := render.RenderRequirementsMarkdown(bigRF, anchors, false)
	if len(render.ExtractMermaidBlocks(bigMD)) != 0 || !strings.Contains(bigMD, "exceed 20-module diagram limit") {
		t.Fatalf("expected oversized overview to omit Mermaid block with limit note:\n%s", bigMD)
	}

	// Oversized local module dependency graph (>32 nodes) omits Mermaid block cleanly.
	bigMod := model.ModuleReport{Slug: "big", Title: "Big"}
	for i := range 33 {
		var reqs []string
		if i > 0 {
			reqs = []string{fmt.Sprintf("B-%02d", i-1)}
		}
		bigMod.Claims = append(bigMod.Claims, model.ClaimRecord{
			ID:       fmt.Sprintf("B-%02d", i),
			Status:   model.StatusImplemented,
			Requires: reqs,
		})
	}
	bigModMD := render.RenderModuleMarkdownWithLinks(bigMod, "/repo", "/repo/claims", nil, nil, nil)
	if len(render.ExtractMermaidBlocks(bigModMD)) != 0 || !strings.Contains(bigModMD, "exceed 32-node diagram limit") {
		t.Fatalf("expected oversized module deps to omit Mermaid block with limit note:\n%s", bigModMD)
	}
}

func TestRenderWideRequirementsTableUsesCompactMarkdown(t *testing.T) {
	t.Parallel()

	anchors := map[string]map[string]string{
		"core": {
			"CORE-BASE": "core-base-foundational-claim-with-a-long-descriptive-anchor-title",
		},
		"api": {
			"API-ONE":   "api-one-first-endpoint-contract-with-a-long-descriptive-anchor-title",
			"API-TWO":   "api-two-second-endpoint-contract-with-a-long-descriptive-anchor-title",
			"API-THREE": "api-three-third-endpoint-contract-with-a-long-descriptive-anchor-title",
		},
	}
	rf := model.RequirementsFact{
		Title: "Claim Requirements",
		Modules: []model.RequirementModule{
			{Slug: "api", Title: "API"},
			{Slug: "core", Title: "Core"},
		},
		Requirements: []model.RequirementNode{
			{ID: "API-ONE", ModuleSlug: "api", Status: model.StatusImplemented, Title: "First endpoint contract", Requires: []string{"CORE-BASE"}},
			{ID: "API-TWO", ModuleSlug: "api", Status: model.StatusImplemented, Title: "Second endpoint contract", Requires: []string{"CORE-BASE"}},
			{ID: "API-THREE", ModuleSlug: "api", Status: model.StatusImplemented, Title: "Third endpoint contract", Requires: []string{"CORE-BASE"}},
			{ID: "CORE-BASE", ModuleSlug: "core", Status: model.StatusImplemented, Title: "Foundational contract"},
		},
	}

	md := render.RenderRequirementsMarkdown(rf, anchors, false)
	if !strings.Contains(md, "| --- | --- | --- | --- | --- | --- |") {
		t.Fatalf("expected wide requirements table to fall back to compact GFM:\n%s", md)
	}
	if strings.Contains(md, "        |") {
		t.Fatalf("expected wide requirements table to omit trailing column space padding:\n%s", md)
	}
}

func TestRenderPackagesPoliciesFormatCompactOrNested(t *testing.T) {
	t.Parallel()

	shortGroup := model.DiagramGroup{
		Slug:  "packages",
		Title: "Packages",
		Kinds: []string{model.KindPackages},
		Packages: []model.PackagesFact{{
			Title:    "Small Graph",
			Packages: []model.PackageInfo{{Layer: 0, Path: "."}},
			Policies: []string{"strict acyclic layers", "zero external dependencies"},
		}},
	}
	shortMD := render.RenderDiagramGroupMarkdown(shortGroup, "/repo", "/repo/claims", nil, false)
	if !strings.Contains(shortMD, "- Verified policies: `strict acyclic layers`, `zero external dependencies`\n") {
		t.Fatalf("expected short policy list inline:\n%s", shortMD)
	}

	longGroup := model.DiagramGroup{
		Slug:  "packages",
		Title: "Packages",
		Kinds: []string{model.KindPackages},
		Packages: []model.PackagesFact{{
			Title:    "Large Graph",
			Packages: []model.PackageInfo{{Layer: 0, Path: "."}},
			Policies: []string{
				"forbid * (except cmd/ops, internal/ops/...) -> os/exec",
				"forbid deps * (except cmd/ops, internal/ops/...) -> internal/ops/...",
				"forbid external in internal/core",
				"forbid external in internal/ops",
				"strict acyclic layers",
			},
		}},
	}
	longMD := render.RenderDiagramGroupMarkdown(longGroup, "/repo", "/repo/claims", nil, false)
	wantNested := "- Verified policies:\n  - `forbid * (except cmd/ops, internal/ops/...) -> os/exec`\n"
	if !strings.Contains(longMD, wantNested) {
		t.Fatalf("expected long policy list as nested bullets:\n%s", longMD)
	}
}
