#!/usr/bin/env bash
# Queues a release again when GitHub had no runner for one of its builds. A
# build that somebody or a newer release canceled stays canceled.
set -euo pipefail

if [[ $# != 3 ]]; then
  echo 'Usage: release-requeue.sh TAG RUN_ID TRIES' >&2
  exit 1
fi
release_tag="$1"
run="$2"
tries="$3"
repository='listenbox/client'
jobs="$(gh api --paginate "repos/$repository/actions/runs/$run/jobs" \
  --jq '.jobs[] | "\(.id) \(.conclusion)"')"
if [[ "$jobs" == *' failure'* ]]; then
  echo "Not queueing $release_tag again: a build failed."
  exit 0
fi
canceled="$(awk '$2 == "cancelled" { print $1 }' <<< "$jobs")"
for job in $canceled; do
  reason="$(gh api "repos/$repository/check-runs/$job/annotations" --jq '.[].message')"
  if [[ "$reason" != *'not acquired by Runner'* ]]; then
    echo "Not queueing $release_tag again: $reason"
    exit 0
  fi
done
if [[ -z "$canceled" ]]; then
  echo "Not queueing $release_tag again: no build was canceled."
  exit 0
fi
echo "GitHub had no runner for $release_tag; queueing it again, try $tries."
gh workflow run release.yaml --repo "$repository" --ref "$release_tag" --field "tries=$tries"
