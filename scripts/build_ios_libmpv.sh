#!/usr/bin/env bash
# Build a self-contained LGPL-2.1-or-later dynamic libmpv.dylib (arm64) for iOS
# from pinned upstream source archives with SHA-256 verification and full
# MediaNotices output. Uses Apple SecureTransport, VideoToolbox and AudioToolbox
# (no GPL, no LGPLv3/--enable-version3, no OpenSSL/GnuTLS/GMP/libbluray).
#
# Usage:
#   scripts/build_ios_libmpv.sh [iphoneos|iphonesimulator]
#   scripts/build_ios_libmpv.sh --check-only
set -euo pipefail

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
die() { echo "iOS media: $*" >&2; exit 1; }

sources() {
    cat <<'SOURCES'
dav1d cce88ebcffd3f790bde49caa75f97b9cc2dd54ca8f57e38c62707266ec71bc4e https://download.videolan.org/pub/videolan/dav1d/1.5.2/dav1d-1.5.2.tar.xz
fast_float 95c7730f3db8bfb8568e26387bed5df5284158c408d2c6411ed8ad4f5a6dc9ae https://codeload.github.com/fastfloat/fast_float/tar.gz/1bf70101536d37fa9954cc4f03fd0903d045a9f3
ffmpeg 679aa13a19415d5ddab91e580084e3ab20c963c8240001e5cbb955a97bdd81b1 https://codeload.github.com/FFmpeg/FFmpeg/tar.gz/refs/tags/n8.0.1
freetype 32427e8c471ac095853212a37aef816c60b42052d4d9e48230bab3bdf2936ccc https://download.savannah.gnu.org/releases/freetype/freetype-2.14.1.tar.xz
fribidi 5a1d187a33daa58fcee2ad77f0eb9d136dd6fa4096239199ba31e850d397e8a8 https://codeload.github.com/fribidi/fribidi/tar.gz/refs/tags/v1.0.16
harfbuzz ecb603aa426a8b24665718667bda64a84c1504db7454ee4cadbd362eea64e545 https://github.com/harfbuzz/harfbuzz/releases/download/12.2.0/harfbuzz-12.2.0.tar.xz
libass 78f1179b838d025e9c26e8fef33f8092f65611444ffa1bfc0cfac6a33511a05a https://github.com/libass/libass/releases/download/0.17.4/libass-0.17.4.tar.xz
libplacebo 716954501d9b76e6906fddda66febc5886493d0673dd265ec1e6e52f4e5cd7c6 https://codeload.github.com/haasn/libplacebo/tar.gz/refs/tags/v7.351.0
mpv ee21092a5ee427353392360929dc64645c54479aefdb5babc5cfbb5fad626209 https://codeload.github.com/mpv-player/mpv/tar.gz/refs/tags/v0.41.0
vulkan-headers 400dc4bc49438f24ab9e90e6e587d9b1621a236f05eba80f6c048d7a1a96d353 https://codeload.github.com/KhronosGroup/Vulkan-Headers/tar.gz/cacef3039d277c448c89336290ec3937270b0996
SOURCES
}

[[ $# -le 1 ]] || die "usage: $0 [iphoneos|iphonesimulator|--check-only]"
case ${1:-iphoneos} in
    --check-only)
        bash -n "$0"
        sources | awk 'NF!=3 || length($2)!=64 || $2 !~ /^[a-f0-9]+$/ || $3 !~ /^https:\/\// || seen[$1]++ {exit 1} END {if(NR!=10)exit 1}'
        echo "iOS LGPL-2.1 media script and source pins OK (no build)"
        exit 0 ;;
    iphoneos)
        sdk_name=iphoneos
        out_dir="$root/deps/ios-arm64"
        min_ver="${BEEPLAYER_IOS_MIN_VER:-16.0}"
        target_triple="arm64-apple-ios${min_ver}"
        min_flag="-miphoneos-version-min=${min_ver}"
        ;;
    iphonesimulator)
        sdk_name=iphonesimulator
        out_dir="$root/deps/ios-simulator-arm64"
        min_ver="${BEEPLAYER_IOS_MIN_VER:-16.0}"
        target_triple="arm64-apple-ios${min_ver}-simulator"
        min_flag="-mios-simulator-version-min=${min_ver}"
        ;;
    *)
        die "usage: $0 [iphoneos|iphonesimulator|--check-only]" ;;
esac

[[ $(uname -s) == Darwin ]] || die "run this script on macOS"
for tool in curl git go gzip meson ninja pkg-config python3 strip tar xcrun; do
    command -v "$tool" >/dev/null || die "missing $tool (see THIRD_PARTY_LICENSES.md)"
done
python3 -c 'import jinja2' 2>/dev/null || die "install Jinja2 for the Python interpreter used by Meson"

cd "$root"
mkdir -p deps
work=$(mktemp -d "$root/deps/.lgpl-ios.XXXXXXXX")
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
stage="$work/ios-arm64"
notices="$stage/MediaNotices"
cache=${BEEPLAYER_LGPL_CACHE:-"$work/archives"}
mkdir -p "$cache" "$prefix" "$notices"
jobs=${BEEPLAYER_LGPL_JOBS:-$(sysctl -n hw.logicalcpu)}

export LC_ALL=C
export SOURCE_DATE_EPOCH=1764547200
export SDKROOT
SDKROOT=$(xcrun --sdk "$sdk_name" --show-sdk-path)
cc=$(xcrun --sdk "$sdk_name" -f clang)
cxx=$(xcrun --sdk "$sdk_name" -f clang++)
ar=$(xcrun --sdk "$sdk_name" -f ar)
ranlib=$(xcrun --sdk "$sdk_name" -f ranlib)
strip_bin=$(xcrun --sdk "$sdk_name" -f strip)

unset CPATH C_INCLUDE_PATH CPLUS_INCLUDE_PATH LIBRARY_PATH DYLD_LIBRARY_PATH DYLD_FALLBACK_LIBRARY_PATH PKG_CONFIG_PATH PKG_CONFIG_SYSROOT_DIR
export PKG_CONFIG_LIBDIR="$prefix/lib/pkgconfig"

common_flags="-O2 -arch arm64 -isysroot $SDKROOT $min_flag -fPIC -ffile-prefix-map=$work=."
manifest="$notices/SOURCES.tsv"
printf 'Component\tSHA-256\tSource archive\n' > "$manifest"

while read -r name digest url; do
    echo "Preparing $name"
    archive="$cache/$name.tar"
    if [[ ! -f "$archive" ]]; then
        curl --fail --silent --show-error --location --proto '=https' --retry 4 "$url" -o "$work/$name.tar"
        printf '%s  %s\n' "$digest" "$work/$name.tar" | shasum -a 256 -c -
        cp "$work/$name.tar" "$archive"
    fi
    printf '%s  %s\n' "$digest" "$archive" | shasum -a 256 -c -
    mkdir "$work/$name"
    tar -xf "$archive" -C "$work/$name" --strip-components 1
    printf '%s\t%s\t%s\n' "$name" "$digest" "$url" >> "$manifest"
done < <(sources)

cat > "$work/ios-arm64.ini" <<EOF
[binaries]
c = ['$cc', '-arch', 'arm64', '-isysroot', '$SDKROOT', '$min_flag']
cpp = ['$cxx', '-arch', 'arm64', '-isysroot', '$SDKROOT', '$min_flag']
objc = ['$cc', '-arch', 'arm64', '-isysroot', '$SDKROOT', '$min_flag']
objcpp = ['$cxx', '-arch', 'arm64', '-isysroot', '$SDKROOT', '$min_flag']
ar = '$ar'
strip = '$strip_bin'
pkg-config = '$(command -v pkg-config)'

[host_machine]
system = 'darwin'
subsystem = 'ios'
cpu_family = 'aarch64'
cpu = 'aarch64'
endian = 'little'

[properties]
needs_exe_wrapper = true

[built-in options]
c_args = ['-O2', '-fPIC', '-ffile-prefix-map=$work=.']
cpp_args = ['-O2', '-fPIC', '-ffile-prefix-map=$work=.']
objc_args = ['-O2', '-fPIC', '-ffile-prefix-map=$work=.']
objcpp_args = ['-O2', '-fPIC', '-ffile-prefix-map=$work=.']
EOF

build_meson() {
    local name=$1
    shift
    meson setup "$work/build-$name" "$work/$name" \
        --cross-file="$work/ios-arm64.ini" \
        --prefix="$prefix" --libdir=lib --buildtype=release \
        --wrap-mode=nodownload -Ddefault_library=static -Dprefer_static=true \
        -Dauto_features=disabled "$@"
    meson compile -C "$work/build-$name" -j "$jobs"
    meson install -C "$work/build-$name" --no-rebuild
}

build_meson dav1d -Denable_tools=false -Denable_tests=false -Denable_examples=false
build_meson freetype -Dharfbuzz=disabled -Dzlib=system -Dtests=disabled
build_meson fribidi -Dbin=false -Ddocs=false -Dtests=false
build_meson harfbuzz -Dfreetype=enabled -Dtests=disabled -Dutilities=disabled
build_meson libass -Dcoretext=enabled -Dfontconfig=disabled -Dasm=enabled
rmdir "$work/libplacebo/3rdparty/"{fast_float,Vulkan-Headers}
mv "$work/fast_float" "$work/libplacebo/3rdparty/fast_float"
mv "$work/vulkan-headers" "$work/libplacebo/3rdparty/Vulkan-Headers"
build_meson libplacebo -Ddemos=false -Dopengl=enabled -Dgl-proc-addr=enabled -Dvulkan=disabled -Ddovi=disabled

(
    cd "$work/ffmpeg"
    ./configure --prefix="$prefix" --enable-cross-compile --target-os=darwin --arch=arm64 \
        --cc="$cc" --cxx="$cxx" --ar="$ar" --ranlib="$ranlib" --strip="$strip_bin" \
        --pkg-config=pkg-config --pkg-config-flags=--static \
        --disable-autodetect --disable-programs --disable-doc \
        --disable-debug --optflags=-Os --disable-devices \
        --disable-gpl --disable-version3 --disable-nonfree \
        --disable-librubberband --disable-libx264 --disable-libx265 --disable-libxvid --disable-libvidstab \
        --disable-shared --enable-static --enable-pic --enable-pthreads --enable-zlib --enable-network \
        --enable-videotoolbox --enable-audiotoolbox --enable-securetransport \
        --enable-libdav1d --enable-libass --enable-libfreetype --enable-libfribidi --enable-libharfbuzz \
        --extra-cflags="$common_flags -I$prefix/include" \
        --extra-ldflags="-arch arm64 -isysroot $SDKROOT $min_flag -L$prefix/lib" || {
        tail -70 ffbuild/config.log >&2
        exit 1
    }
    grep -qx '#define CONFIG_GPL 0' config.h || die "FFmpeg enabled GPL"
    grep -qx '#define CONFIG_VERSION3 0' config.h || die "FFmpeg enabled LGPLv3/GPLv3"
    grep -qx '#define CONFIG_NONFREE 0' config.h || die "FFmpeg enabled nonfree"
    for feature in VIDEOTOOLBOX AUDIOTOOLBOX SECURETRANSPORT; do
        grep -qx "#define CONFIG_${feature} 1" config.h || die "FFmpeg did not enable $feature"
    done
    make -j "$jobs"
    make install
)

build_meson mpv -Dgpl=false -Dlibmpv=true -Dcplayer=false -Drubberband=disabled \
    -Dlua=disabled -Djavascript=disabled -Dzimg=disabled -Djpeg=disabled \
    -Dgl=enabled -Dplain-gl=enabled -Dios-gl=enabled -Dvideotoolbox-gl=enabled \
    -Daudiounit=enabled -Davfoundation=enabled -Dcoreaudio=disabled \
    -Diconv=enabled -Dzlib=enabled -Dbuild-date=false

# Link into a single self-contained LGPL-2.1-or-later dynamic library ready to
# embed as BeePlayer.app/Frameworks/libmpv.framework/libmpv.
out_dylib="$stage/libmpv.dylib"
"$cxx" -dynamiclib \
    -target "$target_triple" \
    -isysroot "$SDKROOT" \
    -install_name "@rpath/libmpv.framework/libmpv" \
    -Wl,-dead_strip \
    -Wl,-force_load,"$prefix/lib/libmpv.a" \
    "$prefix/lib/libavfilter.a" \
    "$prefix/lib/libavformat.a" \
    "$prefix/lib/libavcodec.a" \
    "$prefix/lib/libavdevice.a" \
    "$prefix/lib/libswresample.a" \
    "$prefix/lib/libswscale.a" \
    "$prefix/lib/libavutil.a" \
    "$prefix/lib/libplacebo.a" \
    "$prefix/lib/libass.a" \
    "$prefix/lib/libharfbuzz.a" \
    "$prefix/lib/libfreetype.a" \
    "$prefix/lib/libfribidi.a" \
    "$prefix/lib/libdav1d.a" \
    -framework AVFoundation \
    -framework AudioToolbox \
    -framework CoreAudio \
    -framework CoreFoundation \
    -framework CoreGraphics \
    -framework CoreMedia \
    -framework CoreServices \
    -framework CoreText \
    -framework CoreVideo \
    -framework Foundation \
    -framework IOSurface \
    -framework OpenGLES \
    -framework QuartzCore \
    -framework Security \
    -framework UIKit \
    -framework VideoToolbox \
    -liconv -lz -lc++ \
    -o "$out_dylib"

# Collect upstream license texts, source pins, and build metadata.
for name in dav1d fribidi harfbuzz libass; do
    mkdir "$notices/$name"
    cp "$work/$name/COPYING" "$notices/$name/"
done
for name in ffmpeg freetype libplacebo mpv; do
    mkdir "$notices/$name"
done
cp "$work/ffmpeg/"{COPYING.LGPLv2.1,LICENSE.md} "$notices/ffmpeg/"
cp "$work/freetype/"{LICENSE.TXT,docs/FTL.TXT} "$notices/freetype/"
cp "$work/libplacebo/LICENSE" "$notices/libplacebo/"
cp "$work/libplacebo/3rdparty/fast_float/LICENSE-MIT" "$notices/libplacebo/fast_float-MIT.txt"
cp -R "$work/libplacebo/3rdparty/Vulkan-Headers/"{LICENSE.md,LICENSES} "$notices/libplacebo/"
cp "$work/mpv/"{Copyright,LICENSE.LGPL} "$notices/mpv/"
{
    xcodebuild -version 2>/dev/null || "$cc" --version
    xcrun --sdk "$sdk_name" --show-sdk-version
    meson --version
    pkg-config --version
    printf 'IOS_SDK=%s\nIOS_MIN_VER=%s\nSOURCE_DATE_EPOCH=%s\n' "$sdk_name" "$min_ver" "$SOURCE_DATE_EPOCH"
} > "$notices/BUILD_TOOLS.txt"
gzip -9nc "$work/ffmpeg/ffbuild/config.log" > "$notices/ffmpeg/config.log.gz"
cp "$work/build-mpv/meson-info/intro-buildoptions.json" "$notices/mpv/"

GOPROXY=${GOPROXY:-https://goproxy.cn,direct} CGO_ENABLED=0 \
    go run ./scripts/download_libs.go --verify-lgpl --os=ios --arch=arm64 --out "$work"

nm -gU "$out_dylib" | grep -E " _mpv_(create|initialize|render_context_create|command|get_property)$" >/dev/null \
    || die "missing expected libmpv exported symbols"

rm -rf "$out_dir"
mkdir -p "$out_dir"
cp "$out_dylib" "$out_dir/libmpv.dylib"
cp -R "$notices" "$out_dir/MediaNotices"
echo "Verified iOS LGPL-2.1 libmpv: $out_dir/libmpv.dylib"
