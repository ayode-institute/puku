// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package index

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/ayode-institute/puku/internal/embed"
	"github.com/ayode-institute/puku/internal/graph"
)

// DefaultAffectedRelations are traversed in reverse by affected queries.
var DefaultAffectedRelations = []string{
	"calls", "indirect_call", "references", "imports", "imports_from",
	"dynamic_import", "re_exports", "inherits", "extends", "implements",
	"uses", "mixes_in", "embeds", "requires",
}

type adjEdge struct {
	edge  graph.Edge
	other string
}

// Engine is an in-memory query view over one index.
type Engine struct {
	idx       *Index
	nodes     map[string]graph.Node
	labelNorm map[string][]string
	bareNorm  map[string][]string
	fileNodes map[string][]string
	out       map[string][]adjEdge
	in        map[string][]adjEdge

	chunks       []DocChunk
	chunkLower   []string
	chunkByID    map[string]int
	chunkVectors [][]float32
	docLen       []int
	postings     map[string][]chunkPosting
	avgDocLen    float64
	embedder     embed.Embedder
	reranker     embed.Reranker
	searchOnce   sync.Once
}

type chunkPosting struct {
	index int
	tf    int
}

// NewEngine builds lookup and adjacency structures for idx.
func NewEngine(idx *Index) *Engine {
	e := &Engine{
		idx:       idx,
		nodes:     make(map[string]graph.Node, len(idx.Graph.Nodes)),
		labelNorm: map[string][]string{},
		bareNorm:  map[string][]string{},
		fileNodes: map[string][]string{},
		out:       map[string][]adjEdge{},
		in:        map[string][]adjEdge{},
		chunkByID: map[string]int{},
		embedder:  embed.FromEnv(),
		reranker:  embed.RerankerFromEnv(),
		chunks:    idx.Chunks,
	}
	for _, n := range idx.Graph.Nodes {
		e.nodes[n.ID] = n
		ln := normalize(n.Label)
		e.labelNorm[ln] = append(e.labelNorm[ln], n.ID)
		bn := bare(ln)
		e.bareNorm[bn] = append(e.bareNorm[bn], n.ID)
		if n.Kind == "file" && n.File != "" {
			e.fileNodes[n.File] = append(e.fileNodes[n.File], n.ID)
		}
	}
	for _, ed := range idx.Graph.Edges {
		e.out[ed.Source] = append(e.out[ed.Source], adjEdge{edge: ed, other: ed.Target})
		e.in[ed.Target] = append(e.in[ed.Target], adjEdge{edge: ed, other: ed.Source})
	}
	return e
}

// ensureSearchIndex builds lexical/doc search structures on first search use, so
// graph-only queries never allocate lowercased chunk text or postings.
func (e *Engine) ensureSearchIndex() {
	e.searchOnce.Do(func() {
		if e.idx.Chunks == nil {
			e.idx.Chunks = collectChunks(e.idx.Files)
		}
		e.chunks = e.idx.Chunks
		e.buildSearchIndex()
	})
}

// Index returns the underlying index metadata.
func (e *Engine) Index() *Index { return e.idx }

func normalize(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func bare(s string) string {
	s = strings.TrimSpace(s)
	for strings.HasSuffix(s, "()") {
		s = strings.TrimSuffix(s, "()")
	}
	return s
}

// MaxAmbiguousCandidates bounds the candidates returned for an ambiguous query.
const MaxAmbiguousCandidates = 20

// AmbiguousError reports a query that matched multiple nodes.
type AmbiguousError struct {
	Query      string
	Candidates []graph.Node
}

// BoundedCandidates returns at most limit candidates sorted by node ID along
// with the total number of matches. A limit <= 0 uses MaxAmbiguousCandidates.
func (e *AmbiguousError) BoundedCandidates(limit int) ([]graph.Node, int) {
	if limit <= 0 {
		limit = MaxAmbiguousCandidates
	}
	total := len(e.Candidates)
	sorted := append([]graph.Node(nil), e.Candidates...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	if len(sorted) > limit {
		sorted = sorted[:limit]
	}
	return sorted, total
}

func (e *AmbiguousError) Error() string {
	labels := make([]string, 0, len(e.Candidates))
	for i, c := range e.Candidates {
		if i >= 8 {
			labels = append(labels, "...")
			break
		}
		labels = append(labels, fmt.Sprintf("%s (%s)", c.Label, c.ID))
	}
	return fmt.Sprintf("%s: %q matches %d nodes: %s", ErrAmbiguous, e.Query, len(e.Candidates), strings.Join(labels, ", "))
}

func (e *AmbiguousError) Is(target error) bool { return target == ErrAmbiguous }

// NotFoundError reports a query that matched no node.
type NotFoundError struct{ Query string }

func (e *NotFoundError) Error() string {
	return fmt.Sprintf("%s: %q", ErrNotFound, e.Query)
}

func (e *NotFoundError) Is(target error) bool { return target == ErrNotFound }

// Resolve resolves a query to one node or a typed ambiguity/not-found error.
func (e *Engine) Resolve(query string) (graph.Node, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return graph.Node{}, &NotFoundError{Query: query}
	}
	if n, ok := e.nodes[q]; ok {
		return n, nil
	}
	qn := normalize(q)
	if ids := e.labelNorm[qn]; len(ids) == 1 {
		return e.nodes[ids[0]], nil
	} else if len(ids) > 1 {
		return graph.Node{}, &AmbiguousError{Query: query, Candidates: e.nodesFor(ids)}
	}
	qb := bare(qn)
	if ids := e.bareNorm[qb]; len(ids) == 1 {
		return e.nodes[ids[0]], nil
	} else if len(ids) > 1 {
		return graph.Node{}, &AmbiguousError{Query: query, Candidates: e.nodesFor(ids)}
	}
	// Path match (relative, absolute under root, or trailing slash).
	qpath := strings.TrimPrefix(strings.TrimSuffix(filepathToSlash(q), "/"), "./")
	if qpath != "" {
		if strings.HasPrefix(qpath, "/") && e.idx.Root != "" {
			if rel, err := relToRoot(qpath, e.idx.Root); err == nil {
				qpath = rel
			}
		}
		if ids := e.fileNodes[qpath]; len(ids) == 1 {
			return e.nodes[ids[0]], nil
		} else if len(ids) > 1 {
			return graph.Node{}, &AmbiguousError{Query: query, Candidates: e.nodesFor(ids)}
		}
		// Match source file exactly; prefer the file node.
		var sourceMatches []string
		for _, n := range e.idx.Graph.Nodes {
			if normalize(n.File) == normalize(qpath) {
				sourceMatches = append(sourceMatches, n.ID)
			}
		}
		if len(sourceMatches) == 1 {
			return e.nodes[sourceMatches[0]], nil
		}
		if len(sourceMatches) > 1 {
			if id := "file:" + qpath; e.nodes[id].ID != "" {
				return e.nodes[id], nil
			}
			return graph.Node{}, &AmbiguousError{Query: query, Candidates: e.nodesFor(sourceMatches)}
		}
	}
	var contains []string
	for id, n := range e.nodes {
		if strings.Contains(normalize(n.Label), qn) || strings.Contains(normalize(n.ID), qn) {
			contains = append(contains, id)
		}
	}
	if len(contains) == 1 {
		return e.nodes[contains[0]], nil
	}
	if len(contains) > 1 {
		return graph.Node{}, &AmbiguousError{Query: query, Candidates: e.nodesFor(contains)}
	}
	return graph.Node{}, &NotFoundError{Query: query}
}

func filepathToSlash(s string) string { return strings.ReplaceAll(s, "\\", "/") }

func relToRoot(p, root string) (string, error) {
	p = filepathToSlash(p)
	root = strings.TrimSuffix(filepathToSlash(root), "/")
	if !strings.HasPrefix(p, root+"/") {
		return "", fmt.Errorf("path not under root")
	}
	return strings.TrimPrefix(p, root+"/"), nil
}

func (e *Engine) nodesFor(ids []string) []graph.Node {
	out := make([]graph.Node, 0, len(ids))
	for _, id := range ids {
		if n, ok := e.nodes[id]; ok {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Traverse walks from query over relations in the requested direction.
func (e *Engine) Traverse(query string, relations []string, depth int, direction string) (NeighborResult, error) {
	seed, err := e.Resolve(query)
	if err != nil {
		return NeighborResult{}, err
	}
	if depth < 1 {
		depth = 1
	}
	if len(relations) == 0 {
		relations = DefaultAffectedRelations
	}
	relSet := map[string]bool{}
	for _, r := range relations {
		relSet[r] = true
	}
	type item struct {
		id    string
		depth int
	}
	seen := map[string]bool{seed.ID: true}
	queue := []item{{id: seed.ID, depth: 0}}
	if direction == "reverse" {
		// Seed member nodes of a type/class so callers of methods are reachable.
		for _, ae := range e.out[seed.ID] {
			if ae.edge.Relation == "method" || ae.edge.Relation == "contains" {
				if !seen[ae.other] {
					seen[ae.other] = true
					queue = append(queue, item{id: ae.other, depth: 0})
				}
			}
		}
	}
	var hits []Hit
	head := 0
	for head < len(queue) {
		cur := queue[head]
		head++
		if cur.depth >= depth {
			continue
		}
		var adj []adjEdge
		switch direction {
		case "forward":
			adj = e.out[cur.id]
		case "both":
			adj = append(append([]adjEdge{}, e.out[cur.id]...), e.in[cur.id]...)
		default:
			adj = e.in[cur.id]
		}
		for _, ae := range adj {
			if !relSet[ae.edge.Relation] {
				continue
			}
			if seen[ae.other] {
				continue
			}
			seen[ae.other] = true
			nextDepth := cur.depth + 1
			hit := Hit{
				Node: e.nodes[ae.other], Depth: nextDepth, Relation: ae.edge.Relation,
				ViaFile: ae.edge.File, ViaLine: ae.edge.Line, Direction: direction,
			}
			hits = append(hits, hit)
			queue = append(queue, item{id: ae.other, depth: nextDepth})
		}
	}
	return NeighborResult{
		Query: query, Seed: seed, Relations: relations, Depth: depth, Hits: hits,
	}, nil
}

// Affected runs a reverse traversal using DefaultAffectedRelations.
func (e *Engine) Affected(query string, relations []string, depth int) (NeighborResult, error) {
	if len(relations) == 0 {
		relations = DefaultAffectedRelations
	}
	return e.Traverse(query, relations, depth, "reverse")
}

// Callers returns reverse callers.
func (e *Engine) Callers(query string, depth int) (NeighborResult, error) {
	return e.Traverse(query, []string{"calls"}, depth, "reverse")
}

// Callees returns forward calls.
func (e *Engine) Callees(query string, depth int) (NeighborResult, error) {
	return e.Traverse(query, []string{"calls"}, depth, "forward")
}

// References returns reverse reference edges.
func (e *Engine) References(query string, depth int) (NeighborResult, error) {
	return e.Traverse(query, []string{"references"}, depth, "reverse")
}

// FindSymbol returns ranked symbol matches.
func (e *Engine) FindSymbol(query string, limit int) SymbolResult {
	q := normalize(query)
	qb := bare(q)
	if limit <= 0 {
		limit = 50
	}
	type scored struct {
		node  graph.Node
		score int
	}
	var matches []scored
	for _, n := range e.idx.Graph.Nodes {
		ln := normalize(n.Label)
		bn := bare(ln)
		score := -1
		switch {
		case n.ID == query || ln == q || bn == qb:
			score = 0
		case strings.HasPrefix(ln, q) || strings.HasPrefix(bn, qb):
			score = 1
		case strings.Contains(ln, q) || strings.Contains(bn, qb):
			score = 2
		case strings.Contains(normalize(n.File), q):
			score = 3
		case strings.Contains(normalize(n.ID), q):
			score = 4
		}
		if score < 0 {
			continue
		}
		if n.Kind == "file" || n.Kind == "package" || n.Kind == "external" {
			score += 2
		}
		matches = append(matches, scored{node: n, score: score})
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score < matches[j].score
		}
		if matches[i].node.Label != matches[j].node.Label {
			return matches[i].node.Label < matches[j].node.Label
		}
		return matches[i].node.ID < matches[j].node.ID
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	out := SymbolResult{Query: query, Matches: make([]graph.Node, 0, len(matches))}
	for _, m := range matches {
		out.Matches = append(out.Matches, m.node)
	}
	return out
}

// Explain returns a node and its immediate incident edges.
func (e *Engine) Explain(query string) (ExplainResult, error) {
	node, err := e.Resolve(query)
	if err != nil {
		return ExplainResult{}, err
	}
	res := ExplainResult{Query: query, Node: node}
	for _, ae := range e.in[node.ID] {
		res.Incoming = append(res.Incoming, ExplainEdge{
			Node: e.nodes[ae.other], Relation: ae.edge.Relation, File: ae.edge.File, Line: ae.edge.Line,
		})
	}
	for _, ae := range e.out[node.ID] {
		res.Outgoing = append(res.Outgoing, ExplainEdge{
			Node: e.nodes[ae.other], Relation: ae.edge.Relation, File: ae.edge.File, Line: ae.edge.Line,
		})
	}
	sort.Slice(res.Incoming, func(i, j int) bool {
		a, b := res.Incoming[i], res.Incoming[j]
		if a.Relation != b.Relation {
			return a.Relation < b.Relation
		}
		if a.Node.Label != b.Node.Label {
			return a.Node.Label < b.Node.Label
		}
		return a.Node.ID < b.Node.ID
	})
	sort.Slice(res.Outgoing, func(i, j int) bool {
		a, b := res.Outgoing[i], res.Outgoing[j]
		if a.Relation != b.Relation {
			return a.Relation < b.Relation
		}
		if a.Node.Label != b.Node.Label {
			return a.Node.Label < b.Node.Label
		}
		return a.Node.ID < b.Node.ID
	})
	return res, nil
}

// Path returns the shortest undirected path between two resolved nodes.
func (e *Engine) Path(fromQuery, toQuery string) (PathResult, error) {
	from, err := e.Resolve(fromQuery)
	if err != nil {
		return PathResult{}, err
	}
	to, err := e.Resolve(toQuery)
	if err != nil {
		return PathResult{}, err
	}
	res := PathResult{From: fromQuery, To: toQuery}
	if from.ID == to.ID {
		res.Found = true
		res.Steps = []PathStep{{Node: from}}
		return res, nil
	}
	type prev struct {
		id   string
		edge graph.Edge
		dir  string
	}
	seen := map[string]bool{from.ID: true}
	parent := map[string]prev{}
	queue := []string{from.ID}
	found := false
	for head := 0; head < len(queue) && !found; head++ {
		cur := queue[head]
		for _, ae := range e.out[cur] {
			if seen[ae.other] {
				continue
			}
			seen[ae.other] = true
			parent[ae.other] = prev{id: cur, edge: ae.edge}
			if ae.other == to.ID {
				found = true
				break
			}
			queue = append(queue, ae.other)
		}
		if found {
			break
		}
		for _, ae := range e.in[cur] {
			if seen[ae.other] {
				continue
			}
			seen[ae.other] = true
			parent[ae.other] = prev{id: cur, edge: ae.edge}
			if ae.other == to.ID {
				found = true
				break
			}
			queue = append(queue, ae.other)
		}
	}
	if !found {
		return res, nil
	}
	var chain []PathStep
	cur := to.ID
	for cur != from.ID {
		p := parent[cur]
		chain = append(chain, PathStep{Node: e.nodes[cur], Relation: p.edge.Relation, File: p.edge.File, Line: p.edge.Line})
		cur = p.id
	}
	chain = append(chain, PathStep{Node: from})
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	res.Found = true
	res.Steps = chain
	return res, nil
}

// NodeByID returns a node by ID.
func (e *Engine) NodeByID(id string) (graph.Node, bool) {
	n, ok := e.nodes[id]
	return n, ok
}
