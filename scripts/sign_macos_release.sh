#!/usr/bin/env bash
# MyGo calls this after copying resources and before signing either release format.
set -euo pipefail

app=${1:?Pass the MyGo app bundle path}
arch=${2:-arm64}
bin="$app/Contents/MacOS"
frameworks="$app/Contents/Frameworks"
identity=${BEEPLAYER_MACOS_SIGNING_IDENTITY:--}
entitlements=${BEEPLAYER_MACOS_ENTITLEMENTS:-}
export GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0

case "$arch" in
  arm64) macho_arch=arm64 ;;
  amd64) macho_arch=x86_64 ;;
  *) printf 'Unsupported macOS media architecture: %s\n' "$arch" >&2; exit 1 ;;
esac
test "$(lipo -archs "$bin/BeePlayer")" = "$macho_arch"
test -f "$app/Contents/Resources/LICENSE"
test -f "$app/Contents/Resources/THIRD_PARTY_LICENSES.md"
test -s "$app/Contents/Resources/MediaNotices/SOURCES.tsv"

# MyGo already built BeePlayer with -trimpath -ldflags "-s -w ...".
# Keep its production tags, native bindings and embedded update configuration.
test -x "$bin/BeePlayer"
test ! -L "$bin/BeePlayer"
ln -sfn BeePlayer "$bin/beeplayer-cli"
ln -sfn BeePlayer "$bin/beeplayer-plugin"
go run -mod=readonly -trimpath -ldflags="-s -w" ./scripts/build_macos_app.go -arch "$arch" -stage-media "$app"

# MyGo stages Zig libraries as resources. Put SQLite with the signed code so
# hardened runtime library validation accepts it in Developer ID builds.
mv "$app/Contents/Resources/libSqlitecore.dylib" "$frameworks/libSqlitecore.dylib"

sign_args=(--force --sign "$identity")
case "$identity" in
  -) ;;
  "Apple Development:"*) sign_args+=(--options runtime --timestamp=none) ;;
  *) sign_args+=(--options runtime --timestamp) ;;
esac
for binary in "$frameworks"/*.dylib "$bin/BeePlayer"; do
  test ! -L "$binary"
  codesign "${sign_args[@]}" "$binary"
done
if [[ -n "$entitlements" ]]; then
  sign_args+=(--entitlements "$entitlements")
fi
codesign "${sign_args[@]}" "$app"
codesign --verify --deep --strict "$app"
