<!--
© 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
SPDX-License-Identifier: MIT

Licensed under the MIT License. See LICENSE in the repository root.
https://ayode.institute
-->

# Puku contributor instructions

- Puku is an independent public Go module. Use self-contained imports. Do not
  introduce local `replace` directives, production credentials, or deployment
  state.
- Apply the public MIT header to commentable sources: the ĀYŌDÈ copyright notice
  and `SPDX-License-Identifier: MIT`; include LICENSE in distributions.
- Use gofmt and standard Go tooling. Keep the runtime standard-library-only
  unless a dependency is explicitly reviewed and documented.
- Run `make check` and `make race` for behavior changes. Tests must use synthetic
  fixtures and temporary directories and must not require network access.
- Do not publish client-specific vocabulary, private paths, tracker numbers,
  review codes, or private citations anywhere in the tree, fixtures, commits, or
  documentation.
- Puku is read-only with respect to indexed repositories. It writes only to its
  configured cache directory and local daemon socket.

## Workflow

Every change travels the same five steps: plan, plan review, implement, review,
merge. The normative description is [.agents/workflow.md](.agents/workflow.md);
the state machine is [.agents/machine.json](.agents/machine.json); this
repository's layout, commands and prerequisites are
[.agents/repository.md](.agents/repository.md).

Optional board automation is project-owned under
[.agents/board/](.agents/board/); it is disabled unless `transition-map.json`
sets `enabled: true`.

- A plan names its files, its proof and its non-goals. A plan that cannot name
  its proof is refused.
- `make check` green is the floor, not the proof: a behaviour change needs a test
  that fails without it.
- A review verdict is `approve`, `request_changes` or `blocked`, bound to a
  commit. A green check proves no behaviour.
- Only a reviewed, approved commit is merged to `main`. Never force-push `main`.
- Identity is the operator's own: `git` and `gh` resolve it. Never commit a
  token, a username or a credential.

## Code retrieval

`.puku.json` selects the curated documentation and source paths for puku. When
puku is available, build or refresh the index (`puku index build` or
`puku index refresh`) and use its code-graph and search commands (`puku query
callers|affected|symbol|references|explain`, `lexical|exact|semantic|hybrid`)
to inspect callers and documentation. Verify cited files before relying on an
answer; puku is a static index, not proof of behaviour.
