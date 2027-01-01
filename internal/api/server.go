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
	"strings"
	"sync"
	"time"

	"github.com/ayode-institute/puku/internal/index"
	"github.com/ayode-institute/puku/internal/provider"
)

type cachedRoot struct {
	mu           sync.Mutex
	modTime      time.Time
	size         int64
	graph        *index.Engine
	search       *index.Engine
	searchVector *index.Engine
}

type engineKind int

const (
	engineGraph engineKind = iota
	engineSearch
	engineSearchVectors
)

type cachedProviderManager struct {
	manager *provider.Manager
	modTime time.Time
	size    int64
	exists  bool
}

// Server is the daemon HTTP-over-Unix-socket query server.
type Server struct {
	home    string
	logDir  string
	logger  *log.Logger
	timeout time.Duration
	mu      sync.Mutex
	cache   map[string]*cachedRoot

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
		home: home, logDir: logDir, timeout: QueryTimeoutFromEnv(),
		cache:     map[string]*cachedRoot{},
		providers: map[string]*cachedProviderManager{},
	}
}

// DefaultQueryTimeout bounds a local index load/query unless overridden by
// PUKU_QUERY_TIMEOUT (a Go duration or a number of seconds).
const DefaultQueryTimeout = 2 * time.Minute

func QueryTimeoutFromEnv() time.Duration {
	raw := strings.TrimSpace(os.Getenv("PUKU_QUERY_TIMEOUT"))
	if raw == "" {
		return DefaultQueryTimeout
	}
	if duration, err := time.ParseDuration(raw); err == nil && duration > 0 {
		return duration
	}
	if seconds, err := time.ParseDuration(raw + "s"); err == nil && seconds > 0 {
		return seconds
	}
	return DefaultQueryTimeout
}

// SetQueryTimeout overrides this server's per-request timeout.
func (s *Server) SetQueryTimeout(duration time.Duration) { s.timeout = duration }

func (s *Server) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if s.timeout <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, s.timeout)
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

func (s *Server) rootCache(resolved string) *cachedRoot {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.cache[resolved]
	if c == nil {
		c = &cachedRoot{}
		s.cache[resolved] = c
	}
	return c
}

func (s *Server) engineFor(ctx context.Context, root string, kind engineKind) (*index.Engine, error) {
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
	c := s.rootCache(resolved)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.modTime.Equal(info.ModTime()) || c.size != info.Size() {
		c.graph, c.search, c.searchVector = nil, nil, nil
		c.modTime, c.size = info.ModTime(), info.Size()
	}
	switch kind {
	case engineGraph:
		if c.graph == nil {
			idx, err := index.LoadGraphIndexContext(ctx, s.home, resolved)
			if err != nil {
				return nil, err
			}
			c.graph = index.NewEngine(idx)
		}
		return c.graph, nil
	case engineSearch:
		if c.searchVector != nil {
			return c.searchVector, nil
		}
		if c.search == nil {
			idx, err := index.LoadSearchIndexContext(ctx, s.home, resolved, false)
			if err != nil {
				return nil, err
			}
			c.search = index.NewEngine(idx)
		}
		return c.search, nil
	case engineSearchVectors:
		if c.searchVector == nil {
			idx, err := index.LoadSearchIndexContext(ctx, s.home, resolved, true)
			if err != nil {
				return nil, err
			}
			c.searchVector = index.NewEngine(idx)
		}
		return c.searchVector, nil
	default:
		return nil, fmt.Errorf("unknown engine kind %d", kind)
	}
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
	ctx, cancel := s.withTimeout(r.Context())
	defer cancel()
	result, err := s.execute(ctx, req)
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
	if err := ctx.Err(); err != nil {
		return nil, err
	}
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
	var kind engineKind
	switch req.Op {
	case "affected", "callers", "callees", "references", "symbol", "explain", "path", "structure", "related":
		kind = engineGraph
	case "lexical", "exact":
		kind = engineSearch
	case "semantic", "hybrid":
		kind = engineSearchVectors
	default:
		return nil, fmt.Errorf("unknown op %q", req.Op)
	}
	eng, err := s.engineFor(ctx, req.Root, kind)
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
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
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
