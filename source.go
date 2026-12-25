package claims

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

var (
	repoRootCache sync.Map // map[string]string
	modPathCache  sync.Map // map[string]string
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
	if modPath := readModulePath(repoRoot); modPath != "" {
		if trimmed, ok := strings.CutPrefix(slashCaller, modPath+"/"); ok && trimmed != "" {
			return repoRoot, trimmed
		}
	}
	if rel, relErr := filepath.Rel(repoRoot, filepath.Join(wd, filepath.Base(slashCaller))); relErr == nil && !strings.HasPrefix(rel, "..") {
		return repoRoot, filepath.ToSlash(rel)
	}
	return repoRoot, relSource
}

func readModulePath(repoRoot string) string {
	if cached, ok := modPathCache.Load(repoRoot); ok {
		s, _ := cached.(string)
		return s
	}
	root, err := os.OpenRoot(repoRoot)
	if err != nil {
		modPathCache.Store(repoRoot, "")
		return ""
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat("go.mod")
	if err != nil || !info.Mode().IsRegular() {
		modPathCache.Store(repoRoot, "")
		return ""
	}
	f, err := root.Open("go.mod")
	if err != nil {
		modPathCache.Store(repoRoot, "")
		return ""
	}
	defer func() { _ = f.Close() }()
	const maxGoModBytes = 1 << 20
	data, err := io.ReadAll(io.LimitReader(f, maxGoModBytes))
	if err != nil {
		modPathCache.Store(repoRoot, "")
		return ""
	}
	modPath := ""
	for line := range strings.SplitSeq(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		fields := strings.Fields(trimmed)
		if len(fields) >= 2 && fields[0] == "module" {
			modPath = strings.Trim(fields[1], `"`)
			break
		}
	}
	modPathCache.Store(repoRoot, modPath)
	return modPath
}

func findRepoRoot(startDir string) string {
	if cached, ok := repoRootCache.Load(startDir); ok {
		s, _ := cached.(string)
		return s
	}
	cur := startDir
	found := ""
	for {
		if exists(filepath.Join(cur, "go.mod")) || exists(filepath.Join(cur, ".git")) {
			found = cur
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	repoRootCache.Store(startDir, found)
	return found
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
