package claims

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/sanitize"
)

// EntityKey identifies an ER key badge earned through a verified [Reject] or [RejectErr] rule on [Entity].
// Foreign key badges (`FK`) are earned exclusively through [Rel] declarations carrying a verified rejection [Relationship.Rule].
type EntityKey string

const (
	// KeyPK marks a verified primary key attribute.
	KeyPK EntityKey = model.KeyPK
	// KeyUK marks a verified unique key attribute.
	KeyUK EntityKey = model.KeyUK
)

// EntityConstraint binds an execution-grounded [Rule] to one or more projected attributes of an [Entity]
// with an optional ER key badge ([KeyPK] or [KeyUK]).
type EntityConstraint struct {
	Fields []string
	Key    EntityKey
	Rule   Rule
}

// Constrain binds a positive or negative [Rule] to zero or more projected attributes of an [Entity].
// Omit fields to attach an entity-level behavioral invariant.
func Constrain(rule Rule, fields ...string) EntityConstraint {
	return EntityConstraint{
		Fields: slices.Clone(fields),
		Rule:   rule,
	}
}

// Key binds a [Reject] or [RejectErr] rule to one or more projected attributes of an [Entity]
// and earns key badge ([KeyPK] or [KeyUK]).
func Key(kind EntityKey, rule Rule, fields ...string) EntityConstraint {
	return EntityConstraint{
		Fields: slices.Clone(fields),
		Key:    kind,
		Rule:   rule,
	}
}

// Relationship declares a type-checked reference from one field of an [Entity] to another Go struct.
// Construct values with [Rel] so the target struct type is checked at compile time.
//
// Two forms are supported:
//   - Scalar reference / foreign key: set TargetField to verify compatible attribute types across structs;
//     provide a [Reject] or [RejectErr] Rule to verify referential integrity at runtime and earn the `FK` badge.
//   - Direct struct composition (for pure Go structs without a database): leave TargetField empty when Field
//     holds T, *T, []T, []*T, [N]T, or [N]*T directly; Many and Optional infer automatically from the Go type.
type Relationship struct {
	Field       string
	TargetName  string
	TargetField string
	Label       string
	Many        bool
	Optional    bool
	Rule        Rule
	target      reflect.Type
}

// Rel binds Go struct type T as the verified target of rel for [Entity.Relationships].
func Rel[T any](rel Relationship) Relationship {
	rel.target = reflect.TypeFor[T]()
	return rel
}

// Entity is a reusable grounded ER entity descriptor for Go struct T, covering both persisted
// domain models and core verified wire or contract structs.
// Declare once at package scope (or inline) and prove invariants across one or more claims via
// [Entity.Verify]. Fields (opt-in projected attribute names) and at least one executed constraint
// (passed to Verify or via [Relationship.Rule]) are required so unverified static struct dumps
// fail closed and unrelated struct edits do not trigger report drift.
type Entity[T any] struct {
	Group         string
	Name          string
	Description   string
	Fields        []string
	Relationships []Relationship
}

// WithRelationships returns a shallow copy of e with rels appended to Relationships, keeping
// package-level Entity descriptors immutable when individual claims verify scenario-specific
// relationship or foreign-key rules.
func (e Entity[T]) WithRelationships(rels ...Relationship) Entity[T] {
	if len(rels) == 0 {
		return e
	}
	merged := make([]Relationship, 0, len(e.Relationships)+len(rels))
	merged = append(merged, e.Relationships...)
	merged = append(merged, rels...)
	e.Relationships = merged
	return e
}

func resolveConstraintFields(caller string, rawFields []string, key EntityKey, allowFK bool, kind string, aliases map[string]structFieldInfo, projectedSet map[string]bool) ([]string, string) {
	if key != "" {
		validKey := key == KeyPK || key == KeyUK || (allowFK && key == EntityKey(model.KeyFK))
		if !validKey {
			if key == EntityKey(model.KeyFK) {
				return nil, caller + ": FK constraints must be declared via Entity.Relationships with claims.Rel[Target] and a Reject/RejectErr Rule"
			}
			return nil, fmt.Sprintf("%s: invalid EntityKey %q; expected KeyPK or KeyUK", caller, key)
		}
		if kind != model.RuleKindReject {
			return nil, fmt.Sprintf("%s: key %q requires a claims.Reject or claims.RejectErr rule", caller, key)
		}
		if len(rawFields) == 0 {
			return nil, fmt.Sprintf("%s: key %q requires at least one attribute name", caller, key)
		}
	}
	if len(rawFields) == 0 {
		return nil, ""
	}
	resolved := make([]string, 0, len(rawFields))
	seen := make(map[string]struct{}, len(rawFields))
	for _, rawField := range rawFields {
		clean := strings.TrimSpace(rawField)
		if clean == "" {
			return nil, caller + ": constraint attribute name must not be empty"
		}
		info, ok := aliases[clean]
		if !ok {
			return nil, fmt.Sprintf("%s: constraint attribute %q not found on struct", caller, clean)
		}
		if !projectedSet[info.displayName] {
			return nil, fmt.Sprintf("%s: constraint attribute %q must be listed in Entity.Fields", caller, clean)
		}
		if _, dup := seen[info.displayName]; !dup {
			seen[info.displayName] = struct{}{}
			resolved = append(resolved, info.displayName)
		}
	}
	slices.Sort(resolved)
	return resolved, ""
}

type taggedConstraint struct {
	con     EntityConstraint
	allowFK bool
}

// Verify reflects Go struct T, projects the explicitly opted-in [Entity.Fields], checks type-safe
// relationships, executes every [EntityConstraint] (passed in constraints or via Relationships.Rule),
// and emits a grounded ER entity. At least one executed constraint is required.
func (e Entity[T]) Verify(c *C, constraints ...EntityConstraint) {
	if c == nil {
		panic("claims.Entity.Verify: *claims.C must not be nil")
	}
	c.Helper()
	if !c.isCase && c.hasCases.Load() {
		c.col.harvestText(e.Description)
		c.Error("claims.Entity.Verify: called on parent *claims.C after c.Case; use the sub-case *claims.C handle instead")
		return
	}
	c.col.harvestText(e.Description)
	cleanGroup, err := sanitize.SanitizeDiagramGroup(e.Group, c.meta.moduleSlug)
	if err != nil {
		c.fatalMisuse(fmt.Sprintf("claims.Entity.Verify: %v", err))
		return
	}
	t, err := unwrapStructReflectType(reflect.TypeFor[T]())
	if err != nil {
		c.fatalMisuse(fmt.Sprintf("claims.Entity.Verify: %v", err))
		return
	}
	fact, allAliases, attrIndex, relConstraints, eerr := extractEntityFactFromType(t, e.Name, e.Description, e.Fields, e.Relationships)
	if eerr != nil {
		if eerr.misuse {
			c.fatalMisuse(fmt.Sprintf("claims.Entity.Verify: %v", eerr.err))
		} else {
			c.Fatalf("claims.Entity.Verify: %v", eerr.err)
		}
		return
	}
	projectedSet := make(map[string]bool, len(attrIndex))
	for name := range attrIndex {
		projectedSet[name] = true
	}

	allConstraints := make([]taggedConstraint, 0, len(constraints)+len(relConstraints))
	for _, con := range constraints {
		allConstraints = append(allConstraints, taggedConstraint{con: con, allowFK: false})
	}
	for _, con := range relConstraints {
		allConstraints = append(allConstraints, taggedConstraint{con: con, allowFK: true})
	}
	if len(allConstraints) == 0 {
		c.fatalMisuse(fmt.Sprintf("claims.Entity.Verify(%s): at least one constraint is required (unverified entity dumps are forbidden)", fact.Name))
		return
	}
	if len(allConstraints) > sanitize.MaxRulesPerItem {
		c.fatalMisuse(fmt.Sprintf("claims.Entity.Verify(%s): constraints count %d exceeds limit %d", fact.Name, len(allConstraints), sanitize.MaxRulesPerItem))
		return
	}

	var verified []model.EntityConstraintFact
	allOK := true
	c.Step("entity: "+fact.Name, func() {
		for _, tc := range allConstraints {
			con := tc.con
			for _, f := range con.Fields {
				c.col.harvestText(f)
			}
			if msg := validateRule("claims.Entity.Verify", con.Rule); msg != "" {
				c.fatalMisuse(msg)
				allOK = false
				return
			}
			resolvedFields, fieldErr := resolveConstraintFields("claims.Entity.Verify", con.Fields, con.Key, tc.allowFK, con.Rule.kind, allAliases, projectedSet)
			if fieldErr != "" {
				c.fatalMisuse(fieldErr)
				allOK = false
				return
			}
			vr, ok := runSingleRule(c, "claims.Entity.Verify", con.Rule)
			if !ok {
				allOK = false
				return
			}
			verified = append(verified, model.EntityConstraintFact{
				Fields: resolvedFields,
				Key:    string(con.Key),
				Kind:   vr.Kind,
				Label:  vr.Label,
			})
		}
	})
	if !allOK {
		return
	}

	// Stamp PK, UK, and FK badges onto attributes strictly after their Reject/RejectErr constraints passed.
	for _, vc := range verified {
		if vc.Key != model.KeyPK && vc.Key != model.KeyUK && vc.Key != model.KeyFK {
			continue
		}
		for _, aname := range vc.Fields {
			if idx, exists := attrIndex[aname]; exists {
				if !slices.Contains(fact.Attributes[idx].Keys, vc.Key) {
					fact.Attributes[idx].Keys = append(fact.Attributes[idx].Keys, vc.Key)
					slices.Sort(fact.Attributes[idx].Keys)
				}
			}
		}
	}
	fact.Constraints = verified
	if !c.col.addEntity(model.WireEntity{Entity: fact, Group: cleanGroup}) {
		c.fatalMisuse(fmt.Sprintf("claims.Entity.Verify: exceeded limit of %d entities per claim", sanitize.MaxEntitiesPerCase))
	}
}
