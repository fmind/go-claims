package storage_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/render"
	"github.com/fmind/go-claims/internal/storage"
)

func TestConfineSubdirRejectsEscapesAndSymlinks(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(repo, "symdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Intra-root relative symlink must also be rejected.
	if err := os.Symlink("real", filepath.Join(repo, "relsym")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "plainfile"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	valid := []string{"claims", "docs/claims", filepath.Join(repo, "claims")}
	for _, raw := range valid {
		t.Run("valid/"+filepath.Base(raw), func(t *testing.T) {
			t.Parallel()
			rel, err := storage.ConfineSubdir(repo, raw)
			if err != nil {
				t.Fatalf("ConfineSubdir(%q) unexpected error: %v", raw, err)
			}
			if rel == "" || rel == "." {
				t.Errorf("ConfineSubdir(%q) returned %q", raw, rel)
			}
		})
	}

	invalid := []string{
		"",
		".",
		"..",
		"../outside",
		outside,
		"claims/\x00bad",
		"symdir",
		"symdir/nested",
		"relsym",
		"plainfile/sub",
	}
	for _, raw := range invalid {
		t.Run("invalid/"+raw, func(t *testing.T) {
			t.Parallel()
			if rel, err := storage.ConfineSubdir(repo, raw); err == nil {
				t.Fatalf("ConfineSubdir(%q) expected error, got %q", raw, rel)
			}
		})
	}
}

func TestWriteCheckAndPrunePreservesContextAndUnowned(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	claimsDir := filepath.Join(repo, "claims")
	if err := os.MkdirAll(claimsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	contextPath := filepath.Join(claimsDir, "CONTEXT.md")
	if err := os.WriteFile(contextPath, []byte("# Hand-written context\n\nOrder service living specs.\n\n## Details\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	notesPath := filepath.Join(claimsDir, "NOTES.md")
	if err := os.WriteFile(notesPath, []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if hasCtx, summary := storage.ReadContextSummary(repo, "claims"); !hasCtx || summary != "Order service living specs." {
		t.Fatalf("ReadContextSummary() = (%v, %q), want (true, %q)", hasCtx, summary, "Order service living specs.")
	}
	// Verify subheadings and comment-prefixed fences never get promoted as a lead paragraph.
	for _, badCtx := range []string{
		"# Context\n\n## Non-Goals\n\nShould not become lead.\n",
		"# Context\n\n<!--x-->~~~mermaid\nflowchart LR\n",
	} {
		tmpRepo := t.TempDir()
		if err := os.MkdirAll(filepath.Join(tmpRepo, "claims"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmpRepo, "claims", "CONTEXT.md"), []byte(badCtx), 0o644); err != nil {
			t.Fatal(err)
		}
		if hasCtx, summary := storage.ReadContextSummary(tmpRepo, "claims"); !hasCtx || summary != "" {
			t.Fatalf("ReadContextSummary(%q) = (%v, %q), want (true, \"\")", badCtx, hasCtx, summary)
		}
	}
	if !storage.HasContextFile(repo, "claims") {
		t.Fatal("expected HasContextFile to detect regular CONTEXT.md")
	}

	indexV1 := `{"counts":{"broken":0,"implemented":2,"skipped":0,"todo":0,"total":2},"markdown":true,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","markdown":"alpha.md","slug":"alpha","title":"Alpha"},{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/beta.json","markdown":"beta.md","slug":"beta","title":"Beta"}],"open_items":[],"schema_version":5,"tags":[]}` + "\n"
	filesV1 := map[string]string{
		"README.md":       "# Claims\n",
		"alpha.md":        "# Alpha\n",
		"beta.md":         "# Beta\n",
		"json/index.json": indexV1,
		"json/alpha.json": "{\"schema_version\":5,\"slug\":\"alpha\"}\n",
		"json/beta.json":  "{\"schema_version\":5,\"slug\":\"beta\"}\n",
	}

	if err := storage.WriteClaimsDir(repo, "claims", filesV1); err != nil {
		t.Fatalf("WriteClaimsDir(v1) error: %v", err)
	}

	// Check passes cleanly when synced.
	diffs, unified, err := storage.CheckClaimsDir(repo, "claims", filesV1)
	if err != nil {
		t.Fatalf("CheckClaimsDir(synced) error: %v", err)
	}
	if len(diffs) != 0 || unified != "" {
		t.Fatalf("expected no drift, got diffs=%v unified=%q", diffs, unified)
	}

	// Remove beta and update alpha -> check detects outdated and stale without modifying disk.
	indexV2 := `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"markdown":true,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","markdown":"alpha.md","slug":"alpha","title":"Alpha"}],"open_items":[],"schema_version":5,"tags":[]}` + "\n"
	filesV2 := map[string]string{
		"README.md":       "# Claims\n",
		"alpha.md":        "# Alpha Updated\n",
		"json/index.json": indexV2,
		"json/alpha.json": "{\"schema_version\":5,\"slug\":\"alpha\"}\n",
	}
	diffs, unified, err = storage.CheckClaimsDir(repo, "claims", filesV2)
	if err != nil {
		t.Fatalf("CheckClaimsDir(drifted) error: %v", err)
	}
	if len(diffs) == 0 || !strings.Contains(unified, "+# Alpha Updated") {
		t.Fatalf("expected drift diff, got diffs=%v unified=%q", diffs, unified)
	}
	// Disk still holds beta.md after read-only check.
	if _, err := os.Stat(filepath.Join(claimsDir, "beta.md")); err != nil {
		t.Fatalf("read-only check deleted beta.md: %v", err)
	}

	// Write v2 -> prunes beta.md and json/beta.json, preserves CONTEXT.md and NOTES.md.
	if err := storage.WriteClaimsDir(repo, "claims", filesV2); err != nil {
		t.Fatalf("WriteClaimsDir(v2) error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(claimsDir, "beta.md")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected beta.md to be pruned, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(claimsDir, "json", "beta.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected json/beta.json to be pruned, err=%v", err)
	}
	if _, err := os.Stat(contextPath); err != nil {
		t.Errorf("CONTEXT.md was removed: %v", err)
	}
	if _, err := os.Stat(notesPath); err != nil {
		t.Errorf("NOTES.md was removed: %v", err)
	}
}

func TestStorageRefusesUnownedOverwriteSymlinksAndTamperedIndex(t *testing.T) {
	t.Parallel()

	t.Run("refuses unowned existing file matching generated slug", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		claimsDir := filepath.Join(repo, "claims")
		if err := os.MkdirAll(claimsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(claimsDir, "alpha.md"), []byte("hand-written"), 0o644); err != nil {
			t.Fatal(err)
		}
		files := map[string]string{
			"README.md":       "# Claims\n",
			"alpha.md":        "# Generated\n",
			"json/index.json": `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"markdown":true,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","markdown":"alpha.md","slug":"alpha","title":"Alpha"}],"open_items":[],"schema_version":5,"tags":[]}` + "\n",
			"json/alpha.json": "{}\n",
		}
		if err := storage.WriteClaimsDir(repo, "claims", files); err == nil {
			t.Fatal("expected error refusing to overwrite unowned alpha.md")
		}
	})

	t.Run("refuses tampered index traversal", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		jsonDir := filepath.Join(repo, "claims", "json")
		if err := os.MkdirAll(jsonDir, 0o755); err != nil {
			t.Fatal(err)
		}
		tampered := `{"schema_version":5,"markdown":true,"modules":[{"slug":"../evil","json":"json/../evil.json","markdown":"../evil.md"}]}`
		if err := os.WriteFile(filepath.Join(jsonDir, "index.json"), []byte(tampered), 0o644); err != nil {
			t.Fatal(err)
		}
		files := map[string]string{
			"README.md":       "# Claims\n",
			"json/index.json": `{"schema_version":5,"markdown":true,"modules":[]}` + "\n",
		}
		if err := storage.WriteClaimsDir(repo, "claims", files); err == nil {
			t.Fatal("expected error on tampered index.json")
		}
	})

	t.Run("refuses symlinked target file and symlinked CONTEXT", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		outside := t.TempDir()
		target := filepath.Join(outside, "secret.txt")
		if err := os.WriteFile(target, []byte("secret"), 0o644); err != nil {
			t.Fatal(err)
		}
		claimsDir := filepath.Join(repo, "claims")
		if err := os.MkdirAll(claimsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(claimsDir, "CONTEXT.md")); err != nil {
			t.Fatal(err)
		}
		if storage.HasContextFile(repo, "claims") {
			t.Error("HasContextFile must return false for symlinked CONTEXT.md")
		}
		if err := os.Symlink(target, filepath.Join(claimsDir, "README.md")); err != nil {
			t.Fatal(err)
		}
		files := map[string]string{
			"README.md":       "# Claims\n",
			"json/index.json": `{"schema_version":5,"markdown":true,"modules":[]}` + "\n",
		}
		if err := storage.WriteClaimsDir(repo, "claims", files); err == nil {
			t.Fatal("expected error refusing symlinked README.md")
		}
	})

	t.Run("schema version mismatch fails closed on check and write", func(t *testing.T) {
		t.Parallel()
		for _, oldIdx := range []string{
			`{"schema_version":1,"formats":["json","markdown"],"modules":[]}`,
			`{"schema_version":2,"markdown":true,"modules":[]}`,
			`{"schema_version":3,"markdown":true,"modules":[]}`,
			`{"schema_version":4,"markdown":true,"modules":[]}`,
		} {
			repo := t.TempDir()
			jsonDir := filepath.Join(repo, "claims", "json")
			if err := os.MkdirAll(jsonDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(jsonDir, "index.json"), []byte(oldIdx), 0o644); err != nil {
				t.Fatal(err)
			}
			files := map[string]string{
				"README.md":       "# Claims\n",
				"json/index.json": `{"schema_version":5,"markdown":true,"modules":[]}` + "\n",
			}
			if _, _, err := storage.CheckClaimsDir(repo, "claims", files); !errors.Is(err, storage.ErrSchemaVersionMismatch) {
				t.Fatalf("CheckClaimsDir(%s) err = %v, want ErrSchemaVersionMismatch", oldIdx, err)
			}
			if err := storage.WriteClaimsDir(repo, "claims", files); !errors.Is(err, storage.ErrSchemaVersionMismatch) {
				t.Fatalf("WriteClaimsDir(%s) err = %v, want ErrSchemaVersionMismatch", oldIdx, err)
			}
		}
	})

	t.Run("refuses symlinked json dir and json file", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		outside := t.TempDir()
		claimsDir := filepath.Join(repo, "claims")
		if err := os.MkdirAll(claimsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(claimsDir, "json")); err != nil {
			t.Fatal(err)
		}
		files := map[string]string{
			"README.md":       "# Claims\n",
			"json/index.json": `{"schema_version":5,"markdown":true,"modules":[]}` + "\n",
		}
		if err := storage.WriteClaimsDir(repo, "claims", files); err == nil {
			t.Fatal("expected error refusing symlinked json dir")
		}

		repo2 := t.TempDir()
		jsonDir2 := filepath.Join(repo2, "claims", "json")
		if err := os.MkdirAll(jsonDir2, 0o755); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(outside, "alpha.json")
		if err := os.WriteFile(target, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(jsonDir2, "alpha.json")); err != nil {
			t.Fatal(err)
		}
		files2 := map[string]string{
			"README.md":       "# Claims\n",
			"json/index.json": `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"markdown":true,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","markdown":"alpha.md","slug":"alpha","title":"Alpha"}],"open_items":[],"schema_version":5,"tags":[]}` + "\n",
			"json/alpha.json": "{}\n",
		}
		if err := storage.WriteClaimsDir(repo2, "claims", files2); err == nil {
			t.Fatal("expected error refusing symlinked json/alpha.json")
		}
	})
}

func TestFormatTransitionPruningAndDiffTruncation(t *testing.T) {
	t.Parallel()

	t.Run("json,markdown to json-only prunes markdown files", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		paired := map[string]string{
			"README.md":       "# Claims\n",
			"alpha.md":        "# Alpha\n",
			"json/index.json": `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"markdown":true,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","markdown":"alpha.md","slug":"alpha","title":"Alpha"}],"open_items":[],"schema_version":5,"tags":[]}` + "\n",
			"json/alpha.json": "{\"schema_version\":5,\"slug\":\"alpha\"}\n",
		}
		if err := storage.WriteClaimsDir(repo, "claims", paired); err != nil {
			t.Fatalf("WriteClaimsDir(paired) error: %v", err)
		}
		jsonOnly := map[string]string{
			"json/index.json": `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"markdown":false,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","slug":"alpha","title":"Alpha"}],"open_items":[],"schema_version":5,"tags":[]}` + "\n",
			"json/alpha.json": "{\"schema_version\":5,\"slug\":\"alpha\"}\n",
		}
		if err := storage.WriteClaimsDir(repo, "claims", jsonOnly); err != nil {
			t.Fatalf("WriteClaimsDir(jsonOnly) error: %v", err)
		}
		for _, gone := range []string{"README.md", "alpha.md"} {
			if _, err := os.Stat(filepath.Join(repo, "claims", gone)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected %s to be pruned, err=%v", gone, err)
			}
		}
		if _, err := os.Stat(filepath.Join(repo, "claims", "json", "alpha.json")); err != nil {
			t.Fatalf("expected json/alpha.json to remain, err=%v", err)
		}
	})

	t.Run("empty vs trailing newline produces valid diff", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		indexJSON := `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"markdown":true,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","markdown":"alpha.md","slug":"alpha","title":"Alpha"}],"open_items":[],"schema_version":5,"tags":[]}` + "\n"
		files := map[string]string{
			"README.md":       "# Claims\n",
			"alpha.md":        "\n",
			"json/index.json": indexJSON,
			"json/alpha.json": "{\"schema_version\":5,\"slug\":\"alpha\"}\n",
		}
		if err := storage.WriteClaimsDir(repo, "claims", files); err != nil {
			t.Fatalf("WriteClaimsDir error: %v", err)
		}
		if err := os.WriteFile(filepath.Join(repo, "claims", "alpha.md"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		diffs, unified, err := storage.CheckClaimsDir(repo, "claims", files)
		if err != nil {
			t.Fatalf("CheckClaimsDir error: %v", err)
		}
		if !slices.Contains(diffs, "outdated: alpha.md") {
			t.Fatalf("diffs = %v, want outdated: alpha.md", diffs)
		}
		if !strings.Contains(unified, "@@ -0,0 +1,1 @@") {
			t.Errorf("unified diff missing empty newline hunk:\n%s", unified)
		}
	})

	t.Run("unified diff truncates at MaxDiffLines", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		var oldLines, newLines strings.Builder
		for range storage.MaxDiffLines + 15 {
			oldLines.WriteString("old line\n")
			newLines.WriteString("new line\n")
		}
		oldFiles := map[string]string{
			"README.md":       oldLines.String(),
			"json/index.json": `{"counts":{"broken":0,"implemented":0,"skipped":0,"todo":0,"total":0},"markdown":true,"modules":[],"open_items":[],"schema_version":5,"tags":[]}` + "\n",
		}
		newFiles := map[string]string{
			"README.md":       newLines.String(),
			"json/index.json": oldFiles["json/index.json"],
		}
		if err := storage.WriteClaimsDir(repo, "claims", oldFiles); err != nil {
			t.Fatalf("WriteClaimsDir(old) error: %v", err)
		}
		diffs, unified, err := storage.CheckClaimsDir(repo, "claims", newFiles)
		if err != nil {
			t.Fatalf("CheckClaimsDir error: %v", err)
		}
		if len(diffs) != 1 {
			t.Fatalf("diffs = %v, want 1 outdated entry", diffs)
		}
		if !strings.Contains(unified, "... (diff truncated; rerun generate to update)") {
			t.Fatalf("expected truncation marker in unified diff:\n%s", unified)
		}
	})
}

func TestCheckClaimsDirTrailingNewlineDriftShowsUnifiedDiff(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	indexJSON := `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"markdown":true,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","markdown":"alpha.md","slug":"alpha","title":"Alpha"}],"open_items":[],"schema_version":5,"tags":[]}` + "\n"
	files := map[string]string{
		"README.md":       "# Claims\n",
		"alpha.md":        "# Alpha\n",
		"json/index.json": indexJSON,
		"json/alpha.json": "{\"schema_version\":5,\"slug\":\"alpha\"}\n",
	}
	if err := storage.WriteClaimsDir(repo, "claims", files); err != nil {
		t.Fatalf("WriteClaimsDir error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, "claims", "alpha.md"), []byte("# Alpha"), 0o644); err != nil {
		t.Fatal(err)
	}

	diffs, unified, err := storage.CheckClaimsDir(repo, "claims", files)
	if err != nil {
		t.Fatalf("CheckClaimsDir error: %v", err)
	}
	if !slices.Contains(diffs, "outdated: alpha.md") {
		t.Fatalf("diffs = %v, want outdated: alpha.md", diffs)
	}
	for _, want := range []string{
		"--- a/alpha.md",
		"+++ b/alpha.md",
		"-# Alpha",
		"+# Alpha",
		`\ No newline at end of file`,
	} {
		if !strings.Contains(unified, want) {
			t.Errorf("unified diff missing %q:\n%s", want, unified)
		}
	}
}

func TestStorageIndexValidationAndStaleSymlinkFailClosed(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		index string
		want  string
	}{
		{name: "missing markdown", index: `{"schema_version":5,"modules":[]}`, want: "missing markdown"},
		{name: "invalid markdown type", index: `{"schema_version":5,"markdown":"yes","modules":[]}`, want: "corrupt or invalid"},
		{name: "unknown formats field", index: `{"schema_version":5,"formats":["json"],"markdown":false,"modules":[]}`, want: "corrupt or invalid"},
		{name: "oversized index", index: strings.Repeat(" ", storage.MaxIndexJSONBytes+1), want: "oversized"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := t.TempDir()
			jsonDir := filepath.Join(repo, "claims", "json")
			if err := os.MkdirAll(jsonDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(jsonDir, "index.json"), []byte(tc.index), 0o644); err != nil {
				t.Fatal(err)
			}
			files := map[string]string{
				"README.md":       "# Claims\n",
				"json/index.json": `{"schema_version":5,"markdown":true,"modules":[]}` + "\n",
			}
			if err := storage.WriteClaimsDir(repo, "claims", files); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("WriteClaimsDir(%s) err = %v, want %q", tc.name, err, tc.want)
			}
			if _, _, err := storage.CheckClaimsDir(repo, "claims", files); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("CheckClaimsDir(%s) err = %v, want %q", tc.name, err, tc.want)
			}
		})
	}

	t.Run("check fails closed on symlinked stale file", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		outside := t.TempDir()
		target := filepath.Join(outside, "target.md")
		if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		v1 := map[string]string{
			"README.md":       "# Claims\n",
			"old.md":          "# Old\n",
			"json/index.json": `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"markdown":true,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/old.json","markdown":"old.md","slug":"old","title":"Old"}],"open_items":[],"schema_version":5,"tags":[]}` + "\n",
			"json/old.json":   "{\"schema_version\":5,\"slug\":\"old\"}\n",
		}
		if err := storage.WriteClaimsDir(repo, "claims", v1); err != nil {
			t.Fatal(err)
		}
		oldPath := filepath.Join(repo, "claims", "old.md")
		if err := os.Remove(oldPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, oldPath); err != nil {
			t.Fatal(err)
		}
		v2 := map[string]string{
			"README.md":       "# Claims\n",
			"json/index.json": `{"counts":{"broken":0,"implemented":0,"skipped":0,"todo":0,"total":0},"markdown":true,"modules":[],"open_items":[],"schema_version":5,"tags":[]}` + "\n",
		}
		if _, _, err := storage.CheckClaimsDir(repo, "claims", v2); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("CheckClaimsDir(symlinked stale) err = %v, want symlink error", err)
		}
		if err := storage.WriteClaimsDir(repo, "claims", v2); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("WriteClaimsDir(symlinked stale) err = %v, want symlink error", err)
		}
	})
}

func TestOwnershipIndexParityWithModelIndexReport(t *testing.T) {
	t.Parallel()

	reason := "pending milestone"
	idx := model.IndexReport{
		Counts:   model.StatusCounts{Broken: 0, Implemented: 1, Skipped: 0, Todo: 1, Total: 2},
		Markdown: true,
		Modules: []model.ModuleSummary{
			{
				Counts:   model.StatusCounts{Broken: 0, Implemented: 1, Skipped: 0, Todo: 1, Total: 2},
				JSON:     "json/alpha.json",
				Markdown: "alpha.md",
				Slug:     "alpha",
				Summary:  "Alpha summary.",
				Title:    "Alpha",
			},
		},
		OpenItems: []model.OpenItem{
			{
				ID:          "ALPHA-1",
				IDExplicit:  true,
				ModuleSlug:  "alpha",
				ModuleTitle: "Alpha",
				Reason:      &reason,
				Status:      model.StatusTodo,
				Title:       "Pending",
			},
		},
		SchemaVersion: model.SchemaVersion,
		Tags: []model.TagSummary{
			{
				Counts: model.StatusCounts{Broken: 0, Implemented: 1, Skipped: 0, Todo: 1, Total: 2},
				Tag:    "core",
			},
		},
	}

	idxJSON, err := render.RenderJSON(idx)
	if err != nil {
		t.Fatalf("RenderJSON(idx) error: %v", err)
	}
	repo := t.TempDir()
	files := map[string]string{
		"README.md":       "# Claims\n",
		"alpha.md":        "# Alpha\n",
		"json/index.json": idxJSON,
		"json/alpha.json": "{\"schema_version\":5,\"slug\":\"alpha\"}\n",
	}
	if err := storage.WriteClaimsDir(repo, "claims", files); err != nil {
		t.Fatalf("WriteClaimsDir(initial) error: %v", err)
	}
	diffs, _, err := storage.CheckClaimsDir(repo, "claims", files)
	if err != nil || len(diffs) != 0 {
		t.Fatalf("CheckClaimsDir rejected valid model.IndexReport: diffs=%v err=%v", diffs, err)
	}
	if err := storage.WriteClaimsDir(repo, "claims", files); err != nil {
		t.Fatalf("WriteClaimsDir(second) rejected valid model.IndexReport: %v", err)
	}
}

func TestDiagramArtifactOwnershipPruningAndTamperRejection(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	idxWithDiagrams := `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"diagrams":[{"claims":1,"kinds":["packages"],"markdown":"diagrams/packages.md","slug":"packages","title":"Packages"}],"diagrams_json":"json/diagrams.json","markdown":true,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/arch.json","markdown":"arch.md","slug":"arch","title":"Arch"}],"open_items":[],"schema_version":5,"tags":[]}` + "\n"
	v1 := map[string]string{
		"README.md":            "# Claims\n",
		"arch.md":              "# Arch\n",
		"diagrams/packages.md": "# Packages\n\n```mermaid\nflowchart TB\n  a --> b\n```\n",
		"json/arch.json":       "{\"schema_version\":5,\"slug\":\"arch\"}\n",
		"json/diagrams.json":   "{\"groups\":[],\"schema_version\":5}\n",
		"json/index.json":      idxWithDiagrams,
	}
	if err := storage.WriteClaimsDir(repo, "claims", v1); err != nil {
		t.Fatalf("WriteClaimsDir(v1) error: %v", err)
	}
	if diffs, _, err := storage.CheckClaimsDir(repo, "claims", v1); err != nil || len(diffs) != 0 {
		t.Fatalf("CheckClaimsDir(v1) diffs=%v err=%v", diffs, err)
	}

	// Transition from markdown+diagrams to json-only prunes diagrams/packages.md and empty diagrams/ dir.
	idxJSONOnly := `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"diagrams":[{"claims":1,"kinds":["packages"],"slug":"packages","title":"Packages"}],"diagrams_json":"json/diagrams.json","markdown":false,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/arch.json","slug":"arch","title":"Arch"}],"open_items":[],"schema_version":5,"tags":[]}` + "\n"
	vJSONOnly := map[string]string{
		"json/arch.json":     "{\"schema_version\":5,\"slug\":\"arch\"}\n",
		"json/diagrams.json": "{\"groups\":[],\"schema_version\":5}\n",
		"json/index.json":    idxJSONOnly,
	}
	if err := storage.WriteClaimsDir(repo, "claims", vJSONOnly); err != nil {
		t.Fatalf("WriteClaimsDir(json-only) error: %v", err)
	}
	for _, gone := range []string{"README.md", "arch.md", "diagrams/packages.md", "diagrams"} {
		if _, err := os.Stat(filepath.Join(repo, "claims", filepath.FromSlash(gone))); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected %s to be pruned under json-only, err=%v", gone, err)
		}
	}
	if _, err := os.Stat(filepath.Join(repo, "claims", "json", "diagrams.json")); err != nil {
		t.Fatalf("expected json/diagrams.json to remain under json-only: %v", err)
	}

	// Restore v1, place an unowned user note inside diagrams/, then remove diagrams -> unowned file stays intact.
	if err := storage.WriteClaimsDir(repo, "claims", v1); err != nil {
		t.Fatalf("WriteClaimsDir(restore v1) error: %v", err)
	}
	unownedDiag := filepath.Join(repo, "claims", "diagrams", "CUSTOM.md")
	if err := os.WriteFile(unownedDiag, []byte("# Custom\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	idxNoDiagrams := `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"markdown":true,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/arch.json","markdown":"arch.md","slug":"arch","title":"Arch"}],"open_items":[],"schema_version":5,"tags":[]}` + "\n"
	v2 := map[string]string{
		"README.md":       "# Claims\n",
		"arch.md":         "# Arch\n",
		"json/arch.json":  "{\"schema_version\":5,\"slug\":\"arch\"}\n",
		"json/index.json": idxNoDiagrams,
	}
	if err := storage.WriteClaimsDir(repo, "claims", v2); err != nil {
		t.Fatalf("WriteClaimsDir(v2) error: %v", err)
	}
	for _, gone := range []string{"diagrams/packages.md", "json/diagrams.json"} {
		if _, err := os.Stat(filepath.Join(repo, "claims", filepath.FromSlash(gone))); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected %s to be pruned, err=%v", gone, err)
		}
	}
	if _, err := os.Stat(unownedDiag); err != nil {
		t.Fatalf("unowned diagrams/CUSTOM.md should have been preserved: %v", err)
	}

	// Reject tampered diagram entries: invalid slug, reserved slug, duplicate slug, mismatched markdown, and unknown fields.
	for _, tc := range []struct {
		name    string
		tamper  string
		wantErr string
	}{
		{
			name:    "invalid diagram slug",
			tamper:  `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"diagrams":[{"claims":1,"kinds":["packages"],"markdown":"diagrams/../escape.md","slug":"../escape","title":"Packages"}],"diagrams_json":"json/diagrams.json","markdown":true,"modules":[],"open_items":[],"schema_version":5,"tags":[]}` + "\n",
			wantErr: "invalid diagram slug",
		},
		{
			name:    "reserved diagram slug",
			tamper:  `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"diagrams":[{"claims":1,"kinds":["packages"],"markdown":"diagrams/context.md","slug":"context","title":"Context"}],"diagrams_json":"json/diagrams.json","markdown":true,"modules":[],"open_items":[],"schema_version":5,"tags":[]}` + "\n",
			wantErr: "reserved diagram slug",
		},
		{
			name:    "duplicate diagram slug",
			tamper:  `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"diagrams":[{"claims":1,"kinds":["packages"],"markdown":"diagrams/packages.md","slug":"packages","title":"Packages"},{"claims":1,"kinds":["entities"],"markdown":"diagrams/packages.md","slug":"packages","title":"Packages"}],"diagrams_json":"json/diagrams.json","markdown":true,"modules":[],"open_items":[],"schema_version":5,"tags":[]}` + "\n",
			wantErr: "duplicate diagram slug",
		},
		{
			name:    "tampered diagram markdown path",
			tamper:  `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"diagrams":[{"claims":1,"kinds":["packages"],"markdown":"other.md","slug":"packages","title":"Packages"}],"diagrams_json":"json/diagrams.json","markdown":true,"modules":[],"open_items":[],"schema_version":5,"tags":[]}` + "\n",
			wantErr: "tampered diagram markdown",
		},
		{
			name:    "unknown diagram field rejected",
			tamper:  `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"diagrams":[{"claims":1,"files":["diagrams/packages.mmd"],"kinds":["packages"],"markdown":"diagrams/packages.md","slug":"packages","title":"Packages"}],"diagrams_json":"json/diagrams.json","markdown":true,"modules":[],"open_items":[],"schema_version":5,"tags":[]}` + "\n",
			wantErr: "corrupt or invalid",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			localRepo := t.TempDir()
			jsonDir := filepath.Join(localRepo, "claims", "json")
			if err := os.MkdirAll(jsonDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(jsonDir, "index.json"), []byte(tc.tamper), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := storage.WriteClaimsDir(localRepo, "claims", v2); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("WriteClaimsDir(%s) err = %v, want %q", tc.name, err, tc.wantErr)
			}
		})
	}

	// Reject overlong generated filenames before pruning or writing index.json.
	t.Run("rejects overlong filename before write", func(t *testing.T) {
		t.Parallel()
		localRepo := t.TempDir()
		overlong := strings.Repeat("a", 200) + ".md"
		badFiles := map[string]string{
			"README.md":       "# Claims\n",
			overlong:          "# Too Long\n",
			"json/index.json": `{"counts":{"broken":0,"implemented":0,"skipped":0,"todo":0,"total":0},"markdown":true,"modules":[],"open_items":[],"schema_version":5,"tags":[]}` + "\n",
		}
		if err := storage.WriteClaimsDir(localRepo, "claims", badFiles); err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("WriteClaimsDir(overlong) err = %v, want exceeds error", err)
		}
	})

	// Reject symlinked claims/diagrams/<slug>.md and symlinked claims/diagrams directory.
	t.Run("refuses symlinked diagram file and diagrams dir", func(t *testing.T) {
		t.Parallel()
		outside := t.TempDir()
		symFileRepo := t.TempDir()
		diagramsDir := filepath.Join(symFileRepo, "claims", "diagrams")
		if err := os.MkdirAll(diagramsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(outside, "packages.md")
		if err := os.WriteFile(target, []byte("# Packages\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(diagramsDir, "packages.md")); err != nil {
			t.Fatal(err)
		}
		if err := storage.WriteClaimsDir(symFileRepo, "claims", v1); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("WriteClaimsDir(symlinked diagrams/packages.md) err = %v, want symlink error", err)
		}

		symDirRepo := t.TempDir()
		claimsDir2 := filepath.Join(symDirRepo, "claims")
		if err := os.MkdirAll(claimsDir2, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(claimsDir2, "diagrams")); err != nil {
			t.Fatal(err)
		}
		if err := storage.WriteClaimsDir(symDirRepo, "claims", v1); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("WriteClaimsDir(symlinked diagrams dir) err = %v, want symlink error", err)
		}
	})
}

func TestLoadSnapshotValidatesConfinementAndResanitizes(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	claimsDir := filepath.Join(repo, "claims")
	jsonDir := filepath.Join(claimsDir, "json")
	if err := os.MkdirAll(jsonDir, 0o755); err != nil {
		t.Fatal(err)
	}
	idxJSON := `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"diagrams":[{"claims":1,"kinds":["boundaries"],"markdown":"diagrams/sys.md","slug":"sys","title":"Sys"}],"diagrams_json":"json/diagrams.json","markdown":true,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/auth.json","markdown":"auth.md","slug":"auth","title":"Auth"}],"open_items":[],"schema_version":5,"tags":[]}` + "\n"
	modJSON := `{"claims":[{"cases":[{"params":{},"reason":null,"records":[{"key":"api_key","value":"leaked-raw-secret"}],"status":"implemented","steps":[]}],"declared_status":"implemented","id":"AUTH-1","id_explicit":true,"qualname":"TestAuth","section":null,"source":{"path":"claim_auth_test.go"},"status":"implemented","summary":"Ok","tags":[],"title":"Auth <!-- hidden --> https://u:pass@example.com"}],"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"description":"Auth","schema_version":5,"slug":"auth","title":"Auth"}` + "\n"
	diagJSON := `{"groups":[{"boundaries":[{"kind":"inbound","name":"API","peer":"Client","rules":[{"kind":"accept","label":"ok"}],"transport":"HTTP"}],"kinds":["boundaries"],"slug":"sys","system":"Demo","title":"Sys"}],"schema_version":5}` + "\n"
	if err := os.WriteFile(filepath.Join(jsonDir, "index.json"), []byte(idxJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jsonDir, "auth.json"), []byte(modJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jsonDir, "diagrams.json"), []byte(diagJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	snap, err := storage.LoadSnapshot(claimsDir)
	if err != nil {
		t.Fatalf("LoadSnapshot() error: %v", err)
	}
	cl := snap.Modules["auth"].Claims[0]
	if strings.Contains(cl.Title, "hidden") || strings.Contains(cl.Title, "u:pass") {
		t.Fatalf("LoadSnapshot did not re-sanitize claim title: %q", cl.Title)
	}
	if got := cl.Cases[0].Records[0].Value; got != "***" {
		t.Fatalf("LoadSnapshot did not mask sensitive record value: %#v", got)
	}
	if snap.Diagrams == nil || len(snap.Diagrams.Groups) != 1 {
		t.Fatalf("LoadSnapshot missing diagrams: %+v", snap.Diagrams)
	}

	// Reject wire-only "group" field inside diagrams.json (fail-closed schema parity).
	wireLeakDir := filepath.Join(t.TempDir(), "wireleak")
	wireLeakJSONDir := filepath.Join(wireLeakDir, "json")
	if err := os.MkdirAll(wireLeakJSONDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wireLeakJSONDir, "index.json"), []byte(idxJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wireLeakJSONDir, "auth.json"), []byte(modJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	badDiag := `{"groups":[{"boundaries":[{"group":"injected","kind":"inbound","name":"API","peer":"Client","rules":[{"kind":"accept","label":"ok"}]}],"kinds":["boundaries"],"slug":"sys","title":"Sys"}],"schema_version":5}` + "\n"
	if err := os.WriteFile(filepath.Join(wireLeakJSONDir, "diagrams.json"), []byte(badDiag), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.LoadSnapshot(wireLeakDir); err == nil || !strings.Contains(err.Error(), `unknown object member name "group"`) {
		t.Fatalf("LoadSnapshot(wire-only group) err = %v, want unknown object member name error", err)
	}

	// Symlinked snapshot directory (with and without trailing slash) is refused.
	symDir := filepath.Join(t.TempDir(), "sym")
	if err := os.Symlink(claimsDir, symDir); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.LoadSnapshot(symDir); err == nil {
		t.Fatal("LoadSnapshot accepted symlinked snapshot directory")
	}
	if _, err := storage.LoadSnapshot(symDir + string(os.PathSeparator)); err == nil {
		t.Fatal("LoadSnapshot accepted symlinked snapshot directory with trailing slash")
	}

	// Untrusted snapshot with invalid status enum or obfuscated HTML comment or nested secret map is rejected/redacted.
	badDir := filepath.Join(t.TempDir(), "bad")
	badJSONDir := filepath.Join(badDir, "json")
	if err := os.MkdirAll(badJSONDir, 0o755); err != nil {
		t.Fatal(err)
	}
	badIdx := `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"markdown":false,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/auth.json","slug":"auth","title":"Auth"}],"open_items":[],"schema_version":5,"tags":[]}` + "\n"
	badStatusMod := `{"claims":[{"cases":[{"params":{},"reason":null,"records":[],"status":"implemented","steps":[]}],"declared_status":"implemented","id":"AUTH-1","id_explicit":true,"qualname":"TestAuth","section":null,"source":{"path":"claim_auth_test.go"},"status":"implemented](javascript:alert(1))","summary":"","tags":[],"title":"Bad"}],"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"description":"","schema_version":5,"slug":"auth","title":"Auth"}` + "\n"
	if err := os.WriteFile(filepath.Join(badJSONDir, "index.json"), []byte(badIdx), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badJSONDir, "auth.json"), []byte(badStatusMod), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.LoadSnapshot(badDir); err == nil || !strings.Contains(err.Error(), "invalid status") {
		t.Fatalf("LoadSnapshot(bad status) err = %v, want invalid status error", err)
	}

	// Re-sanitization strips obfuscated HTML comments and masks nested secret maps + overlong/obfuscated/clipped sensitive keys.
	overlongKey := strings.Repeat("a", 410) + "_password"
	clippedKey := "token_" + strings.Repeat("b", 130) + "_count"
	cleanMod := `{"claims":[{"cases":[{"params":{},"reason":null,"records":[{"key":"` + overlongKey + `","value":"raw-pw"},{"key":"meta","value":{"api_key":"raw-nested-key","note":"<\u200b!-- hidden -->ok"}},{"key":"pass<!--x-->word","value":"raw-split-pw"},{"key":"` + clippedKey + `","value":"raw-clipped-tok"}],"status":"implemented","steps":[]}],"declared_status":"implemented","id":"AUTH-1","id_explicit":true,"qualname":"TestAuth","section":null,"source":{"path":"claim_auth_test.go"},"status":"implemented","summary":"","tags":[],"title":"<\u200b!-- split -->Clean"}],"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"description":"","schema_version":5,"slug":"auth","title":"Auth"}` + "\n"
	if err := os.WriteFile(filepath.Join(badJSONDir, "auth.json"), []byte(cleanMod), 0o644); err != nil {
		t.Fatal(err)
	}
	sanSnap, err := storage.LoadSnapshot(badDir)
	if err != nil {
		t.Fatalf("LoadSnapshot(resanitize) error: %v", err)
	}
	sanCl := sanSnap.Modules["auth"].Claims[0]
	if strings.Contains(sanCl.Title, "split") || strings.Contains(sanCl.Title, "<!--") {
		t.Fatalf("split HTML comment survived resanitizeText: %q", sanCl.Title)
	}
	recs := sanCl.Cases[0].Records
	if recs[0].Value != "***" {
		t.Fatalf("overlong sensitive key not masked: %#v", recs[0].Value)
	}
	if recs[2].Value != "***" || recs[3].Value != "***" {
		t.Fatalf("obfuscated or clipped sensitive record key not masked: %#v", recs)
	}
	metaMap, _ := recs[1].Value.(map[string]any)
	noteStr, _ := metaMap["note"].(string)
	if metaMap["api_key"] != "***" || strings.Contains(noteStr, "hidden") {
		t.Fatalf("nested record map not re-sanitized: %#v", metaMap)
	}

	// LoadSnapshot rejects missing markdown boolean and mismatched idx.Diagrams vs diagrams.json.
	noMDBoolDir := filepath.Join(t.TempDir(), "nomdbool")
	if err := os.MkdirAll(filepath.Join(noMDBoolDir, "json"), 0o755); err != nil {
		t.Fatal(err)
	}
	noMDBoolIdx := `{"counts":{"broken":0,"implemented":0,"skipped":0,"todo":0,"total":0},"modules":[],"open_items":[],"schema_version":5,"tags":[]}`
	if err := os.WriteFile(filepath.Join(noMDBoolDir, "json", "index.json"), []byte(noMDBoolIdx), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.LoadSnapshot(noMDBoolDir); err == nil || !strings.Contains(err.Error(), "missing markdown flag") {
		t.Fatalf("LoadSnapshot(missing markdown flag) err = %v, want missing markdown flag", err)
	}

	mismatchDir := filepath.Join(t.TempDir(), "diagmismatch")
	if err := os.MkdirAll(filepath.Join(mismatchDir, "json"), 0o755); err != nil {
		t.Fatal(err)
	}
	mismatchIdx := `{"counts":{"broken":0,"implemented":0,"skipped":0,"todo":0,"total":0},"diagrams":[{"claims":1,"kinds":["boundaries"],"slug":"sys","title":"Sys"}],"diagrams_json":"json/diagrams.json","markdown":false,"modules":[],"open_items":[],"schema_version":5,"tags":[]}`
	mismatchDiag := `{"groups":[{"boundaries":[{"kind":"inbound","name":"API","peer":"Client","rules":[{"kind":"accept","label":"ok"}]}],"kinds":["boundaries"],"slug":"other","title":"Other"}],"schema_version":5}`
	if err := os.WriteFile(filepath.Join(mismatchDir, "json", "index.json"), []byte(mismatchIdx), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mismatchDir, "json", "diagrams.json"), []byte(mismatchDiag), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.LoadSnapshot(mismatchDir); err == nil || !strings.Contains(err.Error(), `missing from json/diagrams.json`) {
		t.Fatalf("LoadSnapshot(diagram group mismatch) err = %v, want group mismatch error", err)
	}

	// LoadSnapshot rejects tampered duplicate kinds, cross-module Requires violations, and mismatched requirements_markdown ownership.
	for _, tc := range []struct {
		name    string
		idx     string
		mods    map[string]string
		diag    string
		wantErr string
	}{
		{
			name:    "duplicate kinds in index.json",
			idx:     `{"counts":{"broken":0,"implemented":0,"skipped":0,"todo":0,"total":0},"diagrams":[{"claims":1,"kinds":["boundaries","boundaries"],"slug":"sys","title":"Sys"}],"diagrams_json":"json/diagrams.json","markdown":false,"modules":[],"open_items":[],"schema_version":5,"tags":[]}`,
			diag:    `{"groups":[{"boundaries":[{"kind":"inbound","name":"API","peer":"Client","rules":[{"kind":"accept","label":"ok"}]}],"kinds":["boundaries"],"slug":"sys","title":"Sys"}],"schema_version":5}`,
			wantErr: "duplicate diagram kind",
		},
		{
			name: "dangling cross-module requires in module JSON",
			idx:  `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"markdown":false,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/auth.json","slug":"auth","title":"Auth"}],"open_items":[],"schema_version":5,"tags":[]}`,
			mods: map[string]string{
				"auth.json": `{"claims":[{"cases":[{"params":{},"reason":null,"records":[],"status":"implemented","steps":[]}],"declared_status":"implemented","id":"AUTH-1","id_explicit":true,"qualname":"TestAuth","requires":["MISSING-1"],"section":null,"source":{"path":"claim_auth_test.go"},"status":"implemented","summary":"","tags":[],"title":"Auth"}],"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"description":"","schema_version":5,"slug":"auth","title":"Auth"}`,
			},
			wantErr: `requires unknown claim "MISSING-1"`,
		},
		{
			name: "unexpected requirements_markdown without requires edges",
			idx:  `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"markdown":true,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/auth.json","markdown":"auth.md","slug":"auth","title":"Auth"}],"open_items":[],"requirements_markdown":"diagrams/requirements.md","schema_version":5,"tags":[]}`,
			mods: map[string]string{
				"auth.json": `{"claims":[{"cases":[{"params":{},"reason":null,"records":[],"status":"implemented","steps":[]}],"declared_status":"implemented","id":"AUTH-1","id_explicit":true,"qualname":"TestAuth","section":null,"source":{"path":"claim_auth_test.go"},"status":"implemented","summary":"","tags":[],"title":"Auth"}],"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"description":"","schema_version":5,"slug":"auth","title":"Auth"}`,
			},
			wantErr: "requirements_markdown",
		},
		{
			name:    "non-canonical requirements_markdown path",
			idx:     `{"counts":{"broken":0,"implemented":0,"skipped":0,"todo":0,"total":0},"markdown":true,"modules":[],"open_items":[],"requirements_markdown":"diagrams/other.md","schema_version":5,"tags":[]}`,
			wantErr: "requirements_markdown",
		},
		{
			name:    "requirements_markdown set when markdown is false",
			idx:     `{"counts":{"broken":0,"implemented":0,"skipped":0,"todo":0,"total":0},"markdown":false,"modules":[],"open_items":[],"requirements_markdown":"diagrams/requirements.md","schema_version":5,"tags":[]}`,
			wantErr: "requirements_markdown",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(t.TempDir(), "snap")
			jsonDir := filepath.Join(dir, "json")
			if err := os.MkdirAll(jsonDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(jsonDir, "index.json"), []byte(tc.idx), 0o644); err != nil {
				t.Fatal(err)
			}
			for name, body := range tc.mods {
				if err := os.WriteFile(filepath.Join(jsonDir, name), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.diag != "" {
				if err := os.WriteFile(filepath.Join(jsonDir, "diagrams.json"), []byte(tc.diag), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := storage.LoadSnapshot(dir); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("LoadSnapshot(%s) err = %v, want %q", tc.name, err, tc.wantErr)
			}
		})
	}

	// ReadContextSummary strips inline Markdown link syntax and multi-line HTML comments.
	ctxRepo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ctxRepo, "claims"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctxBody := "<!--\nMaintainer note\n-->\n\n# Context\n\nBudgets that complement [claims/README.md](README.md) and `fmind --help`.\n"
	if err := os.WriteFile(filepath.Join(ctxRepo, "claims", "CONTEXT.md"), []byte(ctxBody), 0o644); err != nil {
		t.Fatal(err)
	}
	hasCtx, summary := storage.ReadContextSummary(ctxRepo, "claims")
	wantSummary := "Budgets that complement claims/README.md and `fmind --help`."
	if !hasCtx || summary != wantSummary {
		t.Fatalf("ReadContextSummary() = (%v, %q), want (true, %q)", hasCtx, summary, wantSummary)
	}
}

func TestStoragePrunesRequirementsMarkdownAndEmptyDiagramsDir(t *testing.T) {
	t.Parallel()

	withReq := map[string]string{
		"README.md":                "# Claims\n",
		"alpha.md":                 "# Alpha\n",
		"diagrams/requirements.md": "# Requirements\n",
		"json/index.json":          `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"markdown":true,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","markdown":"alpha.md","slug":"alpha","title":"Alpha"}],"open_items":[],"requirements_markdown":"diagrams/requirements.md","schema_version":5,"tags":[]}` + "\n",
		"json/alpha.json":          "{}\n",
	}
	transitions := []struct {
		name  string
		files map[string]string
	}{
		{
			name: "zero edges removes requirements.md and empty diagrams dir",
			files: map[string]string{
				"README.md":       "# Claims\n",
				"alpha.md":        "# Alpha\n",
				"json/index.json": `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"markdown":true,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","markdown":"alpha.md","slug":"alpha","title":"Alpha"}],"open_items":[],"schema_version":5,"tags":[]}` + "\n",
				"json/alpha.json": "{}\n",
			},
		},
		{
			name: "markdown false removes requirements.md and empty diagrams dir",
			files: map[string]string{
				"json/index.json": `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"markdown":false,"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","slug":"alpha","title":"Alpha"}],"open_items":[],"schema_version":5,"tags":[]}` + "\n",
				"json/alpha.json": "{}\n",
			},
		},
	}

	for _, tc := range transitions {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := t.TempDir()
			if err := storage.WriteClaimsDir(repo, "claims", withReq); err != nil {
				t.Fatalf("WriteClaimsDir(withReq) error: %v", err)
			}
			reqPath := filepath.Join(repo, "claims", "diagrams", "requirements.md")
			if _, err := os.Stat(reqPath); err != nil {
				t.Fatalf("expected requirements.md to exist: %v", err)
			}
			if err := storage.WriteClaimsDir(repo, "claims", tc.files); err != nil {
				t.Fatalf("WriteClaimsDir(next) error: %v", err)
			}
			if _, err := os.Stat(reqPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected requirements.md to be pruned, err=%v", err)
			}
			if _, err := os.Stat(filepath.Join(repo, "claims", "diagrams")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected empty diagrams/ dir to be removed, err=%v", err)
			}
		})
	}
}

func TestStorageMultiComponentClaimsDirAndIntermediateSymlink(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	nestedDir := filepath.Join(repo, "docs", "claims")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nestedDir, "CONTEXT.md"), []byte("# Context\n\nNested claims context.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if hasCtx, summary := storage.ReadContextSummary(repo, "docs/claims"); !hasCtx || summary != "Nested claims context." {
		t.Fatalf("ReadContextSummary(docs/claims) = (%v, %q)", hasCtx, summary)
	}
	files := map[string]string{
		"README.md":       "# Claims\n",
		"json/index.json": `{"counts":{"broken":0,"implemented":0,"skipped":0,"todo":0,"total":0},"markdown":true,"modules":[],"open_items":[],"schema_version":5,"tags":[]}` + "\n",
	}
	if err := storage.WriteClaimsDir(repo, "docs/claims", files); err != nil {
		t.Fatalf("WriteClaimsDir(docs/claims) error: %v", err)
	}
	if diffs, _, err := storage.CheckClaimsDir(repo, "docs/claims", files); err != nil || len(diffs) != 0 {
		t.Fatalf("CheckClaimsDir(docs/claims) = (%v, %v), want clean", diffs, err)
	}

	// Symlinked intermediate directory inside repoRoot must be rejected.
	realTarget := filepath.Join(repo, "real-docs")
	if err := os.MkdirAll(filepath.Join(realTarget, "claims"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realTarget, filepath.Join(repo, "sym-docs")); err != nil {
		t.Fatal(err)
	}
	if err := storage.WriteClaimsDir(repo, "sym-docs/claims", files); err == nil {
		t.Fatal("expected WriteClaimsDir to reject symlinked intermediate dir")
	}
	if storage.HasContextFile(repo, "sym-docs/claims") {
		t.Fatal("expected HasContextFile to reject symlinked intermediate dir")
	}
}
