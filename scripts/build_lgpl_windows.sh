#!/usr/bin/env bash
# Build verified LGPL-2.1-or-later Windows media libraries (libmpv-2.dll + FFmpeg)
# for amd64 (CLANG64) or arm64 (CLANGARM64) from pinned upstream source archives.
set -euo pipefail

die() { echo "Windows media: $*" >&2; exit 1; }

sources() {
    cat <<'SOURCES'
zlib 17e88863f3600672ab49182f217281b6fc4d3c762bde361935e436a95214d05c https://codeload.github.com/madler/zlib/tar.gz/refs/tags/v1.3.1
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

[[ $# -le 1 ]] || die "usage: $0 [--check-only]"
case ${1:-} in
    --check-only)
        bash -n "$0"
        sources | awk 'NF!=3 || length($2)!=64 || $2 !~ /^[a-f0-9]+$/ || $3 !~ /^https:\/\// || seen[$1]++ {exit 1} END {if(NR!=11)exit 1}'
        echo "Windows media script and source pins OK (no build)"
        exit 0 ;;
    '') ;;
    *) die "usage: $0 [--check-only]" ;;
esac

case $(uname -s) in
    MINGW*|MSYS*) ;;
    *) die "run this script inside MSYS2 CLANG64 or CLANGARM64 on Windows" ;;
esac

default_arch="amd64"
if [[ "${MSYSTEM:-}" == "CLANGARM64" ]]; then
    default_arch="arm64"
fi
case "${BEEPLAYER_LGPL_ARCH:-$default_arch}" in
    amd64|x86_64|x64)
        goarch="amd64"
        ffmpeg_arch="x86_64"
        libass_asm="enabled"
        mingw_prefix="${MINGW_PREFIX:-/clang64}"
        required_tools=(clang clang++ cmake curl go gzip llvm-objdump make meson nasm ninja pkg-config python3 sha256sum tar)
        ;;
    arm64|aarch64)
        goarch="arm64"
        ffmpeg_arch="aarch64"
        libass_asm="disabled"
        mingw_prefix="${MINGW_PREFIX:-/clangarm64}"
        required_tools=(clang clang++ cmake curl go gzip llvm-objdump make meson ninja pkg-config python3 sha256sum tar)
        ;;
    *)
        die "BEEPLAYER_LGPL_ARCH must be amd64 or arm64"
        ;;
esac

for tool in "${required_tools[@]}"; do
    command -v "$tool" >/dev/null || die "missing $tool"
done
python3 -c 'import jinja2' 2>/dev/null || die "install python-jinja for Meson"

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
cd "$root"
target="windows-$goarch"
if [[ -e "deps/$target" || -L "deps/$target" ]]; then
    die "move the existing deps/$target directory before rebuilding"
fi
mkdir -p deps
work=$(mktemp -d "$root/deps/.lgpl-win-build.XXXXXXXX")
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
stage="$work/$target"
notices="$stage/MediaNotices"
cache=${BEEPLAYER_LGPL_CACHE:-"$work/archives"}
if command -v cygpath >/dev/null; then
    cache=$(cygpath -u "$cache")
fi
mkdir -p "$cache" "$prefix/lib/pkgconfig" "$notices"
jobs=${BEEPLAYER_LGPL_JOBS:-$(nproc 2>/dev/null || echo 4)}

export LC_ALL=C
export SOURCE_DATE_EPOCH=1764547200
export CC=clang
export CXX=clang++
unset CPATH C_INCLUDE_PATH CPLUS_INCLUDE_PATH LIBRARY_PATH PKG_CONFIG_PATH PKG_CONFIG_SYSROOT_DIR
export PKG_CONFIG_LIBDIR="$prefix/lib/pkgconfig"
export CFLAGS="-O2 -ffile-prefix-map=$work=."
export CXXFLAGS="$CFLAGS"
export LDFLAGS="-L$prefix/lib"

manifest="$notices/SOURCES.tsv"
printf 'Component\tSHA-256\tSource archive\n' > "$manifest"
while read -r name digest url; do
    echo "Preparing $name ($target)"
    archive="$cache/$name.tar"
    if [[ ! -f "$archive" ]]; then
        curl --proto '=https' --proto-redir '=https' --fail --silent --show-error --location --retry 4 "$url" -o "$work/$name.tar"
        printf '%s  %s\n' "$digest" "$work/$name.tar" | sha256sum -c -
        cp "$work/$name.tar" "$archive"
    fi
    printf '%s  %s\n' "$digest" "$archive" | sha256sum -c -
    mkdir "$work/$name"
    tar -xf "$archive" -C "$work/$name" --strip-components 1
    printf '%s\t%s\t%s\n' "$name" "$digest" "$url" >> "$manifest"
done < <(sources)

build_meson() {
    local name=$1
    shift
    meson setup "$work/build-$name" "$work/$name" --prefix="$prefix" --libdir=lib \
        --buildtype=release --wrap-mode=nodownload -Ddefault_library=shared -Dauto_features=disabled "$@"
    meson compile -C "$work/build-$name" -j "$jobs"
    meson install -C "$work/build-$name" --no-rebuild
}

# Build zlib as a static library so all LGPL DLLs embed permissive zlib without extra DLL naming variance.
cmake -S "$work/zlib" -B "$work/build-zlib" -G Ninja \
    -DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX="$prefix" \
    -DCMAKE_C_COMPILER=clang -DZLIB_BUILD_EXAMPLES=OFF -DBUILD_SHARED_LIBS=OFF
cmake --build "$work/build-zlib" --parallel "$jobs"
cmake --install "$work/build-zlib"
if [[ -f "$prefix/lib/libzlibstatic.a" && ! -f "$prefix/lib/libz.a" ]]; then
    cp "$prefix/lib/libzlibstatic.a" "$prefix/lib/libz.a"
fi
cat > "$prefix/lib/pkgconfig/zlib.pc" <<EOF
prefix=$prefix
exec_prefix=\${prefix}
libdir=\${prefix}/lib
includedir=\${prefix}/include

Name: zlib
Description: zlib compression library
Version: 1.3.1
Libs: -L\${libdir} -lz
Cflags: -I\${includedir}
EOF

build_meson dav1d -Denable_tools=false -Denable_tests=false -Denable_examples=false
build_meson freetype -Dharfbuzz=disabled -Dzlib=enabled -Dtests=disabled
build_meson fribidi -Dbin=false -Ddocs=false -Dtests=false
build_meson harfbuzz -Dfreetype=enabled -Ddirectwrite=enabled -Dtests=disabled -Dutilities=disabled
build_meson libass -Ddirectwrite=enabled -Dfontconfig=disabled -Dasm="$libass_asm"

rmdir "$work/libplacebo/3rdparty/"{fast_float,Vulkan-Headers}
mv "$work/fast_float" "$work/libplacebo/3rdparty/fast_float"
mv "$work/vulkan-headers" "$work/libplacebo/3rdparty/Vulkan-Headers"
python3 - "$work/libplacebo/src/vulkan/utils_gen.py" <<'PY_PL'
from pathlib import Path
import sys
p = Path(sys.argv[1])
if p.is_file():
    s = p.read_text(encoding="utf-8")
    p.write_text(s.replace("VkXML(ET.parse(xmlfile))", "VkXML(ET.parse(xmlfile).getroot())"), encoding="utf-8")
PY_PL
build_meson libplacebo -Ddemos=false -Dopengl=disabled -Dvulkan=disabled -Dd3d11=disabled -Ddovi=disabled

(
    cd "$work/ffmpeg"
    ./configure --prefix="$prefix" --arch="$ffmpeg_arch" --target-os=mingw64 --cc=clang --cxx=clang++ \
        --disable-autodetect --disable-programs --disable-doc \
        --disable-debug --optflags=-O2 --disable-devices --enable-indev=lavfi \
        --disable-encoders --enable-encoder=png,mjpeg,aac,pcm_s16le,pcm_f32le,rawvideo,srt,ass,webvtt,subrip,wrapped_avframe \
        --disable-muxers --enable-muxer=mp4,matroska,webm,mov,image2,image2pipe,mpjpeg,null,webvtt,srt,ass,ogg,wav,matroska_audio,mpegts \
        --disable-gpl --disable-version3 --disable-nonfree \
        --disable-librubberband --disable-libx264 --disable-libx265 --disable-libxvid --disable-libvidstab \
        --enable-shared --disable-static --enable-d3d11va --enable-dxva2 --enable-schannel \
        --enable-libdav1d --enable-libass --enable-libfreetype --enable-libfribidi --enable-libharfbuzz \
        --enable-zlib --enable-w32threads \
        --extra-cflags="-O2 -I$prefix/include" --extra-ldflags="-L$prefix/lib" || {
        tail -70 ffbuild/config.log >&2
        exit 1
    }
    for feature in D3D11VA DXVA2 SCHANNEL; do
        if ! grep -qx "#define CONFIG_${feature} 1" config.h; then
            die "FFmpeg did not enable $feature"
        fi
    done
    make -j "$jobs"
    make install
)

build_meson mpv -Dgpl=false -Dlibmpv=true -Dcplayer=false -Drubberband=disabled \
    -Dgl=enabled -Dgl-win32=enabled -Dgl-dxinterop=enabled -Dgl-dxinterop-d3d9=enabled \
    -Dd3d11=disabled -Ddirect3d=disabled -Dd3d-hwaccel=enabled -Dd3d9-hwaccel=enabled \
    -Dwasapi=enabled -Dwin32-threads=enabled -Dzlib=enabled -Dlibavdevice=enabled \
    -Diconv=disabled -Dbuild-date=false

# Stage every built shared library and pull any non-system Clang/UCRT runtime DLLs (e.g. libc++.dll, libunwind.dll).
cp "$prefix/bin/"*.dll "$stage/"
python3 - "$stage" "$mingw_prefix/bin" <<'PY_DEPS'
import pathlib
import re
import shutil
import subprocess
import sys

stage = pathlib.Path(sys.argv[1])
mingw_bin = pathlib.Path(sys.argv[2])
pattern = re.compile(r"DLL Name:\s*(\S+)", re.IGNORECASE)

seen = set()
queue = list(stage.glob("*.dll"))
while queue:
    dll = queue.pop(0)
    key = dll.name.lower()
    if key in seen:
        continue
    seen.add(key)
    out = subprocess.check_output(["llvm-objdump", "-p", str(dll)], text=True, errors="ignore")
    for dep in pattern.findall(out):
        dep_low = dep.lower()
        if any(p.name.lower() == dep_low for p in stage.glob("*.dll")):
            continue
        candidate = mingw_bin / dep
        if candidate.is_file():
            dst = stage / candidate.name
            shutil.copy2(candidate, dst)
            queue.append(dst)
PY_DEPS

# Retain license notices and build metadata for LGPL compliance.
for name in dav1d fribidi harfbuzz libass; do
    mkdir -p "$notices/$name"
    cp "$work/$name/COPYING" "$notices/$name/"
done
mkdir -p "$notices/zlib" "$notices/ffmpeg" "$notices/freetype" "$notices/libplacebo" "$notices/mpv"
cp "$work/zlib/LICENSE" "$notices/zlib/"
cp "$work/ffmpeg/"{COPYING.LGPLv2.1,LICENSE.md} "$notices/ffmpeg/"
cp "$work/freetype/"{LICENSE.TXT,docs/FTL.TXT} "$notices/freetype/"
cp "$work/libplacebo/LICENSE" "$notices/libplacebo/"
cp "$work/libplacebo/3rdparty/fast_float/LICENSE-MIT" "$notices/libplacebo/fast_float-MIT.txt"
cp -R "$work/libplacebo/3rdparty/Vulkan-Headers/"{LICENSE.md,LICENSES} "$notices/libplacebo/"
cp "$work/mpv/"{Copyright,LICENSE.LGPL} "$notices/mpv/"
if [[ -d "$mingw_prefix/share/licenses/libc++" ]]; then
    mkdir -p "$notices/llvm-runtime"
    cp -R "$mingw_prefix/share/licenses/libc++/"* "$notices/llvm-runtime/"
fi
{
    clang --version | sed -n '1p'
    meson --version
    cmake --version | sed -n '1p'
    pkg-config --version
    printf 'SOURCE_DATE_EPOCH=%s\nTARGET=%s\n' "$SOURCE_DATE_EPOCH" "$target"
} > "$notices/BUILD_TOOLS.txt"
gzip -9nc "$work/ffmpeg/ffbuild/config.log" > "$notices/ffmpeg/config.log.gz"
cp "$work/build-mpv/meson-info/intro-buildoptions.json" "$notices/mpv/"

GOPROXY=${GOPROXY:-https://goproxy.cn,direct} CGO_ENABLED=0 \
    go run ./scripts/download_libs.go --verify-lgpl --os=windows --arch="$goarch" --out="$work"

mv "$stage" "$root/deps/$target"
echo "Built verified Windows LGPL DLLs in deps/$target"
