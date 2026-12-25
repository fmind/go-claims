package model

import (
	"errors"
	"fmt"

	"github.com/fmind/go-claims/internal/sanitize"
)

func validateDeclaredStatus(s DeclaredStatus) error {
	switch s {
	case "", DeclaredImplemented, DeclaredTodo, DeclaredSkipped:
		return nil
	default:
		return fmt.Errorf("invalid declared status %q", s)
	}
}

func validateClaimStatus(s ClaimStatus) (ClaimStatus, error) {
	switch s {
	case "", StatusImplemented:
		return StatusImplemented, nil
	case StatusSkipped, StatusTodo, StatusBroken:
		return s, nil
	default:
		return "", fmt.Errorf("invalid claim status %q", s)
	}
}

func validateSourceLocation(src SourceLocation) (SourceLocation, error) {
	if src.Line < 0 {
		return SourceLocation{}, fmt.Errorf("invalid negative source line %d", src.Line)
	}
	clean, err := sanitize.CleanRepoRelativePath(src.Path)
	if err != nil {
		return SourceLocation{}, err
	}
	return SourceLocation{Path: clean, Line: src.Line}, nil
}

type stepBudget struct {
	count     int
	truncated bool
}

func sanitizeSteps(steps []StepRecord, scrubber *sanitize.PathScrubber, depth int, budget *stepBudget) []StepRecord {
	if len(steps) == 0 || depth >= sanitize.MaxStepDepth {
		return []StepRecord{}
	}
	out := make([]StepRecord, 0, min(len(steps), sanitize.MaxStepsPerCase+1))
	for _, st := range steps {
		if budget.count >= sanitize.MaxStepsPerCase {
			budget.truncated = true
			break
		}
		status := st.Status
		switch status {
		case StepFailed, StepSkipped:
		default:
			status = StepPassed
		}
		title := sanitize.SanitizeSingleLine(st.Title, scrubber, sanitize.MaxStringLen, nil)
		if title == "" && len(st.Children) == 0 {
			continue
		}
		budget.count++
		children := sanitizeSteps(st.Children, scrubber, depth+1, budget)
		if title == "" && len(children) == 0 {
			budget.count--
			continue
		}
		if title == "" {
			title = "(unnamed step)"
		}
		if len(children) == 0 {
			children = nil
		}
		out = append(out, StepRecord{Children: children, Status: status, Title: title})
	}
	if depth == 0 && budget.truncated {
		out = append(out, StepRecord{Status: StepPassed, Title: sanitize.TruncationMarker})
	}
	return out
}

func sanitizeRecords(records []RecordEntry, scrubber *sanitize.PathScrubber) []RecordEntry {
	out := make([]RecordEntry, 0, min(len(records), sanitize.MaxRecordsPerCase+1))
	for _, r := range records {
		if len(out) >= sanitize.MaxRecordsPerCase {
			out = append(out, RecordEntry{Text: sanitize.TruncationMarker})
			break
		}
		if r.Key != "" {
			ck := sanitize.SanitizeSingleLine(r.Key, scrubber, sanitize.MaxKeyLen, nil)
			if ck == "" {
				continue
			}
			val := sanitize.ScrubJSONValue(r.Value, nil, scrubber, sanitize.MaxStringLen)
			out = append(out, RecordEntry{Key: ck, Value: val})
			continue
		}
		if clean := sanitize.SanitizeSingleLine(r.Text, scrubber, sanitize.MaxStringLen, nil); clean != "" {
			out = append(out, RecordEntry{Text: clean})
		}
	}
	return out
}

// ValidateAndSanitizeWireEvent validates identifiers/paths and strips unsafe content from decoded WireEvents.
func ValidateAndSanitizeWireEvent(ev WireEvent, scrubber *sanitize.PathScrubber) (WireEvent, error) {
	if !sanitize.ValidSlugRe.MatchString(ev.ModuleSlug) || sanitize.IsReservedSlug(ev.ModuleSlug) {
		return WireEvent{}, fmt.Errorf("invalid or reserved module slug %q", ev.ModuleSlug)
	}
	if !sanitize.ValidIDRe.MatchString(ev.ClaimID) {
		return WireEvent{}, fmt.Errorf("invalid claim ID %q", ev.ClaimID)
	}
	qualname := sanitize.SanitizeSingleLine(ev.Qualname, scrubber, sanitize.MaxStringLen, nil)
	if qualname == "" {
		return WireEvent{}, errors.New("claim qualname is required")
	}
	if err := validateDeclaredStatus(ev.DeclaredStatus); err != nil {
		return WireEvent{}, err
	}
	if err := validateDeclaredStatus(ev.BaseDeclaredStatus); err != nil {
		return WireEvent{}, err
	}
	status, err := validateClaimStatus(ev.Status)
	if err != nil {
		return WireEvent{}, err
	}
	var src *SourceLocation
	if ev.Source != nil {
		validated, err := validateSourceLocation(*ev.Source)
		if err != nil {
			return WireEvent{}, err
		}
		src = &validated
	}

	modTitle := sanitize.SanitizeHeadingText(ev.ModuleTitle, scrubber, sanitize.MaxStringLen)
	if modTitle == "" {
		return WireEvent{}, fmt.Errorf("module title is required for slug %q", ev.ModuleSlug)
	}
	title := sanitize.SanitizeHeadingText(ev.Title, scrubber, sanitize.MaxStringLen)
	if title == "" {
		return WireEvent{}, fmt.Errorf("claim title is required for %q", ev.ClaimID)
	}

	var secPtr *string
	if ev.Section != nil {
		if s := sanitize.SanitizeHeadingText(*ev.Section, scrubber, sanitize.MaxStringLen); s != "" {
			secPtr = &s
		}
	}

	var reasonPtr *string
	if ev.Reason != nil {
		if r := sanitize.SanitizeSingleLine(*ev.Reason, scrubber, sanitize.MaxStringLen, nil); r != "" {
			reasonPtr = &r
		}
	}

	tags := sanitize.SanitizeTags(ev.Tags, scrubber, 64, nil)
	params := sanitize.ScrubJSONMap(ev.Params, nil, scrubber, sanitize.MaxStringLen)

	return WireEvent{
		BaseDeclaredStatus: ev.BaseDeclaredStatus,
		CaseName:           sanitize.SanitizeSingleLine(ev.CaseName, scrubber, sanitize.MaxStringLen, nil),
		ClaimID:            ev.ClaimID,
		DeclaredStatus:     ev.DeclaredStatus,
		IDExplicit:         ev.IDExplicit,
		IsParametrized:     ev.IsParametrized,
		ModuleDescription:  sanitize.SanitizeDocstring(ev.ModuleDescription, scrubber),
		ModuleSlug:         ev.ModuleSlug,
		ModuleTitle:        modTitle,
		Params:             params,
		Qualname:           qualname,
		Reason:             reasonPtr,
		Records:            sanitizeRecords(ev.Records, scrubber),
		Section:            secPtr,
		SectionDescription: sanitize.SanitizeDocstring(ev.SectionDescription, scrubber),
		Source:             src,
		Status:             status,
		Steps:              sanitizeSteps(ev.Steps, scrubber, 0, &stepBudget{}),
		Summary:            sanitize.SanitizeDocstring(ev.Summary, scrubber),
		Tags:               tags,
		Title:              title,
	}, nil
}
