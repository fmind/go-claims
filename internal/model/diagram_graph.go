package model

import (
	"fmt"
	"maps"
	"slices"

	"github.com/fmind/go-claims/internal/sanitize"
)

// ReducePackageEdgesAcyclic validates acyclicity with Kahn's algorithm and computes the exact transitive reduction.
func ReducePackageEdgesAcyclic(pkgs []PackageInfo, direct []PackageEdge) ([]PackageEdge, error) {
	if len(pkgs) > sanitize.MaxLayerPackages {
		return nil, fmt.Errorf("packages count %d exceeds limit %d", len(pkgs), sanitize.MaxLayerPackages)
	}
	if len(direct) > sanitize.MaxPackageEdges {
		return nil, fmt.Errorf("packages direct_edges count %d exceeds limit %d", len(direct), sanitize.MaxPackageEdges)
	}
	if len(direct) == 0 {
		return nil, nil
	}
	pkgSet := make(map[string]struct{}, len(pkgs))
	nodes := make([]string, 0, len(pkgs))
	for _, p := range pkgs {
		if _, dup := pkgSet[p.Path]; dup {
			continue
		}
		pkgSet[p.Path] = struct{}{}
		nodes = append(nodes, p.Path)
	}
	slices.Sort(nodes)
	n := len(nodes)
	nodeIdx := make(map[string]int, n)
	for i, name := range nodes {
		nodeIdx[name] = i
	}

	adjSet := make([]map[int]struct{}, n)
	inDeg := make([]int, n)
	for _, e := range direct {
		u, okU := nodeIdx[e.From]
		v, okV := nodeIdx[e.To]
		if !okU || !okV || u == v {
			continue
		}
		if adjSet[u] == nil {
			adjSet[u] = make(map[int]struct{})
		}
		if _, dup := adjSet[u][v]; !dup {
			adjSet[u][v] = struct{}{}
			inDeg[v]++
		}
	}
	adj := make([][]int, n)
	for u, targets := range adjSet {
		if len(targets) > 0 {
			adj[u] = slices.Sorted(maps.Keys(targets))
		}
	}

	queue := make([]int, 0, n)
	for i := range n {
		if inDeg[i] == 0 {
			queue = append(queue, i)
		}
	}
	topo := make([]int, 0, n)
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		topo = append(topo, u)
		for _, v := range adj[u] {
			inDeg[v]--
			if inDeg[v] == 0 {
				queue = append(queue, v)
			}
		}
	}
	if len(topo) != n {
		var cyclic []string
		for i, d := range inDeg {
			if d > 0 {
				cyclic = append(cyclic, nodes[i])
			}
		}
		return nil, fmt.Errorf("package dependency graph contains a cycle involving: %v", cyclic)
	}

	words := (n + 63) / 64
	reach := make([]uint64, n*words)
	for _, u := range slices.Backward(topo) {
		uBase := u * words
		for _, v := range adj[u] {
			reach[uBase+v/64] |= 1 << (uint(v) % 64)
			vBase := v * words
			for w := range words {
				reach[uBase+w] |= reach[vBase+w]
			}
		}
	}
	var reduced []PackageEdge
	for src := range n {
		neighbors := adj[src]
		for _, dst := range neighbors {
			wIdx := dst / 64
			mask := uint64(1) << (uint(dst) % 64)
			redundant := false
			for _, mid := range neighbors {
				if mid == dst {
					continue
				}
				if reach[mid*words+wIdx]&mask != 0 {
					redundant = true
					break
				}
			}
			if !redundant {
				reduced = append(reduced, PackageEdge{From: nodes[src], To: nodes[dst]})
			}
		}
	}
	return reduced, nil
}
