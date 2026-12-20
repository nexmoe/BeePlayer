#!/usr/bin/env bash
# MyGo calls this after copying resources and before signing either release format.
set -euo pipefail

app=${1:?Pass the MyGo app bundle path}
bin="$app/Contents/MacOS"
frameworks="$app/Contents/Frameworks"
media=deps/darwin-arm64
identity=${BEEPLAYER_MACOS_SIGNING_IDENTITY:--}
export GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0

test "$(uname -m)" = arm64
test -f "$app/Contents/Resources/LICENSE"
test -f "$app/Contents/Resources/THIRD_PARTY_LICENSES.md"
test -s "$app/Contents/Resources/MediaNotices/SOURCES.tsv"
version=${BEEPLAYER_VERSION:-$(plutil -extract CFBundleShortVersionString raw -o - "$app/Contents/Info.plist")}
GOOS=darwin GOARCH=arm64 go build -mod=readonly -trimpath -ldflags "-X main.version=$version" \
  -o "$bin/beeplayer-cli" ./cmd/beeplayer-cli
GOOS=darwin GOARCH=arm64 go build -mod=readonly -trimpath -o "$bin/beeplayer-plugin" ./cmd/beeplayer-plugin

mkdir -p "$frameworks"
for library in "$media"/*.dylib; do
  test -f "$library"
  lipo -verify_arch arm64 "$library"
  cp -pL "$library" "$frameworks/"
done
go run ./scripts/build_macos_app.go -arch arm64 -verify-lgpl "$app"

sign_args=(--force --sign "$identity")
if [[ "$identity" != "-" ]]; then
  sign_args+=(--options runtime --timestamp)
fi
for binary in "$bin/beeplayer-cli" "$bin/beeplayer-plugin" "$frameworks"/*.dylib; do
  codesign "${sign_args[@]}" "$binary"
done
codesign "${sign_args[@]}" "$app"
codesign --verify --deep --strict "$app"
