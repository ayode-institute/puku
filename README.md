<!--
© 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
SPDX-License-Identifier: MIT

Licensed under the MIT License. See LICENSE in the repository root.
https://ayode.institute
-->

# Puku

Puku is a local code-graph index and query service for source repositories. It
builds a persistent graph of files, symbols, calls, references, imports, and
methods, then serves dependency queries through a CLI, a local daemon, and a
stdio MCP server.

Puku owns indexing and query execution once, instead of requiring every
repository and agent workflow to implement its own graph builder. It also
indexes Markdown/text and source code into chunks for lexical search, exact
identifier search, document-structure links, local embeddings, and hybrid
reranked search.

Indexed repositories are read-only; Puku writes only to its own cache directory
and local daemon socket.

![A male puku near South Luangwa National Park, Zambia](https://upload.wikimedia.org/wikipedia/commons/thumb/c/ce/Kobus_vardonii_%28male_portrait%29.jpg/960px-Kobus_vardonii_%28male_portrait%29.jpg)

*A male puku (Kobus vardonii) near South Luangwa National Park, Zambia. Photograph: Hans Hillewaert, CC BY-SA 4.0, via [Wikimedia Commons](https://commons.wikimedia.org/wiki/File:Kobus_vardonii_(male_portrait).jpg).*

## Contents

- [Status](#status)
- [Install](#install)
- [Build and test](#build-and-test)
- [Index lifecycle](#index-lifecycle)
- [Query commands](#query-commands)
- [MCP server and daemon](#mcp-server-and-daemon)
- [Storage and safety](#storage-and-safety)
- [Supported languages](#supported-languages)
- [Implementation plan](#implementation-plan)
- [License](#license)
- [About ĀYŌDÈ](#about-āyōdè)

## Status

The current implementation includes:

- Go, Python, JavaScript/TypeScript, shell, SQL, Lua/PHP, Go module, Markdown,
  and plain-text extraction
- persistent per-worktree indexes with build, refresh, and rebuild commands
- code-graph queries: affected, callers, callees, references, symbol search,
  explain, path, and status
- lexical BM25 search, literal exact/restatement search, heading-aware chunks,
  and document-structure links/outlines
- curated docs and code chunks with local embeddings, vector similarity search,
  hybrid rank fusion, and local reranking
- repository-local MCP providers with namespaced tools, failure isolation, and
  commit/config-keyed result caching
- a local Unix-socket daemon and a thin stdio MCP server

## Install

With Linux, Git, and Go 1.26.3 or newer installed:

```sh
git clone https://github.com/ayode-institute/puku.git
cd puku
./scripts/install.sh
export PATH="$HOME/.local/bin:$PATH"
```

`./scripts/install.sh --dry-run` previews the install, and
`./scripts/install.sh --check` checks the installed binary. `PUKU_BIN_DIR`
changes the destination.

## Build and test

```sh
make check
make race
./scripts/build.sh
```

`make check` runs `gofmt`, `go vet ./...`, and `go test ./...`. The build
produces `bin/puku` and `bin/LICENSE`. The runtime is standard-library-only.

## Index lifecycle

The target path defaults to the current directory. A path inside a git worktree
resolves to that worktree's root.

```sh
puku index build   [path]   # create a new index; fails if one already exists
puku index refresh [path]   # incrementally update an existing index
puku index rebuild [path]   # delete the worktree index and build from scratch
puku index status  [path]   # show metadata and staleness
```

All four accept `--json` and `--home DIR`.

- `build` extracts every supported file and writes the graph.
- `refresh` hashes the current file set, re-extracts only added or changed files,
  drops removed files, and re-resolves the graph.
- `rebuild` removes the worktree's index directory and performs a fresh build.
- `status` reports existence, file/node/edge counts, build commit, current
  commit, dirty state, and staleness.

File discovery uses `git ls-files -co --exclude-standard` when available and
falls back to a deterministic filesystem walk. Ignored/generated/vendor
directories, binary files, and files larger than 4 MiB are skipped.

## Query commands

```sh
puku query affected  <symbol> [--relation R ...] [--depth N]
puku query callers   <symbol> [--depth N]
puku query callees   <symbol> [--depth N]
puku query references <symbol> [--depth N]
puku query symbol    <query>  [--limit N]
puku query explain   <symbol>
puku query path      <from> <to>
puku query lexical   <query> [--path-prefix DIR] [--limit N]
puku query exact     <query> [--path-prefix DIR] [--case-sensitive] [--limit N] [--all]
puku query structure <path>
puku query related   <path> [--depth N]
puku query semantic  <query> [--path-prefix DIR] [--limit N]
puku query hybrid    <query> [--path-prefix DIR] [--limit N] [--candidate-limit N] [--no-rerank]
```

Top-level aliases `puku affected`, `puku callers`, `puku callees`,
`puku references`, `puku symbol`, `puku explain`, `puku path`, `puku lexical`,
`puku exact`, `puku structure`, `puku related`, `puku semantic`, `puku hybrid`,
and `puku docs structure|related` are also accepted. Index state uses the
explicit `puku index status [path]` command.

Query flags:

- `--json` — emit structured JSON
- `--home DIR` — cache home
- `--root PATH` / `--worktree PATH` — target worktree
- `--relation R` — relation filter, repeatable
- `--depth N` — traversal depth
- `--limit N` — maximum results (exact search defaults to 50 and is capped at 1000)
- `--path-prefix DIR` — restrict document search to a path prefix
- `--case-sensitive` — exact search matches case exactly
- `--all` — return every exact occurrence up to the 1000-hit output cap
- `--candidate-limit N` — candidates per retriever before hybrid fusion
- `--include-uncurated` — include paths outside the curated selection
- `--no-rerank` — skip reranking and use fused rank order

`affected` performs a reverse traversal over dependency relations (calls,
references, imports, embeddings/inheritance, and related relations) and
defaults to depth 2. `callers`, `callees`, and `references` default to depth 1.
For type/class seeds, `affected` also seeds member methods so callers of a
method are reachable from the owner type.

Symbol resolution accepts a node ID, exact label, bare callable name (with or
without trailing `()`), file path, or unique substring. An ambiguous query
returns the candidate nodes (id, label, kind, file, and line) instead of
guessing; retrying with one candidate's `id` resolves it.

Document search details:

- `lexical` uses BM25 over heading-aware chunks with identifier/camel-case
  tokenization. It returns ranked chunks with path, heading breadcrumb, line
  range, score, and snippet.
- `exact` performs literal substring matching (case-insensitive by default) and
  returns path, heading breadcrumb, line, column, match, and snippet. The
  default limit is 50 and the maximum is 1000; `--all` opts into the maximum.
  Results report `total` (every in-scope match), `returned`, `limit`,
  `max_limit`, and `truncated`.
- `structure` returns a document's headings (with level and line) plus outgoing
  and incoming links.
- `related` traverses document links in both directions.
- `semantic` ranks curated document and code chunks by cosine similarity to the
  query vector.
- `hybrid` fuses lexical BM25 and semantic candidates with reciprocal rank
  fusion, then reranks the top candidates and returns lexical, semantic, and
  rerank scores with snippets.

Markdown extraction ignores headings and links inside fenced code blocks,
tracks heading hierarchy, resolves relative file links and `#anchor` heading
links, and skips external URLs.

Example output:

```text
Affected nodes for helper
Relations: calls
Depth: 1
- Worker.Run [calls] lib/a.go:L7
```

## Semantic retrieval and curation

Semantic and hybrid queries operate over **curated** document and code chunks.

- Default curation includes all indexed document and code chunks.
- Repository-local `.puku.json` selects or excludes paths:

```json
{
  "curated_paths": ["docs/", "src/", "README.md"],
  "exclude_paths": ["docs/private/"]
}
```

`curated_paths` is an allowlist when non-empty; `exclude_paths` always wins.
Patterns support literal paths, directory prefixes, `/**` suffixes, and simple
`*`/`?` path globs. Lexical and exact search still index all extracted chunks;
semantic and hybrid search filter to the curated selection unless
`--include-uncurated` is passed.

Embeddings and reranking are local by default:

- **Embedding:** deterministic local feature-hashing (`local-hash-v1:256`)
  with camel-case/identifier tokenization and L2 normalization.
- **Reranker:** deterministic local overlap/phrase reranker
  (`local-overlap-v1`).

To use a local neural embedding or reranker server, set:

```sh
PUKU_EMBEDDING_URL=http://127.0.0.1:8080/v1/embeddings
PUKU_EMBEDDING_MODEL=local-embedding-model
PUKU_RERANK_URL=http://127.0.0.1:8081/rerank
PUKU_RERANK_MODEL=local-reranker-model
```

The embedding endpoint accepts an OpenAI-compatible request
`{"model": "...", "input": ["..."]}` and returns either
`data[].embedding` or an `embeddings` array. The rerank endpoint accepts
`{"model": "...", "query": "...", "documents": [...]}` and returns either
`results` entries with `index` and `relevance_score`/`score`, or a `scores`
array. Changing the embedding model or dimension requires
`puku index refresh` or `puku index rebuild`; unchanged chunk vectors are reused
by content hash during refresh.

## Repository-local MCP providers

Repositories can expose additional deterministic tools through their own MCP
server without adding code to Puku. Declare providers under `providers` in the
same `.puku.json`:

```json
{
  "curated_paths": ["docs/", "src/"],
  "providers": [
    {
      "id": "example",
      "protocol": 1,
      "transport": "mcp-http",
      "working_directory": "tools/example",
      "command": ["./provider", "--mcp", "--listen", "{addr}"],
      "tools": ["compute_summary", "list_items"]
    }
  ]
}
```

Provider rules:

- `id` matches `[A-Za-z0-9_-]+` and is unique.
- `protocol` is `1` when present.
- `transport` is `mcp-http` (the default).
- `command` is started with the worktree as its working context; relative
  executables resolve against the parent directory of `working_directory`, and
  `{addr}` is replaced with a free loopback `127.0.0.1:<port>` address.
- `working_directory` is relative to the worktree root (or absolute).
- `url` can point to an already-running MCP HTTP endpoint instead of launching a
  command; `/mcp` is expected at that URL.
- `tools` is an optional allowlist of provider tool names.

Each exposed tool is namespaced as `provider.<id>.<tool>` and appears in the MCP
`tools/list` result alongside Puku's built-in tools. Provider results are passed
through as MCP tool results, including `content`, `structuredContent`, and
`isError`. A failing provider is reported by `provider_status` and does not
prevent built-in tools or other providers from working.

Provider calls are cached in daemon memory for clean worktrees using a key over
the git HEAD commit, `.puku.json` content hash, provider specification, tool
name, canonical arguments, and provider executable size/mtime. Dirty worktrees
bypass the cache. Index config changes are detected on the next daemon request.

CLI commands:

```sh
puku provider list [path] --json
puku provider status [path] --json
puku provider call <provider>.<tool> '<json-arguments>' --worktree PATH
```

The daemon API also exposes `provider_tools` and `provider_call` operations, and
the MCP server exposes a `provider_status` tool for readiness/diagnostics.

## MCP server and daemon

The daemon owns cached indexes, query execution, and repository-local provider
processes. `puku mcp` is a thin per-session MCP server bound to one worktree;
without `--listen` it speaks stdio and attaches to the running daemon, auto-
starting one when none is reachable. With `--listen ADDR` it serves Streamable
HTTP instead: `GET /` is the readiness endpoint and `POST /mcp` accepts JSON-RPC.
The HTTP mode uses puku's local index store directly and is the transport used
by Hartebeest-managed steps. The MCP server also answers `server/discover` for
protocol revision 2026-07-28 while keeping the legacy `initialize` handshake for
older clients.

Daemon lifecycle commands:

```sh
puku mcp [--listen 127.0.0.1:PORT] [--worktree PATH] [--home DIR]
puku daemon run       [--socket PATH] [--home DIR]
puku daemon start     [--socket PATH] [--home DIR] [--json]
puku daemon stop      [--socket PATH] [--home DIR] [--timeout SECONDS]
puku daemon shutdown  [--socket PATH] [--home DIR] [--timeout SECONDS]
puku daemon restart   [--socket PATH] [--home DIR] [--json]
puku daemon status    [--socket PATH] [--home DIR] [--json]
puku daemon logs      [--socket PATH] [--home DIR] [--lines N] [--follow]
```

`daemon run` is the foreground process for service managers. `daemon start`
and the MCP auto-start path use an exclusive start lock, then a detachable
`daemon run` process acquires the lifetime PID lock (`<socket>.pid`, held with
`flock`) before binding the socket. Concurrent starts therefore converge on one
daemon. `daemon status` exits non-zero when the daemon is not running.

Default socket: `$PUKU_SOCKET`, otherwise `$XDG_RUNTIME_DIR/puku/puku.sock`,
otherwise `$PUKU_HOME/puku.sock`. Socket, PID, and log files use user-only
permissions.

Log layout:

```text
<cache-home>/logs/
  daemon-<timestamp>-<pid>/
    daemon.log
    provider-<id>-<worktree-key>.log
  mcp-<timestamp>-<pid>/
    mcp.log
```

The daemon writes its lifecycle and errors to `daemon.log`; each repository-local
provider subprocess writes stdout/stderr to `provider-<id>-<worktree-key>.log`
in the active daemon log directory. Each MCP session writes to its own
`mcp-<timestamp>-<pid>/mcp.log`; MCP stdout remains strictly JSON-RPC. Direct
`puku provider ...` CLI invocations use
`<cache-home>/providers/provider-<id>-<worktree-key>.log`.

Example MCP client configuration:

```json
{
  "mcpServers": {
    "puku": {
      "command": "puku",
      "args": ["mcp", "--worktree", "/path/to/repository"]
    }
  }
}
```

MCP tools:

| Tool | Purpose |
|---|---|
| `code_graph_affected` | Reverse dependency traversal from a symbol |
| `code_graph_callers` | Reverse call traversal |
| `code_graph_callees` | Forward call traversal |
| `code_graph_references` | Reverse reference traversal |
| `code_graph_symbol` | Ranked symbol search |
| `code_graph_explain` | Node details and incident edges |
| `code_graph_path` | Shortest undirected path between two nodes |
| `code_graph_status` | Index presence and staleness |
| `search_lexical` | BM25 lexical search over document chunks |
| `search_exact` | Literal substring search with line/column hits, limit metadata, and `all` up to the cap |
| `docs_structure` | Document headings and outgoing/incoming links |
| `docs_related` | Linked documents in either direction |
| `search_semantic` | Local embedding similarity over curated chunks |
| `search_hybrid` | Lexical + semantic fusion with local reranking |
| `provider_status` | Repository-local provider readiness and errors |
| `provider.<id>.<tool>` | Dynamically exposed provider tools from `.puku.json` |

Every tool accepts an optional `worktree` argument to override the bound
worktree for that call. Tool results are JSON text content carrying node and
edge provenance (file, line, relation). Ambiguous symbol queries keep
`isError: true` and return up to 20 candidate nodes (id, label, kind, file,
line, and total count) in both the text content and `structuredContent`, plus a
hint to retry with a candidate `id`.

### Result limits and freshness

- `search_exact` returns 50 hits by default and never more than 1000; the MCP
  `all` argument opts into the 1000-hit cap rather than an unbounded scan. The
  result carries `total` (every in-scope match), `returned`, `limit`,
  `max_limit`, and `truncated`, so callers can tell a complete result from a
  capped one.
- In HTTP MCP mode, `GET /` reports `ready` and an `index` snapshot (`exists`,
  `stale`, `built_at`, `built_at_commit`, `current_commit`, `checked_at`) and
  returns `503` when the index file is missing. Startup checks the index first:
  a missing index is built, a stale index is refreshed once under the worktree
  lock (concurrent startups therefore do not rebuild), and an unreadable or
  unsupported index fails startup with a rebuild instruction. Live freshness is
  always available through `code_graph_status` or `puku index status`.
- Staleness follows the index status rule: the build commit differs from the
  current commit. Uncommitted edits are reported by `dirty` but do not force a
  refresh.

## Configuration files

Puku's repository-local configuration remains `.puku.json` in each indexed repository. Puku has no user-level configuration file; if a future user-level configuration file is added, it belongs under `$XDG_CONFIG_HOME/puku/` (default `~/.config/puku/`), with `config.json` as the primary file. Runtime socket and cache locations remain controlled by `PUKU_SOCKET`, `PUKU_HOME`, and the XDG runtime/cache variables.

## Storage and safety

- Cache home: `$PUKU_HOME`, otherwise `$XDG_CACHE_HOME/puku`, otherwise
  `~/.cache/puku`.
- One index directory per canonical worktree, keyed by a hash of its root.
- Daemon/MCP logs: `<cache-home>/logs/daemon-<timestamp>-<pid>/` and
  `<cache-home>/logs/mcp-<timestamp>-<pid>/`.
- Index data is gzip-compressed JSON with a schema version (currently 3) and
  deterministic node/edge ordering. It stores code-graph nodes/edges, document
  and code chunks, headings, document-link edges, curation config, and embedding
  model metadata. Chunk vectors are stored in a compact binary `vectors.bin`
  cache alongside the index and reused by content hash.
- Writes are atomic (temporary file, sync, rename). A lock file serializes
  build/refresh/rebuild operations for the same worktree.
- The daemon reloads a cached index when the index file changes.
- Puku never modifies indexed repositories and never reads repository
  credentials.

## Supported languages

| Language | Extraction |
|---|---|
| Go | Packages, imports, functions, methods, types, constants/variables, calls, references, receiver/parameter types, tests |
| Python | Classes, functions, methods, imports, calls |
| JavaScript/TypeScript | Functions, classes, methods, arrow/function assignments, imports/require/dynamic import, calls |
| Shell | Function definitions, source/dot imports, local function calls |
| SQL | Procedures, functions, tables, views, triggers, calls, table references |
| Lua/PHP | Function definitions and call scanning |
| Go modules | Module declaration and `require` dependencies |
| Markdown/MDX | Headings, heading hierarchy, internal links/anchors, heading-aware chunks |
| Plain text | Line-range chunks for lexical and exact search |
| Source code | Declaration-aware chunks for lexical, exact, semantic, and hybrid search |

Unsupported files are not indexed. Puku is a static indexer; dynamic dispatch
through interfaces or reflection may appear only through references or may be
absent.

## Implementation plan

See [docs/implementation-plan.md](docs/implementation-plan.md) for the
architecture, data model, verification plan, implemented lexical/document/
semantic support, and later phases.

## License

MIT; see [LICENSE](LICENSE). Source headers carry the ĀYŌDÈ notice and
`SPDX-License-Identifier: MIT`. See [CONTRIBUTING.md](CONTRIBUTING.md) and
[SECURITY.md](SECURITY.md).

## About ĀYŌDÈ

ĀYŌDÈ is a public benefit corporation dedicated to advancing youth through
opportunities in digital education. As part of that public mission, we develop our
internal tooling in the open and release it under the [MIT License](LICENSE), so
that what we build for our own programs can be inspected, reused and improved by
anyone.

This project is one of the components we have chosen to release; our educational
platform and client applications are proprietary. Learn more at
[ayode.institute](https://ayode.institute).
