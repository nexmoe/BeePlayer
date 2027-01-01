# 刮削器与字幕源插件图标

每个原生刮削器和字幕源插件在 [providers.go](../providers.go) 中通过 `Manifest.Icon` 声明 `icons/<provider>.png`，并经 `embed.FS` 随客户端打包。`bilibili-pgc` 的图标位于 `internal/sourceplugin/bundles/bilibili-pgc/icon.png`。所有图标均为 256 × 256 PNG，由界面统一裁剪圆角与缩放。

## Iconify 彩色图标来源

以下 12 个图标统一由 [scripts/sync_iconify_icons.py](../../../scripts/sync_iconify_icons.py) 从开源许可的 Iconify 图标集拉取 SVG 并渲染为 256 × 256 PNG（不再从 Apple App Store 或第三方官网抓取专有图标）：

| 图标集 | 许可证 | 对应图标 |
| --- | --- | --- |
| `logos` (SVG Logos) | CC0-1.0 | `youtube.png` |
| `thesvg-color` | MIT | `itunes.png`, `bilibili.png`, `douban.png` |
| `selfhst` (selfh.st/icons) | CC-BY-4.0 | `tmdb.png` |
| `fluent-color` (Fluent UI System Icons) | MIT | `bangumi.png`, `tvmaze.png`, `omdb.png`, `opensubtitles.png`, `shooter.png`, `subsource.png` |
| `flat-color-icons` (Icons8) | MIT | `subdl.png` |

重新同步（需安装 `rsvg-convert`）：

```sh
python3 scripts/sync_iconify_icons.py
```

## Kubai 图标生成

`assrt.png`、`subf2m.png` 和 `subvault.png` 由 [generate.go](generate.go) 使用项目内 Kubai Icons（MIT）导出（256 × 256 PNG）：

```sh
(cd internal/providerplugin/icons && go run generate.go)
```
