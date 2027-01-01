// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package index builds, persists, and queries code-graph indexes.
package index

import (
	"errors"
	"time"

	"github.com/ayode-institute/puku/internal/graph"
)

const SchemaVersion = 4

var (
	ErrIndexExists = errors.New("index already exists")
	ErrNoIndex     = errors.New("index does not exist")
	ErrAmbiguous   = errors.New("symbol query is ambiguous")
	ErrNotFound    = errors.New("symbol not found")
)

// RawDecl is a declaration emitted by a language extractor.
type RawDecl struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Receiver string `json:"receiver,omitempty"`
	Line     int    `json:"line,omitempty"`
	Callable bool   `json:"callable,omitempty"`
}

// RawImport is an import, require, source, or module dependency.
type RawImport struct {
	Path  string   `json:"path"`
	Alias string   `json:"alias,omitempty"`
	Line  int      `json:"line,omitempty"`
	Names []string `json:"names,omitempty"`
}

// RawCall is a call site emitted by a language extractor.
type RawCall struct {
	Name         string `json:"name"`
	Receiver     string `json:"receiver,omitempty"`
	ReceiverType string `json:"receiver_type,omitempty"`
	Enclosing    string `json:"enclosing,omitempty"`
	Line         int    `json:"line,omitempty"`
}

// RawRef is a non-call symbol reference emitted by a language extractor.
type RawRef struct {
	Name         string `json:"name"`
	Receiver     string `json:"receiver,omitempty"`
	ReceiverType string `json:"receiver_type,omitempty"`
	Enclosing    string `json:"enclosing,omitempty"`
	Line         int    `json:"line,omitempty"`
}

// DocHeading is one Markdown heading.
type DocHeading struct {
	Title      string   `json:"title"`
	Level      int      `json:"level"`
	Line       int      `json:"line"`
	Slug       string   `json:"slug"`
	ParentLine int      `json:"parent_line,omitempty"`
	Path       []string `json:"path,omitempty"`
}

// DocLink is one Markdown link occurrence.
type DocLink struct {
	Target      string `json:"target"`
	Text        string `json:"text,omitempty"`
	Line        int    `json:"line,omitempty"`
	HeadingLine int    `json:"heading_line,omitempty"`
}

// DocChunk is one heading-aware searchable text chunk.
type DocChunk struct {
	ID          string   `json:"id"`
	Path        string   `json:"path"`
	Kind        string   `json:"kind,omitempty"`
	Language    string   `json:"language,omitempty"`
	Symbol      string   `json:"symbol,omitempty"`
	Heading     string   `json:"heading,omitempty"`
	HeadingPath []string `json:"heading_path,omitempty"`
	LineStart   int      `json:"line_start"`
	LineEnd     int      `json:"line_end"`
	Text        string   `json:"text"`
}

// Config is the repository-local curation configuration.
type Config struct {
	CuratedPaths []string `json:"curated_paths,omitempty"`
	ExcludePaths []string `json:"exclude_paths,omitempty"`
}

// DocInfo is the document extraction for one file.
type DocInfo struct {
	Headings []DocHeading `json:"headings,omitempty"`
	Links    []DocLink    `json:"links,omitempty"`
	Chunks   []DocChunk   `json:"chunks,omitempty"`
}

// Extraction is the per-file language extraction result stored for refresh.
type Extraction struct {
	Language   string      `json:"language"`
	Package    string      `json:"package,omitempty"`
	Imports    []RawImport `json:"imports,omitempty"`
	Decls      []RawDecl   `json:"decls,omitempty"`
	Calls      []RawCall   `json:"calls,omitempty"`
	Refs       []RawRef    `json:"refs,omitempty"`
	Doc        *DocInfo    `json:"doc,omitempty"`
	CodeChunks []DocChunk  `json:"code_chunks,omitempty"`
}

// FileEntry stores one file's content hash and extraction.
type FileEntry struct {
	SHA256     string     `json:"sha256"`
	Size       int64      `json:"size"`
	Extraction Extraction `json:"extraction"`
}

// Index is the complete persisted index for one worktree.
type Index struct {
	SchemaVersion  int                  `json:"schema_version"`
	Root           string               `json:"root"`
	BuiltAt        time.Time            `json:"built_at"`
	BuiltAtCommit  string               `json:"built_at_commit,omitempty"`
	Dirty          bool                 `json:"dirty,omitempty"`
	ModulePath     string               `json:"module_path,omitempty"`
	Config         Config               `json:"config,omitempty"`
	Files          map[string]FileEntry `json:"files"`
	Graph          graph.Graph          `json:"graph"`
	Chunks         []DocChunk           `json:"-"`
	EmbeddingModel string               `json:"embedding_model,omitempty"`
	EmbeddingDim   int                  `json:"embedding_dim,omitempty"`
	VectorCount    int                  `json:"-"`
	Vectors        map[string][]float32 `json:"-"`
	Warnings       []string             `json:"warnings,omitempty"`
}

// IndexMeta is the small metadata component persisted beside the graph and
// search payloads. Status and readiness read only this component so they never
// decode the large index bodies.
type IndexMeta struct {
	SchemaVersion  int       `json:"schema_version"`
	Root           string    `json:"root"`
	BuiltAt        time.Time `json:"built_at"`
	BuiltAtCommit  string    `json:"built_at_commit,omitempty"`
	Dirty          bool      `json:"dirty,omitempty"`
	ModulePath     string    `json:"module_path,omitempty"`
	Config         Config    `json:"config,omitempty"`
	EmbeddingModel string    `json:"embedding_model,omitempty"`
	EmbeddingDim   int       `json:"embedding_dim,omitempty"`
	Warnings       []string  `json:"warnings,omitempty"`
	Files          int       `json:"files"`
	Nodes          int       `json:"nodes"`
	Edges          int       `json:"edges"`
	Docs           int       `json:"docs"`
	Chunks         int       `json:"chunks"`
	Vectors        int       `json:"vectors"`
}

// UpdateStats reports what a build or refresh changed.
type UpdateStats struct {
	Root           string `json:"root"`
	IndexPath      string `json:"index_path"`
	Files          int    `json:"files"`
	Added          int    `json:"added"`
	Changed        int    `json:"changed"`
	Removed        int    `json:"removed"`
	Unchanged      int    `json:"unchanged"`
	Nodes          int    `json:"nodes"`
	Edges          int    `json:"edges"`
	Docs           int    `json:"docs"`
	Chunks         int    `json:"chunks"`
	Vectors        int    `json:"vectors"`
	EmbeddingModel string `json:"embedding_model,omitempty"`
	Warnings       int    `json:"warnings"`
	Mode           string `json:"mode"`
}

// Status describes index presence and freshness.
type StatusInfo struct {
	Root           string `json:"root"`
	IndexPath      string `json:"index_path"`
	IndexBytes     int64  `json:"index_bytes,omitempty"`
	Exists         bool   `json:"exists"`
	SchemaVersion  int    `json:"schema_version,omitempty"`
	BuiltAt        string `json:"built_at,omitempty"`
	BuiltAtCommit  string `json:"built_at_commit,omitempty"`
	CurrentCommit  string `json:"current_commit,omitempty"`
	Dirty          bool   `json:"dirty,omitempty"`
	Stale          bool   `json:"stale,omitempty"`
	Files          int    `json:"files,omitempty"`
	Nodes          int    `json:"nodes,omitempty"`
	Edges          int    `json:"edges,omitempty"`
	Docs           int    `json:"docs,omitempty"`
	Chunks         int    `json:"chunks,omitempty"`
	Vectors        int    `json:"vectors,omitempty"`
	EmbeddingModel string `json:"embedding_model,omitempty"`
	Warnings       int    `json:"warnings,omitempty"`
}

// Hit is one traversal result with the edge that led to it.
type Hit struct {
	Node      graph.Node `json:"node"`
	Depth     int        `json:"depth"`
	Relation  string     `json:"relation"`
	ViaFile   string     `json:"via_file,omitempty"`
	ViaLine   int        `json:"via_line,omitempty"`
	Direction string     `json:"direction,omitempty"`
}

// NeighborResult is a traversal from a resolved seed.
type NeighborResult struct {
	Query     string     `json:"query"`
	Seed      graph.Node `json:"seed"`
	Relations []string   `json:"relations"`
	Depth     int        `json:"depth"`
	Hits      []Hit      `json:"hits"`
}

// SymbolResult is symbol search output.
type SymbolResult struct {
	Query   string       `json:"query"`
	Matches []graph.Node `json:"matches"`
}

// ExplainResult describes one node and its immediate edges.
type ExplainResult struct {
	Query    string        `json:"query"`
	Node     graph.Node    `json:"node"`
	Incoming []ExplainEdge `json:"incoming"`
	Outgoing []ExplainEdge `json:"outgoing"`
}

// ExplainEdge is one edge incident to a node with the other endpoint's label.
type ExplainEdge struct {
	Node     graph.Node `json:"node"`
	Relation string     `json:"relation"`
	File     string     `json:"file,omitempty"`
	Line     int        `json:"line,omitempty"`
}

// PathStep is one node/edge in a shortest path.
type PathStep struct {
	Node     graph.Node `json:"node"`
	Relation string     `json:"relation,omitempty"`
	File     string     `json:"file,omitempty"`
	Line     int        `json:"line,omitempty"`
}

// PathResult is a shortest path between two nodes.
type PathResult struct {
	From  string     `json:"from"`
	To    string     `json:"to"`
	Found bool       `json:"found"`
	Steps []PathStep `json:"steps,omitempty"`
}

// Options controls index operations.
type Options struct {
	Home string
	Root string
}

// ExactOptions controls literal substring search.
type ExactOptions struct {
	PathPrefix    string `json:"path_prefix,omitempty"`
	CaseSensitive bool   `json:"case_sensitive,omitempty"`
	Limit         int    `json:"limit,omitempty"`
	All           bool   `json:"all,omitempty"`
}

// ExactHit is one literal occurrence.
type ExactHit struct {
	Path        string   `json:"path"`
	Kind        string   `json:"kind,omitempty"`
	Language    string   `json:"language,omitempty"`
	Symbol      string   `json:"symbol,omitempty"`
	Heading     string   `json:"heading,omitempty"`
	HeadingPath []string `json:"heading_path,omitempty"`
	Line        int      `json:"line"`
	Column      int      `json:"column"`
	Match       string   `json:"match"`
	Snippet     string   `json:"snippet"`
	ChunkID     string   `json:"chunk_id,omitempty"`
}

// ExactResult is literal search output.
type ExactResult struct {
	Query         string     `json:"query"`
	CaseSensitive bool       `json:"case_sensitive"`
	Limit         int        `json:"limit"`
	MaxLimit      int        `json:"max_limit"`
	Total         int        `json:"total"`
	Returned      int        `json:"returned"`
	Truncated     bool       `json:"truncated,omitempty"`
	Hits          []ExactHit `json:"hits"`
}

// LexicalOptions controls BM25 lexical search.
type LexicalOptions struct {
	PathPrefix       string `json:"path_prefix,omitempty"`
	Limit            int    `json:"limit,omitempty"`
	CuratedOnly      bool   `json:"curated_only,omitempty"`
	IncludeUncurated bool   `json:"include_uncurated,omitempty"`
}

// LexicalHit is one ranked chunk match.
type LexicalHit struct {
	Path        string   `json:"path"`
	Kind        string   `json:"kind,omitempty"`
	Language    string   `json:"language,omitempty"`
	Symbol      string   `json:"symbol,omitempty"`
	Heading     string   `json:"heading,omitempty"`
	HeadingPath []string `json:"heading_path,omitempty"`
	LineStart   int      `json:"line_start"`
	LineEnd     int      `json:"line_end"`
	Score       float64  `json:"score"`
	Snippet     string   `json:"snippet"`
	ChunkID     string   `json:"chunk_id,omitempty"`
}

// LexicalResult is lexical search output.
type LexicalResult struct {
	Query string       `json:"query"`
	Terms []string     `json:"terms"`
	Total int          `json:"total"`
	Hits  []LexicalHit `json:"hits"`
}

// HeadingInfo describes one heading in a document outline.
type HeadingInfo struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Level int    `json:"level,omitempty"`
	Line  int    `json:"line,omitempty"`
}

// DocLinkInfo describes one outgoing or incoming document link.
type DocLinkInfo struct {
	TargetID    string `json:"target_id"`
	TargetLabel string `json:"target_label"`
	TargetFile  string `json:"target_file,omitempty"`
	Relation    string `json:"relation"`
	Line        int    `json:"line,omitempty"`
	Direction   string `json:"direction,omitempty"`
}

// DocStructure describes a document's headings and link relationships.
type DocStructure struct {
	Query         string        `json:"query"`
	File          graph.Node    `json:"file"`
	Headings      []HeadingInfo `json:"headings"`
	OutgoingLinks []DocLinkInfo `json:"outgoing_links"`
	IncomingLinks []DocLinkInfo `json:"incoming_links"`
}

// SemanticOptions controls vector search.
type SemanticOptions struct {
	PathPrefix       string `json:"path_prefix,omitempty"`
	Limit            int    `json:"limit,omitempty"`
	IncludeUncurated bool   `json:"include_uncurated,omitempty"`
}

// SemanticHit is one ranked vector match.
type SemanticHit struct {
	Path        string   `json:"path"`
	Kind        string   `json:"kind,omitempty"`
	Language    string   `json:"language,omitempty"`
	Symbol      string   `json:"symbol,omitempty"`
	Heading     string   `json:"heading,omitempty"`
	HeadingPath []string `json:"heading_path,omitempty"`
	LineStart   int      `json:"line_start"`
	LineEnd     int      `json:"line_end"`
	Score       float64  `json:"score"`
	Snippet     string   `json:"snippet"`
	ChunkID     string   `json:"chunk_id,omitempty"`
}

// SemanticResult is semantic search output.
type SemanticResult struct {
	Query string        `json:"query"`
	Model string        `json:"model,omitempty"`
	Total int           `json:"total"`
	Hits  []SemanticHit `json:"hits"`
}

// HybridOptions controls lexical + semantic + rerank search.
type HybridOptions struct {
	PathPrefix       string `json:"path_prefix,omitempty"`
	Limit            int    `json:"limit,omitempty"`
	CandidateLimit   int    `json:"candidate_limit,omitempty"`
	IncludeUncurated bool   `json:"include_uncurated,omitempty"`
	NoRerank         bool   `json:"no_rerank,omitempty"`
}

// HybridHit is one fused and reranked hit.
type HybridHit struct {
	Path          string   `json:"path"`
	Kind          string   `json:"kind,omitempty"`
	Language      string   `json:"language,omitempty"`
	Symbol        string   `json:"symbol,omitempty"`
	Heading       string   `json:"heading,omitempty"`
	HeadingPath   []string `json:"heading_path,omitempty"`
	LineStart     int      `json:"line_start"`
	LineEnd       int      `json:"line_end"`
	Score         float64  `json:"score"`
	LexicalScore  float64  `json:"lexical_score,omitempty"`
	SemanticScore float64  `json:"semantic_score,omitempty"`
	RerankScore   float64  `json:"rerank_score,omitempty"`
	Snippet       string   `json:"snippet"`
	ChunkID       string   `json:"chunk_id,omitempty"`
}

// HybridResult is hybrid search output.
type HybridResult struct {
	Query       string      `json:"query"`
	Embedding   string      `json:"embedding_model,omitempty"`
	RerankModel string      `json:"rerank_model,omitempty"`
	Total       int         `json:"total"`
	Hits        []HybridHit `json:"hits"`
}
