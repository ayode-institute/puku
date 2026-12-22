// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const defaultMCPProtocolVersion = "2025-06-18"

// Tool is one tool exposed by an MCP provider.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"inputSchema,omitempty"`
}

// ToolDef is an MCP tool definition exposed by puku.
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Client speaks JSON-RPC MCP over HTTP.
type Client struct {
	endpoint        string
	http            *http.Client
	mu              sync.Mutex
	nextID          int
	protocolVersion string
}

// NewClient creates a client for an MCP HTTP endpoint.
func NewClient(endpoint string) *Client {
	return &Client{
		endpoint: endpoint,
		http:     &http.Client{Timeout: 60 * time.Second},
	}
}

func (c *Client) rpc(ctx context.Context, method string, params any, notification bool) (json.RawMessage, http.Header, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	req := rpcRequest{JSONRPC: "2.0", Method: method, Params: params}
	if !notification {
		c.nextID++
		req.ID = c.nextID
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if !notification && method != "initialize" && c.protocolVersion != "" {
		httpReq.Header.Set("MCP-Protocol-Version", c.protocolVersion)
	}
	resp, err := c.http.Do(httpReq)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, nil, err
	}
	if notification {
		if resp.StatusCode >= 400 {
			return nil, resp.Header, fmt.Errorf("provider notification %s status %d: %s", method, resp.StatusCode, strings.TrimSpace(string(data)))
		}
		return nil, resp.Header, nil
	}
	var out rpcResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, resp.Header, fmt.Errorf("decode provider response: %w", err)
	}
	if out.Error != nil {
		return nil, resp.Header, fmt.Errorf("provider error %d: %s", out.Error.Code, out.Error.Message)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.Header, fmt.Errorf("provider status %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return out.Result, resp.Header, nil
}

// Initialize performs the MCP initialize handshake.
func (c *Client) Initialize(ctx context.Context) error {
	params := map[string]any{
		"protocolVersion": defaultMCPProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "puku", "version": "0.1.0"},
	}
	result, headers, err := c.rpc(ctx, "initialize", params, false)
	if err != nil {
		return err
	}
	protocol := strings.TrimSpace(headers.Get("MCP-Protocol-Version"))
	if protocol == "" {
		var parsed struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if json.Unmarshal(result, &parsed) == nil {
			protocol = parsed.ProtocolVersion
		}
	}
	if protocol == "" {
		protocol = defaultMCPProtocolVersion
	}
	c.mu.Lock()
	c.protocolVersion = protocol
	c.mu.Unlock()
	_, _, _ = c.rpc(ctx, "notifications/initialized", map[string]any{}, true)
	return nil
}

// ListTools lists the provider's tools.
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	result, _, err := c.rpc(ctx, "tools/list", map[string]any{}, false)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Tools []Tool `json:"tools"`
	}
	if err := json.Unmarshal(result, &parsed); err != nil {
		return nil, err
	}
	for i := range parsed.Tools {
		if parsed.Tools[i].InputSchema == nil {
			parsed.Tools[i].InputSchema = map[string]any{"type": "object"}
		}
	}
	return parsed.Tools, nil
}

// CallTool invokes a provider tool and returns its raw MCP result.
func (c *Client) CallTool(ctx context.Context, name string, arguments json.RawMessage) (json.RawMessage, error) {
	if len(arguments) == 0 || string(arguments) == "null" {
		arguments = json.RawMessage(`{}`)
	}
	if !json.Valid(arguments) {
		return nil, fmt.Errorf("provider tool arguments are not valid JSON")
	}
	params := map[string]any{
		"name":      name,
		"arguments": arguments,
	}
	result, _, err := c.rpc(ctx, "tools/call", params, false)
	if err != nil {
		return nil, err
	}
	return result, nil
}
