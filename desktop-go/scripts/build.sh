#!/usr/bin/env bash
set -euo pipefail

# Stage bundled tether-node resources and invoke `mygo build` with embedweb
# and the matching server version ldflag. Extra arguments are forwarded to
# `mygo build` (e.g. -platform linux/amd64,windows/amd64).

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
DESKTOP_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

VERSION="${VERSION:-$(sed -nE 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/p' "$DESKTOP_DIR/mygo.json" | head -n 1)}"
VERSION="${VERSION#v}"
MYGO_VERSION="${MYGO_VERSION:-v0.11.1}"

"$SCRIPT_DIR/stage-resources.sh" "$VERSION"

if [[ -n "${MYGO_BIN:-}" ]]; then
  MYGO=("$MYGO_BIN")
else
  MYGO=(go run "github.com/egoist/mygo/cmd/mygo@${MYGO_VERSION}")
fi

VER_LDFLAG="-X github.com/kheesu/tether/server/internal/version.Version=${VERSION}"

cd "$DESKTOP_DIR"
# nsis/makensis patches the Windows installer's script before compiling it.
PATH="$SCRIPT_DIR/nsis:$PATH" \
GOFLAGS="${GOFLAGS:+${GOFLAGS} }-tags=embedweb" \
MYGO_LDFLAGS="${MYGO_LDFLAGS:+${MYGO_LDFLAGS} }${VER_LDFLAG}" \
  "${MYGO[@]}" build -version "$VERSION" "$@"
