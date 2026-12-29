package report_test

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/fmind/go-claims/report"
)

func TestSchemaReturnsDefensiveCopy(t *testing.T) {
	t.Parallel()

	first := report.Schema()
	if len(first) == 0 {
		t.Fatal("Schema() returned empty slice")
	}
	var doc map[string]any
	if err := json.Unmarshal(first, &doc); err != nil {
		t.Fatalf("Schema() is not valid JSON: %v", err)
	}
	if doc["$schema"] != "https://json-schema.org/draft/2020-12/schema" {
		t.Errorf("unexpected $schema: %v", doc["$schema"])
	}

	first[0] = 'X'
	second := report.Schema()
	if second[0] != '{' {
		t.Error("mutating Schema() return slice mutated embedded schema")
	}
	if report.SchemaVersion != 2 {
		t.Errorf("SchemaVersion = %d, want 2", report.SchemaVersion)
	}
	if strings.TrimSpace(report.Version()) == "" || strings.HasPrefix(report.Version(), "v") {
		t.Errorf("Version() = %q, want non-empty string without leading v", report.Version())
	}
}

func TestCommittedReportsValidateAgainstSchemaV2(t *testing.T) {
	t.Parallel()

	var schema map[string]any
	if err := json.Unmarshal(report.Schema(), &schema); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}
	defs, _ := schema["$defs"].(map[string]any)
	claimsJSONDir := filepath.Join(repoRootDir(t), "claims", "json")
	entries, err := os.ReadDir(claimsJSONDir)
	if err != nil {
		t.Fatalf("read claims/json: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("claims/json is empty")
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(claimsJSONDir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var doc any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: invalid JSON: %v", entry.Name(), err)
		}
		if err := validateSchemaNode(doc, schema, defs); err != nil {
			t.Fatalf("%s failed schema validation: %v", entry.Name(), err)
		}
	}

	// Also validate a synthetic suite exercising sections, open items, parameterized cases, omitted cases, and source lines.
	repo := writeTempModule(t, map[string]string{
		"claim_edge_test.go": `package demo_test

import (
	"fmt"
	"testing"
	"github.com/fmind/go-claims"
)

var (
	modEdge   = claims.Module{Title: "Edge", Description: "Edge schema coverage."}
	secMatrix = modEdge.Section("Matrix", "Many cases and open item.")
)

func TestEdgeSuite(t *testing.T) {
	secMatrix.Test(t, claims.Spec{
		ID:    "EDGE-1",
		Title: "Parameterized edge cases",
		Tags:  []string{"edge", "schema"},
	}, func(c *claims.C) {
		for i := range 102 {
			st := claims.Implemented
			reason := ""
			if i == 0 {
				st = claims.Todo
				reason = "first case pending"
			}
			c.Case(claims.Case{
				Name:   fmt.Sprintf("case-%03d", i),
				Params: claims.Params{"n": i},
				Status: st,
				Reason: reason,
			}, func(sub *claims.C) {
				if i == 0 {
					sub.Fatal("pending")
				}
				sub.Note("ok")
				sub.Record("even", i%2 == 0)
			})
		}
	})
}
`,
	})
	if _, err := report.Generate(t.Context(), report.Options{
		Root:        repo,
		Draft:       true,
		SourceLines: true,
	}); err != nil {
		t.Fatalf("edge Generate() failed: %v", err)
	}
	for _, name := range []string{"index.json", "edge.json"} {
		raw, err := os.ReadFile(filepath.Join(repo, "claims", "json", name))
		if err != nil {
			t.Fatal(err)
		}
		var doc any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("edge %s invalid JSON: %v", name, err)
		}
		if err := validateSchemaNode(doc, schema, defs); err != nil {
			t.Fatalf("edge %s failed schema validation: %v", name, err)
		}
		if name == "edge.json" && !strings.Contains(string(raw), `"case_id": "case-000"`) {
			t.Fatalf("edge.json missing preserved case_id:\n%s", raw)
		}
		if name == "index.json" && strings.Contains(string(raw), `"anchor"`) {
			t.Fatalf("index.json should not emit anchor in Schema v2:\n%s", raw)
		}
	}
	readmeRaw, err := os.ReadFile(filepath.Join(repo, "claims", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(readmeRaw), "[EDGE-1: Parameterized edge cases](edge.md#edge-1-parameterized-edge-cases)") {
		t.Fatalf("claims/README.md missing wired open-item heading anchor:\n%s", readmeRaw)
	}
}

func validateSchemaNode(val any, node, defs map[string]any) error {
	if ref, ok := node["$ref"].(string); ok {
		name := strings.TrimPrefix(ref, "#/$defs/")
		target, ok := defs[name].(map[string]any)
		if !ok {
			return errors.New("missing ref " + ref)
		}
		return validateSchemaNode(val, target, defs)
	}
	if oneOf, ok := node["oneOf"].([]any); ok {
		return validateSchemaOneOf(val, oneOf, defs)
	}
	if cval, ok := node["const"]; ok && val != cval {
		return errors.New("const mismatch")
	}
	if enum, ok := node["enum"].([]any); ok && !slices.Contains(enum, val) {
		return errors.New("value not in enum")
	}
	if rawType, ok := node["type"]; ok && !matchesSchemaType(val, rawType) {
		return errors.New("type mismatch")
	}
	switch v := val.(type) {
	case string:
		return validateSchemaString(v, node)
	case float64:
		if minVal, ok := node["minimum"].(float64); ok && v < minVal {
			return errors.New("number below minimum")
		}
	case []any:
		return validateSchemaArray(v, node, defs)
	case map[string]any:
		return validateSchemaObject(v, node, defs)
	}
	return nil
}

func validateSchemaOneOf(val any, oneOf []any, defs map[string]any) error {
	matches := 0
	for _, sub := range oneOf {
		sm, _ := sub.(map[string]any)
		if validateSchemaNode(val, sm, defs) == nil {
			matches++
		}
	}
	if matches != 1 {
		return errors.New("value did not match exactly one oneOf branch")
	}
	return nil
}

func validateSchemaString(v string, node map[string]any) error {
	if minLen, ok := node["minLength"].(float64); ok && len([]rune(v)) < int(minLen) {
		return errors.New("string shorter than minLength")
	}
	if pat, ok := node["pattern"].(string); ok {
		re, err := regexp.Compile(pat)
		if err != nil {
			return err
		}
		if !re.MatchString(v) {
			return errors.New("string does not match pattern " + pat + ": " + v)
		}
	}
	return nil
}

func validateSchemaArray(v []any, node, defs map[string]any) error {
	if minItems, ok := node["minItems"].(float64); ok && len(v) < int(minItems) {
		return errors.New("array shorter than minItems")
	}
	if uniq, ok := node["uniqueItems"].(bool); ok && uniq {
		seen := make(map[string]struct{}, len(v))
		for _, item := range v {
			b, err := json.Marshal(item)
			if err != nil {
				return errors.New("marshal array item: " + err.Error())
			}
			s := string(b)
			if _, dup := seen[s]; dup {
				return errors.New("array items not unique")
			}
			seen[s] = struct{}{}
		}
	}
	if itemsSchema, ok := node["items"].(map[string]any); ok {
		for _, item := range v {
			if err := validateSchemaNode(item, itemsSchema, defs); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateSchemaObject(v, node, defs map[string]any) error {
	if req, ok := node["required"].([]any); ok {
		for _, rk := range req {
			k, _ := rk.(string)
			if _, present := v[k]; !present {
				return errors.New("missing required property " + k)
			}
		}
	}
	props, _ := node["properties"].(map[string]any)
	addProps := node["additionalProperties"]
	for k, pv := range v {
		if pSchema, ok := props[k].(map[string]any); ok {
			if err := validateSchemaNode(pv, pSchema, defs); err != nil {
				return errors.New(k + ": " + err.Error())
			}
		} else if allow, ok := addProps.(bool); ok && !allow {
			return errors.New("unexpected additional property " + k)
		}
	}
	return nil
}

func matchesSchemaType(val, rawType any) bool {
	checkOne := func(t string) bool {
		switch t {
		case "object":
			_, ok := val.(map[string]any)
			return ok
		case "array":
			_, ok := val.([]any)
			return ok
		case "string":
			_, ok := val.(string)
			return ok
		case "boolean":
			_, ok := val.(bool)
			return ok
		case "null":
			return val == nil
		case "integer":
			f, ok := val.(float64)
			return ok && f == float64(int64(f))
		case "number":
			_, ok := val.(float64)
			return ok
		default:
			return false
		}
	}
	switch t := rawType.(type) {
	case string:
		return checkOne(t)
	case []any:
		for _, item := range t {
			if s, ok := item.(string); ok && checkOne(s) {
				return true
			}
		}
		return false
	default:
		return false
	}
}
