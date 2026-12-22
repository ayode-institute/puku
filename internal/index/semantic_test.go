// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package index

import (
	"context"
	"strings"
	"testing"
)

func semanticFixture() map[string]string {
	return map[string]string{
		".puku.json": `{"curated_paths":["docs/public.md","src/"],"exclude_paths":["docs/private/"]}`,
		"docs/public.md": `# Public Guide

Widget configuration guide with alpha tokens.

## Details

Widget settings and options.
`,
		"docs/private/skip.md": `# Private Notes

Secret widget configuration that should not be curated.
`,
		"src/app.go": `package app

func ConfigureWidget() {
	// widget configuration code
}

func helper() {}
`,
	}
}

func TestCodeChunksAndCuratedSemanticHybrid(t *testing.T) {
	root := t.TempDir()
	_, eng, stats := buildTestIndex(t, root, semanticFixture())
	if stats.Vectors == 0 || stats.EmbeddingModel == "" {
		t.Fatalf("stats vectors=%d model=%q", stats.Vectors, stats.EmbeddingModel)
	}
	// Code chunks exist and lexical/exact search can see them.
	foundCode := false
	for _, ch := range eng.chunks {
		if ch.Path == "src/app.go" && ch.Kind == "code" && strings.Contains(ch.Symbol, "ConfigureWidget") {
			foundCode = true
			break
		}
	}
	if !foundCode {
		t.Fatalf("code chunk for ConfigureWidget missing")
	}
	lex := eng.SearchLexical("widget configuration", LexicalOptions{})
	if len(lex.Hits) == 0 {
		t.Fatalf("lexical over code/docs returned no hits")
	}
	// Semantic search excludes uncurated paths by default.
	sem, err := eng.SemanticSearch(context.Background(), "widget configuration", SemanticOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(sem.Hits) == 0 {
		t.Fatalf("semantic returned no hits")
	}
	for _, h := range sem.Hits {
		if strings.HasPrefix(h.Path, "docs/private/") {
			t.Fatalf("semantic leaked uncurated path: %+v", h)
		}
	}
	semAll, err := eng.SemanticSearch(context.Background(), "secret widget configuration", SemanticOptions{IncludeUncurated: true})
	if err != nil {
		t.Fatal(err)
	}
	hasPrivate := false
	for _, h := range semAll.Hits {
		if strings.HasPrefix(h.Path, "docs/private/") {
			hasPrivate = true
		}
	}
	if !hasPrivate {
		t.Fatalf("include_uncurated did not return private path: %+v", semAll.Hits)
	}
	// Hybrid search uses lexical + semantic + local rerank and respects curation.
	hyb, err := eng.HybridSearch(context.Background(), "widget configuration", HybridOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(hyb.Hits) == 0 || hyb.Embedding == "" || hyb.RerankModel == "" {
		t.Fatalf("hybrid result = %+v", hyb)
	}
	for _, h := range hyb.Hits {
		if strings.HasPrefix(h.Path, "docs/private/") {
			t.Fatalf("hybrid leaked uncurated path: %+v", h)
		}
	}
	if hyb.Hits[0].Kind == "" || hyb.Hits[0].ChunkID == "" {
		t.Fatalf("hybrid hit missing metadata: %+v", hyb.Hits[0])
	}
	hybNo, err := eng.HybridSearch(context.Background(), "widget configuration", HybridOptions{NoRerank: true, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(hybNo.Hits) == 0 || len(hybNo.Hits) > 2 {
		t.Fatalf("hybrid no-rerank = %+v", hybNo)
	}
	// Path prefix restricts both.
	semPrefix, err := eng.SemanticSearch(context.Background(), "widget", SemanticOptions{PathPrefix: "src", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(semPrefix.Hits) != 1 || semPrefix.Hits[0].Path != "src/app.go" {
		t.Fatalf("semantic prefix = %+v", semPrefix.Hits)
	}
}

func TestSemanticModelMismatch(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	writeTestFiles(t, root, map[string]string{"a.md": "# A\n\ntext\n"})
	if _, err := Build(Options{Home: home, Root: root}); err != nil {
		t.Fatal(err)
	}
	idx, err := LoadIndex(home, root)
	if err != nil {
		t.Fatal(err)
	}
	idx.EmbeddingModel = "other-model"
	eng := NewEngine(idx)
	if _, err := eng.SemanticSearch(context.Background(), "text", SemanticOptions{}); err == nil {
		t.Fatalf("expected model mismatch error")
	}
}

func TestRefreshReusesVectors(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	writeTestFiles(t, root, map[string]string{"a.md": "# A\n\nwidget alpha\n", "b.md": "# B\n\nwidget beta\n"})
	if _, err := Build(Options{Home: home, Root: root}); err != nil {
		t.Fatal(err)
	}
	writeTestFiles(t, root, map[string]string{"a.md": "# A\n\nwidget alpha changed\n"})
	stats, err := Refresh(Options{Home: home, Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Vectors != 2 {
		t.Fatalf("refresh vectors = %d, want 2", stats.Vectors)
	}
	st, err := Status(Options{Home: home, Root: root})
	if err != nil || st.Vectors != 2 || st.EmbeddingModel == "" {
		t.Fatalf("status after refresh = %+v err=%v", st, err)
	}
	idx, err := LoadIndex(home, root)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(idx)
	res, err := eng.SemanticSearch(context.Background(), "changed", SemanticOptions{})
	if err != nil || len(res.Hits) == 0 {
		t.Fatalf("semantic after refresh = %+v err=%v", res, err)
	}
}
