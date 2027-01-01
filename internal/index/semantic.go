// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package index

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/ayode-institute/puku/internal/embed"
)

// SemanticSearch ranks curated chunks by vector similarity to the query.
func (e *Engine) SemanticSearch(ctx context.Context, query string, opts SemanticOptions) (SemanticResult, error) {
	e.ensureSearchIndex()
	res := SemanticResult{Query: query, Hits: []SemanticHit{}}
	if len(e.chunks) == 0 {
		return res, nil
	}
	if e.embedder == nil {
		return res, fmt.Errorf("no embedding provider configured")
	}
	model := e.embedder.Model()
	if e.idx.EmbeddingModel == "" {
		return res, fmt.Errorf("index has no embedding model metadata; run puku index rebuild")
	}
	if e.idx.EmbeddingModel != model {
		return res, fmt.Errorf("embedding model mismatch: index=%s configured=%s; run puku index refresh or rebuild", e.idx.EmbeddingModel, model)
	}
	vecs, err := e.embedder.Embed(ctx, []string{query})
	if err != nil {
		return res, err
	}
	if len(vecs) != 1 || len(vecs[0]) == 0 {
		return res, fmt.Errorf("embedding provider returned no query vector")
	}
	qvec := vecs[0]
	if e.idx.EmbeddingDim != 0 && len(qvec) != e.idx.EmbeddingDim {
		return res, fmt.Errorf("embedding dimension mismatch: index=%d configured=%d; run puku index refresh or rebuild", e.idx.EmbeddingDim, len(qvec))
	}
	if len(e.idx.Vectors) == 0 {
		return res, fmt.Errorf("index has no stored vectors; run puku index refresh or rebuild")
	}
	terms := tokenize(query)
	limit := opts.Limit
	if limit <= 0 {
		limit = 10
	}
	type scored struct {
		index int
		score float64
	}
	var all []scored
	for i, ch := range e.chunks {
		if !matchPath(ch.Path, opts.PathPrefix) {
			continue
		}
		if !opts.IncludeUncurated && !e.isCurated(ch) {
			continue
		}
		vec := e.chunkVectors[i]
		if len(vec) == 0 {
			continue
		}
		all = append(all, scored{index: i, score: embed.Cosine(qvec, vec)})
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
	res.Model = model
	res.Total = len(all)
	if len(all) > limit {
		all = all[:limit]
	}
	for _, s := range all {
		ch := e.chunks[s.index]
		res.Hits = append(res.Hits, SemanticHit{
			Path: ch.Path, Kind: ch.Kind, Language: ch.Language, Symbol: ch.Symbol,
			Heading: ch.Heading, HeadingPath: ch.HeadingPath,
			LineStart: ch.LineStart, LineEnd: ch.LineEnd, Score: s.score,
			Snippet: makeSnippet(ch.Text, terms), ChunkID: ch.ID,
		})
	}
	return res, nil
}

// HybridSearch fuses lexical BM25 and semantic vector candidates, then reranks
// the top fused candidates.
func (e *Engine) HybridSearch(ctx context.Context, query string, opts HybridOptions) (HybridResult, error) {
	res := HybridResult{Query: query, Hits: []HybridHit{}}
	limit := opts.Limit
	if limit <= 0 {
		limit = 10
	}
	candidateLimit := opts.CandidateLimit
	if candidateLimit <= 0 {
		candidateLimit = 50
	}
	lex := e.SearchLexical(query, LexicalOptions{
		PathPrefix: opts.PathPrefix, Limit: candidateLimit,
		CuratedOnly: true, IncludeUncurated: opts.IncludeUncurated,
	})
	sem, err := e.SemanticSearch(ctx, query, SemanticOptions{
		PathPrefix: opts.PathPrefix, Limit: candidateLimit, IncludeUncurated: opts.IncludeUncurated,
	})
	if err != nil {
		return res, err
	}
	res.Embedding = sem.Model
	if e.reranker != nil {
		res.RerankModel = e.reranker.Model()
	}
	type candidate struct {
		chunkID     string
		lexRank     int
		semRank     int
		lexScore    float64
		semScore    float64
		rrf         float64
		rerankScore float64
	}
	cands := map[string]*candidate{}
	get := func(id string) *candidate {
		c := cands[id]
		if c == nil {
			c = &candidate{chunkID: id}
			cands[id] = c
		}
		return c
	}
	for i, h := range lex.Hits {
		c := get(h.ChunkID)
		c.lexRank = i + 1
		c.lexScore = h.Score
		c.rrf += 1.0 / (60.0 + float64(i+1))
	}
	for i, h := range sem.Hits {
		c := get(h.ChunkID)
		c.semRank = i + 1
		c.semScore = h.Score
		c.rrf += 1.0 / (60.0 + float64(i+1))
	}
	var list []*candidate
	for _, c := range cands {
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].rrf != list[j].rrf {
			return list[i].rrf > list[j].rrf
		}
		return list[i].chunkID < list[j].chunkID
	})
	res.Total = len(list)
	rerankLimit := limit * 4
	if rerankLimit < 20 {
		rerankLimit = 20
	}
	if rerankLimit > len(list) {
		rerankLimit = len(list)
	}
	if len(list) > rerankLimit {
		list = list[:rerankLimit]
	}
	if !opts.NoRerank && e.reranker != nil && len(list) > 0 {
		docs := make([]string, len(list))
		for i, c := range list {
			idx := e.chunkByID[c.chunkID]
			ch := e.chunks[idx]
			parts := []string{ch.Path}
			if len(ch.HeadingPath) > 0 {
				parts = append(parts, strings.Join(ch.HeadingPath, " > "))
			}
			parts = append(parts, ch.Text)
			docs[i] = strings.Join(parts, "\n")
		}
		scores, err := e.reranker.Rerank(ctx, query, docs)
		if err != nil {
			return res, err
		}
		if len(scores) != len(list) {
			return res, fmt.Errorf("reranker returned %d scores for %d candidates", len(scores), len(list))
		}
		for i, c := range list {
			c.rerankScore = scores[i]
		}
	}
	sort.Slice(list, func(i, j int) bool {
		si, sj := list[i].rrf, list[j].rrf
		if !opts.NoRerank {
			si = list[i].rerankScore + 0.05*list[i].rrf
			sj = list[j].rerankScore + 0.05*list[j].rrf
		}
		if si != sj {
			return si > sj
		}
		return list[i].chunkID < list[j].chunkID
	})
	if len(list) > limit {
		list = list[:limit]
	}
	terms := tokenize(query)
	for _, c := range list {
		idx := e.chunkByID[c.chunkID]
		ch := e.chunks[idx]
		score := c.rrf
		if !opts.NoRerank {
			score = c.rerankScore + 0.05*c.rrf
		}
		res.Hits = append(res.Hits, HybridHit{
			Path: ch.Path, Kind: ch.Kind, Language: ch.Language, Symbol: ch.Symbol,
			Heading: ch.Heading, HeadingPath: ch.HeadingPath,
			LineStart: ch.LineStart, LineEnd: ch.LineEnd,
			Score: score, LexicalScore: c.lexScore, SemanticScore: c.semScore,
			RerankScore: c.rerankScore, Snippet: makeSnippet(ch.Text, terms), ChunkID: ch.ID,
		})
	}
	return res, nil
}
