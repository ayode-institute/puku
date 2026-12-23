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
	"github.com/ayode-institute/puku/internal/graph"
	"github.com/ayode-institute/puku/internal/index"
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
	return runMCPWith(t, q, input)
}

func runMCPWith(t *testing.T, q Querier, input string) []map[string]any {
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
	if len(tools) != 15 {
		t.Fatalf("tools = %d, want 15", len(tools))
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

func TestDocAndSearchToolCalls(t *testing.T) {
	q := &fakeQuerier{}
	input := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_lexical","arguments":{"query":"widget","path_prefix":"docs","limit":5}}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search_exact","arguments":{"query":"ID","path_prefix":"docs","case_sensitive":true,"limit":2,"all":true}}}` + "\n" +
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"docs_structure","arguments":{"path":"docs/guide.md"}}}` + "\n" +
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"docs_related","arguments":{"path":"docs/guide.md","depth":2}}}` + "\n"
	resps := runMCP(t, q, input)
	if len(resps) != 4 {
		t.Fatalf("responses = %d, want 4", len(resps))
	}
	// Run the calls individually to inspect each captured request.
	cases := []struct {
		line string
		op   string
	}{
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_lexical","arguments":{"query":"widget","path_prefix":"docs","limit":5}}}`, "lexical"},
		{`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search_exact","arguments":{"query":"ID","path_prefix":"docs","case_sensitive":true,"limit":2,"all":true}}}`, "exact"},
		{`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"docs_structure","arguments":{"path":"docs/guide.md"}}}`, "structure"},
		{`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"docs_related","arguments":{"path":"docs/guide.md","depth":2}}}`, "related"},
	}
	for _, c := range cases {
		_ = runMCP(t, q, c.line+"\n")
		if q.last.Op != c.op || q.last.Root != "/tmp/default-root" {
			t.Fatalf("case %s request = %+v", c.op, q.last)
		}
	}
	_ = runMCP(t, q, cases[1].line+"\n")
	if !q.last.CaseSensitive || !q.last.All || q.last.Limit != 2 || q.last.Query != "ID" || q.last.PathPrefix != "docs" {
		t.Fatalf("exact request = %+v", q.last)
	}
	_ = runMCP(t, q, cases[3].line+"\n")
	if q.last.Symbol != "docs/guide.md" || q.last.Depth != 2 {
		t.Fatalf("related request = %+v", q.last)
	}
}

func TestSemanticAndHybridToolCalls(t *testing.T) {
	q := &fakeQuerier{}
	line := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_semantic","arguments":{"query":"widget","path_prefix":"docs","limit":3,"include_uncurated":true}}}` + "\n"
	resps := runMCP(t, q, line)
	if len(resps) != 1 {
		t.Fatalf("responses = %d", len(resps))
	}
	if q.last.Op != "semantic" || q.last.Query != "widget" || q.last.PathPrefix != "docs" || q.last.Limit != 3 || !q.last.IncludeUncurated {
		t.Fatalf("semantic request = %+v", q.last)
	}
	line = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search_hybrid","arguments":{"query":"widget","limit":4,"candidate_limit":12,"no_rerank":true}}}` + "\n"
	resps = runMCP(t, q, line)
	if len(resps) != 1 {
		t.Fatalf("responses = %d", len(resps))
	}
	if q.last.Op != "hybrid" || q.last.Limit != 4 || q.last.CandidateLimit != 12 || !q.last.NoRerank {
		t.Fatalf("hybrid request = %+v", q.last)
	}
}

type providerQuerier struct {
	last api.Request
}

func (p *providerQuerier) Do(ctx context.Context, req api.Request) (json.RawMessage, error) {
	p.last = req
	switch req.Op {
	case "provider_tools":
		return json.RawMessage(`{"tools":[{"name":"provider.demo.echo","description":"Echo","inputSchema":{"type":"object"}}],"providers":[{"id":"demo","state":"ready"}]}`), nil
	case "provider_call":
		return json.RawMessage(`{"content":[{"type":"text","text":"provider-ok"}],"isError":false}`), nil
	default:
		return json.RawMessage(`{"ok":true}`), nil
	}
}

func TestProviderToolsListAndCall(t *testing.T) {
	q := &providerQuerier{}
	resps := runMCPWith(t, q, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n"+
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"provider.demo.echo","arguments":{"text":"hi"}}}`+"\n")
	if len(resps) != 2 {
		t.Fatalf("responses = %d, want 2", len(resps))
	}
	tools := resps[0]["result"].(map[string]any)["tools"].([]any)
	found := false
	for _, raw := range tools {
		m := raw.(map[string]any)
		if m["name"] == "provider.demo.echo" {
			found = true
		}
	}
	if !found || len(tools) != 16 {
		t.Fatalf("tools = %d provider found=%v", len(tools), found)
	}
	if q.last.Op != "provider_call" || q.last.ProviderTool != "provider.demo.echo" {
		t.Fatalf("provider call request = %+v", q.last)
	}
	result := resps[1]["result"].(map[string]any)
	if result["isError"] != false {
		t.Fatalf("provider result = %+v", result)
	}
	if content := result["content"].([]any)[0].(map[string]any); content["text"] != "provider-ok" {
		t.Fatalf("content = %+v", content)
	}
}

func TestServerDiscoverAndModernResults(t *testing.T) {
	q := &fakeQuerier{}
	discover := `{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}`
	resps := runMCP(t, q,
		`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":`+discover+`}`+"\n"+
			`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":`+discover+`}`+"\n"+
			`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"code_graph_status","arguments":{},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`+"\n")
	if len(resps) != 3 {
		t.Fatalf("responses = %d, want 3", len(resps))
	}
	discovered := resps[0]["result"].(map[string]any)
	if discovered["resultType"] != "complete" {
		t.Fatalf("discover resultType = %v", discovered["resultType"])
	}
	versions := discovered["supportedVersions"].([]any)
	if len(versions) != 1 || versions[0] != "2026-07-28" {
		t.Fatalf("supportedVersions = %+v", versions)
	}
	if _, ok := discovered["capabilities"].(map[string]any)["tools"]; !ok {
		t.Fatalf("discover capabilities = %+v", discovered["capabilities"])
	}
	meta := discovered["_meta"].(map[string]any)["io.modelcontextprotocol/serverInfo"].(map[string]any)
	if meta["name"] != "puku" || meta["version"] != "test-version" {
		t.Fatalf("discover serverInfo = %+v", meta)
	}
	if _, ok := discovered["ttlMs"]; !ok || discovered["cacheScope"] != "public" {
		t.Fatalf("discover cache fields = %+v", discovered)
	}
	listResult := resps[1]["result"].(map[string]any)
	if listResult["resultType"] != "complete" || listResult["cacheScope"] != "private" {
		t.Fatalf("modern tools/list = %+v", listResult)
	}
	if _, ok := listResult["_meta"].(map[string]any)["io.modelcontextprotocol/serverInfo"]; !ok {
		t.Fatalf("modern tools/list _meta = %+v", listResult["_meta"])
	}
	callResult := resps[2]["result"].(map[string]any)
	if callResult["resultType"] != "complete" || callResult["isError"] != false {
		t.Fatalf("modern tools/call = %+v", callResult)
	}
}

func toolTextPayload(t *testing.T, result map[string]any) map[string]any {
	t.Helper()
	content := result["content"].([]any)
	text := content[0].(map[string]any)["text"].(string)
	var payload map[string]any
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("payload %q: %v", text, err)
	}
	return payload
}

func TestAmbiguousToolCallReturnsCandidates(t *testing.T) {
	q := &fakeQuerier{err: &index.AmbiguousError{
		Query: "Same",
		Candidates: []graph.Node{
			{ID: "b.go#Same", Label: "Same", Kind: "function", File: "b.go", Line: 3},
			{ID: "a.go#Same", Label: "Same", Kind: "function", File: "a.go", Line: 3},
		},
	}}
	resps := runMCP(t, q, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"code_graph_explain","arguments":{"symbol":"Same"}}}`+"\n")
	if len(resps) != 1 {
		t.Fatalf("responses = %d", len(resps))
	}
	result := resps[0]["result"].(map[string]any)
	if result["isError"] != true {
		t.Fatalf("expected isError: %+v", result)
	}
	payload := toolTextPayload(t, result)
	if payload["kind"] != "ambiguous" || payload["query"] != "Same" {
		t.Fatalf("payload = %+v", payload)
	}
	candidates, ok := payload["candidates"].([]any)
	if !ok || len(candidates) != 2 {
		t.Fatalf("candidates = %+v", payload["candidates"])
	}
	first := candidates[0].(map[string]any)
	if first["id"] != "a.go#Same" || first["label"] != "Same" || first["kind"] != "function" {
		t.Fatalf("first candidate = %+v", first)
	}
	if total, _ := payload["candidate_total"].(float64); int(total) != 2 {
		t.Fatalf("candidate_total = %v", payload["candidate_total"])
	}
	hint, _ := payload["hint"].(string)
	if !strings.Contains(hint, "a.go#Same") {
		t.Fatalf("hint = %q", hint)
	}
	structured, ok := result["structuredContent"].(map[string]any)
	if !ok || structured["kind"] != "ambiguous" {
		t.Fatalf("structuredContent = %+v", result["structuredContent"])
	}
}

func TestToolDescriptionsDocumentLimits(t *testing.T) {
	defs := toolDefinitions()
	byName := map[string]map[string]any{}
	for _, def := range defs {
		name, _ := def["name"].(string)
		byName[name] = def
	}
	exact, ok := byName["search_exact"]
	if !ok {
		t.Fatal("search_exact missing")
	}
	description, _ := exact["description"].(string)
	if !strings.Contains(description, "50") || !strings.Contains(description, "1000") {
		t.Fatalf("search_exact description = %q", description)
	}
	props := exact["inputSchema"].(map[string]any)["properties"].(map[string]any)
	limitDesc, _ := props["limit"].(map[string]any)["description"].(string)
	if !strings.Contains(limitDesc, "default 50") || !strings.Contains(limitDesc, "1000") {
		t.Fatalf("limit description = %q", limitDesc)
	}
	allDesc, _ := props["all"].(map[string]any)["description"].(string)
	if !strings.Contains(allDesc, "1000") {
		t.Fatalf("all description = %q", allDesc)
	}
	for _, name := range []string{"code_graph_callers", "code_graph_affected", "code_graph_explain"} {
		def, ok := byName[name]
		if !ok {
			t.Fatalf("%s missing", name)
		}
		symbolDesc, _ := def["inputSchema"].(map[string]any)["properties"].(map[string]any)["symbol"].(map[string]any)["description"].(string)
		if !strings.Contains(symbolDesc, "candidate") || !strings.Contains(symbolDesc, "node id") {
			t.Fatalf("%s symbol description = %q", name, symbolDesc)
		}
	}
}
