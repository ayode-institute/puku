// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package index

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func docFixture() map[string]string {
	return map[string]string{
		"docs/guide.md": `# Guide

Intro text about alpha widgets. See [API](api.md#usage).

## Usage

Use foo_bar to configure a widget.

### Details

The widget has identifier dynamic-api-content.

` + "```md" + `
# Not a heading
[Not a link](missing.md)
` + "```" + `

## Links

[API root](api.md) and [external](https://example.com).
`,
		"docs/api.md": `# API

Back to [Guide](guide.md#usage).

## Usage

API usage mentions widget configuration.
`,
		"docs/plain.txt": `plain notes about widget maintenance
second line
`,
	}
}

func TestMarkdownStructureAndLinks(t *testing.T) {
	root := t.TempDir()
	_, eng, stats := buildTestIndex(t, root, docFixture())
	if stats.Warnings != 0 {
		t.Fatalf("warnings = %d", stats.Warnings)
	}
	if stats.Docs != 3 || stats.Chunks == 0 {
		t.Fatalf("stats docs=%d chunks=%d", stats.Docs, stats.Chunks)
	}
	structure, err := eng.Structure("docs/guide.md")
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, h := range structure.Headings {
		titles = append(titles, h.Title)
	}
	wantTitles := []string{"Guide", "Usage", "Details", "Links"}
	if strings.Join(titles, "|") != strings.Join(wantTitles, "|") {
		t.Fatalf("headings = %v, want %v", titles, wantTitles)
	}
	if len(structure.OutgoingLinks) < 2 {
		t.Fatalf("outgoing links = %+v", structure.OutgoingLinks)
	}
	foundAnchor := false
	for _, l := range structure.OutgoingLinks {
		if strings.HasPrefix(l.TargetID, "heading:docs/api.md#") {
			foundAnchor = true
		}
		if strings.Contains(l.TargetLabel, "example.com") {
			t.Fatalf("external link should not be indexed: %+v", l)
		}
	}
	if !foundAnchor {
		t.Fatalf("missing heading anchor link: %+v", structure.OutgoingLinks)
	}
	apiStructure, err := eng.Structure("docs/api.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(apiStructure.IncomingLinks) == 0 {
		t.Fatalf("api.md missing incoming link")
	}
	related, err := eng.Related("docs/guide.md", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(related, "docs/api.md") {
		t.Fatalf("related(guide) = %+v", related.Hits)
	}
	related, err = eng.Related("docs/api.md", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(related, "docs/guide.md") {
		t.Fatalf("related(api) = %+v", related.Hits)
	}
}

func hasHitLabel(res NeighborResult, label string) bool {
	for _, h := range res.Hits {
		if h.Node.Label == label || h.Node.File == label {
			return true
		}
	}
	return false
}

func TestExactSearch(t *testing.T) {
	root := t.TempDir()
	_, eng, _ := buildTestIndex(t, root, docFixture())
	res := eng.SearchExact("widget", ExactOptions{})
	if res.Total < 3 || len(res.Hits) < 3 {
		t.Fatalf("exact widget total=%d hits=%d", res.Total, len(res.Hits))
	}
	for _, h := range res.Hits {
		if h.Line < 1 || h.Column < 1 || h.Snippet == "" || h.Path == "" {
			t.Fatalf("incomplete exact hit: %+v", h)
		}
	}
	// Exact identifier and heading path.
	res = eng.SearchExact("dynamic-api-content", ExactOptions{CaseSensitive: true})
	if len(res.Hits) != 1 {
		t.Fatalf("identifier hits = %+v", res.Hits)
	}
	if res.Hits[0].Path != "docs/guide.md" || strings.Join(res.Hits[0].HeadingPath, ">") != "Guide>Usage>Details" {
		t.Fatalf("identifier hit = %+v", res.Hits[0])
	}
	// Case sensitivity.
	resUpper := eng.SearchExact("Widget", ExactOptions{CaseSensitive: true})
	if resUpper.Total != 0 {
		t.Fatalf("case-sensitive Widget hits = %+v", resUpper.Hits)
	}
	resLower := eng.SearchExact("Widget", ExactOptions{CaseSensitive: false})
	if resLower.Total == 0 {
		t.Fatalf("case-insensitive Widget found nothing")
	}
	// Path prefix filter.
	resPrefix := eng.SearchExact("widget", ExactOptions{PathPrefix: "docs/api.md"})
	if resPrefix.Total == 0 {
		t.Fatalf("path prefix exact search found nothing")
	}
	for _, h := range resPrefix.Hits {
		if h.Path != "docs/api.md" {
			t.Fatalf("path prefix leak: %+v", h)
		}
	}
	// Limit and truncation.
	resLimit := eng.SearchExact("widget", ExactOptions{Limit: 1})
	if len(resLimit.Hits) != 1 || !resLimit.Truncated || resLimit.Total <= 1 {
		t.Fatalf("limit result = %+v", resLimit)
	}
	// Fenced link must not become a document link.
	structure, err := eng.Structure("docs/guide.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range structure.OutgoingLinks {
		if strings.Contains(l.TargetLabel, "missing.md") {
			t.Fatalf("fenced link was indexed: %+v", l)
		}
	}
}

func TestLexicalSearch(t *testing.T) {
	root := t.TempDir()
	_, eng, _ := buildTestIndex(t, root, docFixture())
	res := eng.SearchLexical("alpha widgets", LexicalOptions{})
	if len(res.Hits) == 0 {
		t.Fatalf("lexical search returned no hits")
	}
	if res.Hits[0].Path != "docs/guide.md" || res.Hits[0].Snippet == "" {
		t.Fatalf("top lexical hit = %+v", res.Hits[0])
	}
	if len(res.Terms) != 2 {
		t.Fatalf("terms = %v", res.Terms)
	}
	// Identifier components tokenize and match.
	res = eng.SearchLexical("dynamic api content", LexicalOptions{})
	if len(res.Hits) == 0 || res.Hits[0].Path != "docs/guide.md" {
		t.Fatalf("component lexical search = %+v", res.Hits)
	}
	// Path prefix filter.
	res = eng.SearchLexical("widget", LexicalOptions{PathPrefix: "docs", Limit: 2})
	if len(res.Hits) == 0 || len(res.Hits) > 2 {
		t.Fatalf("path prefix lexical = %+v", res.Hits)
	}
	for _, h := range res.Hits {
		if !strings.HasPrefix(h.Path, "docs/") {
			t.Fatalf("path prefix leak: %+v", h)
		}
	}
	// No terms.
	res = eng.SearchLexical("   ", LexicalOptions{})
	if len(res.Hits) != 0 {
		t.Fatalf("empty query hits = %+v", res.Hits)
	}
}

func TestDocRefreshUpdatesChunksAndLinks(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	writeTestFiles(t, root, docFixture())
	if _, err := Build(Options{Home: home, Root: root}); err != nil {
		t.Fatal(err)
	}
	// Change guide, remove api, add new doc.
	writeTestFiles(t, root, map[string]string{
		"docs/guide.md": "# Guide\n\nFresh gamma token only.\n",
		"docs/new.md":   "# New\n\nLinks to [Guide](guide.md).\n",
	})
	if err := os.Remove(filepath.Join(root, "docs", "api.md")); err != nil {
		t.Fatal(err)
	}
	stats, err := Refresh(Options{Home: home, Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Added != 1 || stats.Changed != 1 || stats.Removed != 1 {
		t.Fatalf("refresh stats = %+v", stats)
	}
	idx, err := LoadIndex(home, root)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(idx)
	if res := eng.SearchExact("gamma", ExactOptions{}); res.Total != 1 {
		t.Fatalf("fresh gamma hits = %+v", res.Hits)
	}
	if res := eng.SearchExact("dynamic-api-content", ExactOptions{}); res.Total != 0 {
		t.Fatalf("stale content still present: %+v", res.Hits)
	}
	if _, err := eng.Structure("docs/api.md"); err == nil {
		t.Fatalf("removed doc still resolves")
	}
	related, err := eng.Related("docs/new.md", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !hasHitLabel(related, "docs/guide.md") {
		t.Fatalf("new link missing: %+v", related.Hits)
	}
}

func TestExactSearchLimitsCapAndMetadata(t *testing.T) {
	root := t.TempDir()
	_, eng, _ := buildTestIndex(t, root, map[string]string{
		"docs/big.txt": strings.Repeat("needle line\n", 1200),
	})
	def := eng.SearchExact("needle", ExactOptions{})
	if def.Total != 1200 || def.Returned != 50 || len(def.Hits) != 50 {
		t.Fatalf("default total=%d returned=%d hits=%d", def.Total, def.Returned, len(def.Hits))
	}
	if def.Limit != DefaultExactLimit || def.MaxLimit != MaxExactLimit || !def.Truncated {
		t.Fatalf("default metadata = %+v", def)
	}
	all := eng.SearchExact("needle", ExactOptions{All: true})
	if all.Total != 1200 || all.Returned != MaxExactLimit || len(all.Hits) != MaxExactLimit {
		t.Fatalf("all total=%d returned=%d hits=%d", all.Total, all.Returned, len(all.Hits))
	}
	if all.Limit != MaxExactLimit || all.MaxLimit != MaxExactLimit || !all.Truncated {
		t.Fatalf("all metadata = %+v", all)
	}
	clamped := eng.SearchExact("needle", ExactOptions{Limit: 5000})
	if clamped.Limit != MaxExactLimit || clamped.Returned != MaxExactLimit || len(clamped.Hits) != MaxExactLimit {
		t.Fatalf("clamped metadata = %+v", clamped)
	}
	small := eng.SearchExact("needle", ExactOptions{Limit: 3})
	if small.Limit != 3 || small.Returned != 3 || len(small.Hits) != 3 || !small.Truncated || small.Total != 1200 {
		t.Fatalf("small metadata = %+v", small)
	}
	none := eng.SearchExact("absent-token", ExactOptions{})
	if none.Total != 0 || none.Returned != 0 || none.Truncated || none.Limit != DefaultExactLimit {
		t.Fatalf("empty result = %+v", none)
	}
}
