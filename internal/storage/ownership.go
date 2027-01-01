package storage

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/fmind/go-claims/internal/model"
)

// ErrSchemaVersionMismatch indicates an existing json/index.json uses an unsupported schema_version.
var ErrSchemaVersionMismatch = errors.New("unsupported schema_version in json/index.json")

func targetRootAndBase(claimsRoot, jsonRoot, diagramsRoot *os.Root, name string) (*os.Root, string, error) {
	if rest, ok := strings.CutPrefix(name, JSONSubdir+"/"); ok {
		if rest == "" || strings.Contains(rest, "/") {
			return nil, "", fmt.Errorf("invalid generated claims filename %q", name)
		}
		return jsonRoot, rest, nil
	}
	if rest, ok := strings.CutPrefix(name, DiagramsSubdir+"/"); ok {
		if rest == "" || strings.Contains(rest, "/") {
			return nil, "", fmt.Errorf("invalid generated claims filename %q", name)
		}
		return diagramsRoot, rest, nil
	}
	if name == "" || strings.Contains(name, "/") {
		return nil, "", fmt.Errorf("invalid generated claims filename %q", name)
	}
	return claimsRoot, name, nil
}

func needsSubdir(desired map[string]struct{}, subdir string) bool {
	prefix := subdir + "/"
	for name := range desired {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func collectOwnedFilesFromIndex(idx model.IndexReport) (map[string]struct{}, error) {
	seenFolded := make(map[string]struct{})
	owned := make(map[string]struct{})
	addOwned := func(name string) error {
		if err := validateGeneratedFilename(name, seenFolded); err != nil {
			return err
		}
		owned[name] = struct{}{}
		return nil
	}

	if err := addOwned(IndexJSONRel); err != nil {
		return nil, err
	}
	if idx.Markdown {
		if err := addOwned(IndexMDRel); err != nil {
			return nil, err
		}
	}
	for _, entry := range idx.Modules {
		if err := addOwned(JSONSubdir + "/" + entry.Slug + ".json"); err != nil {
			return nil, err
		}
		if idx.Markdown {
			if err := addOwned(entry.Slug + ".md"); err != nil {
				return nil, err
			}
		}
	}
	if len(idx.Diagrams) > 0 {
		if err := addOwned(DiagramsJSONRel); err != nil {
			return nil, err
		}
		if idx.Markdown {
			for _, d := range idx.Diagrams {
				if err := addOwned(DiagramsSubdir + "/" + d.Slug + ".md"); err != nil {
					return nil, err
				}
			}
		}
	}
	if idx.RequirementsMarkdown != "" {
		if err := addOwned(idx.RequirementsMarkdown); err != nil {
			return nil, err
		}
	}
	return owned, nil
}

func readOwnedFilesFromJSONRoot(jsonRoot *os.Root) (map[string]struct{}, error) {
	exists, raw, err := readRegularBytesNoFollow(jsonRoot, IndexJSONBase, MaxIndexJSONBytes)
	if err != nil {
		return nil, err
	}
	if !exists {
		return map[string]struct{}{}, nil
	}
	if raw == nil {
		return nil, fmt.Errorf("refusing to read oversized %s (> %d bytes)", IndexJSONRel, MaxIndexJSONBytes)
	}
	idx, err := decodeValidatedIndex(raw, true)
	if err != nil {
		return nil, err
	}
	return collectOwnedFilesFromIndex(idx)
}

func preflightTargets(claimsRoot, jsonRoot, diagramsRoot *os.Root, expected map[string][]byte, owned map[string]struct{}) error {
	for _, name := range slices.Sorted(maps.Keys(expected)) {
		targetRoot, base, err := targetRootAndBase(claimsRoot, jsonRoot, diagramsRoot, name)
		if err != nil {
			return err
		}
		if targetRoot == nil {
			continue
		}
		info, err := targetRoot.Lstat(base)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("lstat %q: %w", name, err)
		}
		if info.Mode()&fs.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("refusing to overwrite symlink or non-regular file %q", name)
		}
		if _, isOwned := owned[name]; isOwned {
			continue
		}
		want := expected[name]
		exists, got, err := readRegularBytesNoFollow(targetRoot, base, max(int64(len(want)), MaxIndexJSONBytes))
		if err != nil {
			return err
		}
		if exists && bytes.Equal(got, want) {
			continue
		}
		return fmt.Errorf("refusing to overwrite pre-existing unowned file %q", name)
	}
	return nil
}

func atomicWriteFile(root *os.Root, base string, data []byte) error {
	tmpName := "." + base + "." + rand.Text() + ".tmp"
	f, err := root.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("create temp file %q: %w", tmpName, err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = f.Close()
			_ = root.Remove(tmpName)
		}
	}()

	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("write temp file %q: %w", tmpName, err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync temp file %q: %w", tmpName, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close temp file %q: %w", tmpName, err)
	}
	if err := root.Rename(tmpName, base); err != nil {
		return fmt.Errorf("rename %q to %q: %w", tmpName, base, err)
	}
	cleanup = false
	return nil
}

func pruneStaleFiles(claimsRoot, jsonRoot, diagramsRoot *os.Root, owned, desired map[string]struct{}) error {
	// Remove json/index.json last so an interrupted prune keeps the ownership ledger intact.
	staleFiles := slices.Collect(maps.Keys(owned))
	slices.SortFunc(staleFiles, func(a, b string) int {
		if a == b {
			return 0
		}
		if a == IndexJSONRel {
			return 1
		}
		if b == IndexJSONRel {
			return -1
		}
		return cmp.Compare(a, b)
	})
	var toRemove []string
	for _, stale := range staleFiles {
		if _, keep := desired[stale]; keep {
			continue
		}
		targetRoot, base, err := targetRootAndBase(claimsRoot, jsonRoot, diagramsRoot, stale)
		if err != nil {
			return err
		}
		if targetRoot == nil {
			continue
		}
		info, err := targetRoot.Lstat(base)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("lstat stale file %q: %w", stale, err)
		}
		if info.Mode()&fs.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("refusing symlink or non-regular stale file %q", stale)
		}
		toRemove = append(toRemove, stale)
	}
	for _, stale := range toRemove {
		targetRoot, base, err := targetRootAndBase(claimsRoot, jsonRoot, diagramsRoot, stale)
		if err != nil {
			return err
		}
		if err := targetRoot.Remove(base); err != nil {
			return fmt.Errorf("remove stale file %q: %w", stale, err)
		}
	}
	return nil
}

func prepareDesiredFiles(files map[string]string) (encoded map[string][]byte, desired map[string]struct{}, err error) {
	seenFolded := make(map[string]struct{}, len(files))
	encoded = make(map[string][]byte, len(files))
	desired = make(map[string]struct{}, len(files))
	for name, content := range files {
		if err := validateGeneratedFilename(name, seenFolded); err != nil {
			return nil, nil, err
		}
		encoded[name] = []byte(content)
		desired[name] = struct{}{}
	}
	return encoded, desired, nil
}

func resolveOwnedFiles(jsonRoot *os.Root, hasJSONDir bool) (map[string]struct{}, error) {
	if !hasJSONDir {
		return map[string]struct{}{}, nil
	}
	return readOwnedFilesFromJSONRoot(jsonRoot)
}

func writeFilesOrdered(claimsRoot, jsonRoot, diagramsRoot *os.Root, encoded map[string][]byte) error {
	// Write json/index.json first so ownership is durable before new files appear.
	if data, ok := encoded[IndexJSONRel]; ok {
		if err := atomicWriteFile(jsonRoot, IndexJSONBase, data); err != nil {
			return err
		}
	}
	// Write remaining module and diagram files.
	for _, name := range slices.Sorted(maps.Keys(encoded)) {
		if name == IndexJSONRel || name == IndexMDRel {
			continue
		}
		targetRoot, base, err := targetRootAndBase(claimsRoot, jsonRoot, diagramsRoot, name)
		if err != nil {
			return err
		}
		if err := atomicWriteFile(targetRoot, base, encoded[name]); err != nil {
			return err
		}
	}
	// Write README.md last.
	if data, ok := encoded[IndexMDRel]; ok {
		if err := atomicWriteFile(claimsRoot, IndexMDRel, data); err != nil {
			return err
		}
	}
	return nil
}

// WriteClaimsDir atomically writes generated files into a confined subdirectory and prunes stale owned files.
func WriteClaimsDir(repoRoot, rawClaimsDir string, files map[string]string) error {
	repoRootHandle, relDir, err := openConfinedRoot(repoRoot, rawClaimsDir)
	if err != nil {
		return err
	}
	defer func() { _ = repoRootHandle.Close() }()

	encoded, desired, err := prepareDesiredFiles(files)
	if err != nil {
		return err
	}
	if err := repoRootHandle.MkdirAll(relDir, 0o755); err != nil {
		return fmt.Errorf("create claims dir %q: %w", relDir, err)
	}
	if err := rejectSymlinkChain(repoRootHandle, relDir); err != nil {
		return err
	}

	claimsRoot, err := openClaimsRoot(repoRootHandle, relDir)
	if err != nil {
		return err
	}
	defer func() { _ = claimsRoot.Close() }()

	jsonRoot, hasJSONDir, err := openJSONRoot(claimsRoot)
	if err != nil {
		return err
	}
	defer func() {
		if jsonRoot != nil {
			_ = jsonRoot.Close()
		}
	}()

	diagramsRoot, _, err := openDiagramsRoot(claimsRoot)
	if err != nil {
		return err
	}
	defer func() {
		if diagramsRoot != nil {
			_ = diagramsRoot.Close()
		}
	}()

	owned, err := resolveOwnedFiles(jsonRoot, hasJSONDir)
	if err != nil {
		return err
	}
	if err := preflightTargets(claimsRoot, jsonRoot, diagramsRoot, encoded, owned); err != nil {
		return err
	}

	// Prune stale files while existing json/index.json still records ownership.
	if err := pruneStaleFiles(claimsRoot, jsonRoot, diagramsRoot, owned, desired); err != nil {
		return err
	}
	if jsonRoot == nil && needsSubdir(desired, JSONSubdir) {
		jsonRoot, err = ensureJSONRoot(claimsRoot)
		if err != nil {
			return err
		}
	}
	wantDiagramsDir := needsSubdir(desired, DiagramsSubdir)
	if diagramsRoot == nil && wantDiagramsDir {
		diagramsRoot, err = ensureDiagramsRoot(claimsRoot)
		if err != nil {
			return err
		}
	}
	if err := writeFilesOrdered(claimsRoot, jsonRoot, diagramsRoot, encoded); err != nil {
		return err
	}
	if !wantDiagramsDir && diagramsRoot != nil {
		// Close diagramsRoot before removing an empty diagrams/ directory (required on Windows).
		_ = diagramsRoot.Close()
		diagramsRoot = nil
		// Ignore ErrNotExist and non-empty directory errors so unowned user files stay untouched.
		_ = claimsRoot.Remove(DiagramsSubdir)
	}
	return nil
}

func diffExpectedFiles(claimsRoot, jsonRoot, diagramsRoot *os.Root, expected map[string][]byte) ([]string, []diffPair, error) {
	var diffs []string
	var diffPairs []diffPair
	for _, name := range slices.Sorted(maps.Keys(expected)) {
		want := expected[name]
		targetRoot, base, err := targetRootAndBase(claimsRoot, jsonRoot, diagramsRoot, name)
		if err != nil {
			return nil, nil, err
		}
		if targetRoot == nil {
			diffs = append(diffs, "missing: "+name)
			continue
		}
		exists, got, err := readRegularBytesNoFollow(targetRoot, base, max(int64(len(want)), MaxIndexJSONBytes))
		if err != nil {
			return nil, nil, err
		}
		if !exists {
			diffs = append(diffs, "missing: "+name)
			continue
		}
		if got == nil {
			diffs = append(diffs, "outdated: "+name)
			continue
		}
		if !bytes.Equal(got, want) {
			diffs = append(diffs, "outdated: "+name)
			diffPairs = append(diffPairs, diffPair{name: name, actual: string(got), want: string(want)})
		}
	}
	return diffs, diffPairs, nil
}

func collectStaleFiles(claimsRoot, jsonRoot, diagramsRoot *os.Root, owned, desired map[string]struct{}) ([]string, error) {
	var staleList []string
	for _, stale := range slices.Sorted(maps.Keys(owned)) {
		if _, keep := desired[stale]; keep {
			continue
		}
		targetRoot, base, err := targetRootAndBase(claimsRoot, jsonRoot, diagramsRoot, stale)
		if err != nil {
			return nil, err
		}
		if targetRoot == nil {
			continue
		}
		info, err := targetRoot.Lstat(base)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("lstat stale file %q: %w", stale, err)
		}
		if info.Mode()&fs.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("refusing symlink or non-regular stale file %q", stale)
		}
		staleList = append(staleList, "stale: "+stale)
	}
	return staleList, nil
}

// CheckClaimsDir verifies committed reports match expected files without modifying disk.
func CheckClaimsDir(repoRoot, rawClaimsDir string, files map[string]string) ([]string, string, error) {
	repoRootHandle, relDir, err := openConfinedRoot(repoRoot, rawClaimsDir)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = repoRootHandle.Close() }()

	expected, desired, err := prepareDesiredFiles(files)
	if err != nil {
		return nil, "", err
	}

	_, err = repoRootHandle.Lstat(relDir)
	if errors.Is(err, fs.ErrNotExist) {
		missing := make([]string, 0, len(desired))
		for _, name := range slices.Sorted(maps.Keys(desired)) {
			missing = append(missing, "missing: "+name)
		}
		return missing, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("lstat claims dir %q: %w", relDir, err)
	}

	claimsRoot, err := openClaimsRoot(repoRootHandle, relDir)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = claimsRoot.Close() }()

	jsonRoot, hasJSONDir, err := openJSONRoot(claimsRoot)
	if err != nil {
		return nil, "", err
	}
	if jsonRoot != nil {
		defer func() { _ = jsonRoot.Close() }()
	}

	diagramsRoot, _, err := openDiagramsRoot(claimsRoot)
	if err != nil {
		return nil, "", err
	}
	if diagramsRoot != nil {
		defer func() { _ = diagramsRoot.Close() }()
	}

	owned, err := resolveOwnedFiles(jsonRoot, hasJSONDir)
	if err != nil {
		return nil, "", err
	}
	if err := preflightTargets(claimsRoot, jsonRoot, diagramsRoot, expected, owned); err != nil {
		return nil, "", err
	}

	diffs, diffPairs, err := diffExpectedFiles(claimsRoot, jsonRoot, diagramsRoot, expected)
	if err != nil {
		return nil, "", err
	}
	staleList, err := collectStaleFiles(claimsRoot, jsonRoot, diagramsRoot, owned, desired)
	if err != nil {
		return nil, "", err
	}
	diffs = append(diffs, staleList...)
	return diffs, formatUnifiedDiff(diffPairs, MaxDiffLines), nil
}
