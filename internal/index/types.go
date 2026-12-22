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

const SchemaVersion = 1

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

// Extraction is the per-file language extraction result stored for refresh.
type Extraction struct {
	Language string      `json:"language"`
	Package  string      `json:"package,omitempty"`
	Imports  []RawImport `json:"imports,omitempty"`
	Decls    []RawDecl   `json:"decls,omitempty"`
	Calls    []RawCall   `json:"calls,omitempty"`
	Refs     []RawRef    `json:"refs,omitempty"`
}

// FileEntry stores one file's content hash and extraction.
type FileEntry struct {
	SHA256     string     `json:"sha256"`
	Size       int64      `json:"size"`
	Extraction Extraction `json:"extraction"`
}

// Index is the complete persisted index for one worktree.
type Index struct {
	SchemaVersion int                  `json:"schema_version"`
	Root          string               `json:"root"`
	BuiltAt       time.Time            `json:"built_at"`
	BuiltAtCommit string               `json:"built_at_commit,omitempty"`
	Dirty         bool                 `json:"dirty,omitempty"`
	ModulePath    string               `json:"module_path,omitempty"`
	Files         map[string]FileEntry `json:"files"`
	Graph         graph.Graph          `json:"graph"`
	Warnings      []string             `json:"warnings,omitempty"`
}

// UpdateStats reports what a build or refresh changed.
type UpdateStats struct {
	Root      string `json:"root"`
	IndexPath string `json:"index_path"`
	Files     int    `json:"files"`
	Added     int    `json:"added"`
	Changed   int    `json:"changed"`
	Removed   int    `json:"removed"`
	Unchanged int    `json:"unchanged"`
	Nodes     int    `json:"nodes"`
	Edges     int    `json:"edges"`
	Warnings  int    `json:"warnings"`
	Mode      string `json:"mode"`
}

// Status describes index presence and freshness.
type StatusInfo struct {
	Root          string `json:"root"`
	IndexPath     string `json:"index_path"`
	Exists        bool   `json:"exists"`
	SchemaVersion int    `json:"schema_version,omitempty"`
	BuiltAt       string `json:"built_at,omitempty"`
	BuiltAtCommit string `json:"built_at_commit,omitempty"`
	CurrentCommit string `json:"current_commit,omitempty"`
	Dirty         bool   `json:"dirty,omitempty"`
	Stale         bool   `json:"stale,omitempty"`
	Files         int    `json:"files,omitempty"`
	Nodes         int    `json:"nodes,omitempty"`
	Edges         int    `json:"edges,omitempty"`
	Warnings      int    `json:"warnings,omitempty"`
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
