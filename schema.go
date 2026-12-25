package claims

import (
	"bytes"
	_ "embed"

	"github.com/fmind/go-claims/internal/model"
)

// SchemaVersion identifies the emitted JSON report schema version.
const SchemaVersion = model.SchemaVersion

//go:embed schemas/v1.json
var schemaV1 []byte

// Schema returns a defensive copy of the embedded Draft 2020-12 JSON Schema v1.
func Schema() []byte {
	return bytes.Clone(schemaV1)
}
