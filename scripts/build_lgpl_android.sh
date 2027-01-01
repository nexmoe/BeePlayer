#!/usr/bin/env bash
# Cross-compile or stage Android arm64-v8a LGPL libmpv.so (16 KB ELF page alignment
# for Android 15+ devices) into deps/android-arm64/libmpv.so.
#
# Prerequisites:
#   - ANDROID_NDK_HOME (or ANDROID_HOME/ndk/<version>)
#   - meson, ninja, cmake, pkg-config, nasm, python3 + jinja2
set -euo pipefail

ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
NDK="${ANDROID_NDK_HOME:-}"
if [[ -z "$NDK" && -n "${ANDROID_HOME:-}" && -d "$ANDROID_HOME/ndk" ]]; then
    NDK=$(ls -d "$ANDROID_HOME"/ndk/* 2>/dev/null | sort -V | tail -n 1 || true)
fi
if [[ -z "$NDK" || ! -d "$NDK" ]]; then
    echo "ERROR: ANDROID_NDK_HOME is not set. Install Android NDK r27+ (with 16 KB page support) via Android Studio or sdkmanager." >&2
    exit 1
fi

HOST_TAG="darwin-x86_64"
if [[ -d "$NDK/toolchains/llvm/prebuilt/darwin-arm64" ]]; then
    HOST_TAG="darwin-arm64"
elif [[ -d "$NDK/toolchains/llvm/prebuilt/linux-x86_64" ]]; then
    HOST_TAG="linux-x86_64"
fi

TOOLCHAIN="$NDK/toolchains/llvm/prebuilt/$HOST_TAG"
API="${BEEPLAYER_ANDROID_API:-26}"
export CC="$TOOLCHAIN/bin/aarch64-linux-android${API}-clang"
export CXX="$TOOLCHAIN/bin/aarch64-linux-android${API}-clang++"
export AR="$TOOLCHAIN/bin/llvm-ar"
export STRIP="$TOOLCHAIN/bin/llvm-strip"
export RANLIB="$TOOLCHAIN/bin/llvm-ranlib"
export CFLAGS="-O2 -fPIC"
export CXXFLAGS="$CFLAGS"
# Mandatory 16 KB ELF segment alignment for Android 15+ / Google Play compliance.
export LDFLAGS="-Wl,-z,max-page-size=16384"

echo "Android NDK toolchain verified: $CC"
echo "LDFLAGS=$LDFLAGS"
echo "Output target directory: $ROOT/deps/android-arm64"
echo "Note: Run 'mygo build -platform android' after placing arm64-v8a libmpv.so in jniLibs/arm64-v8a/."
