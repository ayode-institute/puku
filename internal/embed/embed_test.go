// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package embed

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHashEmbedderDeterministicAndNormalized(t *testing.T) {
	e := NewHashEmbedder(128)
	if e.Dim() != 128 || e.Model() == "" {
		t.Fatalf("unexpected model/dim: %s %d", e.Model(), e.Dim())
	}
	a, err := e.Embed(context.Background(), []string{"Alpha widget configuration", "alpha widget configuration"})
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 2 || len(a[0]) != 128 {
		t.Fatalf("vectors = %d dim=%d", len(a), len(a[0]))
	}
	for i := range a[0] {
		if a[0][i] != a[1][i] {
			t.Fatalf("embedding not deterministic at %d", i)
		}
	}
	var norm float64
	for _, v := range a[0] {
		norm += float64(v * v)
	}
	if math.Abs(math.Sqrt(norm)-1) > 1e-4 {
		t.Fatalf("vector not normalized: %f", math.Sqrt(norm))
	}
	sim := Cosine(a[0], a[1])
	if sim < 0.99 {
		t.Fatalf("identical text similarity = %f", sim)
	}
}

func TestLocalReranker(t *testing.T) {
	r := LocalReranker{}
	scores, err := r.Rerank(context.Background(), "widget configuration", []string{
		"widget configuration guide",
		"unrelated text",
		"configure the widget",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(scores) != 3 || scores[0] <= scores[1] || scores[0] <= scores[2] {
		t.Fatalf("scores = %v", scores)
	}
}

func TestHTTPEmbedder(t *testing.T) {
	var sawModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		sawModel = req.Model
		out := map[string]any{}
		var data []map[string]any
		for range req.Input {
			data = append(data, map[string]any{"embedding": []float32{0.5, 0.5}})
		}
		out["data"] = data
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	e := NewHTTPEmbedder(srv.URL, "local-embed")
	vecs, err := e.Embed(context.Background(), []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if sawModel != "local-embed" || len(vecs) != 2 || len(vecs[0]) != 2 || e.Dim() != 2 || e.Model() != "http:local-embed" {
		t.Fatalf("model=%s vecs=%v dim=%d", sawModel, vecs, e.Dim())
	}
}

func TestHTTPReranker(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query     string   `json:"query"`
			Documents []string `json:"documents"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{{"index": 1, "relevance_score": 0.9}, {"index": 0, "relevance_score": 0.1}},
		})
	}))
	defer srv.Close()
	r := NewHTTPReranker(srv.URL, "local-rerank")
	scores, err := r.Rerank(context.Background(), "q", []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(scores) != 2 || scores[0] != 0.1 || scores[1] != 0.9 {
		t.Fatalf("scores = %v", scores)
	}
}

func TestFromEnv(t *testing.T) {
	t.Setenv("PUKU_EMBEDDING_URL", "http://127.0.0.1:9/embed")
	t.Setenv("PUKU_EMBEDDING_MODEL", "m")
	t.Setenv("PUKU_RERANK_URL", "http://127.0.0.1:9/rerank")
	t.Setenv("PUKU_RERANK_MODEL", "r")
	if FromEnv().Model() != "http:m" {
		t.Fatalf("embedder = %s", FromEnv().Model())
	}
	if RerankerFromEnv().Model() != "http:r" {
		t.Fatalf("reranker = %s", RerankerFromEnv().Model())
	}
}
