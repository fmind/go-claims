package storage

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/sanitize"
)

// ErrSchemaVersionMismatch indicates an existing json/index.json uses an unsupported schema_version.
var ErrSchemaVersionMismatch = errors.New("unsupported schema_version in claims/json/index.json")

type indexModEntry struct {
	Counts   jsontext.Value `json:"counts"`
	JSON     string         `json:"json"`
	Markdown string         `json:"markdown"`
	Slug     string         `json:"slug"`
	Summary  string         `json:"summary"`
	Title    string         `json:"title"`
}

func targetRootAndBase(claimsRoot, jsonRoot *os.Root, name string) (*os.Root, string) {
	if strings.HasPrefix(name, JSONSubdir+"/") {
		return jsonRoot, path.Base(name)
	}
	return claimsRoot, name
}

func parseIndexFormats(formats []string) (bool, error) {
	if formats == nil {
		return false, fmt.Errorf("missing formats list in %s", IndexJSONRel)
	}
	if len(formats) == 0 {
		return false, fmt.Errorf("empty formats list in %s", IndexJSONRel)
	}
	includeMD := false
	for _, f := range formats {
		switch f {
		case string(model.FormatMarkdown):
			includeMD = true
		case string(model.FormatJSON):
		default:
			return false, fmt.Errorf("invalid format entry %q in %s", f, IndexJSONRel)
		}
	}
	return includeMD, nil
}

func collectIndexOwnedModules(modules []indexModEntry, includeMD bool, seenFolded, owned map[string]struct{}) error {
	for _, entry := range modules {
		if !sanitize.ValidSlugRe.MatchString(entry.Slug) {
			return fmt.Errorf("invalid module slug %q in %s", entry.Slug, IndexJSONRel)
		}
		if sanitize.IsReservedSlug(entry.Slug) {
			return fmt.Errorf("reserved module slug %q in %s", entry.Slug, IndexJSONRel)
		}
		expectedMD := entry.Slug + ".md"
		expectedJSON := JSONSubdir + "/" + entry.Slug + ".json"
		if entry.Markdown != "" && entry.Markdown != expectedMD {
			return fmt.Errorf("tampered markdown entry %q in %s", entry.Markdown, IndexJSONRel)
		}
		if entry.JSON != "" && entry.JSON != expectedJSON {
			return fmt.Errorf("tampered json entry %q in %s", entry.JSON, IndexJSONRel)
		}
		if err := validateGeneratedFilename(expectedJSON, seenFolded); err != nil {
			return err
		}
		owned[expectedJSON] = struct{}{}
		if includeMD {
			if err := validateGeneratedFilename(expectedMD, seenFolded); err != nil {
				return err
			}
			owned[expectedMD] = struct{}{}
		}
	}
	return nil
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

	var parsed struct {
		Counts        jsontext.Value  `json:"counts"`
		Formats       []string        `json:"formats"`
		Modules       []indexModEntry `json:"modules"`
		OpenItems     jsontext.Value  `json:"open_items"`
		SchemaVersion *int            `json:"schema_version"`
		Tags          jsontext.Value  `json:"tags"`
	}
	if err := json.Unmarshal(raw, &parsed, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("corrupt or invalid %s: %w", IndexJSONRel, err)
	}
	if parsed.SchemaVersion == nil {
		return nil, fmt.Errorf("missing schema_version in %s", IndexJSONRel)
	}
	if *parsed.SchemaVersion != model.SchemaVersion {
		return nil, fmt.Errorf("%w: got %d, want %d", ErrSchemaVersionMismatch, *parsed.SchemaVersion, model.SchemaVersion)
	}
	if parsed.Modules == nil {
		return nil, fmt.Errorf("missing modules list in %s", IndexJSONRel)
	}

	includeMD, err := parseIndexFormats(parsed.Formats)
	if err != nil {
		return nil, err
	}
	seenFolded := make(map[string]struct{})
	owned := make(map[string]struct{})
	if err := validateGeneratedFilename(IndexJSONRel, seenFolded); err != nil {
		return nil, err
	}
	owned[IndexJSONRel] = struct{}{}
	if includeMD {
		if err := validateGeneratedFilename(IndexMDRel, seenFolded); err != nil {
			return nil, err
		}
		owned[IndexMDRel] = struct{}{}
	}
	if err := collectIndexOwnedModules(parsed.Modules, includeMD, seenFolded, owned); err != nil {
		return nil, err
	}
	return owned, nil
}

func hasGeneratedMarkdownMarker(root *os.Root, name string) (bool, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("lstat %q: %w", name, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return false, nil
	}
	f, err := root.Open(name)
	if err != nil {
		return false, fmt.Errorf("open %q: %w", name, err)
	}
	defer func() { _ = f.Close() }()

	postInfo, err := f.Stat()
	if err != nil {
		return false, fmt.Errorf("fstat %q: %w", name, err)
	}
	if !postInfo.Mode().IsRegular() || !os.SameFile(info, postInfo) {
		return false, nil
	}
	marker := []byte(model.GeneratedMarkdownMarker)
	buf := make([]byte, len(marker))
	if _, err := io.ReadFull(f, buf); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return false, nil
		}
		return false, fmt.Errorf("read marker from %q: %w", name, err)
	}
	return bytes.Equal(buf, marker), nil
}

func readOwnedFilesFromMarkdownRoot(claimsRoot *os.Root) (map[string]struct{}, error) {
	dir, err := claimsRoot.Open(".")
	if err != nil {
		return nil, fmt.Errorf("open claims directory for listing: %w", err)
	}
	defer func() { _ = dir.Close() }()

	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, fmt.Errorf("list claims directory: %w", err)
	}
	seenFolded := make(map[string]struct{})
	owned := make(map[string]struct{})
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".md") {
			continue
		}
		if err := validateGeneratedFilename(name, seenFolded); err != nil {
			continue
		}
		marked, err := hasGeneratedMarkdownMarker(claimsRoot, name)
		if err != nil {
			return nil, err
		}
		if marked {
			owned[name] = struct{}{}
		}
	}
	return owned, nil
}

func preflightTargets(claimsRoot, jsonRoot *os.Root, expected map[string][]byte, owned map[string]struct{}) error {
	for _, name := range slices.Sorted(maps.Keys(expected)) {
		targetRoot, base := targetRootAndBase(claimsRoot, jsonRoot, name)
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

func pruneStaleFiles(claimsRoot, jsonRoot *os.Root, owned, desired map[string]struct{}) error {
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
		targetRoot, base := targetRootAndBase(claimsRoot, jsonRoot, stale)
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
		targetRoot, base := targetRootAndBase(claimsRoot, jsonRoot, stale)
		if err := targetRoot.Remove(base); err != nil {
			return fmt.Errorf("remove stale file %q: %w", stale, err)
		}
	}
	return nil
}

func prepareDesiredFiles(files map[string]string) (encoded map[string][]byte, desired map[string]struct{}, needJSONDir bool, err error) {
	seenFolded := make(map[string]struct{}, len(files))
	encoded = make(map[string][]byte, len(files))
	desired = make(map[string]struct{}, len(files))
	for name, content := range files {
		if err := validateGeneratedFilename(name, seenFolded); err != nil {
			return nil, nil, false, err
		}
		encoded[name] = []byte(content)
		desired[name] = struct{}{}
		if strings.HasPrefix(name, JSONSubdir+"/") {
			needJSONDir = true
		}
	}
	return encoded, desired, needJSONDir, nil
}

func resolveOwnedFiles(claimsRoot, jsonRoot *os.Root, hasJSONDir, ignoreSchemaMismatch bool) (map[string]struct{}, bool, error) {
	owned := map[string]struct{}{}
	if hasJSONDir {
		var err error
		owned, err = readOwnedFilesFromJSONRoot(jsonRoot)
		if ignoreSchemaMismatch && errors.Is(err, ErrSchemaVersionMismatch) {
			return nil, true, nil
		}
		if err != nil {
			return nil, false, err
		}
	}
	if len(owned) == 0 {
		var err error
		owned, err = readOwnedFilesFromMarkdownRoot(claimsRoot)
		if err != nil {
			return nil, false, err
		}
	}
	return owned, false, nil
}

func writeFilesOrdered(claimsRoot, jsonRoot *os.Root, encoded map[string][]byte) error {
	// Write json/index.json first so ownership is durable before new files appear.
	if data, ok := encoded[IndexJSONRel]; ok {
		if err := atomicWriteFile(jsonRoot, IndexJSONBase, data); err != nil {
			return err
		}
	}
	// Write remaining module files.
	for _, name := range slices.Sorted(maps.Keys(encoded)) {
		if name == IndexJSONRel || name == IndexMDRel {
			continue
		}
		targetRoot, base := targetRootAndBase(claimsRoot, jsonRoot, name)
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

	encoded, desired, needJSONDir, err := prepareDesiredFiles(files)
	if err != nil {
		return err
	}
	if err := repoRootHandle.MkdirAll(relDir, 0o755); err != nil {
		return fmt.Errorf("create claims dir %q: %w", relDir, err)
	}
	if err := rejectSymlinkChain(repoRootHandle, relDir); err != nil {
		return err
	}

	claimsRoot, err := repoRootHandle.OpenRoot(relDir)
	if err != nil {
		return fmt.Errorf("open claims dir %q: %w", relDir, err)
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

	owned, _, err := resolveOwnedFiles(claimsRoot, jsonRoot, hasJSONDir, false)
	if err != nil {
		return err
	}
	if err := preflightTargets(claimsRoot, jsonRoot, encoded, owned); err != nil {
		return err
	}

	// Prune stale files while existing json/index.json still records ownership.
	if err := pruneStaleFiles(claimsRoot, jsonRoot, owned, desired); err != nil {
		return err
	}
	if !needJSONDir && jsonRoot != nil {
		_ = jsonRoot.Close()
		jsonRoot = nil
		if info, statErr := claimsRoot.Lstat(JSONSubdir); statErr == nil && info.Mode()&fs.ModeSymlink == 0 && info.IsDir() {
			_ = claimsRoot.Remove(JSONSubdir)
		}
	}
	if needJSONDir && jsonRoot == nil {
		jsonRoot, err = ensureJSONRoot(claimsRoot)
		if err != nil {
			return err
		}
	}
	return writeFilesOrdered(claimsRoot, jsonRoot, encoded)
}

func diffExpectedFiles(claimsRoot, jsonRoot *os.Root, expected map[string][]byte) ([]string, []diffPair, error) {
	var diffs []string
	var diffPairs []diffPair
	for _, name := range slices.Sorted(maps.Keys(expected)) {
		want := expected[name]
		targetRoot, base := targetRootAndBase(claimsRoot, jsonRoot, name)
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

func collectStaleFiles(claimsRoot, jsonRoot *os.Root, owned, desired map[string]struct{}) ([]string, error) {
	var staleList []string
	for _, stale := range slices.Sorted(maps.Keys(owned)) {
		if _, keep := desired[stale]; keep {
			continue
		}
		targetRoot, base := targetRootAndBase(claimsRoot, jsonRoot, stale)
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

	expected, desired, _, err := prepareDesiredFiles(files)
	if err != nil {
		return nil, "", err
	}

	info, err := repoRootHandle.Lstat(relDir)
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
	if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
		return nil, "", fmt.Errorf("claims directory %q must be a regular directory", relDir)
	}

	claimsRoot, err := repoRootHandle.OpenRoot(relDir)
	if err != nil {
		return nil, "", fmt.Errorf("open claims dir %q: %w", relDir, err)
	}
	defer func() { _ = claimsRoot.Close() }()

	jsonRoot, hasJSONDir, err := openJSONRoot(claimsRoot)
	if err != nil {
		return nil, "", err
	}
	if jsonRoot != nil {
		defer func() { _ = jsonRoot.Close() }()
	}

	owned, schemaMismatch, err := resolveOwnedFiles(claimsRoot, jsonRoot, hasJSONDir, true)
	if err != nil {
		return nil, "", err
	}
	if schemaMismatch {
		return []string{"outdated: " + IndexJSONRel}, "", nil
	}
	if err := preflightTargets(claimsRoot, jsonRoot, expected, owned); err != nil {
		return nil, "", err
	}

	diffs, diffPairs, err := diffExpectedFiles(claimsRoot, jsonRoot, expected)
	if err != nil {
		return nil, "", err
	}
	staleList, err := collectStaleFiles(claimsRoot, jsonRoot, owned, desired)
	if err != nil {
		return nil, "", err
	}
	diffs = append(diffs, staleList...)
	return diffs, formatUnifiedDiff(diffPairs, MaxDiffLines), nil
}
