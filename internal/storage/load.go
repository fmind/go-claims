package storage

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/fmind/go-claims/internal/model"
)

const (
	MaxDiffModules    = 256
	MaxDiffFileBytes  = 8 << 20
	MaxDiffTotalBytes = 32 << 20
)

// LoadSnapshot reads, validates, and re-sanitizes a claims/json report set from dir without following symlinks.
func LoadSnapshot(dir string) (model.ReportSnapshot, error) {
	if strings.TrimSpace(dir) == "" || strings.ContainsRune(dir, '\x00') {
		return model.ReportSnapshot{}, errors.New("claims snapshot directory must be a non-empty valid path")
	}
	cleanDir := filepath.Clean(dir)
	info, err := os.Lstat(cleanDir)
	if err != nil {
		return model.ReportSnapshot{}, fmt.Errorf("stat claims snapshot dir %q: %w", dir, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
		return model.ReportSnapshot{}, fmt.Errorf("claims snapshot directory %q must be a regular directory", dir)
	}
	claimsRoot, err := os.OpenRoot(cleanDir)
	if err != nil {
		return model.ReportSnapshot{}, fmt.Errorf("open claims snapshot dir %q: %w", dir, err)
	}
	defer func() { _ = claimsRoot.Close() }()

	postInfo, err := claimsRoot.Stat(".")
	if err != nil {
		return model.ReportSnapshot{}, fmt.Errorf("stat opened claims snapshot dir %q: %w", dir, err)
	}
	if !postInfo.IsDir() || !os.SameFile(info, postInfo) {
		return model.ReportSnapshot{}, fmt.Errorf("refusing claims snapshot dir %q changed during open", dir)
	}
	return loadSnapshotFromClaimsRoot(claimsRoot)
}

// LoadConfinedSnapshot reads a claims/json report set from a strict non-symlink subdirectory under repoRoot.
func LoadConfinedSnapshot(repoRoot, rawClaimsDir string) (model.ReportSnapshot, error) {
	repoRootHandle, relDir, err := openConfinedRoot(repoRoot, rawClaimsDir)
	if err != nil {
		return model.ReportSnapshot{}, err
	}
	defer func() { _ = repoRootHandle.Close() }()

	claimsRoot, err := openClaimsRoot(repoRootHandle, relDir)
	if err != nil {
		return model.ReportSnapshot{}, err
	}
	defer func() { _ = claimsRoot.Close() }()
	return loadSnapshotFromClaimsRoot(claimsRoot)
}

func loadSnapshotFromClaimsRoot(claimsRoot *os.Root) (model.ReportSnapshot, error) {
	jsonRoot, hasJSON, err := openJSONRoot(claimsRoot)
	if err != nil {
		return model.ReportSnapshot{}, err
	}
	if !hasJSON {
		return model.ReportSnapshot{}, fmt.Errorf("missing %s directory: %w", JSONSubdir, fs.ErrNotExist)
	}
	defer func() { _ = jsonRoot.Close() }()

	exists, rawIdx, err := readRegularBytesNoFollow(jsonRoot, IndexJSONBase, MaxIndexJSONBytes)
	if err != nil {
		return model.ReportSnapshot{}, err
	}
	if !exists {
		return model.ReportSnapshot{}, fmt.Errorf("missing %s: %w", IndexJSONRel, fs.ErrNotExist)
	}
	if rawIdx == nil {
		return model.ReportSnapshot{}, fmt.Errorf("refusing to read oversized %s (> %d bytes)", IndexJSONRel, MaxIndexJSONBytes)
	}

	idx, err := decodeValidatedIndex(rawIdx, true)
	if err != nil {
		return model.ReportSnapshot{}, err
	}
	if len(idx.Modules) > MaxDiffModules {
		return model.ReportSnapshot{}, fmt.Errorf("%s lists %d modules (max %d)", IndexJSONRel, len(idx.Modules), MaxDiffModules)
	}

	totalBytes := int64(len(rawIdx))
	modules := make(map[string]model.ModuleReport, len(idx.Modules))
	seenFolded := make(map[string]struct{}, len(idx.Modules))
	for _, entry := range idx.Modules {
		expectedJSON := JSONSubdir + "/" + entry.Slug + ".json"
		if err := validateGeneratedFilename(expectedJSON, seenFolded); err != nil {
			return model.ReportSnapshot{}, err
		}
		modFile := entry.Slug + ".json"
		modExists, modRaw, err := readRegularBytesNoFollow(jsonRoot, modFile, MaxDiffFileBytes)
		if err != nil {
			return model.ReportSnapshot{}, err
		}
		if !modExists {
			return model.ReportSnapshot{}, fmt.Errorf("missing listed module report %s/%s", JSONSubdir, modFile)
		}
		if modRaw == nil {
			return model.ReportSnapshot{}, fmt.Errorf("refusing oversized module report %s/%s (> %d bytes)", JSONSubdir, modFile, MaxDiffFileBytes)
		}
		totalBytes += int64(len(modRaw))
		if totalBytes > MaxDiffTotalBytes {
			return model.ReportSnapshot{}, fmt.Errorf("claims snapshot exceeded total size budget (%d bytes)", MaxDiffTotalBytes)
		}
		mod, err := decodeValidatedModule(modRaw, entry.Slug)
		if err != nil {
			return model.ReportSnapshot{}, err
		}
		modules[entry.Slug] = mod
	}

	var diag *model.DiagramsReport
	if len(idx.Diagrams) > 0 || idx.DiagramsJSON != "" {
		diagExists, diagRaw, err := readRegularBytesNoFollow(jsonRoot, DiagramsJSONBase, MaxDiffFileBytes)
		if err != nil {
			return model.ReportSnapshot{}, err
		}
		if !diagExists {
			return model.ReportSnapshot{}, fmt.Errorf("missing listed diagram report %s", DiagramsJSONRel)
		}
		if diagRaw == nil {
			return model.ReportSnapshot{}, fmt.Errorf("refusing oversized diagram report %s (> %d bytes)", DiagramsJSONRel, MaxDiffFileBytes)
		}
		totalBytes += int64(len(diagRaw))
		if totalBytes > MaxDiffTotalBytes {
			return model.ReportSnapshot{}, fmt.Errorf("claims snapshot exceeded total size budget (%d bytes)", MaxDiffTotalBytes)
		}
		parsedDiag, err := decodeValidatedDiagrams(diagRaw)
		if err != nil {
			return model.ReportSnapshot{}, err
		}
		if err := verifyIndexDiagramsMatch(idx.Diagrams, parsedDiag); err != nil {
			return model.ReportSnapshot{}, err
		}
		diag = &parsedDiag
	}

	return model.ReportSnapshot{
		Diagrams: diag,
		Index:    idx,
		Modules:  modules,
	}, nil
}

func verifyIndexDiagramsMatch(summaries []model.DiagramSummary, diag model.DiagramsReport) error {
	if len(summaries) != len(diag.Groups) {
		return fmt.Errorf("%s lists %d diagram groups, but %s contains %d", IndexJSONRel, len(summaries), DiagramsJSONRel, len(diag.Groups))
	}
	bySlug := make(map[string]model.DiagramGroup, len(diag.Groups))
	for _, g := range diag.Groups {
		bySlug[g.Slug] = g
	}
	for _, s := range summaries {
		g, ok := bySlug[s.Slug]
		if !ok {
			return fmt.Errorf("%s lists diagram group %q missing from %s", IndexJSONRel, s.Slug, DiagramsJSONRel)
		}
		if len(s.Kinds) != len(g.Kinds) {
			return fmt.Errorf("%s diagram group %q kinds mismatch %s", IndexJSONRel, s.Slug, DiagramsJSONRel)
		}
		gKinds := make(map[string]struct{}, len(g.Kinds))
		for _, k := range g.Kinds {
			gKinds[k] = struct{}{}
		}
		for _, k := range s.Kinds {
			if _, exists := gKinds[k]; !exists {
				return fmt.Errorf("%s diagram group %q kind %q missing from %s", IndexJSONRel, s.Slug, k, DiagramsJSONRel)
			}
		}
	}
	return nil
}

func decodeValidatedIndex(raw []byte, requireMarkdownFlag bool) (model.IndexReport, error) {
	var probe struct {
		Markdown      *bool `json:"markdown"`
		SchemaVersion *int  `json:"schema_version"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return model.IndexReport{}, fmt.Errorf("corrupt or invalid %s: %w", IndexJSONRel, err)
	}
	if probe.SchemaVersion == nil {
		return model.IndexReport{}, fmt.Errorf("missing schema_version in %s", IndexJSONRel)
	}
	if *probe.SchemaVersion != model.SchemaVersion {
		return model.IndexReport{}, fmt.Errorf("%w: got %d, want %d", ErrSchemaVersionMismatch, *probe.SchemaVersion, model.SchemaVersion)
	}
	if requireMarkdownFlag && probe.Markdown == nil {
		return model.IndexReport{}, fmt.Errorf("missing markdown flag in %s", IndexJSONRel)
	}

	var idx model.IndexReport
	if err := json.Unmarshal(raw, &idx, json.RejectUnknownMembers(true), json.WithUnmarshalers(model.ExactNumberUnmarshalers())); err != nil {
		return model.IndexReport{}, fmt.Errorf("corrupt or invalid %s: %w", IndexJSONRel, err)
	}
	return model.ValidateAndSanitizeIndexReport(idx)
}

func decodeValidatedModule(raw []byte, expectedSlug string) (model.ModuleReport, error) {
	var mod model.ModuleReport
	if err := json.Unmarshal(raw, &mod, json.RejectUnknownMembers(true), json.WithUnmarshalers(model.ExactNumberUnmarshalers())); err != nil {
		return model.ModuleReport{}, fmt.Errorf("corrupt or invalid %s/%s.json: %w", JSONSubdir, expectedSlug, err)
	}
	return model.ValidateAndSanitizeModuleReport(mod, expectedSlug)
}

func decodeValidatedDiagrams(raw []byte) (model.DiagramsReport, error) {
	var diag model.DiagramsReport
	if err := json.Unmarshal(raw, &diag, json.RejectUnknownMembers(true), json.WithUnmarshalers(model.ExactNumberUnmarshalers())); err != nil {
		return model.DiagramsReport{}, fmt.Errorf("corrupt or invalid %s: %w", DiagramsJSONRel, err)
	}
	return model.ValidateAndSanitizeDiagramsReport(diag)
}
