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
