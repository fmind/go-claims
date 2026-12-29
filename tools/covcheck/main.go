// Command covcheck runs the Go test suite with unit and GOCOVERDIR black-box
// coverage, merges profiles via go tool covdata, and enforces coverage floors.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	defaultMinTotal   = 80.0
	defaultMinPackage = 70.0
	maxGoOutputBytes  = 8 << 20
	maxGoStderrBytes  = 64 << 10
)

var (
	covPctLineRe = regexp.MustCompile(`^(\S+)\s+coverage:\s+([0-9]+(?:\.[0-9]+)?)% of statements$`)
	covTotalRe   = regexp.MustCompile(`^total\s+\(statements\)\s+([0-9]+(?:\.[0-9]+)?)%$`)
)

type packageCoverage struct {
	pkg string
	pct float64
}

type boundedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	rem := b.limit - b.buf.Len()
	if len(p) > rem {
		b.truncated = true
		if rem > 0 {
			b.buf.Write(p[:rem])
		}
		return len(p), nil
	}
	if rem > 0 {
		b.buf.Write(p)
	}
	return len(p), nil
}

func (b *boundedBuffer) String() string { return b.buf.String() }

func shortPackageName(modPath, pkg string) string {
	if pkg == modPath {
		return "."
	}
	return strings.TrimPrefix(pkg, modPath+"/")
}

func hasCovData(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if !e.IsDir() {
			return true, nil
		}
	}
	return false, nil
}

func parseCovdataPercent(raw string) ([]packageCoverage, error) {
	var out []packageCoverage
	for line := range strings.SplitSeq(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		m := covPctLineRe.FindStringSubmatch(trimmed)
		if m == nil {
			return nil, fmt.Errorf("unexpected covdata percent line: %q", trimmed)
		}
		pct, err := strconv.ParseFloat(m[2], 64)
		if err != nil {
			return nil, fmt.Errorf("invalid coverage percentage %q: %w", m[2], err)
		}
		out = append(out, packageCoverage{pkg: m[1], pct: pct})
	}
	if len(out) == 0 {
		return nil, errors.New("covdata percent returned no package coverage data")
	}
	return out, nil
}

func parseCovdataTotal(raw string) (float64, error) {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	for _, line := range slices.Backward(lines) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		m := covTotalRe.FindStringSubmatch(trimmed)
		if m == nil {
			return 0, fmt.Errorf("unexpected covdata func total line: %q", trimmed)
		}
		return strconv.ParseFloat(m[1], 64)
	}
	return 0, errors.New("covdata func returned no total coverage line")
}

func checkMissingPackages(modPath string, prodPkgs []string, pkgs []packageCoverage, stderr io.Writer) bool {
	seen := make(map[string]bool, len(pkgs))
	for _, pc := range pkgs {
		seen[pc.pkg] = true
	}
	var missing []string
	for _, pkg := range prodPkgs {
		if !seen[pkg] {
			missing = append(missing, shortPackageName(modPath, pkg))
		}
	}
	if len(missing) == 0 {
		return false
	}
	slices.Sort(missing)
	for _, name := range missing {
		_, _ = fmt.Fprintf(stderr, "coverage missing for package: %s\n", name)
	}
	return true
}

func checkCoverageFloors(modPath string, prodPkgs []string, pkgs []packageCoverage, total float64, stdout, stderr io.Writer) error {
	if len(pkgs) == 0 {
		return errors.New("no package coverage entries to check")
	}
	missingAny := checkMissingPackages(modPath, prodPkgs, pkgs, stderr)
	lowest := pkgs[0]
	var belowPkg []packageCoverage
	for _, pc := range pkgs {
		if pc.pct < lowest.pct {
			lowest = pc
		}
		if pc.pct < defaultMinPackage {
			belowPkg = append(belowPkg, pc)
		}
	}
	if _, err := fmt.Fprintf(stdout, "Coverage: %.1f%% total (floor: %.1f%%, min package: %.1f%%, lowest: %s %.1f%%)\n",
		total, defaultMinTotal, defaultMinPackage, shortPackageName(modPath, lowest.pkg), lowest.pct); err != nil {
		return err
	}
	if !missingAny && total >= defaultMinTotal && len(belowPkg) == 0 {
		return nil
	}
	for _, pc := range belowPkg {
		_, _ = fmt.Fprintf(stderr, "coverage below floor: %s is %.1f%% (< %.1f%%)\n", shortPackageName(modPath, pc.pkg), pc.pct, defaultMinPackage)
	}
	if total < defaultMinTotal {
		_, _ = fmt.Fprintf(stderr, "coverage below floor: total is %.1f%% (< %.1f%%)\n", total, defaultMinTotal)
	}
	return errors.New("coverage gate failed")
}

func runGoOutput(ctx context.Context, root string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "go", args...) //nolint:gosec // invokes the local Go toolchain with fixed binary name and validated argv slices
	cmd.Dir = root
	configureProcessTree(cmd)
	cmd.WaitDelay = 5 * time.Second
	stdout := boundedBuffer{limit: maxGoOutputBytes}
	stderr := boundedBuffer{limit: maxGoStderrBytes}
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

func listProductionPackages(ctx context.Context, root string) (modPath string, pkgs []string, err error) {
	modRaw, err := runGoOutput(ctx, root, "list", "-m")
	if err != nil {
		return "", nil, err
	}
	modPath = strings.TrimSpace(modRaw)
	if modPath == "" {
		return "", nil, errors.New("empty module path from go list -m")
	}
	raw, err := runGoOutput(ctx, root, "list", "./...")
	if err != nil {
		return "", nil, err
	}
	for line := range strings.SplitSeq(raw, "\n") {
		pkg := strings.TrimSpace(line)
		if pkg == "" {
			continue
		}
		pkgs = append(pkgs, pkg)
	}
	if len(pkgs) == 0 {
		return "", nil, errors.New("no packages discovered from go list")
	}
	return modPath, pkgs, nil
}

func run(ctx context.Context, root string, stdout, stderr io.Writer) error {
	if raw := strings.TrimSpace(os.Getenv("GOFLAGS")); raw != "" {
		return fmt.Errorf("unset GOFLAGS (%q) before running covcheck", raw)
	}
	goEnvFlags, err := runGoOutput(ctx, root, "env", "GOFLAGS")
	if err != nil {
		return err
	}
	if raw := strings.TrimSpace(goEnvFlags); raw != "" {
		return fmt.Errorf("unset go env GOFLAGS (%q) before running covcheck", raw)
	}
	modPath, prodPkgs, err := listProductionPackages(ctx, root)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "go-claims-cover-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	unitDir := filepath.Join(tmp, "unit")
	blackboxDir := filepath.Join(tmp, "blackbox")
	if err := os.MkdirAll(unitDir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(blackboxDir, 0o700); err != nil {
		return err
	}

	testArgs := []string{
		"test", "-race", "-count=1", "-shuffle=on",
		"-cover", "-covermode=atomic", "-coverpkg=" + modPath + "/...",
		"./...", "-args", "-test.gocoverdir=" + unitDir,
	}
	cmd := exec.CommandContext(ctx, "go", testArgs...) //nolint:gosec // invokes the local Go toolchain with fixed binary name and validated argv slices
	cmd.Dir = root
	configureProcessTree(cmd)
	cmd.WaitDelay = 5 * time.Second
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Env = append(os.Environ(), "TZ=UTC", "GO_CLAIMS_TEST_GOCOVERDIR="+blackboxDir)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("coverage test run failed: %w", err)
	}

	if ok, err := hasCovData(unitDir); err != nil || !ok {
		if err != nil {
			return err
		}
		return errors.New("unit coverage directory is empty; expected test covdata files")
	}
	if ok, err := hasCovData(blackboxDir); err != nil || !ok {
		if err != nil {
			return err
		}
		return errors.New("black-box GOCOVERDIR is empty; expected instrumented binary covdata files")
	}

	pkgArg := "-pkg=" + strings.Join(prodPkgs, ",")
	inArg := "-i=" + unitDir + "," + blackboxDir
	pctRaw, err := runGoOutput(ctx, root, "tool", "covdata", "percent", pkgArg, inArg)
	if err != nil {
		return err
	}
	funcRaw, err := runGoOutput(ctx, root, "tool", "covdata", "func", pkgArg, inArg)
	if err != nil {
		return err
	}
	pkgs, err := parseCovdataPercent(pctRaw)
	if err != nil {
		return err
	}
	total, err := parseCovdataTotal(funcRaw)
	if err != nil {
		return err
	}
	return checkCoverageFloors(modPath, prodPkgs, pkgs, total, stdout, stderr)
}

func main() {
	dir := flag.String("dir", ".", "target Go module directory")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, *dir, os.Stdout, os.Stderr)
	stop()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "covcheck: %v\n", err)
		os.Exit(1)
	}
}
