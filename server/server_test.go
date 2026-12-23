// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ayode-institute/puku/internal/index"
)

func TestNewHandlerServesToolsAgainstLocalIndex(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "doc.md"), []byte("# Doc\n\npuku HTTP transport test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := index.Build(index.Options{Home: home, Root: root}); err != nil {
		t.Fatal(err)
	}
	handler, closeFn, err := NewHandler(context.Background(), Options{Worktree: root, Home: home, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer closeFn()
	call := func(body string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(body))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	init := call(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if init["result"].(map[string]any)["serverInfo"].(map[string]any)["version"] != "test" {
		t.Fatalf("init = %+v", init)
	}
	callResult := call(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search_exact","arguments":{"query":"HTTP transport"}}}`)
	result := callResult["result"].(map[string]any)
	if result["isError"] != false {
		t.Fatalf("search result = %+v", result)
	}
	content := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if !bytes.Contains([]byte(content), []byte(`"total":1`)) {
		t.Fatalf("search content = %s", content)
	}
}

func writeServerTestFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func serverTestGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commitServerTestRepo(t *testing.T, root string) string {
	t.Helper()
	serverTestGit(t, root, "add", "-A")
	serverTestGit(t, root, "commit", "-q", "-m", "test")
	return serverTestGit(t, root, "rev-parse", "HEAD")
}

func newServerTestHandler(t *testing.T, root, home string) (http.Handler, func()) {
	t.Helper()
	handler, closeFn, err := NewHandler(context.Background(), Options{Worktree: root, Home: home, Version: "test"})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	return handler, closeFn
}

func callServerTestTool(t *testing.T, handler http.Handler, name string, args map[string]any) map[string]any {
	t.Helper()
	params, err := json.Marshal(map[string]any{"name": name, "arguments": args})
	if err != nil {
		t.Fatal(err)
	}
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":` + string(params) + `}`
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("tools/call status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	result, ok := out["result"].(map[string]any)
	if !ok {
		t.Fatalf("tools/call response = %+v", out)
	}
	return result
}

func serverTestToolPayload(t *testing.T, result map[string]any) map[string]any {
	t.Helper()
	content, ok := result["content"].([]any)
	if !ok || len(content) == 0 {
		t.Fatalf("tool content = %+v", result)
	}
	text, ok := content[0].(map[string]any)["text"].(string)
	if !ok {
		t.Fatalf("tool content text = %+v", content[0])
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("tool payload %q: %v", text, err)
	}
	return payload
}

type exactServerResult struct {
	Limit     int               `json:"limit"`
	MaxLimit  int               `json:"max_limit"`
	Total     int               `json:"total"`
	Returned  int               `json:"returned"`
	Truncated bool              `json:"truncated"`
	Hits      []json.RawMessage `json:"hits"`
}

func serverTestExact(t *testing.T, result map[string]any) exactServerResult {
	t.Helper()
	var res exactServerResult
	content := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if err := json.Unmarshal([]byte(content), &res); err != nil {
		t.Fatalf("exact payload %q: %v", content, err)
	}
	return res
}

func getServerTestReadiness(t *testing.T, handler http.Handler) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("readiness body %q: %v", rec.Body.String(), err)
	}
	return rec.Code, body
}

func TestHTTPMCPAmbiguousSymbolReturnsCandidates(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	writeServerTestFiles(t, root, map[string]string{
		"sql/a.sql": "CREATE TABLE users (id INT);\nCREATE PROCEDURE refresh_users()\nBEGIN\n  SELECT * FROM users;\nEND;\n",
		"sql/b.sql": "CREATE TABLE users (id INT);\nCREATE PROCEDURE refresh_users()\nBEGIN\n  SELECT * FROM users;\nEND;\n",
	})
	if _, err := index.Build(index.Options{Home: home, Root: root}); err != nil {
		t.Fatal(err)
	}
	handler, closeFn := newServerTestHandler(t, root, home)
	defer closeFn()
	result := callServerTestTool(t, handler, "code_graph_callers", map[string]any{"symbol": "refresh_users", "depth": 1})
	if result["isError"] != true {
		t.Fatalf("ambiguous call should be an error: %+v", result)
	}
	payload := serverTestToolPayload(t, result)
	if payload["kind"] != "ambiguous" {
		t.Fatalf("payload kind = %v", payload["kind"])
	}
	if payload["query"] != "refresh_users" {
		t.Fatalf("payload query = %v", payload["query"])
	}
	candidates, ok := payload["candidates"].([]any)
	if !ok || len(candidates) != 2 {
		t.Fatalf("candidates = %+v", payload["candidates"])
	}
	wantIDs := []string{"sql/a.sql#refresh_users", "sql/b.sql#refresh_users"}
	for i, raw := range candidates {
		candidate := raw.(map[string]any)
		if candidate["id"] != wantIDs[i] {
			t.Fatalf("candidate %d id = %v, want %s", i, candidate["id"], wantIDs[i])
		}
		if candidate["label"] != "refresh_users" || candidate["kind"] != "sql_procedure" {
			t.Fatalf("candidate %d = %+v", i, candidate)
		}
		if file, _ := candidate["file"].(string); file == "" {
			t.Fatalf("candidate %d missing file: %+v", i, candidate)
		}
		if line, _ := candidate["line"].(float64); line < 1 {
			t.Fatalf("candidate %d missing line: %+v", i, candidate)
		}
	}
	if total, _ := payload["candidate_total"].(float64); int(total) != 2 {
		t.Fatalf("candidate_total = %v", payload["candidate_total"])
	}
	hint, _ := payload["hint"].(string)
	if !strings.Contains(hint, wantIDs[0]) {
		t.Fatalf("hint does not name a candidate id: %q", hint)
	}
	structured, ok := result["structuredContent"].(map[string]any)
	if !ok || structured["kind"] != "ambiguous" {
		t.Fatalf("structuredContent = %+v", result["structuredContent"])
	}
	if structuredCandidates, ok := structured["candidates"].([]any); !ok || len(structuredCandidates) != 2 {
		t.Fatalf("structuredContent candidates = %+v", structured["candidates"])
	}
	retry := callServerTestTool(t, handler, "code_graph_callers", map[string]any{"symbol": wantIDs[0], "depth": 1})
	if retry["isError"] != false {
		t.Fatalf("retry by node id failed: %+v", retry)
	}
	var neighbors index.NeighborResult
	content := retry["content"].([]any)[0].(map[string]any)["text"].(string)
	if err := json.Unmarshal([]byte(content), &neighbors); err != nil {
		t.Fatal(err)
	}
	if neighbors.Seed.ID != wantIDs[0] {
		t.Fatalf("retry seed = %+v", neighbors.Seed)
	}
}

func TestHTTPMCPExactSearchIsBounded(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	writeServerTestFiles(t, root, map[string]string{
		"docs/big.txt": strings.Repeat("needle line\n", 1200),
	})
	if _, err := index.Build(index.Options{Home: home, Root: root}); err != nil {
		t.Fatal(err)
	}
	handler, closeFn := newServerTestHandler(t, root, home)
	defer closeFn()
	all := serverTestExact(t, callServerTestTool(t, handler, "search_exact", map[string]any{"query": "needle", "all": true}))
	if all.Total != 1200 || all.Returned != 1000 || len(all.Hits) != 1000 {
		t.Fatalf("all result total=%d returned=%d hits=%d", all.Total, all.Returned, len(all.Hits))
	}
	if all.Limit != 1000 || all.MaxLimit != 1000 || !all.Truncated {
		t.Fatalf("all metadata = %+v", all)
	}
	def := serverTestExact(t, callServerTestTool(t, handler, "search_exact", map[string]any{"query": "needle"}))
	if def.Total != 1200 || def.Returned != 50 || len(def.Hits) != 50 {
		t.Fatalf("default result total=%d returned=%d hits=%d", def.Total, def.Returned, len(def.Hits))
	}
	if def.Limit != 50 || def.MaxLimit != 1000 || !def.Truncated {
		t.Fatalf("default metadata = %+v", def)
	}
}

func TestNewHandlerBuildsMissingIndex(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	writeServerTestFiles(t, root, map[string]string{"doc.md": "# Doc\n\nbuild on startup token\n"})
	handler, closeFn := newServerTestHandler(t, root, home)
	defer closeFn()
	res := serverTestExact(t, callServerTestTool(t, handler, "search_exact", map[string]any{"query": "build on startup token"}))
	if res.Total != 1 || len(res.Hits) != 1 {
		t.Fatalf("missing-index search = %+v", res)
	}
}

func TestNewHandlerRefreshesStaleIndexBeforeServing(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	serverTestGit(t, root, "init", "-q")
	serverTestGit(t, root, "config", "user.email", "test@example.invalid")
	serverTestGit(t, root, "config", "user.name", "Test")
	writeServerTestFiles(t, root, map[string]string{"doc.md": "# Doc\n\nalpha stale token\n"})
	commitServerTestRepo(t, root)
	if _, err := index.Build(index.Options{Home: home, Root: root}); err != nil {
		t.Fatal(err)
	}
	writeServerTestFiles(t, root, map[string]string{"doc.md": "# Doc\n\nbeta fresh token\n"})
	head := commitServerTestRepo(t, root)
	handler, closeFn := newServerTestHandler(t, root, home)
	defer closeFn()
	res := serverTestExact(t, callServerTestTool(t, handler, "search_exact", map[string]any{"query": "beta fresh token"}))
	if res.Total != 1 || len(res.Hits) != 1 {
		t.Fatalf("stale index was not refreshed: %+v", res)
	}
	code, body := getServerTestReadiness(t, handler)
	if code != http.StatusOK || body["ready"] != true {
		t.Fatalf("readiness code=%d body=%+v", code, body)
	}
	snapshot, ok := body["index"].(map[string]any)
	if !ok {
		t.Fatalf("readiness index = %+v", body["index"])
	}
	if snapshot["stale"] != false || snapshot["built_at_commit"] != head || snapshot["current_commit"] != head {
		t.Fatalf("readiness snapshot = %+v", snapshot)
	}
	resolved, err := index.ResolveRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(index.IndexPath(home, resolved)); err != nil {
		t.Fatal(err)
	}
	code, body = getServerTestReadiness(t, handler)
	if code != http.StatusServiceUnavailable || body["ready"] != false {
		t.Fatalf("removed-index readiness code=%d body=%+v", code, body)
	}
	snapshot = body["index"].(map[string]any)
	if snapshot["exists"] != false {
		t.Fatalf("removed-index snapshot = %+v", snapshot)
	}
}

func TestNewHandlerFreshIndexIsNotRewritten(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	writeServerTestFiles(t, root, map[string]string{"doc.md": "# Doc\n\nfresh token\n"})
	if _, err := index.Build(index.Options{Home: home, Root: root}); err != nil {
		t.Fatal(err)
	}
	before, err := index.Status(index.Options{Home: home, Root: root})
	if err != nil {
		t.Fatal(err)
	}
	handler, closeFn := newServerTestHandler(t, root, home)
	defer closeFn()
	_ = handler
	after, err := index.Status(index.Options{Home: home, Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if !after.Exists || after.BuiltAt != before.BuiltAt {
		t.Fatalf("fresh index rewritten: before=%s after=%s", before.BuiltAt, after.BuiltAt)
	}
}

func TestNewHandlerFailsOnUnreadableIndex(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	writeServerTestFiles(t, root, map[string]string{"doc.md": "# Doc\n"})
	resolved, err := index.ResolveRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(index.IndexDir(home, resolved), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(index.IndexPath(home, resolved), []byte("not a gzip index"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := NewHandler(context.Background(), Options{Worktree: root, Home: home, Version: "test"}); err == nil {
		t.Fatal("NewHandler accepted an unreadable index")
	} else if !strings.Contains(err.Error(), "rebuild") {
		t.Fatalf("unreadable-index error = %v, want rebuild guidance", err)
	}
}
