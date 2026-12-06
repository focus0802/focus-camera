#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

NO_BUILD=0
for arg in "$@"; do
  case "$arg" in
    --no-build) NO_BUILD=1 ;;
    *)
      echo "Unknown flag: $arg" >&2
      exit 2
      ;;
  esac
done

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

NODE_BIN="$(resolve_bin /opt/homebrew/bin/node node)"
GO_BIN="$(resolve_bin /opt/homebrew/bin/go go)"

echo "[verify] 1/4 TypeScript check..."
"$NODE_BIN" ./web-ui/node_modules/typescript/bin/tsc -p web-ui/tsconfig.json --noEmit

echo "[verify] 2/4 ESLint guardrails..."
"$NODE_BIN" ./web-ui/node_modules/eslint/bin/eslint.js -c web-ui/eslint.config.js web-ui/src

if [[ "$NO_BUILD" -eq 0 ]]; then
  echo "[verify] 3/4 Vite production build -> web/..."
  "$NODE_BIN" ./web-ui/node_modules/vite/bin/vite.js build web-ui
else
  echo "[verify] 3/4 Skipping Vite build (--no-build)"
fi

echo "[verify] 4/4 Go unit & invariant tests..."
if [[ "$(uname -s)" == "Darwin" ]]; then
  "$GO_BIN" test -mod=vendor -ldflags="-linkmode=external" -v ./internal/updater ./internal/autostart ./internal/recorder .
else
  "$GO_BIN" test -mod=vendor -v ./internal/updater ./internal/autostart ./internal/recorder .
fi

echo "[verify] All checks passed."
