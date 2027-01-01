#!/usr/bin/env bash
# Build BeePlayer for iOS (arm64), embed & sign self-contained LGPL libmpv.framework,
# and optionally install onto one or more connected iOS devices via devicectl.
#
# Usage:
#   scripts/install_ios.sh [device-udid ...]
#   scripts/install_ios.sh --build-only
set -euo pipefail

ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
cd "$ROOT"

MYGO_BIN="$ROOT/build/mygo-cli"
if [[ ! -x "$MYGO_BIN" ]]; then
    echo "Building mygo CLI..."
    GOPROXY=https://goproxy.cn,direct go build -o "$MYGO_BIN" github.com/egoist/mygo/cmd/mygo
fi

LIBMPV_DYLIB="$ROOT/deps/ios-arm64/libmpv.dylib"
if [[ ! -f "$LIBMPV_DYLIB" ]]; then
    echo "Building iOS arm64 LGPL-2.1 libmpv.dylib from pinned sources..."
    bash "$ROOT/scripts/build_ios_libmpv.sh" iphoneos
fi

echo "Verifying iOS LGPL-2.1 media library compliance..."
GOPROXY=https://goproxy.cn,direct CGO_ENABLED=0 \
    go run ./scripts/download_libs.go --verify-lgpl --os=ios --arch=arm64 --out "$ROOT/deps"
if [[ ! -s "$ROOT/deps/ios-arm64/MediaNotices/SOURCES.tsv" ]]; then
    echo "ERROR: missing deps/ios-arm64/MediaNotices/SOURCES.tsv; rebuild with scripts/build_ios_libmpv.sh" >&2
    exit 1
fi

TEAM_ID="${BEEPLAYER_IOS_TEAM:-H594PP82TQ}"
BUNDLE_ID="${BEEPLAYER_IOS_IDENTIFIER:-io.beeplayer.app}"
SIGN_ID="${BEEPLAYER_IOS_SIGNING_IDENTITY:-}"

if [[ -z "$SIGN_ID" ]]; then
    # Pick the Apple Development signing identity matching TEAM_ID.
    SIGN_ID=$(python3 - "$TEAM_ID" <<'PY'
import re, subprocess, sys
team = sys.argv[1]
out = subprocess.check_output(["security", "find-certificate", "-a", "-c", "Apple Development", "-p"]).decode()
for pem in re.findall(r"-----BEGIN CERTIFICATE-----.*?-----END CERTIFICATE-----", out, re.S):
    p = subprocess.run(["openssl", "x509", "-noout", "-fingerprint", "-sha1", "-subject"], input=pem.encode(), capture_output=True)
    txt = p.stdout.decode()
    if f"OU={team}" in txt or f"OU = {team}" in txt:
        m = re.search(r"SHA1 Fingerprint=([0-9A-Fa-f:]+)", txt)
        if m:
            print(m.group(1).replace(":", ""))
            sys.exit(0)
sys.exit(1)
PY
)
fi
echo "Using Team=$TEAM_ID SigningIdentity=$SIGN_ID"

OUT_DIR="$ROOT/build/ios-out"
mkdir -p "$OUT_DIR"
# Clear previous outputs so we never accidentally repackage a stale IPA.
rm -rf "$OUT_DIR/ios-arm64" "$OUT_DIR/stage" "$OUT_DIR/BeePlayer-ios-arm64.ipa"

echo "1/4 Building BeePlayer iOS app via mygo..."
GOPROXY=https://goproxy.cn,direct BEEPLAYER_IOS_TEAM="$TEAM_ID" BEEPLAYER_IOS_DISTRIBUTION=development \
    "$MYGO_BIN" build -platform ios -o "$OUT_DIR"

IPA=$(find "$OUT_DIR/ios-arm64" -maxdepth 1 -name "*.ipa" | head -n 1)
if [[ -z "$IPA" ]]; then
    echo "ERROR: no .ipa produced in $OUT_DIR/ios-arm64" >&2
    exit 1
fi

STAGE="$OUT_DIR/stage"
rm -rf "$STAGE"
mkdir -p "$STAGE"
unzip -oq "$IPA" -d "$STAGE"
APP=$(find "$STAGE/Payload" -maxdepth 1 -name "*.app" | head -n 1)
if [[ -z "$APP" ]]; then
    echo "ERROR: Payload/*.app missing inside $IPA" >&2
    exit 1
fi

echo "2/4 Embedding libmpv.framework into $(basename "$APP")/Frameworks/..."
FW_DIR="$APP/Frameworks/libmpv.framework"
mkdir -p "$FW_DIR"
cp "$LIBMPV_DYLIB" "$FW_DIR/libmpv"
chmod 755 "$FW_DIR/libmpv"
install_name_tool -id "@rpath/libmpv.framework/libmpv" "$FW_DIR/libmpv"
rm -rf "$APP/MediaNotices"
cp -R "$ROOT/deps/ios-arm64/MediaNotices" "$APP/MediaNotices"

cat > "$FW_DIR/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleDevelopmentRegion</key>
  <string>en</string>
  <key>CFBundleExecutable</key>
  <string>libmpv</string>
  <key>CFBundleIdentifier</key>
  <string>${BUNDLE_ID}.libmpv</string>
  <key>CFBundleInfoDictionaryVersion</key>
  <string>6.0</string>
  <key>CFBundleName</key>
  <string>libmpv</string>
  <key>CFBundlePackageType</key>
  <string>FMWK</string>
  <key>CFBundleShortVersionString</key>
  <string>1.0.0</string>
  <key>CFBundleVersion</key>
  <string>1</string>
  <key>MinimumOSVersion</key>
  <string>17.0</string>
  <key>CFBundleSupportedPlatforms</key>
  <array>
    <string>iPhoneOS</string>
  </array>
</dict>
</plist>
EOF

echo "3/4 Signing libmpv.framework and re-signing $(basename "$APP")..."
ENTITLEMENTS="$STAGE/entitlements.plist"
codesign -d --entitlements - --xml "$APP" > "$ENTITLEMENTS" 2>/dev/null || true
if [[ -s "$ENTITLEMENTS" ]]; then
    python3 - "$ENTITLEMENTS" <<'PY'
import plistlib, sys
p = sys.argv[1]
with open(p, "rb") as f:
    d = plistlib.load(f)
if d.get("com.apple.developer.icloud-services") == "*":
    d["com.apple.developer.icloud-services"] = ["CloudKit"]
if isinstance(d.get("com.apple.developer.icloud-container-environment"), list):
    d["com.apple.developer.icloud-container-environment"] = "Development"
d.pop("com.apple.developer.icloud-container-development-container-identifiers", None)
d.pop("com.apple.developer.ubiquity-container-identifiers", None)
d.pop("com.apple.developer.ubiquity-kvstore-identifier", None)
if any(str(g).endswith(".*") for g in (d.get("keychain-access-groups") or [])):
    d.pop("keychain-access-groups", None)
with open(p, "wb") as f:
    plistlib.dump(d, f)
PY
fi

for fw in "$APP"/Frameworks/*.framework; do
    [[ -d "$fw" ]] || continue
    codesign --force --sign "$SIGN_ID" --timestamp=none "$fw"
done

if [[ -s "$ENTITLEMENTS" ]]; then
    codesign --force --sign "$SIGN_ID" --entitlements "$ENTITLEMENTS" --generate-entitlement-der --timestamp=none "$APP"
else
    codesign --force --sign "$SIGN_ID" --generate-entitlement-der --timestamp=none "$APP"
fi
codesign --verify --deep --strict "$APP"

FINAL_IPA="$OUT_DIR/BeePlayer-ios-arm64.ipa"
rm -f "$FINAL_IPA"
(cd "$STAGE" && zip -qry "$FINAL_IPA" Payload)
echo "Signed bundle ready: $APP"
echo "Signed IPA ready:    $FINAL_IPA"

if [[ "${1:-}" == "--build-only" ]]; then
    exit 0
fi

if [[ $# -eq 0 ]]; then
    echo "No device UDIDs supplied; pass device UDIDs to install (see: xcrun devicectl list devices)."
    exit 0
fi

echo "4/4 Installing onto target iOS devices..."
for udid in "$@"; do
    echo "Installing onto $udid ..."
    xcrun devicectl device install app --device "$udid" "$APP"
done
echo "ALL DONE!"
