// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package index

import (
	"math"
	"path"
	"sort"
	"strings"
	"unicode"
)

func (e *Engine) buildSearchIndex() {
	e.chunks = e.idx.Chunks
	e.postings = map[string][]chunkPosting{}
	e.chunkLower = make([]string, len(e.chunks))
	e.docLen = make([]int, len(e.chunks))
	e.chunkVectors = make([][]float32, len(e.chunks))
	e.chunkByID = make(map[string]int, len(e.chunks))
	total := 0
	for i, ch := range e.chunks {
		e.chunkByID[ch.ID] = i
		if e.idx.Vectors != nil {
			e.chunkVectors[i] = e.idx.Vectors[chunkTextHash(ch.Text)]
		}
		e.chunkLower[i] = strings.ToLower(ch.Text)
		terms := tokenize(ch.Text)
		e.docLen[i] = len(terms)
		total += len(terms)
		tf := map[string]int{}
		for _, t := range terms {
			tf[t]++
		}
		for term, count := range tf {
			e.postings[term] = append(e.postings[term], chunkPosting{index: i, tf: count})
		}
	}
	if len(e.chunks) > 0 {
		e.avgDocLen = float64(total) / float64(len(e.chunks))
	}
}

func tokenize(s string) []string {
	var out []string
	var b strings.Builder
	var prev rune
	flush := func() {
		if b.Len() > 0 {
			out = append(out, b.String())
			b.Reset()
		}
		prev = 0
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if unicode.IsUpper(r) && b.Len() > 0 && (unicode.IsLower(prev) || unicode.IsDigit(prev)) {
				flush()
			}
			b.WriteRune(unicode.ToLower(r))
			prev = r
		} else {
			flush()
		}
	}
	flush()
	return out
}

func matchPath(path, prefix string) bool {
	prefix = strings.TrimSpace(strings.TrimPrefix(prefix, "./"))
	prefix = strings.TrimSuffix(prefix, "/")
	if prefix == "" {
		return true
	}
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

// SearchLexical runs BM25 search over document chunks.
func (e *Engine) SearchLexical(query string, opts LexicalOptions) LexicalResult {
	e.ensureSearchIndex()
	res := LexicalResult{Query: query}
	seen := map[string]bool{}
	var terms []string
	for _, t := range tokenize(query) {
		if !seen[t] {
			seen[t] = true
			terms = append(terms, t)
		}
	}
	res.Terms = terms
	if len(terms) == 0 || len(e.chunks) == 0 {
		res.Hits = []LexicalHit{}
		return res
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 10
	}
	const k1 = 1.2
	const b = 0.75
	n := float64(len(e.chunks))
	scores := map[int]float64{}
	for _, term := range terms {
		postings := e.postings[term]
		if len(postings) == 0 {
			continue
		}
		df := float64(len(postings))
		idf := math.Log(1 + (n-df+0.5)/(df+0.5))
		for _, p := range postings {
			if !matchPath(e.chunks[p.index].Path, opts.PathPrefix) {
				continue
			}
			if opts.CuratedOnly && !opts.IncludeUncurated && !e.isCurated(e.chunks[p.index]) {
				continue
			}
			dl := float64(e.docLen[p.index])
			avg := e.avgDocLen
			if avg == 0 {
				avg = 1
			}
			tf := float64(p.tf)
			denom := tf + k1*(1-b+b*dl/avg)
			if denom == 0 {
				continue
			}
			scores[p.index] += idf * (tf * (k1 + 1)) / denom
		}
	}
	type scored struct {
		index int
		score float64
	}
	var all []scored
	for idx, score := range scores {
		all = append(all, scored{index: idx, score: score})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].score != all[j].score {
			return all[i].score > all[j].score
		}
		a, b := e.chunks[all[i].index], e.chunks[all[j].index]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.LineStart < b.LineStart
	})
	res.Total = len(all)
	if len(all) > limit {
		all = all[:limit]
	}
	res.Hits = make([]LexicalHit, 0, len(all))
	for _, s := range all {
		ch := e.chunks[s.index]
		res.Hits = append(res.Hits, LexicalHit{
			Path: ch.Path, Kind: ch.Kind, Language: ch.Language, Symbol: ch.Symbol,
			Heading: ch.Heading, HeadingPath: ch.HeadingPath,
			LineStart: ch.LineStart, LineEnd: ch.LineEnd, Score: s.score,
			Snippet: makeSnippet(ch.Text, terms), ChunkID: ch.ID,
		})
	}
	return res
}

// DefaultExactLimit is the default number of literal hits returned.
const DefaultExactLimit = 50

// MaxExactLimit is the maximum number of literal hits one search may return.
const MaxExactLimit = 1000

// exactLimit applies the requested exact-search bound, clamping to the cap.
func exactLimit(opts ExactOptions) int {
	if opts.All {
		return MaxExactLimit
	}
	if opts.Limit <= 0 {
		return DefaultExactLimit
	}
	if opts.Limit > MaxExactLimit {
		return MaxExactLimit
	}
	return opts.Limit
}

// SearchExact finds literal substring occurrences across document chunks.
func (e *Engine) SearchExact(query string, opts ExactOptions) ExactResult {
	e.ensureSearchIndex()
	limit := exactLimit(opts)
	res := ExactResult{
		Query: query, CaseSensitive: opts.CaseSensitive,
		Limit: limit, MaxLimit: MaxExactLimit, Hits: []ExactHit{},
	}
	if query == "" || len(e.chunks) == 0 {
		return res
	}
	needle := query
	if !opts.CaseSensitive {
		needle = strings.ToLower(query)
	}
	for i, ch := range e.chunks {
		if !matchPath(ch.Path, opts.PathPrefix) {
			continue
		}
		hay := ch.Text
		if !opts.CaseSensitive {
			hay = e.chunkLower[i]
		}
		searchFrom := 0
		for {
			idx := strings.Index(hay[searchFrom:], needle)
			if idx < 0 {
				break
			}
			abs := searchFrom + idx
			res.Total++
			if len(res.Hits) < limit {
				prefix := ch.Text[:abs]
				line := ch.LineStart + strings.Count(prefix, "\n")
				col := abs - strings.LastIndex(prefix, "\n")
				match := query
				if abs+len(needle) <= len(ch.Text) {
					match = ch.Text[abs : abs+len(needle)]
				}
				res.Hits = append(res.Hits, ExactHit{
					Path: ch.Path, Kind: ch.Kind, Language: ch.Language, Symbol: ch.Symbol,
					Heading: ch.Heading, HeadingPath: ch.HeadingPath,
					Line: line, Column: col, Match: match, Snippet: exactSnippet(ch.Text, abs, len(needle)),
					ChunkID: ch.ID,
				})
			}
			searchFrom = abs + len(needle)
			if searchFrom >= len(hay) {
				break
			}
		}
	}
	res.Returned = len(res.Hits)
	res.Truncated = res.Total > res.Returned
	return res
}

func makeSnippet(text string, terms []string) string {
	lower := strings.ToLower(text)
	best := -1
	for _, term := range terms {
		if idx := strings.Index(lower, term); idx >= 0 && (best < 0 || idx < best) {
			best = idx
		}
	}
	if best < 0 {
		best = 0
	}
	start := best - 100
	if start < 0 {
		start = 0
	}
	end := best + 240
	if end > len(text) {
		end = len(text)
	}
	snippet := strings.Join(strings.Fields(text[start:end]), " ")
	if len(snippet) > 400 {
		snippet = snippet[:400] + "…"
	}
	return snippet
}

func exactSnippet(text string, offset, matchLen int) string {
	lineStart := strings.LastIndex(text[:offset], "\n") + 1
	lineEnd := strings.Index(text[offset+matchLen:], "\n")
	if lineEnd < 0 {
		lineEnd = len(text)
	} else {
		lineEnd = offset + matchLen + lineEnd
	}
	line := strings.TrimSpace(text[lineStart:lineEnd])
	if len(line) > 300 {
		rel := offset - lineStart
		start := rel - 100
		if start < 0 {
			start = 0
		}
		end := start + 300
		if end > len(line) {
			end = len(line)
		}
		line = line[start:end]
	}
	return line
}

// Structure returns a document's headings and link relationships.
func (e *Engine) Structure(query string) (DocStructure, error) {
	node, err := e.Resolve(query)
	if err != nil {
		return DocStructure{}, err
	}
	fileNode := node
	if node.Kind == "heading" && node.File != "" {
		if fn, ok := e.nodes["file:"+node.File]; ok {
			fileNode = fn
		}
	} else if node.Kind != "file" && node.File != "" {
		if fn, ok := e.nodes["file:"+node.File]; ok {
			fileNode = fn
		}
	}
	res := DocStructure{
		Query: query, File: fileNode,
		Headings: []HeadingInfo{}, OutgoingLinks: []DocLinkInfo{}, IncomingLinks: []DocLinkInfo{},
	}
	for _, ae := range e.out[fileNode.ID] {
		if ae.edge.Relation != "contains" {
			continue
		}
		target := e.nodes[ae.other]
		if target.Kind != "heading" {
			continue
		}
		res.Headings = append(res.Headings, HeadingInfo{
			ID: target.ID, Title: target.Label, Level: target.Level, Line: target.Line,
		})
	}
	sort.Slice(res.Headings, func(i, j int) bool {
		if res.Headings[i].Line != res.Headings[j].Line {
			return res.Headings[i].Line < res.Headings[j].Line
		}
		return res.Headings[i].ID < res.Headings[j].ID
	})
	for _, ae := range e.out[fileNode.ID] {
		if ae.edge.Relation != "links" {
			continue
		}
		target := e.nodes[ae.other]
		res.OutgoingLinks = append(res.OutgoingLinks, DocLinkInfo{
			TargetID: target.ID, TargetLabel: target.Label, TargetFile: target.File,
			Relation: ae.edge.Relation, Line: ae.edge.Line, Direction: "outgoing",
		})
	}
	for _, ae := range e.in[fileNode.ID] {
		if ae.edge.Relation != "links" {
			continue
		}
		source := e.nodes[ae.other]
		res.IncomingLinks = append(res.IncomingLinks, DocLinkInfo{
			TargetID: source.ID, TargetLabel: source.Label, TargetFile: source.File,
			Relation: ae.edge.Relation, Line: ae.edge.Line, Direction: "incoming",
		})
	}
	sort.Slice(res.OutgoingLinks, func(i, j int) bool {
		if res.OutgoingLinks[i].Line != res.OutgoingLinks[j].Line {
			return res.OutgoingLinks[i].Line < res.OutgoingLinks[j].Line
		}
		return res.OutgoingLinks[i].TargetID < res.OutgoingLinks[j].TargetID
	})
	sort.Slice(res.IncomingLinks, func(i, j int) bool {
		a, b := res.IncomingLinks[i], res.IncomingLinks[j]
		if a.TargetFile != b.TargetFile {
			return a.TargetFile < b.TargetFile
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.TargetID < b.TargetID
	})
	return res, nil
}

// Related returns linked documents in both directions.
func (e *Engine) Related(query string, depth int) (NeighborResult, error) {
	if depth <= 0 {
		depth = 1
	}
	node, err := e.Resolve(query)
	if err != nil {
		return NeighborResult{}, err
	}
	if node.Kind == "heading" && node.File != "" {
		query = "file:" + node.File
	}
	return e.Traverse(query, []string{"links"}, depth, "both")
}

func matchPattern(pattern, p string) bool {
	pattern = strings.TrimSpace(strings.TrimPrefix(pattern, "./"))
	p = strings.TrimPrefix(p, "./")
	if pattern == "" {
		return false
	}
	if strings.HasSuffix(pattern, "/**") {
		base := strings.TrimSuffix(pattern, "/**")
		return p == base || strings.HasPrefix(p, base+"/")
	}
	if strings.HasSuffix(pattern, "/") {
		base := strings.TrimSuffix(pattern, "/")
		return p == base || strings.HasPrefix(p, base+"/")
	}
	if !strings.ContainsAny(pattern, "*?[") {
		return p == pattern || strings.HasPrefix(p, pattern+"/")
	}
	if strings.HasPrefix(pattern, "**/") {
		rest := strings.TrimPrefix(pattern, "**/")
		return matchPattern(rest, p) || strings.Contains(p, "/"+rest)
	}
	ok, _ := path.Match(pattern, p)
	return ok
}

func (e *Engine) isCurated(ch DocChunk) bool {
	cfg := e.idx.Config
	for _, p := range cfg.ExcludePaths {
		if matchPattern(p, ch.Path) {
			return false
		}
	}
	if len(cfg.CuratedPaths) == 0 {
		return true
	}
	for _, p := range cfg.CuratedPaths {
		if matchPattern(p, ch.Path) {
			return true
		}
	}
	return false
}
