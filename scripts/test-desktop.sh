#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
export BEEPLAYER_DESKTOP_TEST=1 CGO_ENABLED=0
unset MYGO_ENV
test_dir=$(mktemp -d "${TMPDIR:-/tmp}/beeplayer-test.XXXXXXXX")
trap 'rm -rf "$test_dir"' EXIT
go build -ldflags '-X github.com/nexmoe/BeePlayer/internal/profile.desktopTest=1' -o "$test_dir/BeePlayer Test" ./cmd/beeplayer
"$test_dir/BeePlayer Test" "$@"
