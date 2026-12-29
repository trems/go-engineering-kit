package metrics

import (
	"fmt"
	"sort"
	"strings"

	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/report"
)

// logicalLayer derives a module's logical layer label from a module-relative
// package directory: internal/<layer>, pkg/<layer>, cmd/<layer>, or the first
// non-root directory segment. Module root "." and bare container roots
// ("internal", "pkg", "cmd") return "" and are excluded from layer cycles.
func logicalLayer(relDir string) string {
	if relDir == "" || relDir == "." {
		return ""
	}
	segs := strings.Split(relDir, "/")
	switch segs[0] {
	case "internal", "pkg", "cmd":
		if len(segs) < 2 {
			return ""
		}
		return segs[0] + "/" + segs[1]
	default:
		return segs[0]
	}
}

type layerEdgeKey struct {
	from string
	to   string
}

type layerGraph struct {
	nodes      []string
	adj        map[string][]string
	sampleEdge map[layerEdgeKey]string
}

// buildLayerGraph projects intra-module package imports onto a directed graph
// of distinct logical layers, keeping the lexicographically smallest concrete
// package import per layer edge for deterministic reporting.
func buildLayerGraph(modulePath string, acc map[string]*pkgAccum) layerGraph {
	importToRel := make(map[string]string, len(acc))
	for rel := range acc {
		importToRel[pkgImportPath(modulePath, rel)] = rel
	}
	nodeSet := map[string]bool{}
	adjSet := map[string]map[string]bool{}
	sample := map[layerEdgeKey]string{}

	for _, a := range acc {
		srcLayer := logicalLayer(a.relDir)
		if srcLayer == "" {
			continue
		}
		nodeSet[srcLayer] = true
		for imp := range a.imports {
			dstRel, ok := importToRel[imp]
			if !ok {
				continue
			}
			dstLayer := logicalLayer(dstRel)
			if dstLayer == "" || dstLayer == srcLayer {
				continue
			}
			nodeSet[dstLayer] = true
			if adjSet[srcLayer] == nil {
				adjSet[srcLayer] = map[string]bool{}
			}
			adjSet[srcLayer][dstLayer] = true
			key := layerEdgeKey{from: srcLayer, to: dstLayer}
			edge := a.relDir + " -> " + dstRel
			if prev, exists := sample[key]; !exists || edge < prev {
				sample[key] = edge
			}
		}
	}

	nodes := make([]string, 0, len(nodeSet))
	for n := range nodeSet {
		nodes = append(nodes, n)
	}
	sort.Strings(nodes)
	adj := make(map[string][]string, len(adjSet))
	for from, dsts := range adjSet {
		list := make([]string, 0, len(dsts))
		for to := range dsts {
			list = append(list, to)
		}
		sort.Strings(list)
		adj[from] = list
	}
	return layerGraph{nodes: nodes, adj: adj, sampleEdge: sample}
}

// tarjanSCC finds all strongly connected components of size >= 2 in g.
func tarjanSCC(g layerGraph) [][]string {
	index := 0
	idx := map[string]int{}
	low := map[string]int{}
	onStack := map[string]bool{}
	var stack []string
	var sccs [][]string

	var visit func(v string)
	visit = func(v string) {
		index++
		idx[v] = index
		low[v] = index
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range g.adj[v] {
			if idx[w] == 0 {
				visit(w)
				if low[w] < low[v] {
					low[v] = low[w]
				}
			} else if onStack[w] && idx[w] < low[v] {
				low[v] = idx[w]
			}
		}
		if low[v] != idx[v] {
			return
		}
		var comp []string
		for {
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[n] = false
			comp = append(comp, n)
			if n == v {
				break
			}
		}
		if len(comp) >= 2 {
			sort.Strings(comp)
			sccs = append(sccs, comp)
		}
	}

	for _, n := range g.nodes {
		if idx[n] == 0 {
			visit(n)
		}
	}
	return sccs
}

// detectLayerCycles finds canonical directed elementary cycles between
// distinct logical layers in one module, capped at LayerCycleMaxReported.
func detectLayerCycles(m modules.Module, acc map[string]*pkgAccum) []report.LayerCycle {
	g := buildLayerGraph(m.ModulePath, acc)
	sccs := tarjanSCC(g)
	if len(sccs) == 0 {
		return nil
	}
	var cycles []report.LayerCycle
	for _, scc := range sccs {
		inSCC := make(map[string]bool, len(scc))
		for _, n := range scc {
			inSCC[n] = true
		}
		for _, start := range scc {
			if len(cycles) >= LayerCycleMaxReported {
				break
			}
			collectCyclesFrom(m.RelDir, g, inSCC, start, &cycles)
		}
		if len(cycles) >= LayerCycleMaxReported {
			break
		}
	}
	sortLayerCycles(cycles)
	return cycles
}

// collectCyclesFrom enumerates elementary cycles canonically rooted at start
// (every other node in the cycle is lexicographically > start) inside inSCC.
func collectCyclesFrom(modRel string, g layerGraph, inSCC map[string]bool, start string, out *[]report.LayerCycle) {
	path := []string{start}
	visited := map[string]bool{start: true}

	var dfs func(cur string)
	dfs = func(cur string) {
		if len(*out) >= LayerCycleMaxReported {
			return
		}
		for _, next := range g.adj[cur] {
			if !inSCC[next] || next < start {
				continue
			}
			if next == start {
				*out = append(*out, makeLayerCycle(modRel, path, g.sampleEdge))
				if len(*out) >= LayerCycleMaxReported {
					return
				}
				continue
			}
			if visited[next] {
				continue
			}
			visited[next] = true
			path = append(path, next)
			dfs(next)
			path = path[:len(path)-1]
			visited[next] = false
		}
	}
	dfs(start)
}

func makeLayerCycle(modRel string, path []string, sample map[layerEdgeKey]string) report.LayerCycle {
	layers := make([]string, len(path)+1)
	copy(layers, path)
	layers[len(path)] = path[0]
	edges := make([]string, len(path))
	for i := 0; i < len(path); i++ {
		edges[i] = sample[layerEdgeKey{from: layers[i], to: layers[i+1]}]
	}
	return report.LayerCycle{
		Module: modRel,
		Layers: layers,
		Edges:  edges,
	}
}

func sortLayerCycles(cycles []report.LayerCycle) {
	sort.Slice(cycles, func(i, j int) bool {
		if cycles[i].Module != cycles[j].Module {
			return cycles[i].Module < cycles[j].Module
		}
		return strings.Join(cycles[i].Layers, "->") < strings.Join(cycles[j].Layers, "->")
	})
}

func layerCycleSignals(cycles []report.LayerCycle) []report.DesignSignal {
	if len(cycles) == 0 {
		return nil
	}
	out := make([]report.DesignSignal, 0, len(cycles))
	for _, c := range cycles {
		out = append(out, report.DesignSignal{
			ID:      "layer-cycle",
			Module:  c.Module,
			Package: c.Layers[0],
			Message: fmt.Sprintf("inspect logical layer cycle: %s (edges: %s)",
				strings.Join(c.Layers, " -> "), strings.Join(c.Edges, "; ")),
		})
	}
	return out
}
