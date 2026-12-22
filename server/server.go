// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package server exposes puku's MCP server as an embeddable HTTP endpoint.
package server

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/ayode-institute/puku/internal/api"
	"github.com/ayode-institute/puku/internal/index"
	"github.com/ayode-institute/puku/internal/mcp"
)

// Options configures the embedded HTTP MCP server.
type Options struct {
	Worktree string
	Home     string
	Version  string
	Logger   *log.Logger
}

// NewHandler creates the HTTP MCP handler for one worktree.
func NewHandler(ctx context.Context, opts Options) (http.Handler, func(), error) {
	home := opts.Home
	if home == "" {
		home = index.Home()
	}
	worktree := opts.Worktree
	if worktree == "" {
		worktree = "."
	}
	resolved, err := index.ResolveRoot(worktree)
	if err != nil {
		return nil, nil, err
	}
	querier := api.NewLocalQuerier(home)
	srv := mcp.NewServer(querier, resolved, opts.Version)
	if opts.Logger != nil {
		srv.SetLogger(opts.Logger)
	}
	return mcp.NewHTTPHandler(srv, opts.Version), querier.Close, nil
}

// Serve listens on a loopback/TCP address and serves the HTTP MCP endpoint until
// ctx is cancelled.
func Serve(ctx context.Context, listen string, opts Options) error {
	if listen == "" {
		listen = "127.0.0.1:0"
	}
	handler, closeFn, err := NewHandler(ctx, opts)
	if err != nil {
		return err
	}
	defer closeFn()
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	httpServer := &http.Server{Handler: handler}
	errCh := make(chan error, 1)
	go func() { errCh <- httpServer.Serve(ln) }()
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
