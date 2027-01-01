<!--
© 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
SPDX-License-Identifier: MIT

Licensed under the MIT License. See LICENSE in the repository root.
https://ayode.institute
-->

# Puku

Puku is a local code-graph index and query service for source repositories. It
builds a persistent graph of files, symbols, calls, references, imports, and
methods, then serves dependency queries through a CLI, a local daemon, and an
MCP server over stdio or Streamable HTTP.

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
- [Configuration files](#configuration-files)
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
- a local Unix-socket daemon and a thin MCP server (stdio, or Streamable HTTP
  with `--listen`)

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
- `status` reads only the small metadata component and reports existence,
  component counts, build commit, current commit, dirty state, index size, and
  staleness. It never decodes the graph, chunk text, or vectors.
- Query commands load only the index components they need: code-graph and
  document-structure queries load topology, lexical/exact queries load file and
  chunk data, and semantic/hybrid queries additionally load the vector cache.
- Every query is bounded by `--timeout DURATION` (Go duration or seconds via
  `PUKU_QUERY_TIMEOUT`, default 2 minutes) and returns an error instead of
  waiting indefinitely on an index load.

File discovery uses `git ls-files -co --exclude-standard` when git succeeds;
the fallback deterministic filesystem walk skips only its built-in
ignored/vendor directory set and does not parse `.gitignore`. Files larger than
4 MiB are skipped; binary files are excluded and reported as extraction warnings.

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
puku query semantic  <query> [--path-prefix DIR] [--limit N] [--include-uncurated]
puku query hybrid    <query> [--path-prefix DIR] [--limit N] [--candidate-limit N] [--include-uncurated] [--no-rerank]
```


Top-level aliases `puku affected`, `puku callers`, `puku callees`,
`puku references`, `puku symbol`, `puku explain`, `puku path`, `puku lexical`,
`puku exact`, `puku structure`, `puku related`, `puku semantic`, `puku hybrid`,
and `puku docs structure|related` are also accepted. Index state uses the
explicit `puku index status [path]` command.

Query flags:

- `--json` — emit structured JSON
- `--home DIR` — cache home
- `--timeout DURATION` — maximum query time (default 2m or `PUKU_QUERY_TIMEOUT`)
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

`affected` performs a reverse traversal over dependency relations and defaults
to depth 2 in the CLI; the MCP/HTTP/daemon path applies depth 1 when `depth` is
omitted or below 1. The default affected relation set is `calls`,
`indirect_call`, `references`, `imports`, `imports_from`, `dynamic_import`,
`re_exports`, `inherits`, `extends`, `implements`, `uses`, `mixes_in`, `embeds`,
and `requires`; a custom `--relation`/`relations` list replaces that default.
`callers`, `callees`, and `references` default to depth 1. For type/class seeds,
`affected` also seeds member methods so callers of a method are reachable from
the owner type.

Symbol resolution accepts a node ID, exact label, bare callable name (with or
without trailing `()`), file path, or unique substring. In the CLI an ambiguous
query exits 1 with an error naming up to 8 `label (id)` candidates; in MCP and
the daemon HTTP API an ambiguous query returns the structured candidate nodes
(id, label, kind, file, and line) instead of guessing, and retrying with one
candidate's `id` resolves it.

Document search details:

- `lexical` uses BM25 over all stored chunks — heading-aware document chunks
  and declaration-aware code chunks — with identifier/camel-case tokenization.
  It returns ranked chunks with path, kind/language/symbol when applicable,
  heading breadcrumb, line range, score, snippet, and chunk id.
- `exact` performs literal substring matching (case-insensitive by default) over
  all stored document and code chunks and returns path, kind/language/symbol
  when applicable, heading breadcrumb, line, column, match, and snippet. The
  default limit is 50 and the maximum is 1000; `--all`/`all` overrides `limit`
  and returns up to the 1000-hit output cap, while the scan still visits every
  in-scope occurrence to compute `total`. Results report `total`, `returned`,
  `limit`, `max_limit`, and `truncated` (the JSON omits `truncated` when false).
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
Patterns support literal paths (matching the exact path or a directory prefix),
`**/` prefixes, `/**` directory suffixes, `*`/`?` single-segment `path.Match`
globs, and `[...]` character classes; malformed globs match nothing. Lexical and
exact search still index all extracted chunks; semantic and hybrid search filter
to the curated selection unless `--include-uncurated` is passed. Curation
settings are snapshotted into the index during `puku index build`/`refresh`, so
editing `.puku.json` curation requires an index refresh or rebuild (provider
changes are re-read separately by the daemon).

Embeddings and reranking are local by default:

- **Embedding:** deterministic local feature-hashing (`local-hash-v1:256`)
  with camel-case/identifier tokenization and L2 normalization.
- **Reranker:** deterministic local overlap/phrase reranker
  (`local-overlap-v1`).

Setting `PUKU_EMBEDDING_URL` selects an HTTP embedding endpoint (otherwise
`PUKU_EMBEDDING_MODEL` is ignored); setting `PUKU_RERANK_URL` selects an HTTP
rerank endpoint. When the corresponding model variable is empty, the HTTP
model defaults internally to `http:default` for embeddings and `http:<model>`
(with model `default`) for reranking:

```sh
PUKU_EMBEDDING_URL=http://127.0.0.1:8080/v1/embeddings
PUKU_EMBEDDING_MODEL=local-embedding-model
PUKU_RERANK_URL=http://127.0.0.1:8081/rerank
PUKU_RERANK_MODEL=local-reranker-model
```

The embedding endpoint accepts an OpenAI-compatible request
`{"model": "...", "input": ["..."]}` and returns `data[].embedding` (or a
top-level `embedding` for one input), or an `embeddings` array. The rerank
endpoint accepts `{"model": "...", "query": "...", "documents": [...]}` and
returns either `results` entries with `index` and `relevance_score`/`score`, or
a `scores` array whose length matches the document count. Changing the embedding
model or dimension requires `puku index refresh` or `puku index rebuild`;
unchanged chunk vectors are reused by content hash during refresh.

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
- `protocol` is `1` when present (absent, `0`, and `1` are accepted; other
  values are refused).
- `transport` is `mcp-http` (or its alias `http`).
- `command` is started with the worktree as its working context by default, or
  with `working_directory` as its cwd when set (relative to the worktree root,
  or absolute). A relative executable containing a path separator resolves
  inside that working directory, not its parent; a bare program name uses
  `PATH`. Command transport requires `{addr}` somewhere in `command`, replaced
  with a free loopback `127.0.0.1:<port>` address.
- `working_directory` is relative to the worktree root (or absolute).
- `url` can point to an already-running MCP HTTP endpoint instead of launching a
  command; the URL is used verbatim (typically it must already end in `/mcp`).
  If both `url` and `command` are present, `url` is used.
- `tools` is an optional allowlist of provider tool names.
- A provider must declare `command` or `url`.

Each exposed tool is namespaced as `provider.<id>.<tool>` and appears in the MCP
`tools/list` result alongside Puku's built-in tools. Provider results are passed
through as MCP tool results, including `content`, `structuredContent`, and
`isError` (an object with `content` is passed through unchanged; anything else
is wrapped as text content with `isError: false`). A failing provider is reported
by `provider_status` and does not prevent built-in tools or other providers from
working. `provider_status` returns `{"tools":[...],"providers":[...]}` with each
provider's `id`, `transport`, optional `command`, `state` (`ready` or `error`),
`error`, and declared `tools`; it starts configured providers to determine
readiness.

Provider calls are cached in daemon memory only for clean worktrees with a
valid git HEAD. The key covers the HEAD commit, provider config content hash,
provider specification, provider id, tool name, canonical arguments, and the
`command[0]` executable path/size/mtime when that executable can be stat'd.
Dirty or non-git worktrees bypass the cache, and the cache resets when it
reaches 256 entries. Provider definition changes in `.puku.json` are detected by
the daemon on the next request (via file mtime/size); curation config changes
require an index refresh or rebuild instead.

CLI commands:

```sh
puku provider list [path] --json
puku provider status [path] --json
puku provider call provider.<id>.<tool> '<json-arguments>' --worktree PATH
```

`puku provider list|status|call` accept `--home`, `--root`, `--worktree`,
`--json`, and `--arguments`; for `call`, a positional JSON argument overrides
`--arguments`, and absent arguments default to `{}` (`--json` is accepted but
ignored by `call`).

The daemon API also exposes `provider_tools` and `provider_call` operations, and
the MCP server exposes a `provider_status` tool for readiness/diagnostics.

## MCP server and daemon

The daemon owns cached indexes, query execution, and repository-local provider
processes. `puku mcp` is a thin per-session MCP server bound to one worktree;
without `--listen` it speaks stdio and attaches to the running daemon, auto-
starting one when none is reachable. With `--listen ADDR` it serves Streamable
HTTP instead: `GET /` is the readiness endpoint and `POST /mcp` accepts JSON-RPC.
The HTTP mode uses puku's local index store directly and is the transport used
by Hartebeest-managed steps. The HTTP handler and stdio server share the same
JSON-RPC dispatcher and support `initialize`, `server/discover`, `ping`,
`tools/list` and `tools/call`. `server/discover` advertises protocol revision
`2026-07-28` (with `resultType: complete`, capabilities, server info,
`ttlMs: 300000` and `cacheScope: public`), and the legacy `initialize` handshake
echoes the client's requested `protocolVersion` or defaults to `2024-11-05`
without validating supported versions. A request whose params carry
`_meta["io.modelcontextprotocol/protocolVersion"] == "2026-07-28"` receives
modern result decoration (`resultType: complete` and a server-info `_meta`);
`tools/list` additionally adds `ttlMs: 0` and `cacheScope: private`. Notifications
(missing or null id) produce no response; malformed JSON returns JSON-RPC
`-32700`, unknown methods `-32601`, and invalid params, invalid arguments or an
unknown tool `-32602`.

HTTP transport details: `GET` and `HEAD` on `/` serve readiness; `POST` on
`/mcp` is the only RPC endpoint; other methods return `405` and unknown paths
`404`. A foreign `Origin` header is rejected with `403` unless empty, localhost,
or a loopback IP origin. Request bodies are capped at 8 MiB; an empty body
returns `400`; JSON-RPC notifications return `202 Accepted`. The
`MCP-Protocol-Version` response header comes from the request header, otherwise
the request `_meta` protocol version, otherwise `2025-06-18`. The HTTP mode is a
stateless POST JSON-RPC transport: it has no SSE stream, session id, or
`GET /mcp` stream. `puku mcp --listen` with an empty address binds
`127.0.0.1:0`.

Daemon lifecycle commands:

```sh
puku mcp [--listen 127.0.0.1:PORT] [--worktree PATH] [--root PATH] [--socket PATH] [--home DIR] [--no-autostart]
puku daemon run       [--socket PATH] [--home DIR]
puku daemon start     [--socket PATH] [--home DIR] [--json]
puku daemon stop      [--socket PATH] [--home DIR] [--timeout SECONDS]
puku daemon shutdown  [--socket PATH] [--home DIR] [--timeout SECONDS]
puku daemon restart   [--socket PATH] [--home DIR] [--json]
puku daemon status    [--socket PATH] [--home DIR] [--json]
puku daemon logs      [--socket PATH] [--home DIR] [--lines N] [--follow]
```

`puku mcp --no-autostart` suppresses daemon auto-start while still creating the
stdio client. `daemon run` is the foreground process for service managers.
`daemon start` and the MCP auto-start path use an exclusive start lock
(`<socket>.start.lock`), then a detachable `daemon run` process acquires the
lifetime PID lock (`<socket>.pid`, held with `flock`) before binding the socket.
Concurrent starts therefore converge on one daemon. `daemon status` exits
non-zero when the daemon is not running; its JSON fields are `running`, `pid`,
`socket`, `home`, `log_dir`, `version`, `started_at`, `stale`, and `error`.
`daemon start --json` returns `{"status":...,"started":...}`. `daemon logs`
defaults to 200 lines and prints the selected log path before its content.

The daemon serves HTTP over its Unix socket at `GET /health` and `POST /v1/query`;
`/v1/query` accepts the JSON request/response envelope used for query and
provider operations. `provider_tools` and `provider_call` are available through
that daemon API.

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
`puku provider ...` CLI invocations and HTTP MCP mode (`puku mcp --listen`, which
starts providers in-process without a daemon log directory) write provider logs
to `<cache-home>/providers/provider-<id>-<worktree-key>.log`.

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

Every built-in tool schema is an object with `additionalProperties: false` and
accepts an optional `worktree` string to override the bound worktree for that
call. Successful built-in tool results use the MCP envelope
`{"content":[{"type":"text","text":"<JSON result>"}],"isError":false}` with no
`structuredContent`. Errors return `isError: true` with JSON text carrying
`{"error":...,"kind":...}`; ambiguous symbol errors additionally include
`structuredContent` with `error`, `kind: "ambiguous"`, `query`, `candidates`,
`candidate_total`, and `hint` (up to 20 candidate `graph.Node` objects sorted by
id, each with id, label, kind, and optional file, line, package, language,
callable, and level). Provider tools pass through the provider's `content`,
`structuredContent`, and `isError` when the result object has `content`;
otherwise the result is wrapped as text content with `isError: false`.

| Tool | Arguments | Result and purpose |
|---|---|---|
| `code_graph_affected` | `symbol` (required); optional `relations` (string array), `depth` (integer >= 1; CLI default 2, MCP/daemon effective default 1), `worktree` | `{query, seed, relations, depth, hits:[{node, depth, relation, via_file?, via_line?, direction?}]}` — reverse dependency traversal from a symbol; `relations` replaces the default relation set |
| `code_graph_callers` | `symbol` (required); optional `depth` (default 1), `worktree` | `{query, seed, relations, depth, hits}` — reverse call traversal |
| `code_graph_callees` | `symbol` (required); optional `depth` (default 1), `worktree` | `{query, seed, relations, depth, hits}` — forward call traversal |
| `code_graph_references` | `symbol` (required); optional `depth` (default 1), `worktree` | `{query, seed, relations, depth, hits}` — reverse reference traversal |
| `code_graph_symbol` | `query` (required); optional `limit` (engine default 50), `worktree` | `{query, matches:[Node]}` — ranked symbol search by name, label, or file path |
| `code_graph_explain` | `symbol` (required); optional `worktree` | `{query, node, incoming, outgoing}` — node details and immediate incoming/outgoing edges |
| `code_graph_path` | `from`, `to` (required); optional `worktree` | `{from, to, found, steps?}` — shortest undirected path between two nodes |
| `code_graph_status` | optional `worktree` | `StatusInfo` (`root`, `index_path`, `exists`, schema/build/commit/dirty/staleness, counts, embedding metadata, warnings) — index presence and staleness |
| `search_lexical` | `query` (required); optional `path_prefix`, `limit` (default 10), `worktree` | `{query, terms, total, hits}` — BM25 lexical search over all stored document and code chunks (hits include path, chunk kind/language/symbol, heading info, line range, score, snippet, chunk id) |
| `search_exact` | `query` (required); optional `path_prefix`, `case_sensitive` (default false), `limit` (default 50, capped at 1000), `all` (boolean), `worktree` | `{query, case_sensitive, limit, max_limit, total, returned, truncated?, hits}` — literal substring search over all stored document and code chunks; `all` overrides `limit` and returns up to 1000 hits while the scan still counts all matches; JSON omits `truncated` when false |
| `docs_structure` | `path` (required); optional `worktree` | `{query, file, headings, outgoing_links, incoming_links}` — document headings and links |
| `docs_related` | `path` (required); optional `depth` (default 1), `worktree` | `{query, seed, relations, depth, hits}` — linked documents in either direction |
| `search_semantic` | `query` (required); optional `path_prefix`, `limit` (default 10), `include_uncurated` (boolean), `worktree` | `{query, model?, total, hits}` — local embedding similarity over curated document and code chunks |
| `search_hybrid` | `query` (required); optional `path_prefix`, `limit` (default 10), `candidate_limit` (default 50), `include_uncurated` (boolean), `no_rerank` (boolean), `worktree` | `{query, embedding_model?, rerank_model?, total, hits}` — lexical + semantic fusion with local reranking and per-retriever scores |
| `provider_status` | optional `worktree` | `{tools:[{name, description?, inputSchema}], providers:[{id, transport, command?, state, error?, tools}]}` — starts configured providers to report readiness or errors |
| `provider.<id>.<tool>` | Provider-defined arguments | Dynamically exposed provider tool from `.puku.json`; input schema and description come from the provider; result is provider content passed through or wrapped as text |

Symbol arguments accept a node id, exact label, bare callable name, file path,
or unique substring. Ambiguous symbol queries return the candidate payload
described above instead of guessing; retry with one candidate's `id`.

### Result limits and freshness

- `search_exact` returns 50 hits by default and never more than 1000; the MCP
  `all` argument overrides `limit` and opts into the 1000-hit output cap rather
  than an unbounded result, while the scan still traverses all in-scope chunks
  to count `total`. The result carries `total` (every in-scope match),
  `returned`, `limit`, `max_limit`, and `truncated` (omitted from JSON when
  false), so callers can tell a complete result from a capped one.
- In HTTP MCP mode, `GET /` reports `ready` and an `index` snapshot (`exists`,
  `stale`, `built_at`, `built_at_commit`, `current_commit`, `checked_at`), plus
  `name`, `version`, `mode: "mcp-http"`, `endpoint: "/mcp"`, and
  `transport: "http"`. It returns `503` with `ready: false` when the index is
  missing (`exists: false`) or stale (`stale: true`).
- HTTP startup (`server.NewHandler`) checks the index first from metadata only:
  a missing index is built, a stale-commit index is refreshed once under the
  worktree lock (concurrent startups therefore do not rebuild), and an
  unreadable or unsupported-schema index fails startup with a rebuild
  instruction. The readiness snapshot's commit and staleness fields are captured
  at startup; each readiness request only re-stats the file and flips
  `exists: false`/`stale: true` if it disappeared. Stdio MCP and daemon startup
  do not auto-build or refresh indexes. Live freshness is always available
  through `code_graph_status` or `puku index status`.
- Staleness follows the index status rule: the build commit differs from the
  current commit when both are non-empty (non-git or no-HEAD repositories are
  never stale by commit), or the stored schema version differs from the current
  schema. `status` reports such an index as `stale: true`; query loading refuses
  an unsupported schema with rebuild guidance. Uncommitted edits are reported by
  `dirty` but do not force a refresh.

## Configuration files

Puku's repository-local configuration remains `.puku.json` in each indexed
repository. Curation settings (`curated_paths`, `exclude_paths`) are snapshotted
into the index and take effect at the next `puku index build`/`refresh`; provider
settings are re-read by the daemon when `.puku.json` changes. Puku has no
user-level configuration file; if a future user-level configuration file is
added, it belongs under `$XDG_CONFIG_HOME/puku/` (default `~/.config/puku/`),
with `config.json` as the primary file. Runtime socket and cache locations remain
controlled by `PUKU_SOCKET`, `PUKU_HOME`, and the XDG runtime/cache variables.

## Storage and safety

- Cache home: `$PUKU_HOME`, otherwise `$XDG_CACHE_HOME/puku`, otherwise
  `~/.cache/puku`.
- One index directory per canonical worktree, keyed by the first 16 hex
  characters of the SHA-256 of its root:
  `<cache-home>/indexes/<key>/{index.puku.zip,vectors.bin,lock}`.
- Daemon/MCP logs: `<cache-home>/logs/daemon-<timestamp>-<pid>/` and
  `<cache-home>/logs/mcp-<timestamp>-<pid>/`; HTTP MCP and direct CLI provider
  logs live under `<cache-home>/providers/`.
- Index archive `index.puku.zip` holds separate `meta.json`, `graph.json` and
  `files.json` entries with schema version 4 and deterministic node/edge
  ordering. Metadata stores the root, timestamps, commit, dirty flag, module
  path, curation config, counts, embedding metadata, and warnings; the graph
  component holds nodes/edges; the files component holds per-file hashes and
  extraction with document/code chunks stored once. Chunk vectors remain in the
  compact binary `vectors.bin` cache alongside the index and are reused by
  content hash.
- Writes are atomic (temporary file, sync, rename). Build and refresh serialize
  on `<indexdir>/lock`; rebuild removes the index directory including that lock
  inode, so a concurrent rebuild can race a build or refresh. Reads and `status`
  are not locked.
- The daemon caches graph and search engines per worktree and reloads them when
  the index archive changes. Concurrent requests for the same root share one
  load; requests for different roots do not block each other. Per-request
  timeouts (`PUKU_QUERY_TIMEOUT` or `--timeout`) bound index loads and queries,
  and canceled requests abort component decoding. `code_graph_status` reads only
  metadata. Old schema-3 `index.json.gz` files are ignored; run
  `puku index rebuild` to create the new archive.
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
