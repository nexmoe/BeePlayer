# 片源插件图标

每个内置片源插件在[注册时](../builtins.go)通过 `Manifest.Icon` 声明 `icons/<SourceKind>.png`，文件随插件嵌入客户端。新增内置片源时，在这里添加同名的正方形 PNG 即可。可安装插件在自己的 `Info.json` 中声明 `icon`，并把图片放进插件包。

片源页、插件管理页和文件浏览器共用插件声明的图标。页面负责缩放、圆角和缺图占位，不维护按协议或品牌选择图标的映射。所有图标均为 256 × 256 PNG，未裁圆角。

## Iconify 彩色图标来源

商店片源插件的 `bundles/<plugin>/icon.png` 统一通过 [scripts/sync_iconify_icons.py](../../../scripts/sync_iconify_icons.py) 从开源许可的 Iconify 图标集拉取 SVG 并渲染为 256 × 256 PNG（不再从 Apple App Store 或第三方官网抓取专有图标）：

| 图标集 / 来源 | 许可证或官方规范 | 对应插件 |
| --- | --- | --- |
| `logos` (SVG Logos) | CC0-1.0 | `netflix` |
| `thesvg-color` / `thesvg.org` | MIT（Koofr 同时提供官方 Press Kit `koofr.eu/press-information/`） | `apple-tv`, `disney-plus`, `bilibili-pgc`, `douban-watch-history`, `emby`, `jellyfin`, `plex`, `nextcloud`, `yandexdisk`, `synology`, `qnap`, `huawei`, `xiaomi`, `lenovo`, `koofr` |
| `selfhst` (selfh.st/icons) | CC-BY-4.0 | `fnos`, `pcloud`, `ugreen` |
| InfiniCLOUD 官方开发者 Logo 包 | 官方 Logo Guidelines（`infini-cloud.net/en/developer_logo.html`） | `infinicloud` |
| Wikimedia Commons PD-textlogo | Public Domain（纯文字标识，商标归原权利人） | `hikvision` |
| TerraMaster 官方文档矢量标识 | 官方标识（`help.terra-master.com`） | `terramaster` |
| `fluent-color` (Fluent UI System Icons) | MIT | `zspace`, `123pan`, `jianguoyun` |
| `flat-color-icons` (Icons8) | MIT | `pikpak` |

第三方品牌名称与标识商标权归各自权利人所有，仅用于互操作与来源识别，不代表任何背书或隶属关系。

重新同步所有 Iconify 图标并重新打包受影响的商店插件：

```sh
python3 scripts/sync_iconify_icons.py
```

## 本地与网络协议

`local.png`、`s3.png`、`smb.png`、`webdav.png`、`nfs.png`、`sftp.png` 和 `ftp.png` 由 [generate.go](generate.go) 从项目已有的 Kubai Icons（`go.mod` 指向本地兼容包，MIT）导出。生成器沿用片源的图形和强调色，使用 Kubai 的静态彩色版本。每张 PNG 为 256 × 256 像素，图形居中、宽 148 像素，背景铺满同色系的半透明底色（约 12% 不透明度），未裁圆角。

在仓库根目录执行以下命令可重新生成这七张图以及商店投屏、弹幕、跳过片头插件各自的 `icon.png`。生成器不参与客户端编译。

```sh
(cd internal/sourceplugin/icons && go run generate.go)
```
