package model

import "sync"

const (
	MessageKindCall   = "call"
	MessageKindReturn = "return"

	RuleKindAccept = "accept"
	RuleKindReject = "reject"

	BoundaryKindInbound  = "inbound"
	BoundaryKindOutbound = "outbound"
	BoundaryKindStore    = "store"

	KeyPK = "PK"
	KeyUK = "UK"
	KeyFK = "FK"

	KindBoundaries   = "boundaries"
	KindEntities     = "entities"
	KindPackages     = "packages"
	KindRequirements = "requirements"
	KindSequences    = "sequences"
	KindStates       = "states"
)

// SemanticSink bridges internal sibling packages (such as packages/) to a *claims.C collector
// without exposing internal wire types on the public root package API or polluting context.Context.
type SemanticSink interface {
	AddPackages(pf WirePackages) bool
	FatalMisuse(msg string)
	IsParentAfterCase() bool
	ModuleSlug() string
	RepoRoot() string
}

var activeSinks sync.Map

// RegisterSemanticSink binds key (a *claims.C pointer) to sink and returns an idempotent unregister function.
func RegisterSemanticSink(key any, sink SemanticSink) func() {
	if key == nil || sink == nil {
		return func() {}
	}
	activeSinks.Store(key, sink)
	return func() {
		activeSinks.Delete(key)
	}
}

// LookupSemanticSink returns the active SemanticSink bound to key, or nil if none exists.
func LookupSemanticSink(key any) SemanticSink {
	if key == nil {
		return nil
	}
	v, ok := activeSinks.Load(key)
	if !ok {
		return nil
	}
	sink, _ := v.(SemanticSink)
	return sink
}

// Provenance traces a semantic diagram element back to the claim and source file that proved it.
type Provenance struct {
	ClaimID    string          `json:"claim_id"`
	ModuleSlug string          `json:"module_slug"`
	Source     *SourceLocation `json:"source,omitzero"`
}

// VerifiedRule captures a pure, execution-grounded accept or reject rule proved by a passing callback.
type VerifiedRule struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
}

// EntityConstraintFact captures an execution-grounded rule optionally bound to entity attributes and ER key badges.
type EntityConstraintFact struct {
	Fields []string `json:"fields,omitzero"`
	Key    string   `json:"key,omitzero"`
	Kind   string   `json:"kind"`
	Label  string   `json:"label"`
}

// BoundaryFact captures one runtime-verified inbound actor, outbound external service, or outbound data store.
type BoundaryFact struct {
	Capabilities []string       `json:"capabilities,omitzero"`
	Kind         string         `json:"kind"`
	Name         string         `json:"name"`
	Peer         string         `json:"peer"`
	Provenance   []Provenance   `json:"provenance,omitzero"`
	Rules        []VerifiedRule `json:"rules"`
	Transport    string         `json:"transport,omitzero"`
}

// EntityAttribute represents one exported scalar attribute extracted from a verified Go struct.
type EntityAttribute struct {
	Keys     []string `json:"keys,omitzero"`
	Name     string   `json:"name"`
	Nullable bool     `json:"nullable,omitzero"`
	Type     string   `json:"type"`
}

// EntityRelationship represents a structural struct/slice relation or type-checked foreign key between entities.
type EntityRelationship struct {
	ForeignKey  bool   `json:"foreign_key,omitzero"`
	From        string `json:"from"`
	FromField   string `json:"from_field,omitzero"`
	Label       string `json:"label"`
	Many        bool   `json:"many,omitzero"`
	Optional    bool   `json:"optional,omitzero"`
	TargetField string `json:"target_field,omitzero"`
	To          string `json:"to"`
	ToNamespace string `json:"to_namespace,omitzero"`
}

// EntityFact captures one verified domain entity, its attributes, relationships, constraints, and provenance.
type EntityFact struct {
	Attributes    []EntityAttribute      `json:"attributes"`
	Constraints   []EntityConstraintFact `json:"constraints"`
	Description   string                 `json:"description,omitzero"`
	Name          string                 `json:"name"`
	Namespace     string                 `json:"namespace,omitzero"`
	Provenance    []Provenance           `json:"provenance,omitzero"`
	Relationships []EntityRelationship   `json:"relationships,omitzero"`
}

// StateTransition captures one live-observed state transition, terminal exit, or rejected guard.
type StateTransition struct {
	From       string       `json:"from"`
	Provenance []Provenance `json:"provenance,omitzero"`
	Rejected   bool         `json:"rejected,omitzero"`
	Terminal   bool         `json:"terminal,omitzero"`
	To         string       `json:"to"`
	Trigger    string       `json:"trigger"`
}

// StateFact captures a named, namespace-qualified state diagram and its verified transitions.
type StateFact struct {
	Name            string            `json:"name"`
	Namespace       string            `json:"namespace,omitzero"`
	Provenance      []Provenance      `json:"provenance,omitzero"`
	Transitions     []StateTransition `json:"transitions"`
	UnreachedStates []string          `json:"unreached_states,omitzero"`
}

// SequenceMessage captures one runtime call or return message between two participants.
type SequenceMessage struct {
	From   string `json:"from"`
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	Status string `json:"status,omitzero"`
	To     string `json:"to"`
}

// SequenceFact captures one single-branch runtime sequence emitted during a passing claim.
type SequenceFact struct {
	Messages        []SequenceMessage `json:"messages"`
	OmittedMessages int               `json:"omitted_messages,omitzero"`
	Provenance      []Provenance      `json:"provenance,omitzero"`
	Title           string            `json:"title"`
}

// PackageInfo describes one verified Go package and its doc synopsis.
type PackageInfo struct {
	Description string `json:"description,omitzero"`
	Layer       int    `json:"layer"`
	LayerName   string `json:"layer_name,omitzero"`
	Path        string `json:"path"`
}

// PackageEdge describes one directed dependency edge between packages or to an external import.
type PackageEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// PackagesFact captures a verified acyclic Go package dependency graph, policies, external deps, and exclusions.
type PackagesFact struct {
	AllowedEdges    []PackageEdge `json:"allowed_edges,omitzero"`
	DirectEdges     []PackageEdge `json:"direct_edges"`
	ExternalDeps    []PackageEdge `json:"external_deps,omitzero"`
	IgnoredPackages []string      `json:"ignored_packages,omitzero"`
	LayerExceptions []PackageEdge `json:"layer_exceptions,omitzero"`
	NestedModules   []string      `json:"nested_modules,omitzero"`
	Packages        []PackageInfo `json:"packages"`
	Policies        []string      `json:"policies,omitzero"`
	Provenance      []Provenance  `json:"provenance,omitzero"`
	ReducedEdges    []PackageEdge `json:"reduced_edges"`
	SkippedDirs     []string      `json:"skipped_dirs,omitzero"`
	Title           string        `json:"title"`
}

// RequirementModule describes one module element grouping claims in a requirements diagram.
type RequirementModule struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
}

// RequirementNode describes one claim specification node and its verified dependencies.
type RequirementNode struct {
	ID         string          `json:"id"`
	ModuleSlug string          `json:"module_slug"`
	Requires   []string        `json:"requires,omitzero"`
	Source     *SourceLocation `json:"source,omitzero"`
	Status     ClaimStatus     `json:"status"`
	Title      string          `json:"title"`
}

// RequirementsFact captures all claims, their owning modules, and verified requirement dependencies.
type RequirementsFact struct {
	Modules      []RequirementModule `json:"modules"`
	Requirements []RequirementNode   `json:"requirements"`
	Title        string              `json:"title"`
}

// WireBoundary carries one boundary fact plus wire-only grouping and system name metadata.
type WireBoundary struct {
	Boundary BoundaryFact `json:"boundary"`
	Group    string       `json:"group,omitzero"`
	System   string       `json:"system,omitzero"`
}

// WireEntity carries one entity fact plus wire-only diagram group metadata.
type WireEntity struct {
	Entity EntityFact `json:"entity"`
	Group  string     `json:"group,omitzero"`
}

// WireState carries one state fact plus wire-only diagram group and declared state-space metadata.
type WireState struct {
	DeclaredStates []string  `json:"declared_states,omitzero"`
	Group          string    `json:"group,omitzero"`
	State          StateFact `json:"state"`
}

// WireSequence carries one sequence fact plus wire-only diagram group metadata.
type WireSequence struct {
	Group    string       `json:"group,omitzero"`
	Sequence SequenceFact `json:"sequence"`
}

// WirePackages carries one packages fact plus wire-only diagram group metadata.
type WirePackages struct {
	Group    string       `json:"group,omitzero"`
	Packages PackagesFact `json:"packages"`
}

// EventSemantics holds optional grounded semantic facts emitted by one claim event.
type EventSemantics struct {
	Boundaries []WireBoundary `json:"boundaries,omitzero"`
	Entities   []WireEntity   `json:"entities,omitzero"`
	Packages   []WirePackages `json:"packages,omitzero"`
	Sequences  []WireSequence `json:"sequences,omitzero"`
	States     []WireState    `json:"states,omitzero"`
}

// DiagramGroup aggregates all grounded semantic facts sharing one group slug.
type DiagramGroup struct {
	Boundaries   []BoundaryFact    `json:"boundaries,omitzero"`
	Entities     []EntityFact      `json:"entities,omitzero"`
	Kinds        []string          `json:"kinds"`
	Packages     []PackagesFact    `json:"packages,omitzero"`
	Requirements *RequirementsFact `json:"requirements,omitzero"`
	Sequences    []SequenceFact    `json:"sequences,omitzero"`
	Slug         string            `json:"slug"`
	States       []StateFact       `json:"states,omitzero"`
	System       string            `json:"system,omitzero"`
	Title        string            `json:"title"`
}

// DiagramsReport is the root payload for claims/json/diagrams.json.
type DiagramsReport struct {
	Groups        []DiagramGroup `json:"groups"`
	SchemaVersion int            `json:"schema_version"`
}

// DiagramSummary is a diagram group row stored in claims/json/index.json.
type DiagramSummary struct {
	Claims   int      `json:"claims"`
	Kinds    []string `json:"kinds"`
	Markdown string   `json:"markdown,omitzero"`
	Slug     string   `json:"slug"`
	Title    string   `json:"title"`
}
