#!/bin/sh
set -eu

version=${1:-}
printf '%s\n' "$version" | LC_ALL=C /usr/bin/grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z]+([.-][0-9A-Za-z]+)*)?$' \
    || { printf 'Usage: %s X.Y.Z[-rc.1]\n' "$0" >&2; exit 1; }
[ "$(go env GOOS)" = darwin ] || { printf 'Release packages must be built on macOS.\n' >&2; exit 1; }
architecture=$(go env GOARCH)
case "$architecture" in arm64|amd64) ;; *) exit 1 ;; esac
root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"
mkdir -p dist
staging=$(mktemp -d "${TMPDIR:-/tmp}/findo-package.XXXXXX")
trap 'rm -rf "$staging"' EXIT
trap 'exit 1' HUP INT TERM
export CGO_ENABLED=1
export MACOSX_DEPLOYMENT_TARGET=14.0
export CGO_CFLAGS="${CGO_CFLAGS:--O2 -g} -mmacosx-version-min=14.0"
export CGO_LDFLAGS="${CGO_LDFLAGS:--O2 -g} -mmacosx-version-min=14.0"
go build -trimpath -ldflags "-s -w -X findo/internal/app.version=$version" -o "$staging/findo" ./cmd/findo
# An ad-hoc signature supports local execution on Apple Silicon; it is not notarization.
codesign --force --sign - "$staging/findo"
[ "$("$staging/findo" --version)" = "findo $version" ]
cp LICENSE README.md README.en.md CHANGELOG.md "$staging/"
cp rules/official.yaml "$staging/official.yaml"
cp rules/macos-caches.yaml "$staging/macos-caches.yaml"
COPYFILE_DISABLE=1 tar -czf "dist/findo_darwin_$architecture.tar.gz" -C "$staging" findo official.yaml macos-caches.yaml LICENSE README.md README.en.md CHANGELOG.md
printf 'Created dist/findo_darwin_%s.tar.gz\n' "$architecture"
