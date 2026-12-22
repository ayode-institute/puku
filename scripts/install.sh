#!/usr/bin/env bash
# © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
# SPDX-License-Identifier: MIT
#
# Licensed under the MIT License. See LICENSE in the repository root.
# https://ayode.institute

set -euo pipefail
project_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
bin_dir=${PUKU_BIN_DIR:-$HOME/.local/bin}
mode=install
for arg in "$@"; do
  case "$arg" in
    --check) mode=check ;;
    --dry-run) mode=dry ;;
    -h|--help) printf 'Usage: ./scripts/install.sh [--check | --dry-run]\nInstalls puku. Requires Linux, Git, Go >= 1.26.3.\n'; exit 0 ;;
    *) printf 'Unknown option: %s\n' "$arg" >&2; exit 2 ;;
  esac
done
if [[ $mode == dry ]]; then
  printf 'Would test/build puku and install it into %s.\n' "$bin_dir"
  exit 0
fi
[[ $(uname -s) == Linux ]] || { echo 'Linux is required.' >&2; exit 1; }
command -v go >/dev/null || { echo 'Install Go >= 1.26.3 first.' >&2; exit 1; }
go_version=$(GOTOOLCHAIN=local go env GOVERSION)
[[ $go_version =~ ^go([0-9]+)\.([0-9]+)(\.([0-9]+))? ]] || { echo 'Cannot determine Go version.' >&2; exit 1; }
major=${BASH_REMATCH[1]}; minor=${BASH_REMATCH[2]}; patch=${BASH_REMATCH[4]:-0}
(( major > 1 || (major == 1 && (minor > 26 || (minor == 26 && patch >= 3))) )) || { echo 'Go >= 1.26.3 is required.' >&2; exit 1; }
if [[ $mode == check ]]; then
  command -v puku >/dev/null || { echo 'puku is missing; run ./scripts/install.sh.' >&2; exit 1; }
  puku version >/dev/null || { echo 'puku version failed.' >&2; exit 1; }
  echo 'Installation prerequisites are available.'
  exit 0
fi
cd -- "$project_dir"
GOWORK=off go test ./...
GOWORK=off go vet ./...
GOWORK=off ./scripts/build.sh
mkdir -p -- "$bin_dir" "$bin_dir/../share/puku/licenses"
install -m 0755 bin/puku "$bin_dir/"
install -m 0644 LICENSE "$bin_dir/../share/puku/licenses/LICENSE"
printf 'Installed puku into %s.\n' "$bin_dir"
printf 'Add that directory to PATH. See README.md for usage.\n'
