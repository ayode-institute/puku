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

// NewHTTPHandler exposes the MCP server over Streamable HTTP.
// GET/HEAD / is a readiness endpoint and POST /mcp accepts JSON-RPC.
func NewHTTPHandler(server *Server, version string) http.Handler {
	return &httpHandler{server: server, version: version}
}

type httpHandler struct {
	server  *Server
	version string
}

func (h *httpHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/" {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "puku", "version": h.version, "mode": "mcp-http",
				"endpoint": "/mcp", "transport": "http",
			})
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
