#!/bin/sh
# Builds bin/hortix with the real web UI embedded. Usage:
#   scripts/build-with-web.sh <ldflags>
#
# internal/web/dist/index.html is a committed placeholder, so `go build ./...`
# works without Node. This script saves the placeholder, puts the real build
# (web/dist) in its place, compiles (go:embed takes the real files into the
# binary) and puts the placeholder back. The restore runs from an EXIT trap,
# so it also runs when the copy or the compile fails or the build is
# interrupted, and a failed restore fails the script.
set -eu

dist=internal/web/dist
placeholder="$(mktemp)"
cp "$dist/index.html" "$placeholder"

restore() {
	rm -rf "$dist" &&
		mkdir -p "$dist" &&
		cp "$placeholder" "$dist/index.html" &&
		rm -f "$placeholder"
}
on_exit() {
	status=$?
	trap - EXIT
	if ! restore; then
		echo "build-with-web: could not restore $dist/index.html; the placeholder is in $placeholder" >&2
		[ "$status" -ne 0 ] || status=1
	fi
	exit "$status"
}
trap on_exit EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

rm -rf "$dist"
cp -R web/dist "$dist"
CGO_ENABLED=0 go build -ldflags "$1" -o bin/hortix ./cmd/hortix
