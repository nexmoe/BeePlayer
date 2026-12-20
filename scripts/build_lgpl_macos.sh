#!/usr/bin/env bash
# Build the arm64 macOS media libraries from pinned upstream source archives.
set -euo pipefail

if [[ $(uname -s) != Darwin || $(uname -m) != arm64 ]]; then
    echo "Run this script on Apple Silicon macOS (arm64)." >&2
    exit 1
fi
for tool in autoreconf cmake curl go meson ninja pkg-config python3 xcrun; do
    if ! command -v "$tool" >/dev/null; then
        echo "Missing $tool. See THIRD_PARTY_LICENSES.md for build prerequisites." >&2
        exit 1
    fi
done
if ! python3 -c 'import jinja2' 2>/dev/null; then
    echo "Install Jinja2 for the Python interpreter used by Meson." >&2
    exit 1
fi

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
cd "$root"
mkdir -p deps
if [[ -e deps/darwin-arm64 || -L deps/darwin-arm64 ]]; then
    echo "Move the existing deps/darwin-arm64 directory before rebuilding." >&2
    exit 1
fi
work=$(mktemp -d "$root/deps/.lgpl-build.XXXXXXXX")
cleanup() {
    if [[ $? != 0 && ${BEEPLAYER_LGPL_KEEP_WORK:-0} == 1 ]]; then
        echo "Retained failed build in $work" >&2
    else
        rm -rf -- "$work"
    fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

prefix="$work/prefix"
stage="$work/darwin-arm64"
notices="$stage/MediaNotices"
cache=${BEEPLAYER_LGPL_CACHE:-"$work/archives"}
mkdir -p "$cache" "$prefix" "$notices"
jobs=${BEEPLAYER_LGPL_JOBS:-$(sysctl -n hw.logicalcpu)}
export LC_ALL=C
export SOURCE_DATE_EPOCH=1764547200
export MACOSX_DEPLOYMENT_TARGET=13.0
export SDKROOT
SDKROOT=$(xcrun --sdk macosx --show-sdk-path)
export CC CXX
CC=$(xcrun --find clang)
CXX=$(xcrun --find clang++)
unset CPATH C_INCLUDE_PATH CPLUS_INCLUDE_PATH LIBRARY_PATH DYLD_LIBRARY_PATH DYLD_FALLBACK_LIBRARY_PATH PKG_CONFIG_PATH PKG_CONFIG_SYSROOT_DIR
export PKG_CONFIG_LIBDIR="$prefix/lib/pkgconfig"
export CFLAGS="-O2 -ffile-prefix-map=$work=."
export CXXFLAGS="$CFLAGS"
export CPPFLAGS=
export LDFLAGS="-Wl,-headerpad_max_install_names"

manifest="$notices/SOURCES.tsv"
printf 'Component\tSHA-256\tSource archive\n' > "$manifest"
while read -r name digest url; do
    echo "Preparing $name"
    archive="$cache/$name.tar"
    if [[ ! -f "$archive" ]]; then
        curl --fail --silent --show-error --location --retry 3 "$url" -o "$work/$name.tar"
        printf '%s  %s\n' "$digest" "$work/$name.tar" | shasum -a 256 -c -
        cp "$work/$name.tar" "$archive"
    fi
    printf '%s  %s\n' "$digest" "$archive" | shasum -a 256 -c -
    mkdir "$work/$name"
    tar -xf "$archive" -C "$work/$name" --strip-components 1
    printf '%s\t%s\t%s\n' "$name" "$digest" "$url" >> "$manifest"
done <<'SOURCES'
dav1d cce88ebcffd3f790bde49caa75f97b9cc2dd54ca8f57e38c62707266ec71bc4e https://download.videolan.org/pub/videolan/dav1d/1.5.2/dav1d-1.5.2.tar.xz
fast_float 95c7730f3db8bfb8568e26387bed5df5284158c408d2c6411ed8ad4f5a6dc9ae https://codeload.github.com/fastfloat/fast_float/tar.gz/1bf70101536d37fa9954cc4f03fd0903d045a9f3
expat 7c853a76f7c2a562c3edfd84ca47e487d9eff3966786191dfb60cc441daf82d6 https://codeload.github.com/libexpat/libexpat/tar.gz/refs/tags/R_2_7_3
ffmpeg 679aa13a19415d5ddab91e580084e3ab20c963c8240001e5cbb955a97bdd81b1 https://codeload.github.com/FFmpeg/FFmpeg/tar.gz/refs/tags/n8.0.1
fontconfig 82e73b26adad651b236e5f5d4b3074daf8ff0910188808496326bd3449e5261d https://codeload.github.com/fontconfig/fontconfig/tar.gz/refs/tags/2.17.1
freetype 32427e8c471ac095853212a37aef816c60b42052d4d9e48230bab3bdf2936ccc https://download.savannah.gnu.org/releases/freetype/freetype-2.14.1.tar.xz
fribidi 5a1d187a33daa58fcee2ad77f0eb9d136dd6fa4096239199ba31e850d397e8a8 https://codeload.github.com/fribidi/fribidi/tar.gz/refs/tags/v1.0.16
harfbuzz ecb603aa426a8b24665718667bda64a84c1504db7454ee4cadbd362eea64e545 https://github.com/harfbuzz/harfbuzz/releases/download/12.2.0/harfbuzz-12.2.0.tar.xz
libass 78f1179b838d025e9c26e8fef33f8092f65611444ffa1bfc0cfac6a33511a05a https://github.com/libass/libass/releases/download/0.17.4/libass-0.17.4.tar.xz
libogg 95b643da661155d79db9de2fca55daed3a8d491039829def246aacb3d9201c81 https://codeload.github.com/xiph/ogg/tar.gz/refs/tags/v1.3.6
libplacebo 716954501d9b76e6906fddda66febc5886493d0673dd265ec1e6e52f4e5cd7c6 https://codeload.github.com/haasn/libplacebo/tar.gz/refs/tags/v7.351.0
libvorbis 270c76933d0934e42c5ee0a54a36280e2d87af1de3cc3e584806357e237afd13 https://codeload.github.com/xiph/vorbis/tar.gz/refs/tags/v1.3.7
libwebp e4ab7009bf0629fd11982d4c2aa83964cf244cffba7347ecd39019a9e38c4564 https://storage.googleapis.com/downloads.webmproject.org/releases/webp/libwebp-1.6.0.tar.gz
mpv ee21092a5ee427353392360929dc64645c54479aefdb5babc5cfbb5fad626209 https://codeload.github.com/mpv-player/mpv/tar.gz/refs/tags/v0.41.0
soxr db6ca1b1e8405c6ef92f8294fc123d910abf0a114003b3f0f13fa57a95fd62d0 https://codeload.github.com/chirlu/soxr/tar.gz/refs/tags/0.1.3
speex beaf2642e81a822eaade4d9ebf92e1678f301abfc74a29159c4e721ee70fdce0 https://codeload.github.com/xiph/speex/tar.gz/refs/tags/Speex-1.2.1
vulkan-headers 400dc4bc49438f24ab9e90e6e587d9b1621a236f05eba80f6c048d7a1a96d353 https://codeload.github.com/KhronosGroup/Vulkan-Headers/tar.gz/cacef3039d277c448c89336290ec3937270b0996
zimg be89390f13a5c9b2388ce0f44a5e89364a20c1c57ce46d382b1fcc3967057577 https://codeload.github.com/sekrit-twc/zimg/tar.gz/refs/tags/release-3.0.6
SOURCES

build_meson() {
    local name=$1
    shift
    meson setup "$work/build-$name" "$work/$name" --prefix="$prefix" --libdir=lib \
        --buildtype=release --wrap-mode=nodownload -Ddefault_library=shared -Dauto_features=disabled "$@"
    meson compile -C "$work/build-$name" -j "$jobs"
    meson install -C "$work/build-$name" --no-rebuild
}

build_cmake() {
    local name=$1 source=$2
    shift 2
    cmake -S "$work/$name/$source" -B "$work/build-$name" -G Ninja \
        -DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX="$prefix" -DCMAKE_INSTALL_LIBDIR=lib \
        -DCMAKE_PREFIX_PATH="$prefix" -DCMAKE_OSX_ARCHITECTURES=arm64 -DCMAKE_OSX_SYSROOT="$SDKROOT" \
        -DCMAKE_POLICY_VERSION_MINIMUM=3.5 -DCMAKE_INSTALL_NAME_DIR=@rpath \
        -DCMAKE_FIND_USE_PACKAGE_REGISTRY=OFF -DBUILD_SHARED_LIBS=ON "$@"
    cmake --build "$work/build-$name" --parallel "$jobs"
    cmake --install "$work/build-$name"
}

build_autotools() (
    cd "$work/$1"
    shift
    autoreconf --force --install
    ./configure --prefix="$prefix" --enable-shared --disable-static "$@"
    make -j "$jobs"
    make install
)

build_meson dav1d -Denable_tools=false -Denable_tests=false -Denable_examples=false
build_cmake expat expat -DEXPAT_BUILD_TOOLS=OFF -DEXPAT_BUILD_TESTS=OFF -DEXPAT_BUILD_EXAMPLES=OFF -DEXPAT_BUILD_DOCS=OFF
# HarfBuzz uses this FreeType build. Disable the reverse optional dependency.
build_meson freetype -Dharfbuzz=disabled -Dzlib=system -Dtests=disabled
build_meson fribidi -Dbin=false -Ddocs=false -Dtests=false
build_meson harfbuzz -Dfreetype=enabled -Dtests=disabled -Dutilities=disabled
build_meson fontconfig -Dxml-backend=expat -Dcache-build=disabled \
    '-Ddefault-fonts-dirs=/System/Library/Fonts,/Library/Fonts'
build_meson libass -Dfontconfig=enabled -Dcoretext=enabled -Dasm=enabled
rmdir "$work/libplacebo/3rdparty/"{fast_float,Vulkan-Headers}
mv "$work/fast_float" "$work/libplacebo/3rdparty/fast_float"
mv "$work/vulkan-headers" "$work/libplacebo/3rdparty/Vulkan-Headers"
build_meson libplacebo -Ddemos=false -Dopengl=disabled -Dvulkan=disabled -Ddovi=disabled
build_cmake libogg . -DBUILD_TESTING=OFF -DINSTALL_DOCS=OFF
build_cmake libvorbis . -DBUILD_TESTING=OFF
build_cmake libwebp . -DWEBP_BUILD_ANIM_UTILS=OFF -DWEBP_BUILD_CWEBP=OFF -DWEBP_BUILD_DWEBP=OFF \
    -DWEBP_BUILD_GIF2WEBP=OFF -DWEBP_BUILD_IMG2WEBP=OFF -DWEBP_BUILD_VWEBP=OFF \
    -DWEBP_BUILD_WEBPINFO=OFF -DWEBP_BUILD_WEBPMUX=OFF -DWEBP_BUILD_EXTRAS=OFF
build_cmake soxr . -DBUILD_TESTS=OFF -DWITH_OPENMP=OFF -DWITH_LSR_BINDINGS=OFF -DWITH_AVFFT=OFF
build_autotools speex
build_autotools zimg

(
    cd "$work/ffmpeg"
    ./configure --prefix="$prefix" --arch=arm64 --cc="$CC" --cxx="$CXX" \
        --disable-autodetect --disable-programs --disable-doc \
        --disable-gpl --disable-version3 --disable-nonfree \
        --disable-librubberband --disable-libx264 --disable-libx265 --disable-libxvid --disable-libvidstab \
        --enable-shared --disable-static --enable-videotoolbox --enable-audiotoolbox --enable-securetransport \
        --enable-libdav1d --enable-libass --enable-libwebp --enable-libzimg --enable-libfreetype \
        --enable-libfontconfig --enable-libfribidi --enable-libharfbuzz --enable-libsoxr \
        --enable-libvorbis --enable-libspeex --enable-zlib --enable-pthreads \
        --extra-cflags="$CFLAGS -I$prefix/include" --extra-ldflags="$LDFLAGS -L$prefix/lib" || {
        tail -70 ffbuild/config.log >&2
        exit 1
    }
    for feature in VIDEOTOOLBOX AUDIOTOOLBOX SECURETRANSPORT; do
        if ! grep -qx "#define CONFIG_${feature} 1" config.h; then
            echo "FFmpeg did not enable $feature" >&2
            exit 1
        fi
    done
    make -j "$jobs"
    make install
)

build_meson mpv -Dgpl=false -Dlibmpv=true -Dcplayer=false -Drubberband=disabled \
    -Dcocoa=enabled -Dgl=enabled -Dgl-cocoa=enabled -Dvideotoolbox-gl=enabled -Dvulkan=disabled \
    -Dswift-build=enabled "-Dswift-flags=-target arm64-apple-macos$MACOSX_DEPLOYMENT_TARGET" \
    -Dcoreaudio=enabled -Davfoundation=enabled -Diconv=enabled \
    -Dlibavdevice=enabled -Dzimg=enabled -Dbuild-date=false

# Retain the licenses for the code we ship and the inputs to reconstruct it.
for name in dav1d fontconfig fribidi harfbuzz libass libogg libvorbis libwebp speex zimg; do
    mkdir "$notices/$name"
    cp "$work/$name/COPYING" "$notices/$name/"
done
for name in expat ffmpeg freetype libplacebo mpv soxr; do
    mkdir "$notices/$name"
done
cp "$work/expat/expat/COPYING" "$notices/expat/"
cp "$work/ffmpeg/"{COPYING.LGPLv2.1,LICENSE.md} "$notices/ffmpeg/"
cp "$work/freetype/"{LICENSE.TXT,docs/FTL.TXT} "$notices/freetype/"
cp "$work/libplacebo/LICENSE" "$notices/libplacebo/"
cp "$work/libplacebo/3rdparty/fast_float/LICENSE-MIT" "$notices/libplacebo/fast_float-MIT.txt"
cp -R "$work/libplacebo/3rdparty/Vulkan-Headers/"{LICENSE.md,LICENSES} "$notices/libplacebo/"
cp "$work/libwebp/PATENTS" "$notices/libwebp/"
cp "$work/mpv/"{Copyright,LICENSE.LGPL} "$notices/mpv/"
cp "$work/soxr/"{LICENCE,COPYING.LGPL} "$notices/soxr/"
{
    xcodebuild -version 2>/dev/null || "$CC" --version
    xcrun --sdk macosx --show-sdk-version
    xcrun swiftc --version
    meson --version
    cmake --version
    autoreconf --version | sed -n '1p'
    pkg-config --version
    printf 'MACOSX_DEPLOYMENT_TARGET=%s\nSOURCE_DATE_EPOCH=%s\n' "$MACOSX_DEPLOYMENT_TARGET" "$SOURCE_DATE_EPOCH"
} > "$notices/BUILD_TOOLS.txt"
cp "$work/ffmpeg/ffbuild/config.log" "$notices/ffmpeg/"
cp "$work/build-mpv/meson-info/intro-buildoptions.json" "$notices/mpv/"

# Copy the versioned library IDs and rewrite all third-party imports to their
# relocated sibling. Reject references to anything outside the build prefix
# and the macOS SDK runtime libraries.
python3 scripts/relocate_macos_dylibs.py "$prefix/lib" "$stage"

GOPROXY=${GOPROXY:-https://goproxy.cn,direct} CGO_ENABLED=0 \
    go run ./scripts/download_libs.go --verify-lgpl --os=darwin --arch=arm64 --out "$work"

# Refuse to nest or replace a directory created by a concurrent build.
python3 - "$stage" "$root/deps/darwin-arm64" <<'PY'
import os
import sys

staged, destination = sys.argv[1:]
os.rename(staged, destination)
PY
echo "Built verified dylibs in deps/darwin-arm64"
