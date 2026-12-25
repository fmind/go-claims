package render

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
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
