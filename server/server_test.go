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
	"path/filepath"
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
