package render

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"

	"github.com/fmind/go-claims/internal/model"
)

// RenderJSON renders strict deterministic RFC 8259 JSON with 2-space indent and trailing newline.
func RenderJSON(payload any) (string, error) {
	b, err := json.Marshal(
		payload,
		json.Deterministic(true),
		jsontext.WithIndent("  "),
		jsontext.EscapeForHTML(false),
	)
	if err != nil {
		return "", fmt.Errorf("marshal JSON report: %w", err)
	}
	return string(b) + "\n", nil
}

// RenderModuleJSON renders json/<slug>.json.
func RenderModuleJSON(report model.ModuleReport) (string, error) {
	return RenderJSON(report)
}

// RenderIndexJSON renders json/index.json.
func RenderIndexJSON(report model.IndexReport) (string, error) {
	return RenderJSON(report)
}
