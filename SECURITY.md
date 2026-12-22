<!--
© 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
SPDX-License-Identifier: MIT

Licensed under the MIT License. See LICENSE in the repository root.
https://ayode.institute
-->

# Security Policy

## Reporting a vulnerability

Please report suspected security vulnerabilities privately. Do not include vulnerability details, exploit code, credentials, personal information, or confidential data in public issues or pull requests.

Send security reports by email to [security@ayode.institute](mailto:security@ayode.institute).

Include the affected version or commit, a description of the issue and impact, reproduction steps, and any suggested mitigation. Use synthetic or redacted data; never send live credentials or unnecessary personal information.

## Scope and responsible testing

Puku reads repositories and writes its own cache directory. It must not modify indexed repositories, read credentials from repository content, or expose indexes to other users. Report suspected path-traversal, socket-permission, or index-isolation issues privately.
