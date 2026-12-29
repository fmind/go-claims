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

	mods, idx, err := model.BuildReports(events, []model.OutputFormat{model.FormatJSON, model.FormatMarkdown}, model.BuildOptions{})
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
		if _, _, err := model.BuildReports(events, model.DefaultFormats(), model.BuildOptions{}); err == nil {
			t.Fatal("expected duplicate claim ID error")
		}
	})

	t.Run("conflicting metadata across cases", func(t *testing.T) {
		t.Parallel()
		events := []model.WireEvent{
			{BaseDeclaredStatus: model.DeclaredImplemented, ClaimID: "SAME-1", DeclaredStatus: model.DeclaredImplemented, ModuleSlug: "a", ModuleTitle: "A", Params: map[string]any{"x": 1}, Qualname: "TestSame", Source: &model.SourceLocation{Path: "a_test.go"}, Status: model.StatusImplemented, Title: "Title A"},
			{BaseDeclaredStatus: model.DeclaredImplemented, ClaimID: "SAME-1", DeclaredStatus: model.DeclaredImplemented, ModuleSlug: "a", ModuleTitle: "A", Params: map[string]any{"x": 2}, Qualname: "TestSame", Source: &model.SourceLocation{Path: "a_test.go"}, Status: model.StatusImplemented, Title: "Title B"},
		}
		if _, _, err := model.BuildReports(events, model.DefaultFormats(), model.BuildOptions{}); err == nil {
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
			IsParametrized:     true,
			ModuleSlug:         "cap",
			ModuleTitle:        "Cap",
			Params:             map[string]any{"i": fmt.Sprintf("%03d", i)},
			Qualname:           "TestCap",
			Source:             &model.SourceLocation{Path: "cap_test.go"},
			Status:             status,
			Title:              "Capped claim",
		})
	}

	mods, _, err := model.BuildReports(events, model.DefaultFormats(), model.BuildOptions{})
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

	mods, _, err := model.BuildReports(events, model.DefaultFormats(), model.BuildOptions{IncludeSourceLines: true})
	if err != nil {
		t.Fatalf("BuildReports() unexpected error: %v", err)
	}
	if got := mods[0].Claims[0].Source.Line; got != 17 {
		t.Errorf("Source.Line = %d, want 17", got)
	}
}

func TestBuildReportsOpenItemAnchorsMatchHeading(t *testing.T) {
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

	_, idxNoFn, err := model.BuildReports(events, model.DefaultFormats(), model.BuildOptions{})
	if err != nil {
		t.Fatalf("BuildReports(nil AnchorFunc) unexpected error: %v", err)
	}
	if idxNoFn.OpenItems[0].Anchor != "" {
		t.Errorf("OpenItem.Anchor without AnchorFunc = %q, want empty", idxNoFn.OpenItems[0].Anchor)
	}

	_, idx, err := model.BuildReports(events, model.DefaultFormats(), model.BuildOptions{
		AnchorFunc: func(model.ModuleReport) map[string]string {
			return map[string]string{"LIFE-TODO": "life-todo-planned-todo-check"}
		},
	})
	if err != nil {
		t.Fatalf("BuildReports() unexpected error: %v", err)
	}
	if got := idx.OpenItems[0].Anchor; got != "life-todo-planned-todo-check" {
		t.Errorf("OpenItem.Anchor = %q, want %q", got, "life-todo-planned-todo-check")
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
			mods, _, err := model.BuildReports(events, model.DefaultFormats(), model.BuildOptions{})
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
		if _, _, err := model.BuildReports(events, model.DefaultFormats(), model.BuildOptions{}); err == nil {
			t.Fatal("expected error for conflicting module titles")
		}
	})

	t.Run("rejects conflicting non-empty module descriptions", func(t *testing.T) {
		t.Parallel()
		events := []model.WireEvent{
			{BaseDeclaredStatus: model.DeclaredImplemented, ClaimID: "MOD-1", DeclaredStatus: model.DeclaredImplemented, ModuleSlug: "mod", ModuleTitle: "Mod", ModuleDescription: "Desc A", Qualname: "TestOne", Source: &model.SourceLocation{Path: "mod_test.go"}, Status: model.StatusImplemented, Title: "One"},
			{BaseDeclaredStatus: model.DeclaredImplemented, ClaimID: "MOD-2", DeclaredStatus: model.DeclaredImplemented, ModuleSlug: "mod", ModuleTitle: "Mod", ModuleDescription: "Desc B", Qualname: "TestTwo", Source: &model.SourceLocation{Path: "mod_test.go"}, Status: model.StatusImplemented, Title: "Two"},
		}
		if _, _, err := model.BuildReports(events, model.DefaultFormats(), model.BuildOptions{}); err == nil {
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
			if _, _, err := model.BuildReports([]model.WireEvent{tc.ev}, model.DefaultFormats(), model.BuildOptions{}); err == nil {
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
		mods, _, err := model.BuildReports([]model.WireEvent{ev}, model.DefaultFormats(), model.BuildOptions{})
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

	firstMods, _, err := model.BuildReports([]model.WireEvent{ev}, model.DefaultFormats(), model.BuildOptions{})
	if err != nil {
		t.Fatalf("BuildReports() error: %v", err)
	}
	wantParams := firstMods[0].Claims[0].Cases[0].Params
	for range 40 {
		mods, _, err := model.BuildReports([]model.WireEvent{ev}, model.DefaultFormats(), model.BuildOptions{})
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

	mods, _, err := model.BuildReports([]model.WireEvent{c5, c4, c3, c2, c1}, model.DefaultFormats(), model.BuildOptions{})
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

	mods, idx, err := model.BuildReports(events, model.DefaultFormats(), model.BuildOptions{})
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
	mods, _, err := model.BuildReports([]model.WireEvent{ev}, model.DefaultFormats(), model.BuildOptions{})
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

func TestCaseRecordNameRoundTripSanitizeAndSort(t *testing.T) {
	t.Parallel()

	events := []model.WireEvent{
		{
			BaseDeclaredStatus: model.DeclaredImplemented,
			CaseName:           "zulu\n\x1b[31mcase",
			ClaimID:            "NAME-1",
			DeclaredStatus:     model.DeclaredImplemented,
			IDExplicit:         true,
			IsParametrized:     true,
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
			CaseName:           "alpha",
			ClaimID:            "NAME-1",
			DeclaredStatus:     model.DeclaredImplemented,
			IDExplicit:         true,
			IsParametrized:     true,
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
			IsParametrized:     true,
			ModuleSlug:         "names",
			ModuleTitle:        "Names",
			Params:             map[string]any{"x": 3},
			Qualname:           "TestNames",
			Source:             &model.SourceLocation{Path: "claim_names_test.go"},
			Status:             model.StatusImplemented,
			Title:              "Named cases",
		},
	}

	mods, _, err := model.BuildReports(events, model.DefaultFormats(), model.BuildOptions{})
	if err != nil {
		t.Fatalf("BuildReports() error: %v", err)
	}
	cases := mods[0].Claims[0].Cases
	if len(cases) != 3 {
		t.Fatalf("got %d cases, want 3", len(cases))
	}
	if cases[0].Name != "" || cases[1].Name != "alpha" {
		t.Fatalf("unexpected case name order: [%q %q %q]", cases[0].Name, cases[1].Name, cases[2].Name)
	}
	if strings.ContainsAny(cases[2].Name, "\r\n\x1b") || !strings.HasPrefix(cases[2].Name, "zulu") {
		t.Fatalf("unsanitized case name: %q", cases[2].Name)
	}
	raw, err := json.Marshal(cases[0])
	if err != nil {
		t.Fatalf("Marshal anonymous case: %v", err)
	}
	if strings.Contains(string(raw), `"name"`) {
		t.Fatalf("anonymous case emitted name key: %s", raw)
	}
	rawNamed, err := json.Marshal(cases[1])
	if err != nil {
		t.Fatalf("Marshal named case: %v", err)
	}
	var roundTrip model.CaseRecord
	if err := json.Unmarshal(rawNamed, &roundTrip, json.RejectUnknownMembers(true)); err != nil {
		t.Fatalf("Unmarshal named case: %v", err)
	}
	if roundTrip.Name != "alpha" {
		t.Fatalf("round-trip Name = %q, want %q", roundTrip.Name, "alpha")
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
	if _, _, err := model.BuildReports(events, model.DefaultFormats(), model.BuildOptions{}); err == nil || !strings.Contains(err.Error(), "conflicting section description") {
		t.Fatalf("BuildReports(conflicting section desc) err = %v, want conflicting section description", err)
	}
}
