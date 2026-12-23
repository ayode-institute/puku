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
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/ayode-institute/puku/internal/index"
	"github.com/ayode-institute/puku/internal/provider"
)

type cachedEngine struct {
	engine  *index.Engine
	modTime time.Time
	size    int64
}

type cachedProviderManager struct {
	manager *provider.Manager
	modTime time.Time
	size    int64
	exists  bool
}

// Server is the daemon HTTP-over-Unix-socket query server.
type Server struct {
	home   string
	logDir string
	logger *log.Logger
	mu     sync.Mutex
	cache  map[string]*cachedEngine

	provMu    sync.Mutex
	providers map[string]*cachedProviderManager
}

// NewServer creates a daemon server using home as its cache root.
func NewServer(home string) *Server {
	return NewServerWithLogDir(home, "")
}

// NewServerWithLogDir creates a daemon server with provider logs under logDir.
func NewServerWithLogDir(home, logDir string) *Server {
	if home == "" {
		home = index.Home()
	}
	return &Server{
		home: home, logDir: logDir,
		cache:     map[string]*cachedEngine{},
		providers: map[string]*cachedProviderManager{},
	}
}

// SetLogger sets the daemon logger.
func (s *Server) SetLogger(l *log.Logger) { s.logger = l }

func (s *Server) logf(format string, args ...any) {
	if s.logger != nil {
		s.logger.Printf(format, args...)
	}
}

func (s *Server) providerManagerFor(root string) (*provider.Manager, error) {
	resolved, err := index.ResolveRoot(root)
	if err != nil {
		return nil, err
	}
	cfgPath := filepath.Join(resolved, ".puku.json")
	var mod time.Time
	var size int64
	exists := false
	if info, err := os.Stat(cfgPath); err == nil {
		mod, size, exists = info.ModTime(), info.Size(), true
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	s.provMu.Lock()
	defer s.provMu.Unlock()
	if c, ok := s.providers[resolved]; ok && c.exists == exists && c.modTime.Equal(mod) && c.size == size {
		return c.manager, nil
	}
	if c, ok := s.providers[resolved]; ok && c.manager != nil {
		_ = c.manager.Close()
	}
	mgr, err := provider.NewManagerWithLogDir(resolved, s.home, s.logDir)
	if err != nil {
		delete(s.providers, resolved)
		return nil, err
	}
	s.providers[resolved] = &cachedProviderManager{manager: mgr, modTime: mod, size: size, exists: exists}
	return mgr, nil
}

func (s *Server) closeProviders() {
	s.provMu.Lock()
	defer s.provMu.Unlock()
	for root, c := range s.providers {
		if c.manager != nil {
			_ = c.manager.Close()
		}
		delete(s.providers, root)
	}
}

func (s *Server) engineFor(root string) (*index.Engine, error) {
	resolved, err := index.ResolveRoot(root)
	if err != nil {
		return nil, err
	}
	path := index.IndexPath(s.home, resolved)
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w for %s (run puku index build)", index.ErrNoIndex, resolved)
		}
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.cache[resolved]; ok && c.modTime.Equal(info.ModTime()) && c.size == info.Size() {
		return c.engine, nil
	}
	idx, err := index.LoadIndex(s.home, resolved)
	if err != nil {
		return nil, err
	}
	eng := index.NewEngine(idx)
	s.cache[resolved] = &cachedEngine{engine: eng, modTime: info.ModTime(), size: info.Size()}
	return eng, nil
}

func (s *Server) handleQuery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, Response{Error: err.Error(), Kind: "error"})
		return
	}
	result, err := s.execute(r.Context(), req)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, index.ErrAmbiguous) || errors.Is(err, index.ErrNotFound) || errors.Is(err, index.ErrNoIndex) {
			status = http.StatusNotFound
		}
		s.logf("query op=%s root=%s error=%v", req.Op, req.Root, err)
		resp := Response{Error: err.Error(), Kind: ClassifyError(err)}
		var amb *index.AmbiguousError
		if errors.As(err, &amb) {
			resp.Query = amb.Query
			resp.Candidates, resp.CandidateTotal = amb.BoundedCandidates(index.MaxAmbiguousCandidates)
		}
		writeJSON(w, status, resp)
		return
	}
	raw, err := json.Marshal(result)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, Response{Error: err.Error(), Kind: "error"})
		return
	}
	writeJSON(w, http.StatusOK, Response{Result: raw})
}

func (s *Server) execute(ctx context.Context, req Request) (any, error) {
	if req.Op == "status" {
		return index.Status(index.Options{Home: s.home, Root: req.Root})
	}
	if req.Op == "provider_tools" {
		mgr, err := s.providerManagerFor(req.Root)
		if err != nil {
			return nil, err
		}
		tools, statuses, err := mgr.Tools(ctx)
		if err != nil {
			return nil, err
		}
		if tools == nil {
			tools = []provider.ToolDef{}
		}
		if statuses == nil {
			statuses = []provider.Status{}
		}
		return map[string]any{"tools": tools, "providers": statuses}, nil
	}
	if req.Op == "provider_call" {
		mgr, err := s.providerManagerFor(req.Root)
		if err != nil {
			return nil, err
		}
		return mgr.Call(ctx, req.ProviderTool, req.Arguments)
	}
	eng, err := s.engineFor(req.Root)
	if err != nil {
		return nil, err
	}
	switch req.Op {
	case "affected":
		return eng.Affected(req.Symbol, req.Relations, req.Depth)
	case "callers":
		depth := req.Depth
		if depth == 0 {
			depth = 1
		}
		return eng.Callers(req.Symbol, depth)
	case "callees":
		depth := req.Depth
		if depth == 0 {
			depth = 1
		}
		return eng.Callees(req.Symbol, depth)
	case "references":
		depth := req.Depth
		if depth == 0 {
			depth = 1
		}
		return eng.References(req.Symbol, depth)
	case "symbol":
		return eng.FindSymbol(req.Symbol, req.Limit), nil
	case "explain":
		return eng.Explain(req.Symbol)
	case "path":
		return eng.Path(req.From, req.To)
	case "lexical":
		return eng.SearchLexical(req.Query, index.LexicalOptions{PathPrefix: req.PathPrefix, Limit: req.Limit}), nil
	case "exact":
		return eng.SearchExact(req.Query, index.ExactOptions{
			PathPrefix: req.PathPrefix, CaseSensitive: req.CaseSensitive,
			Limit: req.Limit, All: req.All,
		}), nil
	case "structure":
		return eng.Structure(req.Symbol)
	case "related":
		depth := req.Depth
		if depth == 0 {
			depth = 1
		}
		return eng.Related(req.Symbol, depth)
	case "semantic":
		return eng.SemanticSearch(ctx, req.Query, index.SemanticOptions{
			PathPrefix: req.PathPrefix, Limit: req.Limit, IncludeUncurated: req.IncludeUncurated,
		})
	case "hybrid":
		return eng.HybridSearch(ctx, req.Query, index.HybridOptions{
			PathPrefix: req.PathPrefix, Limit: req.Limit, CandidateLimit: req.CandidateLimit,
			IncludeUncurated: req.IncludeUncurated, NoRerank: req.NoRerank,
		})
	default:
		return nil, fmt.Errorf("unknown op %q", req.Op)
	}
}

// Execute runs one query request in-process and returns its JSON result.
func (s *Server) Execute(ctx context.Context, req Request) (json.RawMessage, error) {
	result, err := s.execute(ctx, req)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "service": "puku-daemon"})
	})
	mux.HandleFunc("/v1/query", s.handleQuery)
	return mux
}

// Serve listens on socket until ctx is cancelled.
func (s *Server) Serve(ctx context.Context, socket string) error {
	if socket == "" {
		socket = DefaultSocket(s.home)
	}
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		return err
	}
	if c, err := NewClient(socket); err == nil {
		if c.Health(ctx) == nil {
			return fmt.Errorf("daemon already listening on %s", socket)
		}
	}
	_ = os.Remove(socket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		ln.Close()
		return err
	}
	defer func() {
		s.closeProviders()
		ln.Close()
		os.Remove(socket)
	}()
	httpServer := &http.Server{Handler: s.handler()}
	errCh := make(chan error, 1)
	go func() {
		errCh <- httpServer.Serve(ln)
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
