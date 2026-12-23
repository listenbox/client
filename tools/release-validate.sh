#!/usr/bin/env bash
set -euo pipefail

release_tag="${1:-}"
node tools/release.mjs validate "$release_tag"
current=true
source_commit="$(git show -s --format='%(trailers:key=Source-commit,valueonly)' HEAD)"
if [[ -n "$release_tag" && -n "$source_commit" ]]; then
  if [[ "$(git rev-parse HEAD^)" != "$source_commit" ]]; then
    echo 'Release source trailer does not match its parent commit.' >&2
    exit 1
  fi
  # A newer push doesn't stop this release. A newer release that is out does.
  latest="$(gh api 'repos/listenbox/client/releases/latest' --jq .tag_name)"
  if [[ "$latest" != "$release_tag" &&
    "$(printf '%s\n' "$latest" "$release_tag" | sort -V | tail -n 1)" == "$latest" ]]; then
    echo "Skipping native builds: $latest is already out."
    current=false
  fi
fi
if [[ -n "${GITHUB_OUTPUT:-}" ]]; then
  printf 'current=%s\n' "$current" >> "$GITHUB_OUTPUT"
fi
