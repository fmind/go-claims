package model

import (
	"errors"
	"fmt"
	"slices"

	"github.com/fmind/go-claims/internal/sanitize"
)

func sanitizeWireErrToken(raw string, scrubber *sanitize.PathScrubber) string {
	return sanitize.SanitizeSingleLine(raw, scrubber, sanitize.MaxStringLen, nil)
}

func validateDeclaredStatus(s DeclaredStatus, scrubber *sanitize.PathScrubber) error {
	switch s {
	case "", DeclaredImplemented, DeclaredTodo, DeclaredSkipped:
		return nil
	default:
		return fmt.Errorf("invalid declared status %q", sanitizeWireErrToken(string(s), scrubber))
	}
}

func validateClaimStatus(s ClaimStatus, scrubber *sanitize.PathScrubber) (ClaimStatus, error) {
	switch s {
	case "", StatusImplemented:
		return StatusImplemented, nil
	case StatusSkipped, StatusTodo, StatusBroken:
		return s, nil
	default:
		return "", fmt.Errorf("invalid claim status %q", sanitizeWireErrToken(string(s), scrubber))
	}
}

func validateSourceLocation(src SourceLocation, scrubber *sanitize.PathScrubber) (SourceLocation, error) {
	if src.Line < 0 {
		return SourceLocation{}, fmt.Errorf("invalid negative source line %d", src.Line)
	}
	clean, err := sanitize.CleanRepoRelativePath(src.Path)
	if err != nil {
		return SourceLocation{}, errors.New(sanitizeWireErrToken(err.Error(), scrubber))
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

// ValidateAndSanitizeWireEvent validates identifiers/paths and strips unsafe content from decoded WireEvents.
func ValidateAndSanitizeWireEvent(ev WireEvent, scrubber *sanitize.PathScrubber) (WireEvent, error) {
	if !sanitize.ValidSlugRe.MatchString(ev.ModuleSlug) || sanitize.IsReservedSlug(ev.ModuleSlug) {
		return WireEvent{}, fmt.Errorf("invalid or reserved module slug %q", sanitizeWireErrToken(ev.ModuleSlug, scrubber))
	}
	if !sanitize.ValidIDRe.MatchString(ev.ClaimID) {
		return WireEvent{}, fmt.Errorf("invalid claim ID %q", sanitizeWireErrToken(ev.ClaimID, scrubber))
	}
	qualname := sanitize.SanitizeSingleLine(ev.Qualname, scrubber, sanitize.MaxStringLen, nil)
	if qualname == "" {
		return WireEvent{}, errors.New("claim qualname is required")
	}
	if err := validateDeclaredStatus(ev.DeclaredStatus, scrubber); err != nil {
		return WireEvent{}, err
	}
	if err := validateDeclaredStatus(ev.BaseDeclaredStatus, scrubber); err != nil {
		return WireEvent{}, err
	}
	status, err := validateClaimStatus(ev.Status, scrubber)
	if err != nil {
		return WireEvent{}, err
	}
	var src *SourceLocation
	if ev.Source != nil {
		validated, err := validateSourceLocation(*ev.Source, scrubber)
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
	requires, err := sanitize.SanitizeRequires(ev.Requires)
	if err != nil {
		return WireEvent{}, errors.New(sanitizeWireErrToken(err.Error(), scrubber))
	}
	if slices.Contains(requires, ev.ClaimID) {
		return WireEvent{}, fmt.Errorf("claim %q cannot require itself", ev.ClaimID)
	}
	params := sanitize.ScrubJSONMap(ev.Params, nil, scrubber, sanitize.MaxStringLen)
	sem, err := SanitizeEventSemantics(ev.Semantics, ev.ModuleSlug, scrubber, nil)
	if err != nil {
		return WireEvent{}, err
	}

	return WireEvent{
		BaseDeclaredStatus: ev.BaseDeclaredStatus,
		CaseID:             sanitize.SanitizeSingleLine(ev.CaseID, scrubber, sanitize.MaxStringLen, nil),
		ClaimID:            ev.ClaimID,
		DeclaredStatus:     ev.DeclaredStatus,
		IDExplicit:         ev.IDExplicit,
		IsParameterized:    ev.IsParameterized,
		ModuleDescription:  sanitize.SanitizeDocstring(ev.ModuleDescription, scrubber),
		ModuleSlug:         ev.ModuleSlug,
		ModuleTitle:        modTitle,
		Params:             params,
		Qualname:           qualname,
		Reason:             reasonPtr,
		Records:            resanitizeReportRecords(ev.Records, scrubber),
		Requires:           requires,
		Section:            secPtr,
		SectionDescription: sanitize.SanitizeDocstring(ev.SectionDescription, scrubber),
		Semantics:          sem,
		Source:             src,
		Status:             status,
		Steps:              sanitizeSteps(ev.Steps, scrubber, 0, &stepBudget{}),
		Summary:            sanitize.SanitizeDocstring(ev.Summary, scrubber),
		Tags:               tags,
		Title:              title,
	}, nil
}
