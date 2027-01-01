#!/usr/bin/env python3
"""Fetch and render open-licensed colored icons from Iconify into 256x256 PNGs.

All icons come from open-licensed Iconify collections:
  - logos (CC0-1.0, Gil Barbara)
  - thesvg-color (MIT, thesvg.org)
  - selfhst (CC-BY-4.0, selfh.st/icons)
  - fluent-color (MIT, Microsoft Fluent UI System Icons)
  - flat-color-icons (MIT, Icons8)

Requires `rsvg-convert` on PATH. Run from the repository root:
  python3 scripts/sync_iconify_icons.py
"""

from __future__ import annotations

import base64
import io
import os
import subprocess
import sys
import tempfile
import urllib.request
import xml.etree.ElementTree as ET
import zipfile
from pathlib import Path

ICON_SIZE = 256
PADDING = 44  # Leaves a balanced margin inside the 256x256 tile before UI rounding.

# (relative_output_path, iconify_id, background_hex, optional_padding_override)
ICONS: list[tuple[str, str, str, int | None]] = [
    # Source plugin bundles (streaming, media servers, NAS, cloud drives)
    ("internal/sourceplugin/bundles/netflix/icon.png", "logos:netflix-icon", "#000000", 48),
    ("internal/sourceplugin/bundles/apple-tv/icon.png", "thesvg-color:apple-tv", "#F8FAFC", 38),
    ("internal/sourceplugin/bundles/disney-plus/icon.png", "thesvg-color:disney-plus", "#EFF6FF", 36),
    ("internal/sourceplugin/bundles/bilibili-pgc/icon.png", "thesvg-color:bilibili", "#EFF9FF", 42),
    ("internal/sourceplugin/bundles/douban-watch-history/icon.png", "thesvg-color:douban", "#ECFDF3", 44),
    ("internal/sourceplugin/bundles/emby/icon.png", "thesvg-color:emby", "#F0FDF4", 42),
    ("internal/sourceplugin/bundles/jellyfin/icon.png", "thesvg-color:jellyfin", "#F5F3FF", 42),
    ("internal/sourceplugin/bundles/plex/icon.png", "thesvg-color:plex", "#1F2024", 44),
    ("internal/sourceplugin/bundles/fnos/icon.png", "selfhst:fnos", "#EFF6FF", 42),
    ("internal/sourceplugin/bundles/nextcloud/icon.png", "thesvg-color:nextcloud", "#EFF8FF", 38),
    ("internal/sourceplugin/bundles/pcloud/icon.png", "selfhst:pcloud", "#ECFEFF", 42),
    ("internal/sourceplugin/bundles/yandexdisk/icon.png", "thesvg-color:yandex", "#FEF2F2", 42),
    ("internal/sourceplugin/bundles/synology/icon.png", "thesvg-color:synology", "#F1F5F9", 40),
    ("internal/sourceplugin/bundles/qnap/icon.png", "thesvg-color:qnap", "#EFF6FF", 38),
    ("internal/sourceplugin/bundles/huawei/icon.png", "thesvg-color:huawei", "#FEF2F2", 42),
    ("internal/sourceplugin/bundles/xiaomi/icon.png", "thesvg-color:xiaomi", "#FFF7ED", 42),
    ("internal/sourceplugin/bundles/lenovo/icon.png", "thesvg-color:lenovo", "#FEF2F2", 34),
    ("internal/sourceplugin/bundles/ugreen/icon.png", "selfhst:ugreen-nas", "#ECFDF5", 42),
    ("internal/sourceplugin/bundles/hikvision/icon.png", "url-svg:https://upload.wikimedia.org/wikipedia/commons/a/ad/Hikvision_logo.svg", "#FFFFFF", 24),
    ("internal/sourceplugin/bundles/terramaster/icon.png", "url-svg:https://help.terra-master.com/img/Terramaster-dark.svg", "#0F172A", 24),
    ("internal/sourceplugin/bundles/zspace/icon.png", "fluent-color:globe-shield-48", "#EEF2FF", 44),
    ("internal/sourceplugin/bundles/123pan/icon.png", "fluent-color:cloud-48", "#EFF6FF", 44),
    ("internal/sourceplugin/bundles/pikpak/icon.png", "flat-color-icons:flash-on", "#EFF6FF", 44),
    ("internal/sourceplugin/bundles/jianguoyun/icon.png", "fluent-color:document-folder-24", "#FEFCE8", 44),
    ("internal/sourceplugin/bundles/koofr/icon.png", "url-svg:https://thesvg.org/icons/koofr-badge/default.svg", "#FFFFFF", 36),
    ("internal/sourceplugin/bundles/infinicloud/icon.png", "url-zip-png:https://infini-cloud.net/en/attach.php/646576656c6f7065725f6c6f676f/save/0/0/InfiniCloud-logo-png.zip#InfiniCloud-logo-png/logo1.png", "#FFFFFF", 34),
    # Provider plugins (metadata scrapers & subtitle providers)
    ("internal/providerplugin/icons/youtube.png", "logos:youtube-icon", "#FEF2F2", 42),
    ("internal/providerplugin/icons/itunes.png", "thesvg-color:itunes", "#FFF1F2", 42),
    ("internal/providerplugin/icons/bilibili.png", "thesvg-color:bilibili", "#EFF9FF", 42),
    ("internal/providerplugin/icons/douban.png", "thesvg-color:douban", "#ECFDF3", 44),
    ("internal/providerplugin/icons/tmdb.png", "selfhst:tmdb", "#0D253F", 40),
    ("internal/providerplugin/icons/bangumi.png", "fluent-color:star-48", "#FDF2F8", 44),
    ("internal/providerplugin/icons/tvmaze.png", "fluent-color:video-48", "#ECFDF5", 44),
    ("internal/providerplugin/icons/omdb.png", "fluent-color:book-database-32", "#FFFBEB", 44),
    ("internal/providerplugin/icons/opensubtitles.png", "fluent-color:slide-text-sparkle-48", "#EFF6FF", 44),
    ("internal/providerplugin/icons/shooter.png", "fluent-color:document-text-48", "#FEF2F2", 44),
    ("internal/providerplugin/icons/subdl.png", "flat-color-icons:download", "#F0F9FF", 44),
    ("internal/providerplugin/icons/subsource.png", "fluent-color:library-32", "#F5F3FF", 44),
]


def fetch_svg(source_id: str) -> bytes:
    """Download the raw SVG payload from Iconify or an explicit official URL."""
    if source_id.startswith("url-svg:"):
        url = source_id.removeprefix("url-svg:")
    else:
        prefix, name = source_id.split(":", 1)
        url = f"https://api.iconify.design/{prefix}/{name}.svg"
    req = urllib.request.Request(url, headers={"User-Agent": "BeePlayer-IconSync/1.0 (https://github.com/nexmoe/BeePlayer)"})
    with urllib.request.urlopen(req, timeout=30) as resp:
        data = resp.read()
    if b"<svg" not in data:
        raise RuntimeError(f"Unexpected non-SVG response for {source_id}")
    return data


def compose_png_tile_svg(source_id: str, bg_hex: str, padding: int) -> bytes:
    """Extract an official Press Kit PNG from a zip archive and center it on a 256x256 tile."""
    url, member = source_id.removeprefix("url-zip-png:").split("#", 1)
    req = urllib.request.Request(url, headers={"User-Agent": "BeePlayer-IconSync/1.0 (https://github.com/nexmoe/BeePlayer)"})
    with urllib.request.urlopen(req, timeout=30) as resp:
        archive = resp.read()
    with zipfile.ZipFile(io.BytesIO(archive)) as zf:
        png_bytes = zf.read(member)
    b64 = base64.b64encode(png_bytes).decode("ascii")
    box = ICON_SIZE - 2 * padding
    return (
        f'<?xml version="1.0" encoding="utf-8"?>'
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{ICON_SIZE}" height="{ICON_SIZE}" viewBox="0 0 {ICON_SIZE} {ICON_SIZE}">'
        f'<rect x="0" y="0" width="{ICON_SIZE}" height="{ICON_SIZE}" fill="{bg_hex}"/>'
        f'<image x="{padding}" y="{padding}" width="{box}" height="{box}" preserveAspectRatio="xMidYMid meet" href="data:image/png;base64,{b64}"/>'
        f'</svg>'
    ).encode("utf-8")


def compose_tile_svg(raw_svg: bytes, bg_hex: str, padding: int) -> bytes:
    """Wrap an Iconify SVG centered on a 256x256 square tile background."""
    root = ET.fromstring(raw_svg)
    vb = root.attrib.get("viewBox")
    if vb:
        parts = [float(x) for x in vb.replace(",", " ").split()]
        vx, vy, vw, vh = parts[0], parts[1], parts[2], parts[3]
    else:
        vx, vy = 0.0, 0.0
        vw = float(root.attrib.get("width", "24").replace("px", ""))
        vh = float(root.attrib.get("height", "24").replace("px", ""))

    box = ICON_SIZE - 2 * padding
    scale = min(box / vw, box / vh)
    draw_w = vw * scale
    draw_h = vh * scale
    ox = (ICON_SIZE - draw_w) / 2.0
    oy = (ICON_SIZE - draw_h) / 2.0

    # Embed inner SVG using nested <svg> so preserveAspectRatio and local IDs stay intact.
    ET.register_namespace("", "http://www.w3.org/2000/svg")
    ET.register_namespace("xlink", "http://www.w3.org/1999/xlink")
    root.attrib["x"] = f"{ox:.2f}"
    root.attrib["y"] = f"{oy:.2f}"
    root.attrib["width"] = f"{draw_w:.2f}"
    root.attrib["height"] = f"{draw_h:.2f}"
    root.attrib["viewBox"] = f"{vx:g} {vy:g} {vw:g} {vh:g}"
    root.attrib["preserveAspectRatio"] = "xMidYMid meet"

    wrapper = ET.Element(
        "{http://www.w3.org/2000/svg}svg",
        {
            "width": str(ICON_SIZE),
            "height": str(ICON_SIZE),
            "viewBox": f"0 0 {ICON_SIZE} {ICON_SIZE}",
        },
    )
    ET.SubElement(
        wrapper,
        "{http://www.w3.org/2000/svg}rect",
        {"x": "0", "y": "0", "width": str(ICON_SIZE), "height": str(ICON_SIZE), "fill": bg_hex},
    )
    wrapper.append(root)
    return ET.tostring(wrapper, encoding="utf-8", xml_declaration=True)


def render_png(svg_bytes: bytes, out_path: Path) -> None:
    """Rasterize a composed SVG into a 256x256 PNG via rsvg-convert."""
    out_path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(suffix=".svg", delete=False) as tmp:
        tmp.write(svg_bytes)
        tmp_path = Path(tmp.name)
    try:
        subprocess.run(
            ["rsvg-convert", "-w", str(ICON_SIZE), "-h", str(ICON_SIZE), str(tmp_path), "-o", str(out_path)],
            check=True,
        )
    finally:
        tmp_path.unlink(missing_ok=True)


def main() -> int:
    """Fetch and render all Iconify-backed plugin and provider icons."""
    repo_root = Path(__file__).resolve().parent.parent
    cache: dict[str, bytes] = {}
    for rel_path, icon_id, bg_hex, pad in ICONS:
        p = pad if pad is not None else PADDING
        if icon_id.startswith("url-zip-png:"):
            tile_svg = compose_png_tile_svg(icon_id, bg_hex, p)
        else:
            if icon_id not in cache:
                cache[icon_id] = fetch_svg(icon_id)
            tile_svg = compose_tile_svg(cache[icon_id], bg_hex, p)
        dest = repo_root / rel_path
        render_png(tile_svg, dest)
        print(f"Rendered {rel_path} <- {icon_id} ({bg_hex})")
    print(f"Synced {len(ICONS)} colored icons from Iconify.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
