// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package mcp implements the thin stdio MCP front end.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"

	"github.com/ayode-institute/puku/internal/api"
	"github.com/ayode-institute/puku/internal/provider"
)

const modernProtocolVersion = "2026-07-28"

// Querier is the daemon-facing query interface.
type Querier interface {
	Do(ctx context.Context, req api.Request) (json.RawMessage, error)
}

// Server is a stdio JSON-RPC MCP server.
type Server struct {
	q           Querier
	defaultRoot string
	version     string
	out         io.Writer
	logger      *log.Logger
	mu          sync.Mutex
}

// NewServer creates an MCP server bound to defaultRoot.
func NewServer(q Querier, defaultRoot, version string) *Server {
	return &Server{q: q, defaultRoot: defaultRoot, version: version}
}

// SetLogger sets the per-session MCP log writer.
func (s *Server) SetLogger(l *log.Logger) { s.logger = l }

func (s *Server) logf(format string, args ...any) {
	if s.logger != nil {
		s.logger.Printf(format, args...)
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Serve reads newline-delimited JSON-RPC from in and writes responses to out.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	s.out = out
	reader := bufio.NewReaderSize(in, 64*1024)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			line = []byte(strings.TrimSpace(string(line)))
			if len(line) > 0 {
				if response, ok := s.Handle(ctx, line); ok {
					if werr := s.writeBytes(response); werr != nil {
						return werr
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func (s *Server) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.writeBytes(b)
}

func (s *Server) writeBytes(b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.out.Write(append(b, '\n'))
	return err
}

// Handle processes one JSON-RPC request line and returns the encoded response.
// ok is false for notifications, which have no response.
func (s *Server) Handle(ctx context.Context, line []byte) (response []byte, ok bool) {
	var req rpcRequest
	if err := json.Unmarshal(line, &req); err != nil {
		s.logf("mcp parse error: %v", err)
		b, _ := json.Marshal(rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "parse error"}})
		return b, true
	}
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"
	if isNotification {
		return nil, false
	}
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}
	modern := requestProtocolVersion(req.Params) == modernProtocolVersion
	switch req.Method {
	case "initialize":
		protocol := "2024-11-05"
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(req.Params) > 0 && json.Unmarshal(req.Params, &params) == nil && params.ProtocolVersion != "" {
			protocol = params.ProtocolVersion
		}
		resp.Result = map[string]any{
			"protocolVersion": protocol,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "puku", "version": s.version},
		}
	case "server/discover":
		resp.Result = map[string]any{
			"resultType":        "complete",
			"supportedVersions": []string{modernProtocolVersion},
			"capabilities":      map[string]any{"tools": map[string]any{}},
			"_meta":             s.resultMeta(),
			"ttlMs":             300000,
			"cacheScope":        "public",
		}
	case "ping":
		result := map[string]any{}
		if modern {
			result = s.decorateResult(result)
		}
		resp.Result = result
	case "tools/list":
		defs := toolDefinitions()
		if raw, err := s.q.Do(ctx, api.Request{Op: "provider_tools", Root: s.defaultRoot}); err == nil {
			var parsed struct {
				Tools []map[string]any `json:"tools"`
			}
			if json.Unmarshal(raw, &parsed) == nil {
				seen := map[string]bool{}
				for _, d := range defs {
					if name, ok := d["name"].(string); ok {
						seen[name] = true
					}
				}
				for _, d := range parsed.Tools {
					if name, ok := d["name"].(string); ok && !seen[name] {
						seen[name] = true
						defs = append(defs, d)
					}
				}
			}
		}
		result := map[string]any{"tools": defs}
		if modern {
			result = s.decorateResult(result)
			result["ttlMs"] = 0
			result["cacheScope"] = "private"
		}
		resp.Result = result
	case "tools/call":
		result, rpcErr := s.handleToolCall(ctx, req.Params)
		if rpcErr != nil {
			resp.Error = rpcErr
		} else if modern {
			if object, ok := result.(map[string]any); ok {
				resp.Result = s.decorateResult(object)
			} else {
				resp.Result = result
			}
		} else {
			resp.Result = result
		}
	default:
		s.logf("mcp method not found: %s", req.Method)
		resp.Error = &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)}
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return nil, false
	}
	return b, true
}

// requestProtocolVersion reads the stateless MCP _meta protocol version.
func requestProtocolVersion(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var params struct {
		Meta struct {
			ProtocolVersion string `json:"io.modelcontextprotocol/protocolVersion"`
		} `json:"_meta"`
	}
	if json.Unmarshal(raw, &params) != nil {
		return ""
	}
	return strings.TrimSpace(params.Meta.ProtocolVersion)
}

func (s *Server) resultMeta() map[string]any {
	return map[string]any{
		"io.modelcontextprotocol/serverInfo": map[string]any{
			"name": "puku", "version": s.version,
		},
	}
}

func (s *Server) decorateResult(result map[string]any) map[string]any {
	result["resultType"] = "complete"
	if _, ok := result["_meta"]; !ok {
		result["_meta"] = s.resultMeta()
	}
	return result
}

func (s *Server) handleToolCall(ctx context.Context, raw json.RawMessage) (any, *rpcError) {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, &rpcError{Code: -32602, Message: "invalid params"}
	}
	args := map[string]any{}
	if len(params.Arguments) > 0 && string(params.Arguments) != "null" {
		if err := json.Unmarshal(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: "invalid arguments"}
		}
	}
	root := s.defaultRoot
	if v, ok := args["worktree"].(string); ok && strings.TrimSpace(v) != "" {
		root = v
	}
	req := api.Request{Root: root}
	str := func(key string) string {
		if v, ok := args[key].(string); ok {
			return v
		}
		return ""
	}
	intVal := func(key string) int {
		if v, ok := args[key].(float64); ok {
			return int(v)
		}
		return 0
	}
	boolVal := func(key string) bool {
		if v, ok := args[key].(bool); ok {
			return v
		}
		return false
	}
	pathOrSymbol := func() string {
		if v := str("path"); v != "" {
			return v
		}
		return str("symbol")
	}
	var rels []string
	if arr, ok := args["relations"].([]any); ok {
		for _, v := range arr {
			if s, ok := v.(string); ok {
				rels = append(rels, s)
			}
		}
	}
	if strings.HasPrefix(params.Name, provider.ProviderToolPrefix) {
		req.Op = "provider_call"
		req.ProviderTool = params.Name
		req.Arguments = params.Arguments
		result, err := s.q.Do(ctx, req)
		if err != nil {
			return providerErrorResult(err), nil
		}
		var obj map[string]any
		if json.Unmarshal(result, &obj) == nil {
			if _, ok := obj["content"]; ok {
				return obj, nil
			}
		}
		return map[string]any{
			"content": []any{map[string]any{"type": "text", "text": string(result)}},
			"isError": false,
		}, nil
	}
	switch params.Name {
	case "code_graph_affected":
		req.Op, req.Symbol, req.Relations, req.Depth = "affected", str("symbol"), rels, intVal("depth")
	case "code_graph_callers":
		req.Op, req.Symbol, req.Depth = "callers", str("symbol"), intVal("depth")
	case "code_graph_callees":
		req.Op, req.Symbol, req.Depth = "callees", str("symbol"), intVal("depth")
	case "code_graph_references":
		req.Op, req.Symbol, req.Depth = "references", str("symbol"), intVal("depth")
	case "code_graph_symbol":
		req.Op, req.Symbol, req.Limit = "symbol", str("query"), intVal("limit")
	case "code_graph_explain":
		req.Op, req.Symbol = "explain", str("symbol")
	case "code_graph_path":
		req.Op, req.From, req.To = "path", str("from"), str("to")
	case "code_graph_status":
		req.Op = "status"
	case "search_lexical":
		req.Op, req.Query, req.PathPrefix, req.Limit = "lexical", str("query"), str("path_prefix"), intVal("limit")
	case "search_exact":
		req.Op, req.Query, req.PathPrefix = "exact", str("query"), str("path_prefix")
		req.CaseSensitive, req.Limit, req.All = boolVal("case_sensitive"), intVal("limit"), boolVal("all")
	case "docs_structure":
		req.Op, req.Symbol = "structure", pathOrSymbol()
	case "docs_related":
		req.Op, req.Symbol, req.Depth = "related", pathOrSymbol(), intVal("depth")
	case "search_semantic":
		req.Op, req.Query, req.PathPrefix, req.Limit = "semantic", str("query"), str("path_prefix"), intVal("limit")
		req.IncludeUncurated = boolVal("include_uncurated")
	case "search_hybrid":
		req.Op, req.Query, req.PathPrefix, req.Limit = "hybrid", str("query"), str("path_prefix"), intVal("limit")
		req.CandidateLimit, req.IncludeUncurated, req.NoRerank = intVal("candidate_limit"), boolVal("include_uncurated"), boolVal("no_rerank")
	case "provider_status":
		req.Op = "provider_tools"
	default:
		return nil, &rpcError{Code: -32602, Message: fmt.Sprintf("unknown tool: %s", params.Name)}
	}
	result, err := s.q.Do(ctx, req)
	if err != nil {
		s.logf("mcp provider tool error tool=%s error=%v", params.Name, err)
		return providerErrorResult(err), nil
	}
	return map[string]any{
		"content": []any{map[string]any{"type": "text", "text": string(result)}},
		"isError": false,
	}, nil
}

func providerErrorResult(err error) map[string]any {
	if amb, ok := api.AmbiguityFromError(err); ok {
		hint := "ambiguous query: retry with a candidate node id from candidates[].id"
		if len(amb.Candidates) > 0 {
			hint = fmt.Sprintf("ambiguous query: retry with a candidate node id, for example %q", amb.Candidates[0].ID)
		}
		payload := map[string]any{
			"error":           err.Error(),
			"kind":            "ambiguous",
			"query":           amb.Query,
			"candidates":      amb.Candidates,
			"candidate_total": amb.Total,
			"hint":            hint,
		}
		encoded, _ := json.Marshal(payload)
		return map[string]any{
			"content":           []any{map[string]any{"type": "text", "text": string(encoded)}},
			"structuredContent": payload,
			"isError":           true,
		}
	}
	var remote *api.RemoteError
	kind := "error"
	if errors.As(err, &remote) {
		kind = remote.Kind
	}
	payload, _ := json.Marshal(map[string]any{"error": err.Error(), "kind": kind})
	return map[string]any{
		"content": []any{map[string]any{"type": "text", "text": string(payload)}},
		"isError": true,
	}
}

func toolDefinitions() []map[string]any {
	worktree := map[string]any{
		"type":        "string",
		"description": "Optional worktree root override; defaults to the MCP server's bound worktree.",
	}
	symbolArg := map[string]any{
		"type":        "string",
		"description": "Symbol name, label, node id, or file path. Ambiguous queries return candidate node ids; retry with one candidate's id.",
	}
	pathArg := map[string]any{
		"type":        "string",
		"description": "File path, heading, or node query. Ambiguous queries return candidate node ids; retry with one candidate's id.",
	}
	return []map[string]any{
		{
			"name":        "code_graph_affected",
			"description": "Reverse-traverse the code graph to find nodes affected by a symbol.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"symbol":    symbolArg,
					"relations": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional relation filter."},
					"depth":     map[string]any{"type": "integer", "minimum": 1, "description": "Traversal depth (default 2)."},
					"worktree":  worktree,
				},
				"required":             []string{"symbol"},
				"additionalProperties": false,
			},
		},
		{
			"name":        "code_graph_callers",
			"description": "Find direct or transitive callers of a symbol.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"symbol":   symbolArg,
					"depth":    map[string]any{"type": "integer", "minimum": 1},
					"worktree": worktree,
				},
				"required":             []string{"symbol"},
				"additionalProperties": false,
			},
		},
		{
			"name":        "code_graph_callees",
			"description": "Find direct or transitive callees of a symbol.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"symbol":   symbolArg,
					"depth":    map[string]any{"type": "integer", "minimum": 1},
					"worktree": worktree,
				},
				"required":             []string{"symbol"},
				"additionalProperties": false,
			},
		},
		{
			"name":        "code_graph_references",
			"description": "Find reverse references to a symbol.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"symbol":   symbolArg,
					"depth":    map[string]any{"type": "integer", "minimum": 1},
					"worktree": worktree,
				},
				"required":             []string{"symbol"},
				"additionalProperties": false,
			},
		},
		{
			"name":        "code_graph_symbol",
			"description": "Search code-graph symbols by name, label, or file path.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":    map[string]any{"type": "string"},
					"limit":    map[string]any{"type": "integer", "minimum": 1},
					"worktree": worktree,
				},
				"required":             []string{"query"},
				"additionalProperties": false,
			},
		},
		{
			"name":        "code_graph_explain",
			"description": "Describe one code-graph node and its immediate incoming and outgoing edges.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"symbol":   symbolArg,
					"worktree": worktree,
				},
				"required":             []string{"symbol"},
				"additionalProperties": false,
			},
		},
		{
			"name":        "code_graph_path",
			"description": "Find the shortest undirected path between two code-graph nodes.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"from":     symbolArg,
					"to":       symbolArg,
					"worktree": worktree,
				},
				"required":             []string{"from", "to"},
				"additionalProperties": false,
			},
		},
		{
			"name":        "code_graph_status",
			"description": "Report whether the worktree index exists and whether it is stale.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"worktree": worktree,
				},
				"additionalProperties": false,
			},
		},
		{
			"name":        "search_lexical",
			"description": "Rank document chunks with BM25 lexical search over headings and text.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":       map[string]any{"type": "string", "description": "Natural-language or keyword query."},
					"path_prefix": map[string]any{"type": "string", "description": "Optional path prefix filter."},
					"limit":       map[string]any{"type": "integer", "minimum": 1, "description": "Maximum hits (default 10)."},
					"worktree":    worktree,
				},
				"required":             []string{"query"},
				"additionalProperties": false,
			},
		},
		{
			"name":        "search_exact",
			"description": "Find literal substring occurrences, with path, line, column, and snippet. Results report total, returned, limit, max_limit, and truncated; the default is 50 hits and the cap is 1000, and all returns up to the cap.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":          map[string]any{"type": "string", "description": "Literal text or identifier to find."},
					"path_prefix":    map[string]any{"type": "string", "description": "Optional path prefix filter."},
					"case_sensitive": map[string]any{"type": "boolean", "description": "Match case exactly (default false)."},
					"limit":          map[string]any{"type": "integer", "minimum": 1, "description": "Maximum hits (default 50, capped at 1000)."},
					"all":            map[string]any{"type": "boolean", "description": "Return every occurrence up to the output cap (1000)."},
					"worktree":       worktree,
				},
				"required":             []string{"query"},
				"additionalProperties": false,
			},
		},
		{
			"name":        "docs_structure",
			"description": "Return a document's headings and its outgoing and incoming links.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":     pathArg,
					"worktree": worktree,
				},
				"required":             []string{"path"},
				"additionalProperties": false,
			},
		},
		{
			"name":        "docs_related",
			"description": "Find documents linked to a document or heading in either direction.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":     pathArg,
					"depth":    map[string]any{"type": "integer", "minimum": 1, "description": "Traversal depth (default 1)."},
					"worktree": worktree,
				},
				"required":             []string{"path"},
				"additionalProperties": false,
			},
		},
		{
			"name":        "search_semantic",
			"description": "Rank curated document and code chunks by local embedding similarity.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":             map[string]any{"type": "string", "description": "Natural-language query."},
					"path_prefix":       map[string]any{"type": "string", "description": "Optional path prefix filter."},
					"limit":             map[string]any{"type": "integer", "minimum": 1, "description": "Maximum hits (default 10)."},
					"include_uncurated": map[string]any{"type": "boolean", "description": "Include paths outside the curated selection."},
					"worktree":          worktree,
				},
				"required":             []string{"query"},
				"additionalProperties": false,
			},
		},
		{
			"name":        "search_hybrid",
			"description": "Fuse lexical and semantic candidates over curated document and code chunks, then rerank.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":             map[string]any{"type": "string", "description": "Natural-language or keyword query."},
					"path_prefix":       map[string]any{"type": "string", "description": "Optional path prefix filter."},
					"limit":             map[string]any{"type": "integer", "minimum": 1, "description": "Maximum hits (default 10)."},
					"candidate_limit":   map[string]any{"type": "integer", "minimum": 1, "description": "Candidates per retriever before fusion (default 50)."},
					"include_uncurated": map[string]any{"type": "boolean", "description": "Include paths outside the curated selection."},
					"no_rerank":         map[string]any{"type": "boolean", "description": "Skip reranking and use fused rank order."},
					"worktree":          worktree,
				},
				"required":             []string{"query"},
				"additionalProperties": false,
			},
		},
		{
			"name":        "provider_status",
			"description": "List repository-local provider tools and per-provider readiness or error status.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"worktree": worktree,
				},
				"additionalProperties": false,
			},
		},
	}
}
