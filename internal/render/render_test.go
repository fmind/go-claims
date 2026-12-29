package render_test

import (
	"encoding/json/v2"
	"path/filepath"
	"reflect"
	"slices"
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
		"Status: [implemented] | Source: [`rbac_test.go`](../rbac_test.go) | Tags: `rbac` `security`",
	} {
		if !strings.Contains(gotMD, want) {
			t.Errorf("module markdown missing %q\nfull:\n%s", want, gotMD)
		}
	}
	if strings.Contains(gotMD, "Metadata:") || strings.Contains(gotMD, "- Source:") || strings.Contains(gotMD, "- Tags:") {
		t.Errorf("module markdown should use compact footer instead of Metadata block:\n%s", gotMD)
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
				DeclaredStatus: model.DeclaredImplemented,
				ID:             "NUM-1",
				IDExplicit:     true,
				IsParametrized: true,
				Qualname:       "TestNum",
				Source:         &model.SourceLocation{Path: "claim_num_test.go"},
				Status:         model.StatusImplemented,
				Tags:           []string{},
				Title:          "Large integer",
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
		if !strings.HasSuffix(got, "\n") || !strings.Contains(got, `"schema_version": 2`) {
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
					ID:             "SH-1",
					IDExplicit:     true,
					IsParametrized: true,
					Title:          "Shared details",
					DeclaredStatus: model.DeclaredImplemented,
					Status:         model.StatusImplemented,
					Source:         &model.SourceLocation{Path: "claim_shared_test.go"},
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
					ID:             "DS-1",
					IDExplicit:     true,
					IsParametrized: true,
					OmittedCases:   2,
					Title:          "Distinct details",
					DeclaredStatus: model.DeclaredImplemented,
					Status:         model.StatusTodo,
					Source:         &model.SourceLocation{Path: "claim_distinct_test.go"},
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
					ID:             "NM-1",
					IDExplicit:     true,
					IsParametrized: true,
					Title:          "Named matrix",
					DeclaredStatus: model.DeclaredImplemented,
					Status:         model.StatusImplemented,
					Source:         &model.SourceLocation{Path: "claim_named_test.go"},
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
					ID:             "AN-1",
					IDExplicit:     true,
					IsParametrized: true,
					Title:          "Anon matrix",
					DeclaredStatus: model.DeclaredImplemented,
					Status:         model.StatusImplemented,
					Source:         &model.SourceLocation{Path: "claim_anon_test.go"},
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
		if !strings.Contains(md, "\nStatus: [implemented]\n") || strings.Contains(md, "Source:") || strings.Contains(md, "Tags:") {
			t.Fatalf("expected bare Status footer without Source/Tags:\n%s", md)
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
			"Status: [implemented] | Source: [`claim_two_test.go`](../claim_two_test.go) | Tags: `t`",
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
				ID:             "WIDE-1",
				IDExplicit:     true,
				IsParametrized: true,
				Title:          "Wide matrix",
				DeclaredStatus: model.DeclaredImplemented,
				Status:         model.StatusImplemented,
				Cases:          cases,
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
