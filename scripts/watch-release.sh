#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

WORKFLOW="${1:-release.yml}"

resolve_bin() {
  local preferred="$1"
  local fallback="$2"
  if [[ -x "$preferred" ]]; then
    echo "$preferred"
    return
  fi
  if command -v "$fallback" >/dev/null 2>&1; then
    command -v "$fallback"
    return
  fi
  echo "Required binary not found: $preferred or $fallback" >&2
  exit 1
}

GH_BIN="$(resolve_bin /opt/homebrew/bin/gh gh)"
NODE_BIN="$(resolve_bin /opt/homebrew/bin/node node)"

RUN_JSON="$("$GH_BIN" run list --workflow="$WORKFLOW" --limit 1 --json databaseId,status,headBranch,conclusion)"
RUN_ID="$("$NODE_BIN" -e 'const arr = JSON.parse(process.argv[1]); if (!arr.length) process.exit(1); process.stdout.write(String(arr[0].databaseId));' "$RUN_JSON")"

if [[ -z "$RUN_ID" ]]; then
  echo "No workflow run found for ${WORKFLOW}" >&2
  exit 1
fi

echo "[watch-release] Watching workflow ${WORKFLOW} run ${RUN_ID}..."
if ! "$GH_BIN" run watch "$RUN_ID" --exit-status; then
  echo "[watch-release] Run ${RUN_ID} failed. Failed step logs:" >&2
  "$GH_BIN" run view "$RUN_ID" --log-failed || true
  exit 1
fi

echo "[watch-release] Run ${RUN_ID} succeeded."
