package model

import (
	"errors"
	"fmt"
	"slices"

	"github.com/fmind/go-claims/internal/sanitize"
)

func isValidReportClaimStatus(s ClaimStatus) bool {
	switch s {
	case StatusImplemented, StatusTodo, StatusSkipped, StatusBroken:
		return true
	default:
		return false
	}
}

func isValidReportOpenItemStatus(s ClaimStatus) bool {
	switch s {
	case StatusBroken, StatusTodo, StatusSkipped:
		return true
	default:
		return false
	}
}

func isValidReportDeclaredStatus(s DeclaredStatus) bool {
	switch s {
	case DeclaredImplemented, DeclaredTodo, DeclaredSkipped:
		return true
	default:
		return false
	}
}

func isValidReportStepStatus(s StepStatus) bool {
	switch s {
	case StepPassed, StepFailed, StepSkipped:
		return true
	default:
		return false
	}
}

func validateStatusCounts(c StatusCounts, label string) error {
	if c.Total < 0 || c.Implemented < 0 || c.Todo < 0 || c.Skipped < 0 || c.Broken < 0 {
		return fmt.Errorf("%s has negative status counts", label)
	}
	return nil
}

func validateReportSteps(steps []StepRecord, depth int) error {
	if depth > sanitize.MaxStepDepth && len(steps) > 0 {
		return fmt.Errorf("step nesting depth exceeds %d", sanitize.MaxStepDepth)
	}
	for _, st := range steps {
		if !isValidReportStepStatus(st.Status) {
			return fmt.Errorf("invalid step status %q", st.Status)
		}
		if len(st.Children) > 0 {
			if err := validateReportSteps(st.Children, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func resanitizeReportRecords(records []RecordEntry, scrubber *sanitize.PathScrubber) []RecordEntry {
	out := make([]RecordEntry, 0, min(len(records), sanitize.MaxRecordsPerCase+1))
	for _, r := range records {
		if len(out) >= sanitize.MaxRecordsPerCase {
			out = append(out, RecordEntry{Text: sanitize.TruncationMarker})
			break
		}
		if r.Key != "" {
			unclippedKey := sanitize.StripHTMLComments(sanitize.StripUnsafeUnicode(r.Key, false))
			ck := sanitize.SanitizeSingleLine(unclippedKey, scrubber, sanitize.MaxKeyLen, nil)
			if ck == "" {
				continue
			}
			var val any
			if sanitize.ShouldMaskEntry(r.Key, r.Value, nil) || sanitize.ShouldMaskEntry(unclippedKey, r.Value, nil) || sanitize.ShouldMaskEntry(ck, r.Value, nil) {
				val = sanitize.RedactedPlaceholder
			} else {
				val = sanitize.ScrubJSONValue(r.Value, nil, scrubber, sanitize.MaxStringLen)
			}
			out = append(out, RecordEntry{Key: ck, Value: val})
			continue
		}
		if clean := sanitize.SanitizeSingleLine(sanitize.StripHTMLComments(r.Text), scrubber, sanitize.MaxStringLen, nil); clean != "" {
			out = append(out, RecordEntry{Text: clean})
		}
	}
	return out
}

// ValidateAndSanitizeIndexReport validates a decoded claims/json/index.json payload against schema
// invariants and re-sanitizes all strings canonically.
func ValidateAndSanitizeIndexReport(idx IndexReport) (IndexReport, error) {
	if idx.SchemaVersion != SchemaVersion {
		return IndexReport{}, fmt.Errorf("index.json has schema_version %d, want %d", idx.SchemaVersion, SchemaVersion)
	}
	if err := validateStatusCounts(idx.Counts, "json/index.json"); err != nil {
		return IndexReport{}, err
	}
	if idx.Modules == nil {
		return IndexReport{}, errors.New("missing modules list in json/index.json")
	}
	if idx.OpenItems == nil {
		return IndexReport{}, errors.New("missing open_items list in json/index.json")
	}
	if idx.Tags == nil {
		return IndexReport{}, errors.New("missing tags list in json/index.json")
	}

	seenSlugs := make(map[string]struct{}, len(idx.Modules))
	modules := make([]ModuleSummary, len(idx.Modules))
	for i, entry := range idx.Modules {
		if !sanitize.ValidSlugRe.MatchString(entry.Slug) || sanitize.IsReservedSlug(entry.Slug) {
			return IndexReport{}, fmt.Errorf("invalid or reserved module slug %q in json/index.json", entry.Slug)
		}
		if _, dup := seenSlugs[entry.Slug]; dup {
			return IndexReport{}, fmt.Errorf("duplicate module slug %q in json/index.json", entry.Slug)
		}
		seenSlugs[entry.Slug] = struct{}{}
		if err := validateStatusCounts(entry.Counts, "json/index.json module "+entry.Slug); err != nil {
			return IndexReport{}, err
		}

		expectedJSON := "json/" + entry.Slug + ".json"
		if entry.JSON != expectedJSON {
			return IndexReport{}, fmt.Errorf("tampered json entry %q in json/index.json", entry.JSON)
		}
		expectedMD := entry.Slug + ".md"
		if idx.Markdown {
			if entry.Markdown != expectedMD {
				return IndexReport{}, fmt.Errorf("tampered markdown entry %q in json/index.json", entry.Markdown)
			}
		} else if entry.Markdown != "" {
			return IndexReport{}, fmt.Errorf("tampered markdown entry %q in json/index.json", entry.Markdown)
		}

		entry.Title = sanitize.SanitizeHeadingText(entry.Title, nil, sanitize.MaxStringLen)
		if entry.Title == "" {
			return IndexReport{}, fmt.Errorf("missing module title for slug %q in json/index.json", entry.Slug)
		}
		entry.Summary = sanitize.SanitizeSingleLine(entry.Summary, nil, sanitize.MaxStringLen, nil)
		modules[i] = entry
	}

	if len(idx.Diagrams) == 0 {
		if idx.DiagramsJSON != "" {
			return IndexReport{}, fmt.Errorf("tampered diagrams_json entry %q in json/index.json", idx.DiagramsJSON)
		}
	} else if idx.DiagramsJSON != "json/diagrams.json" {
		return IndexReport{}, fmt.Errorf("tampered diagrams_json entry %q in json/index.json", idx.DiagramsJSON)
	}
	if idx.RequirementsMarkdown != "" {
		if !idx.Markdown || idx.RequirementsMarkdown != RequirementsMarkdownRel {
			return IndexReport{}, fmt.Errorf("tampered requirements_markdown entry %q in json/index.json", idx.RequirementsMarkdown)
		}
	}

	seenDiag := make(map[string]struct{}, len(idx.Diagrams))
	diagrams := make([]DiagramSummary, len(idx.Diagrams))
	for i, d := range idx.Diagrams {
		if len(d.Slug) > sanitize.MaxDiagramGroupLen || !sanitize.ValidSlugRe.MatchString(d.Slug) {
			return IndexReport{}, fmt.Errorf("invalid diagram slug %q in json/index.json", d.Slug)
		}
		if sanitize.IsReservedSlug(d.Slug) {
			return IndexReport{}, fmt.Errorf("reserved diagram slug %q in json/index.json", d.Slug)
		}
		if _, dup := seenDiag[d.Slug]; dup {
			return IndexReport{}, fmt.Errorf("duplicate diagram slug %q in json/index.json", d.Slug)
		}
		seenDiag[d.Slug] = struct{}{}
		if d.Claims < 0 {
			return IndexReport{}, fmt.Errorf("negative diagram claims count %d for %q in json/index.json", d.Claims, d.Slug)
		}
		if len(d.Kinds) == 0 {
			return IndexReport{}, fmt.Errorf("missing diagram kinds for %q in json/index.json", d.Slug)
		}

		expectedGroupMD := "diagrams/" + d.Slug + ".md"
		if idx.Markdown {
			if d.Markdown != expectedGroupMD {
				return IndexReport{}, fmt.Errorf("tampered diagram markdown entry %q in json/index.json", d.Markdown)
			}
		} else if d.Markdown != "" {
			return IndexReport{}, fmt.Errorf("tampered diagram markdown entry %q in json/index.json", d.Markdown)
		}
		seenKinds := make(map[string]struct{}, len(d.Kinds))
		for _, k := range d.Kinds {
			if !isValidDiagramKind(k) {
				return IndexReport{}, fmt.Errorf("invalid diagram kind %q in json/index.json", k)
			}
			if _, dup := seenKinds[k]; dup {
				return IndexReport{}, fmt.Errorf("duplicate diagram kind %q for %q in json/index.json", k, d.Slug)
			}
			seenKinds[k] = struct{}{}
		}
		d.Title = sanitize.SanitizeHeadingText(d.Title, nil, sanitize.MaxStringLen)
		if d.Title == "" {
			return IndexReport{}, fmt.Errorf("missing diagram title for %q in json/index.json", d.Slug)
		}
		diagrams[i] = d
	}

	openItems := make([]OpenItem, len(idx.OpenItems))
	for i, item := range idx.OpenItems {
		if !isValidReportOpenItemStatus(item.Status) {
			return IndexReport{}, fmt.Errorf("invalid open_item status %q in json/index.json", item.Status)
		}
		if !sanitize.ValidIDRe.MatchString(item.ID) {
			return IndexReport{}, fmt.Errorf("invalid open_item id %q in json/index.json", item.ID)
		}
		if !sanitize.ValidSlugRe.MatchString(item.ModuleSlug) || sanitize.IsReservedSlug(item.ModuleSlug) {
			return IndexReport{}, fmt.Errorf("invalid open_item module_slug %q in json/index.json", item.ModuleSlug)
		}
		item.ModuleTitle = sanitize.SanitizeHeadingText(item.ModuleTitle, nil, sanitize.MaxStringLen)
		item.Title = sanitize.SanitizeHeadingText(item.Title, nil, sanitize.MaxStringLen)
		if item.ModuleTitle == "" || item.Title == "" {
			return IndexReport{}, fmt.Errorf("missing open_item title for %q in json/index.json", item.ID)
		}
		if item.Reason != nil {
			r := sanitize.SanitizeSingleLine(*item.Reason, nil, sanitize.MaxStringLen, nil)
			item.Reason = &r
		}
		openItems[i] = item
	}

	tags := make([]TagSummary, len(idx.Tags))
	for i, tg := range idx.Tags {
		if err := validateStatusCounts(tg.Counts, "json/index.json tag "+tg.Tag); err != nil {
			return IndexReport{}, err
		}
		tg.Tag = sanitize.SanitizeSingleLine(tg.Tag, nil, 64, nil)
		if tg.Tag == "" {
			return IndexReport{}, errors.New("empty tag in json/index.json")
		}
		tags[i] = tg
	}

	idx.Modules = modules
	idx.Diagrams = diagrams
	idx.OpenItems = openItems
	idx.Tags = tags
	return idx, nil
}

// ValidateAndSanitizeModuleReport validates a decoded claims/json/<slug>.json payload against schema
// invariants and re-sanitizes all strings using the exact same rules as ValidateAndSanitizeWireEvent.
func ValidateAndSanitizeModuleReport(mod ModuleReport, expectedSlug string) (ModuleReport, error) {
	if mod.SchemaVersion != SchemaVersion {
		return ModuleReport{}, fmt.Errorf("json/%s.json has schema_version %d, want %d", expectedSlug, mod.SchemaVersion, SchemaVersion)
	}
	if mod.Slug != expectedSlug {
		return ModuleReport{}, fmt.Errorf("json/%s.json has slug %q, want %q", expectedSlug, mod.Slug, expectedSlug)
	}
	if !sanitize.ValidSlugRe.MatchString(mod.Slug) || sanitize.IsReservedSlug(mod.Slug) {
		return ModuleReport{}, fmt.Errorf("invalid or reserved module slug %q", mod.Slug)
	}
	if err := validateStatusCounts(mod.Counts, "json/"+expectedSlug+".json"); err != nil {
		return ModuleReport{}, err
	}
	mod.Title = sanitize.SanitizeHeadingText(mod.Title, nil, sanitize.MaxStringLen)
	if mod.Title == "" {
		return ModuleReport{}, fmt.Errorf("json/%s.json missing module title", expectedSlug)
	}
	mod.Description = sanitize.SanitizeDocstring(mod.Description, nil)

	claimsOut := make([]ClaimRecord, len(mod.Claims))
	seenIDs := make(map[string]struct{}, len(mod.Claims))
	for i, cl := range mod.Claims {
		if !sanitize.ValidIDRe.MatchString(cl.ID) {
			return ModuleReport{}, fmt.Errorf("json/%s.json has invalid claim id %q", expectedSlug, cl.ID)
		}
		if _, dup := seenIDs[cl.ID]; dup {
			return ModuleReport{}, fmt.Errorf("json/%s.json has duplicate claim id %q", expectedSlug, cl.ID)
		}
		seenIDs[cl.ID] = struct{}{}
		if !isValidReportClaimStatus(cl.Status) {
			return ModuleReport{}, fmt.Errorf("json/%s.json claim %q has invalid status %q", expectedSlug, cl.ID, cl.Status)
		}
		if !isValidReportDeclaredStatus(cl.DeclaredStatus) {
			return ModuleReport{}, fmt.Errorf("json/%s.json claim %q has invalid declared_status %q", expectedSlug, cl.ID, cl.DeclaredStatus)
		}
		if cl.OmittedCases < 0 {
			return ModuleReport{}, fmt.Errorf("json/%s.json claim %q has negative omitted_cases %d", expectedSlug, cl.ID, cl.OmittedCases)
		}
		cl.Title = sanitize.SanitizeHeadingText(cl.Title, nil, sanitize.MaxStringLen)
		if cl.Title == "" {
			return ModuleReport{}, fmt.Errorf("json/%s.json claim %q missing title", expectedSlug, cl.ID)
		}
		cl.Summary = sanitize.SanitizeDocstring(cl.Summary, nil)
		cl.SectionDescription = sanitize.SanitizeDocstring(cl.SectionDescription, nil)
		cl.Qualname = sanitize.SanitizeSingleLine(cl.Qualname, nil, sanitize.MaxStringLen, nil)
		if cl.Qualname == "" {
			return ModuleReport{}, fmt.Errorf("json/%s.json claim %q missing qualname", expectedSlug, cl.ID)
		}
		if cl.Section != nil {
			s := sanitize.SanitizeHeadingText(*cl.Section, nil, sanitize.MaxStringLen)
			if s == "" {
				cl.Section = nil
			} else {
				cl.Section = &s
			}
		}
		if cl.Source != nil {
			validated, err := validateSourceLocation(*cl.Source, nil)
			if err != nil {
				return ModuleReport{}, fmt.Errorf("json/%s.json claim %q: %w", expectedSlug, cl.ID, err)
			}
			cl.Source = &validated
		}
		cl.Tags = sanitize.SanitizeTags(cl.Tags, nil, 64, nil)
		reqs, err := sanitizeReportRequires(cl.Requires)
		if err != nil {
			return ModuleReport{}, fmt.Errorf("json/%s.json claim %q: %w", expectedSlug, cl.ID, err)
		}
		if slices.Contains(reqs, cl.ID) {
			return ModuleReport{}, fmt.Errorf("json/%s.json claim %q cannot require itself", expectedSlug, cl.ID)
		}
		cl.Requires = reqs
		if len(cl.Cases) == 0 {
			return ModuleReport{}, fmt.Errorf("json/%s.json claim %q requires at least one case", expectedSlug, cl.ID)
		}
		casesOut := make([]CaseRecord, len(cl.Cases))
		for j, cs := range cl.Cases {
			if !isValidReportClaimStatus(cs.Status) {
				return ModuleReport{}, fmt.Errorf("json/%s.json claim %q has invalid case status %q", expectedSlug, cl.ID, cs.Status)
			}
			if err := validateReportSteps(cs.Steps, 1); err != nil {
				return ModuleReport{}, fmt.Errorf("json/%s.json claim %q: %w", expectedSlug, cl.ID, err)
			}
			cs.CaseID = sanitize.SanitizeSingleLine(cs.CaseID, nil, sanitize.MaxStringLen, nil)
			if cs.Reason != nil {
				r := sanitize.SanitizeSingleLine(*cs.Reason, nil, sanitize.MaxStringLen, nil)
				if r == "" {
					cs.Reason = nil
				} else {
					cs.Reason = &r
				}
			}
			cs.Params = sanitize.ScrubJSONMap(cs.Params, nil, nil, sanitize.MaxStringLen)
			cs.Steps = sanitizeSteps(cs.Steps, nil, 0, &stepBudget{})
			cs.Records = resanitizeReportRecords(cs.Records, nil)
			casesOut[j] = cs
		}
		cl.Cases = casesOut
		claimsOut[i] = cl
	}
	mod.Claims = claimsOut
	return mod, nil
}
