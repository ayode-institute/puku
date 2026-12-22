// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestHelperProviderServer(t *testing.T) {
	if os.Getenv("PUKU_TEST_PROVIDER_HELPER") != "1" {
		return
	}
	addr := ""
	for i, a := range os.Args {
		if a == "--" && i+1 < len(os.Args) {
			addr = os.Args[i+1]
		}
	}
	if addr == "" {
		os.Exit(2)
	}
	var calls atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id,omitempty"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("MCP-Protocol-Version", "2025-06-18")
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		result := any(map[string]any{})
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{
				{"name": "echo", "description": "Echo input", "inputSchema": map[string]any{"type": "object"}},
				{"name": "count", "description": "Count calls", "inputSchema": map[string]any{"type": "object"}},
			}}
		case "tools/call":
			var p struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			calls.Add(1)
			text := fmt.Sprintf("%s:%s:%d", p.Name, strings.TrimSpace(string(p.Arguments)), calls.Load())
			result = map[string]any{
				"content":           []map[string]any{{"type": "text", "text": text}},
				"structuredContent": map[string]any{"text": text},
				"isError":           false,
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	})
	http.ListenAndServe(addr, mux)
	os.Exit(0)
}

func setupGitRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-q")
	runGit("config", "user.email", "test@example.invalid")
	runGit("config", "user.name", "Test")
	return root
}

func commitAll(t *testing.T, root string) {
	t.Helper()
	cmd := exec.Command("git", "-C", root, "add", "-A")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}
	cmd = exec.Command("git", "-C", root, "commit", "-q", "-m", "test")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, out)
	}
}

func TestCommandProviderToolsAndCall(t *testing.T) {
	root := setupGitRepo(t)
	home := t.TempDir()
	t.Setenv("PUKU_TEST_PROVIDER_HELPER", "1")
	cfg := fmt.Sprintf(`{"providers":[{"id":"demo","protocol":1,"transport":"mcp-http","command":["%s","-test.run=^TestHelperProviderServer$","--","{addr}"]}]}`, strings.ReplaceAll(os.Args[0], `"`, `\"`))
	if err := os.WriteFile(filepath.Join(root, ".puku.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	commitAll(t, root)
	mgr, err := NewManager(root, home)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	tools, statuses, err := mgr.Tools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 2 || tools[0].Name != "provider.demo.count" || tools[1].Name != "provider.demo.echo" {
		t.Fatalf("tools = %+v statuses=%+v", tools, statuses)
	}
	if len(statuses) != 1 || statuses[0].State != "ready" || statuses[0].Error != "" {
		t.Fatalf("statuses = %+v", statuses)
	}
	raw, err := mgr.Call(context.Background(), "provider.demo.echo", json.RawMessage(`{"text":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"structuredContent"`) {
		t.Fatalf("raw result = %s", raw)
	}
}

func TestStaticProviderCacheAndInvalidation(t *testing.T) {
	root := setupGitRepo(t)
	home := t.TempDir()
	// Use a small inline handler with a real httptest server.
	var calls int64
	srv := newTestProviderServer(t, &calls)
	cfg := fmt.Sprintf(`{"providers":[{"id":"demo","transport":"mcp-http","url":"%s/mcp","tools":["echo"]}]}`, srv)
	if err := os.WriteFile(filepath.Join(root, ".puku.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	commitAll(t, root)
	mgr, err := NewManager(root, home)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	ctx := context.Background()
	args := json.RawMessage(`{"x":1}`)
	if _, err := mgr.Call(ctx, "provider.demo.echo", args); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Call(ctx, "provider.demo.echo", args); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt64(&calls); got != 1 {
		t.Fatalf("calls after cached repeat = %d, want 1", got)
	}
	if _, err := mgr.Call(ctx, "provider.demo.echo", json.RawMessage(`{"x":2}`)); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt64(&calls); got != 2 {
		t.Fatalf("calls after arg change = %d, want 2", got)
	}
	if err := os.WriteFile(filepath.Join(root, "dirty.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Call(ctx, "provider.demo.echo", args); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt64(&calls); got != 3 {
		t.Fatalf("calls in dirty worktree = %d, want 3", got)
	}
	_ = os.Remove(filepath.Join(root, "dirty.txt"))
	if err := os.WriteFile(filepath.Join(root, "tracked.txt"), []byte("change"), 0o600); err != nil {
		t.Fatal(err)
	}
	commitAll(t, root)
	if _, err := mgr.Call(ctx, "provider.demo.echo", args); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt64(&calls); got != 4 {
		t.Fatalf("calls after new commit = %d, want 4", got)
	}
}

func TestProviderFailureIsolation(t *testing.T) {
	root := setupGitRepo(t)
	home := t.TempDir()
	var calls int64
	srv := newTestProviderServer(t, &calls)
	cfg := fmt.Sprintf(`{"providers":[
		{"id":"bad","command":["./missing-provider","{addr}"]},
		{"id":"good","url":"%s/mcp"}
	]}`, srv)
	if err := os.WriteFile(filepath.Join(root, ".puku.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	commitAll(t, root)
	mgr, err := NewManager(root, home)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	tools, statuses, err := mgr.Tools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name != "provider.good.echo" {
		t.Fatalf("tools = %+v statuses=%+v", tools, statuses)
	}
	if len(statuses) != 2 || statuses[0].ID != "bad" || statuses[0].State != "error" || statuses[1].State != "ready" {
		t.Fatalf("statuses = %+v", statuses)
	}
	if _, err := mgr.Call(context.Background(), "provider.bad.echo", json.RawMessage(`{}`)); err == nil {
		t.Fatalf("expected bad provider call error")
	}
	if _, err := mgr.Call(context.Background(), "provider.good.echo", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("good provider call: %v", err)
	}
}

func TestProviderConfigValidation(t *testing.T) {
	for _, content := range []string{
		`{"providers":[{"id":"bad id"}]}`,
		`{"providers":[{"id":"a"},{"id":"a"}]}`,
		`{"providers":[{"id":"a","protocol":9,"url":"http://x/mcp"}]}`,
		`{"providers":[{"id":"a","transport":"stdio","url":"http://x/mcp"}]}`,
		`{"providers":[{"id":"a"}]}`,
	} {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, ".puku.json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := NewManager(root, t.TempDir()); err == nil {
			t.Fatalf("expected validation error for %s", content)
		}
	}
}

// newTestProviderServer starts a minimal MCP HTTP server and returns its URL.
// newTestProviderServer starts a minimal MCP HTTP server and returns its URL.
func newTestProviderServer(t *testing.T, calls *int64) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id,omitempty"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("MCP-Protocol-Version", "2025-06-18")
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		result := any(map[string]any{})
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-06-18"}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{
				{"name": "echo", "description": "Echo input", "inputSchema": map[string]any{"type": "object"}},
			}}
		case "tools/call":
			var p struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			if calls != nil {
				*calls++
			}
			result = map[string]any{
				"content": []map[string]any{{"type": "text", "text": strings.TrimSpace(string(p.Arguments))}},
				"isError": false,
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}
