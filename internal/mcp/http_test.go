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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func postMCP(t *testing.T, handler http.Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestHTTPHandlerHealthAndMCP(t *testing.T) {
	q := &fakeQuerier{}
	srv := NewServer(q, "/tmp/root", "test-version")
	handler := NewHTTPHandler(srv, "test-version")
	health := httptest.NewRecorder()
	handler.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/", nil))
	if health.Code != http.StatusOK || !strings.Contains(health.Body.String(), `"mode":"mcp-http"`) {
		t.Fatalf("health status=%d body=%s", health.Code, health.Body.String())
	}
	rec := postMCP(t, handler, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	if rec.Code != http.StatusOK || rec.Header().Get("MCP-Protocol-Version") != "2025-06-18" {
		t.Fatalf("initialize status=%d headers=%v body=%s", rec.Code, rec.Header(), rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["result"].(map[string]any)["serverInfo"].(map[string]any)["name"] != "puku" {
		t.Fatalf("initialize response = %+v", resp)
	}
	rec = postMCP(t, handler, `{"jsonrpc":"2.0","id":4,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"supportedVersions":["2026-07-28"]`) {
		t.Fatalf("server/discover status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = postMCP(t, handler, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	var list struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Result.Tools) != 15 {
		t.Fatalf("tools/list status=%d err=%v body=%s", rec.Code, err, rec.Body.String())
	}
	rec = postMCP(t, handler, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"code_graph_affected","arguments":{"symbol":"A"}}}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"isError":false`) {
		t.Fatalf("tools/call status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = postMCP(t, handler, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("notification status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/mcp", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp status=%d", rec.Code)
	}
	rec = postMCP(t, handler, `{`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "-32700") {
		t.Fatalf("parse error status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHTTPHandlerRejectsForeignOrigin(t *testing.T) {
	handler := NewHTTPHandler(NewServer(&fakeQuerier{}, "/tmp/root", "v"), "v")
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{}`))
	req.Header.Set("Origin", "https://example.com")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("foreign origin status=%d", rec.Code)
	}
	ctx := context.Background()
	_ = ctx
}

func TestHTTPReadinessReportsIndex(t *testing.T) {
	srv := NewServer(&fakeQuerier{}, "/tmp/root", "v")
	ready := map[string]any{
		"exists": true, "stale": false, "built_at": "2026-01-01T00:00:00Z",
		"built_at_commit": "abc", "current_commit": "abc", "checked_at": "2026-01-01T00:00:00Z",
	}
	handler := NewHTTPHandlerWithOptions(srv, "v", HTTPOptions{Readiness: func() map[string]any { return ready }})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("ready status = %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["ready"] != true {
		t.Fatalf("ready = %v", body["ready"])
	}
	snapshot, ok := body["index"].(map[string]any)
	if !ok || snapshot["built_at_commit"] != "abc" || snapshot["stale"] != false {
		t.Fatalf("index snapshot = %+v", body["index"])
	}
	missing := map[string]any{"exists": false, "stale": true, "checked_at": "2026-01-01T00:00:00Z"}
	handler = NewHTTPHandlerWithOptions(srv, "v", HTTPOptions{Readiness: func() map[string]any { return missing }})
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing status = %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["ready"] != false {
		t.Fatalf("missing ready = %v", body["ready"])
	}
	legacy := NewHTTPHandler(srv, "v")
	rec = httptest.NewRecorder()
	legacy.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"mode":"mcp-http"`) {
		t.Fatalf("legacy status=%d body=%s", rec.Code, rec.Body.String())
	}
	var legacyBody map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &legacyBody); err != nil {
		t.Fatal(err)
	}
	if _, ok := legacyBody["ready"]; ok {
		t.Fatalf("legacy body should omit readiness: %+v", legacyBody)
	}
}
