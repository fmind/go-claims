package report_test

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func repoRootDir(tb testing.TB) string {
	tb.Helper()
	wd, err := os.Getwd()
	if err != nil {
		tb.Fatalf("Getwd: %v", err)
	}
	return filepath.Clean(filepath.Join(wd, ".."))
}

func buildTempGoMod(tb testing.TB, repo string) string {
	tb.Helper()
	var b strings.Builder
	b.WriteString("module example.com/demo\n\ngo 1.27\n\nrequire github.com/fmind/go-claims v0.0.0\n")
	if raw, err := os.ReadFile(filepath.Join(repo, "go.mod")); err == nil {
		var indirects []string
		inReq := false
		for line := range strings.SplitSeq(string(raw), "\n") {
			trimmed := strings.TrimSpace(line)
			switch {
			case trimmed == "require (":
				inReq = true
				continue
			case inReq && trimmed == ")":
				inReq = false
				continue
			case inReq && trimmed != "" && !strings.HasPrefix(trimmed, "//"):
				spec, _, _ := strings.Cut(trimmed, "//")
				indirects = append(indirects, strings.TrimSpace(spec))
			case strings.HasPrefix(trimmed, "require ") && !strings.Contains(trimmed, "("):
				spec := strings.TrimSpace(strings.TrimPrefix(trimmed, "require "))
				spec, _, _ = strings.Cut(spec, "//")
				indirects = append(indirects, strings.TrimSpace(spec))
			}
		}
		if len(indirects) > 0 {
			b.WriteString("\nrequire (\n")
			for _, spec := range indirects {
				b.WriteString("\t" + spec + " // indirect\n")
			}
			b.WriteString(")\n")
		}
	}
	b.WriteString("\nreplace github.com/fmind/go-claims => " + repo + "\n")
	return b.String()
}

func writeTempModule(tb testing.TB, files map[string]string) string {
	tb.Helper()
	root := tb.TempDir()
	repo := repoRootDir(tb)

	if _, hasMod := files["go.mod"]; !hasMod {
		goMod := buildTempGoMod(tb, repo)
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(goMod), 0o644); err != nil {
			tb.Fatal(err)
		}
		if _, hasSum := files["go.sum"]; !hasSum {
			if sumData, err := os.ReadFile(filepath.Join(repo, "go.sum")); err == nil {
				if err := os.WriteFile(filepath.Join(root, "go.sum"), sumData, 0o644); err != nil {
					tb.Fatal(err)
				}
			}
		}
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			tb.Fatal(err)
		}
	}
	return root
}

func writeFixtureModule(tb testing.TB, fixture string, overrides map[string]string, repls ...string) string {
	tb.Helper()
	srcRoot := filepath.Join(repoRootDir(tb), "testdata", fixture)
	files := make(map[string]string, len(overrides))
	replacer := strings.NewReplacer(repls...)
	err := filepath.WalkDir(srcRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(srcRoot, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = replacer.Replace(string(data))
		return nil
	})
	if err != nil {
		tb.Fatalf("read fixture %q: %v", fixture, err)
	}
	maps.Copy(files, overrides)
	return writeTempModule(tb, files)
}
