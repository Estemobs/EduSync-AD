#!/usr/bin/env bash
#
# Cross-build matrix of EduSync-AD.
#
#   ./build/cross-build.sh            # every possible target
#   ./build/cross-build.sh cli        # the CLI only
#   ./build/cross-build.sh desktop    # the desktop application only
#   VERSION=0.2.0 ./build/cross-build.sh
#
# Principles (ROADMAP_GO_MIGRATION.md §9):
#   * the CLI is 100% pure Go (CGO_ENABLED=0) → every target can be
#     built from any machine, without system tools;
#   * the desktop application embeds WebView (cgo) → each target needs its
#     own toolchain. The script detects what is available and clearly
#     reports what it could NOT produce (never a silent
#     "success").
set -euo pipefail

# Default version: nearest Go tag (v0.* or v2.*); v1.* tags belong to the retired Python version.
VERSION="${VERSION:-$(git describe --tags --match 'v0.*' --match 'v2.*' 2>/dev/null | sed 's/^v//' || true)}"
VERSION="${VERSION:-dev}"
OUT="${OUT:-dist}"
GOFLAGS_BUILD="-s -w -X main.version=${VERSION}"

CLI="edusync-cli"
APP="edusync-ad"

# suffix of the target (avoids extension clashes)
suffixe() {
  local goos="$1"
  case "$goos" in
    windows) echo ".exe" ;;
    *) echo "" ;;
  esac
}

# ─── CLI: pure cross-compilation ───────────────────────────────────────
build_cli() {
  local goos="$1" goarch="$2"
  local sortie="${OUT}/${CLI}-${goos}-${goarch}$(suffixe "$goos")"

  echo "→ CLI ${goos}/${goarch}"
  if GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 \
      go build -trimpath -ldflags="${GOFLAGS_BUILD}" -o "$sortie" ./cmd/edusync-cli; then
    OK+=("$sortie")
  else
    ECHECS+=("CLI ${goos}/${goarch}")
  fi
}

# ─── Desktop application: cgo required ────────────────────────────────
build_desktop() {
  local goos="$1" goarch="$2"
  local sortie="${OUT}/${APP}-${goos}-${goarch}$(suffixe "$goos")"

  # Detect the required toolchain.
  case "${goos}/${goarch}" in
    linux/amd64)
      if ! command -v pkg-config >/dev/null || ! pkg-config --exists webkit2gtk-4.1; then
        echo "⏭  Desktop linux/amd64 skipped: libwebkit2gtk-4.1-dev missing"
        SAUTS+=("desktop linux/amd64 (webkit2gtk missing)")
        return
      fi
      cgo=1
      ;;
    windows/amd64)
      if ! command -v x86_64-w64-mingw32-gcc >/dev/null; then
        echo "⏭  Desktop windows/amd64 skipped: mingw-w64 missing"
        SAUTS+=("desktop windows/amd64 (mingw-w64 missing)")
        return
      fi
      cgo=1
      export CC=x86_64-w64-mingw32-gcc
      ;;
    darwin/*)
      echo "⏭  Desktop ${goos}/${goarch} skipped: needs osxcross (build from macOS)"
      SAUTS+=("desktop ${goos}/${goarch} (osxcross missing)")
      return
      ;;
    *)
      echo "⏭  Desktop ${goos}/${goarch} skipped: unsupported target"
      SAUTS+=("desktop ${goos}/${goarch} (unsupported)")
      return
      ;;
  esac

  echo "→ Desktop ${goos}/${goarch}"
  if GOOS="$goos" GOARCH="$goarch" CGO_ENABLED="$cgo" \
      go build -trimpath -ldflags="${GOFLAGS_BUILD}" -o "$sortie" ./cmd/edusync-ad; then
    OK+=("$sortie")
  else
    ECHECS+=("desktop ${goos}/${goarch}")
  fi
  unset CC
}

mkdir -p "$OUT"
OK=()
ECHECS=()
SAUTS=()

MODE="${1:-all}"

if [ "$MODE" = "all" ] || [ "$MODE" = "cli" ]; then
  build_cli linux amd64
  build_cli linux arm64
  build_cli windows amd64
  build_cli darwin amd64
  build_cli darwin arm64
fi

if [ "$MODE" = "all" ] || [ "$MODE" = "desktop" ]; then
  build_desktop linux amd64
  build_desktop windows amd64
  build_desktop darwin arm64
fi

echo
echo "─── Summary (version ${VERSION}) ───────────────────────────"
for f in "${OK[@]:-}"; do
  [ -n "$f" ] && printf '  ✅ %10s  %s\n' "$(du -h "$f" | cut -f1)" "$f"
done
for f in "${SAUTS[@]:-}"; do
  [ -n "$f" ] && printf '  ⏭  skipped: %s\n' "$f"
done
for f in "${ECHECS[@]:-}"; do
  [ -n "$f" ] && printf '  ❌ failed: %s\n' "$f"
done

if [ "${#ECHECS[@]}" -gt 0 ]; then
  echo
  echo "At least one target could not be built." >&2
  exit 1
fi
