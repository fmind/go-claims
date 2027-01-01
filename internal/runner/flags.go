package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ErrNarrowingFlag indicates a go test flag that narrows or skips full claim execution.
var ErrNarrowingFlag = errors.New("narrowing flag")

// FullRunConfig holds validated build flags and resolved -overlay path for a single full claim run.
type FullRunConfig struct {
	BuildFlags  []string
	OverlayPath string
}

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
	"n":        {},
	"o":        {},
	"run":      {},
	"short":    {},
	"skip":     {},
	"toolexec": {},
}

var buildFlagNames = map[string]struct{}{
	"tags":     {},
	"mod":      {},
	"modfile":  {},
	"overlay":  {},
	"workfile": {},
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

// readGOFLAGS reads effective GOFLAGS from env or `go env GOFLAGS`.
func readGOFLAGS(ctx context.Context, repoRoot string) (string, error) {
	if raw := strings.TrimSpace(os.Getenv("GOFLAGS")); raw != "" {
		return raw, nil
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := runGoCmd(cmdCtx, repoRoot, []string{"env", "GOFLAGS"})
	if err != nil {
		return "", fmt.Errorf("read GOFLAGS via go env: %w", err)
	}
	return strings.TrimSpace(out), nil
}

func validateGOFLAGSFlags(ctx context.Context, repoRoot string) ([]string, error) {
	raw, err := readGOFLAGS(ctx, repoRoot)
	if err != nil {
		return nil, err
	}
	if raw == "" {
		return nil, nil
	}
	fields, err := splitGOFLAGS(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid GOFLAGS: %w", err)
	}
	for _, f := range fields {
		if !strings.HasPrefix(f, "-") || f == "-" {
			return nil, fmt.Errorf("GOFLAGS contains non-flag token %q", f)
		}
	}
	buildFlags, err := scanFullRunArgs(fields)
	if err != nil {
		return nil, fmt.Errorf("GOFLAGS contains disallowed flag: %w", err)
	}
	return buildFlags, nil
}

// ValidateGOFLAGS rejects GOFLAGS entries (from env or go env) that would narrow, redirect, or alter full claim runs.
func ValidateGOFLAGS(ctx context.Context, repoRoot string) error {
	_, err := validateGOFLAGSFlags(ctx, repoRoot)
	return err
}

// ParseFullRunArgs validates testArgs once and extracts forwarded build flags and -overlay path.
func ParseFullRunArgs(testArgs []string) (FullRunConfig, error) {
	buildFlags, err := scanFullRunArgs(testArgs)
	if err != nil {
		return FullRunConfig{}, err
	}
	return FullRunConfig{
		BuildFlags:  buildFlags,
		OverlayPath: findOverlayFlag(buildFlags),
	}, nil
}

// ApplyGOFLAGS validates effective GOFLAGS and merges any fallback -overlay path into cfg.
func ApplyGOFLAGS(ctx context.Context, repoRoot string, cfg FullRunConfig) (FullRunConfig, error) {
	goFlagsBuild, err := validateGOFLAGSFlags(ctx, repoRoot)
	if err != nil {
		return FullRunConfig{}, err
	}
	if cfg.OverlayPath == "" {
		cfg.OverlayPath = findOverlayFlag(goFlagsBuild)
	}
	return cfg, nil
}

// ResolveFullRunConfig validates testArgs and optionally reads and validates GOFLAGS once,
// capturing forwarded build flags and the effective -overlay path.
func ResolveFullRunConfig(ctx context.Context, repoRoot string, testArgs []string, readEnvGOFLAGS bool) (FullRunConfig, error) {
	cfg, err := ParseFullRunArgs(testArgs)
	if err != nil {
		return FullRunConfig{}, err
	}
	if !readEnvGOFLAGS {
		return cfg, nil
	}
	return ApplyGOFLAGS(ctx, repoRoot, cfg)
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
		tok, next, err := readQuotedToken(s, i)
		if err != nil {
			return nil, err
		}
		i = next
		args = append(args, tok)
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
	_, err := ParseFullRunArgs(args)
	return err
}

func scanFullRunArgs(args []string) ([]string, error) {
	var buildFlags []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return nil, errors.New("flag terminator -- is not allowed in go test arguments for full claim runs")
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
		return i, nil, fmt.Errorf("%w -%s is not allowed for full claim runs", ErrNarrowingFlag, rawName)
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

func findOverlayFlag(args []string) string {
	overlayPath := ""
	for i := range len(args) {
		arg := args[i]
		if val, ok := strings.CutPrefix(arg, "-overlay="); ok {
			overlayPath = val
			continue
		}
		if arg == "-overlay" && i+1 < len(args) {
			overlayPath = args[i+1]
		}
	}
	return overlayPath
}
