#!/usr/bin/env bash
# Build macOS media libraries from pinned upstream source archives.
set -euo pipefail

vulkan=${BEEPLAYER_LGPL_VULKAN:-0}
case $vulkan in
    0|1) ;;
    *)
        echo "BEEPLAYER_LGPL_VULKAN must be 0 or 1." >&2
        exit 1
        ;;
esac

host_arch=$(uname -m)
if [[ $(uname -s) != Darwin ]]; then
    echo "Run this script on macOS." >&2
    exit 1
fi
case ${BEEPLAYER_LGPL_ARCH:-$host_arch} in
    arm64) goarch=arm64; macarch=arm64; meson_cpu=aarch64 ;;
    amd64|x86_64) goarch=amd64; macarch=x86_64; meson_cpu=x86_64 ;;
    *) echo "BEEPLAYER_LGPL_ARCH must be arm64 or amd64." >&2; exit 1 ;;
esac
if ! arch -"$macarch" /usr/bin/true; then
    echo "This Mac cannot run $macarch build probes." >&2
    exit 1
fi
if [[ $macarch == x86_64 ]] && ! command -v nasm >/dev/null; then
    echo "Missing nasm, required for Intel media libraries." >&2
    exit 1
fi
for tool in autoreconf cmake curl git go gzip meson ninja patch pkg-config python3 strip xcrun; do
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
target=darwin-$goarch
if [[ -e deps/$target || -L deps/$target ]]; then
    echo "Move the existing deps/$target directory before rebuilding." >&2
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
stage="$work/$target"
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
export CFLAGS="-O2 -arch $macarch -ffile-prefix-map=$work=."
export CXXFLAGS="$CFLAGS"
export OBJCFLAGS="$CFLAGS"
export CPPFLAGS=
export LDFLAGS="-arch $macarch -Wl,-headerpad_max_install_names"

meson_target=()
if [[ $macarch != "$host_arch" ]]; then
    cat > "$work/meson-target.ini" <<EOF
[binaries]
c = ['$CC', '-arch', '$macarch']
cpp = ['$CXX', '-arch', '$macarch']
objc = ['$CC', '-arch', '$macarch']
objcpp = ['$CXX', '-arch', '$macarch']
pkg-config = '$(command -v pkg-config)'
ar = '$(xcrun --find ar)'
strip = '$(xcrun --find strip)'

[host_machine]
system = 'darwin'
cpu_family = '$meson_cpu'
cpu = '$meson_cpu'
endian = 'little'

[properties]
needs_exe_wrapper = false
EOF
    meson_target=(--cross-file "$work/meson-target.ini")
fi

manifest="$notices/SOURCES.tsv"
printf 'Component\tSHA-256\tSource archive\n' > "$manifest"
fetch_archives() {
    local name digest url archive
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
    done
}
fetch_archives <<'SOURCES'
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

if [[ $vulkan == 1 ]]; then
    fetch_archives <<'VULKAN_SOURCES'
vulkan-loader 941eff558fc74f248745fb7df367640cf89a8457f216dae498a74ae14b6ba6f7 https://codeload.github.com/KhronosGroup/Vulkan-Loader/tar.gz/refs/tags/vulkan-sdk-1.4.363.0
loader-headers 4a078be12bef21cfebc09d878b77a63cff9d68f899254a0b00d0e37ef73e7f7e https://codeload.github.com/KhronosGroup/Vulkan-Headers/tar.gz/refs/tags/vulkan-sdk-1.4.363.0
moltenvk 9985f141902a17de818e264d17c1ce334b748e499ee02fcb4703e4dc0038f89c https://codeload.github.com/KhronosGroup/MoltenVK/tar.gz/refs/tags/v1.4.1
spirv-cross 1bed78fb2c43c877058c21bf1d9bfa2332df935960c6901bb141f4ef34cd9f03 https://codeload.github.com/KhronosGroup/SPIRV-Cross/tar.gz/adec7acbf41a988713cdb85f93f26c8ca5ea863e
shaderc f06ce5bcca94e5df7f34e115743597d0ad2e13c5fe9213c67dc8c76031241947 https://codeload.github.com/google/shaderc/tar.gz/refs/tags/v2026.4
glslang 907174a24713c6202c146f164bf81783f1fbc79c8cb821a30f18f159eb980312 https://codeload.github.com/KhronosGroup/glslang/tar.gz/e1b562a8bed273a02f30b59b66a5d499793cede5
spirv-headers 392f4801409aad9c4f1b77745f179952fd6264e4c8bd0fc1bc45dfa6807bf6d0 https://codeload.github.com/KhronosGroup/SPIRV-Headers/tar.gz/04fd3caa1e8267e4d95c806cad901181728e1006
spirv-tools 82c62146083fd558735a3171cf97cfc47903ca7d368482e87f94bd44883c0f00 https://codeload.github.com/KhronosGroup/SPIRV-Tools/tar.gz/ef96ed763b43b59b33b31b362f09a02b729fa1c9
VULKAN_SOURCES
fi

# Apply the audited patches in lexical order to the pinned source. Keep their
# exact contents and hashes with the source notices so a bundle is rebuildable.
patchdir="$root/build/mpv/patches"
if [[ ! -f "$patchdir/0002-coreaudio-hotplug-cleanup.patch" ]]; then
    echo "Missing required mpv CoreAudio hotplug patch in $patchdir" >&2
    exit 1
fi
for patchfile in "$patchdir"/*.patch; do
    patchname=${patchfile##*/}
    if [[ $vulkan == 0 && $patchname == *-macvk-*.patch ]]; then
        continue
    fi
    echo "Applying $patchname"
    (cd "$work/mpv" && patch --batch --forward -p1 < "$patchfile")
    mkdir -p "$notices/mpv-patches"
    cp "$patchfile" "$notices/mpv-patches/"
    printf 'mpv-patch:%s\t%s\t%s\n' "$patchname" \
        "$(shasum -a 256 "$patchfile" | cut -d ' ' -f1)" \
        "build/mpv/patches/$patchname" >> "$manifest"
done

build_meson() {
    local name=$1
    shift
    meson setup "$work/build-$name" "$work/$name" --prefix="$prefix" --libdir=lib \
        --buildtype=release --wrap-mode=nodownload -Ddefault_library=shared -Dauto_features=disabled ${meson_target[@]+"${meson_target[@]}"} "$@"
    meson compile -C "$work/build-$name" -j "$jobs"
    meson install -C "$work/build-$name" --no-rebuild
}

build_cmake() {
    local name=$1 source=$2
    shift 2
    cmake -S "$work/$name/$source" -B "$work/build-$name" -G Ninja \
        -DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX="$prefix" -DCMAKE_INSTALL_LIBDIR=lib \
        -DCMAKE_PREFIX_PATH="$prefix" -DCMAKE_OSX_ARCHITECTURES="$macarch" -DCMAKE_OSX_SYSROOT="$SDKROOT" \
        -DCMAKE_POLICY_VERSION_MINIMUM=3.5 -DCMAKE_INSTALL_NAME_DIR=@rpath \
        -DCMAKE_FIND_USE_PACKAGE_REGISTRY=OFF -DBUILD_SHARED_LIBS=ON "$@"
    cmake --build "$work/build-$name" --parallel "$jobs"
    cmake --install "$work/build-$name"
}

build_autotools() (
    cd "$work/$1"
    shift
    autoreconf --force --install
    ./configure --prefix="$prefix" --host="$macarch-apple-darwin" --enable-shared --disable-static "$@"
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
ffmpeg_gpu=(--disable-vulkan --disable-libplacebo)
mpv_gpu=(-Dvulkan=disabled)
placebo_gpu=(-Dvulkan=disabled -Ddovi=disabled)
if [[ $vulkan == 1 ]]; then
    build_cmake loader-headers . -DVULKAN_HEADERS_ENABLE_TESTS=OFF
    build_cmake vulkan-loader . -DVULKAN_HEADERS_INSTALL_DIR="$prefix" -DBUILD_TESTS=OFF

    # Make MoltenVK's dependency recipes use the verified local sources.
    # Its optional cache serializer and SPIR-V disassembler are disabled.
    python3 - "$work/moltenvk" "$work/spirv-cross" <<'PY_MVK'
import pathlib
import re
import sys
root, cross = map(pathlib.Path, sys.argv[1:])
recipes = root / "cmake/recipes"
p = recipes / "SPIRV-Cross.cmake"
s = p.read_text()
match = re.search(r"include\(CPM\)\nCPMAddPackage\(.*?\n\)", s, re.S)
if not match:
    raise SystemExit("Unexpected MoltenVK SPIRV-Cross recipe")
options = re.findall(r'"(SPIRV_CROSS_\w+) (\w+)"', match[0])
if not options:
    raise SystemExit("Missing SPIRV-Cross build options")
replacement = "\n".join(f'set({name} {value} CACHE STRING "" FORCE)' for name, value in options)
replacement += f'\nadd_subdirectory("{cross}" "${{CMAKE_BINARY_DIR}}/spirv-cross" EXCLUDE_FROM_ALL)'
p.write_text(s[:match.start()] + replacement + s[match.end():])
p = recipes / "Vulkan-Headers.cmake"
p.write_text("find_package(VulkanHeaders CONFIG REQUIRED)\n")
PY_MVK
    build_cmake moltenvk . -DMVK_EXCLUDE_SPIRV_TOOLS=ON -DMVK_EXCLUDE_CEREAL=ON -DSPIRV_CROSS_SHARED=OFF

    # These versions match shaderc's pinned DEPS manifest.
    for dep in glslang spirv-headers spirv-tools; do
        # The release tarball may contain empty submodule directories.
        if [[ -d "$work/shaderc/third_party/$dep" ]]; then
            rmdir "$work/shaderc/third_party/$dep"
        fi
        ln -s "$work/$dep" "$work/shaderc/third_party/$dep"
    done
    # The private compiler components are linked into shaderc_shared.
    python3 - "$work/shaderc/third_party/CMakeLists.txt" <<'PY_SHADERC'
from pathlib import Path
import sys
p = Path(sys.argv[1])
s = p.read_text().replace('${SHADERC_SKIP_INSTALL}', 'ON')
s = s.replace('set(GLSLANG_ENABLE_INSTALL $<NOT:${SKIP_GLSLANG_INSTALL}>)', '')
p.write_text(s)
PY_SHADERC
    build_cmake shaderc . -DBUILD_SHARED_LIBS=OFF -DSHADERC_SKIP_TESTS=ON -DSHADERC_SKIP_EXAMPLES=ON \
        -DSKIP_GLSLANG_INSTALL=ON -DSKIP_SPIRV_TOOLS_INSTALL=ON -DSKIP_GOOGLETEST_INSTALL=ON

    # Python 3.14 requires an Element root in the ElementTree constructor.
    sed -i '' 's/VkXML(ET.parse(xmlfile))/VkXML(ET.parse(xmlfile).getroot())/' \
        "$work/libplacebo/src/vulkan/utils_gen.py"
    placebo_gpu=(-Dvulkan=enabled -Dvk-proc-addr=enabled -Dshaderc=enabled -Ddovi=enabled -Dlibdovi=disabled)
    ffmpeg_gpu=(--enable-vulkan --enable-libplacebo)
    mpv_gpu=(-Dvulkan=enabled -Dvideotoolbox-pl=enabled)
fi
build_meson libplacebo -Ddemos=false -Dopengl=disabled "${placebo_gpu[@]}"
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
    # Keep the full playback pipeline, including av://lavfi. Stream recording
    # remuxes to .mkv, .mka or .ts, and screenshots use the image encoders.
    ./configure --prefix="$prefix" --arch="$macarch" --cc="$CC" --cxx="$CXX" \
        --disable-autodetect --disable-programs --disable-doc \
        --disable-debug --optflags=-Os --disable-devices --enable-indev=lavfi \
        --disable-encoders --enable-encoder=png,mjpeg,libwebp,aac,libvorbis,pcm_s16le,pcm_f32le,rawvideo,srt,ass,webvtt,subrip,wrapped_avframe \
        --disable-muxers --enable-muxer=mp4,matroska,webm,mov,image2,image2pipe,mpjpeg,null,webvtt,srt,ass,ogg,wav,matroska_audio,mpegts,webp,avif \
        --disable-gpl --disable-version3 --disable-nonfree \
        --disable-librubberband --disable-libx264 --disable-libx265 --disable-libxvid --disable-libvidstab \
        --enable-shared --disable-static --enable-videotoolbox --enable-audiotoolbox --enable-securetransport \
        --enable-libdav1d --enable-libass --enable-libwebp --enable-libzimg --enable-libfreetype \
        --enable-libfontconfig --enable-libfribidi --enable-libharfbuzz --enable-libsoxr \
        --enable-libvorbis --enable-libspeex --enable-zlib --enable-pthreads "${ffmpeg_gpu[@]}" \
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
    for component in LAVFI_INDEV PNG_ENCODER MJPEG_ENCODER LIBWEBP_ENCODER MATROSKA_MUXER MATROSKA_AUDIO_MUXER MPEGTS_MUXER; do
        if ! grep -qx "#define CONFIG_${component} 1" config_components.h; then
            echo "FFmpeg did not enable $component" >&2
            exit 1
        fi
    done
    if [[ $vulkan == 1 ]]; then
        grep -qx '#define CONFIG_VULKAN 1' config.h
        grep -qx '#define CONFIG_LIBPLACEBO 1' config.h
        grep -qx '#define CONFIG_LIBPLACEBO_FILTER 1' config_components.h
    fi
    make -j "$jobs"
    make install
)

# In mpv v0.41 libplacebo is a required Meson dependency, not a feature flag.
build_meson mpv -Dgpl=false -Dlibmpv=true -Dcplayer=false -Drubberband=disabled \
    -Dcocoa=enabled -Dgl=enabled -Dgl-cocoa=enabled -Dvideotoolbox-gl=enabled "${mpv_gpu[@]}" \
    -Dswift-build=enabled "-Dswift-flags=-target $macarch-apple-macos$MACOSX_DEPLOYMENT_TARGET" \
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
    printf 'MACOSX_DEPLOYMENT_TARGET=%s\nSOURCE_DATE_EPOCH=%s\nBEEPLAYER_LGPL_VULKAN=%s\nBEEPLAYER_LGPL_ARCH=%s\n' \
        "$MACOSX_DEPLOYMENT_TARGET" "$SOURCE_DATE_EPOCH" "$vulkan" "$goarch"
} > "$notices/BUILD_TOOLS.txt"
gzip -9nc "$work/ffmpeg/ffbuild/config.log" > "$notices/ffmpeg/config.log.gz"
cp "$work/build-mpv/meson-info/intro-buildoptions.json" "$notices/mpv/"

# Copy the versioned library IDs and rewrite all third-party imports to their
# relocated sibling. Reject references to anything outside the build prefix
# and the macOS SDK runtime libraries.
python3 scripts/relocate_macos_dylibs.py "$prefix/lib" "$stage"

if [[ $vulkan == 1 ]]; then
    for name in vulkan-loader loader-headers moltenvk shaderc spirv-cross glslang spirv-headers spirv-tools; do
        mkdir "$notices/$name"
        find "$work/$name" -maxdepth 1 -type f \( -iname 'license*' -o -iname 'notice*' -o -iname 'copyright*' \) \
            -exec cp {} "$notices/$name/" \;
        if [[ -d "$work/$name/LICENSES" ]]; then cp -R "$work/$name/LICENSES" "$notices/$name/"; fi
    done
    python3 - "$prefix/etc/vulkan/icd.d/MoltenVK_icd.json" "$stage" <<'PY_ICD'
import json
import pathlib
import sys
src, dest = map(pathlib.Path, sys.argv[1:])
manifest = json.loads(src.read_text())
drivers = list(dest.glob("libMoltenVK*.dylib"))
if len(drivers) != 1:
    raise SystemExit("Expected one relocated MoltenVK dylib")
manifest["ICD"]["library_path"] = "./" + drivers[0].name
(dest / "MoltenVK_icd.json").write_text(json.dumps(manifest, indent=2) + "\n")
PY_ICD
fi

GOPROXY=${GOPROXY:-https://goproxy.cn,direct} CGO_ENABLED=0 \
    go run ./scripts/download_libs.go --verify-lgpl --os=darwin --arch="$goarch" --out "$work"

# Refuse to nest or replace a directory created by a concurrent build.
python3 - "$stage" "$root/deps/$target" <<'PY'
import os
import sys

staged, destination = sys.argv[1:]
os.rename(staged, destination)
PY
echo "Built verified dylibs in deps/$target"
