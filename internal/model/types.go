// Package model defines deterministic data structures and aggregation for go-claims reports.
package model

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	// ModulePath identifies the library import path for build info and scope checks.
	ModulePath = "github.com/fmind/go-claims"

	// SchemaVersion identifies the emitted JSON report schema version.
	SchemaVersion = 5

	// MaxCasesPerClaim bounds how many cases appear in a single claim report.
	MaxCasesPerClaim = 100

	maxDecodeJSONDepth = 64

	// AttrName is the testing.TB.Attr key carrying a claim event payload.
	AttrName = "claims.event"

	// AttrPartName is the testing.TB.Attr key carrying a chunk of an oversized claim event payload.
	AttrPartName = "claims.event.part"
)

// DeclaredStatus represents an authored claim lifecycle status.
type DeclaredStatus string

const (
	DeclaredImplemented DeclaredStatus = "implemented"
	DeclaredTodo        DeclaredStatus = "todo"
	DeclaredSkipped     DeclaredStatus = "skipped"
)

// ClaimStatus represents a folded runtime claim outcome.
type ClaimStatus string

const (
	StatusImplemented ClaimStatus = "implemented"
	StatusSkipped     ClaimStatus = "skipped"
	StatusTodo        ClaimStatus = "todo"
	StatusBroken      ClaimStatus = "broken"
)

// StepStatus represents the outcome of a recorded step.
type StepStatus string

const (
	StepPassed  StepStatus = "passed"
	StepFailed  StepStatus = "failed"
	StepSkipped StepStatus = "skipped"
)

// StatusSeverity returns the deterministic fold severity (broken > todo > skipped > implemented).
func StatusSeverity(s ClaimStatus) int {
	switch s {
	case StatusBroken:
		return 3
	case StatusTodo:
		return 2
	case StatusSkipped:
		return 1
	default:
		return 0
	}
}

// WorstStatus returns the highest-severity status in statuses (implemented if empty).
func WorstStatus(statuses []ClaimStatus) ClaimStatus {
	best := StatusImplemented
	for _, s := range statuses {
		if StatusSeverity(s) > StatusSeverity(best) {
			best = s
		}
	}
	return best
}

// StatusCounts summarizes claim outcomes.
// Fields are ordered alphabetically by JSON key for deterministic encoding/json/v2 output.
type StatusCounts struct {
	Broken      int `json:"broken"`
	Implemented int `json:"implemented"`
	Skipped     int `json:"skipped"`
	Todo        int `json:"todo"`
	Total       int `json:"total"`
}

// CountStatuses aggregates statuses into StatusCounts.
func CountStatuses(statuses []ClaimStatus) StatusCounts {
	var c StatusCounts
	for _, s := range statuses {
		switch s {
		case StatusBroken:
			c.Broken++
		case StatusImplemented:
			c.Implemented++
		case StatusSkipped:
			c.Skipped++
		case StatusTodo:
			c.Todo++
		}
	}
	c.Total = c.Broken + c.Implemented + c.Skipped + c.Todo
	return c
}

// SourceLocation identifies a repo-relative POSIX source path and optional 1-based line.
type SourceLocation struct {
	Line int    `json:"line,omitzero"`
	Path string `json:"path"`
}

// StepRecord captures one execution step and any nested child steps.
type StepRecord struct {
	Children []StepRecord `json:"children,omitzero"`
	Status   StepStatus   `json:"status"`
	Title    string       `json:"title"`
}

// RecordEntry holds either a positional note ({text}) or a key-value fact ({key, value}).
type RecordEntry struct {
	Key   string `json:"-"` // serialized via MarshalJSONTo and UnmarshalJSONFrom
	Text  string `json:"-"`
	Value any    `json:"-"`
}

// MarshalJSONTo emits either {"key":...,"value":...} or {"text":...} matching report/schemas/v5.json.
func (r RecordEntry) MarshalJSONTo(enc *jsontext.Encoder) error {
	if r.Key != "" {
		return json.MarshalEncode(enc, struct {
			Key   string `json:"key"`
			Value any    `json:"value"`
		}{Key: r.Key, Value: r.Value}, json.Deterministic(true))
	}
	return json.MarshalEncode(enc, struct {
		Text string `json:"text"`
	}{Text: r.Text}, json.Deterministic(true))
}

// ExactNumberUnmarshalers returns json/v2 unmarshalers that decode JSON integers
// inside any as int64 or uint64 before falling back to float64.
func ExactNumberUnmarshalers() *json.Unmarshalers {
	return exactNumberUnmarshalers
}

var exactNumberUnmarshalers = json.UnmarshalFromFunc(func(dec *jsontext.Decoder, dst *any) error {
	val, err := decodeExactJSONValue(dec, 0)
	if err != nil {
		return err
	}
	*dst = val
	return nil
})

func decodeExactJSONValue(dec *jsontext.Decoder, depth int) (any, error) {
	if depth > maxDecodeJSONDepth {
		return nil, fmt.Errorf("JSON nesting depth exceeds %d", maxDecodeJSONDepth)
	}
	switch dec.PeekKind() {
	case 'n':
		_, err := dec.ReadToken()
		return nil, err
	case 't', 'f':
		tok, err := dec.ReadToken()
		if err != nil {
			return nil, err
		}
		return tok.Bool(), nil
	case '"':
		tok, err := dec.ReadToken()
		if err != nil {
			return nil, err
		}
		return tok.String(), nil
	case '0':
		return decodeExactJSONNumber(dec)
	case '[':
		return decodeExactJSONArray(dec, depth+1)
	case '{':
		return decodeExactJSONObject(dec, depth+1)
	default:
		tok, err := dec.ReadToken()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("unexpected JSON token %s", tok.Kind())
	}
}

func decodeExactJSONNumber(dec *jsontext.Decoder) (any, error) {
	tok, err := dec.ReadToken()
	if err != nil {
		return nil, err
	}
	raw := tok.String()
	if !strings.ContainsAny(raw, ".eE") && raw != "-0" {
		if i, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return i, nil
		}
		if u, err := strconv.ParseUint(raw, 10, 64); err == nil {
			return u, nil
		}
	}
	return tok.Float()
}

func decodeExactJSONArray(dec *jsontext.Decoder, depth int) ([]any, error) {
	if _, err := dec.ReadToken(); err != nil {
		return nil, err
	}
	out := []any{}
	for dec.PeekKind() != ']' {
		elem, err := decodeExactJSONValue(dec, depth)
		if err != nil {
			return nil, err
		}
		out = append(out, elem)
	}
	if _, err := dec.ReadToken(); err != nil {
		return nil, err
	}
	return out, nil
}

func decodeExactJSONObject(dec *jsontext.Decoder, depth int) (map[string]any, error) { //allow:dynamic-map decodes arbitrary claim Params JSON object
	if _, err := dec.ReadToken(); err != nil {
		return nil, err
	}
	out := map[string]any{} //allow:dynamic-map decodes arbitrary claim Params JSON object
	for dec.PeekKind() != '}' {
		keyTok, err := dec.ReadToken()
		if err != nil {
			return nil, err
		}
		key := keyTok.String()
		if _, dup := out[key]; dup {
			return nil, fmt.Errorf("duplicate object member name %q", sanitizeWireErrToken(key, nil))
		}
		val, err := decodeExactJSONValue(dec, depth)
		if err != nil {
			return nil, err
		}
		out[key] = val
	}
	if _, err := dec.ReadToken(); err != nil {
		return nil, err
	}
	return out, nil
}

// UnmarshalJSONFrom decodes either {"key":...,"value":...} or {"text":...}.
func (r *RecordEntry) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() != '{' {
		return fmt.Errorf("record entry must be a JSON object, got %s", dec.PeekKind())
	}
	if _, err := dec.ReadToken(); err != nil {
		return err
	}
	var (
		hasKey, hasText, hasValue bool
		key, text                 string
		val                       any
	)
	for dec.PeekKind() != '}' {
		kTok, err := dec.ReadToken()
		if err != nil {
			return err
		}
		switch kTok.String() {
		case "key":
			if hasKey {
				return errors.New("duplicate 'key' field in record entry")
			}
			vTok, err := dec.ReadToken()
			if err != nil {
				return err
			}
			if vTok.Kind() != '"' {
				return errors.New("record entry 'key' must be a string")
			}
			key = vTok.String()
			hasKey = true
		case "text":
			if hasText {
				return errors.New("duplicate 'text' field in record entry")
			}
			vTok, err := dec.ReadToken()
			if err != nil {
				return err
			}
			if vTok.Kind() != '"' {
				return errors.New("record entry 'text' must be a string")
			}
			text = vTok.String()
			hasText = true
		case "value":
			if hasValue {
				return errors.New("duplicate 'value' field in record entry")
			}
			v, err := decodeExactJSONValue(dec, 0)
			if err != nil {
				return err
			}
			val = v
			hasValue = true
		default:
			return fmt.Errorf("unknown record entry field %q", sanitizeWireErrToken(kTok.String(), nil))
		}
	}
	if _, err := dec.ReadToken(); err != nil {
		return err
	}
	if hasKey && hasText {
		return errors.New("record entry must contain either 'text' or 'key', not both")
	}
	if hasKey {
		if key == "" {
			return errors.New("record entry key must not be empty")
		}
		if !hasValue {
			return errors.New("keyed record entry requires a 'value' field")
		}
		r.Key = key
		r.Value = val
		r.Text = ""
		return nil
	}
	if hasText {
		if hasValue {
			return errors.New("text record entry must not contain a 'value' field")
		}
		r.Text = text
		r.Key = ""
		r.Value = nil
		return nil
	}
	return errors.New("record entry must contain either 'text' or 'key'")
}

// CaseRecord captures one executed case under a claim.
type CaseRecord struct {
	CaseID  string         `json:"case_id,omitzero"`
	Params  map[string]any `json:"params"` //allow:dynamic-map arbitrary claim Params schema field
	Reason  *string        `json:"reason"`
	Records []RecordEntry  `json:"records"`
	Status  ClaimStatus    `json:"status"`
	Steps   []StepRecord   `json:"steps"`
}

// ClaimRecord groups one or more cases belonging to a single claim.
type ClaimRecord struct {
	Cases              []CaseRecord    `json:"cases"`
	DeclaredStatus     DeclaredStatus  `json:"declared_status"`
	ID                 string          `json:"id"`
	IDExplicit         bool            `json:"id_explicit"`
	IsParameterized    bool            `json:"-"`
	OmittedCases       int             `json:"omitted_cases,omitzero"`
	Qualname           string          `json:"qualname"`
	Requires           []string        `json:"requires,omitzero"`
	Section            *string         `json:"section"`
	SectionDescription string          `json:"section_description,omitzero"`
	Source             *SourceLocation `json:"source"`
	Status             ClaimStatus     `json:"status"`
	Summary            string          `json:"summary"`
	Tags               []string        `json:"tags"`
	Title              string          `json:"title"`
}

// ModuleReport holds all claims belonging to a single module slug.
type ModuleReport struct {
	Claims        []ClaimRecord `json:"claims"`
	Counts        StatusCounts  `json:"counts"`
	Description   string        `json:"description"`
	SchemaVersion int           `json:"schema_version"`
	Slug          string        `json:"slug"`
	Title         string        `json:"title"`
}

// ModuleSummary is a row in index.json and claims/README.md.
type ModuleSummary struct {
	Counts   StatusCounts `json:"counts"`
	JSON     string       `json:"json"`
	Markdown string       `json:"markdown,omitzero"`
	Slug     string       `json:"slug"`
	Summary  string       `json:"summary,omitzero"`
	Title    string       `json:"title"`
}

// OpenItem identifies a broken, todo, or skipped claim in index.json.
type OpenItem struct {
	ID          string      `json:"id"`
	IDExplicit  bool        `json:"id_explicit"`
	ModuleSlug  string      `json:"module_slug"`
	ModuleTitle string      `json:"module_title"`
	Reason      *string     `json:"reason"`
	Status      ClaimStatus `json:"status"`
	Title       string      `json:"title"`
}

// TagSummary aggregates status counts for a single tag across modules.
type TagSummary struct {
	Counts StatusCounts `json:"counts"`
	Tag    string       `json:"tag"`
}

// IndexReport is the root index payload for claims/json/index.json.
type IndexReport struct {
	Counts               StatusCounts     `json:"counts"`
	Diagrams             []DiagramSummary `json:"diagrams,omitzero"`
	DiagramsJSON         string           `json:"diagrams_json,omitzero"`
	Markdown             bool             `json:"markdown"`
	Modules              []ModuleSummary  `json:"modules"`
	OpenItems            []OpenItem       `json:"open_items"`
	RequirementsMarkdown string           `json:"requirements_markdown,omitzero"`
	SchemaVersion        int              `json:"schema_version"`
	Tags                 []TagSummary     `json:"tags"`
}

// WireEvent is the single-line sanitized payload emitted via testing.TB.Attr.
type WireEvent struct {
	BaseDeclaredStatus DeclaredStatus  `json:"base_declared_status"`
	CaseID             string          `json:"case_id,omitzero"`
	ClaimID            string          `json:"claim_id"`
	DeclaredStatus     DeclaredStatus  `json:"declared_status"`
	IDExplicit         bool            `json:"id_explicit"`
	IsParameterized    bool            `json:"is_parameterized"`
	ModuleDescription  string          `json:"module_description"`
	ModuleSlug         string          `json:"module_slug"`
	ModuleTitle        string          `json:"module_title"`
	Params             map[string]any  `json:"params"` //allow:dynamic-map arbitrary claim Params schema field
	Qualname           string          `json:"qualname"`
	Reason             *string         `json:"reason"`
	Records            []RecordEntry   `json:"records"`
	Requires           []string        `json:"requires,omitzero"`
	Section            *string         `json:"section"`
	SectionDescription string          `json:"section_description,omitzero"`
	Semantics          *EventSemantics `json:"semantics,omitzero"`
	Source             *SourceLocation `json:"source"`
	Status             ClaimStatus     `json:"status"`
	Steps              []StepRecord    `json:"steps"`
	Summary            string          `json:"summary"`
	Tags               []string        `json:"tags"`
	Title              string          `json:"title"`
}

// BuildOptions configures report aggregation.
type BuildOptions struct {
	AllowPartialRequires bool
	IncludeSourceLines   bool
	Markdown             bool
	RepoRoot             string
}
