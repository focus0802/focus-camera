#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

if [[ $# -lt 1 ]]; then
  echo "Usage: $0 <version> [--out-dir dist] [--notes \"...\"] [--notes-file path] [--skip-verify]" >&2
  exit 2
fi

VERSION="$1"
shift

OUT_DIR="dist"
NOTES=""
NOTES_FILE=""
SKIP_VERIFY=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --out-dir)
      OUT_DIR="$2"
      shift 2
      ;;
    --notes)
      NOTES="$2"
      shift 2
      ;;
    --notes-file)
      NOTES_FILE="$2"
      shift 2
      ;;
    --skip-verify)
      SKIP_VERIFY=1
      shift
      ;;
    *)
      echo "Unknown argument: $1" >&2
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

if [[ -n "$NOTES_FILE" ]]; then
  NOTES="$(cat "$NOTES_FILE")"
fi
if [[ -z "$NOTES" ]]; then
  NOTES="FocusCamera ${VERSION}"
fi

if [[ "$SKIP_VERIFY" -eq 0 ]]; then
  "$ROOT_DIR/scripts/verify.sh"
fi

# Never delete $OUT_DIR; preserve existing runtime files (cameras.json, recordings/, logs).
mkdir -p "$OUT_DIR"

MAC_BIN="${OUT_DIR}/FocusCamera-Mac"
MAC_APP="${OUT_DIR}/FocusCamera.app"
WIN_GUI="${OUT_DIR}/FocusCamera-Windows-x64.exe"
WIN_CON="${OUT_DIR}/FocusCamera-Windows-Console.exe"

echo "[release] Building macOS arm64 binary (${VERSION})..."
MAC_LDFLAGS="-s -w -X focus-camera/internal/updater.CurrentVersion=${VERSION}"
CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 "$GO_BIN" build -mod=vendor -ldflags "${MAC_LDFLAGS}" -o "$MAC_BIN" .
/usr/bin/codesign --force --sign - "$MAC_BIN"

echo "[release] Updating macOS app bundle (${MAC_APP})..."
mkdir -p "${MAC_APP}/Contents/MacOS" "${MAC_APP}/Contents/Resources"
if [[ ! -f "${MAC_APP}/Contents/Info.plist" && -f "${ROOT_DIR}/macos_info.plist" ]]; then
  cp "${ROOT_DIR}/macos_info.plist" "${MAC_APP}/Contents/Info.plist"
fi
cp "$MAC_BIN" "${MAC_APP}/Contents/MacOS/FocusCamera"
chmod +x "${MAC_APP}/Contents/MacOS/FocusCamera"
/usr/bin/codesign --force --deep --sign - "$MAC_APP"

echo "[release] Building Windows amd64 GUI & Console binaries (preserving symbols against Defender ML false positives)..."
WIN_LDFLAGS="-X focus-camera/internal/updater.CurrentVersion=${VERSION}"
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 "$GO_BIN" build -mod=vendor -ldflags "${WIN_LDFLAGS} -H=windowsgui" -o "$WIN_GUI" .
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 "$GO_BIN" build -mod=vendor -ldflags "${WIN_LDFLAGS}" -o "$WIN_CON" .

echo "[release] Generating ${OUT_DIR}/version.json..."
"$NODE_BIN" - "$VERSION" "$NOTES" "$MAC_BIN" "$WIN_GUI" "${OUT_DIR}/version.json" <<'EOF'
const fs = require("fs");
const crypto = require("crypto");

const [, , version, notes, macPath, winPath, outPath] = process.argv;

function assetMeta(filePath, assetName) {
  const buf = fs.readFileSync(filePath);
  const sha256 = crypto.createHash("sha256").update(buf).digest("hex");
  return {
    url: assetName,
    sha256,
    size: buf.length,
  };
}

const now = new Date();
const pad = (n) => String(n).padStart(2, "0");
const publishedAt = `${now.getUTCFullYear()}-${pad(now.getUTCMonth() + 1)}-${pad(
  now.getUTCDate()
)} ${pad(now.getUTCHours())}:${pad(now.getUTCMinutes())}:${pad(
  now.getUTCSeconds()
)} UTC`;

const manifest = {
  version,
  published_at: publishedAt,
  notes,
  assets: {
    darwin_arm64: assetMeta(macPath, "FocusCamera-Mac"),
    windows_amd64: assetMeta(winPath, "FocusCamera-Windows-x64.exe"),
  },
};

fs.writeFileSync(outPath, JSON.stringify(manifest, null, 2) + "\n", "utf8");
EOF

cat "${OUT_DIR}/version.json"
echo "[release] Build complete for ${VERSION} in ${OUT_DIR}."
