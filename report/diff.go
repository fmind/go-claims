package report

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/render"
	"github.com/fmind/go-claims/internal/storage"
)

// ClaimDiff summarizes one added, removed, status-changed, or content-changed claim.
type ClaimDiff struct {
	Detail     string `json:"detail,omitzero"`
	FromStatus string `json:"from_status,omitzero"`
	ID         string `json:"id"`
	ModuleSlug string `json:"module_slug"`
	Status     string `json:"status,omitzero"`
	Title      string `json:"title"`
}

// DiagramDiff summarizes one added, removed, or edited semantic diagram fact.
type DiagramDiff struct {
	Action string `json:"action"`
	Detail string `json:"detail,omitzero"`
	Group  string `json:"group"`
	Item   string `json:"item"`
	Kind   string `json:"kind"`
}

// DiffResult holds structured and Markdown semantic intent changes.
type DiffResult struct {
	ClaimsAdded         []ClaimDiff   `json:"claims_added,omitzero"`
	ClaimsChanged       []ClaimDiff   `json:"claims_changed,omitzero"`
	ClaimsRemoved       []ClaimDiff   `json:"claims_removed,omitzero"`
	ClaimsStatusChanged []ClaimDiff   `json:"claims_status_changed,omitzero"`
	DiagramChanges      []DiagramDiff `json:"diagram_changes,omitzero"`
	HasChanges          bool          `json:"has_changes"`
	Diagnostics         string        `json:"-"`
	Markdown            string        `json:"-"`
}

func toDiffResult(sd model.SemanticDiff) DiffResult {
	convertClaims := func(in []model.ClaimDiffEntry) []ClaimDiff {
		if len(in) == 0 {
			return nil
		}
		out := make([]ClaimDiff, len(in))
		for i, c := range in {
			out[i] = ClaimDiff{
				Detail:     c.Detail,
				FromStatus: string(c.FromStatus),
				ID:         c.ID,
				ModuleSlug: c.ModuleSlug,
				Status:     string(c.Status),
				Title:      c.Title,
			}
		}
		return out
	}
	var diagChanges []DiagramDiff
	if len(sd.DiagramChanges) > 0 {
		diagChanges = make([]DiagramDiff, len(sd.DiagramChanges))
		for i, d := range sd.DiagramChanges {
			diagChanges[i] = DiagramDiff{
				Action: d.Action,
				Detail: d.Detail,
				Group:  d.Group,
				Item:   d.Item,
				Kind:   d.Kind,
			}
		}
	}
	return DiffResult{
		ClaimsAdded:         convertClaims(sd.ClaimsAdded),
		ClaimsChanged:       convertClaims(sd.ClaimsChanged),
		ClaimsRemoved:       convertClaims(sd.ClaimsRemoved),
		ClaimsStatusChanged: convertClaims(sd.ClaimsStatusChanged),
		DiagramChanges:      diagChanges,
		HasChanges:          sd.HasChanges,
		Markdown:            render.RenderDiffMarkdown(sd),
	}
}

// DiffDirs compares semantic intent offline between two pre-existing claims directories.
func DiffDirs(baseDir, headDir string) (DiffResult, error) {
	if strings.TrimSpace(baseDir) == "" || strings.TrimSpace(headDir) == "" {
		return DiffResult{}, fmt.Errorf("%w: baseDir and headDir are required", ErrInvalidOptions)
	}
	baseSnap, err := storage.LoadSnapshot(baseDir)
	if err != nil {
		return DiffResult{}, fmt.Errorf("load base claims snapshot: %w", err)
	}
	headSnap, err := storage.LoadSnapshot(headDir)
	if err != nil {
		return DiffResult{}, fmt.Errorf("load head claims snapshot: %w", err)
	}
	return toDiffResult(model.ComputeSemanticDiff(baseSnap, headSnap)), nil
}

// Diff compares semantic intent between committed claims/ reports and live test execution.
func Diff(ctx context.Context, opts Options) (DiffResult, error) {
	if err := ctx.Err(); err != nil {
		return DiffResult{}, err
	}
	opts.NoMarkdown = true
	prep, err := prepareModelReports(
		ctx,
		opts,
		"build failed during go test; claims diff failed",
		"test suite failed; claims diff failed",
		"cannot diff reports on partial run (%w)",
		"zero claims executed",
	)
	if err != nil {
		return DiffResult{Diagnostics: prep.res.Diagnostics}, err
	}
	if err := ctx.Err(); err != nil {
		return DiffResult{}, err
	}

	baseSnap, err := storage.LoadConfinedSnapshot(prep.root, prep.relDir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return DiffResult{}, fmt.Errorf("load committed claims snapshot: %w", err)
		}
		baseSnap = model.ReportSnapshot{}
	}
	modMap := make(map[string]model.ModuleReport, len(prep.mods))
	for _, m := range prep.mods {
		modMap[m.Slug] = m
	}
	headSnap := model.ReportSnapshot{
		Diagrams: prep.diagrams,
		Index:    prep.idx,
		Modules:  modMap,
	}
	return toDiffResult(model.ComputeSemanticDiff(baseSnap, headSnap)), nil
}
