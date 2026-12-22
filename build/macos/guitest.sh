#!/bin/bash
# Runs the macOS GUI tests (build tag "guitest") in the logged-in user session.
#
# GUI tests need a connection to the window server, which processes started over SSH do not have. This script
# builds each package's test binary, wraps it in a small app bundle, and starts it with `open`, so it runs in the
# session of the user who is logged in at the Mac (the screen may be locked). The tests send their own mouse and
# key events to their own windows; they never move the real pointer or type into other apps. They do not need the
# Screen Recording permission.
#
# Usage: bash build/macos/guitest.sh [-run REGEXP] [-out DIR] [-timeout DURATION] [PACKAGE ...]
#   -run REGEXP        run only the tests that match (passed to go test as -test.run)
#   -out DIR           save window snapshots (PNG) to DIR
#   -timeout DURATION  stop a package's tests after DURATION (default 120s)
#   PACKAGE            packages to test (default: every package that has GUI tests)
# The exit status is 0 only if every package passed. Copies made by the tests go to a private, named pasteboard,
# not the user's clipboard.
set -euo pipefail

usage() {
	sed -n '2,16p' "$0" | sed 's/^# \{0,1\}//'
}

run=""
out=""
timeout="120s"
pkgs=()
while [[ $# -gt 0 ]]; do
	case "$1" in
	-run | -out | -timeout)
		if [[ $# -lt 2 || -z "$2" ]]; then
			echo "guitest.sh: $1 needs a value" >&2
			exit 2
		fi
		;;
	esac
	case "$1" in
	-run)
		run="$2"
		shift 2
		;;
	-out)
		out="$2"
		shift 2
		;;
	-timeout)
		timeout="$2"
		shift 2
		;;
	-h | --help)
		usage
		exit 0
		;;
	-*)
		echo "guitest.sh: unknown option $1" >&2
		usage >&2
		exit 2
		;;
	*)
		pkgs+=("$1")
		shift
		;;
	esac
done

if [[ "$(uname)" != "Darwin" ]]; then
	echo "guitest.sh: run this on a Mac" >&2
	exit 1
fi
if [[ "$(stat -f %Su /dev/console)" != "$(id -un)" ]]; then
	echo "guitest.sh: $(id -un) must be logged in at the Mac (the screen may be locked)" >&2
	exit 1
fi

# Resolve -out against the directory the script was started from, before changing to the repository root.
if [[ -n "$out" ]]; then
	mkdir -p "$out"
	out="$(cd "$out" && pwd)"
fi

cd "$(dirname "$0")/../.."
if [[ ${#pkgs[@]} -eq 0 ]]; then
	while IFS= read -r dir; do
		pkgs+=("./$dir")
	done < <(grep -rl --include='*_test.go' '^//go:build darwin && guitest' . | xargs -n1 dirname | sed 's|^\./||' | sort -u)
fi

export CGO_ENABLED=1
export MACOSX_DEPLOYMENT_TARGET=14.0
export CGO_CFLAGS="-O2 -g -mmacosx-version-min=14.0"
export CGO_LDFLAGS="-mmacosx-version-min=14.0 -Wl,-no_warn_duplicate_libraries"

work="$(mktemp -d "${TMPDIR:-/tmp}/captureagent-guitest.XXXXXX")"
lock="${TMPDIR:-/tmp}/captureagent-guitest.lock"
cleanup() {
	rm -rf "$work"
	if [[ -n "${locked:-}" ]]; then
		rmdir "$lock" 2>/dev/null || true
	fi
}
trap cleanup EXIT

# Only one GUI test app runs at a time: which window is the key window is shared by the whole session.
for i in $(seq 1 600); do
	if mkdir "$lock" 2>/dev/null; then
		locked=1
		break
	fi
	if [[ $i -eq 1 ]]; then
		echo "guitest.sh: waiting for another GUI test run to finish ($lock); remove it if no run is active" >&2
	fi
	sleep 1
done
if [[ -z "${locked:-}" ]]; then
	echo "guitest.sh: another GUI test run holds $lock; remove it if no run is active" >&2
	exit 1
fi

status=0
for pkg in "${pkgs[@]}"; do
	name="$(basename "$(cd "$pkg" && pwd)")"
	if [[ "$(cd "$pkg" && pwd)" == "$(pwd)" ]]; then
		name="captureagent"
	fi
	app="$work/$name-guitest.app"
	mkdir -p "$app/Contents/MacOS"
	echo "== $pkg"
	if ! go test -c -tags guitest -o "$app/Contents/MacOS/$name-guitest" "$pkg"; then
		status=1
		continue
	fi
	cat >"$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIdentifier</key>
	<string>com.icewaterthermos.captureagent.guitest.$name</string>
	<key>CFBundleName</key>
	<string>$name-guitest</string>
	<key>CFBundleExecutable</key>
	<string>$name-guitest</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>LSUIElement</key>
	<true/>
	<key>LSMinimumSystemVersion</key>
	<string>14.0</string>
</dict>
</plist>
PLIST
	if ! codesign --force --sign - --timestamp=none "$app" >"$work/$name.sign" 2>&1; then
		cat "$work/$name.sign" >&2
		echo "FAIL $pkg (codesign failed)"
		status=1
		continue
	fi
	# The test binary writes its exit code to the status file, so a crash after "PASS" still counts as a failure.
	args=(-test.v -test.timeout "$timeout" -test.count 1 -guitest.status "$work/$name.status")
	if [[ -n "$run" ]]; then
		args+=(-test.run "$run")
	fi
	if [[ -n "$out" ]]; then
		args+=(-guitest.out "$out")
	fi
	: >"$work/$name.out"
	: >"$work/$name.err"
	open -W -n --stdout "$work/$name.out" --stderr "$work/$name.err" "$app" --args "${args[@]}"
	cat "$work/$name.out"
	if [[ -s "$work/$name.err" ]]; then
		sed 's/^/stderr: /' "$work/$name.err"
	fi
	code="$(cat "$work/$name.status" 2>/dev/null || true)"
	if [[ "$(tail -n 1 "$work/$name.out")" != "PASS" || "$code" != "0" ]]; then
		echo "FAIL $pkg (exit code: ${code:-none})"
		status=1
	else
		echo "ok   $pkg"
	fi
done
exit $status
