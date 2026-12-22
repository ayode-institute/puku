// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package embed provides local embedding and reranking providers.
package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Embedder converts text into normalized vectors.
type Embedder interface {
	Model() string
	// Dim returns the vector dimension once known; HTTP providers may return 0
	// before the first Embed call.
	Dim() int
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// Reranker scores candidate documents for a query.
type Reranker interface {
	Model() string
	Rerank(ctx context.Context, query string, docs []string) ([]float64, error)
}

// HashEmbedder is a deterministic local feature-hashing embedder.
type HashEmbedder struct {
	dim int
}

// NewHashEmbedder creates a deterministic local hashed embedder.
func NewHashEmbedder(dim int) *HashEmbedder {
	if dim <= 0 {
		dim = 256
	}
	return &HashEmbedder{dim: dim}
}

func (h *HashEmbedder) Model() string { return fmt.Sprintf("local-hash-v1:%d", h.dim) }
func (h *HashEmbedder) Dim() int      { return h.dim }

func (h *HashEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, text := range texts {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
		out[i] = hashVector(text, h.dim)
	}
	return out, nil
}

func hashVector(text string, dim int) []float32 {
	vec := make([]float64, dim)
	terms := Tokenize(text)
	addFeature := func(feature string, weight float64) {
		if feature == "" {
			return
		}
		h := fnv.New64a()
		_, _ = h.Write([]byte(feature))
		sum := h.Sum64()
		bucket := int(sum % uint64(dim))
		sign := 1.0
		if sum&(1<<63) != 0 {
			sign = -1.0
		}
		vec[bucket] += sign * weight
	}
	for i, term := range terms {
		addFeature("t:"+term, 1.0)
		if len(term) >= 4 {
			for j := 0; j+3 <= len(term); j++ {
				addFeature("g:"+term[j:j+3], 0.25)
			}
		}
		if i+1 < len(terms) {
			addFeature("b:"+term+" "+terms[i+1], 0.5)
		}
	}
	var norm float64
	for _, v := range vec {
		norm += v * v
	}
	norm = math.Sqrt(norm)
	out := make([]float32, dim)
	if norm > 0 {
		for i, v := range vec {
			out[i] = float32(v / norm)
		}
	}
	return out
}

// Tokenize lowercases text and splits on non-alphanumeric and camel-case
// boundaries.
func Tokenize(s string) []string {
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

// Cosine computes cosine similarity between two vectors.
func Cosine(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		x, y := float64(a[i]), float64(b[i])
		dot += x * y
		na += x * x
		nb += y * y
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}

// HTTPEmbedder calls a local OpenAI-compatible embeddings endpoint.
type HTTPEmbedder struct {
	url    string
	model  string
	client *http.Client
	mu     sync.Mutex
	dim    int
}

// NewHTTPEmbedder creates a local HTTP embeddings client.
func NewHTTPEmbedder(url, model string) *HTTPEmbedder {
	if strings.TrimSpace(model) == "" {
		model = "default"
	}
	return &HTTPEmbedder{
		url: url, model: model,
		client: &http.Client{Timeout: 60 * time.Second},
	}
}

func (h *HTTPEmbedder) Model() string { return "http:" + h.model }

func (h *HTTPEmbedder) Dim() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.dim
}

func (h *HTTPEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	body, err := json.Marshal(map[string]any{"model": h.model, "input": texts})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("embedding endpoint status %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var parsed struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
		Embeddings [][]float32 `json:"embeddings"`
		Embedding  []float32   `json:"embedding"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, err
	}
	var out [][]float32
	switch {
	case len(parsed.Data) > 0:
		for _, d := range parsed.Data {
			out = append(out, d.Embedding)
		}
	case len(parsed.Embeddings) > 0:
		out = parsed.Embeddings
	case len(parsed.Embedding) > 0 && len(texts) == 1:
		out = [][]float32{parsed.Embedding}
	}
	if len(out) != len(texts) {
		return nil, fmt.Errorf("embedding endpoint returned %d vectors for %d inputs", len(out), len(texts))
	}
	dim := len(out[0])
	if dim == 0 {
		return nil, fmt.Errorf("embedding endpoint returned empty vectors")
	}
	for _, v := range out {
		if len(v) != dim {
			return nil, fmt.Errorf("embedding endpoint returned inconsistent dimensions")
		}
	}
	h.mu.Lock()
	h.dim = dim
	h.mu.Unlock()
	return out, nil
}

// LocalReranker is a deterministic local overlap/phrase reranker.
type LocalReranker struct{}

func (LocalReranker) Model() string { return "local-overlap-v1" }

func (LocalReranker) Rerank(ctx context.Context, query string, docs []string) ([]float64, error) {
	qTerms := Tokenize(query)
	unique := map[string]bool{}
	for _, t := range qTerms {
		unique[t] = true
	}
	if len(unique) == 0 {
		return make([]float64, len(docs)), nil
	}
	lowerQuery := strings.ToLower(strings.TrimSpace(query))
	scores := make([]float64, len(docs))
	for i, doc := range docs {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
		docTerms := Tokenize(doc)
		docSet := map[string]bool{}
		for _, t := range docTerms {
			docSet[t] = true
		}
		matched := 0
		for term := range unique {
			if docSet[term] {
				matched++
			}
		}
		overlap := float64(matched) / float64(len(unique))
		phrase := 0.0
		if lowerQuery != "" && strings.Contains(strings.ToLower(doc), lowerQuery) {
			phrase = 1.0
		}
		scores[i] = 0.75*overlap + 0.25*phrase
	}
	return scores, nil
}

// HTTPReranker calls a local reranking endpoint.
type HTTPReranker struct {
	url    string
	model  string
	client *http.Client
}

// NewHTTPReranker creates a local HTTP reranker client.
func NewHTTPReranker(url, model string) *HTTPReranker {
	if strings.TrimSpace(model) == "" {
		model = "default"
	}
	return &HTTPReranker{
		url: url, model: model,
		client: &http.Client{Timeout: 60 * time.Second},
	}
}

func (h *HTTPReranker) Model() string { return "http:" + h.model }

func (h *HTTPReranker) Rerank(ctx context.Context, query string, docs []string) ([]float64, error) {
	if len(docs) == 0 {
		return nil, nil
	}
	body, err := json.Marshal(map[string]any{"model": h.model, "query": query, "documents": docs})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("rerank endpoint status %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var parsed struct {
		Results []struct {
			Index int      `json:"index"`
			Score *float64 `json:"relevance_score"`
			Alt   *float64 `json:"score"`
		} `json:"results"`
		Scores []float64 `json:"scores"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, err
	}
	scores := make([]float64, len(docs))
	if len(parsed.Results) > 0 {
		for _, r := range parsed.Results {
			if r.Index < 0 || r.Index >= len(scores) {
				continue
			}
			switch {
			case r.Score != nil:
				scores[r.Index] = *r.Score
			case r.Alt != nil:
				scores[r.Index] = *r.Alt
			}
		}
		return scores, nil
	}
	if len(parsed.Scores) == len(docs) {
		copy(scores, parsed.Scores)
		return scores, nil
	}
	return nil, fmt.Errorf("rerank endpoint returned neither matching results nor scores")
}

// FromEnv selects the configured local embedder.
func FromEnv() Embedder {
	if url := strings.TrimSpace(os.Getenv("PUKU_EMBEDDING_URL")); url != "" {
		return NewHTTPEmbedder(url, os.Getenv("PUKU_EMBEDDING_MODEL"))
	}
	return NewHashEmbedder(256)
}

// RerankerFromEnv selects the configured local reranker.
func RerankerFromEnv() Reranker {
	if url := strings.TrimSpace(os.Getenv("PUKU_RERANK_URL")); url != "" {
		return NewHTTPReranker(url, os.Getenv("PUKU_RERANK_MODEL"))
	}
	return LocalReranker{}
}
