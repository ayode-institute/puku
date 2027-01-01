<!--
© 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
SPDX-License-Identifier: MIT

Licensed under the MIT License. See LICENSE in the repository root.
https://ayode.institute
-->

# Puku implementation plan

## Purpose

Puku is a local, repository-agnostic retrieval service for source repositories.
It owns indexing, persistence, query execution, and a stable MCP interface so
agents and tools do not reimplement repository search per project.

The binary has one implementation and several modes:

- `puku daemon` — long-lived local service owning cached indexes and query execution.
- `puku mcp` — thin stdio MCP server bound to a worktree and forwarding to the daemon.
- `puku index` — explicit build, refresh, rebuild, and status commands.
- `puku query` — local read-only query commands over an existing index.

The implementation is Go with the standard library only. Indexes live outside
indexed repositories in a user cache directory. Indexed repositories are never
modified.

## Phase 1 — code-graph indexing and queries

Phase 1 delivers the complete code-graph loop: building the index, refreshing
it incrementally, rebuilding it from scratch, and consuming it through CLI and
MCP queries.

### 1. Storage and lifecycle

- Cache root defaults to `$XDG_CACHE_HOME/puku` (or `~/.cache/puku`), overridable
  by `PUKU_HOME` or `--home`.
- Each worktree gets an index directory keyed by a hash of its canonical root.
  Metadata records the canonical root, schema version, build time, git HEAD,
  dirty state, file hashes, and warnings.
- Index data is a versioned archive with separate metadata, graph, and
  file/chunk components plus a binary vector cache, giving deterministic
  ordering and lazy component loading.
- Writes are atomic: write a temporary file, sync, then rename. A lock file
  serializes concurrent build/refresh/rebuild operations for the same worktree.
- Commands:
  - `puku index build [path]` — create a new index; fail if one already exists.
  - `puku index refresh [path]` — incrementally update an existing index by
    comparing file content hashes, re-extracting only changed/new files, removing
    deleted files, and re-resolving the graph.
  - `puku index rebuild [path]` — remove the existing index for the worktree and
    build from scratch.
  - `puku index status [path]` — report presence, counts, built commit, current
    commit, and dirty state.
- File discovery uses `git ls-files -co --exclude-standard` when available, with
  a deterministic filesystem walk fallback. Generated/vendor/cache directories
  are excluded, binary and oversized files are skipped, and ignore rules are
  respected.

### 2. Extraction and graph model

The graph contains nodes and directed edges with provenance:

- Node fields: stable ID, label, kind, relative file, line, package/module,
  language, callable flag, heading level.
- Edge fields: source, target, relation, source file, source line, confidence.

Relations in Phase 1:

- `calls` — caller to callee
- `references` — non-call symbol reference
- `imports` / `imports_from` — file/package dependency
- `contains` / `defines` — structural ownership
- `method` — type/class to method
- `depends_on` — module dependency
- `links` — document-to-document or document-to-heading link

Built-in extractors:

- **Go** — `go/parser` AST extraction for packages, imports, functions,
  methods, types, constants/variables, calls, references, receiver/parameter
  types, and test files. Cross-package and method resolution uses module path,
  import aliases, package declarations, receiver types, and local variable types.
- **Python** — indentation-aware classes, functions, methods, imports, and call
  extraction with module/file resolution.
- **JavaScript/TypeScript** — functions, classes, methods, arrow/function
  assignments, imports/require/dynamic import, and calls.
- **Shell** — function definitions, source/dot imports, and calls to local
  functions.
- **SQL** — procedures/functions/tables/views/triggers, calls, and table
  references.
- **Go module files** — module declaration and `require` dependencies.
- **Markdown/MDX** — heading hierarchy, fenced-code-aware heading/link parsing,
  relative file and `#anchor` link resolution, and heading-aware chunks.
- **Plain text** — line-range chunks for lexical and exact search.
- **Other supported source files** — file node plus generic extraction.

Every indexed file gets a file node. Symbol nodes get stable file-qualified IDs
so refresh and cross-worktree comparisons are deterministic.

### 3. Query engine

The query engine loads an index into memory and builds lookup and adjacency
maps. It supports:

- `affected <symbol>` — reverse traversal over configurable relations with
  configurable depth; method/contains members are seeded as the starting point
  for type/class queries.
- `callers <symbol>` — reverse `calls` traversal.
- `callees <symbol>` — forward `calls` traversal.
- `references <symbol>` — reverse reference/import traversal.
- `symbol <query>` — ranked exact/bare/prefix/substring symbol search.
- `explain <symbol>` — node details plus incoming and outgoing edges.
- `path <from> <to>` — shortest undirected path between two nodes.
- `status` — index metadata and staleness information.
- `lexical <query>` — BM25 search over heading-aware document chunks.
- `exact <query>` — literal substring search with path, line, column, match, and
  snippet; supports case sensitivity, path-prefix filters, limits, and all
  occurrences for restatement checks.
- `structure <path>` — document headings plus outgoing and incoming links.
- `related <path>` — linked documents in either direction.

Symbol resolution accepts node ID, exact label, bare callable name (with or
without trailing `()`), file path, and unique substring. Ambiguous queries fail
with candidate lists rather than guessing. Results include file, line, relation,
and edge provenance.

### 4. Daemon and MCP

- The daemon listens on a user-only Unix socket under the cache/runtime
  directory. It exposes health and query endpoints, caches loaded indexes, and
  reloads when an index file changes.
- `puku mcp` is a thin stdio JSON-RPC MCP server. It binds a default worktree,
  connects to the daemon, and auto-starts a detached daemon if none is reachable.
- MCP tools:
  - `code_graph_affected`
  - `code_graph_callers`
  - `code_graph_callees`
  - `code_graph_references`
  - `code_graph_symbol`
  - `code_graph_explain`
  - `code_graph_path`
  - `code_graph_status`
  - `search_lexical`
  - `search_exact`
  - `docs_structure`
  - `docs_related`
- Tool arguments include an optional worktree override; otherwise the bound
  worktree is used. Tool results are structured JSON text content with
  provenance.

### 5. Verification

- Unit tests for every extractor using synthetic temporary repositories.
- Resolution tests for cross-file and cross-package Go calls, methods, tests,
  imports, and references.
- Index lifecycle tests for build, existing-index refusal, refresh with
  changed/added/removed files, rebuild, and status.
- Query tests for affected, callers, callees, references, symbol search,
  explain, path, ambiguity errors, and JSON output.
- Daemon/MCP tests over a temporary Unix socket and stdio transport, including
  initialize, tools/list, tools/call, and error handling.
- Embedding/reranker tests for deterministic normalization, local reranking,
  HTTP embedding/rerank adapters, curation filtering, vector reuse on refresh,
  and model mismatch handling.
- `make check` (gofmt, vet, tests) and `make race`.

### 6. Phase 1 non-goals

- Provider plugin loading and repository-specific query providers.
- Automatic integration into any consuming repository's worktree preparation.
- Automatic background watching or index refresh on query.
- Cross-repository merged graphs.

## Phase 2 — lexical, exact, and document structure (implemented)

Implemented in the current tree:

- Heading-aware chunks for Markdown/MDX and plain text, stored per file and
  refreshed incrementally with the rest of the index.
- BM25 lexical search with identifier/camel-case tokenization, path-prefix
  filters, snippets, and ranked chunk results.
- Literal exact substring search with line/column hits, snippets, case
  sensitivity, path-prefix filters, limits, and an all-occurrences mode for
  restatement discovery.
- Deterministic document structure: heading nodes and hierarchy edges, internal
  link edges, `#anchor` heading resolution, document outlines, incoming and
  outgoing links, and bidirectional related-document traversal.
- CLI and MCP tools for lexical search, exact search, document structure, and
  related documents.
- Index schema version 2 introduced document chunks and links (current schema is
  version 3 with code chunks and embeddings); older indexes report that rebuild
  is required.

Provider framework (implemented):

- Versioned repository-local provider manifest in `.puku.json` under
  `providers`: `id`, `protocol`, `transport: mcp-http`, `command` with `{addr}`
  substitution or static `url`, optional `working_directory`, optional `tools`
  allowlist.
- Subprocess lifecycle management with user-only provider logs, initialization
  handshake, MCP HTTP client, and cleanup on manager/server close.
- Exposed tool namespacing as `provider.<id>.<tool>` in MCP `tools/list`, MCP
  `tools/call`, CLI `provider list|status|call`, and daemon
  `provider_tools`/`provider_call` operations.
- Per-provider failure isolation: a bad provider reports an error status and
  does not disable built-in tools or healthy providers.
- In-memory daemon result cache keyed by worktree HEAD commit, `.puku.json` hash,
  provider specification, tool, canonical arguments, and executable size/mtime;
  dirty worktrees bypass the cache.

## Daemon lifecycle and logging (implemented)

- `puku daemon run|start|stop|shutdown|restart|status|logs` lifecycle commands.
- Lifetime exclusive `flock` PID lock at `<socket>.pid` with PID metadata
  (pid, socket, home, log directory, start time, version).
- Short-lived start lock at `<socket>.start.lock` used by `daemon start` and
  MCP auto-start so concurrent sessions converge on one daemon.
- `puku mcp` health-checks an existing daemon and attaches; otherwise it
  acquires the start lock and starts one detached daemon.
- Separate flat-file logs:
  - `logs/daemon-<timestamp>-<pid>/daemon.log`
  - `logs/daemon-<timestamp>-<pid>/provider-<id>-<worktree-key>.log`
  - `logs/mcp-<timestamp>-<pid>/mcp.log`
- MCP stdio stdout remains pure JSON-RPC; MCP session diagnostics go only to
  its per-session `mcp.log`.
- Canonical index status command is `puku index status [path]` (top-level
  `puku status` shortcut removed).

## Phase 3 — semantic and hybrid retrieval (implemented)

Implemented in the current tree:

- Declaration-aware code chunks alongside document chunks, stored per file and
  refreshed incrementally.
- Repository curation config (`.puku.json`): `curated_paths` allowlist,
  `exclude_paths` exclusion list, path/prefix/glob matching; semantic and hybrid
  queries default to curated chunks.
- Local embedding provider with deterministic feature-hashing default and an
  optional local OpenAI-compatible HTTP endpoint (`PUKU_EMBEDDING_URL`,
  `PUKU_EMBEDDING_MODEL`).
- Compact binary content-addressed vector cache (`vectors.bin`) with reuse by
  chunk text hash across refresh; embedding model/dimension metadata stored in
  the index, with mismatch detection and refresh/rebuild guidance.
- Local deterministic overlap/phrase reranker default and optional local HTTP
  reranker endpoint (`PUKU_RERANK_URL`, `PUKU_RERANK_MODEL`).
- Semantic cosine search and hybrid search using reciprocal rank fusion over
  lexical + semantic candidates, reranking of top candidates, and lexical,
  semantic, and rerank scores with snippets and provenance.
- CLI and MCP tools: `semantic`, `hybrid`, `search_semantic`, `search_hybrid`.
- Index schema version 4; older indexes require `puku index refresh` or rebuild.
- Lazy component storage and query loading (metadata for status, graph for
  code-graph queries, files/chunks for lexical/exact, vectors only for
  semantic/hybrid); chunks are stored once inside file entries.
- Per-root single-flight engine cache in the daemon/MCP server, context-aware
  component decoding, and configurable query timeouts (`PUKU_QUERY_TIMEOUT` or
  `--timeout`).

Remaining:

- Add citation verification and explicit snippet provenance checks for agent
  workflows beyond returned file/line/column/chunk IDs.
- Add optional cross-encoder or model-native reranker adapters beyond the local
  overlap and generic HTTP endpoints as concrete local runtimes are selected.

## Public repository constraints

- No client-specific vocabulary, roles, private paths, tracker numbers, review
  codes, or private citations in source, fixtures, tests, commits, or docs.
- Standard MIT headers on commentable source files; root LICENSE included.
- Standard-library runtime; synthetic tests; no network dependency.
