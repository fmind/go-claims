package model_test

import (
	"encoding/json/v2"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/fmind/go-claims/internal/model"
)

func TestWorstStatus(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   []model.ClaimStatus
		want model.ClaimStatus
	}{
		{name: "empty defaults implemented", in: nil, want: model.StatusImplemented},
		{name: "skipped beats implemented", in: []model.ClaimStatus{model.StatusImplemented, model.StatusSkipped}, want: model.StatusSkipped},
		{name: "todo beats skipped", in: []model.ClaimStatus{model.StatusSkipped, model.StatusTodo}, want: model.StatusTodo},
		{name: "broken beats all", in: []model.ClaimStatus{model.StatusTodo, model.StatusBroken, model.StatusImplemented}, want: model.StatusBroken},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := model.WorstStatus(tc.in); got != tc.want {
				t.Errorf("WorstStatus(%v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestBuildReportsOrderingAndAggregation(t *testing.T) {
	t.Parallel()

	events := []model.WireEvent{
		{
			BaseDeclaredStatus: model.DeclaredImplemented,
			ClaimID:            "AUTH-2",
			DeclaredStatus:     model.DeclaredImplemented,
			IDExplicit:         true,
			ModuleDescription:  "Auth rules.\n\nMore details.",
			ModuleSlug:         "auth",
			ModuleTitle:        "Auth",
			Params:             map[string]any{"role": "guest"},
			Qualname:           "TestAuthFlow",
			Reason:             new("denied"),
			Records:            []model.RecordEntry{{Key: "code", Value: 403}},
			Section:            new("Flows"),
			SectionDescription: "End-to-end flows.",
			Source:             &model.SourceLocation{Path: "auth_test.go", Line: 42},
			Status:             model.StatusTodo,
			Steps:              []model.StepRecord{{Status: model.StepPassed, Title: "Request"}},
			Summary:            "Role checks.",
			Tags:               []string{"security", "auth"},
			Title:              "Role check",
		},
		{
			BaseDeclaredStatus: model.DeclaredImplemented,
			ClaimID:            "AUTH-2",
			DeclaredStatus:     model.DeclaredImplemented,
			IDExplicit:         true,
			ModuleDescription:  "Auth rules.\n\nMore details.",
			ModuleSlug:         "auth",
			ModuleTitle:        "Auth",
			Params:             map[string]any{"role": "admin"},
			Qualname:           "TestAuthFlow",
			Source:             &model.SourceLocation{Path: "auth_test.go", Line: 42},
			Section:            new("Flows"),
			SectionDescription: "End-to-end flows.",
			Status:             model.StatusImplemented,
			Summary:            "Role checks.",
			Tags:               []string{"auth", "rbac"},
			Title:              "Role check",
		},
		{
			BaseDeclaredStatus: model.DeclaredImplemented,
			ClaimID:            "AUTH-1",
			DeclaredStatus:     model.DeclaredImplemented,
			IDExplicit:         true,
			ModuleDescription:  "Auth rules.\n\nMore details.",
			ModuleSlug:         "auth",
			ModuleTitle:        "Auth",
			Qualname:           "TestAuthLogin",
			Source:             &model.SourceLocation{Path: "auth_test.go", Line: 10},
			Status:             model.StatusImplemented,
			Tags:               []string{"auth"},
			Title:              "Admin login",
		},
	}

	mods, idx, err := model.BuildReports(events, model.BuildOptions{Markdown: true})
	if err != nil {
		t.Fatalf("BuildReports() unexpected error: %v", err)
	}
	if len(mods) != 1 {
		t.Fatalf("len(mods) = %d, want 1", len(mods))
	}
	mod := mods[0]
	if mod.Claims[0].ID != "AUTH-1" || mod.Claims[1].ID != "AUTH-2" {
		t.Fatalf("claim order = [%s %s], want [AUTH-1 AUTH-2]", mod.Claims[0].ID, mod.Claims[1].ID)
	}
	if mod.Claims[0].Source.Line != 0 {
		t.Errorf("source line should be stripped when IncludeSourceLines is false, got %d", mod.Claims[0].Source.Line)
	}
	if mod.Claims[1].Status != model.StatusTodo {
		t.Errorf("grouped status = %q, want %q", mod.Claims[1].Status, model.StatusTodo)
	}
	wantTags := []string{"auth", "rbac", "security"}
	if !slices.Equal(wantTags, mod.Claims[1].Tags) {
		t.Errorf("merged tags mismatch: got %v, want %v", mod.Claims[1].Tags, wantTags)
	}
	if mod.Claims[1].Cases[0].Params["role"] != "admin" || mod.Claims[1].Cases[1].Params["role"] != "guest" {
		t.Errorf("cases not sorted by canonical params: %+v", mod.Claims[1].Cases)
	}
	if idx.Counts != (model.StatusCounts{Total: 2, Implemented: 1, Todo: 1}) {
		t.Errorf("index counts = %+v, want {Total:2 Implemented:1 Todo:1}", idx.Counts)
	}
	if len(idx.OpenItems) != 1 || idx.OpenItems[0].ID != "AUTH-2" || idx.OpenItems[0].Reason == nil || *idx.OpenItems[0].Reason != "denied" {
		t.Errorf("open items = %+v", idx.OpenItems)
	}
	if len(idx.Tags) != 3 || idx.Tags[0].Tag != "auth" || idx.Tags[0].Counts.Total != 2 {
		t.Errorf("tag summaries = %+v", idx.Tags)
	}
	if idx.Modules[0].Summary != "Auth rules." {
		t.Errorf("module summary = %q, want %q", idx.Modules[0].Summary, "Auth rules.")
	}
}

func TestBuildReportsRejectsDuplicatesAndConflicts(t *testing.T) {
	t.Parallel()

	t.Run("duplicate claim id across tests", func(t *testing.T) {
		t.Parallel()
		events := []model.WireEvent{
			{BaseDeclaredStatus: model.DeclaredImplemented, ClaimID: "DUP-1", DeclaredStatus: model.DeclaredImplemented, ModuleSlug: "a", ModuleTitle: "A", Qualname: "TestOne", Source: &model.SourceLocation{Path: "a_test.go"}, Status: model.StatusImplemented, Title: "One"},
			{BaseDeclaredStatus: model.DeclaredImplemented, ClaimID: "DUP-1", DeclaredStatus: model.DeclaredImplemented, ModuleSlug: "a", ModuleTitle: "A", Qualname: "TestTwo", Source: &model.SourceLocation{Path: "a_test.go"}, Status: model.StatusImplemented, Title: "Two"},
		}
		if _, _, err := model.BuildReports(events, model.BuildOptions{Markdown: true}); err == nil {
			t.Fatal("expected duplicate claim ID error")
		}
	})

	t.Run("conflicting metadata across cases", func(t *testing.T) {
		t.Parallel()
		events := []model.WireEvent{
			{BaseDeclaredStatus: model.DeclaredImplemented, ClaimID: "SAME-1", DeclaredStatus: model.DeclaredImplemented, ModuleSlug: "a", ModuleTitle: "A", Params: map[string]any{"x": 1}, Qualname: "TestSame", Source: &model.SourceLocation{Path: "a_test.go"}, Status: model.StatusImplemented, Title: "Title A"},
			{BaseDeclaredStatus: model.DeclaredImplemented, ClaimID: "SAME-1", DeclaredStatus: model.DeclaredImplemented, ModuleSlug: "a", ModuleTitle: "A", Params: map[string]any{"x": 2}, Qualname: "TestSame", Source: &model.SourceLocation{Path: "a_test.go"}, Status: model.StatusImplemented, Title: "Title B"},
		}
		if _, _, err := model.BuildReports(events, model.BuildOptions{Markdown: true}); err == nil {
			t.Fatal("expected conflicting metadata error")
		}
	})
}

func TestBuildReportsCapsCasesPrioritizingSeverity(t *testing.T) {
	t.Parallel()

	events := make([]model.WireEvent, 0, model.MaxCasesPerClaim+5)
	for i := range model.MaxCasesPerClaim + 5 {
		status := model.StatusImplemented
		if i == model.MaxCasesPerClaim+4 {
			status = model.StatusBroken
		}
		events = append(events, model.WireEvent{
			BaseDeclaredStatus: model.DeclaredImplemented,
			ClaimID:            "CAP-1",
			DeclaredStatus:     model.DeclaredImplemented,
			IsParameterized:    true,
			ModuleSlug:         "cap",
			ModuleTitle:        "Cap",
			Params:             map[string]any{"i": fmt.Sprintf("%03d", i)},
			Qualname:           "TestCap",
			Source:             &model.SourceLocation{Path: "cap_test.go"},
			Status:             status,
			Title:              "Capped claim",
		})
	}

	mods, _, err := model.BuildReports(events, model.BuildOptions{Markdown: true})
	if err != nil {
		t.Fatalf("BuildReports() unexpected error: %v", err)
	}
	claim := mods[0].Claims[0]
	if len(claim.Cases) != model.MaxCasesPerClaim {
		t.Fatalf("len(cases) = %d, want %d", len(claim.Cases), model.MaxCasesPerClaim)
	}
	if claim.OmittedCases != 5 {
		t.Errorf("OmittedCases = %d, want 5", claim.OmittedCases)
	}
	if claim.Status != model.StatusBroken {
		t.Errorf("claim status = %q, want %q", claim.Status, model.StatusBroken)
	}
	foundBroken := false
	for _, c := range claim.Cases {
		if c.Status == model.StatusBroken {
			foundBroken = true
		}
	}
	if !foundBroken {
		t.Error("expected broken case to be retained after severity-prioritized capping")
	}
}

func TestBuildReportsIncludesSourceLinesWhenEnabled(t *testing.T) {
	t.Parallel()

	events := []model.WireEvent{
		{
			BaseDeclaredStatus: model.DeclaredImplemented,
			ClaimID:            "SRC-1",
			DeclaredStatus:     model.DeclaredImplemented,
			ModuleSlug:         "src",
			ModuleTitle:        "Src",
			Qualname:           "TestSrc",
			Source:             &model.SourceLocation{Path: "src_test.go", Line: 17},
			Status:             model.StatusImplemented,
			Title:              "Source lines",
		},
	}

	mods, _, err := model.BuildReports(events, model.BuildOptions{IncludeSourceLines: true, Markdown: true})
	if err != nil {
		t.Fatalf("BuildReports() unexpected error: %v", err)
	}
	if got := mods[0].Claims[0].Source.Line; got != 17 {
		t.Errorf("Source.Line = %d, want 17", got)
	}
}

func TestBuildReportsIndexMarkdownFlag(t *testing.T) {
	t.Parallel()

	events := []model.WireEvent{
		{
			BaseDeclaredStatus: model.DeclaredTodo,
			ClaimID:            "LIFE-TODO",
			DeclaredStatus:     model.DeclaredTodo,
			IDExplicit:         true,
			ModuleSlug:         "life",
			ModuleTitle:        "Life",
			Qualname:           "TestTodo",
			Reason:             new("pending"),
			Source:             &model.SourceLocation{Path: "life_test.go"},
			Status:             model.StatusTodo,
			Title:              "Planned `todo` check",
		},
	}

	_, idxMD, err := model.BuildReports(events, model.BuildOptions{Markdown: true})
	if err != nil {
		t.Fatalf("BuildReports(Markdown: true) unexpected error: %v", err)
	}
	if !idxMD.Markdown || idxMD.Modules[0].Markdown != "life.md" {
		t.Errorf("Markdown: true index = %+v, want Markdown=true and module markdown=life.md", idxMD)
	}

	_, idxNoMD, err := model.BuildReports(events, model.BuildOptions{Markdown: false})
	if err != nil {
		t.Fatalf("BuildReports(Markdown: false) unexpected error: %v", err)
	}
	if idxNoMD.Markdown || idxNoMD.Modules[0].Markdown != "" {
		t.Errorf("Markdown: false index = %+v, want Markdown=false and empty module markdown", idxNoMD)
	}
}

func TestBuildReportsModuleMetadataDeterminismAndConflicts(t *testing.T) {
	t.Parallel()

	t.Run("retains non-empty description deterministically", func(t *testing.T) {
		t.Parallel()
		events := []model.WireEvent{
			{BaseDeclaredStatus: model.DeclaredImplemented, ClaimID: "MOD-1", DeclaredStatus: model.DeclaredImplemented, ModuleSlug: "mod", ModuleTitle: "Mod", ModuleDescription: "", Qualname: "TestOne", Source: &model.SourceLocation{Path: "mod_test.go"}, Status: model.StatusImplemented, Title: "One"},
			{BaseDeclaredStatus: model.DeclaredImplemented, ClaimID: "MOD-2", DeclaredStatus: model.DeclaredImplemented, ModuleSlug: "mod", ModuleTitle: "Mod", ModuleDescription: "Canonical description.", Qualname: "TestTwo", Source: &model.SourceLocation{Path: "mod_test.go"}, Status: model.StatusImplemented, Title: "Two"},
		}
		for range 20 {
			mods, _, err := model.BuildReports(events, model.BuildOptions{Markdown: true})
			if err != nil {
				t.Fatalf("BuildReports() error: %v", err)
			}
			if mods[0].Description != "Canonical description." {
				t.Fatalf("Description = %q, want %q", mods[0].Description, "Canonical description.")
			}
		}
	})

	t.Run("rejects conflicting module titles", func(t *testing.T) {
		t.Parallel()
		events := []model.WireEvent{
			{BaseDeclaredStatus: model.DeclaredImplemented, ClaimID: "MOD-1", DeclaredStatus: model.DeclaredImplemented, ModuleSlug: "mod", ModuleTitle: "Alpha", Qualname: "TestOne", Source: &model.SourceLocation{Path: "mod_test.go"}, Status: model.StatusImplemented, Title: "One"},
			{BaseDeclaredStatus: model.DeclaredImplemented, ClaimID: "MOD-2", DeclaredStatus: model.DeclaredImplemented, ModuleSlug: "mod", ModuleTitle: "Beta", Qualname: "TestTwo", Source: &model.SourceLocation{Path: "mod_test.go"}, Status: model.StatusImplemented, Title: "Two"},
		}
		if _, _, err := model.BuildReports(events, model.BuildOptions{Markdown: true}); err == nil {
			t.Fatal("expected error for conflicting module titles")
		}
	})

	t.Run("rejects conflicting non-empty module descriptions", func(t *testing.T) {
		t.Parallel()
		events := []model.WireEvent{
			{BaseDeclaredStatus: model.DeclaredImplemented, ClaimID: "MOD-1", DeclaredStatus: model.DeclaredImplemented, ModuleSlug: "mod", ModuleTitle: "Mod", ModuleDescription: "Desc A", Qualname: "TestOne", Source: &model.SourceLocation{Path: "mod_test.go"}, Status: model.StatusImplemented, Title: "One"},
			{BaseDeclaredStatus: model.DeclaredImplemented, ClaimID: "MOD-2", DeclaredStatus: model.DeclaredImplemented, ModuleSlug: "mod", ModuleTitle: "Mod", ModuleDescription: "Desc B", Qualname: "TestTwo", Source: &model.SourceLocation{Path: "mod_test.go"}, Status: model.StatusImplemented, Title: "Two"},
		}
		if _, _, err := model.BuildReports(events, model.BuildOptions{Markdown: true}); err == nil {
			t.Fatal("expected error for conflicting module descriptions")
		}
	})
}

func TestBuildReportsValidatesAndSanitizesUntrustedEvents(t *testing.T) {
	t.Parallel()

	badEvents := []struct {
		name string
		ev   model.WireEvent
	}{
		{name: "invalid slug", ev: model.WireEvent{ClaimID: "X-1", ModuleSlug: "../evil", ModuleTitle: "X", Qualname: "TestX", Title: "X"}},
		{name: "reserved slug", ev: model.WireEvent{ClaimID: "X-1", ModuleSlug: "context", ModuleTitle: "X", Qualname: "TestX", Title: "X"}},
		{name: "invalid claim id", ev: model.WireEvent{ClaimID: "bad id!", ModuleSlug: "ok", ModuleTitle: "X", Qualname: "TestX", Title: "X"}},
		{name: "colon in source path", ev: model.WireEvent{ClaimID: "X-1", ModuleSlug: "ok", ModuleTitle: "X", Qualname: "TestX", Source: &model.SourceLocation{Path: "javascript:alert(1)"}, Title: "X"}},
		{name: "escaping source path", ev: model.WireEvent{ClaimID: "X-1", ModuleSlug: "ok", ModuleTitle: "X", Qualname: "TestX", Source: &model.SourceLocation{Path: "../evil_test.go"}, Title: "X"}},
		{name: "invalid status", ev: model.WireEvent{ClaimID: "X-1", ModuleSlug: "ok", ModuleTitle: "X", Qualname: "TestX", Status: "bogus", Title: "X"}},
	}
	for _, tc := range badEvents {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, _, err := model.BuildReports([]model.WireEvent{tc.ev}, model.BuildOptions{Markdown: true}); err == nil {
				t.Fatalf("BuildReports(%s) expected error", tc.name)
			}
		})
	}

	t.Run("sanitizes newlines and ansi in decoded fields", func(t *testing.T) {
		t.Parallel()
		ev := model.WireEvent{
			BaseDeclaredStatus: model.DeclaredImplemented,
			ClaimID:            "SAN-1",
			DeclaredStatus:     model.DeclaredImplemented,
			ModuleSlug:         "san",
			ModuleTitle:        "San\nTitle",
			Qualname:           "TestSan",
			Reason:             new("bad\n\x1b[31mreason"),
			Records:            []model.RecordEntry{{Key: "k\n1", Value: "v\n\u202e2"}},
			Source:             &model.SourceLocation{Path: "san_test.go"},
			Status:             model.StatusImplemented,
			Steps:              []model.StepRecord{{Status: model.StepPassed, Title: "step\n1"}},
			Tags:               []string{"tag\n\x1b[31m<script>"},
			Title:              "Title\nLine",
		}
		mods, _, err := model.BuildReports([]model.WireEvent{ev}, model.BuildOptions{Markdown: true})
		if err != nil {
			t.Fatalf("BuildReports() error: %v", err)
		}
		cl := mods[0].Claims[0]
		if strings.ContainsAny(cl.Tags[0], "\r\n\x1b") {
			t.Fatalf("tag not sanitized: %q", cl.Tags[0])
		}
		if strings.ContainsAny(cl.Cases[0].Steps[0].Title, "\r\n") {
			t.Fatalf("step not sanitized: %q", cl.Cases[0].Steps[0].Title)
		}
		if strings.ContainsAny(cl.Cases[0].Records[0].Key, "\r\n") {
			t.Fatalf("record key not sanitized: %q", cl.Cases[0].Records[0].Key)
		}
		if s, _ := cl.Cases[0].Records[0].Value.(string); strings.ContainsAny(s, "\r\n\u202e") {
			t.Fatalf("record value not sanitized: %q", s)
		}
	})
}

func TestBuildReportsDeterministicOnCollidingParamKeys(t *testing.T) {
	t.Parallel()

	prefix := strings.Repeat("p", 120)
	ev := model.WireEvent{
		BaseDeclaredStatus: model.DeclaredImplemented,
		ClaimID:            "DET-1",
		DeclaredStatus:     model.DeclaredImplemented,
		ModuleSlug:         "det",
		ModuleTitle:        "Det",
		Params: map[string]any{
			prefix + "-alpha-tail": "val-alpha",
			prefix + "-bravo-tail": "val-bravo",
		},
		Qualname: "TestDet",
		Source:   &model.SourceLocation{Path: "det_test.go"},
		Status:   model.StatusImplemented,
		Title:    "Deterministic colliding param keys",
	}

	firstMods, _, err := model.BuildReports([]model.WireEvent{ev}, model.BuildOptions{Markdown: true})
	if err != nil {
		t.Fatalf("BuildReports() error: %v", err)
	}
	wantParams := firstMods[0].Claims[0].Cases[0].Params
	for range 40 {
		mods, _, err := model.BuildReports([]model.WireEvent{ev}, model.BuildOptions{Markdown: true})
		if err != nil {
			t.Fatalf("BuildReports() error: %v", err)
		}
		if gotParams := mods[0].Claims[0].Cases[0].Params; !reflect.DeepEqual(wantParams, gotParams) {
			t.Fatalf("BuildReports nondeterministic on colliding param keys: got %#v, first %#v", gotParams, wantParams)
		}
	}
}

func TestExtractModuleSummaryUTF8Safe(t *testing.T) {
	t.Parallel()

	// Place a 3-byte em dash across byte index 137.
	desc := strings.Repeat("a", 136) + "—" + strings.Repeat("b", 20)
	got := model.ExtractModuleSummary(desc, 140)
	if !utf8.ValidString(got) {
		t.Fatalf("ExtractModuleSummary produced invalid UTF-8: %q", got)
	}
	if _, err := json.Marshal(got); err != nil {
		t.Fatalf("encoding/json/v2 failed to marshal summary: %v", err)
	}
}

func TestRecordEntryJSONRoundTrip(t *testing.T) {
	t.Parallel()

	t.Run("text entry", func(t *testing.T) {
		t.Parallel()
		var got model.RecordEntry
		if err := json.Unmarshal([]byte(`{"text":"note line"}`), &got); err != nil {
			t.Fatalf("Unmarshal text entry: %v", err)
		}
		if got.Text != "note line" || got.Key != "" || got.Value != nil {
			t.Fatalf("got %+v, want text=%q", got, "note line")
		}
		raw, err := json.Marshal(got)
		if err != nil {
			t.Fatalf("Marshal text entry: %v", err)
		}
		if string(raw) != `{"text":"note line"}` {
			t.Errorf("round-trip = %s, want %s", raw, `{"text":"note line"}`)
		}
	})

	t.Run("key-value entry", func(t *testing.T) {
		t.Parallel()
		var got model.RecordEntry
		if err := json.Unmarshal([]byte(`{"key":"role","value":"editor"}`), &got); err != nil {
			t.Fatalf("Unmarshal kv entry: %v", err)
		}
		if got.Key != "role" || got.Value != "editor" || got.Text != "" {
			t.Fatalf("got %+v, want key=role value=editor", got)
		}
		raw, err := json.Marshal(got)
		if err != nil {
			t.Fatalf("Marshal kv entry: %v", err)
		}
		if string(raw) != `{"key":"role","value":"editor"}` {
			t.Errorf("round-trip = %s, want %s", raw, `{"key":"role","value":"editor"}`)
		}
	})

	t.Run("rejects empty, dual, empty-key, deep, and unknown members", func(t *testing.T) {
		t.Parallel()
		deep := `{"key":"d","value":` + strings.Repeat("[", 70) + "1" + strings.Repeat("]", 70) + `}`
		for _, payload := range []string{
			`{}`,
			`{"extra":"x","text":"ok"}`,
			`{"key":"a","value":1,"text":"both"}`,
			`{"key":"","value":1}`,
			deep,
		} {
			var got model.RecordEntry
			if err := json.Unmarshal([]byte(payload), &got); err == nil {
				t.Errorf("Unmarshal(%s) succeeded, want error", payload)
			}
		}
	})

	t.Run("preserves exact 64-bit integers", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			in   string
		}{
			{name: "int64 above 2^53", in: `{"key":"id","value":9007199254740993}`},
			{name: "uint64 max", in: `{"key":"max_u64","value":18446744073709551615}`},
			{name: "int64 min", in: `{"key":"min_i64","value":-9223372036854775808}`},
			{name: "nested slice and map", in: `{"key":"nested","value":{"n":[9007199254740993,18446744073709551615]}}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				var got model.RecordEntry
				if err := json.Unmarshal([]byte(tc.in), &got); err != nil {
					t.Fatalf("Unmarshal(%s) error: %v", tc.in, err)
				}
				raw, err := json.Marshal(got)
				if err != nil {
					t.Fatalf("Marshal(%+v) error: %v", got, err)
				}
				if string(raw) != tc.in {
					t.Fatalf("round-trip = %s, want %s", raw, tc.in)
				}
			})
		}
	})

	t.Run("handles floats, negative zero, >uint64, and extreme exponents", func(t *testing.T) {
		t.Parallel()

		t.Run("negative zero", func(t *testing.T) {
			t.Parallel()
			var got model.RecordEntry
			if err := json.Unmarshal([]byte(`{"key":"neg_zero","value":-0}`), &got); err != nil {
				t.Fatalf("Unmarshal(-0) error: %v", err)
			}
			v, ok := got.Value.(float64)
			if !ok || v != 0 || !math.Signbit(v) {
				t.Fatalf("got %#v (%T), want float64(-0.0)", got.Value, got.Value)
			}
		})

		t.Run("scientific notation", func(t *testing.T) {
			t.Parallel()
			var got model.RecordEntry
			if err := json.Unmarshal([]byte(`{"key":"sci","value":1.5e10}`), &got); err != nil {
				t.Fatalf("Unmarshal(1.5e10) error: %v", err)
			}
			v, ok := got.Value.(float64)
			if !ok || v != 1.5e10 {
				t.Fatalf("got %#v (%T), want float64(1.5e10)", got.Value, got.Value)
			}
		})

		t.Run("above uint64 falls back to float64", func(t *testing.T) {
			t.Parallel()
			var got model.RecordEntry
			if err := json.Unmarshal([]byte(`{"key":"over_u64","value":18446744073709551616}`), &got); err != nil {
				t.Fatalf("Unmarshal(2^64) error: %v", err)
			}
			v, ok := got.Value.(float64)
			if !ok || v != float64(18446744073709551616) {
				t.Fatalf("got %#v (%T), want float64(18446744073709551616)", got.Value, got.Value)
			}
		})

		t.Run("extreme exponent overflow errors", func(t *testing.T) {
			t.Parallel()
			var got model.RecordEntry
			if err := json.Unmarshal([]byte(`{"key":"overflow","value":1e999}`), &got); err == nil {
				t.Fatalf("Unmarshal(1e999) succeeded with %#v (%T), want overflow error", got.Value, got.Value)
			}
		})
	})
}

func TestBuildReportsCaseSortTieBreakers(t *testing.T) {
	t.Parallel()

	makeEv := func(status model.ClaimStatus, reason *string, stepTitle string, recVal int) model.WireEvent {
		return model.WireEvent{
			BaseDeclaredStatus: model.DeclaredImplemented,
			ClaimID:            "SORT-1",
			DeclaredStatus:     model.DeclaredImplemented,
			IDExplicit:         true,
			ModuleSlug:         "sort",
			ModuleTitle:        "Sort",
			Params:             map[string]any{"k": "v"},
			Qualname:           "TestSort",
			Reason:             reason,
			Records:            []model.RecordEntry{{Key: "r", Value: recVal}},
			Source:             &model.SourceLocation{Path: "claim_sort_test.go"},
			Status:             status,
			Steps:              []model.StepRecord{{Status: model.StepPassed, Title: stepTitle}},
			Title:              "Tie breakers",
		}
	}

	c1 := makeEv(model.StatusBroken, nil, "z", 9)
	c2 := makeEv(model.StatusImplemented, new("alpha"), "a", 1)
	c3 := makeEv(model.StatusImplemented, new("alpha"), "a", 2)
	c4 := makeEv(model.StatusImplemented, new("alpha"), "b", 1)
	c5 := makeEv(model.StatusImplemented, new("beta"), "a", 1)

	mods, _, err := model.BuildReports([]model.WireEvent{c5, c4, c3, c2, c1}, model.BuildOptions{Markdown: true})
	if err != nil {
		t.Fatalf("BuildReports() error: %v", err)
	}
	gotCases := mods[0].Claims[0].Cases
	if len(gotCases) != 5 {
		t.Fatalf("got %d cases, want 5", len(gotCases))
	}

	type summary struct {
		status string
		reason string
		step   string
		rec    int
	}
	got := make([]summary, len(gotCases))
	for i, cs := range gotCases {
		r := ""
		if cs.Reason != nil {
			r = *cs.Reason
		}
		recVal, ok := cs.Records[0].Value.(int)
		if !ok {
			t.Fatalf("case %d record value = %T, want int", i, cs.Records[0].Value)
		}
		got[i] = summary{
			status: string(cs.Status),
			reason: r,
			step:   cs.Steps[0].Title,
			rec:    recVal,
		}
	}
	want := []summary{
		{status: "broken", reason: "", step: "z", rec: 9},
		{status: "implemented", reason: "alpha", step: "a", rec: 1},
		{status: "implemented", reason: "alpha", step: "a", rec: 2},
		{status: "implemented", reason: "alpha", step: "b", rec: 1},
		{status: "implemented", reason: "beta", step: "a", rec: 1},
	}
	if !slices.Equal(want, got) {
		t.Fatalf("case sort tie-breaker mismatch: got %+v, want %+v", got, want)
	}
}

func TestBuildReportsSectionOrderingAndOpenItemReasonFallback(t *testing.T) {
	t.Parallel()

	secAlpha := "Alpha"
	secBeta := "Beta"
	fallbackReason := "fallback reason"
	makeEv := func(id, qualname string, sec *string, status model.ClaimStatus, reason *string) model.WireEvent {
		return model.WireEvent{
			BaseDeclaredStatus: model.DeclaredImplemented,
			ClaimID:            id,
			DeclaredStatus:     model.DeclaredImplemented,
			IDExplicit:         true,
			ModuleSlug:         "ord",
			ModuleTitle:        "Ord",
			Params:             map[string]any{},
			Qualname:           qualname,
			Reason:             reason,
			Section:            sec,
			Source:             &model.SourceLocation{Path: "claim_ord_test.go"},
			Status:             status,
			Title:              "Title " + id,
		}
	}

	events := []model.WireEvent{
		makeEv("B-1", "TestB1", &secBeta, model.StatusImplemented, nil),
		makeEv("A-2", "TestA2", &secAlpha, model.StatusImplemented, nil),
		makeEv("U-1", "TestU1", nil, model.StatusBroken, nil),
		makeEv("U-1", "TestU1", nil, model.StatusTodo, &fallbackReason),
		makeEv("A-1", "TestA1", &secAlpha, model.StatusImplemented, nil),
	}

	mods, idx, err := model.BuildReports(events, model.BuildOptions{Markdown: true})
	if err != nil {
		t.Fatalf("BuildReports() error: %v", err)
	}
	gotIDs := make([]string, len(mods[0].Claims))
	for i, cl := range mods[0].Claims {
		gotIDs[i] = cl.ID
	}
	wantIDs := []string{"U-1", "A-1", "A-2", "B-1"}
	if !slices.Equal(wantIDs, gotIDs) {
		t.Fatalf("section ordering mismatch: got %v, want %v", gotIDs, wantIDs)
	}
	if len(idx.OpenItems) != 1 {
		t.Fatalf("got %d open items, want 1: %+v", len(idx.OpenItems), idx.OpenItems)
	}
	if idx.OpenItems[0].Reason == nil || *idx.OpenItems[0].Reason != fallbackReason {
		t.Fatalf("open item reason = %v, want %q", idx.OpenItems[0].Reason, fallbackReason)
	}
}

func TestValidateAndSanitizeWireEventCaps(t *testing.T) {
	t.Parallel()

	steps := make([]model.StepRecord, 120)
	for i := range steps {
		steps[i] = model.StepRecord{Status: model.StepPassed, Title: fmt.Sprintf("step-%d", i)}
	}
	records := make([]model.RecordEntry, 80)
	for i := range records {
		records[i] = model.RecordEntry{Text: fmt.Sprintf("rec-%d", i)}
	}
	tags := make([]string, 90)
	for i := range tags {
		tags[i] = fmt.Sprintf("tag-%03d", i)
	}

	ev := model.WireEvent{
		BaseDeclaredStatus: model.DeclaredImplemented,
		ClaimID:            "CAP-STDIN",
		DeclaredStatus:     model.DeclaredImplemented,
		IDExplicit:         true,
		ModuleSlug:         "capstdin",
		ModuleTitle:        "CapStdin",
		Qualname:           "TestCapStdin",
		Records:            records,
		Source:             &model.SourceLocation{Path: "claim_cap_test.go"},
		Status:             model.StatusImplemented,
		Steps:              steps,
		Tags:               tags,
		Title:              "Enforces stdin bounds",
	}
	mods, _, err := model.BuildReports([]model.WireEvent{ev}, model.BuildOptions{Markdown: true})
	if err != nil {
		t.Fatalf("BuildReports() error: %v", err)
	}
	cl := mods[0].Claims[0]
	if got := len(cl.Tags); got != 64 {
		t.Errorf("len(Tags) = %d, want 64", got)
	}
	if got := len(cl.Cases[0].Steps); got != 101 || cl.Cases[0].Steps[100].Title != "... [truncated]" {
		t.Errorf("Steps cap unexpected: len=%d last=%+v", got, cl.Cases[0].Steps[got-1])
	}
	if got := len(cl.Cases[0].Records); got != 51 || cl.Cases[0].Records[50].Text != "... [truncated]" {
		t.Errorf("Records cap unexpected: len=%d last=%+v", got, cl.Cases[0].Records[got-1])
	}
}

func TestCaseRecordCaseIDRoundTripSanitizeAndSort(t *testing.T) {
	t.Parallel()

	events := []model.WireEvent{
		{
			BaseDeclaredStatus: model.DeclaredImplemented,
			CaseID:             "zulu\n\x1b[31mcase",
			ClaimID:            "NAME-1",
			DeclaredStatus:     model.DeclaredImplemented,
			IDExplicit:         true,
			IsParameterized:    true,
			ModuleSlug:         "names",
			ModuleTitle:        "Names",
			Params:             map[string]any{"x": 1},
			Qualname:           "TestNames",
			Source:             &model.SourceLocation{Path: "claim_names_test.go"},
			Status:             model.StatusImplemented,
			Title:              "Named cases",
		},
		{
			BaseDeclaredStatus: model.DeclaredImplemented,
			CaseID:             "alpha",
			ClaimID:            "NAME-1",
			DeclaredStatus:     model.DeclaredImplemented,
			IDExplicit:         true,
			IsParameterized:    true,
			ModuleSlug:         "names",
			ModuleTitle:        "Names",
			Params:             map[string]any{"x": 2},
			Qualname:           "TestNames",
			Source:             &model.SourceLocation{Path: "claim_names_test.go"},
			Status:             model.StatusImplemented,
			Title:              "Named cases",
		},
		{
			BaseDeclaredStatus: model.DeclaredImplemented,
			ClaimID:            "NAME-1",
			DeclaredStatus:     model.DeclaredImplemented,
			IDExplicit:         true,
			IsParameterized:    true,
			ModuleSlug:         "names",
			ModuleTitle:        "Names",
			Params:             map[string]any{"x": 3},
			Qualname:           "TestNames",
			Source:             &model.SourceLocation{Path: "claim_names_test.go"},
			Status:             model.StatusImplemented,
			Title:              "Named cases",
		},
	}

	mods, _, err := model.BuildReports(events, model.BuildOptions{Markdown: true})
	if err != nil {
		t.Fatalf("BuildReports() error: %v", err)
	}
	cases := mods[0].Claims[0].Cases
	if len(cases) != 3 {
		t.Fatalf("got %d cases, want 3", len(cases))
	}
	if cases[0].CaseID != "" || cases[1].CaseID != "alpha" {
		t.Fatalf("unexpected case_id order: [%q %q %q]", cases[0].CaseID, cases[1].CaseID, cases[2].CaseID)
	}
	if strings.ContainsAny(cases[2].CaseID, "\r\n\x1b") || !strings.HasPrefix(cases[2].CaseID, "zulu") {
		t.Fatalf("unsanitized case_id: %q", cases[2].CaseID)
	}
	raw, err := json.Marshal(cases[0])
	if err != nil {
		t.Fatalf("Marshal anonymous case: %v", err)
	}
	if strings.Contains(string(raw), `"case_id"`) {
		t.Fatalf("anonymous case emitted case_id key: %s", raw)
	}
	rawNamed, err := json.Marshal(cases[1])
	if err != nil {
		t.Fatalf("Marshal named case: %v", err)
	}
	var roundTrip model.CaseRecord
	if err := json.Unmarshal(rawNamed, &roundTrip, json.RejectUnknownMembers(true)); err != nil {
		t.Fatalf("Unmarshal named case: %v", err)
	}
	if roundTrip.CaseID != "alpha" {
		t.Fatalf("round-trip CaseID = %q, want %q", roundTrip.CaseID, "alpha")
	}
}

func TestBuildReportsRejectsConflictingSectionDescription(t *testing.T) {
	t.Parallel()

	sec := "Auth"
	events := []model.WireEvent{
		{
			BaseDeclaredStatus: model.DeclaredImplemented,
			ClaimID:            "SEC-1",
			DeclaredStatus:     model.DeclaredImplemented,
			IDExplicit:         true,
			ModuleSlug:         "sec",
			ModuleTitle:        "Sec",
			Qualname:           "TestOne",
			Section:            &sec,
			SectionDescription: "First description.",
			Source:             &model.SourceLocation{Path: "claim_sec_test.go"},
			Status:             model.StatusImplemented,
			Title:              "First",
		},
		{
			BaseDeclaredStatus: model.DeclaredImplemented,
			ClaimID:            "SEC-2",
			DeclaredStatus:     model.DeclaredImplemented,
			IDExplicit:         true,
			ModuleSlug:         "sec",
			ModuleTitle:        "Sec",
			Qualname:           "TestTwo",
			Section:            &sec,
			SectionDescription: "Different description.",
			Source:             &model.SourceLocation{Path: "claim_sec_test.go"},
			Status:             model.StatusImplemented,
			Title:              "Second",
		},
	}
	if _, _, err := model.BuildReports(events, model.BuildOptions{Markdown: true}); err == nil || !strings.Contains(err.Error(), "conflicting section description") {
		t.Fatalf("BuildReports(conflicting section desc) err = %v, want conflicting section description", err)
	}
}

func TestBuildDiagramsExcludesUnprovenAndMergesAcrossClaims(t *testing.T) {
	t.Parallel()

	makeEv := func(id, qual string, status model.ClaimStatus, sem *model.EventSemantics) model.WireEvent {
		return model.WireEvent{
			BaseDeclaredStatus: model.DeclaredImplemented,
			ClaimID:            id,
			DeclaredStatus:     model.DeclaredImplemented,
			IDExplicit:         true,
			ModuleSlug:         "orders",
			ModuleTitle:        "Orders",
			Qualname:           qual,
			Semantics:          sem,
			Source:             &model.SourceLocation{Path: "claim_orders_test.go"},
			Status:             status,
			Title:              "Claim " + id,
		}
	}

	evA := makeEv("ORD-1", "TestOne", model.StatusImplemented, &model.EventSemantics{
		Boundaries: []model.WireBoundary{
			{
				Group:  "orders",
				System: "Shop",
				Boundary: model.BoundaryFact{
					Kind:         model.BoundaryKindInbound,
					Name:         "Orders API",
					Peer:         "Client",
					Transport:    "HTTP",
					Capabilities: []string{"POST /orders"},
					Rules:        []model.VerifiedRule{{Kind: model.RuleKindAccept, Label: "accepts valid order"}},
				},
			},
		},
		Entities: []model.WireEntity{
			{
				Group: "orders",
				Entity: model.EntityFact{
					Namespace: "domain",
					Name:      "Order",
					Attributes: []model.EntityAttribute{
						{Name: "id", Type: "string", Keys: []string{model.KeyPK}},
						{Name: "total", Type: "int"},
					},
					Constraints: []model.EntityConstraintFact{{Kind: model.RuleKindReject, Label: "non-positive total", Fields: []string{"total"}}},
				},
			},
		},
		States: []model.WireState{
			{
				Group:          "orders",
				DeclaredStates: []string{"draft", "paid", "archived"},
				State: model.StateFact{
					Namespace: "domain",
					Name:      "OrderStatus",
					Transitions: []model.StateTransition{
						{From: "[*]", Trigger: "create", To: "draft"},
						{From: "draft", Trigger: "pay", To: "paid"},
					},
				},
			},
		},
		Sequences: []model.WireSequence{
			{
				Group: "orders",
				Sequence: model.SequenceFact{
					Title: "Place order",
					Messages: []model.SequenceMessage{
						{From: "A", Kind: model.MessageKindCall, Label: "save", To: "B"},
						{From: "B", Kind: model.MessageKindReturn, Label: "ok", To: "A"},
					},
				},
			},
		},
	})
	evB := makeEv("ORD-2", "TestTwo", model.StatusImplemented, &model.EventSemantics{
		Boundaries: []model.WireBoundary{
			{
				Group: "orders",
				Boundary: model.BoundaryFact{
					Kind:         model.BoundaryKindInbound,
					Name:         "Orders API",
					Peer:         "Client",
					Transport:    "HTTP",
					Capabilities: []string{"GET /orders"},
					Rules:        []model.VerifiedRule{{Kind: model.RuleKindReject, Label: "rejects missing auth"}},
				},
			},
		},
		Entities: []model.WireEntity{
			{
				Group: "orders",
				Entity: model.EntityFact{
					Namespace:   "domain",
					Description: "Customer purchase",
					Name:        "Order",
					Attributes: []model.EntityAttribute{
						{Name: "id", Type: "string"},
						{Name: "note", Type: "string", Nullable: true},
					},
					Relationships: []model.EntityRelationship{
						{From: "Order", To: "User", ToNamespace: "domain", Label: "owner", TargetField: "id"},
					},
					Constraints: []model.EntityConstraintFact{{Kind: model.RuleKindReject, Label: "blank id", Fields: []string{"id"}, Key: model.KeyPK}},
				},
			},
		},
	})
	evTodo := makeEv("ORD-TODO", "TestTodo", model.StatusTodo, &model.EventSemantics{
		Entities: []model.WireEntity{{Group: "orders", Entity: model.EntityFact{Name: "UnbuiltRefund", Attributes: []model.EntityAttribute{{Name: "id", Type: "string"}}, Constraints: []model.EntityConstraintFact{{Kind: model.RuleKindAccept, Label: "ok"}}}}},
	})
	evSkipped := makeEv("ORD-SKIP", "TestSkipped", model.StatusSkipped, &model.EventSemantics{
		Entities: []model.WireEntity{{Group: "orders", Entity: model.EntityFact{Name: "SkippedRefund", Attributes: []model.EntityAttribute{{Name: "id", Type: "string"}}, Constraints: []model.EntityConstraintFact{{Kind: model.RuleKindAccept, Label: "ok"}}}}},
	})
	evBroken := makeEv("ORD-BRK", "TestBroken", model.StatusBroken, &model.EventSemantics{
		Entities: []model.WireEntity{{Group: "orders", Entity: model.EntityFact{Name: "BrokenRefund", Attributes: []model.EntityAttribute{{Name: "id", Type: "string"}}, Constraints: []model.EntityConstraintFact{{Kind: model.RuleKindAccept, Label: "ok"}}}}},
	})
	evPartialPass := makeEv("ORD-PART", "TestPartial", model.StatusImplemented, &model.EventSemantics{
		Entities: []model.WireEntity{{Group: "orders", Entity: model.EntityFact{Name: "PartialEntity", Attributes: []model.EntityAttribute{{Name: "id", Type: "string"}}, Constraints: []model.EntityConstraintFact{{Kind: model.RuleKindAccept, Label: "ok"}}}}},
	})
	evPartialPass.IsParameterized = true
	evPartialPass.CaseID = "pass-case"
	evPartialTodo := makeEv("ORD-PART", "TestPartial", model.StatusTodo, nil)
	evPartialTodo.IsParameterized = true
	evPartialTodo.CaseID = "todo-case"

	_, idx1, diag1, err := model.BuildReportsWithDiagrams([]model.WireEvent{evA, evB, evTodo, evSkipped, evBroken, evPartialPass, evPartialTodo}, model.BuildOptions{Markdown: true})
	if err != nil {
		t.Fatalf("BuildReportsWithDiagrams(forward) error: %v", err)
	}
	_, idx2, diag2, err := model.BuildReportsWithDiagrams([]model.WireEvent{evPartialTodo, evBroken, evSkipped, evB, evTodo, evPartialPass, evA}, model.BuildOptions{Markdown: true})
	if err != nil {
		t.Fatalf("BuildReportsWithDiagrams(reversed) error: %v", err)
	}
	if diag1 == nil || len(diag1.Groups) != 2 {
		t.Fatalf("expected 2 diagram groups (orders + requirements), got %+v", diag1)
	}
	if diag1.Groups[0].System != "Shop" {
		t.Fatalf("unexpected DiagramGroup.System: %q", diag1.Groups[0].System)
	}
	if idx1.DiagramsJSON != "json/diagrams.json" {
		t.Fatalf("unexpected index diagrams_json: %q", idx1.DiagramsJSON)
	}
	if idx1.Diagrams[0].Markdown != "diagrams/orders.md" || idx1.Diagrams[1].Markdown != "diagrams/requirements.md" {
		t.Fatalf("unexpected group markdown paths: %+v", idx1.Diagrams)
	}
	g := diag1.Groups[0]
	if len(g.Boundaries) != 1 || len(g.Boundaries[0].Rules) != 2 || len(g.Boundaries[0].Capabilities) != 2 {
		t.Fatalf("unexpected merged boundary: %+v", g.Boundaries)
	}
	if len(g.Entities) != 1 || g.Entities[0].Name != "Order" || len(g.Entities[0].Attributes) != 3 || len(g.Entities[0].Constraints) != 2 || len(g.Entities[0].Provenance) != 2 {
		t.Fatalf("unexpected merged Order entity: %+v", g.Entities)
	}
	if len(g.States) != 1 || !slices.Equal(g.States[0].UnreachedStates, []string{"archived"}) {
		t.Fatalf("expected unreached declared state [archived], got %+v", g.States)
	}
	if !reflect.DeepEqual(idx1.Diagrams, idx2.Diagrams) || !reflect.DeepEqual(diag1, diag2) {
		t.Fatalf("diagram aggregation not order-independent:\n1=%+v\n2=%+v", diag1, diag2)
	}

	// Duplicate same-title sequences within one group fail closed.
	dupSeq := makeEv("ORD-DUPSEQ", "TestDupSeq", model.StatusImplemented, &model.EventSemantics{
		Sequences: []model.WireSequence{
			{Group: "orders", Sequence: model.SequenceFact{Title: "Same", Messages: []model.SequenceMessage{{From: "A", Kind: model.MessageKindCall, Label: "1", To: "B"}}}},
			{Group: "orders", Sequence: model.SequenceFact{Title: "Same", Messages: []model.SequenceMessage{{From: "A", Kind: model.MessageKindCall, Label: "2", To: "B"}}}},
		},
	})
	if _, _, _, err := model.BuildReportsWithDiagrams([]model.WireEvent{dupSeq}, model.BuildOptions{Markdown: true}); err == nil || !strings.Contains(err.Error(), "conflicting sequence") {
		t.Fatalf("expected conflicting sequence error, got %v", err)
	}

	// Merged packages graph recomputes transitive reduction over combined DirectEdges (removing a -> c).
	pkgMergeA := makeEv("PKG-M1", "TestPkgM1", model.StatusImplemented, &model.EventSemantics{
		Packages: []model.WirePackages{
			{
				Group: "packages",
				Packages: model.PackagesFact{
					Title: "Layers",
					Packages: []model.PackageInfo{
						{Path: "pkg/a", Layer: 2, LayerName: "Top"},
						{Path: "pkg/c", Layer: 0, LayerName: "Base"},
					},
					DirectEdges: []model.PackageEdge{{From: "pkg/a", To: "pkg/c"}},
				},
			},
		},
	})
	pkgMergeB := makeEv("PKG-M2", "TestPkgM2", model.StatusImplemented, &model.EventSemantics{
		Packages: []model.WirePackages{
			{
				Group: "packages",
				Packages: model.PackagesFact{
					Title: "Layers",
					Packages: []model.PackageInfo{
						{Path: "pkg/a", Layer: 2, LayerName: "Top"},
						{Path: "pkg/b", Layer: 1, LayerName: "Mid"},
						{Path: "pkg/c", Layer: 0, LayerName: "Base"},
					},
					DirectEdges: []model.PackageEdge{{From: "pkg/a", To: "pkg/b"}, {From: "pkg/b", To: "pkg/c"}},
				},
			},
		},
	})
	_, _, mergedDiag1, err := model.BuildReportsWithDiagrams([]model.WireEvent{pkgMergeA, pkgMergeB}, model.BuildOptions{Markdown: true})
	if err != nil {
		t.Fatalf("BuildReportsWithDiagrams(packages merge forward) error: %v", err)
	}
	_, _, mergedDiag2, err := model.BuildReportsWithDiagrams([]model.WireEvent{pkgMergeB, pkgMergeA}, model.BuildOptions{Markdown: true})
	if err != nil {
		t.Fatalf("BuildReportsWithDiagrams(packages merge reverse) error: %v", err)
	}
	if !reflect.DeepEqual(mergedDiag1, mergedDiag2) {
		t.Fatalf("packages merge not order-independent:\n1=%+v\n2=%+v", mergedDiag1, mergedDiag2)
	}
	gotReduced := mergedDiag1.Groups[0].Packages[0].ReducedEdges
	wantReduced := []model.PackageEdge{{From: "pkg/a", To: "pkg/b"}, {From: "pkg/b", To: "pkg/c"}}
	if !slices.Equal(gotReduced, wantReduced) {
		t.Fatalf("merged ReducedEdges = %+v, want %+v", gotReduced, wantReduced)
	}

	// Conflicting package layers, entity attribute types, terminal transitions, and global boundaries fail closed.
	pkgA := makeEv("PKG-1", "TestPkg1", model.StatusImplemented, &model.EventSemantics{
		Packages: []model.WirePackages{{Group: "packages", Packages: model.PackagesFact{Title: "Layers", Packages: []model.PackageInfo{{Path: "pkg/a", Layer: 1}}}}},
	})
	pkgB := makeEv("PKG-2", "TestPkg2", model.StatusImplemented, &model.EventSemantics{
		Packages: []model.WirePackages{{Group: "packages", Packages: model.PackagesFact{Title: "Layers", Packages: []model.PackageInfo{{Path: "pkg/a", Layer: 2}}}}},
	})
	if _, _, _, err := model.BuildReportsWithDiagrams([]model.WireEvent{pkgA, pkgB}, model.BuildOptions{Markdown: true}); err == nil || !strings.Contains(err.Error(), "conflicting layer") {
		t.Fatalf("expected conflicting layer error, got %v", err)
	}

	entConflictA := makeEv("EC-1", "TestEC1", model.StatusImplemented, &model.EventSemantics{
		Entities: []model.WireEntity{{Group: "e", Entity: model.EntityFact{Name: "Rec", Attributes: []model.EntityAttribute{{Name: "id", Type: "string"}}, Constraints: []model.EntityConstraintFact{{Kind: model.RuleKindAccept, Label: "ok"}}}}},
	})
	entConflictB := makeEv("EC-2", "TestEC2", model.StatusImplemented, &model.EventSemantics{
		Entities: []model.WireEntity{{Group: "e", Entity: model.EntityFact{Name: "Rec", Attributes: []model.EntityAttribute{{Name: "id", Type: "int"}}, Constraints: []model.EntityConstraintFact{{Kind: model.RuleKindAccept, Label: "ok"}}}}},
	})
	if _, _, _, err := model.BuildReportsWithDiagrams([]model.WireEvent{entConflictA, entConflictB}, model.BuildOptions{Markdown: true}); err == nil || !strings.Contains(err.Error(), "conflicting type") {
		t.Fatalf("expected conflicting entity attribute type error, got %v", err)
	}

	// Entities with empty attributes or missing constraints must fail closed on both wire and report validation.
	entEmptyAttrs := makeEv("EA-1", "TestEA1", model.StatusImplemented, &model.EventSemantics{
		Entities: []model.WireEntity{{Group: "e", Entity: model.EntityFact{Name: "EmptyAttr", Attributes: []model.EntityAttribute{{Name: "<!--comment-->", Type: "string"}}, Constraints: []model.EntityConstraintFact{{Kind: model.RuleKindAccept, Label: "ok"}}}}},
	})
	if _, _, _, err := model.BuildReportsWithDiagrams([]model.WireEvent{entEmptyAttrs}, model.BuildOptions{Markdown: true}); err == nil || !strings.Contains(err.Error(), "at least one attribute") {
		t.Fatalf("expected empty attributes error, got %v", err)
	}
	entNoConstraints := makeEv("EN-1", "TestEN1", model.StatusImplemented, &model.EventSemantics{
		Entities: []model.WireEntity{{Group: "e", Entity: model.EntityFact{Name: "NoCon", Attributes: []model.EntityAttribute{{Name: "id", Type: "string"}}}}},
	})
	if _, _, _, err := model.BuildReportsWithDiagrams([]model.WireEvent{entNoConstraints}, model.BuildOptions{Markdown: true}); err == nil || !strings.Contains(err.Error(), "at least one verified constraint") {
		t.Fatalf("expected missing constraints error, got %v", err)
	}
	if _, err := model.ValidateAndSanitizeDiagramsReport(model.DiagramsReport{
		SchemaVersion: model.SchemaVersion,
		Groups: []model.DiagramGroup{{
			Slug:     "e",
			Title:    "E",
			Kinds:    []string{model.KindEntities},
			Entities: []model.EntityFact{{Name: "NoCon", Attributes: []model.EntityAttribute{{Name: "id", Type: "string"}}}},
		}},
	}); err == nil || !strings.Contains(err.Error(), "at least one verified constraint") {
		t.Fatalf("ValidateAndSanitizeDiagramsReport(missing constraints) = %v, want constraint error", err)
	}

	termBad := makeEv("SM-TERM", "TestTermBad", model.StatusImplemented, &model.EventSemantics{
		States: []model.WireState{
			{
				Group: "sm",
				State: model.StateFact{
					Name: "Job",
					Transitions: []model.StateTransition{
						{From: "done", Trigger: "finish", To: "[*]", Terminal: true},
						{From: "done", Trigger: "reopen", To: "open"},
					},
				},
			},
		},
	})
	if _, _, _, err := model.BuildReportsWithDiagrams([]model.WireEvent{termBad}, model.BuildOptions{Markdown: true}); err == nil || !strings.Contains(err.Error(), "terminal state") {
		t.Fatalf("expected terminal state outgoing transition error, got %v", err)
	}

	// Separate diagram groups may define boundaries with the same (kind, name) independently,
	// while conflicting peers inside the same group still fail closed.
	bA := makeEv("BND-1", "TestBoundaryA", model.StatusImplemented, &model.EventSemantics{
		Boundaries: []model.WireBoundary{{Group: "g1", Boundary: model.BoundaryFact{Kind: model.BoundaryKindInbound, Name: "API", Peer: "Web", Rules: []model.VerifiedRule{{Kind: model.RuleKindAccept, Label: "ok"}}}}},
	})
	bB := makeEv("BND-2", "TestBoundaryB", model.StatusImplemented, &model.EventSemantics{
		Boundaries: []model.WireBoundary{{Group: "g2", Boundary: model.BoundaryFact{Kind: model.BoundaryKindInbound, Name: "API", Peer: "Mobile", Rules: []model.VerifiedRule{{Kind: model.RuleKindAccept, Label: "ok"}}}}},
	})
	if _, _, diag, err := model.BuildReportsWithDiagrams([]model.WireEvent{bA, bB}, model.BuildOptions{Markdown: true}); err != nil || diag == nil || len(diag.Groups) != 3 {
		t.Fatalf("expected distinct groups plus requirements diagram, got diag=%+v err=%v", diag, err)
	}
	bSameGroupConflict := makeEv("BND-3", "TestBoundaryC", model.StatusImplemented, &model.EventSemantics{
		Boundaries: []model.WireBoundary{{Group: "g1", Boundary: model.BoundaryFact{Kind: model.BoundaryKindInbound, Name: "API", Peer: "Mobile", Rules: []model.VerifiedRule{{Kind: model.RuleKindAccept, Label: "ok"}}}}},
	})
	if _, _, _, err := model.BuildReportsWithDiagrams([]model.WireEvent{bA, bSameGroupConflict}, model.BuildOptions{Markdown: true}); err == nil || !strings.Contains(err.Error(), "conflicting peer") {
		t.Fatalf("expected same-group conflicting boundary error, got %v", err)
	}
}

func TestDiffSequenceMultisetAndStrictSnapshotValidation(t *testing.T) {
	t.Parallel()

	// Duplicate message added (2 -> 4 messages) must report messages (+2/-0), not "message order".
	baseSeq := model.SequenceFact{
		Title: "Poll",
		Messages: []model.SequenceMessage{
			{From: "A", Kind: model.MessageKindCall, Label: "GET /health", To: "B"},
			{From: "B", Kind: model.MessageKindReturn, Label: "200", To: "A"},
		},
	}
	headSeq := model.SequenceFact{
		Title: "Poll",
		Messages: []model.SequenceMessage{
			{From: "A", Kind: model.MessageKindCall, Label: "GET /health", To: "B"},
			{From: "B", Kind: model.MessageKindReturn, Label: "200", To: "A"},
			{From: "A", Kind: model.MessageKindCall, Label: "GET /health", To: "B"},
			{From: "B", Kind: model.MessageKindReturn, Label: "200", To: "A"},
		},
	}
	diff := model.ComputeSemanticDiff(
		model.ReportSnapshot{Diagrams: &model.DiagramsReport{SchemaVersion: model.SchemaVersion, Groups: []model.DiagramGroup{{Slug: "api", Title: "API", Kinds: []string{model.KindSequences}, Sequences: []model.SequenceFact{baseSeq}}}}},
		model.ReportSnapshot{Diagrams: &model.DiagramsReport{SchemaVersion: model.SchemaVersion, Groups: []model.DiagramGroup{{Slug: "api", Title: "API", Kinds: []string{model.KindSequences}, Sequences: []model.SequenceFact{headSeq}}}}},
	)
	if len(diff.DiagramChanges) != 1 || diff.DiagramChanges[0].Detail != "messages (+2/-0)" {
		t.Fatalf("expected multiset sequence delta messages (+2/-0), got %+v", diff.DiagramChanges)
	}

	// RecordEntry.UnmarshalJSONFrom rejects {"text":"x","value":1} and {"key":"k"} without value.
	var rec model.RecordEntry
	if err := json.Unmarshal([]byte(`{"text":"hello","value":1}`), &rec); err == nil {
		t.Fatal("expected text record entry with extra value field to fail")
	}
	if err := json.Unmarshal([]byte(`{"key":"k"}`), &rec); err == nil {
		t.Fatal("expected keyed record entry missing value field to fail")
	}
	if err := json.Unmarshal([]byte(`{"key":"k","value":null}`), &rec); err != nil || rec.Key != "k" || rec.Value != nil {
		t.Fatalf("expected keyed record entry with explicit null value to pass, got rec=%+v err=%v", rec, err)
	}

	// Strict snapshot validators fail closed on negative counts, empty fields, and cyclic/dangling packages.
	if _, err := model.ValidateAndSanitizeIndexReport(model.IndexReport{
		SchemaVersion: model.SchemaVersion,
		Counts:        model.StatusCounts{Total: -1},
		Modules:       []model.ModuleSummary{},
		OpenItems:     []model.OpenItem{},
		Tags:          []model.TagSummary{},
	}); err == nil {
		t.Fatal("expected negative counts in IndexReport to fail")
	}
	if _, err := model.ValidateAndSanitizeModuleReport(model.ModuleReport{
		SchemaVersion: model.SchemaVersion,
		Slug:          "mod",
		Title:         "Mod",
		Claims: []model.ClaimRecord{{
			ID:             "C-1",
			Title:          "Title",
			Status:         model.StatusImplemented,
			DeclaredStatus: model.DeclaredImplemented,
			Cases:          []model.CaseRecord{{Status: model.StatusImplemented}},
		}},
	}, "mod"); err == nil {
		t.Fatal("expected missing qualname in ModuleReport to fail")
	}
	if _, err := model.ValidateAndSanitizeDiagramsReport(model.DiagramsReport{
		SchemaVersion: model.SchemaVersion,
		Groups: []model.DiagramGroup{{
			Slug:  "pkg",
			Title: "Pkg",
			Kinds: []string{model.KindPackages},
			Packages: []model.PackagesFact{{
				Title:       "Cyclic",
				Packages:    []model.PackageInfo{{Path: "a", Layer: 1}, {Path: "b", Layer: 0}},
				DirectEdges: []model.PackageEdge{{From: "a", To: "b"}, {From: "b", To: "a"}},
			}},
		}},
	}); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cyclic package graph in strict DiagramsReport to fail, got %v", err)
	}
}

func TestSanitizeEventSemanticsScrubsEdgesAndHTMLCommentOrdering(t *testing.T) {
	t.Parallel()

	secret := "synth-secret-tenant-991"
	sem, err := model.SanitizeEventSemantics(&model.EventSemantics{
		Packages: []model.WirePackages{
			{
				Group: "packages",
				Packages: model.PackagesFact{
					Title: "Arch <\u200b!-- hidden --> " + secret,
					Packages: []model.PackageInfo{
						{Path: "internal/" + secret, Layer: 1, Description: "Desc <\u200c!-- secret -->"},
						{Path: "internal/core", Layer: 0},
					},
					DirectEdges: []model.PackageEdge{
						{From: "internal/" + secret, To: "internal/core"},
						{From: "internal/orphan", To: "internal/core"},
					},
				},
			},
		},
	}, "packages", nil, map[string]struct{}{secret: {}})
	if err != nil {
		t.Fatalf("SanitizeEventSemantics() error: %v", err)
	}
	pf := sem.Packages[0].Packages
	if strings.Contains(pf.Title, secret) || strings.Contains(pf.Title, "hidden") || strings.Contains(pf.Title, "<!--") {
		t.Fatalf("Packages title leaked secret or obfuscated HTML comment: %q", pf.Title)
	}
	if strings.Contains(pf.Packages[0].Description, "secret") || strings.Contains(pf.Packages[0].Description, "<!--") {
		t.Fatalf("Package description leaked obfuscated HTML comment: %q", pf.Packages[0].Description)
	}
	if len(pf.DirectEdges) != 1 || pf.DirectEdges[0].From != "internal/***" || strings.Contains(pf.DirectEdges[0].From, secret) {
		t.Fatalf("DirectEdges not scrubbed or orphan edge not dropped: %+v", pf.DirectEdges)
	}

	longGroup := strings.Repeat("group-segment-", 10)
	if _, err := model.SanitizeEventSemantics(&model.EventSemantics{
		Packages: []model.WirePackages{{Group: longGroup, Packages: model.PackagesFact{Title: "Too long"}}},
	}, "packages", nil, nil); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("SanitizeEventSemantics(overlong group) err = %v, want exceeds error", err)
	}
}

func TestBuildDiagramsCyclicFailClosedCapsAndSemanticDiff(t *testing.T) {
	t.Parallel()

	t.Run("cyclic packages graph fails closed", func(t *testing.T) {
		t.Parallel()
		ev := model.WireEvent{
			BaseDeclaredStatus: model.DeclaredImplemented,
			ClaimID:            "CYC-1",
			DeclaredStatus:     model.DeclaredImplemented,
			IDExplicit:         true,
			ModuleSlug:         "cyc",
			ModuleTitle:        "Cyc",
			Qualname:           "TestCyc",
			Source:             &model.SourceLocation{Path: "claim_cyc_test.go"},
			Status:             model.StatusImplemented,
			Title:              "Cyclic packages",
			Semantics: &model.EventSemantics{
				Packages: []model.WirePackages{
					{
						Group: "cyc",
						Packages: model.PackagesFact{
							Title: "Cycle",
							Packages: []model.PackageInfo{
								{Path: "pkg/a", Layer: 0},
								{Path: "pkg/b", Layer: 0},
							},
							DirectEdges: []model.PackageEdge{
								{From: "pkg/a", To: "pkg/b"},
								{From: "pkg/b", To: "pkg/a"},
							},
						},
					},
				},
			},
		}
		if _, _, _, err := model.BuildReportsWithDiagrams([]model.WireEvent{ev}, model.BuildOptions{Markdown: true}); err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Fatalf("expected cycle error, got %v", err)
		}
	})

	t.Run("merged packages cap overflow fails closed", func(t *testing.T) {
		t.Parallel()
		makePkgEv := func(id, qual string, offset int) model.WireEvent {
			pkgs := make([]model.PackageInfo, 80)
			for i := range 80 {
				pkgs[i] = model.PackageInfo{Path: fmt.Sprintf("pkg/p%03d", offset+i), Layer: 0}
			}
			return model.WireEvent{
				BaseDeclaredStatus: model.DeclaredImplemented,
				ClaimID:            id,
				DeclaredStatus:     model.DeclaredImplemented,
				IDExplicit:         true,
				ModuleSlug:         "cap",
				ModuleTitle:        "Cap",
				Qualname:           qual,
				Source:             &model.SourceLocation{Path: "claim_cap_test.go"},
				Status:             model.StatusImplemented,
				Title:              "Cap " + id,
				Semantics: &model.EventSemantics{
					Packages: []model.WirePackages{
						{Group: "cap", Packages: model.PackagesFact{Title: "Merged", Packages: pkgs}},
					},
				},
			}
		}
		ev1 := makePkgEv("CAP-A", "TestCapA", 0)
		ev2 := makePkgEv("CAP-B", "TestCapB", 80)
		if _, _, _, err := model.BuildReportsWithDiagrams([]model.WireEvent{ev1, ev2}, model.BuildOptions{Markdown: true}); err == nil || !strings.Contains(err.Error(), "exceed limit") {
			t.Fatalf("expected fail-closed package cap overflow error, got %v", err)
		}
	})

	t.Run("entity relationships sort deterministically and ComputeSemanticDiff tracks content and diagram details", func(t *testing.T) {
		t.Parallel()
		makeRelEv := func(id, qual, title string, rel model.EntityRelationship) model.WireEvent {
			return model.WireEvent{
				BaseDeclaredStatus: model.DeclaredImplemented,
				ClaimID:            id,
				DeclaredStatus:     model.DeclaredImplemented,
				IDExplicit:         true,
				ModuleSlug:         "rel",
				ModuleTitle:        "Rel",
				Qualname:           qual,
				Source:             &model.SourceLocation{Path: "claim_rel_test.go"},
				Status:             model.StatusImplemented,
				Title:              title,
				Semantics: &model.EventSemantics{
					Entities: []model.WireEntity{
						{Group: "orders", Entity: model.EntityFact{Name: "Order", Attributes: []model.EntityAttribute{{Name: "id", Type: "string"}}, Constraints: []model.EntityConstraintFact{{Kind: model.RuleKindAccept, Label: "ok"}}, Relationships: []model.EntityRelationship{rel}}},
					},
				},
			}
		}
		r1 := model.EntityRelationship{From: "Order", To: "User", Label: "ref", Many: true, Optional: true, ForeignKey: true}
		r2 := model.EntityRelationship{From: "Order", To: "User", Label: "ref", Many: false, Optional: true, ForeignKey: false}
		r3 := model.EntityRelationship{From: "Order", To: "User", Label: "ref", Many: false, Optional: false, ForeignKey: true}
		e1 := makeRelEv("REL-1", "TestR1", "Rel 1", r1)
		e2 := makeRelEv("REL-2", "TestR2", "Rel 2", r2)
		e3 := makeRelEv("REL-3", "TestR3", "Rel 3", r3)
		mods1, idxNoMD, d1, err := model.BuildReportsWithDiagrams([]model.WireEvent{e1, e2, e3}, model.BuildOptions{Markdown: false})
		if err != nil {
			t.Fatalf("BuildReportsWithDiagrams(forward) error: %v", err)
		}
		_, _, d2, err := model.BuildReportsWithDiagrams([]model.WireEvent{e3, e1, e2}, model.BuildOptions{Markdown: false})
		if err != nil {
			t.Fatalf("BuildReportsWithDiagrams(reverse) error: %v", err)
		}
		if !reflect.DeepEqual(d1, d2) {
			t.Fatalf("merged relationships not order-independent:\n1=%+v\n2=%+v", d1.Groups[0].Entities[0].Relationships, d2.Groups[0].Entities[0].Relationships)
		}
		if len(idxNoMD.Diagrams) != 2 || idxNoMD.Diagrams[0].Slug != "orders" || idxNoMD.Diagrams[0].Markdown != "" || !slices.Equal(idxNoMD.Diagrams[0].Kinds, []string{model.KindEntities}) || idxNoMD.Diagrams[1].Slug != "requirements" || idxNoMD.Diagrams[1].Markdown != "" {
			t.Fatalf("unexpected -no-markdown diagram summary: %+v", idxNoMD.Diagrams)
		}

		baseSnap := model.ReportSnapshot{
			Index:    idxNoMD,
			Modules:  map[string]model.ModuleReport{"rel": mods1[0]},
			Diagrams: d1,
		}
		e1Edited := e1
		e1Edited.Title = "Rel 1 updated title"
		e2Todo := e2
		e2Todo.Status = model.StatusTodo
		e4 := makeRelEv("REL-4", "TestR4", "Rel 4", model.EntityRelationship{From: "Order", To: "Account", Label: "acct", ForeignKey: true})
		modsHead, idxHead, dHead, err := model.BuildReportsWithDiagrams([]model.WireEvent{e1Edited, e2Todo, e4}, model.BuildOptions{Markdown: false})
		if err != nil {
			t.Fatalf("BuildReportsWithDiagrams(head) error: %v", err)
		}
		headSnap := model.ReportSnapshot{
			Index:    idxHead,
			Modules:  map[string]model.ModuleReport{"rel": modsHead[0]},
			Diagrams: dHead,
		}
		diff := model.ComputeSemanticDiff(baseSnap, headSnap)
		if !diff.HasChanges || len(diff.ClaimsAdded) != 1 || len(diff.ClaimsChanged) != 1 || len(diff.ClaimsRemoved) != 1 || len(diff.ClaimsStatusChanged) != 1 || len(diff.DiagramChanges) != 2 {
			t.Fatalf("unexpected SemanticDiff: %+v", diff)
		}
		if diff.ClaimsChanged[0].Detail != "title" {
			t.Fatalf("expected ClaimsChanged detail=title, got %+v", diff.ClaimsChanged[0])
		}
		if !strings.Contains(diff.DiagramChanges[0].Detail, "relationships") {
			t.Fatalf("expected DiagramChanges[0] detail mentioning relationships, got %+v", diff.DiagramChanges[0])
		}
		if diff.DiagramChanges[1].Kind != model.KindRequirements || !strings.Contains(diff.DiagramChanges[1].Detail, "claims") {
			t.Fatalf("expected DiagramChanges[1] requirements change, got %+v", diff.DiagramChanges[1])
		}
		if noDiff := model.ComputeSemanticDiff(baseSnap, baseSnap); noDiff.HasChanges {
			t.Fatalf("identical snapshots reported changes: %+v", noDiff)
		}

		// Changing DiagramGroup.System, AllowedEdges, or Entity attribute order must produce concrete Diff details.
		sysBase := model.ReportSnapshot{
			Diagrams: &model.DiagramsReport{
				SchemaVersion: model.SchemaVersion,
				Groups: []model.DiagramGroup{{
					Slug:   "core",
					Title:  "Core",
					System: "OldApp",
					Kinds:  []string{model.KindEntities, model.KindPackages},
					Packages: []model.PackagesFact{{
						Title:           "Arch",
						Packages:        []model.PackageInfo{{Path: "a"}, {Path: "b"}},
						AllowedEdges:    []model.PackageEdge{{From: "a", To: "b"}},
						LayerExceptions: []model.PackageEdge{{From: "a", To: "b"}},
					}},
					Entities: []model.EntityFact{{
						Name: "Order",
						Attributes: []model.EntityAttribute{
							{Name: "id", Type: "string"},
							{Name: "total", Type: "int"},
						},
					}},
				}},
			},
		}
		sysHead := model.ReportSnapshot{
			Diagrams: &model.DiagramsReport{
				SchemaVersion: model.SchemaVersion,
				Groups: []model.DiagramGroup{{
					Slug:   "core",
					Title:  "Core",
					System: "NewApp",
					Kinds:  []string{model.KindEntities, model.KindPackages},
					Packages: []model.PackagesFact{{
						Title:           "Arch",
						Packages:        []model.PackageInfo{{Path: "a"}, {Path: "b"}},
						AllowedEdges:    []model.PackageEdge{{From: "b", To: "a"}},
						LayerExceptions: []model.PackageEdge{{From: "b", To: "a"}},
					}},
					Entities: []model.EntityFact{{
						Name: "Order",
						Attributes: []model.EntityAttribute{
							{Name: "total", Type: "int"},
							{Name: "id", Type: "string"},
						},
					}},
				}},
			},
		}
		sysDiff := model.ComputeSemanticDiff(sysBase, sysHead)
		if !sysDiff.HasChanges || len(sysDiff.DiagramChanges) != 3 {
			t.Fatalf("expected 3 diagram changes (boundaries system, allowed_edges/layer_exceptions, attribute order), got %+v", sysDiff.DiagramChanges)
		}
		details := make(map[string]string, len(sysDiff.DiagramChanges))
		for _, dc := range sysDiff.DiagramChanges {
			details[dc.Kind] = dc.Detail
		}
		if details[model.KindBoundaries] != "OldApp -> NewApp" {
			t.Fatalf("boundaries system detail = %q, want %q", details[model.KindBoundaries], "OldApp -> NewApp")
		}
		if !strings.Contains(details[model.KindPackages], "allowed_edges") || !strings.Contains(details[model.KindPackages], "layer_exceptions") {
			t.Fatalf("packages detail missing allowed_edges or layer_exceptions: %q", details[model.KindPackages])
		}
		if details[model.KindEntities] != "attribute order" {
			t.Fatalf("entities detail = %q, want %q", details[model.KindEntities], "attribute order")
		}
	})

	t.Run("wire event remasks sensitive records and params and module report rejects duplicate claim IDs", func(t *testing.T) {
		t.Parallel()
		longKey := strings.Repeat("a", 130) + "_password"
		paramVal1 := "synth-param-val-1"
		paramVal2 := "synth-param-val-2"
		recVal1 := "synth-record-val-1"
		recVal2 := "synth-record-val-2"
		ev := model.WireEvent{
			BaseDeclaredStatus: model.DeclaredImplemented,
			ClaimID:            "SEC-WIRE",
			DeclaredStatus:     model.DeclaredImplemented,
			ModuleSlug:         "sec",
			ModuleTitle:        "Sec",
			Params: map[string]any{
				"api<!--x-->_key": paramVal1,
				longKey:           paramVal2,
				"safe":            "ok",
			},
			Qualname: "TestSecWire",
			Records: []model.RecordEntry{
				{Key: "api_key", Value: recVal1},
				{Key: "auth<!--x-->_token", Value: recVal2},
				{Key: "count", Value: 3},
			},
			Status: model.StatusImplemented,
			Title:  "Wire remasking",
		}
		clean, err := model.ValidateAndSanitizeWireEvent(ev, nil)
		if err != nil {
			t.Fatalf("ValidateAndSanitizeWireEvent error: %v", err)
		}
		for _, r := range clean.Records {
			if r.Key == "api_key" || r.Key == "auth_token" {
				if r.Value != "***" {
					t.Fatalf("wire record %q not remasked: %#v", r.Key, r.Value)
				}
			}
		}
		if clean.Params["api_key"] != "***" {
			t.Fatalf("wire param api_key not remasked: %#v", clean.Params)
		}
		for k, v := range clean.Params {
			if strings.HasPrefix(k, "aaa") && v != "***" {
				t.Fatalf("long sensitive wire param %q not remasked: %#v", k, v)
			}
		}

		dupMod := model.ModuleReport{
			SchemaVersion: model.SchemaVersion,
			Slug:          "dup",
			Title:         "Dup",
			Claims: []model.ClaimRecord{
				{ID: "DUP-1", Title: "One", Status: model.StatusImplemented, DeclaredStatus: model.DeclaredImplemented, Qualname: "TestOne", Cases: []model.CaseRecord{{Status: model.StatusImplemented}}},
				{ID: "DUP-1", Title: "Two", Status: model.StatusImplemented, DeclaredStatus: model.DeclaredImplemented, Qualname: "TestTwo", Cases: []model.CaseRecord{{Status: model.StatusImplemented}}},
			},
		}
		if _, err := model.ValidateAndSanitizeModuleReport(dupMod, "dup"); err == nil || !strings.Contains(err.Error(), "duplicate claim id") {
			t.Fatalf("expected duplicate claim id error, got %v", err)
		}
	})

	t.Run("merged declared states overflow fails closed", func(t *testing.T) {
		t.Parallel()
		makeStateEv := func(id, qual string, offset int) model.WireEvent {
			states := make([]string, 40)
			for i := range 40 {
				states[i] = fmt.Sprintf("s%03d", offset+i)
			}
			return model.WireEvent{
				BaseDeclaredStatus: model.DeclaredImplemented,
				ClaimID:            id,
				DeclaredStatus:     model.DeclaredImplemented,
				IDExplicit:         true,
				ModuleSlug:         "stcap",
				ModuleTitle:        "StCap",
				Qualname:           qual,
				Source:             &model.SourceLocation{Path: "claim_stcap_test.go"},
				Status:             model.StatusImplemented,
				Title:              "State cap " + id,
				Semantics: &model.EventSemantics{
					States: []model.WireState{
						{
							Group:          "stcap",
							DeclaredStates: states,
							State: model.StateFact{
								Name: "Flow",
								Transitions: []model.StateTransition{
									{From: "[*]", Trigger: "init", To: states[0]},
								},
							},
						},
					},
				},
			}
		}
		if _, _, _, err := model.BuildReportsWithDiagrams([]model.WireEvent{
			makeStateEv("ST-A", "TestStA", 0),
			makeStateEv("ST-B", "TestStB", 40),
		}, model.BuildOptions{Markdown: true}); err == nil || !strings.Contains(err.Error(), "declared states") {
			t.Fatalf("expected fail-closed merged declared states overflow error, got %v", err)
		}
	})

	t.Run("subtree self-rules in AllowedEdges survive sanitize, merge, and strict reload", func(t *testing.T) {
		t.Parallel()
		selfRule := model.PackageEdge{From: "internal/legacy/...", To: "internal/legacy/..."}
		ev := model.WireEvent{
			BaseDeclaredStatus: model.DeclaredImplemented,
			ClaimID:            "PKG-SELF",
			DeclaredStatus:     model.DeclaredImplemented,
			IDExplicit:         true,
			ModuleSlug:         "arch",
			ModuleTitle:        "Arch",
			Qualname:           "TestPkgSelf",
			Source:             &model.SourceLocation{Path: "claim_arch_test.go"},
			Status:             model.StatusImplemented,
			Title:              "Subtree self allowed edge preserved",
			Semantics: &model.EventSemantics{
				Packages: []model.WirePackages{{
					Group: "packages",
					Packages: model.PackagesFact{
						Title:        "Arch",
						Packages:     []model.PackageInfo{{Path: "internal/legacy/a", Layer: 1}, {Path: "internal/legacy/b", Layer: 1}},
						DirectEdges:  []model.PackageEdge{{From: "internal/legacy/a", To: "internal/legacy/b"}},
						AllowedEdges: []model.PackageEdge{selfRule},
						Policies:     []string{"layered tiers with 1 edge exception(s)"},
					},
				}},
			},
		}
		_, _, diag, err := model.BuildReportsWithDiagrams([]model.WireEvent{ev}, model.BuildOptions{Markdown: true})
		if err != nil {
			t.Fatalf("BuildReportsWithDiagrams failed: %v", err)
		}
		if diag == nil || len(diag.Groups) != 2 || len(diag.Groups[0].Packages) != 1 || !slices.Equal(diag.Groups[0].Packages[0].AllowedEdges, []model.PackageEdge{selfRule}) {
			t.Fatalf("subtree AllowedEdges dropped during build: %+v", diag)
		}
		reloaded, err := model.ValidateAndSanitizeDiagramsReport(*diag)
		if err != nil {
			t.Fatalf("ValidateAndSanitizeDiagramsReport rejected subtree AllowedEdges: %v", err)
		}
		if !slices.Equal(reloaded.Groups[0].Packages[0].AllowedEdges, []model.PackageEdge{selfRule}) {
			t.Fatalf("subtree AllowedEdges dropped on reload: %+v", reloaded.Groups[0].Packages[0].AllowedEdges)
		}
	})

	t.Run("distinct boundary groups own independent per-group system names while same-group conflicts fail closed", func(t *testing.T) {
		t.Parallel()
		makeBndEv := func(id, qual, group, sys, name string) model.WireEvent {
			return model.WireEvent{
				BaseDeclaredStatus: model.DeclaredImplemented,
				ClaimID:            id,
				DeclaredStatus:     model.DeclaredImplemented,
				IDExplicit:         true,
				ModuleSlug:         "svc",
				ModuleTitle:        "Services",
				Qualname:           qual,
				Source:             &model.SourceLocation{Path: "claim_svc_test.go"},
				Status:             model.StatusImplemented,
				Title:              "Boundary " + id,
				Semantics: &model.EventSemantics{
					Boundaries: []model.WireBoundary{{
						Group:  group,
						System: sys,
						Boundary: model.BoundaryFact{
							Kind:  model.BoundaryKindInbound,
							Name:  name,
							Peer:  "Client",
							Rules: []model.VerifiedRule{{Kind: model.RuleKindAccept, Label: "ok"}},
						},
					}},
				},
			}
		}
		_, _, diag, err := model.BuildReportsWithDiagrams([]model.WireEvent{
			makeBndEv("SVC-1", "TestOrders", "orders", "OrderService", "Orders API"),
			makeBndEv("SVC-2", "TestBilling", "billing", "BillingService", "Billing API"),
		}, model.BuildOptions{Markdown: true})
		if err != nil {
			t.Fatalf("distinct per-group systems failed: %v", err)
		}
		if diag == nil || len(diag.Groups) != 3 || diag.Groups[0].System != "BillingService" || diag.Groups[1].System != "OrderService" || diag.Groups[2].Slug != model.RequirementsGroupSlug {
			t.Fatalf("unexpected per-group systems: %+v", diag)
		}
		if _, err := model.ValidateAndSanitizeDiagramsReport(*diag); err != nil {
			t.Fatalf("ValidateAndSanitizeDiagramsReport failed on per-group systems: %v", err)
		}
		if _, _, _, err := model.BuildReportsWithDiagrams([]model.WireEvent{
			makeBndEv("SVC-1", "TestOrdersA", "orders", "OrderService", "Orders API"),
			makeBndEv("SVC-2", "TestOrdersB", "orders", "OtherService", "Orders CLI"),
		}, model.BuildOptions{Markdown: true}); err == nil || !strings.Contains(err.Error(), "conflicting system name in group") {
			t.Fatalf("expected same-group system conflict error, got %v", err)
		}

		// Comment-only WireBoundary.System fails closed instead of silently falling back to "System".
		if _, err := model.SanitizeEventSemantics(&model.EventSemantics{
			Boundaries: []model.WireBoundary{{
				Group:  "orders",
				System: "<!--hidden-->",
				Boundary: model.BoundaryFact{
					Kind:  model.BoundaryKindInbound,
					Name:  "Orders API",
					Peer:  "Client",
					Rules: []model.VerifiedRule{{Kind: model.RuleKindAccept, Label: "ok"}},
				},
			}},
		}, "svc", nil, nil); err == nil || !strings.Contains(err.Error(), "empty system name after sanitization") {
			t.Fatalf("expected comment-only WireBoundary.System error, got %v", err)
		}

		// Diff detects omitted system ("" -> default "System") vs explicit system in sorted (Group, Kind, Item) order.
		baseSnap := model.ReportSnapshot{
			Diagrams: &model.DiagramsReport{
				SchemaVersion: model.SchemaVersion,
				Groups: []model.DiagramGroup{{
					Slug:  "orders",
					Title: "Orders",
					Kinds: []string{model.KindBoundaries},
					Boundaries: []model.BoundaryFact{{
						Kind:  model.BoundaryKindInbound,
						Name:  "Orders API",
						Peer:  "Client",
						Rules: []model.VerifiedRule{{Kind: model.RuleKindAccept, Label: "ok"}},
					}},
				}},
			},
		}
		headSnap := model.ReportSnapshot{
			Diagrams: &model.DiagramsReport{
				SchemaVersion: model.SchemaVersion,
				Groups: []model.DiagramGroup{{
					Slug:   "orders",
					Title:  "Orders",
					System: "OrderService",
					Kinds:  []string{model.KindBoundaries},
					Boundaries: []model.BoundaryFact{{
						Kind:  model.BoundaryKindInbound,
						Name:  "Orders API",
						Peer:  "Client",
						Rules: []model.VerifiedRule{{Kind: model.RuleKindAccept, Label: "ok"}},
					}},
				}},
			},
		}
		diff := model.ComputeSemanticDiff(baseSnap, headSnap)
		if !diff.HasChanges || len(diff.DiagramChanges) != 1 || diff.DiagramChanges[0].Item != "system" || diff.DiagramChanges[0].Detail != "System -> OrderService" {
			t.Fatalf("ComputeSemanticDiff(omitted -> explicit system) = %+v", diff.DiagramChanges)
		}
	})
}

func TestRequirementsGraphValidationBuildReloadAndDiff(t *testing.T) {
	t.Parallel()

	makeReqEv := func(modSlug, modTitle, id, qual string, status model.ClaimStatus, reqs []string) model.WireEvent {
		var decl model.DeclaredStatus
		switch status {
		case model.StatusTodo:
			decl = model.DeclaredTodo
		case model.StatusSkipped:
			decl = model.DeclaredSkipped
		default:
			decl = model.DeclaredImplemented
		}
		return model.WireEvent{
			BaseDeclaredStatus: decl,
			ClaimID:            id,
			DeclaredStatus:     decl,
			IDExplicit:         true,
			ModuleSlug:         modSlug,
			ModuleTitle:        modTitle,
			Qualname:           qual,
			Requires:           reqs,
			Source:             &model.SourceLocation{Path: "claim_" + modSlug + "_test.go", Line: 10},
			Status:             status,
			Title:              "Title " + id,
		}
	}

	t.Run("valid cross-module DAG allows open items depending on implemented or open claims", func(t *testing.T) {
		t.Parallel()
		events := []model.WireEvent{
			makeReqEv("core", "Core", "CORE-1", "TestCore1", model.StatusImplemented, nil),
			makeReqEv("api", "API", "API-1", "TestAPI1", model.StatusImplemented, []string{"CORE-1"}),
			makeReqEv("api", "API", "API-TODO", "TestAPITodo", model.StatusTodo, []string{"API-1", "CORE-1"}),
			makeReqEv("api", "API", "API-NEXT", "TestAPINext", model.StatusTodo, []string{"API-TODO"}),
			makeReqEv("api", "API", "API-SKIP", "TestAPISkip", model.StatusSkipped, []string{"API-TODO"}),
		}
		mods, idx, diag, err := model.BuildReportsWithDiagrams(events, model.BuildOptions{Markdown: true})
		if err != nil {
			t.Fatalf("BuildReportsWithDiagrams(valid DAG) error: %v", err)
		}
		if len(mods) != 2 || diag == nil || len(diag.Groups) != 1 || diag.Groups[0].Slug != model.RequirementsGroupSlug || diag.Groups[0].Requirements == nil {
			t.Fatalf("unexpected requirements diagram output: idx=%+v diag=%+v", idx, diag)
		}
		if len(idx.Diagrams) != 1 || idx.Diagrams[0].Claims != 5 || idx.Diagrams[0].Markdown != "diagrams/requirements.md" {
			t.Fatalf("unexpected index diagram summary: %+v", idx.Diagrams)
		}
		rf := diag.Groups[0].Requirements
		if len(rf.Modules) != 2 || len(rf.Requirements) != 5 {
			t.Fatalf("unexpected requirements fact: %+v", rf)
		}
		if edges := model.RequirementEdges(*rf); len(edges) != 5 {
			t.Fatalf("expected 5 dependency edges, got %+v", edges)
		}
		if _, err := model.ValidateAndSanitizeDiagramsReport(*diag); err != nil {
			t.Fatalf("ValidateAndSanitizeDiagramsReport rejected valid requirements diagram: %v", err)
		}
	})

	t.Run("rejects unknown target on full run and omits unresolved target on partial preview", func(t *testing.T) {
		t.Parallel()
		ev := makeReqEv("api", "API", "API-1", "TestAPI1", model.StatusImplemented, []string{"MISSING-1"})
		if _, _, _, err := model.BuildReportsWithDiagrams([]model.WireEvent{ev}, model.BuildOptions{Markdown: true}); err == nil || !strings.Contains(err.Error(), `requires unknown claim "MISSING-1"`) {
			t.Fatalf("expected unknown claim error, got %v", err)
		}
		mods, _, diag, err := model.BuildReportsWithDiagrams([]model.WireEvent{ev}, model.BuildOptions{AllowPartialRequires: true, Markdown: true})
		if err != nil {
			t.Fatalf("BuildReportsWithDiagrams(AllowPartialRequires) error: %v", err)
		}
		if !slices.Equal(mods[0].Claims[0].Requires, []string{"MISSING-1"}) {
			t.Fatalf("ClaimRecord.Requires lost external target in preview: %+v", mods[0].Claims[0].Requires)
		}
		if diag == nil || len(diag.Groups[0].Requirements.Requirements[0].Requires) != 0 {
			t.Fatalf("expected unresolved target omitted from partial RequirementsFact, got %+v", diag)
		}
	})

	t.Run("rejects implemented claims depending on todo, skipped, or broken claims", func(t *testing.T) {
		t.Parallel()
		for _, targetStatus := range []model.ClaimStatus{model.StatusTodo, model.StatusSkipped, model.StatusBroken} {
			events := []model.WireEvent{
				makeReqEv("core", "Core", "CORE-OPEN", "TestOpen", targetStatus, nil),
				makeReqEv("api", "API", "API-1", "TestAPI1", model.StatusImplemented, []string{"CORE-OPEN"}),
			}
			_, _, _, err := model.BuildReportsWithDiagrams(events, model.BuildOptions{Markdown: true})
			if err == nil || !strings.Contains(err.Error(), "cannot require "+string(targetStatus)) {
				t.Fatalf("implemented -> %s err = %v, want grounded status rejection", targetStatus, err)
			}
		}
	})

	t.Run("rejects self-link, 2-node cycle, 3-node cycle, and mismatched case requires", func(t *testing.T) {
		t.Parallel()
		if _, err := model.ValidateAndSanitizeWireEvent(makeReqEv("a", "A", "A-1", "TestA1", model.StatusImplemented, []string{"A-1"}), nil); err == nil || !strings.Contains(err.Error(), "cannot require itself") {
			t.Fatalf("expected self-requirement rejection, got %v", err)
		}

		cycle2 := []model.WireEvent{
			makeReqEv("a", "A", "A-1", "TestA1", model.StatusImplemented, []string{"B-1"}),
			makeReqEv("b", "B", "B-1", "TestB1", model.StatusImplemented, []string{"A-1"}),
		}
		if _, _, _, err := model.BuildReportsWithDiagrams(cycle2, model.BuildOptions{Markdown: true}); err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Fatalf("expected 2-node cycle error, got %v", err)
		}

		cycle3 := []model.WireEvent{
			makeReqEv("a", "A", "A-1", "TestA1", model.StatusTodo, []string{"B-1"}),
			makeReqEv("b", "B", "B-1", "TestB1", model.StatusTodo, []string{"C-1"}),
			makeReqEv("c", "C", "C-1", "TestC1", model.StatusTodo, []string{"A-1"}),
		}
		if _, _, _, err := model.BuildReportsWithDiagrams(cycle3, model.BuildOptions{Markdown: true}); err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Fatalf("expected 3-node cycle error, got %v", err)
		}

		c1 := makeReqEv("a", "A", "A-1", "TestA1", model.StatusImplemented, []string{"BASE-1"})
		c1.IsParameterized = true
		c1.CaseID = "c1"
		c2 := makeReqEv("a", "A", "A-1", "TestA1", model.StatusImplemented, nil)
		c2.IsParameterized = true
		c2.CaseID = "c2"
		base := makeReqEv("a", "A", "BASE-1", "TestBase", model.StatusImplemented, nil)
		if _, _, _, err := model.BuildReportsWithDiagrams([]model.WireEvent{base, c1, c2}, model.BuildOptions{Markdown: true}); err == nil || !strings.Contains(err.Error(), "conflicting per-case claim metadata") {
			t.Fatalf("expected conflicting requires error across parameterized cases, got %v", err)
		}
	})

	t.Run("strict persisted report validation rejects malformed requirements graphs", func(t *testing.T) {
		t.Parallel()
		badCases := []struct {
			name string
			rf   model.RequirementsFact
			want string
		}{
			{
				name: "unknown target",
				rf: model.RequirementsFact{
					Title:   "Claim Requirements",
					Modules: []model.RequirementModule{{Slug: "a", Title: "A"}},
					Requirements: []model.RequirementNode{
						{ID: "A-1", ModuleSlug: "a", Status: model.StatusImplemented, Title: "One", Requires: []string{"NOPE-1"}},
					},
				},
				want: "unknown requirement",
			},
			{
				name: "implemented requiring todo",
				rf: model.RequirementsFact{
					Title:   "Claim Requirements",
					Modules: []model.RequirementModule{{Slug: "a", Title: "A"}},
					Requirements: []model.RequirementNode{
						{ID: "A-1", ModuleSlug: "a", Status: model.StatusImplemented, Title: "One", Requires: []string{"A-2"}},
						{ID: "A-2", ModuleSlug: "a", Status: model.StatusTodo, Title: "Two"},
					},
				},
				want: "cannot require todo",
			},
			{
				name: "cycle",
				rf: model.RequirementsFact{
					Title:   "Claim Requirements",
					Modules: []model.RequirementModule{{Slug: "a", Title: "A"}},
					Requirements: []model.RequirementNode{
						{ID: "A-1", ModuleSlug: "a", Status: model.StatusImplemented, Title: "One", Requires: []string{"A-2"}},
						{ID: "A-2", ModuleSlug: "a", Status: model.StatusImplemented, Title: "Two", Requires: []string{"A-1"}},
					},
				},
				want: "cycle",
			},
			{
				name: "unknown module slug",
				rf: model.RequirementsFact{
					Title:   "Claim Requirements",
					Modules: []model.RequirementModule{{Slug: "a", Title: "A"}},
					Requirements: []model.RequirementNode{
						{ID: "A-1", ModuleSlug: "missing", Status: model.StatusImplemented, Title: "One"},
					},
				},
				want: "unknown module",
			},
		}
		for _, tc := range badCases {
			rf := tc.rf
			_, err := model.ValidateAndSanitizeDiagramsReport(model.DiagramsReport{
				SchemaVersion: model.SchemaVersion,
				Groups: []model.DiagramGroup{{
					Slug:         model.RequirementsGroupSlug,
					Title:        "Requirements",
					Kinds:        []string{model.KindRequirements},
					Requirements: &rf,
				}},
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ValidateAndSanitizeDiagramsReport(%s) = %v, want %q", tc.name, err, tc.want)
			}
		}
	})

	t.Run("merges requirements into custom requirements group and tracks semantic diff cleanly", func(t *testing.T) {
		t.Parallel()
		ev1 := makeReqEv("core", "Core", "CORE-1", "TestCore1", model.StatusImplemented, nil)
		ev1.Semantics = &model.EventSemantics{
			Boundaries: []model.WireBoundary{{
				Group: model.RequirementsGroupSlug,
				Boundary: model.BoundaryFact{
					Kind:  model.BoundaryKindInbound,
					Name:  "API",
					Peer:  "Client",
					Rules: []model.VerifiedRule{{Kind: model.RuleKindAccept, Label: "ok"}},
				},
			}},
		}
		ev2 := makeReqEv("core", "Core", "CORE-2", "TestCore2", model.StatusImplemented, nil)
		modsBase, idxBase, diagBase, err := model.BuildReportsWithDiagrams([]model.WireEvent{ev1, ev2}, model.BuildOptions{Markdown: true})
		if err != nil {
			t.Fatalf("BuildReportsWithDiagrams(base) error: %v", err)
		}
		if len(diagBase.Groups) != 1 || !slices.Equal(diagBase.Groups[0].Kinds, []string{model.KindBoundaries, model.KindRequirements}) {
			t.Fatalf("expected merged requirements+boundaries group, got %+v", diagBase.Groups)
		}

		// Source line shift alone must not trigger a requirements diagram diff.
		ev2LineShift := ev2
		ev2LineShift.Source = &model.SourceLocation{Path: "claim_core_test.go", Line: 99}
		modsShift, idxShift, diagShift, err := model.BuildReportsWithDiagrams([]model.WireEvent{ev1, ev2LineShift}, model.BuildOptions{Markdown: true})
		if err != nil {
			t.Fatalf("BuildReportsWithDiagrams(shift) error: %v", err)
		}
		baseSnap := model.ReportSnapshot{Index: idxBase, Modules: map[string]model.ModuleReport{"core": modsBase[0]}, Diagrams: diagBase}
		shiftSnap := model.ReportSnapshot{Index: idxShift, Modules: map[string]model.ModuleReport{"core": modsShift[0]}, Diagrams: diagShift}
		if d := model.ComputeSemanticDiff(baseSnap, shiftSnap); d.HasChanges {
			t.Fatalf("source line shift produced spurious semantic diff: %+v", d)
		}

		// Adding a Requires edge reports both claim change ("requires") and requirements diagram delta ("dependencies (+1/-0)").
		ev2WithReq := ev2
		ev2WithReq.Requires = []string{"CORE-1"}
		modsHead, idxHead, diagHead, err := model.BuildReportsWithDiagrams([]model.WireEvent{ev1, ev2WithReq}, model.BuildOptions{Markdown: true})
		if err != nil {
			t.Fatalf("BuildReportsWithDiagrams(head) error: %v", err)
		}
		headSnap := model.ReportSnapshot{Index: idxHead, Modules: map[string]model.ModuleReport{"core": modsHead[0]}, Diagrams: diagHead}
		diff := model.ComputeSemanticDiff(baseSnap, headSnap)
		if !diff.HasChanges || len(diff.ClaimsChanged) != 1 || diff.ClaimsChanged[0].Detail != "requires" {
			t.Fatalf("expected ClaimsChanged detail=requires, got %+v", diff)
		}
		if len(diff.DiagramChanges) != 1 || diff.DiagramChanges[0].Kind != model.KindRequirements || diff.DiagramChanges[0].Detail != "dependencies (+1/-0)" {
			t.Fatalf("expected requirements diagram dependencies (+1/-0), got %+v", diff.DiagramChanges)
		}
	})

	t.Run("suites above 256 claims omit unlinked diagram or project linked subgraph", func(t *testing.T) {
		t.Parallel()
		unlinked := make([]model.WireEvent, 260)
		for i := range unlinked {
			id := fmt.Sprintf("BIG-%03d", i+1)
			unlinked[i] = makeReqEv("big", "Big", id, fmt.Sprintf("TestBig%03d", i+1), model.StatusImplemented, nil)
		}
		mods, idx, diag, err := model.BuildReportsWithDiagrams(unlinked, model.BuildOptions{Markdown: true})
		if err != nil {
			t.Fatalf("BuildReportsWithDiagrams(260 unlinked claims) error: %v", err)
		}
		if len(mods) != 1 || len(mods[0].Claims) != 260 || diag != nil || len(idx.Diagrams) != 0 {
			t.Fatalf("expected 260-claim unlinked suite to omit requirements diagram cleanly, got diag=%+v idx.Diagrams=%+v", diag, idx.Diagrams)
		}

		linked := slices.Clone(unlinked)
		linked[1].Requires = []string{"BIG-001"}
		_, _, linkedDiag, err := model.BuildReportsWithDiagrams(linked, model.BuildOptions{Markdown: true})
		if err != nil {
			t.Fatalf("BuildReportsWithDiagrams(260 claims with 1 edge) error: %v", err)
		}
		if linkedDiag == nil || len(linkedDiag.Groups) != 1 || linkedDiag.Groups[0].Requirements == nil || len(linkedDiag.Groups[0].Requirements.Requirements) != 2 {
			t.Fatalf("expected 2-node linked subgraph projection, got %+v", linkedDiag)
		}
	})

	t.Run("partial preview allows implemented requiring broken prerequisite while rejecting todo/skipped", func(t *testing.T) {
		t.Parallel()
		brokenEvents := []model.WireEvent{
			makeReqEv("core", "Core", "CORE-1", "TestCore1", model.StatusBroken, nil),
			makeReqEv("api", "API", "API-1", "TestAPI1", model.StatusImplemented, []string{"CORE-1"}),
		}
		if _, _, _, err := model.BuildReportsWithDiagrams(brokenEvents, model.BuildOptions{AllowPartialRequires: true, Markdown: true}); err != nil {
			t.Fatalf("preview BuildReportsWithDiagrams(implemented -> broken) error: %v", err)
		}
		todoEvents := []model.WireEvent{
			makeReqEv("core", "Core", "CORE-TODO", "TestCoreTodo", model.StatusTodo, nil),
			makeReqEv("api", "API", "API-1", "TestAPI1", model.StatusImplemented, []string{"CORE-TODO"}),
		}
		if _, _, _, err := model.BuildReportsWithDiagrams(todoEvents, model.BuildOptions{AllowPartialRequires: true, Markdown: true}); err == nil || !strings.Contains(err.Error(), "cannot require todo") {
			t.Fatalf("preview BuildReportsWithDiagrams(implemented -> todo) = %v, want grounded rejection", err)
		}
	})

	t.Run("strict report validation rejects duplicate kinds, duplicate requires, non-canonical requirements group, and snapshot mismatch", func(t *testing.T) {
		t.Parallel()
		if _, err := model.ValidateAndSanitizeIndexReport(model.IndexReport{
			SchemaVersion: model.SchemaVersion,
			Markdown:      true,
			DiagramsJSON:  "json/diagrams.json",
			Modules:       []model.ModuleSummary{},
			OpenItems:     []model.OpenItem{},
			Tags:          []model.TagSummary{},
			Diagrams: []model.DiagramSummary{{
				Slug:     "sys",
				Title:    "Sys",
				Claims:   1,
				Kinds:    []string{model.KindBoundaries, model.KindBoundaries},
				Markdown: "diagrams/sys.md",
			}},
		}); err == nil || !strings.Contains(err.Error(), "duplicate diagram kind") {
			t.Fatalf("ValidateAndSanitizeIndexReport(dup kinds) = %v, want duplicate kind error", err)
		}

		if _, err := model.ValidateAndSanitizeDiagramsReport(model.DiagramsReport{
			SchemaVersion: model.SchemaVersion,
			Groups: []model.DiagramGroup{{
				Slug:  "custom",
				Title: "Custom",
				Kinds: []string{model.KindRequirements},
				Requirements: &model.RequirementsFact{
					Title:        "Claim Requirements",
					Modules:      []model.RequirementModule{{Slug: "a", Title: "A"}},
					Requirements: []model.RequirementNode{{ID: "A-1", ModuleSlug: "a", Status: model.StatusImplemented, Title: "One"}},
				},
			}},
		}); err == nil || !strings.Contains(err.Error(), "reserved for group") {
			t.Fatalf("ValidateAndSanitizeDiagramsReport(non-canonical group) = %v, want reserved group error", err)
		}

		if _, err := model.ValidateAndSanitizeModuleReport(model.ModuleReport{
			SchemaVersion: model.SchemaVersion,
			Slug:          "dup",
			Title:         "Dup",
			Claims: []model.ClaimRecord{{
				ID:             "DUP-1",
				Title:          "Dup reqs",
				Status:         model.StatusImplemented,
				DeclaredStatus: model.DeclaredImplemented,
				Qualname:       "TestDup",
				Requires:       []string{"BASE-1", "BASE-1"},
				Cases:          []model.CaseRecord{{Status: model.StatusImplemented}},
			}},
		}, "dup"); err == nil || !strings.Contains(err.Error(), "duplicate required claim ID") {
			t.Fatalf("ValidateAndSanitizeModuleReport(dup requires) = %v, want duplicate required claim ID error", err)
		}
	})
}
