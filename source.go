package claims

import (
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
)

func resolveCallerFrame(callerSkip int) (file string, line int, ok bool) {
	var pcs [32]uintptr
	// Add 2 to account for runtime.Callers and resolveCallerFrame itself.
	n := runtime.Callers(callerSkip+2, pcs[:])
	if n == 0 {
		return "", 0, false
	}
	frames := runtime.CallersFrames(pcs[:n])
	firstFile, firstLine, hasFirst := "", 0, false
	for {
		frame, more := frames.Next()
		if frame.Function == "testing.tRunner" {
			break
		}
		if !hasFirst && frame.File != "" {
			firstFile, firstLine, hasFirst = frame.File, frame.Line, true
		}
		if isClaimTestFilename(filepath.ToSlash(frame.File)) {
			return frame.File, frame.Line, true
		}
		if !more {
			break
		}
	}
	if hasFirst {
		return firstFile, firstLine, true
	}
	return "", 0, false
}

func resolveSourceLocation(callerFile string) (repoRoot, relSource string) {
	if filepath.IsAbs(callerFile) {
		repoRoot = findRepoRoot(filepath.Dir(callerFile))
		relSource = filepath.Base(callerFile)
		if repoRoot != "" {
			if rel, err := filepath.Rel(repoRoot, callerFile); err == nil && !strings.HasPrefix(rel, "..") {
				relSource = filepath.ToSlash(rel)
			}
		}
		return repoRoot, relSource
	}

	// Under `go test -trimpath`, runtime.Caller returns a virtual module-relative path.
	slashCaller := filepath.ToSlash(callerFile)
	relSource = filepath.Base(slashCaller)
	wd, err := os.Getwd()
	if err != nil {
		return "", relSource
	}
	repoRoot = findRepoRoot(wd)
	if repoRoot == "" {
		return "", relSource
	}
	if modPath := buildMainModulePath(); modPath != "" {
		if trimmed, ok := strings.CutPrefix(slashCaller, modPath+"/"); ok && trimmed != "" {
			return repoRoot, trimmed
		}
	}
	if rel, relErr := filepath.Rel(repoRoot, filepath.Join(wd, filepath.Base(slashCaller))); relErr == nil && !strings.HasPrefix(rel, "..") {
		return repoRoot, filepath.ToSlash(rel)
	}
	return repoRoot, relSource
}

func buildMainModulePath() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Path != "" {
		return info.Main.Path
	}
	return ""
}

func findRepoRoot(startDir string) string {
	cur := startDir
	for {
		if exists(filepath.Join(cur, "go.mod")) || exists(filepath.Join(cur, ".git")) {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

func findAncestorGoMod(absRoot string) string {
	if exists(filepath.Join(absRoot, "go.mod")) || exists(filepath.Join(absRoot, ".git")) {
		return ""
	}
	cur := filepath.Dir(absRoot)
	for cur != absRoot {
		if exists(filepath.Join(cur, "go.mod")) {
			return cur
		}
		if exists(filepath.Join(cur, ".git")) {
			return ""
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
	return ""
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
