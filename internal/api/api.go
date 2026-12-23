// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package api defines the local daemon transport and its client.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ayode-institute/puku/internal/graph"
	"github.com/ayode-institute/puku/internal/index"
)

// Request is one daemon query request.
type Request struct {
	Op               string          `json:"op"`
	Root             string          `json:"root,omitempty"`
	Symbol           string          `json:"symbol,omitempty"`
	From             string          `json:"from,omitempty"`
	To               string          `json:"to,omitempty"`
	Relations        []string        `json:"relations,omitempty"`
	Depth            int             `json:"depth,omitempty"`
	Limit            int             `json:"limit,omitempty"`
	Query            string          `json:"query,omitempty"`
	PathPrefix       string          `json:"path_prefix,omitempty"`
	CaseSensitive    bool            `json:"case_sensitive,omitempty"`
	All              bool            `json:"all,omitempty"`
	CandidateLimit   int             `json:"candidate_limit,omitempty"`
	IncludeUncurated bool            `json:"include_uncurated,omitempty"`
	NoRerank         bool            `json:"no_rerank,omitempty"`
	ProviderTool     string          `json:"provider_tool,omitempty"`
	Arguments        json.RawMessage `json:"arguments,omitempty"`
}

// Response is the daemon query response.
type Response struct {
	Result         json.RawMessage `json:"result,omitempty"`
	Error          string          `json:"error,omitempty"`
	Kind           string          `json:"kind,omitempty"`
	Query          string          `json:"query,omitempty"`
	Candidates     []graph.Node    `json:"candidates,omitempty"`
	CandidateTotal int             `json:"candidate_total,omitempty"`
}

// RemoteError is an error returned by the daemon.
type RemoteError struct {
	Kind           string
	Message        string
	Query          string
	Candidates     []graph.Node
	CandidateTotal int
}

func (e *RemoteError) Error() string { return e.Message }

// Ambiguity is the actionable payload for an ambiguous symbol query.
type Ambiguity struct {
	Query      string
	Candidates []graph.Node
	Total      int
}

// AmbiguityFromError extracts candidate nodes from an in-process ambiguity
// error or its daemon wire form.
func AmbiguityFromError(err error) (Ambiguity, bool) {
	var amb *index.AmbiguousError
	if errors.As(err, &amb) {
		candidates, total := amb.BoundedCandidates(index.MaxAmbiguousCandidates)
		return Ambiguity{Query: amb.Query, Candidates: candidates, Total: total}, true
	}
	var remote *RemoteError
	if errors.As(err, &remote) && remote.Kind == "ambiguous" {
		candidates := append([]graph.Node(nil), remote.Candidates...)
		sort.Slice(candidates, func(i, j int) bool { return candidates[i].ID < candidates[j].ID })
		total := remote.CandidateTotal
		if total < len(candidates) {
			total = len(candidates)
		}
		if len(candidates) > index.MaxAmbiguousCandidates {
			candidates = candidates[:index.MaxAmbiguousCandidates]
		}
		query := remote.Query
		return Ambiguity{Query: query, Candidates: candidates, Total: total}, true
	}
	return Ambiguity{}, false
}

// IsAmbiguous reports whether the remote error is an ambiguity error.
func (e *RemoteError) IsAmbiguous() bool { return e.Kind == "ambiguous" }

// IsNotFound reports whether the remote error is a not-found error.
func (e *RemoteError) IsNotFound() bool { return e.Kind == "not_found" }

// IsNoIndex reports whether the remote error means the index is missing.
func (e *RemoteError) IsNoIndex() bool { return e.Kind == "no_index" }

// ClassifyError maps a query error to a stable kind string.
func ClassifyError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, index.ErrAmbiguous):
		return "ambiguous"
	case errors.Is(err, index.ErrNotFound):
		return "not_found"
	case errors.Is(err, index.ErrNoIndex):
		return "no_index"
	case errors.Is(err, index.ErrIndexExists):
		return "index_exists"
	default:
		return "error"
	}
}

// DefaultSocket returns the per-user daemon socket path.
func DefaultSocket(home string) string {
	if v := strings.TrimSpace(getenv("PUKU_SOCKET")); v != "" {
		return v
	}
	if runtimeDir := strings.TrimSpace(getenv("XDG_RUNTIME_DIR")); runtimeDir != "" {
		return filepath.Join(runtimeDir, "puku", "puku.sock")
	}
	if home == "" {
		home = index.Home()
	}
	return filepath.Join(home, "puku.sock")
}

// Errorf wraps a formatted error for callers that need kind classification.
func Errorf(kind, format string, args ...any) *RemoteError {
	return &RemoteError{Kind: kind, Message: fmt.Sprintf(format, args...)}
}
