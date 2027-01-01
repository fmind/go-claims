package claims

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/sanitize"
)

// BoundaryKind classifies a system I/O boundary for C4 System Context diagrams.
type BoundaryKind string

const (
	// Inbound marks an external actor calling into the system (CLI, HTTP, MCP, jobs).
	Inbound BoundaryKind = model.BoundaryKindInbound
	// Outbound marks the system calling an external service or subprocess.
	Outbound BoundaryKind = model.BoundaryKindOutbound
	// Store marks the system reading or writing a persistent data store.
	Store BoundaryKind = model.BoundaryKindStore
)

// System groups related inbound, outbound, and store boundaries under a shared C4
// System Context name and diagram group slug. Declare once at package scope and derive
// reusable [Boundary] descriptors with [System.Inbound], [System.Outbound], and [System.Store].
type System struct {
	Group string
	Name  string
}

// Inbound returns a reusable [Inbound] boundary descriptor belonging to s.
func (s System) Inbound(name, peer, transport string) Boundary {
	return Boundary{
		Group:     s.Group,
		System:    s.Name,
		Name:      name,
		Kind:      Inbound,
		Peer:      peer,
		Transport: transport,
	}
}

// Outbound returns a reusable [Outbound] boundary descriptor belonging to s.
func (s System) Outbound(name, peer, transport string) Boundary {
	return Boundary{
		Group:     s.Group,
		System:    s.Name,
		Name:      name,
		Kind:      Outbound,
		Peer:      peer,
		Transport: transport,
	}
}

// Store returns a reusable [Store] boundary descriptor belonging to s.
func (s System) Store(name, peer, transport string) Boundary {
	return Boundary{
		Group:     s.Group,
		System:    s.Name,
		Name:      name,
		Kind:      Store,
		Peer:      peer,
		Transport: transport,
	}
}

// Boundary is a reusable C4 System Context boundary descriptor.
// Declare once at package scope (directly or via [System]) and verify across one or more claims
// using [Boundary.Verify] or [Boundary.Discover].
type Boundary struct {
	Group     string
	System    string
	Name      string
	Kind      BoundaryKind
	Peer      string
	Transport string
}

// Verify proves b by executing one or more [Rule] checks and recording a grounded boundary fact.
// At least one rule is required so empty declarative boundaries fail closed.
func (b Boundary) Verify(c *C, rules ...Rule) {
	if c == nil {
		panic("claims.Boundary.Verify: *claims.C must not be nil")
	}
	c.Helper()
	b.run(c, "claims.Boundary.Verify", nil, rules)
}

// Discover enumerates live boundary capabilities via discover, proves b by executing one or more
// [Rule] checks, and records a grounded boundary fact. Both discover and at least one rule are required.
func (b Boundary) Discover(c *C, discover func() ([]string, error), rules ...Rule) {
	if c == nil {
		panic("claims.Boundary.Discover: *claims.C must not be nil")
	}
	c.Helper()
	if discover == nil {
		c.fatalMisuse("claims.Boundary.Discover: discover callback is required")
		return
	}
	b.run(c, "claims.Boundary.Discover", discover, rules)
}

func (b Boundary) run(c *C, caller string, discover func() ([]string, error), rules []Rule) {
	c.Helper()
	if !c.isCase && c.hasCases.Load() {
		c.col.harvestText(b.System)
		c.col.harvestText(b.Name)
		c.col.harvestText(b.Peer)
		c.col.harvestText(b.Transport)
		c.Error(caller + ": called on parent *claims.C after c.Case; use the sub-case *claims.C handle instead")
		return
	}
	c.col.harvestText(b.System)
	c.col.harvestText(b.Name)
	c.col.harvestText(b.Peer)
	c.col.harvestText(b.Transport)

	cleanGroup, err := sanitize.SanitizeDiagramGroup(b.Group, c.meta.moduleSlug)
	if err != nil {
		c.fatalMisuse(fmt.Sprintf("%s: %v", caller, err))
		return
	}
	if b.Kind != Inbound && b.Kind != Outbound && b.Kind != Store {
		c.fatalMisuse(fmt.Sprintf("%s: invalid Kind %q; expected claims.Inbound, claims.Outbound, or claims.Store", caller, b.Kind))
		return
	}
	name := strings.TrimSpace(b.Name)
	peer := strings.TrimSpace(b.Peer)
	if name == "" || peer == "" {
		c.fatalMisuse(caller + ": Name and Peer are required")
		return
	}
	if len(rules) == 0 {
		c.fatalMisuse(fmt.Sprintf("%s(%q): at least one Rule is required (empty boundaries are forbidden)", caller, name))
		return
	}

	var capabilities []string
	var verifiedRules []model.VerifiedRule
	allOK := false
	c.Step("boundary: "+name, func() {
		if discover != nil {
			var discoverOK bool
			c.Step("discover: "+name, func() {
				rawCaps, derr := discover()
				if derr != nil {
					c.col.harvestEntry("", derr)
					c.Fatalf("%s(%q): discover failed: %v", caller, name, derr)
					return
				}
				if len(rawCaps) == 0 {
					c.Fatalf("%s(%q): discover returned zero capabilities", caller, name)
					return
				}
				capSet := make(map[string]struct{}, len(rawCaps))
				for _, item := range rawCaps {
					c.col.harvestText(item)
					clean := strings.TrimSpace(item)
					if clean != "" {
						capSet[clean] = struct{}{}
					}
				}
				if len(capSet) == 0 {
					c.Fatalf("%s(%q): discover returned only blank capabilities", caller, name)
					return
				}
				if len(capSet) > sanitize.MaxBoundaryCapabilities {
					c.Fatalf("%s(%q): discover returned %d capabilities, exceeding limit %d", caller, name, len(capSet), sanitize.MaxBoundaryCapabilities)
					return
				}
				capabilities = slices.Sorted(maps.Keys(capSet))
				discoverOK = true
			})
			if !discoverOK {
				return
			}
		}

		var rulesOK bool
		verifiedRules, rulesOK = runVerifiedRules(c, caller, rules)
		if !rulesOK || len(verifiedRules) == 0 {
			return
		}
		allOK = true
	})
	if !allOK {
		return
	}

	if !c.col.addBoundary(model.WireBoundary{
		Boundary: model.BoundaryFact{
			Capabilities: capabilities,
			Kind:         string(b.Kind),
			Name:         name,
			Peer:         peer,
			Rules:        verifiedRules,
			Transport:    strings.TrimSpace(b.Transport),
		},
		Group:  cleanGroup,
		System: strings.TrimSpace(b.System),
	}) {
		c.fatalMisuse(fmt.Sprintf("%s: exceeded limit of %d boundaries per claim", caller, sanitize.MaxBoundariesPerCase))
	}
}
