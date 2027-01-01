#!/usr/bin/env python3
"""Opt-in source and host verification of the external HDR patch series.

No package build invokes this. Only temporary, checksum-verified source trees
are patched. Upstream host tests compile code under the upstream licences.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

PINS = Path(__file__).resolve().parents[1] / "build/mpv/patches/hdr-verification.json"


def fetch(archives, work):
    pins = json.loads(PINS.read_text())
    sources = {}
    for name, pin in pins.items():
        path = (archives or work) / (name + ".tar.gz")
        if not archives:
            url = f"https://codeload.github.com/{pin['repository']}/tar.gz/{pin['commit']}"
            subprocess.run(["curl", "--fail", "--location", "--silent", "--show-error",
                            "--proto", "=https", "--retry", "2", "--max-time", "180",
                            "--output", path, url], check=True)
        # Refuse the entire set before extracting or running any downloaded code.
        digest = hashlib.sha256()
        with path.open("rb") as source:
            for chunk in iter(lambda: source.read(1 << 20), b""):
                digest.update(chunk)
        if digest.hexdigest() != pin["sha256"]:
            raise ValueError(f"{name} SHA-256 mismatch, refusing {path}")
        print(f"verified {pin['repository']} @ {pin['commit']}", flush=True)
        sources[name] = path
    return sources, pins


def extract(source, dest):
    dest.mkdir()
    subprocess.run(["tar", "-xzf", source, "--strip-components=1", "-C", dest], check=True)


def require(path, *tokens):
    text = path.read_text()
    for token in tokens:
        if token not in text:
            raise ValueError(f"missing {token!r} in {path.name}")


def verify(archives, work):
    sources, pins = fetch(archives, work)
    root = work / "mpv-build"
    extract(sources["mpv-build"], root)
    require(root / "LICENSE", "GNU GENERAL PUBLIC LICENSE", "Version 3")
    manifest = json.loads((root / "versions.json").read_text())["components"]
    # Make git apply independent of the caller's checkout even inside git hooks.
    env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
    env.update(GIT_CEILING_DIRECTORIES=str(work), TMPDIR=str(work))

    def run(*command, quiet=False):
        result = subprocess.run(command, cwd=root, env=env, check=True, text=True,
                                stdout=subprocess.PIPE if quiet else None)
        return result.stdout

    run(sys.executable, "scripts/patches.py", "check")
    for platform in ("apple", "android"):
        for name in ("mpv", "ffmpeg"):
            pin = manifest[name]
            if pin["commit"] != pins[name]["commit"] or platform in pin["overrides"]:
                raise ValueError(f"unexpected upstream revision for {platform} {name}")
            dest = work / f"{platform}-{name}"
            extract(sources[name], dest)
            applied = run(sys.executable, "scripts/patches.py", "apply",
                          name, platform, dest, quiet=True)
            print(f"{platform} {name}: {len(applied.splitlines())} patches applied", flush=True)
        mpv = work / f"{platform}-mpv"
        codec = work / f"{platform}-ffmpeg" / "libavcodec"
        require(mpv / "player/command.c", '"pending-vid"')
        require(codec / "dovi_convert.c", "dovi_convert_rpu_with_mode(rpu, 2)")
        if platform == "apple":
            require(mpv / "video/out/vo_avfoundation.m", 'name = "avfoundation"',
                    'prefix = "avfoundation"', '"presentation"', "AVSampleBufferDisplayLayer",
                    "vo->opts->WinID", "find_hdr10plus_side_data")
            require(codec / "videotoolbox.c", 'getenv("PLEZY_DV_CONVERSION_MODE")',
                    '"dv81"', '"hevc_strip"', '"disabled"', "ff_dovi_convert_p7_rpu_to_p81",
                    "HEVC_NAL_UNSPEC63", "videotoolbox_hevc_append_prefix_seis")
        else:
            require(mpv / "video/out/vo_mediacodec.c", 'name = "mediacodec"',
                    '"vo-mediacodec-osd-surface"', '"vo-mediacodec-video-rect"')
            require(codec / "mediacodecdec.c", '"dolby_vision"', '"dv_p7_mode"',
                    '"convert"', '"native"', '"strip"', "ff_dovi_convert_p7_rpu_to_p81",
                    "dv_strip_hdr10plus = 1")

    for test in ("avf_dovi_profile5_rpu", "avf_shader_target", "mediacodec_dv_filter"):
        run("bash", f"scripts/test_{test}.sh")
    run("bash", "scripts/test_mediacodec_hdr.sh", work / "android-ffmpeg")
    # Pass both source trees explicitly so this host FFmpeg build works offline.
    run("bash", "scripts/test_demux_codec_profile.sh", work / "android-mpv", work / "android-ffmpeg")
    print("PASS: source and host tests only. Native output and HDMI remain unverified.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--archives", type=Path, metavar="DIR",
                        help="offline directory containing mpv-build.tar.gz, mpv.tar.gz, ffmpeg.tar.gz")
    args = parser.parse_args()
    for tool in ["git", "tar", "bash", "make", "cc"] + ([] if args.archives else ["curl"]):
        if not shutil.which(tool):
            parser.error(f"{tool} is required")
    try:
        with tempfile.TemporaryDirectory(prefix="beeplayer-hdr-") as tmp:
            verify(args.archives, Path(tmp).resolve())
    except (ValueError, OSError, subprocess.CalledProcessError) as err:
        parser.exit(1, f"verification failed: {err}\n")


if __name__ == "__main__":
    main()
