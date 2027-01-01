#!/usr/bin/env bash
# MyGo calls this after copying resources and before signing either release format.
set -euo pipefail

app=${1:?Pass the MyGo app bundle path}
bin="$app/Contents/MacOS"
frameworks="$app/Contents/Frameworks"
identity=${BEEPLAYER_MACOS_SIGNING_IDENTITY:--}
export GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0

test "$(uname -m)" = arm64
test -f "$app/Contents/Resources/LICENSE"
test -f "$app/Contents/Resources/THIRD_PARTY_LICENSES.md"
test -s "$app/Contents/Resources/MediaNotices/SOURCES.tsv"

# MyGo already built BeePlayer with -trimpath -ldflags "-s -w ...".
# Keep its production tags, native bindings and embedded update configuration.
test -x "$bin/BeePlayer"
test ! -L "$bin/BeePlayer"
ln -sfn BeePlayer "$bin/beeplayer-cli"
ln -sfn BeePlayer "$bin/beeplayer-plugin"
go run -mod=readonly -trimpath -ldflags="-s -w" ./scripts/build_macos_app.go -arch arm64 -stage-media "$app"

sign_args=(--force --sign "$identity")
if [[ "$identity" != "-" ]]; then
  sign_args+=(--options runtime --timestamp)
fi
for binary in "$frameworks"/*.dylib "$bin/BeePlayer"; do
  test ! -L "$binary"
  codesign "${sign_args[@]}" "$binary"
done
codesign "${sign_args[@]}" "$app"
codesign --verify --deep --strict "$app"
