package render_test

import (
	"encoding/json/v2"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/render"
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
	md := render.RenderModuleMarkdown(mod, "/repo", "/repo/claims")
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

	gotMD := render.RenderModuleMarkdown(mod, "/repo", "/repo/claims")
	for _, want := range []string{
		"# RBAC\n",
		"Role-based access control rules.\n",
		"| Total | Implemented | Todo | Skipped | Broken |",
		"|     1 |           1 |    0 |       0 |      0 |",
		"## Overview",
		"## RBAC-ADMIN: Admin can assign roles",
		"Status: [implemented]",
		"- [x] Sign in as admin",
		"  - [x] Grant `editor` role",
		"- Verified output",
		"- `role`: `editor`",
		"- `secret_token`: `***`",
		"- Source: [`rbac_test.go`](../rbac_test.go)",
		"- Tags: `rbac` `security`",
	} {
		if !strings.Contains(gotMD, want) {
			t.Errorf("module markdown missing %q\nfull:\n%s", want, gotMD)
		}
	}

	idx := model.IndexReport{
		Counts:        model.StatusCounts{Total: 1, Implemented: 1},
		Formats:       []model.OutputFormat{model.FormatJSON, model.FormatMarkdown},
		Modules:       []model.ModuleSummary{{Counts: mod.Counts, JSON: "json/rbac.json", Markdown: "rbac.md", Slug: "rbac", Summary: "Role-based access control rules.", Title: "RBAC"}},
		OpenItems:     []model.OpenItem{},
		SchemaVersion: model.SchemaVersion,
		Tags:          []model.TagSummary{{Counts: mod.Counts, Tag: "rbac"}, {Counts: mod.Counts, Tag: "security"}},
	}

	gotIdxMD := render.RenderIndexMarkdown(idx, true)
	if !strings.Contains(gotIdxMD, "See [CONTEXT.md](CONTEXT.md) for background context and agreed assumptions.") {
		t.Errorf("index markdown missing CONTEXT.md link:\n%s", gotIdxMD)
	}
	if !strings.Contains(gotIdxMD, "[RBAC](rbac.md)") {
		t.Errorf("index markdown missing module link:\n%s", gotIdxMD)
	}

	gotJSON, err := render.RenderModuleJSON(mod)
	if err != nil {
		t.Fatalf("RenderModuleJSON() error: %v", err)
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
	if diff := cmp.Diff(mod.Counts, roundTrip.Counts); diff != "" {
		t.Errorf("round-trip counts mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(mod.Claims[0].Cases[0].Records, roundTrip.Claims[0].Cases[0].Records); diff != "" {
		t.Errorf("round-trip records mismatch (-want +got):\n%s", diff)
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
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("RenderJSON() mismatch (-want +got):\n%s", diff)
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
	md := render.RenderModuleMarkdown(mod, "/repo", "/repo/claims")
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
	f.Fuzz(func(t *testing.T, s string) {
		out := render.SanitizeMarkdownBody(s)
		inFence := ""
		for line := range strings.SplitSeq(out, "\n") {
			trimmed := strings.TrimLeft(line, " ")
			if inFence == "" {
				if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
					marker := line[:3]
					inFence = marker
					continue
				}
				if strings.Contains(line, "<script") {
					t.Fatalf("unescaped <script outside code fence in %q (line %q)", out, line)
				}
			} else if strings.HasPrefix(trimmed, inFence) && strings.Trim(trimmed[len(inFence):], " \t") == "" {
				inFence = ""
			}
		}
	})
}

func FuzzFormatCodeSpan(f *testing.F) {
	f.Add("plain", false)
	f.Add("a``b`c", false)
	f.Add("x|y\\|z", true)
	f.Fuzz(func(t *testing.T, text string, inTable bool) {
		out := render.FormatCodeSpan(text, inTable)
		if text != "" && (!strings.HasPrefix(out, "`") || !strings.HasSuffix(out, "`")) {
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

	md := render.RenderModuleMarkdown(report, t.TempDir(), filepath.Join(t.TempDir(), "claims"))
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
			Formats:       model.DefaultFormats(),
			Counts:        model.StatusCounts{Total: 1, Implemented: 1},
			Modules:       []model.ModuleSummary{},
			OpenItems:     []model.OpenItem{},
			Tags:          []model.TagSummary{},
		}
		got, err := render.RenderIndexJSON(idx)
		if err != nil {
			t.Fatalf("RenderIndexJSON() error: %v", err)
		}
		if !strings.HasSuffix(got, "\n") || !strings.Contains(got, `"schema_version": 1`) {
			t.Errorf("unexpected index JSON:\n%s", got)
		}
	})

	t.Run("SortedPreviewFiles puts README.md first", func(t *testing.T) {
		t.Parallel()
		got := render.SortedPreviewFiles(map[string]string{
			"zulu.md":   "",
			"alpha.md":  "",
			"README.md": "",
		})
		if diff := cmp.Diff([]string{"README.md", "alpha.md", "zulu.md"}, got); diff != "" {
			t.Errorf("SortedPreviewFiles mismatch (-want +got):\n%s", diff)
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
		md := render.RenderModuleMarkdown(report, t.TempDir(), filepath.Join(t.TempDir(), "claims"))
		if !strings.Contains(md, "Reason: pending milestone") {
			t.Errorf("missing todo Reason line in markdown:\n%s", md)
		}
		if !strings.Contains(md, "Error: assertion failed") {
			t.Errorf("missing broken Error line in markdown:\n%s", md)
		}
	})
}
