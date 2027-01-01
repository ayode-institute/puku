// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package api

import (
	"context"
	"encoding/json"
	"time"
)

// LocalQuerier executes puku queries in-process against the shared index store.
type LocalQuerier struct {
	server *Server
}

// NewLocalQuerier creates an in-process query service for home.
func NewLocalQuerier(home string) *LocalQuerier {
	return &LocalQuerier{server: NewServer(home)}
}

// NewLocalQuerierWithTimeout creates an in-process query service with an
// explicit per-request timeout (zero keeps the environment/default value).
func NewLocalQuerierWithTimeout(home string, timeout time.Duration) *LocalQuerier {
	server := NewServer(home)
	if timeout > 0 {
		server.SetQueryTimeout(timeout)
	}
	return &LocalQuerier{server: server}
}

// Do executes one query request.
func (l *LocalQuerier) Do(ctx context.Context, req Request) (json.RawMessage, error) {
	return l.server.Execute(ctx, req)
}

// Close releases provider processes started for this querier.
func (l *LocalQuerier) Close() {
	l.server.closeProviders()
}
