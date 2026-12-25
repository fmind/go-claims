package storage_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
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
	if err := os.WriteFile(contextPath, []byte("# Hand-written context\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	notesPath := filepath.Join(claimsDir, "NOTES.md")
	if err := os.WriteFile(notesPath, []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if !storage.HasContextFile(repo, "claims") {
		t.Fatal("expected HasContextFile to detect regular CONTEXT.md")
	}

	indexV1 := `{"counts":{"broken":0,"implemented":2,"skipped":0,"todo":0,"total":2},"formats":["json","markdown"],"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","markdown":"alpha.md","slug":"alpha","title":"Alpha"},{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/beta.json","markdown":"beta.md","slug":"beta","title":"Beta"}],"open_items":[],"schema_version":1,"tags":[]}` + "\n"
	filesV1 := map[string]string{
		"README.md":       "# Claims\n",
		"alpha.md":        "# Alpha\n",
		"beta.md":         "# Beta\n",
		"json/index.json": indexV1,
		"json/alpha.json": "{\"schema_version\":1,\"slug\":\"alpha\"}\n",
		"json/beta.json":  "{\"schema_version\":1,\"slug\":\"beta\"}\n",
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
	indexV2 := `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"formats":["json","markdown"],"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","markdown":"alpha.md","slug":"alpha","title":"Alpha"}],"open_items":[],"schema_version":1,"tags":[]}` + "\n"
	filesV2 := map[string]string{
		"README.md":       "# Claims\n",
		"alpha.md":        "# Alpha Updated\n",
		"json/index.json": indexV2,
		"json/alpha.json": "{\"schema_version\":1,\"slug\":\"alpha\"}\n",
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
			"json/index.json": `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"formats":["json","markdown"],"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","markdown":"alpha.md","slug":"alpha","title":"Alpha"}],"open_items":[],"schema_version":1,"tags":[]}` + "\n",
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
		tampered := `{"schema_version":1,"formats":["json","markdown"],"modules":[{"slug":"../evil","json":"json/../evil.json","markdown":"../evil.md"}]}`
		if err := os.WriteFile(filepath.Join(jsonDir, "index.json"), []byte(tampered), 0o644); err != nil {
			t.Fatal(err)
		}
		files := map[string]string{
			"README.md":       "# Claims\n",
			"json/index.json": `{"schema_version":1,"formats":["json","markdown"],"modules":[]}` + "\n",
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
			"json/index.json": `{"schema_version":1,"formats":["json","markdown"],"modules":[]}` + "\n",
		}
		if err := storage.WriteClaimsDir(repo, "claims", files); err == nil {
			t.Fatal("expected error refusing symlinked README.md")
		}
	})

	t.Run("schema version mismatch fails closed on check and write", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		jsonDir := filepath.Join(repo, "claims", "json")
		if err := os.MkdirAll(jsonDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(jsonDir, "index.json"), []byte(`{"schema_version":99,"modules":[]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		files := map[string]string{
			"README.md":       "# Claims\n",
			"json/index.json": `{"schema_version":1,"formats":["json","markdown"],"modules":[]}` + "\n",
		}
		if _, _, err := storage.CheckClaimsDir(repo, "claims", files); !errors.Is(err, storage.ErrSchemaVersionMismatch) {
			t.Fatalf("CheckClaimsDir() err = %v, want ErrSchemaVersionMismatch", err)
		}
		if err := storage.WriteClaimsDir(repo, "claims", files); !errors.Is(err, storage.ErrSchemaVersionMismatch) {
			t.Fatalf("WriteClaimsDir() err = %v, want ErrSchemaVersionMismatch", err)
		}
	})

	t.Run("markdown-only mode accepts CRLF generated marker", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		claimsDir := filepath.Join(repo, "claims")
		if err := os.MkdirAll(claimsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		crlfMarker := strings.TrimSuffix(model.GeneratedMarkdownMarker, "\n") + "\r\n"
		if err := os.WriteFile(filepath.Join(claimsDir, "README.md"), []byte(crlfMarker+"\r\n# Claims\r\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(claimsDir, "old.md"), []byte(crlfMarker+"\r\n# Old\r\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		next := map[string]string{
			"README.md": model.GeneratedMarkdownMarker + "\n# Claims\n",
			"new.md":    model.GeneratedMarkdownMarker + "\n# New\n",
		}
		if err := storage.WriteClaimsDir(repo, "claims", next); err != nil {
			t.Fatalf("WriteClaimsDir(CRLF) unexpected error: %v", err)
		}
		if _, err := os.Stat(filepath.Join(claimsDir, "old.md")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected CRLF-marked old.md to be pruned, err=%v", err)
		}
	})

	t.Run("markdown-only mode refuses differing unowned markdown files", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		claimsDir := filepath.Join(repo, "claims")
		if err := os.MkdirAll(claimsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(claimsDir, "README.md"), []byte("# Hand-written docs\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		files := map[string]string{
			"README.md": "# Claims\n",
			"alpha.md":  "# Alpha\n",
		}
		if err := storage.WriteClaimsDir(repo, "claims", files); err == nil {
			t.Fatal("WriteClaimsDir(hasJSON=false) overwrote unowned README.md")
		}
		if _, _, err := storage.CheckClaimsDir(repo, "claims", files); err == nil {
			t.Fatal("CheckClaimsDir(hasJSON=false) accepted unowned README.md")
		}
		got, err := os.ReadFile(filepath.Join(claimsDir, "README.md"))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "# Hand-written docs\n" {
			t.Fatalf("unowned README.md was mutated: %q", string(got))
		}
	})

	t.Run("markdown-only mode succeeds on fresh dir and identical bytes", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		files := map[string]string{
			"README.md": model.GeneratedMarkdownMarker + "\n# Claims\n",
			"alpha.md":  model.GeneratedMarkdownMarker + "\n# Alpha\n",
		}
		if err := storage.WriteClaimsDir(repo, "claims", files); err != nil {
			t.Fatalf("WriteClaimsDir(fresh) error: %v", err)
		}
		if diffs, _, err := storage.CheckClaimsDir(repo, "claims", files); err != nil || len(diffs) != 0 {
			t.Fatalf("CheckClaimsDir(identical) diffs=%v err=%v", diffs, err)
		}
	})

	t.Run("markdown-only day-2 check diffs, updates, and prunes marked files only", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		claimsDir := filepath.Join(repo, "claims")
		if err := os.MkdirAll(claimsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(claimsDir, "CONTEXT.md"), []byte("# Context\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(claimsDir, "NOTES.md"), []byte("# Notes\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		v1 := map[string]string{
			"README.md": model.GeneratedMarkdownMarker + "\n# Claims\n",
			"alpha.md":  model.GeneratedMarkdownMarker + "\n# Alpha\n",
			"beta.md":   model.GeneratedMarkdownMarker + "\n# Beta\n",
		}
		if err := storage.WriteClaimsDir(repo, "claims", v1); err != nil {
			t.Fatalf("WriteClaimsDir(v1) error: %v", err)
		}
		v2 := map[string]string{
			"README.md": model.GeneratedMarkdownMarker + "\n# Claims\n",
			"alpha.md":  model.GeneratedMarkdownMarker + "\n# Alpha Updated\n",
		}
		diffs, unified, err := storage.CheckClaimsDir(repo, "claims", v2)
		if err != nil {
			t.Fatalf("CheckClaimsDir(v2) unexpected error: %v", err)
		}
		if len(diffs) != 2 || diffs[0] != "outdated: alpha.md" || diffs[1] != "stale: beta.md" {
			t.Fatalf("diffs = %v, want [outdated: alpha.md stale: beta.md]", diffs)
		}
		if !strings.Contains(unified, "+# Alpha Updated") {
			t.Fatalf("expected unified diff for alpha.md, got:\n%s", unified)
		}
		if err := storage.WriteClaimsDir(repo, "claims", v2); err != nil {
			t.Fatalf("WriteClaimsDir(v2) unexpected error: %v", err)
		}
		if _, err := os.Stat(filepath.Join(claimsDir, "beta.md")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected beta.md to be pruned, err=%v", err)
		}
		for _, keep := range []string{"CONTEXT.md", "NOTES.md", "alpha.md", "README.md"} {
			if _, err := os.Stat(filepath.Join(claimsDir, keep)); err != nil {
				t.Errorf("expected %s to remain, err=%v", keep, err)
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
			"json/index.json": `{"schema_version":1,"formats":["json","markdown"],"modules":[]}` + "\n",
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
			"json/index.json": `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"formats":["json","markdown"],"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","markdown":"alpha.md","slug":"alpha","title":"Alpha"}],"open_items":[],"schema_version":1,"tags":[]}` + "\n",
			"json/alpha.json": "{}\n",
		}
		if err := storage.WriteClaimsDir(repo2, "claims", files2); err == nil {
			t.Fatal("expected error refusing symlinked json/alpha.json")
		}
	})
}

func TestFormatTransitionPruningAndDiffTruncation(t *testing.T) {
	t.Parallel()

	t.Run("json,markdown to markdown-only removes json dir", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		paired := map[string]string{
			"README.md":       "# Claims\n",
			"alpha.md":        "# Alpha\n",
			"json/index.json": `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"formats":["json","markdown"],"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","markdown":"alpha.md","slug":"alpha","title":"Alpha"}],"open_items":[],"schema_version":1,"tags":[]}` + "\n",
			"json/alpha.json": "{\"schema_version\":1,\"slug\":\"alpha\"}\n",
		}
		if err := storage.WriteClaimsDir(repo, "claims", paired); err != nil {
			t.Fatalf("WriteClaimsDir(paired) error: %v", err)
		}
		mdOnly := map[string]string{
			"README.md": "# Claims\n",
			"alpha.md":  "# Alpha\n",
		}
		if err := storage.WriteClaimsDir(repo, "claims", mdOnly); err != nil {
			t.Fatalf("WriteClaimsDir(mdOnly) error: %v", err)
		}
		if _, err := os.Stat(filepath.Join(repo, "claims", "json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected claims/json dir to be removed, err=%v", err)
		}
		if _, err := os.Stat(filepath.Join(repo, "claims", "alpha.md")); err != nil {
			t.Fatalf("expected alpha.md to remain, err=%v", err)
		}
	})

	t.Run("json,markdown to json-only prunes markdown files", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		paired := map[string]string{
			"README.md":       "# Claims\n",
			"alpha.md":        "# Alpha\n",
			"json/index.json": `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"formats":["json","markdown"],"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","markdown":"alpha.md","slug":"alpha","title":"Alpha"}],"open_items":[],"schema_version":1,"tags":[]}` + "\n",
			"json/alpha.json": "{\"schema_version\":1,\"slug\":\"alpha\"}\n",
		}
		if err := storage.WriteClaimsDir(repo, "claims", paired); err != nil {
			t.Fatalf("WriteClaimsDir(paired) error: %v", err)
		}
		jsonOnly := map[string]string{
			"json/index.json": `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"formats":["json"],"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","slug":"alpha","title":"Alpha"}],"open_items":[],"schema_version":1,"tags":[]}` + "\n",
			"json/alpha.json": "{\"schema_version\":1,\"slug\":\"alpha\"}\n",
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

	t.Run("json,markdown to markdown-only prunes slugs after index before index.json", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("chmod 0o555 does not block unlink on Windows or as root")
		}
		repo := t.TempDir()
		paired := map[string]string{
			"README.md":       "# Claims\n",
			"zulu.md":         "# Zulu\n",
			"json/index.json": `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"formats":["json","markdown"],"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/zulu.json","markdown":"zulu.md","slug":"zulu","title":"Zulu"}],"open_items":[],"schema_version":1,"tags":[]}` + "\n",
			"json/zulu.json":  "{\"schema_version\":1,\"slug\":\"zulu\"}\n",
		}
		if err := storage.WriteClaimsDir(repo, "claims", paired); err != nil {
			t.Fatalf("WriteClaimsDir(paired) error: %v", err)
		}
		jsonDir := filepath.Join(repo, "claims", "json")
		if err := os.Chmod(jsonDir, 0o555); err != nil {
			t.Fatalf("chmod 0o555 failed: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(jsonDir, 0o755) })

		mdOnly := map[string]string{
			"README.md": "# Claims\n",
			"zulu.md":   "# Zulu\n",
		}
		err := storage.WriteClaimsDir(repo, "claims", mdOnly)
		if err == nil {
			t.Fatal("expected prune failure on read-only json dir")
		}
		if !strings.Contains(err.Error(), "json/zulu.json") {
			t.Fatalf("expected prune to fail on json/zulu.json before json/index.json, got: %v", err)
		}
		if _, statErr := os.Stat(filepath.Join(jsonDir, "index.json")); statErr != nil {
			t.Fatalf("expected json/index.json to remain intact after failed prune, err=%v", statErr)
		}

		if err := os.Chmod(jsonDir, 0o755); err != nil {
			t.Fatalf("chmod 0o755 failed: %v", err)
		}
		if err := storage.WriteClaimsDir(repo, "claims", mdOnly); err != nil {
			t.Fatalf("WriteClaimsDir(mdOnly) after restoring perms error: %v", err)
		}
		if _, statErr := os.Stat(jsonDir); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("expected claims/json dir to be removed, err=%v", statErr)
		}
		if err := storage.WriteClaimsDir(repo, "claims", paired); err != nil {
			t.Fatalf("WriteClaimsDir(paired) re-enable error: %v", err)
		}
	})

	t.Run("empty vs trailing newline produces valid diff", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		indexJSON := `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"formats":["json","markdown"],"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","markdown":"alpha.md","slug":"alpha","title":"Alpha"}],"open_items":[],"schema_version":1,"tags":[]}` + "\n"
		files := map[string]string{
			"README.md":       "# Claims\n",
			"alpha.md":        "\n",
			"json/index.json": indexJSON,
			"json/alpha.json": "{\"schema_version\":1,\"slug\":\"alpha\"}\n",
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
			"json/index.json": `{"counts":{"broken":0,"implemented":0,"skipped":0,"todo":0,"total":0},"formats":["json","markdown"],"modules":[],"open_items":[],"schema_version":1,"tags":[]}` + "\n",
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
	indexJSON := `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"formats":["json","markdown"],"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/alpha.json","markdown":"alpha.md","slug":"alpha","title":"Alpha"}],"open_items":[],"schema_version":1,"tags":[]}` + "\n"
	files := map[string]string{
		"README.md":       "# Claims\n",
		"alpha.md":        "# Alpha\n",
		"json/index.json": indexJSON,
		"json/alpha.json": "{\"schema_version\":1,\"slug\":\"alpha\"}\n",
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
		{name: "missing formats", index: `{"schema_version":1,"modules":[]}`, want: "missing formats"},
		{name: "empty formats", index: `{"schema_version":1,"formats":[],"modules":[]}`, want: "empty formats"},
		{name: "invalid format", index: `{"schema_version":1,"formats":["xml"],"modules":[]}`, want: "invalid format"},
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
				"json/index.json": `{"schema_version":1,"formats":["json","markdown"],"modules":[]}` + "\n",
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
			"json/index.json": `{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"formats":["json","markdown"],"modules":[{"counts":{"broken":0,"implemented":1,"skipped":0,"todo":0,"total":1},"json":"json/old.json","markdown":"old.md","slug":"old","title":"Old"}],"open_items":[],"schema_version":1,"tags":[]}` + "\n",
			"json/old.json":   "{\"schema_version\":1,\"slug\":\"old\"}\n",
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
			"json/index.json": `{"counts":{"broken":0,"implemented":0,"skipped":0,"todo":0,"total":0},"formats":["json","markdown"],"modules":[],"open_items":[],"schema_version":1,"tags":[]}` + "\n",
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
		Counts:  model.StatusCounts{Broken: 0, Implemented: 1, Skipped: 0, Todo: 1, Total: 2},
		Formats: []model.OutputFormat{model.FormatJSON, model.FormatMarkdown},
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
				Anchor:      "alpha-1-pending",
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
		"README.md":       model.GeneratedMarkdownMarker + "\n# Claims\n",
		"alpha.md":        model.GeneratedMarkdownMarker + "\n# Alpha\n",
		"json/index.json": idxJSON,
		"json/alpha.json": "{\"schema_version\":1,\"slug\":\"alpha\"}\n",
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
