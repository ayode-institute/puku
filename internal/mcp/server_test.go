// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ayode-institute/puku/internal/api"
)

type fakeQuerier struct {
	last api.Request
	err  error
}

func (f *fakeQuerier) Do(ctx context.Context, req api.Request) (json.RawMessage, error) {
	f.last = req
	if f.err != nil {
		return nil, f.err
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func runMCP(t *testing.T, q Querier, input string) []map[string]any {
	t.Helper()
	srv := NewServer(q, "/tmp/default-root", "test-version")
	var out bytes.Buffer
	if err := srv.Serve(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}
	var responses []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("invalid response line %q: %v", line, err)
		}
		responses = append(responses, m)
	}
	return responses
}

func TestInitializeAndToolsList(t *testing.T) {
	q := &fakeQuerier{}
	resps := runMCP(t, q, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`+"\n"+
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n"+
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`+"\n")
	if len(resps) != 2 {
		t.Fatalf("responses = %d, want 2", len(resps))
	}
	init := resps[0]["result"].(map[string]any)
	if init["protocolVersion"] != "2024-11-05" {
		t.Fatalf("protocolVersion = %v", init["protocolVersion"])
	}
	info := init["serverInfo"].(map[string]any)
	if info["name"] != "puku" || info["version"] != "test-version" {
		t.Fatalf("serverInfo = %+v", info)
	}
	tools := resps[1]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 8 {
		t.Fatalf("tools = %d, want 8", len(tools))
	}
}

func TestToolCallUsesDefaultAndOverrideWorktree(t *testing.T) {
	q := &fakeQuerier{}
	resps := runMCP(t, q, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"code_graph_affected","arguments":{"symbol":"A","relations":["calls"],"depth":2}}}`+"\n"+
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"code_graph_callers","arguments":{"symbol":"B","worktree":"/tmp/other"}}}`+"\n")
	if len(resps) != 2 {
		t.Fatalf("responses = %d, want 2", len(resps))
	}
	result := resps[0]["result"].(map[string]any)
	if result["isError"] != false {
		t.Fatalf("unexpected error result: %+v", result)
	}
	if q.last.Op != "callers" || q.last.Root != "/tmp/other" || q.last.Symbol != "B" {
		t.Fatalf("last request = %+v", q.last)
	}
	// Re-run the first call to inspect its captured request.
	_ = runMCP(t, q, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"code_graph_affected","arguments":{"symbol":"A","relations":["calls"],"depth":2}}}`+"\n")
	if q.last.Op != "affected" || q.last.Root != "/tmp/default-root" || len(q.last.Relations) != 1 || q.last.Relations[0] != "calls" || q.last.Depth != 2 {
		t.Fatalf("affected request = %+v", q.last)
	}
}

func TestToolCallRemoteErrorAndUnknownTool(t *testing.T) {
	q := &fakeQuerier{err: &api.RemoteError{Kind: "ambiguous", Message: "ambiguous symbol"}}
	resps := runMCP(t, q, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"code_graph_symbol","arguments":{"query":"x"}}}`+"\n"+
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"no_such_tool","arguments":{}}}`+"\n")
	if len(resps) != 2 {
		t.Fatalf("responses = %d, want 2", len(resps))
	}
	result := resps[0]["result"].(map[string]any)
	if result["isError"] != true {
		t.Fatalf("expected isError: %+v", result)
	}
	if resps[1]["error"] == nil {
		t.Fatalf("expected JSON-RPC error for unknown tool: %+v", resps[1])
	}
}

func TestUnknownMethodAndParseError(t *testing.T) {
	q := &fakeQuerier{}
	resps := runMCP(t, q, `not-json`+"\n"+`{"jsonrpc":"2.0","id":1,"method":"bogus"}`+"\n")
	if len(resps) != 2 {
		t.Fatalf("responses = %d, want 2", len(resps))
	}
	if resps[0]["error"] == nil || resps[1]["error"] == nil {
		t.Fatalf("expected errors: %+v", resps)
	}
}
