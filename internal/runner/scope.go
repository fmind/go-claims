package runner

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var narrowingFlags = map[string]struct{}{
	"C":        {},
	"args":     {},
	"bench":    {},
	"c":        {},
	"exec":     {},
	"failfast": {},
	"fuzz":     {},
	"json":     {},
	"list":     {},
	"o":        {},
	"run":      {},
	"short":    {},
	"skip":     {},
	"toolexec": {},
}

var buildFlagNames = map[string]struct{}{
	"tags":    {},
	"mod":     {},
	"modfile": {},
	"overlay": {},
}

var boolBuildFlagNames = map[string]struct{}{
	"race": {},
	"msan": {},
	"asan": {},
}

var knownValueFlags = map[string]struct{}{
	"asmflags":             {},
	"benchtime":            {},
	"blockprofile":         {},
	"blockprofilerate":     {},
	"buildmode":            {},
	"compiler":             {},
	"covermode":            {},
	"coverpkg":             {},
	"coverprofile":         {},
	"cpuprofile":           {},
	"fuzzminimizetime":     {},
	"fuzztime":             {},
	"gccgoflags":           {},
	"gcflags":              {},
	"installsuffix":        {},
	"ldflags":              {},
	"memprofile":           {},
	"memprofilerate":       {},
	"mutexprofile":         {},
	"mutexprofilefraction": {},
	"outputdir":            {},
	"p":                    {},
	"parallel":             {},
	"pgo":                  {},
	"pkgdir":               {},
	"shuffle":              {},
	"timeout":              {},
	"trace":                {},
	"vet":                  {},
}

var knownBoolFlags = map[string]struct{}{
	"a":          {},
	"artifacts":  {},
	"benchmem":   {},
	"buildvcs":   {},
	"cover":      {},
	"fullpath":   {},
	"linkshared": {},
	"modcacherw": {},
	"n":          {},
	"trimpath":   {},
	"v":          {},
	"work":       {},
	"x":          {},
}

// ValidatePatterns rejects empty or flag-prefixed Go package patterns.
func ValidatePatterns(patterns []string) error {
	for _, p := range patterns {
		if strings.TrimSpace(p) == "" {
			return errors.New("package pattern must not be empty")
		}
		if strings.HasPrefix(p, "-") {
			return fmt.Errorf("invalid package pattern %q: flags must follow '--'", p)
		}
	}
	return nil
}

// ValidateGOFLAGS rejects GOFLAGS entries (from env or go env) that would narrow, redirect, or alter full claim runs.
func ValidateGOFLAGS(ctx context.Context, repoRoot string) error {
	raw := strings.TrimSpace(os.Getenv("GOFLAGS"))
	if raw == "" {
		cmdCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		out, err := runGoCmd(cmdCtx, repoRoot, []string{"env", "GOFLAGS"})
		if err != nil {
			return fmt.Errorf("read GOFLAGS via go env: %w", err)
		}
		raw = strings.TrimSpace(out)
	}
	if raw == "" {
		return nil
	}
	fields, err := splitGOFLAGS(raw)
	if err != nil {
		return fmt.Errorf("invalid GOFLAGS: %w", err)
	}
	for _, f := range fields {
		if !strings.HasPrefix(f, "-") || f == "-" {
			return fmt.Errorf("GOFLAGS contains non-flag token %q", f)
		}
	}
	if err := ValidateFullRunArgs(fields); err != nil {
		return fmt.Errorf("GOFLAGS contains disallowed flag: %w", err)
	}
	return nil
}

// splitGOFLAGS matches Go's cmd/go/internal/quoted.Split rules (whitespace-separated,
// single or double quotes, no backslash escapes).
func splitGOFLAGS(s string) ([]string, error) {
	var args []string
	i := 0
	for i < len(s) {
		for i < len(s) {
			r, sz := utf8.DecodeRuneInString(s[i:])
			if !unicode.IsSpace(r) {
				break
			}
			i += sz
		}
		if i >= len(s) {
			break
		}
		token, next, err := readQuotedToken(s, i)
		if err != nil {
			return nil, err
		}
		i = next
		args = append(args, token)
	}
	return args, nil
}

func readQuotedToken(s string, start int) (string, int, error) {
	var buf strings.Builder
	var quote byte
	i := start
	for i < len(s) {
		ch := s[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
				i++
				continue
			}
			buf.WriteByte(ch)
			i++
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if unicode.IsSpace(r) {
			break
		}
		buf.WriteString(s[i : i+sz])
		i += sz
	}
	if quote != 0 {
		return "", i, fmt.Errorf("unterminated %c quote", quote)
	}
	return buf.String(), i, nil
}

// ValidateFullRunArgs rejects go test flags that narrow, skip, redirect, or repeat claim execution.
func ValidateFullRunArgs(args []string) error {
	_, err := scanFullRunArgs(args)
	return err
}

func scanFullRunArgs(args []string) ([]string, error) {
	var buildFlags []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			continue
		}
		nextIdx, forwarded, err := scanOneFullRunFlag(args, i)
		if err != nil {
			return nil, err
		}
		buildFlags = append(buildFlags, forwarded...)
		i = nextIdx
	}
	return buildFlags, nil
}

func scanOneFullRunFlag(args []string, i int) (int, []string, error) {
	trimmed := strings.TrimLeft(args[i], "-")
	rawName, val, hasEq := strings.Cut(trimmed, "=")
	name := strings.TrimPrefix(rawName, "test.")
	if _, bad := narrowingFlags[name]; bad {
		return i, nil, fmt.Errorf("narrowing flag -%s is not allowed for full claim runs (use preview for filtered runs)", rawName)
	}
	if name == "count" || name == "cpu" {
		nextIdx, err := validateScalarTestFlag(name, rawName, val, hasEq, args, i)
		return nextIdx, nil, err
	}
	if _, ok := boolBuildFlagNames[name]; ok {
		return i, []string{formatBuildFlag(name, val, hasEq)}, nil
	}
	if _, ok := buildFlagNames[name]; ok {
		return scanValueBuildFlag(name, rawName, val, hasEq, args, i)
	}
	if _, ok := knownValueFlags[name]; ok {
		return scanKnownValueFlag(rawName, hasEq, args, i)
	}
	if _, ok := knownBoolFlags[name]; ok {
		return i, nil, nil
	}
	if !hasEq && i+1 < len(args) && strings.HasPrefix(args[i+1], "-") && args[i+1] != "-" {
		return i, nil, fmt.Errorf("ambiguous unknown flag -%s before %q; use -%s=<value> syntax", rawName, args[i+1], rawName)
	}
	return i, nil, nil
}

func formatBuildFlag(name, val string, hasEq bool) string {
	if hasEq {
		return "-" + name + "=" + val
	}
	return "-" + name
}

func scanValueBuildFlag(name, rawName, val string, hasEq bool, args []string, i int) (int, []string, error) {
	if hasEq {
		return i, []string{"-" + name + "=" + val}, nil
	}
	if i+1 >= len(args) {
		return i, nil, fmt.Errorf("flag -%s requires a value", rawName)
	}
	return i + 1, []string{"-" + name, args[i+1]}, nil
}

func scanKnownValueFlag(rawName string, hasEq bool, args []string, i int) (int, []string, error) {
	if hasEq {
		return i, nil, nil
	}
	if i+1 >= len(args) {
		return i, nil, fmt.Errorf("flag -%s requires a value", rawName)
	}
	return i + 1, nil, nil
}

func validateScalarTestFlag(name, rawName, val string, hasEq bool, args []string, i int) (int, error) {
	flagVal := val
	if !hasEq {
		if i+1 >= len(args) {
			return i, fmt.Errorf("flag -%s requires an integer value", rawName)
		}
		flagVal = args[i+1]
		i++
	}
	n, err := strconv.Atoi(flagVal)
	if name == "count" {
		if err != nil || n != 1 {
			return i, fmt.Errorf("flag -%s=%s is not allowed for full claim runs (only -count=1 is permitted)", rawName, flagVal)
		}
		return i, nil
	}
	if err != nil || n < 1 {
		return i, fmt.Errorf("flag -%s=%s is not allowed for full claim runs (only a single positive -cpu value is permitted)", rawName, flagVal)
	}
	return i, nil
}

func isValidGoImportPath(pkg string) bool {
	if pkg == "" || strings.HasPrefix(pkg, "-") || strings.HasPrefix(pkg, "/") || strings.HasSuffix(pkg, "/") {
		return false
	}
	if strings.ContainsAny(pkg, `\:`) || strings.Contains(pkg, "//") {
		return false
	}
	for _, r := range pkg {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	for seg := range strings.SplitSeq(pkg, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// CheckPartialRun verifies res represents a complete full-suite run, forwarding build flags from extraArgs.
// When checkModuleScope is false (stdin mode), no go subprocesses are spawned.
func CheckPartialRun(ctx context.Context, repoRoot string, patterns, extraArgs []string, res StreamResult, checkModuleScope bool) string {
	if res.HasBuildFailure {
		return "build failed during go test"
	}
	if len(res.IncompletePackages) > 0 {
		return "incomplete or crashed package(s): " + strings.Join(res.IncompletePackages, ", ")
	}
	if len(res.PackagesStarted) == 0 && len(res.PackagesFailed) == 0 && len(res.PackagesPassed) == 0 && len(res.PackagesSkipped) == 0 {
		return "no test packages executed"
	}
	if !checkModuleScope {
		return ""
	}
	buildFlags, err := scanFullRunArgs(extraArgs)
	if err != nil {
		return err.Error()
	}
	allClaimPkgs, reason := verifyTargetCoversClaimPackages(ctx, repoRoot, patterns, buildFlags, res)
	if reason != "" {
		return reason
	}
	if len(allClaimPkgs) > 0 {
		if reason := verifyAllTopTestsExecuted(ctx, repoRoot, buildFlags, allClaimPkgs, res); reason != "" {
			return reason
		}
	}
	return ""
}

func verifyTargetCoversClaimPackages(ctx context.Context, repoRoot string, patterns, buildFlags []string, res StreamResult) ([]string, string) {
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	if err := ValidatePatterns(patterns); err != nil {
		return nil, err.Error()
	}
	allClaimPkgs, err := listClaimImportingPackages(ctx, repoRoot, []string{"./..."}, buildFlags)
	if err != nil {
		return nil, fmt.Sprintf("failed to discover claim packages: %v", err)
	}
	targetPkgs, err := listPackages(ctx, repoRoot, patterns, buildFlags)
	if err != nil {
		return nil, fmt.Sprintf("failed to list target packages: %v", err)
	}
	targetSet := make(map[string]struct{}, len(targetPkgs))
	for _, p := range targetPkgs {
		targetSet[p] = struct{}{}
	}
	executedSet := make(map[string]struct{}, len(res.PackagesStarted)+len(res.PackagesPassed)+len(res.PackagesFailed)+len(res.PackagesSkipped))
	for _, list := range [][]string{res.PackagesStarted, res.PackagesPassed, res.PackagesFailed, res.PackagesSkipped} {
		for _, p := range list {
			executedSet[p] = struct{}{}
		}
	}
	var missing []string
	for _, p := range allClaimPkgs {
		if _, inTarget := targetSet[p]; !inTarget {
			missing = append(missing, p)
			continue
		}
		if _, ran := executedSet[p]; !ran {
			missing = append(missing, p)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Sprintf("target patterns omit package(s) importing %s: %s", ModulePath, strings.Join(missing, ", "))
	}
	return allClaimPkgs, ""
}

func isGoTestFuncName(s string) bool {
	if !strings.HasPrefix(s, "Test") {
		return false
	}
	for i, r := range s {
		if i == 4 && unicode.IsLower(r) {
			return false
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			return false
		}
	}
	return true
}

func verifyAllTopTestsExecuted(ctx context.Context, repoRoot string, buildFlags, claimPackages []string, res StreamResult) string {
	for _, pkg := range claimPackages {
		if !isValidGoImportPath(pkg) {
			return fmt.Sprintf("invalid claim package path %q in test stream", pkg)
		}
	}
	args := make([]string, 0, 3+len(buildFlags)+len(claimPackages))
	args = append(args, "test", "-list", ".")
	args = append(args, buildFlags...)
	args = append(args, claimPackages...)
	out, err := runGoCmd(ctx, repoRoot, args)
	if err != nil {
		return fmt.Sprintf("failed to list tests in claim packages: %v", err)
	}
	var curTests []string
	seenPkgs := make(map[string]struct{}, len(claimPackages))
	for line := range strings.SplitSeq(out, "\n") {
		line = strings.TrimSpace(line)
		if isGoTestFuncName(line) {
			curTests = append(curTests, line)
			continue
		}
		if strings.HasPrefix(line, "ok\t") || strings.HasPrefix(line, "ok ") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				pkg := fields[1]
				seenPkgs[pkg] = struct{}{}
				executed := res.ExecutedTopTests[pkg]
				for _, tname := range curTests {
					if _, ran := executed[tname]; !ran {
						return fmt.Sprintf("top-level test %s in %s did not execute", tname, pkg)
					}
				}
			}
			curTests = nil
		}
	}
	for _, pkg := range claimPackages {
		if _, ok := seenPkgs[pkg]; !ok {
			return "missing go test -list summary for claim package " + pkg
		}
	}
	return ""
}

func listClaimImportingPackages(ctx context.Context, repoRoot string, patterns, buildFlags []string) ([]string, error) {
	tmpl := `{{if .ForTest}}{{if eq .ForTest "` + ModulePath + `"}}{{$.ForTest}}{{"\n"}}{{else}}{{range .Deps}}{{if eq . "` + ModulePath + `"}}{{$.ForTest}}{{"\n"}}{{end}}{{end}}{{end}}{{end}}`
	args := make([]string, 0, 5+len(buildFlags)+len(patterns))
	args = append(args, "list", "-test")
	args = append(args, buildFlags...)
	args = append(args, "-f", tmpl, "--")
	args = append(args, patterns...)
	out, err := runGoCmd(ctx, repoRoot, args)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{})
	for line := range strings.SplitSeq(out, "\n") {
		p := strings.TrimSpace(line)
		if p != "" {
			seen[p] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(seen)), nil
}

func listPackages(ctx context.Context, repoRoot string, patterns, buildFlags []string) ([]string, error) {
	args := make([]string, 0, 2+len(buildFlags)+len(patterns))
	args = append(args, "list")
	args = append(args, buildFlags...)
	args = append(args, "--")
	args = append(args, patterns...)
	out, err := runGoCmd(ctx, repoRoot, args)
	if err != nil {
		return nil, err
	}
	var pkgs []string
	for line := range strings.SplitSeq(out, "\n") {
		p := strings.TrimSpace(line)
		if p != "" {
			pkgs = append(pkgs, p)
		}
	}
	return pkgs, nil
}

func runGoCmd(ctx context.Context, repoRoot string, args []string) (string, error) {
	cmd := exec.CommandContext(ctx, "go", args...) //nolint:gosec // invokes the local Go toolchain with fixed binary name and validated argv slices
	cmd.Dir = repoRoot
	var stdout, stderr boundedBuffer
	stdout.limit = maxGoListOutput
	stderr.limit = maxStderrBytes
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", fmt.Errorf("go %s: %w: %s", strings.Join(args, " "), err, msg)
		}
		return "", fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
	}
	if stdout.truncated {
		return "", fmt.Errorf("go %s output exceeded %d bytes", strings.Join(args, " "), stdout.limit)
	}
	return stdout.String(), nil
}
