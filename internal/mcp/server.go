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
	"strings"
	"sync"

	"github.com/ayode-institute/puku/internal/api"
)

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
	mu          sync.Mutex
}

// NewServer creates an MCP server bound to defaultRoot.
func NewServer(q Querier, defaultRoot, version string) *Server {
	return &Server{q: q, defaultRoot: defaultRoot, version: version}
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
				s.handleLine(ctx, line)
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
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.out.Write(append(b, '\n'))
	return err
}

func (s *Server) handleLine(ctx context.Context, line []byte) {
	var req rpcRequest
	if err := json.Unmarshal(line, &req); err != nil {
		_ = s.write(rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "parse error"}})
		return
	}
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"
	if isNotification {
		return
	}
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}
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
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": toolDefinitions()}
	case "tools/call":
		result, rpcErr := s.handleToolCall(ctx, req.Params)
		if rpcErr != nil {
			resp.Error = rpcErr
		} else {
			resp.Result = result
		}
	default:
		resp.Error = &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)}
	}
	_ = s.write(resp)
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
	var rels []string
	if arr, ok := args["relations"].([]any); ok {
		for _, v := range arr {
			if s, ok := v.(string); ok {
				rels = append(rels, s)
			}
		}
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
	default:
		return nil, &rpcError{Code: -32602, Message: fmt.Sprintf("unknown tool: %s", params.Name)}
	}
	result, err := s.q.Do(ctx, req)
	if err != nil {
		var remote *api.RemoteError
		kind := "error"
		if errors.As(err, &remote) {
			kind = remote.Kind
		}
		payload, _ := json.Marshal(map[string]any{"error": err.Error(), "kind": kind})
		return map[string]any{
			"content": []any{map[string]any{"type": "text", "text": string(payload)}},
			"isError": true,
		}, nil
	}
	return map[string]any{
		"content": []any{map[string]any{"type": "text", "text": string(result)}},
		"isError": false,
	}, nil
}

func toolDefinitions() []map[string]any {
	worktree := map[string]any{
		"type":        "string",
		"description": "Optional worktree root override; defaults to the MCP server's bound worktree.",
	}
	return []map[string]any{
		{
			"name":        "code_graph_affected",
			"description": "Reverse-traverse the code graph to find nodes affected by a symbol.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"symbol":    map[string]any{"type": "string", "description": "Symbol name, label, node ID, or file path."},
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
					"symbol":   map[string]any{"type": "string"},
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
					"symbol":   map[string]any{"type": "string"},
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
					"symbol":   map[string]any{"type": "string"},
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
					"symbol":   map[string]any{"type": "string"},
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
					"from":     map[string]any{"type": "string"},
					"to":       map[string]any{"type": "string"},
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
	}
}
