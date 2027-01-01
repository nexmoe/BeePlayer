package welcome

import (
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// detailBrowseFreezeCount pauses continuous ambient repainters (such as the
// header "Scanning..." pulsing dot & indeterminate bar) strictly while the
// Browse Stage GPU snapshot is receding or returning (~340-360ms). Without
// this, a 1px pulsing dot sets dirtyPaint<<16 up to Welcome Browse Stage on
// every frame and forces MyGo's layer cache to redraw all 350-500 browse
// elements into a 2560x1800 offscreen canvas every single frame. When the
// transition settles and the effect detaches, the live Browse Stage repaints
// once and automatically resumes pulsing.
var detailBrowseFreezeCount atomic.Int32

func detailBrowseFrozen() bool {
	return detailBrowseFreezeCount.Load() > 0
}

// zoomedCoverSrcRect computes the Fit(Cover) source rectangle in bitmap pixels
// zoomed around its center by scale (>= 1). Expressing gentle cover zoom
// (1.03x crisp settle or 1.12x ambient wash) via UV/source-rect inset instead
// of s.Scale keeps p.xf.Set == false inside clipped boxes, avoiding CPU
// raster.ClipMask fallbacks while producing pixel-identical output.
func zoomedCoverSrcRect(bw, bh int, dst ui.Rect, scale float32) ui.Rect {
	src := coverSrcRect(bw, bh, dst)
	if scale <= 1.0001 || src.W <= 0 || src.H <= 0 {
		return src
	}
	inv := 1 / scale
	nw := src.W * inv
	nh := src.H * inv
	return ui.Rect{
		X: src.X + (src.W-nw)*0.5,
		Y: src.Y + (src.H-nh)*0.5,
		W: nw,
		H: nh,
	}
}

func detailAlphaTint(alpha float32) []ui.ImageOptions {
	if alpha >= 0.999 {
		return nil
	}
	return []ui.ImageOptions{{Tint: s.RGBA(255, 255, 255, max(float32(0), min(float32(1), alpha)))}}
}

// paintCinemaAmbientBackdrop paints the exact atmospheric radial + linear glow
// of renderCinemaAmbientBackdrop directly onto p with zero child boxes.
func paintCinemaAmbientBackdrop(p *ui.Painter, r ui.Rect, title string, sc studio.Colors, opacity float32) {
	if opacity <= 0.001 || r.W <= 0 || r.H <= 0 {
		return
	}
	k := max(float32(0), min(float32(1), opacity))
	if title == "" {
		glowA := s.Hex("#D97706").Alpha(0.18 * k)
		glowB := studio.AccentBlue.Alpha(0.12 * k)
		if !sc.Dark {
			glowA = s.Hex("#F59E0B").Alpha(0.10 * k)
			glowB = studio.AccentBlue.Alpha(0.08 * k)
		}
		p.FillRadialGradient(r, ui.RadialGradient{
			Center: ui.Point{X: 0.76, Y: 0.28},
			Oklab:  true,
			Stops: []ui.GradientStop{
				{Color: glowA, At: 0.0},
				{Color: glowB, At: 0.45},
				{Color: sc.Canvas.Alpha(k), At: 1.0},
			},
		}, 0)
		return
	}

	primary, secondary := cinemaAccentPair(title)
	if sc.Dark {
		p.FillGradient(r, ui.LinearGradient{
			Angle: 148,
			Oklab: true,
			Stops: []ui.GradientStop{
				{Color: primary.Mix(sc.Canvas, 0.74).Alpha(k), At: 0.0},
				{Color: secondary.Mix(sc.Canvas, 0.86).Alpha(k), At: 0.45},
				{Color: sc.Canvas.Alpha(k), At: 1.0},
			},
		}, 0)
	} else {
		p.FillGradient(r, ui.LinearGradient{
			Angle: 148,
			Oklab: true,
			Stops: []ui.GradientStop{
				{Color: primary.Mix(sc.Canvas, 0.86).Alpha(k), At: 0.0},
				{Color: secondary.Mix(sc.Canvas, 0.92).Alpha(k), At: 0.45},
				{Color: sc.Canvas.Alpha(k), At: 1.0},
			},
		}, 0)
	}

	glowA, glowB := primary.Alpha(0.32*k), secondary.Alpha(0.14*k)
	if !sc.Dark {
		glowA, glowB = primary.Alpha(0.16*k), secondary.Alpha(0.07*k)
	}
	p.FillRadialGradient(r, ui.RadialGradient{
		Center: ui.Point{X: 0.74, Y: 0.24},
		Oklab:  true,
		Stops: []ui.GradientStop{
			{Color: glowA, At: 0.0},
			{Color: glowB, At: 0.48},
			{Color: s.Transparent, At: 1.0},
		},
	}, 0)

	glow2 := secondary.Alpha(0.16 * k)
	if !sc.Dark {
		glow2 = secondary.Alpha(0.08 * k)
	}
	p.FillRadialGradient(r, ui.RadialGradient{
		Center: ui.Point{X: 0.18, Y: 0.34},
		Oklab:  true,
		Stops: []ui.GradientStop{
			{Color: glow2, At: 0.0},
			{Color: s.Transparent, At: 0.65},
		},
	}, 0)
}

// paintBackdropScrimsAt paints the exact 4 Oklab canvas-blending scrims into r
// (with topFadeFrac specifying the top fade height as a fraction of r.H, matching
// 104 / 680 on desktop).
func paintBackdropScrimsAt(p *ui.Painter, r ui.Rect, sc studio.Colors, ambient bool, topFadeFrac float32) {
	c := sc.Canvas

	// 0. Soft atmospheric canvas veil for poster-only ambient fallback mode.
	if ambient {
		veil := float32(0.24)
		if !sc.Dark {
			veil = 0.34
		}
		p.Fill(r, c.Alpha(veil), 0)
	}

	// 1. Top soft gradient into sc.Canvas for floating header clarity.
	topH := min(r.H, r.H*topFadeFrac)
	if topH > 0 {
		topAlpha := float32(0.46)
		if ambient {
			topAlpha = 0.54
		}
		if !sc.Dark {
			topAlpha = 0.56
			if ambient {
				topAlpha = 0.62
			}
		}
		p.FillGradient(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: topH}, ui.LinearGradient{
			Angle: 180,
			Oklab: true,
			Stops: []ui.GradientStop{
				{Color: c.Alpha(topAlpha), At: 0.0},
				{Color: c.Alpha(0.0), At: 1.0},
			},
		}, 0)
	}

	// 2. Left-to-right editorial fade directly into sc.Canvas.
	var lrStops []ui.GradientStop
	if sc.Dark {
		if ambient {
			lrStops = []ui.GradientStop{
				{Color: c.Alpha(0.48), At: 0.0},
				{Color: c.Alpha(0.84), At: 0.14},
				{Color: c.Alpha(0.88), At: 0.25},
				{Color: c.Alpha(0.56), At: 0.50},
				{Color: c.Alpha(0.18), At: 0.74},
				{Color: c.Alpha(0.06), At: 1.0},
			}
		} else {
			lrStops = []ui.GradientStop{
				{Color: c.Alpha(0.42), At: 0.0},
				{Color: c.Alpha(0.82), At: 0.14},
				{Color: c.Alpha(0.86), At: 0.24},
				{Color: c.Alpha(0.44), At: 0.48},
				{Color: c.Alpha(0.08), At: 0.72},
				{Color: c.Alpha(0.0), At: 1.0},
			}
		}
	} else if ambient {
		lrStops = []ui.GradientStop{
			{Color: c.Alpha(0.62), At: 0.0},
			{Color: c.Alpha(0.90), At: 0.14},
			{Color: c.Alpha(0.94), At: 0.26},
			{Color: c.Alpha(0.68), At: 0.50},
			{Color: c.Alpha(0.26), At: 0.74},
			{Color: c.Alpha(0.08), At: 1.0},
		}
	} else {
		lrStops = []ui.GradientStop{
			{Color: c.Alpha(0.56), At: 0.0},
			{Color: c.Alpha(0.88), At: 0.14},
			{Color: c.Alpha(0.92), At: 0.26},
			{Color: c.Alpha(0.58), At: 0.48},
			{Color: c.Alpha(0.12), At: 0.70},
			{Color: c.Alpha(0.0), At: 1.0},
		}
	}
	p.FillGradient(r, ui.LinearGradient{Angle: 90, Oklab: true, Stops: lrStops}, 0)

	// 3. Bottom gradient smoothly dissolving to 100% sc.Canvas (top 32%..100%).
	botTop := r.Y + r.H*0.32
	botH := r.Y + r.H - botTop
	if botH > 0 {
		var botStops []ui.GradientStop
		if ambient {
			botStops = []ui.GradientStop{
				{Color: c.Alpha(0.0), At: 0.0},
				{Color: c.Alpha(0.34), At: 0.36},
				{Color: c.Alpha(0.82), At: 0.68},
				{Color: c, At: 1.0},
			}
		} else {
			botStops = []ui.GradientStop{
				{Color: c.Alpha(0.0), At: 0.0},
				{Color: c.Alpha(0.26), At: 0.36},
				{Color: c.Alpha(0.76), At: 0.68},
				{Color: c, At: 1.0},
			}
		}
		p.FillGradient(ui.Rect{X: r.X, Y: botTop, W: r.W, H: botH}, ui.LinearGradient{
			Angle: 180,
			Oklab: true,
			Stops: botStops,
		}, 0)
	}
}

type detailMorphCardParams struct {
	colors           studio.Colors
	viewportW        float32
	viewportH        float32
	radius           float32
	artRadius        float32
	artY             float32
	artH             float32
	opacity          float32
	air              float32
	shadowY          float32
	shadowBlur       float32
	shadowAlphaDark  float32
	shadowAlphaLight float32
	ambientTitle     string
	showAmbientGlow  bool
	cardArtBmp       *ui.Bitmap
	backdropBmp      *ui.Bitmap
	ambientFallback  bool
	backdropScale    float32
	backdropAlpha    float32
	scrimAlpha       float32
	footerAlpha      float32
	footerTitle      string
	footerSub        string
	footerShapeWidth float32
}

type scrimCacheKey struct {
	dark    bool
	ambient bool
	canvas  s.Color
}

// detailMorphCardPainter caches:
//  1. The tiny two-pass mipmap blur canvas (16->32 px) for poster-only ambient wash.
//  2. A compact 512x272 pre-baked GPU canvas of the 4 Oklab canvas-blending scrims,
//     turning 4 overlapping full-screen (2560x1360) Oklab fragment shader passes
//     into 1 hardware bilinear texture sample with exact group opacity via Tint.
//  3. Single-line footer TextLayouts shaped once at the card's origin width.
type detailMorphCardPainter struct {
	lastAmbientSrc *ui.Bitmap
	cvSmall        *ui.Canvas
	cvSoft         *ui.Canvas

	scrimKey scrimCacheKey
	cvScrim  *ui.Canvas

	lastTitle      string
	lastTitleWidth float32
	titleLayout    *ui.TextLayout
	lastSub        string
	lastSubWidth   float32
	subLayout      *ui.TextLayout
}

func (m *detailMorphCardPainter) ambientSoftBitmap(p *ui.Painter, src *ui.Bitmap) *ui.Bitmap {
	if src == nil {
		return nil
	}
	if src != m.lastAmbientSrc || m.cvSoft == nil {
		m.lastAmbientSrc = src
		sw, sh := src.Size()
		w1, h1 := ambientBlurCanvasSize(sw, sh, 16)
		w2, h2 := ambientBlurCanvasSize(sw, sh, 32)
		m.cvSmall = ui.NewCanvas(w1, h1)
		m.cvSmall.Draw(p, func(cp *ui.Painter) {
			cp.ImageRegion(src, ui.Rect{}, ui.Rect{W: float32(w1), H: float32(h1)})
		})
		m.cvSoft = ui.NewCanvas(w2, h2)
		m.cvSoft.Draw(p, func(cp *ui.Painter) {
			cp.ImageRegion(m.cvSmall.Bitmap(), ui.Rect{}, ui.Rect{W: float32(w2), H: float32(h2)})
		})
	}
	return m.cvSoft.Bitmap()
}

func (m *detailMorphCardPainter) scrimBitmap(p *ui.Painter, sc studio.Colors, ambient bool) *ui.Bitmap {
	key := scrimCacheKey{dark: sc.Dark, ambient: ambient, canvas: sc.Canvas}
	if m.cvScrim == nil || m.scrimKey != key {
		m.scrimKey = key
		const sw, sh = 512, 272
		m.cvScrim = ui.NewCanvas(sw, sh)
		m.cvScrim.Draw(p, func(cp *ui.Painter) {
			paintBackdropScrimsAt(cp, ui.Rect{W: sw, H: sh}, sc, ambient, 104.0/welcomeBackdropStageHeight)
		})
	}
	return m.cvScrim.Bitmap()
}

func (m *detailMorphCardPainter) paint(p *ui.Painter, r ui.Rect, cfg detailMorphCardParams) {
	if r.W <= 0 || r.H <= 0 || cfg.opacity <= 0.001 {
		return
	}
	op := max(float32(0), min(float32(1), cfg.opacity))
	sc := cfg.colors
	rad := max(float32(0), cfg.radius)
	artRad := max(float32(0), cfg.artRadius)

	// Skip off-screen shadow/border once the expanding card already fills the viewport.
	airVisible := cfg.air > 0.01 &&
		(cfg.viewportW <= 0 || r.W < cfg.viewportW-0.5 || r.H < cfg.viewportH-0.5 || rad > 0.25)

	// 1. Airborne elevation shadow (outside any clip; pure GPU shadow shader).
	if airVisible && cfg.shadowBlur > 0.5 {
		shadowCol := s.RGBA(0, 0, 0, cfg.shadowAlphaDark*cfg.air*op)
		if !sc.Dark {
			shadowCol = s.RGBA(15, 23, 42, cfg.shadowAlphaLight*cfg.air*op)
		}
		p.Shadow(r, rad, 0, cfg.shadowY, cfg.shadowBlur, 0, shadowCol)
	}

	// 2. Opaque card canvas background (pure GPU rounded-rect shader, 0 clips).
	p.Fill(r, sc.Canvas.Alpha(op), rad)

	// 3. Artwork stage clipped by AT MOST ONE clip (analytic SDF when rounded,
	// hardware scissor when square — never nested, never transformed).
	artY := snapDIP(cfg.artY)
	artH := snapDIP(cfg.artH)
	if artH > 0 {
		artRect := ui.Rect{X: r.X, Y: r.Y + artY, W: r.W, H: artH}
		visTop := max(r.Y, artRect.Y)
		visBot := min(r.Y+r.H, artRect.Y+artRect.H)
		if visBot > visTop {
			visArt := ui.Rect{X: r.X, Y: visTop, W: r.W, H: visBot - visTop}
			clipR := artRad
			if clipR < 0.25 {
				clipR = 0
			}
			// Only paint the 3-gradient ambient glow fallback when no opaque bitmap
			// already covers 100% of artRect (saves 3 full-screen Oklab passes!).
			coveredOpaque := (cfg.cardArtBmp != nil && cfg.backdropAlpha < 0.999) ||
				(cfg.backdropBmp != nil && cfg.backdropAlpha >= 0.999)
			p.Clip(visArt, clipR, func() {
				if cfg.showAmbientGlow && !coveredOpaque {
					paintCinemaAmbientBackdrop(p, artRect, cfg.ambientTitle, sc, op)
				}
				if cfg.cardArtBmp != nil && cfg.backdropAlpha < 0.999 {
					bw, bh := cfg.cardArtBmp.Size()
					if bw > 0 && bh > 0 {
						p.ImageRegion(cfg.cardArtBmp, coverSrcRect(bw, bh, artRect), artRect, detailAlphaTint(op)...)
					}
				}
				if cfg.backdropBmp != nil && cfg.backdropAlpha > 0.001 {
					alpha := cfg.backdropAlpha * op
					scale := cfg.backdropScale
					if scale < 1 {
						scale = 1
					}
					if cfg.ambientFallback {
						if soft := m.ambientSoftBitmap(p, cfg.backdropBmp); soft != nil {
							sw, sh := soft.Size()
							bleed := ui.Rect{
								X: artRect.X - detailAmbientBlurBleed,
								Y: artRect.Y - detailAmbientBlurBleed,
								W: artRect.W + 2*detailAmbientBlurBleed,
								H: artRect.H + 2*detailAmbientBlurBleed,
							}
							src := zoomedCoverSrcRect(sw, sh, bleed, detailAmbientPosterScale*scale)
							p.ImageRegion(soft, src, bleed, detailAlphaTint(alpha)...)
						}
					} else {
						bw, bh := cfg.backdropBmp.Size()
						if bw > 0 && bh > 0 {
							src := zoomedCoverSrcRect(bw, bh, artRect, scale)
							p.ImageRegion(cfg.backdropBmp, src, artRect, detailAlphaTint(alpha)...)
						}
					}
				}
				if cfg.scrimAlpha > 0.001 {
					if scrimBmp := m.scrimBitmap(p, sc, cfg.ambientFallback); scrimBmp != nil {
						p.ImageRegion(scrimBmp, ui.Rect{}, artRect, detailAlphaTint(cfg.scrimAlpha*op)...)
					}
				}
			})
		}
	}

	// 4. Brief card title/subtitle footer (shaped once at fixed card width -> 0 text layouts/frame).
	if cfg.footerAlpha > 0.01 && cfg.footerTitle != "" && r.H > artH+12 {
		fa := max(float32(0), min(float32(1), cfg.footerAlpha)) * op
		shapeW := cfg.footerShapeWidth
		if shapeW <= 8 {
			shapeW = max(float32(8), r.W-4)
		}
		if m.titleLayout == nil || m.lastTitle != cfg.footerTitle || m.lastTitleWidth != shapeW {
			m.lastTitle = cfg.footerTitle
			m.lastTitleWidth = shapeW
			m.titleLayout = p.ShapeText(cfg.footerTitle, s.Of(
				s.FontSize(13.5),
				s.FontWeight(s.Semibold),
				s.SingleLine(true),
				s.Ellipsis("…"),
			), shapeW)
		}
		if cfg.footerSub != "" && (m.subLayout == nil || m.lastSub != cfg.footerSub || m.lastSubWidth != shapeW) {
			m.lastSub = cfg.footerSub
			m.lastSubWidth = shapeW
			m.subLayout = p.ShapeText(cfg.footerSub, s.Of(
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.SingleLine(true),
				s.Ellipsis("…"),
			), shapeW)
		}
		totalH := m.titleLayout.Height
		if cfg.footerSub != "" && m.subLayout != nil {
			totalH += 2 + m.subLayout.Height
		}
		fy := r.Y + r.H - 2 - totalH
		if fy < r.Y+artH+2 {
			fy = r.Y + artH + 2
		}
		p.Text(m.titleLayout, r.X+2, fy, sc.TextPrimary.Alpha(fa))
		if cfg.footerSub != "" && m.subLayout != nil {
			p.Text(m.subLayout, r.X+2, fy+m.titleLayout.Height+2, sc.TextSecondary.Alpha(fa))
		}
	}

	// 5. Airborne border (pure GPU rounded-border shader, 0 clips).
	if airVisible {
		borderCol := s.RGBA(255, 255, 255, 0.14*cfg.air*op)
		if !sc.Dark {
			borderCol = s.RGBA(15, 23, 42, 0.08*cfg.air*op)
		}
		p.Border(r, borderCol, 1, rad)
	}
}

// detailStageCacheEffect keeps Welcome Detail Stage cached in ONE GPU bitmap
// across its entire enter Y-glide + fade (even after Opacity hits 1.0 while
// s.Enter(s.Y(22)) / s.Enter(s.Y(36)) is still finishing) so it never drops
// to flat transformed painting (30+ ClassGeneral batches & 140 repaints/frame).
// When opacity is non-nil (card-morph staggered fade-in, Delay 85ms + Dur 220ms),
// PaintEffect applies opacity directly via ImageOptions.Tint without triggering
// s.Dynamic or dirtyPaint, then detaches cleanly (Effect(nil)) once settled.
type detailStageCacheEffect struct {
	opacity *ui.Animated
}

func (detailStageCacheEffect) EffectMargin() ui.Point { return ui.Point{} }

func (fx detailStageCacheEffect) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point) {
	if content == nil || box.W <= 0 || box.H <= 0 {
		return
	}
	alpha := float32(1)
	if fx.opacity != nil {
		alpha = max(float32(0), min(float32(1), fx.opacity.Peek()))
		if alpha <= 0.002 {
			return
		}
	}
	bw, bh := content.Size()
	src := ui.Rect{X: inset.X, Y: inset.Y, W: float32(bw) - inset.X, H: float32(bh) - inset.Y}
	p.ImageRegion(content, src, box, detailAlphaTint(alpha)...)
}

func attachTemporaryDetailStageCache(el ui.Element, opacity *ui.Animated, dur time.Duration) {
	if !el.Valid() || dur <= 0 {
		return
	}
	active := true
	el.Effect(detailStageCacheEffect{opacity: opacity})
	if opacity != nil {
		ui.Watch(opacity.Get, func(_, _ float32) {
			if active && el.Valid() {
				el.Repaint()
			}
		})
	}
	hold := ui.NewAnimated(float32(0), ui.Animation{Duration: dur, Ease: ui.Linear})
	hold.Set(1)
	detachIfReady := func() {
		if !active || !hold.Settled() {
			return
		}
		if opacity != nil && !opacity.Settled() {
			return
		}
		active = false
		if el.Valid() {
			el.Effect(nil)
		}
	}
	ui.Watch(hold.Settled, func(settled, _ bool) {
		if settled {
			detachIfReady()
		}
	})
	if opacity != nil {
		ui.Watch(opacity.Settled, func(settled, _ bool) {
			if settled {
				detachIfReady()
			}
		})
	}
}

// paintBrowseStageQuad draws a single-quad snapshot of Welcome Browse Stage
// at transition progress t in [0, 1] (0 = resting browse, 1 = fully receded).
func paintBrowseStageQuad(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point, t float32, fromCard bool) {
	if content == nil || box.W <= 0 || box.H <= 0 {
		return
	}
	t = max(float32(0), min(float32(1), t))
	scale := float32(1)
	alpha := float32(1)
	dy := float32(0)
	if fromCard {
		scale = 1 - 0.025*t
		alpha = 1 - 0.25*t
	} else {
		alpha = 1 - t
		dy = -10 * t
	}
	if alpha <= 0.002 {
		return
	}
	bw, bh := content.Size()
	src := ui.Rect{X: inset.X, Y: inset.Y, W: float32(bw) - inset.X, H: float32(bh) - inset.Y}
	dw := box.W * scale
	dh := box.H * scale
	dst := ui.Rect{
		X: box.X + (box.W-dw)*0.5,
		Y: box.Y + (box.H-dh)*0.5 + dy,
		W: dw,
		H: dh,
	}
	p.ImageRegion(content, src, dst, detailAlphaTint(alpha)...)
}

// browseStageMorphEffect composites Welcome Browse Stage as a SINGLE GPU
// textured quad during the 340ms spatial recede (scale 1.0->0.975, opacity
// 1.0->0.75) and 360ms return (or Y -10->0, opacity 0->1 when returning from a
// non-card Detail). Because Element.Effect renders the subtree ONCE at native
// 1x scale (p.xf.Set == false) into st.img and then draws 1 textured quad per
// frame, it eliminates:
//   - 30-41 CPU raster.ClipMask rasterizations per frame on scaled poster cards
//   - 350-515 element repaints per frame when a pulsing dot invalidates paintGroup
//   - 1,444-element destroy & rebuild (27.8ms hitch) on Detail open/close
//
// When onCapture is non-nil (Frame 0 of entering Detail), PaintEffect also
// blits the 1x bitmap into a standalone GPU canvas so Welcome Browse Stage can
// be marked Hidden(true) immediately after Frame 0 (matching ui.Show's
// flagExiting behavior for focus, hit-testing, accessibility, and tests) while
// the lightweight snapshot overlay finishes the 340ms recede at ~0.05ms/frame.
type browseStageMorphEffect struct {
	prog      *ui.Animated
	fromCard  func() bool
	onCapture func(p *ui.Painter, content *ui.Bitmap, inset ui.Point)
}

func (fx *browseStageMorphEffect) EffectMargin() ui.Point { return ui.Point{} }

func (fx *browseStageMorphEffect) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point) {
	if content == nil || box.W <= 0 || box.H <= 0 {
		return
	}
	if fx.onCapture != nil {
		fx.onCapture(p, content, inset)
	}
	paintBrowseStageQuad(p, box, content, inset, fx.prog.Peek(), fx.fromCard())
}

// renderBrowseStageHost mounts Welcome Browse Stage ONCE and keeps it alive
// across Detail open/close transitions via Element.Hidden + single-quad GPU
// snapshot handoff, matching the exact Apple spatial recede/return curve at
// ~0.05-0.1ms/frame while immediately hiding the browse subtree from focus,
// hit-testing, accessibility, and UI tests on Frame 0 of Detail entry.
func (w *WelcomeWindow) renderBrowseStageHost(
	isImmersiveDetail func() bool,
	extraStyle []s.Attr,
	children func(),
) {
	initialDetail := w.detailID.Peek() != ""
	initProg := float32(0)
	if initialDetail {
		initProg = 1
	}
	browseProg := ui.NewAnimated(initProg, ui.Animation{
		Duration: 340 * time.Millisecond,
		Ease:     ui.CubicBezier(0.32, 0.72, 0, 1),
	})
	browseHidden := ui.NewSignal(initialDetail)
	browseUnmounted := ui.NewSignal(initialDetail && w.isBigScreenPeek())
	snapVisible := ui.NewSignal(false)
	useScaleRecede := true
	effectActive := false

	var (
		snapCanvas              *ui.Canvas
		snapW, snapH            int
		snapInset               ui.Point
		snapCaptured            bool
		pendingHideAfterCapture bool
	)

	clearSnapshot := func() {
		snapVisible.Set(false)
		snapCanvas = nil
		snapW, snapH = 0, 0
		snapCaptured = false
		pendingHideAfterCapture = false
	}

	fx := &browseStageMorphEffect{
		prog:     browseProg,
		fromCard: func() bool { return useScaleRecede },
		onCapture: func(p *ui.Painter, content *ui.Bitmap, inset ui.Point) {
			if !pendingHideAfterCapture || snapCaptured || content == nil {
				return
			}
			bw, bh := content.Size()
			if bw <= 0 || bh <= 0 {
				return
			}
			if snapCanvas == nil || snapW != bw || snapH != bh {
				snapCanvas = ui.NewCanvas(bw, bh)
				snapW, snapH = bw, bh
			}
			full := ui.Rect{W: float32(bw), H: float32(bh)}
			snapCanvas.Draw(p, func(cp *ui.Painter) {
				cp.ImageRegion(content, full, full)
			})
			snapInset = inset
			snapCaptured = true
		},
	}

	styleAttrs := []s.Attr{
		s.Position(s.Absolute),
		s.ZIndex(1),
	}
	styleAttrs = append(styleAttrs, extraStyle...)

	var browseEl ui.Element
	var snapEl ui.Element
	setEffectActive := func(on bool) {
		if effectActive == on {
			return
		}
		effectActive = on
		if on {
			detailBrowseFreezeCount.Add(1)
			browseEl.Effect(fx)
		} else {
			browseEl.Effect(nil)
			detailBrowseFreezeCount.Add(-1)
		}
	}
	ui.OnCleanup(func() {
		if effectActive {
			effectActive = false
			detailBrowseFreezeCount.Add(-1)
		}
		snapCanvas = nil
	})

	browseEl = ui.Column().
		Role(ui.RoleNone).
		Label("Welcome Browse Stage").
		Hidden(browseHidden).
		PassThrough(isImmersiveDetail).
		IgnoreInput(isImmersiveDetail).
		AccessHidden(isImmersiveDetail).
		Style(styleAttrs...).
		Children(func() {
			// On Desktop/Mobile browseUnmounted stays false so the 1,400+ browse
			// elements stay mounted across Detail open/close. On BigScreen (TV),
			// Detail unmounts the browse subtree right after Frame 0's snapshot
			// capture so TV focus scope cleanup, tvSearchReturn remount, and
			// rankingReturn previews keep their exact lifecycle.
			ui.Show(func() bool { return !browseUnmounted.Get() }, children)
		})

	// Lightweight childless GPU quad overlay that plays Frames 1..N of the 340ms
	// browse recede while Welcome Browse Stage itself is already Hidden(true).
	snapEl = ui.Box().
		Role(ui.RoleNone).
		PassThrough(true).
		IgnoreInput(true).
		AccessHidden(true).
		Hidden(func() bool { return !snapVisible.Get() }).
		Style(styleAttrs...).
		Draw(func(p *ui.Painter, r ui.Rect) {
			if snapCanvas == nil {
				return
			}
			paintBrowseStageQuad(p, r, snapCanvas.Bitmap(), snapInset, browseProg.Peek(), useScaleRecede)
		})

	ui.AfterFrame(func() {
		if !pendingHideAfterCapture {
			return
		}
		pendingHideAfterCapture = false
		setEffectActive(false)
		if w.detailID.Peek() == "" {
			clearSnapshot()
			return
		}
		if w.detailSwipeDragX.Peek() <= 0 {
			browseHidden.Set(true)
			if w.isBigScreenPeek() {
				browseUnmounted.Set(true)
			}
		}
		if snapCaptured && !browseProg.Settled() {
			snapVisible.Set(true)
		} else {
			clearSnapshot()
		}
	})

	ui.Watch(isImmersiveDetail, func(inDetail, prev bool) {
		if inDetail == prev {
			return
		}
		if inDetail {
			// Entering Detail: capture a 1x GPU snapshot on Frame 0, then hide
			// Welcome Browse Stage immediately in AfterFrame and finish the
			// 340ms recede (scale 1->0.975, opacity 1->0.75) on snapEl.
			useScaleRecede = true
			snapVisible.Set(false)
			snapCaptured = false
			pendingHideAfterCapture = true
			browseHidden.Set(false)
			setEffectActive(true)
			browseProg.Animate(1, ui.Animation{
				Duration: 340 * time.Millisecond,
				Ease:     ui.CubicBezier(0.32, 0.72, 0, 1),
			})
			browseEl.Repaint()
			return
		}
		// Returning from Detail: drop any enter snapshot, unhide browseEl
		// immediately (0 elements rebuilt on Desktop/Mobile!) and spring
		// smoothly back into place (scale 0.975->1, opacity 0.75->1 for card
		// return, or Y -10->0, opacity 0->1 for non-card return).
		clearSnapshot()
		useScaleRecede = w.detailReturningTag.Peek() != "" || w.detailCoverTag.Peek() != ""
		browseUnmounted.Set(false)
		browseHidden.Set(false)
		setEffectActive(true)
		browseProg.Animate(0, ui.Animation{
			Spring: ui.SpringOptions{
				Duration:  360 * time.Millisecond,
				Bounce:    0,
				Precision: 0.004,
			},
		})
		browseEl.Repaint()
	})

	finishIfSettled := func() {
		if !browseProg.Settled() {
			return
		}
		if w.detailID.Peek() != "" {
			clearSnapshot()
			setEffectActive(false)
			if w.detailSwipeDragX.Peek() <= 0 {
				browseHidden.Set(true)
				if w.isBigScreenPeek() {
					browseUnmounted.Set(true)
				}
			}
		} else if browseProg.Peek() <= 0.005 {
			setEffectActive(false)
		}
	}

	// Drive single-quad updates without marking dirtyPaint on browse children.
	ui.Watch(browseProg.Get, func(_, _ float32) {
		if effectActive {
			browseEl.Repaint()
		} else if snapVisible.Peek() {
			snapEl.Repaint()
		}
		finishIfSettled()
	})
	ui.Watch(browseProg.Settled, func(settled, _ bool) {
		if settled {
			finishIfSettled()
		}
	})

	// When mobile left-edge swipe-back starts dragging Detail aside, immediately
	// unhide the kept-alive Browse Stage underneath with zero rebuild latency.
	ui.Watch(func() bool { return w.detailSwipeDragX.Get() > 0 }, func(dragging, _ bool) {
		if dragging {
			clearSnapshot()
			setEffectActive(false)
			browseProg.Jump(0)
			browseProg.Stop()
			browseUnmounted.Set(false)
			browseHidden.Set(false)
		} else if w.detailID.Peek() != "" && !effectActive && !snapVisible.Peek() && browseProg.Settled() {
			browseHidden.Set(true)
			if w.isBigScreenPeek() {
				browseUnmounted.Set(true)
			}
		}
	})
}
