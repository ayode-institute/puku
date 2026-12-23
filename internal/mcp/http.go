// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

const defaultHTTPProtocolVersion = "2025-06-18"

// HTTPOptions configures optional readiness reporting for the HTTP MCP handler.
type HTTPOptions struct {
	Version   string
	Readiness func() map[string]any
}

// NewHTTPHandler exposes the MCP server over Streamable HTTP.
// GET/HEAD / is a readiness endpoint and POST /mcp accepts JSON-RPC.
// A nil readiness function keeps the legacy readiness body.
func NewHTTPHandler(server *Server, version string) http.Handler {
	return NewHTTPHandlerWithOptions(server, version, HTTPOptions{})
}

// NewHTTPHandlerWithOptions exposes the MCP server with readiness reporting.
func NewHTTPHandlerWithOptions(server *Server, version string, opts HTTPOptions) http.Handler {
	if opts.Version == "" {
		opts.Version = version
	}
	return &httpHandler{server: server, version: opts.Version, readiness: opts.Readiness}
}

type httpHandler struct {
	server    *Server
	version   string
	readiness func() map[string]any
}

func (h *httpHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/" {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		body := map[string]any{
			"name": "puku", "version": h.version, "mode": "mcp-http",
			"endpoint": "/mcp", "transport": "http",
		}
		status := http.StatusOK
		if h.readiness != nil {
			snapshot := h.readiness()
			ready := true
			if exists, ok := snapshot["exists"].(bool); ok && !exists {
				ready = false
			}
			if stale, ok := snapshot["stale"].(bool); ok && stale {
				ready = false
			}
			body["ready"] = ready
			body["index"] = snapshot
			if !ready {
				status = http.StatusServiceUnavailable
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(body)
		}
		return
	}
	if r.URL.Path != "/mcp" {
		http.NotFound(w, r)
		return
	}
	if !allowedHTTPOrigin(r.Header.Get("Origin")) {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	body = []byte(strings.TrimSpace(string(body)))
	if len(body) == 0 {
		http.Error(w, "empty request", http.StatusBadRequest)
		return
	}
	response, ok := h.server.Handle(r.Context(), body)
	protocol := strings.TrimSpace(r.Header.Get("MCP-Protocol-Version"))
	if protocol == "" {
		var envelope struct {
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(body, &envelope) == nil {
			protocol = requestProtocolVersion(envelope.Params)
		}
	}
	if protocol == "" {
		protocol = defaultHTTPProtocolVersion
	}
	w.Header().Set("MCP-Protocol-Version", protocol)
	if !ok {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(response, '\n'))
}

func allowedHTTPOrigin(origin string) bool {
	if strings.TrimSpace(origin) == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// HandleHTTPRequest processes one HTTP-shaped request body for tests/embedding.
func (h *httpHandler) HandleRequest(ctx context.Context, body []byte) ([]byte, bool) {
	return h.server.Handle(ctx, body)
}
