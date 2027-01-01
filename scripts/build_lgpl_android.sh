#!/usr/bin/env bash
# Android arm64 BeePlayer media runtime. Tested with NDK r28c (API 26).
# Host tools: CMake, Ninja, Meson, pkg-config, curl, make, tar, Python 3
# with jinja2 and glad2==2.0.8. BEEPLAYER_LGPL_CACHE may be pre-populated
# with <component>.tar files for offline builds. All inputs are verified.
set -euo pipefail
root=$(cd -- "$(dirname -- "$0")/.." && pwd -P)
die() { echo "Android media: $*" >&2; exit 1; }
sources() {
    cat <<'SOURCES'
fast_float 95c7730f3db8bfb8568e26387bed5df5284158c408d2c6411ed8ad4f5a6dc9ae https://codeload.github.com/fastfloat/fast_float/tar.gz/1bf70101536d37fa9954cc4f03fd0903d045a9f3
ffmpeg 679aa13a19415d5ddab91e580084e3ab20c963c8240001e5cbb955a97bdd81b1 https://codeload.github.com/FFmpeg/FFmpeg/tar.gz/refs/tags/n8.0.1
freetype 32427e8c471ac095853212a37aef816c60b42052d4d9e48230bab3bdf2936ccc https://download.savannah.gnu.org/releases/freetype/freetype-2.14.1.tar.xz
fribidi 5a1d187a33daa58fcee2ad77f0eb9d136dd6fa4096239199ba31e850d397e8a8 https://codeload.github.com/fribidi/fribidi/tar.gz/refs/tags/v1.0.16
harfbuzz ecb603aa426a8b24665718667bda64a84c1504db7454ee4cadbd362eea64e545 https://github.com/harfbuzz/harfbuzz/releases/download/12.2.0/harfbuzz-12.2.0.tar.xz
libass 78f1179b838d025e9c26e8fef33f8092f65611444ffa1bfc0cfac6a33511a05a https://github.com/libass/libass/releases/download/0.17.4/libass-0.17.4.tar.xz
libplacebo 716954501d9b76e6906fddda66febc5886493d0673dd265ec1e6e52f4e5cd7c6 https://codeload.github.com/haasn/libplacebo/tar.gz/refs/tags/v7.351.0
mpv ee21092a5ee427353392360929dc64645c54479aefdb5babc5cfbb5fad626209 https://codeload.github.com/mpv-player/mpv/tar.gz/refs/tags/v0.41.0
vulkan-headers 400dc4bc49438f24ab9e90e6e587d9b1621a236f05eba80f6c048d7a1a96d353 https://codeload.github.com/KhronosGroup/Vulkan-Headers/tar.gz/cacef3039d277c448c89336290ec3937270b0996
mbedtls 4a11f1777bb95bf4ad96721cac945a26e04bf19f57d905f241fe77ebeddf46d8 https://github.com/Mbed-TLS/mbedtls/releases/download/mbedtls-3.6.5/mbedtls-3.6.5.tar.bz2
SOURCES
}

# Require every PT_LOAD to align to at least 16 KiB, and reject missing
# program headers. Both LLVM and GNU readelf put Align in the last column.
check_loads() {
    local kind rest alignment n=0
    while read -r kind rest; do
        [[ $kind == LOAD ]] || continue
        alignment=${rest##* }
        [[ $alignment =~ ^0x[[:xdigit:]]+$ ]] && (( alignment >= 16384 && (alignment & (alignment-1)) == 0 )) || return 1
        n=$((n+1))
    done
    (( n > 0 ))
}

[[ $# -le 1 ]] || die "usage: $0 [--check-only]"
case ${1:-} in
    --check-only)
        bash -n "$0"
        sources | awk 'NF!=3 || length($2)!=64 || $2 !~ /^[a-f0-9]+$/ || $3 !~ /^https:\/\// || seen[$1]++ {exit 1} END {if(NR!=10)exit 1}'
        printf '  LOAD dummy 0x4000\n  LOAD dummy 0x10000\n' | check_loads
        if printf ' LOAD dummy 0x4000\n LOAD dummy 0x1000\n' | check_loads; then die "alignment self-test failed"; fi
        echo "Android media script, source pins and alignment checks OK (no build)"
        exit 0 ;;
    '') ;;
    *) die "usage: $0 [--check-only]" ;;
esac

export LC_ALL=C SOURCE_DATE_EPOCH=1764547200 TZ=UTC
unset CPATH C_INCLUDE_PATH CPLUS_INCLUDE_PATH LIBRARY_PATH PKG_CONFIG_PATH PKG_CONFIG_SYSROOT_DIR SDKROOT MACOSX_DEPLOYMENT_TARGET
for tool in cmake ninja meson pkg-config curl make tar python3; do
    command -v "$tool" >/dev/null || die "missing $tool"
done
python3 -c 'import jinja2, glad; assert glad.__version__=="2.0.8"' || die "install jinja2 and glad2==2.0.8"
ndk=${ANDROID_NDK_HOME:-${ANDROID_NDK_ROOT:-}}
sdk=${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}
if [[ -z $ndk && -n $sdk && -d $sdk/ndk ]]; then
    ndk=$(find "$sdk/ndk" -mindepth 1 -maxdepth 1 -type d | sort -V | tail -1)
fi
[[ -n $ndk && -d $ndk ]] || die "set ANDROID_NDK_HOME to NDK r27 or newer"
ndk=$(cd "$ndk" && pwd -P)
revision=$(awk '/Pkg.Revision/ {print $3}' "$ndk/source.properties")
[[ ${revision%%.*} -ge 27 ]] || die "NDK r27+ required"
case $(uname -s) in
    Darwin) host=darwin-x86_64 ;;
    Linux) host=linux-x86_64 ;;
    *) die "use a Linux or macOS host" ;;
esac
bin="$ndk/toolchains/llvm/prebuilt/$host/bin"
api=${BEEPLAYER_ANDROID_API:-26}
jobs=${BEEPLAYER_LGPL_JOBS:-$(getconf _NPROCESSORS_ONLN)}
[[ $api =~ ^[0-9]+$ && $api -ge 26 && $jobs =~ ^[1-9][0-9]*$ ]] || die "invalid API level or job count"
cc="$bin/aarch64-linux-android$api-clang"
cxx="$cc++"
readelf="$bin/llvm-readelf"
[[ -x $readelf ]] || readelf=$(command -v readelf) || die "missing readelf"
for tool in "$cc" "$cxx" "$bin/llvm-"{ar,nm,ranlib,strip}; do [[ -x $tool ]] || die "missing $tool"; done
if command -v sha256sum >/dev/null; then hash=(sha256sum); else hash=(shasum -a 256); fi
cache=${BEEPLAYER_LGPL_CACHE:-"$root/build/android-media-archives"}
mkdir -p "$root/deps" "$cache"
work=$(mktemp -d "$root/deps/.lgpl-build.XXXXXXXX")
cleanup() {
    if [[ ${BEEPLAYER_LGPL_KEEP_WORK:-0} == 1 ]]; then echo "Retained $work"; else rm -rf -- "$work"; fi
}
trap cleanup EXIT
prefix="$work/prefix"
stage="$work/android-arm64"
notices="$stage/MediaNotices"
mkdir -p "$notices" "$prefix"
printf 'Component\tSHA-256\tSource archive\n' >"$notices/SOURCES.tsv"
while read -r name digest url; do
    archive="$cache/$name.tar"
    if [[ ! -f $archive ]]; then
        curl -fsSL --retry 4 --proto '=https' "$url" -o "$work/$name.tar"
        printf '%s  %s\n' "$digest" "$work/$name.tar" | "${hash[@]}" -c -
        cp "$work/$name.tar" "$archive"
    fi
    printf '%s  %s\n' "$digest" "$archive" | "${hash[@]}" -c -
    mkdir "$work/$name" "$notices/$name"
    tar -xf "$archive" -C "$work/$name" --strip-components 1
    printf '%s\t%s\t%s\n' "$name" "$digest" "$url" >> "$notices/SOURCES.tsv"
done < <(sources)

# Only the final shared object is dynamically linked. Keep host pkg-config,
# host compilers for build tools, and target compiler flags separate.
export PKG_CONFIG_LIBDIR="$prefix/lib/pkgconfig"
map="-ffile-prefix-map=$work=."
page="-Wl,-z,max-page-size=16384"
cat > "$work/arm64.ini" <<EOF
[binaries]
c = '$cc'
cpp = '$cxx'
ar = '$bin/llvm-ar'
strip = '$bin/llvm-strip'
pkg-config = 'pkg-config'
[host_machine]
system = 'android'
cpu_family = 'aarch64'
cpu = 'armv8-a'
endian = 'little'
[properties]
needs_exe_wrapper = true
[built-in options]
c_args = ['-fPIC', '$map']
cpp_args = ['-fPIC', '$map']
c_link_args = ['$page']
cpp_link_args = ['$page', '-static-libstdc++']
EOF
# The generated C strings include the temporary install prefix and the
# compiler path. Prefix maps alone do not sanitize these literal strings.
normalize_config() {
    python3 - "$1" "$work" "$bin" <<'PY_CONFIG'
from pathlib import Path
import sys
header, work, tools = sys.argv[1:]
path = Path(header)
path.write_text(path.read_text().replace(work, "/beeplayer").replace(tools, "/ndk/bin"))
PY_CONFIG
}

build_meson() {
    local name=$1
    shift
    meson setup "$work/build-$name" "$work/$name" --cross-file="$work/arm64.ini" \
        --prefix="$prefix" --libdir=lib --buildtype=release --wrap-mode=nodownload \
        -Ddefault_library=static -Dprefer_static=true -Dauto_features=disabled "$@"
    if [[ $name == mpv ]]; then normalize_config "$work/build-mpv/config.h"; fi
    meson compile -C "$work/build-$name" -j "$jobs"
    meson install -C "$work/build-$name" --no-rebuild
}
build_meson freetype -Dharfbuzz=disabled -Dzlib=system -Dtests=disabled
build_meson fribidi -Dbin=false -Ddocs=false -Dtests=false
build_meson harfbuzz -Dfreetype=enabled -Dtests=disabled -Dutilities=disabled
build_meson libass -Drequire-system-font-provider=false -Dasm=enabled
rmdir "$work/libplacebo/3rdparty/"{fast_float,Vulkan-Headers}
mv "$work/fast_float" "$work/libplacebo/3rdparty/fast_float"
mv "$work/vulkan-headers" "$work/libplacebo/3rdparty/Vulkan-Headers"
build_meson libplacebo -Ddemos=false -Dopengl=enabled -Dgl-proc-addr=enabled -Dvulkan=disabled

cmake -S "$work/mbedtls" -B "$work/build-mbedtls" -G Ninja \
    -DCMAKE_TOOLCHAIN_FILE="$ndk/build/cmake/android.toolchain.cmake" \
    -DANDROID_ABI=arm64-v8a -DANDROID_PLATFORM="android-$api" -DCMAKE_BUILD_TYPE=Release \
    -DCMAKE_INSTALL_PREFIX="$prefix" -DCMAKE_C_FLAGS="$map -fPIC" -DCMAKE_SHARED_LINKER_FLAGS="$page" \
    -DENABLE_TESTING=OFF -DENABLE_PROGRAMS=OFF -DUSE_SHARED_MBEDTLS_LIBRARY=OFF
cmake --build "$work/build-mbedtls" --parallel "$jobs"
cmake --install "$work/build-mbedtls"

(
    cd "$work/ffmpeg"
    ./configure --prefix="$prefix" --enable-cross-compile --target-os=android --arch=aarch64 \
        --cc="$cc" --cxx="$cxx" --ar="$bin/llvm-ar" --ranlib="$bin/llvm-ranlib" \
        --strip="$bin/llvm-strip" --nm="$bin/llvm-nm" --pkg-config=pkg-config --pkg-config-flags=--static \
        --extra-cflags="-I$prefix/include -fPIC $map" --extra-ldflags="-L$prefix/lib $page" \
        --disable-gpl --disable-nonfree --enable-version3 --disable-autodetect --disable-programs --disable-doc \
        --disable-shared --enable-static --enable-pic --enable-pthreads --enable-zlib \
        --enable-jni --enable-mediacodec --enable-network --enable-mbedtls --enable-libass
    grep -qx '#define CONFIG_GPL 0' config.h && grep -qx '#define CONFIG_NONFREE 0' config.h || die "unexpected FFmpeg license configuration"
    normalize_config config.h
    make -j"$jobs"
    make install
)
build_meson mpv -Dgpl=false -Dlibmpv=true -Dcplayer=false -Dlua=disabled \
    -Dgl=enabled -Degl-android=enabled -Dandroid-media-ndk=enabled -Daudiotrack=enabled \
    -Dopensles=enabled -Dzlib=enabled

# Compile these assertions with the target compiler. They protect the LP64
# prefixes used by internal/ffmpeg even if a future dependency changes layout.
"$cc" -I"$prefix/include" -x c -fsyntax-only - <<'C_ABI'
#include <stddef.h>
#include <libavformat/avformat.h>
#include <libavcodec/avcodec.h>
#include <libswscale/swscale.h>
#define CHECK(type, field, offset) _Static_assert(offsetof(type, field)==offset, #type "." #field)
CHECK(AVFormatContext, iformat, 8);
CHECK(AVFormatContext, nb_streams, 44);
CHECK(AVFormatContext, streams, 48);
CHECK(AVFormatContext, start_time, 96);
CHECK(AVFormatContext, metadata, 192);
CHECK(AVFormatContext, interrupt_callback, 216);
CHECK(AVStream, codecpar, 16);
CHECK(AVStream, time_base, 32);
CHECK(AVStream, disposition, 64);
CHECK(AVStream, metadata, 80);
CHECK(AVStream, avg_frame_rate, 88);
CHECK(AVStream, attached_pic, 96);
CHECK(AVCodecParameters, extradata, 16);
CHECK(AVCodecParameters, coded_side_data, 32);
CHECK(AVCodecParameters, width, 72);
CHECK(AVCodecParameters, color_trc, 108);
CHECK(AVPacket, data, 24);
CHECK(AVPacket, stream_index, 36);
CHECK(AVPacket, duration, 64);
CHECK(AVFrame, linesize, 64);
CHECK(AVFrame, width, 104);
CHECK(AVFrame, format, 116);
CHECK(AVFrame, pts, 136);
CHECK(AVSubtitle, rects, 16);
CHECK(AVSubtitleRect, ass, 88);
_Static_assert(sizeof(AVSubtitle) == 32 && sizeof(AVPacketSideData) == 24, "subtitle/side data ABI");
_Static_assert(AV_PIX_FMT_RGBA == 26 && AV_PKT_DATA_DOVI_CONF == 29, "FFmpeg enums");
C_ABI

# Force the public libav API into libmpv even for entry points mpv alone
# would not use. Hide bundled dependencies and link the C++ runtime statically.
echo '{ global: mpv_*; av*; sws_*; swscale_*; local: *; };' > "$work/exports.map"
so="$stage/libmpv.so"
"$cxx" -shared -static-libstdc++ "$page" -Wl,-soname,libmpv.so,-Bsymbolic,-z,defs \
    -Wl,--version-script,"$work/exports.map" -L"$prefix/lib" \
    -Wl,--whole-archive -lmpv -lavformat -lavcodec -lavutil -lswscale -Wl,--no-whole-archive \
    -Wl,--start-group -lavfilter -lswresample -lass -lharfbuzz -lfreetype -lfribidi \
    -lplacebo -lmbedtls -lmbedx509 -lmbedcrypto -Wl,--end-group \
    -landroid -llog -lmediandk -lEGL -lGLESv2 -lOpenSLES -lz -ldl -lm -o "$so"
"$bin/llvm-strip" --strip-unneeded "$so"
"$readelf" -h "$so" | grep 'Machine:.*AArch64' >/dev/null || die "wrong ABI"
"$readelf" -lW "$so" | check_loads || die "missing or misaligned 16 KiB PT_LOAD"
"$bin/llvm-nm" --dynamic --defined-only "$so" > "$work/symbols"
for symbol in mpv_create av_jni_set_java_vm avformat_open_input avcodec_send_packet \
              avformat_version avcodec_version avutil_version swscale_version sws_scale \
              av_dict_set av_dict_free av_dict_iterate av_frame_alloc av_frame_free av_strerror \
              avcodec_get_name av_packet_alloc av_packet_free av_packet_unref avcodec_find_decoder \
              avcodec_alloc_context3 avcodec_free_context avcodec_parameters_to_context avcodec_open2 \
              avcodec_receive_frame avcodec_decode_subtitle2 avsubtitle_free avformat_alloc_context \
              avformat_find_stream_info avformat_close_input av_read_frame av_seek_frame \
              sws_getContext sws_freeContext; do
    grep -q " $symbol$" "$work/symbols" || die "missing export $symbol"
done
cp "$work/ffmpeg/"{COPYING.LGPLv2.1,COPYING.LGPLv3,COPYING.GPLv3,LICENSE.md} "$notices/ffmpeg/"
cp "$work/mpv/"{Copyright,LICENSE.LGPL} "$notices/mpv/"
cp "$work/freetype/"{LICENSE.TXT,docs/FTL.TXT} "$notices/freetype/"
for name in fribidi harfbuzz libass; do cp "$work/$name/COPYING" "$notices/$name/"; done
cp "$work/mbedtls/LICENSE" "$notices/mbedtls/"
cp "$work/libplacebo/LICENSE" "$notices/libplacebo/"
cp "$work/libplacebo/3rdparty/fast_float/LICENSE-MIT" "$notices/fast_float/"
cp -R "$work/libplacebo/3rdparty/Vulkan-Headers/"{LICENSE.md,LICENSES} "$notices/vulkan-headers/"
cp "$ndk/NOTICE" "$notices/Android-NDK-NOTICE.txt"
cp "$0" "$notices/build_lgpl_android.sh"
printf 'NDK=%s\nAPI=%s\nSOURCE_DATE_EPOCH=%s\n' "$revision" "$api" "$SOURCE_DATE_EPOCH" > "$notices/BUILD.txt"

out="$root/deps/android-arm64"
mkdir -p "$out/jniLibs/arm64-v8a"
cp "$so" "$out/libmpv.so"
cp "$so" "$out/jniLibs/arm64-v8a/libmpv.so"
mkdir -p "$out/MediaNotices"
cp -R "$notices/." "$out/MediaNotices/"
echo "Verified Android arm64-v8a libmpv (16 KiB): $out/libmpv.so"
