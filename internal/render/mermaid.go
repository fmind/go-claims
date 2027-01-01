package render

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/sanitize"
)

type mermaidIDAllocator struct {
	assigned map[string]string
	used     map[string]struct{}
}

func newMermaidIDAllocator() *mermaidIDAllocator {
	return &mermaidIDAllocator{
		assigned: make(map[string]string),
		used:     make(map[string]struct{}),
	}
}

func (a *mermaidIDAllocator) id(key, preferred string) string {
	if existing, ok := a.assigned[key]; ok {
		return existing
	}
	base := preferred
	if base == "" {
		base = sanitize.MermaidID(key)
	}
	candidate := base
	for n := 2; ; n++ {
		if _, taken := a.used[candidate]; !taken {
			a.assigned[key] = candidate
			a.used[candidate] = struct{}{}
			return candidate
		}
		candidate = base + "_" + strconv.Itoa(n)
	}
}

func safeMermaidLabel(raw string, maxLen int, fallback string) string {
	label := sanitize.MermaidLabel(raw, nil, maxLen, nil)
	if label == "" {
		return fallback
	}
	return label
}

func safeMermaidEdgeLabel(raw string, maxLen int, fallback string) string {
	label := sanitize.MermaidEdgeLabel(raw, nil, maxLen, nil)
	if label == "" {
		return fallback
	}
	return label
}

func wrapMermaidFence(src string) []string {
	body := strings.TrimRight(src, "\n")
	if body == "" {
		return nil
	}
	bodyLines := strings.Split(body, "\n")
	lines := make([]string, 0, len(bodyLines)+3)
	lines = append(lines, "", "```mermaid")
	lines = append(lines, bodyLines...)
	lines = append(lines, "```")
	return lines
}

// ExtractMermaidBlocks extracts every raw Mermaid source block from ```mermaid fences in md.
func ExtractMermaidBlocks(md string) []string {
	var blocks []string
	var cur []string
	inMermaid := false
	for line := range strings.SplitSeq(md, "\n") {
		trimmed := strings.TrimSpace(line)
		if !inMermaid {
			if trimmed == "```mermaid" {
				inMermaid = true
				cur = cur[:0]
			}
			continue
		}
		if trimmed == "```" {
			blocks = append(blocks, strings.Join(cur, "\n")+"\n")
			inMermaid = false
			continue
		}
		cur = append(cur, line)
	}
	return blocks
}

func shortNamespaceSegment(ns string) string {
	if ns == "" {
		return ""
	}
	if _, after, ok := strings.CutLast(ns, "/"); ok && after != "" {
		return after
	}
	return ns
}

// renderSystemContextMermaid renders a C4 System Context flowchart from verified boundaries.
// Bidirectional peers (sharing the same Peer name across inbound and outbound boundaries) merge into
// a single node instead of splitting into duplicate boxes.
func renderSystemContextMermaid(title, systemName string, boundaries []model.BoundaryFact) string {
	if len(boundaries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("flowchart LR\n")
	fmt.Fprintf(&b, "  accTitle: %s\n", safeMermaidLabel(title, 100, "System Context"))
	b.WriteString("  accDescr: Runtime-verified inbound actors, external services, and data stores grounded in passing claims.\n")

	ids := newMermaidIDAllocator()
	sysID := ids.id("system", "system")
	sysLabel := safeMermaidLabel(systemName, 48, "System")
	fmt.Fprintf(&b, "  %s[\"%s\"]\n", sysID, sysLabel)

	// Classify each peer across all boundaries so bidirectional peers share one node.
	type peerRoles struct {
		inbound  bool
		outbound bool
		store    bool
	}
	roles := make(map[string]peerRoles)
	for _, bf := range boundaries {
		r := roles[bf.Peer]
		switch bf.Kind {
		case model.BoundaryKindInbound:
			r.inbound = true
		case model.BoundaryKindOutbound:
			r.outbound = true
		case model.BoundaryKindStore:
			r.store = true
		}
		roles[bf.Peer] = r
	}

	declaredPeers := make(map[string]bool)
	var externalOnlyIDs []string

	declarePeer := func(peer string) string {
		r := roles[peer]
		peerKey := "peer:" + peer
		if r.store && !r.inbound && !r.outbound {
			peerID := ids.id(peerKey, sanitize.MermaidID("store_"+peer))
			if !declaredPeers[peerID] {
				declaredPeers[peerID] = true
				fmt.Fprintf(&b, "  %s[(\"%s\")]\n", peerID, safeMermaidLabel(peer, 48, peerID))
			}
			return peerID
		}
		if r.inbound && !r.outbound && !r.store {
			peerID := ids.id(peerKey, sanitize.MermaidID("in_"+peer))
			if !declaredPeers[peerID] {
				declaredPeers[peerID] = true
				fmt.Fprintf(&b, "  %s([\"%s\"])\n", peerID, safeMermaidLabel(peer, 48, peerID))
			}
			return peerID
		}
		prefix := "ext_"
		if r.inbound {
			prefix = "peer_"
		}
		peerID := ids.id(peerKey, sanitize.MermaidID(prefix+peer))
		if !declaredPeers[peerID] {
			declaredPeers[peerID] = true
			if !r.inbound {
				externalOnlyIDs = append(externalOnlyIDs, peerID)
			}
			fmt.Fprintf(&b, "  %s[\"%s\"]\n", peerID, safeMermaidLabel(peer, 48, peerID))
		}
		return peerID
	}

	for _, bf := range boundaries {
		edgeText := bf.Name
		if bf.Transport != "" && !strings.EqualFold(bf.Name, bf.Transport) {
			edgeText += " (" + bf.Transport + ")"
		}
		edgeLabel := safeMermaidEdgeLabel(edgeText, 48, "boundary")
		peerID := declarePeer(bf.Peer)
		switch bf.Kind {
		case model.BoundaryKindInbound:
			fmt.Fprintf(&b, "  %s -->|\"%s\"| %s\n", peerID, edgeLabel, sysID)
		case model.BoundaryKindStore:
			fmt.Fprintf(&b, "  %s -->|\"%s\"| %s\n", sysID, edgeLabel, peerID)
		case model.BoundaryKindOutbound:
			fmt.Fprintf(&b, "  %s -.->|\"%s\"| %s\n", sysID, edgeLabel, peerID)
		}
	}
	for _, extID := range externalOnlyIDs {
		fmt.Fprintf(&b, "  style %s fill:none,stroke-dasharray:5 3\n", extID)
	}
	return b.String()
}

func pkgNodeLabel(pkg model.PackageInfo, showLayer bool) string {
	name := pkg.Path
	if name == "." {
		name = "root (.)"
	}
	if !showLayer {
		return name
	}
	return "L" + strconv.Itoa(pkg.Layer) + ": " + name
}

func pkgPreferredID(pkgPath string) string {
	if pkgPath == "." {
		return "root_pkg"
	}
	return sanitize.MermaidID(pkgPath)
}

func hasPackageLayers(pkgs []model.PackageInfo) bool {
	layerLevels := make(map[int]struct{}, len(pkgs))
	for _, pkg := range pkgs {
		if pkg.LayerName != "" {
			return true
		}
		layerLevels[pkg.Layer] = struct{}{}
	}
	return len(layerLevels) >= 2
}

func renderPackagesMermaid(pf model.PackagesFact) string {
	var b strings.Builder
	b.WriteString("flowchart TB\n")
	fmt.Fprintf(&b, "  accTitle: %s\n", safeMermaidLabel(pf.Title, 120, "Package Architecture"))
	b.WriteString("  accDescr: Transitive reduction of the verified acyclic Go package dependency graph.\n")

	sortedPkgs := slices.Clone(pf.Packages)
	slices.SortFunc(sortedPkgs, func(a, b model.PackageInfo) int {
		if c := cmp.Compare(b.Layer, a.Layer); c != 0 {
			return c
		}
		return cmp.Compare(a.Path, b.Path)
	})

	showLayer := hasPackageLayers(sortedPkgs)

	ids := newMermaidIDAllocator()
	for _, pkg := range sortedPkgs {
		nodeID := ids.id(pkg.Path, pkgPreferredID(pkg.Path))
		label := safeMermaidLabel(pkgNodeLabel(pkg, showLayer), 120, nodeID)
		fmt.Fprintf(&b, "  %s[\"%s\"]\n", nodeID, label)
	}
	for _, edge := range pf.ReducedEdges {
		fromID := ids.id(edge.From, pkgPreferredID(edge.From))
		toID := ids.id(edge.To, pkgPreferredID(edge.To))
		fmt.Fprintf(&b, "  %s --> %s\n", fromID, toID)
	}
	return b.String()
}

func renderRequirementsMermaid(rf model.RequirementsFact) string {
	if len(rf.Requirements) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("requirementDiagram\n")
	b.WriteString("  direction LR\n")
	fmt.Fprintf(&b, "  accTitle: %s\n", safeMermaidLabel(rf.Title, 100, "Claim Requirements"))
	b.WriteString("  accDescr: Claim specifications grouped by module and connected by verified requirement dependencies.\n")

	usedNames := make(map[string]struct{}, len(rf.Requirements)+len(rf.Modules))
	allocName := func(base string) string {
		candidate := base
		for n := 2; ; n++ {
			low := strings.ToLower(candidate)
			if _, taken := usedNames[low]; !taken {
				usedNames[low] = struct{}{}
				return candidate
			}
			candidate = base + " " + strconv.Itoa(n)
		}
	}

	claimNames := make(map[string]string, len(rf.Requirements))
	for _, req := range rf.Requirements {
		claimNames[req.ID] = allocName(safeMermaidLabel(req.ID, 64, "req"))
	}

	modNames := make(map[string]string, len(rf.Modules))
	for _, mod := range rf.Modules {
		base := safeMermaidLabel(mod.Title, 48, mod.Slug)
		if _, collides := usedNames[strings.ToLower(base)]; collides {
			base = safeMermaidLabel(mod.Title+" ("+mod.Slug+")", 48, mod.Slug)
		}
		modNames[mod.Slug] = allocName(base)
	}

	for _, mod := range rf.Modules {
		fmt.Fprintf(&b, "  element \"%s\" {\n", modNames[mod.Slug])
		b.WriteString("    type: \"module\"\n")
		fmt.Fprintf(&b, "    docref: \"../%s.md\"\n", mod.Slug)
		b.WriteString("  }\n")
	}

	var openNames []string
	for _, req := range rf.Requirements {
		name := claimNames[req.ID]
		idLabel := safeMermaidLabel(req.ID, 64, name)
		rawText := req.Title
		if req.Status != model.StatusImplemented {
			rawText = "[" + string(req.Status) + "] " + rawText
			openNames = append(openNames, name)
		}
		textLabel := safeMermaidLabel(rawText, 80, idLabel)
		fmt.Fprintf(&b, "  requirement \"%s\" {\n", name)
		fmt.Fprintf(&b, "    id: \"%s\"\n", idLabel)
		fmt.Fprintf(&b, "    text: \"%s\"\n", textLabel)
		if req.Status == model.StatusImplemented {
			b.WriteString("    verifymethod: test\n")
		}
		b.WriteString("  }\n")
	}

	for _, req := range rf.Requirements {
		if modName, ok := modNames[req.ModuleSlug]; ok {
			fmt.Fprintf(&b, "  \"%s\" - contains -> \"%s\"\n", modName, claimNames[req.ID])
		}
	}
	for _, edge := range model.RequirementEdges(rf) {
		fromName, okFrom := claimNames[edge[0]]
		toName, okTo := claimNames[edge[1]]
		if okFrom && okTo {
			fmt.Fprintf(&b, "  \"%s\" - derives -> \"%s\"\n", fromName, toName)
		}
	}
	for _, name := range openNames {
		fmt.Fprintf(&b, "  style \"%s\" fill:none,stroke-dasharray:5\n", name)
	}
	return b.String()
}

func isUniqueEntityField(e model.EntityFact, fieldName string) bool {
	if fieldName == "" {
		return false
	}
	seenKeyConstraint := false
	for _, c := range e.Constraints {
		if c.Key != model.KeyPK && c.Key != model.KeyUK {
			continue
		}
		if !slices.Contains(c.Fields, fieldName) {
			continue
		}
		seenKeyConstraint = true
		if len(c.Fields) == 1 {
			return true
		}
	}
	if seenKeyConstraint {
		return false
	}
	pkCount, ukCount := 0, 0
	var fieldHasPK, fieldHasUK bool
	for _, a := range e.Attributes {
		hasPK := slices.Contains(a.Keys, model.KeyPK)
		hasUK := slices.Contains(a.Keys, model.KeyUK)
		if hasPK {
			pkCount++
		}
		if hasUK {
			ukCount++
		}
		if a.Name == fieldName {
			fieldHasPK = hasPK
			fieldHasUK = hasUK
		}
	}
	return (fieldHasPK && pkCount == 1) || (fieldHasUK && ukCount == 1)
}

func erRelationConnector(e model.EntityFact, r model.EntityRelationship) string {
	isScalarRef := r.ForeignKey || r.TargetField != ""
	line := "--"
	if r.Optional || isScalarRef {
		line = ".."
	}
	left := "||"
	if isScalarRef {
		if !r.Many && isUniqueEntityField(e, r.FromField) {
			left = "|o"
		} else {
			left = "}o"
		}
	}
	switch {
	case r.Many:
		return left + line + "o{"
	case r.Optional:
		return left + line + "o|"
	default:
		return left + line + "||"
	}
}

func sanitizeERAttrName(raw string) string {
	var b strings.Builder
	b.Grow(len(raw) + 2)
	lastUnderscore := false
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastUnderscore = false
			continue
		}
		if b.Len() > 0 && !lastUnderscore {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	id := strings.Trim(b.String(), "_")
	if id == "" {
		return "field"
	}
	if id[0] >= '0' && id[0] <= '9' {
		return "f_" + id
	}
	return id
}

func sanitizeERType(raw string) string {
	isSlice := strings.HasSuffix(raw, "[]")
	base := strings.TrimSuffix(raw, "[]")
	clean := sanitizeERAttrName(base)
	if isSlice {
		return clean + "[]"
	}
	return clean
}

type entityIDKey struct {
	namespace string
	name      string
}

func renderEntitiesMermaid(groupTitle string, entities []model.EntityFact) string {
	ids := newMermaidIDAllocator()
	nsByName := make(map[string]map[string]struct{}, len(entities))
	promotedExact := make(map[entityIDKey]bool, len(entities))
	promotedByName := make(map[string]entityIDKey, len(entities))
	for _, e := range entities {
		k := entityIDKey{namespace: e.Namespace, name: e.Name}
		promotedExact[k] = true
		if nsByName[e.Name] == nil {
			nsByName[e.Name] = make(map[string]struct{})
		}
		nsByName[e.Name][e.Namespace] = struct{}{}
		promotedByName[e.Name] = k
	}
	entityIDFor := func(ns, name string) string {
		k := entityIDKey{namespace: ns, name: name}
		pref := sanitize.MermaidID(name)
		if len(nsByName[name]) > 1 && ns != "" {
			pref = sanitize.MermaidID(shortNamespaceSegment(ns) + "_" + name)
		}
		return ids.id(k.namespace+"\x00"+k.name, pref)
	}
	for _, e := range entities {
		entityIDFor(e.Namespace, e.Name)
	}

	resolveRelTarget := func(r model.EntityRelationship) entityIDKey {
		exact := entityIDKey{namespace: r.ToNamespace, name: r.To}
		if promotedExact[exact] {
			return exact
		}
		if r.ToNamespace == "" && len(nsByName[r.To]) == 1 {
			return promotedByName[r.To]
		}
		return exact
	}

	var b strings.Builder
	b.WriteString("erDiagram\n")
	fmt.Fprintf(&b, "  accTitle: %s entities\n", safeMermaidLabel(groupTitle, 100, "Data"))
	b.WriteString("  accDescr: Verified domain entities, proven keys, and relationships grounded in passing claims.\n")

	seenRel := make(map[string]bool)
	for _, e := range entities {
		fromID := entityIDFor(e.Namespace, e.Name)
		for _, r := range e.Relationships {
			targetKey := resolveRelTarget(r)
			toID := entityIDFor(targetKey.namespace, targetKey.name)
			label := safeMermaidLabel(r.Label, 48, "references")
			if r.TargetField != "" {
				label = safeMermaidLabel(r.Label+" ("+r.TargetField+")", 48, "references")
			}
			edgeLine := fmt.Sprintf("  %s %s %s : %q\n", fromID, erRelationConnector(e, r), toID, label)
			if seenRel[edgeLine] {
				continue
			}
			seenRel[edgeLine] = true
			b.WriteString(edgeLine)
		}
	}

	for _, e := range entities {
		entityID := entityIDFor(e.Namespace, e.Name)
		fmt.Fprintf(&b, "  %s {\n", entityID)
		for _, a := range e.Attributes {
			typeTok := sanitizeERType(a.Type)
			attrName := sanitizeERAttrName(a.Name)
			fmt.Fprintf(&b, "    %s %s", typeTok, attrName)
			if len(a.Keys) > 0 {
				var validKeys []string
				for _, k := range a.Keys {
					if k == model.KeyPK || k == model.KeyFK || k == model.KeyUK {
						validKeys = append(validKeys, k)
					}
				}
				if len(validKeys) > 0 {
					fmt.Fprintf(&b, " %s", strings.Join(validKeys, ", "))
				}
			}
			if a.Nullable {
				b.WriteString(` "nullable"`)
			}
			b.WriteByte('\n')
		}
		b.WriteString("  }\n")
	}
	return b.String()
}

func renderStateMermaid(sm model.StateFact) string {
	var valid []model.StateTransition
	for _, tr := range sm.Transitions {
		if !tr.Rejected {
			valid = append(valid, tr)
		}
	}
	if len(valid) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("stateDiagram-v2\n")
	fmt.Fprintf(&b, "  accTitle: %s states\n", safeMermaidLabel(sm.Name, 100, "State"))
	b.WriteString("  accDescr: State transitions verified by observing real states before and after execution.\n")

	ids := newMermaidIDAllocator()
	declared := make(map[string]bool)
	resolveState := func(raw string) string {
		if raw == "[*]" {
			return "[*]"
		}
		id := ids.id(raw, sanitize.MermaidID(raw))
		if !declared[id] {
			declared[id] = true
			label := safeMermaidLabel(raw, 80, id)
			if label != id {
				fmt.Fprintf(&b, "  state \"%s\" as %s\n", label, id)
			}
		}
		return id
	}
	for _, tr := range valid {
		resolveState(tr.From)
		resolveState(tr.To)
	}
	for _, tr := range valid {
		fromID := resolveState(tr.From)
		toID := resolveState(tr.To)
		trigger := safeMermaidEdgeLabel(tr.Trigger, 60, "transition")
		fmt.Fprintf(&b, "  %s --> %s : %s\n", fromID, toID, trigger)
	}
	return b.String()
}

func renderSequenceMermaid(seq model.SequenceFact) string {
	var b strings.Builder
	b.WriteString("sequenceDiagram\n")
	fmt.Fprintf(&b, "  accTitle: %s\n", safeMermaidLabel(seq.Title, 100, "Sequence"))
	b.WriteString("  accDescr: Single-branch runtime messages captured from real execution in passing claims.\n")

	ids := newMermaidIDAllocator()
	seen := make(map[string]bool)
	var order []string
	labels := make(map[string]string)
	addParticipant := func(raw string) string {
		id := ids.id(raw, sanitize.MermaidID(raw))
		if !seen[id] {
			seen[id] = true
			order = append(order, id)
			labels[id] = safeMermaidLabel(raw, 48, id)
		}
		return id
	}
	for _, m := range seq.Messages {
		addParticipant(m.From)
		addParticipant(m.To)
	}
	for _, id := range order {
		if labels[id] == id {
			fmt.Fprintf(&b, "  participant %s\n", id)
		} else {
			fmt.Fprintf(&b, "  participant %s as %s\n", id, labels[id])
		}
	}

	activeDepth := make(map[string]int, len(order))
	for _, m := range seq.Messages {
		fromID := addParticipant(m.From)
		toID := addParticipant(m.To)
		msg := safeMermaidEdgeLabel(m.Label, 64, "message")
		if m.Kind == model.MessageKindCall {
			fmt.Fprintf(&b, "  %s->>+%s: %s\n", fromID, toID, msg)
			activeDepth[toID]++
			continue
		}
		arrow := "-->>"
		if m.Status == string(model.StepFailed) {
			arrow = "--x"
		}
		fmt.Fprintf(&b, "  %s%s%s: %s\n", fromID, arrow, toID, msg)
		if activeDepth[fromID] > 0 {
			fmt.Fprintf(&b, "  deactivate %s\n", fromID)
			activeDepth[fromID]--
		}
	}
	for _, id := range order {
		for activeDepth[id] > 0 {
			fmt.Fprintf(&b, "  deactivate %s\n", id)
			activeDepth[id]--
		}
	}
	return b.String()
}
