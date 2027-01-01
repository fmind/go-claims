package render

import (
	"slices"
	"strings"

	"github.com/fmind/go-claims/internal/model"
)

// RenderDiffMarkdown renders a deterministic, XSS-safe Markdown summary of semantic intent changes.
func RenderDiffMarkdown(diff model.SemanticDiff) string {
	lines := []string{"# Claims Diff"}
	if !diff.HasChanges {
		lines = append(lines, "", "No semantic changes detected.")
		return strings.Join(lines, "\n") + "\n"
	}

	if len(diff.ClaimsAdded) > 0 || len(diff.ClaimsChanged) > 0 || len(diff.ClaimsRemoved) > 0 || len(diff.ClaimsStatusChanged) > 0 {
		lines = append(lines, "", "## Claims", "")
		for _, cl := range diff.ClaimsAdded {
			lines = append(lines, "- **Added** "+FormatCodeSpan(cl.ModuleSlug+"/"+cl.ID, false)+" ["+EscapeMDInline(string(cl.Status))+"]: "+EscapeMDItemText(cl.Title))
		}
		for _, cl := range diff.ClaimsStatusChanged {
			line := "- **Status** " + FormatCodeSpan(cl.ModuleSlug+"/"+cl.ID, false) + " [" + EscapeMDInline(string(cl.FromStatus)) + "] -> [" + EscapeMDInline(string(cl.Status)) + "]: " + EscapeMDItemText(cl.Title)
			if cl.Detail != "" {
				line += " (" + EscapeMDInline(cl.Detail) + ")"
			}
			lines = append(lines, line)
		}
		for _, cl := range diff.ClaimsChanged {
			line := "- **Changed** " + FormatCodeSpan(cl.ModuleSlug+"/"+cl.ID, false) + " [" + EscapeMDInline(string(cl.Status)) + "]: " + EscapeMDItemText(cl.Title)
			if cl.Detail != "" {
				line += " (" + EscapeMDInline(cl.Detail) + ")"
			}
			lines = append(lines, line)
		}
		for _, cl := range diff.ClaimsRemoved {
			lines = append(lines, "- **Removed** "+FormatCodeSpan(cl.ModuleSlug+"/"+cl.ID, false)+" ["+EscapeMDInline(string(cl.Status))+"]: "+EscapeMDItemText(cl.Title))
		}
	}

	if len(diff.DiagramChanges) > 0 {
		lines = append(lines, "", "## Diagrams", "")
		hasDetail := slices.ContainsFunc(diff.DiagramChanges, func(dc model.DiagramChange) bool { return dc.Detail != "" })
		headers := []string{"Change", "Group", "Kind", "Item"}
		if hasDetail {
			headers = append(headers, "Detail")
		}
		rows := make([][]string, len(diff.DiagramChanges))
		for i, dc := range diff.DiagramChanges {
			row := []string{
				FormatCodeSpan(dc.Action, true),
				FormatCodeSpan(dc.Group, true),
				FormatCodeSpan(dc.Kind, true),
				FormatCodeSpan(dc.Item, true),
			}
			if hasDetail {
				row = append(row, EscapeMDHeading(dc.Detail, true))
			}
			rows[i] = row
		}
		lines = append(lines, renderTable(headers, rows, nil)...)
	}
	return strings.Join(lines, "\n") + "\n"
}
