// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package api

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ayode-institute/puku/internal/index"
)

func TestDaemonQueryAndReload(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	write := func(rel, content string) {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.go", "package a\n\nfunc A() { B() }\nfunc B() {}\n")
	write("doc.md", "# Doc\n\nDocumentation mentions func usage.\n")
	if _, err := index.Build(index.Options{Home: home, Root: root}); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(shortTempDir(t), "puku.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := NewServer(home)
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ctx, socket) }()
	client, err := NewClient(socket)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if err := client.Health(ctx); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("daemon did not start: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	raw, err := client.Do(ctx, Request{Op: "callers", Root: root, Symbol: "B", Depth: 1})
	if err != nil {
		t.Fatalf("callers: %v", err)
	}
	var res index.NeighborResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 1 || res.Hits[0].Node.Label != "A" {
		t.Fatalf("callers result = %+v", res)
	}
	// Refresh the index and confirm the daemon reloads it.
	write("a.go", "package a\n\nfunc A() { B() }\nfunc B() {}\nfunc C() { B() }\n")
	if _, err := index.Refresh(index.Options{Home: home, Root: root}); err != nil {
		t.Fatal(err)
	}
	raw, err = client.Do(ctx, Request{Op: "callers", Root: root, Symbol: "B", Depth: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 2 {
		t.Fatalf("reloaded callers = %+v", res.Hits)
	}
	// Lexical, exact, and document-structure operations are served.
	raw, err = client.Do(ctx, Request{Op: "lexical", Root: root, Query: "func"})
	if err != nil {
		t.Fatalf("lexical: %v", err)
	}
	var lex index.LexicalResult
	if err := json.Unmarshal(raw, &lex); err != nil || len(lex.Hits) == 0 {
		t.Fatalf("lexical result = %+v err=%v", lex, err)
	}
	raw, err = client.Do(ctx, Request{Op: "exact", Root: root, Query: "Documentation"})
	if err != nil {
		t.Fatalf("exact: %v", err)
	}
	var ex index.ExactResult
	if err := json.Unmarshal(raw, &ex); err != nil || ex.Total == 0 {
		t.Fatalf("exact result = %+v err=%v", ex, err)
	}
	raw, err = client.Do(ctx, Request{Op: "structure", Root: root, Symbol: "doc.md"})
	if err != nil {
		t.Fatalf("structure: %v", err)
	}
	var st index.DocStructure
	if err := json.Unmarshal(raw, &st); err != nil || st.File.File != "doc.md" || len(st.Headings) != 1 {
		t.Fatalf("structure result = %+v err=%v", st, err)
	}
	raw, err = client.Do(ctx, Request{Op: "related", Root: root, Symbol: "doc.md"})
	if err != nil {
		t.Fatalf("related: %v", err)
	}
	raw, err = client.Do(ctx, Request{Op: "semantic", Root: root, Query: "Documentation"})
	if err != nil {
		t.Fatalf("semantic: %v", err)
	}
	var sem index.SemanticResult
	if err := json.Unmarshal(raw, &sem); err != nil || len(sem.Hits) == 0 {
		t.Fatalf("semantic result = %+v err=%v", sem, err)
	}
	raw, err = client.Do(ctx, Request{Op: "hybrid", Root: root, Query: "Documentation"})
	if err != nil {
		t.Fatalf("hybrid: %v", err)
	}
	var hyb index.HybridResult
	if err := json.Unmarshal(raw, &hyb); err != nil || len(hyb.Hits) == 0 {
		t.Fatalf("hybrid result = %+v err=%v", hyb, err)
	}
	// Missing index returns a classified error.
	other := t.TempDir()
	_, err = client.Do(ctx, Request{Op: "status", Root: other})
	if err != nil {
		t.Fatalf("status for unindexed root: %v", err)
	}
	_, err = client.Do(ctx, Request{Op: "callers", Root: other, Symbol: "A"})
	var remote *RemoteError
	if !errors.As(err, &remote) || !remote.IsNoIndex() {
		t.Fatalf("missing index error = %v, want no_index", err)
	}
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("daemon shutdown: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("daemon did not stop")
	}
}

func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "puku-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}
