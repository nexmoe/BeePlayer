# BeePlayer Brand Assets

BeePlayer shares the Bee product family visual language (VidBee, DayBee, MetriBee, ClipBee):

- **Primary accent**: Honey Gold `#f5b400` / Sunlit Mango `#fdd525`
- **Light ink / dark ink**: `#151515` on light surfaces, `#fafafa` / `#ffffff` on dark surfaces
- **Graphic mark (`R4-C`)**: Deep matte velvety obsidian (`#0b0b0d`) with a sweeping airbrushed sunlit honey-gold bee dome and organic dark velvet stripe, overlapped by an optically dead-centered luminous frosted milk-ivory Play triangle (`▶`) that softly diffuses the golden curve and stripe beneath it.
- **Wordmark & lettering**: Uses the Bee family's shared `112`-unit horizontal wordmark geometry (`iconHeight = 96`, `iconTop = 5`, icon optical center `y = 53`, `textTop = 10`, baseline `y = 89.81`, icon-to-letter gap `16`, horizontal clear space `4`). Horizontal wordmarks pair the rounded-squircle BeePlayer icon with the custom `BeePlayer` lettering (`Bee` reuses canonical Bee-family outlines in `#f5b400`; `Player` uses matching `14`-unit geometric strokes and circular counters).

## Files

| Asset | Purpose | Format / Size |
| --- | --- | --- |
| `AppIcon.icon` | Layered macOS icon with the R4-C bee artwork and a separate Liquid Glass Play symbol. Xcode compiles it into `Assets.car` and `AppIcon.icns`. | Icon Composer bundle |
| `source-tile.png` | Full-bleed opaque `R4-C` master artwork (used directly by iOS/mobile packaging). | 1024×1024 PNG |
| `app-icon.png` | Flattened macOS squircle counterpart with top specular sheen and soft contact shadow. Its copy at `internal/app/assets/beeplayer.png` supplies Windows, Linux, and the macOS fallback. | 1024×1024 PNG |
| `logo.png` / `logo.svg` | Tight squircle standalone mark (also used as Android adaptive icon foreground) and SVG compatibility export. | 1024×1024 PNG / 256×256 SVG |
| `logo-mono-light.{svg,png}` / `logo-mono-dark.{svg,png}` | Single-color pure-vector silhouette for light & dark surfaces. | Vector SVG / 1024×1024 PNG |
| `tray.svg` | System tray template with a wider play cutout and simplified stripes for small sizes. Regenerate the embedded PNG with `rsvg-convert assets/brand/tray.svg -o internal/app/assets/tray.png`. | 18 pt / 36×36 PNG |
| `lettering.svg` | Theme-adaptive text-only wordmark (`currentColor` + `#f5b400`). | 508×112 SVG |
| `lettering-light.{svg,png}` / `lettering-dark.{svg,png}` | Standalone text wordmarks for light & dark surfaces. | 508×112 SVG / 2032×448 PNG (4×) |
| `wordmark.{svg,png}` / `wordmark-dark.{svg,png}` | Horizontal color lockups (rounded-squircle `R4-C` icon + `BeePlayer`). | 620×112 SVG / 2480×448 PNG (4×) |
| `wordmark-mono-light.{svg,png}` / `wordmark-mono-dark.{svg,png}` | Pure-vector monochrome horizontal lockups. | 620×112 SVG / 2480×448 PNG (4×) |
| `tv-banner.png` | Android TV Leanback banner featuring the dark horizontal wordmark on `#0b0c10`. | 320×180 PNG |

## macOS icon

Open `AppIcon.icon` in Icon Composer. The Bee group uses `Assets/BeePlayer.png` for the airbrushed dome, stripe, and glow. Its transparent sky reveals the `#0B0B0D` background. The artwork continues underneath the Play symbol, so substituting the flattened `source-tile.png` would duplicate the triangle.

The Play silhouette in `Assets/Play.svg` is enlarged 1.20× around the center of its 1024×1024 canvas, then shifted 26 px downward for optical centering (`dy = +26`). Icon Composer places the baked path at 100% scale with zero translation. Liquid Glass applies automatic specular lighting, 14% blur, 52% translucency, and an 82% neutral shadow. Default and Dark use separate ivory gradients. To inspect Clear and Tinted in Icon Composer 27, select Mono and open its tint options. Both use a white Play symbol and 62% opacity for the bee artwork.
