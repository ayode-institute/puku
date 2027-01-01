// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package api

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ayode-institute/puku/internal/index"
)

func TestConcurrentQueriesShareOneRootCacheAndRequestTimeout(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n\nfunc Alpha() { Beta() }\nfunc Beta() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := index.Build(index.Options{Home: home, Root: root}); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(home)
	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := srv.Execute(context.Background(), Request{Op: "callers", Root: root, Symbol: "Beta", Depth: 1}); err != nil {
				errCh <- err
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent query: %v", err)
	}
	resolved, err := index.ResolveRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	srv.mu.Lock()
	cached := srv.cache[resolved]
	srv.mu.Unlock()
	if cached == nil || cached.graph == nil {
		t.Fatalf("shared root cache not populated: %+v", cached)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := srv.Execute(canceled, Request{Op: "callers", Root: root, Symbol: "Beta", Depth: 1}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled server query = %v, want context.Canceled", err)
	}

	tiny := NewServer(home)
	tiny.SetQueryTimeout(time.Nanosecond)
	timeoutCtx, timeoutCancel := tiny.withTimeout(context.Background())
	defer timeoutCancel()
	<-timeoutCtx.Done()
	if !errors.Is(timeoutCtx.Err(), context.DeadlineExceeded) {
		t.Fatalf("withTimeout = %v, want DeadlineExceeded", timeoutCtx.Err())
	}
}
