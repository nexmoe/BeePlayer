# BeePlayer Brand Assets

BeePlayer shares the Bee product family visual language (VidBee, DayBee, MetriBee, ClipBee):

- **Primary accent**: Honey Gold `#f5b400`
- **Light ink / dark ink**: `#151515` on light surfaces, `#fafafa` / `#ffffff` on dark surfaces
- **Graphic mark**: A sculpted satin honey-gold Play triangle with two recessed leftward-curving matte obsidian bee bands (`logo.png`, `logo.svg`), a pure black (`#000000`) rounded-rectangle macOS app icon (`app-icon.png`), and pure-vector monochrome silhouettes (`logo-mono-light.svg`, `logo-mono-dark.svg`).
- **Wordmark & lettering**: Uses the Bee family's shared `112`-unit horizontal wordmark geometry (`iconHeight = 96`, `iconTop = 5`, icon optical center `y = 53`, `textTop = 10`, baseline `y = 89.81`, icon-to-letter gap `16`, horizontal clear space `4`). Horizontal wordmarks pair the rounded-rectangle BeePlayer icon with the custom `BeePlayer` lettering (`Bee` reuses canonical Bee-family outlines in `#f5b400`; `Player` uses matching `14`-unit geometric strokes and circular counters).

## Files

| Asset | Purpose | Format / Size |
| --- | --- | --- |
| `AppIcon.icon` | Apple Icon Composer source for the macOS Liquid Glass icon. Xcode 26+ compiles it into `Assets.car` and `AppIcon.icns`. | Icon Composer bundle with vector SVG |
| `app-icon.png` | Flattened counterpart with rounded corners. Its copy at `internal/app/assets/beeplayer.png` supplies Windows, Linux, and the macOS fallback. | 1024×1024 PNG |
| `logo.png` / `logo.svg` | Standalone transparent D6 satin bee-striped Play mark | 1024×1024 PNG / 256×256 SVG |
| `logo-mono-light.{svg,png}` / `logo-mono-dark.{svg,png}` | Single-color vector mark for light & dark surfaces | Vector SVG / 1024×1024 PNG |
| `source-tile.png` | Full-bleed D6 source artwork | 1024×1024 PNG |
| `lettering.svg` | Theme-adaptive text-only wordmark (`currentColor` + `#f5b400`) | 508×112 SVG |
| `lettering-light.{svg,png}` / `lettering-dark.{svg,png}` | Standalone text wordmarks for light & dark surfaces | 508×112 SVG / 2032×448 PNG (4×) |
| `wordmark.{svg,png}` / `wordmark-dark.{svg,png}` | Horizontal color lockups (rounded-rectangle icon + `BeePlayer`) | 620×112 SVG / 2480×448 PNG (4×) |
| `wordmark-mono-light.{svg,png}` / `wordmark-mono-dark.{svg,png}` | Pure-vector monochrome horizontal lockups (rounded-rectangle icon + `BeePlayer`) | 620×112 SVG / 2480×448 PNG (4×) |

## macOS icon

Open `AppIcon.icon` in Icon Composer. Keep both Default and Dark fills solid black (`#000000`). The honey-gold Play layer in `Assets/Play.svg` uses two transparent curved gaps so the bee stripes survive Clear and Tinted appearances. macOS supplies the outer mask, lighting, and shadow. Keep the rounded background of `app-icon.png` out of the vector layer.
