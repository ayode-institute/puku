<!--
© 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
SPDX-License-Identifier: MIT

Licensed under the MIT License. See LICENSE in the repository root.
https://ayode.institute
-->

# This repository

Puku is a local code-graph index and query service for source repositories. It
builds persistent per-worktree indexes, serves code-graph and text-search
queries, and exposes a CLI, daemon, stdio MCP server, streamable HTTP MCP
transport, and repository-local MCP providers.

## Layout

| Path | What lives there |
|---|---|
| `cmd/puku` | the CLI and daemon/MCP entry points |
| `internal/index` | file extraction, graph construction, vectors and search |
| `internal/graph` | graph types and traversal |
| `internal/query`, `internal/api`, `internal/mcp`, `internal/provider` | query service, daemon API, MCP and provider loading |
| `internal/embed` | local embedding and reranking helpers |
| `server/` | embeddable HTTP MCP server package |
| `docs/` | the implementation plan and design notes |
| `scripts/` | build and install scripts |

## Commands

| Command | What it proves |
|---|---|
| `make check` | `gofmt`, `go vet ./...`, and `go test ./...` |
| `make race` | the full suite under the race detector |
| `./scripts/build.sh` | the CLI builds with revision and date stamps |
| `./scripts/install.sh --check` | the installer prerequisites and binary are present |

## Environment

Go 1.26.3 or newer, Git and Linux. Tests use temporary directories and
synthetic fixtures and must not require network access. Indexes live outside
indexed worktrees in the configured cache directory.

## Invariants that must hold

- Indexed repositories are read-only; puku writes only to its cache directory,
  logs and local daemon socket.
- The runtime is standard-library-only unless a dependency is explicitly
  reviewed and documented.
- The CLI, daemon, stdio MCP and HTTP MCP interfaces expose the same graph and
  search results; an unavailable or stale index is reported, never guessed.
- Apply the public MIT header to commentable sources and include `LICENSE` in
  distributions.
- Keep public output free of client-specific vocabulary, private paths, tracker
  numbers, review codes and private citations.

## Code search

`.puku.json` configures the curated documentation and source paths used by
puku's semantic and hybrid search. When puku is available, use
`puku query callers|affected|symbol|references|explain` for code-graph
questions and `puku query lexical|exact|semantic|hybrid` for text evidence; the
index must exist (`puku index build` or `puku index refresh`). Puku is a static
index: verify cited files and never treat an unavailable or stale index as
coverage.

## Out of scope

Client-specific vocabulary, private deployment state, and any index behaviour
that requires modifying an indexed repository.
