package report

import (
	"bytes"
	_ "embed"

	"github.com/fmind/go-claims/internal/model"
)

// SchemaVersion identifies the emitted JSON report schema version.
const SchemaVersion = model.SchemaVersion

//go:embed schemas/v3.json
var schemaV3 []byte

// Schema returns a defensive copy of the embedded Draft 2020-12 JSON Schema v3.
func Schema() []byte {
	return bytes.Clone(schemaV3)
}

// Version returns the normalized module version without a leading "v" prefix.
func Version() string {
	return model.Version()
}
