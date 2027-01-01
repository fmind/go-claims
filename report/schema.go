package report

import (
	"bytes"
	_ "embed"

	"github.com/fmind/go-claims/internal/model"
)

// SchemaVersion identifies the emitted JSON report schema version.
const SchemaVersion = model.SchemaVersion

//go:embed schemas/v4.json
var schemaV4 []byte

// Schema returns a defensive copy of the embedded Draft 2020-12 JSON Schema v4.
func Schema() []byte {
	return bytes.Clone(schemaV4)
}

// Version returns the normalized module version without a leading "v" prefix.
func Version() string {
	return model.Version()
}
