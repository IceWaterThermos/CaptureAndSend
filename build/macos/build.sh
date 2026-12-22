#!/usr/bin/env bash
# Builds dist/CaptureAgent.app (macOS 14+, run on a Mac).
#
#   bash build/macos/build.sh                      # ad-hoc signature
#   bash build/macos/build.sh --sign "<identity>"  # sign with a code-signing identity
#
# Run it from anywhere; it works from the repository root. The result is dist/CaptureAgent.app.
set -euo pipefail

SIGN_IDENTITY="-"
while [ $# -gt 0 ]; do
	case "$1" in
	--sign)
		if [ $# -lt 2 ] || [ -z "$2" ]; then
			echo "build.sh: --sign needs a signing identity" >&2
			exit 2
		fi
		SIGN_IDENTITY="$2"
		shift 2
		;;
	-h | --help)
		echo "usage: bash build/macos/build.sh [--sign \"<signing identity>\"]"
		exit 0
		;;
	*)
		echo "build.sh: unknown argument: $1" >&2
		exit 2
		;;
	esac
done

for tool in go iconutil codesign; do
	if ! command -v "$tool" >/dev/null 2>&1; then
		echo "build.sh: required tool not found: $tool" >&2
		exit 1
	fi
done

# Repository root = two levels above this script (build/macos/build.sh).
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

APP="dist/CaptureAgent.app"
TMP="$(mktemp -d)"
# Assemble the bundle in the temporary folder, so a failed build leaves the previous app in dist untouched.
NEW="$TMP/CaptureAgent.app"
trap 'rm -rf "$TMP"' EXIT

# The Go build cache does not key on MACOSX_DEPLOYMENT_TARGET, so the minimum version is also put in the
# cgo flags (which it does key on). Otherwise objects cached for the build machine's macOS get linked in.
export CGO_ENABLED=1
export MACOSX_DEPLOYMENT_TARGET=14.0
export CGO_CFLAGS="-O2 -g -mmacosx-version-min=14.0"
# Several cgo packages each link libobjc; the Xcode 15+ linker warns about the repeats, which is harmless.
export CGO_LDFLAGS="-mmacosx-version-min=14.0 -Wl,-no_warn_duplicate_libraries"

mkdir -p "$NEW/Contents/MacOS" "$NEW/Contents/Resources"

echo "build.sh: compiling"
go build -trimpath -ldflags "-s -w" -o "$NEW/Contents/MacOS/CaptureAgent" .

cp build/macos/Info.plist "$NEW/Contents/Info.plist"

echo "build.sh: generating icon"
go run ./internal/appicon/geniconset -out "$TMP/CaptureAgent.iconset"
iconutil -c icns -o "$NEW/Contents/Resources/CaptureAgent.icns" "$TMP/CaptureAgent.iconset"

echo "build.sh: signing"
codesign --force --sign "$SIGN_IDENTITY" --timestamp=none "$NEW"

mkdir -p dist
rm -rf "$APP"
mv "$NEW" "$APP"

echo "build.sh: built $ROOT/$APP"
