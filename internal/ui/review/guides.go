package review

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ComputeAspectRect computes the exact centered rectangle inside a viewport (vpW x vpH)
// for a video of videoAspect, optionally constrained further by guideAspect (letterbox
// when guideAspect > videoAspect, pillarbox when guideAspect < videoAspect, including
// 9:16 vertical crop inside a 16:9 frame). Passing guideAspect <= 0 returns the fitted
// video rectangle itself.
func ComputeAspectRect(vpW, vpH, videoAspect, guideAspect float64) ui.Rect {
	if vpW <= 0 || vpH <= 0 || math.IsNaN(vpW) || math.IsNaN(vpH) {
		return ui.Rect{}
	}
	vpAspect := vpW / vpH
	if videoAspect <= 0 || math.IsNaN(videoAspect) || math.IsInf(videoAspect, 0) {
		videoAspect = vpAspect
	}

	// Step 1: fit video stage inside viewport.
	var vidX, vidY, vidW, vidH float64
	if videoAspect > vpAspect {
		vidW = vpW
		vidH = vpW / videoAspect
		vidX = 0
		vidY = (vpH - vidH) / 2
	} else {
		vidH = vpH
		vidW = vpH * videoAspect
		vidX = (vpW - vidW) / 2
		vidY = 0
	}

	if guideAspect <= 0 || math.IsNaN(guideAspect) || math.IsInf(guideAspect, 0) {
		return ui.Rect{
			X: float32(vidX),
			Y: float32(vidY),
			W: float32(vidW),
			H: float32(vidH),
		}
	}

	// Step 2: fit guide rectangle inside the fitted video rectangle.
	var gx, gy, gw, gh float64
	if guideAspect > videoAspect {
		// Letterbox (e.g., 2.39:1 inside 16:9)
		gw = vidW
		gh = vidW / guideAspect
		gx = vidX
		gy = vidY + (vidH-gh)/2
	} else {
		// Pillarbox / vertical crop (e.g., 9:16, 1:1, 4:3 inside 16:9)
		gh = vidH
		gw = vidH * guideAspect
		gx = vidX + (vidW-gw)/2
		gy = vidY
	}

	return ui.Rect{
		X: float32(gx),
		Y: float32(gy),
		W: float32(gw),
		H: float32(gh),
	}
}

func clampOpacity(v float32) float32 {
	if v <= 0 {
		return 0.5
	}
	if v > 1 {
		return 1
	}
	return v
}

func insetRectFraction(r ui.Rect, fraction float32) ui.Rect {
	dx := r.W * (1 - fraction) / 2
	dy := r.H * (1 - fraction) / 2
	return ui.Rect{
		X: r.X + dx,
		Y: r.Y + dy,
		W: max(float32(0), r.W-2*dx),
		H: max(float32(0), r.H-2*dy),
	}
}

func dashedRectPath(r ui.Rect, dash, gap float32) *ui.Path {
	var path ui.Path
	path.MoveTo(r.X, r.Y)
	path.LineTo(r.X+r.W, r.Y)
	path.LineTo(r.X+r.W, r.Y+r.H)
	path.LineTo(r.X, r.Y+r.H)
	path.Close()
	path.Dash(0, dash, gap)
	return &path
}

// RenderGuidesOverlay renders a non-destructive, input-transparent GPU vector overlay
// with aspect-ratio dimming masks, 9:16 vertical crop ticks, 90% Action Safe and 80%
// Title Safe dashed boxes, rule-of-thirds grid, and center crosshair.
func RenderGuidesOverlay(cfg ui.Reader[GuideConfig], videoAspect ui.Reader[float64]) ui.Element {
	canvas := ui.Box().
		Label("Studio Framing Guides").
		Role(ui.RoleNone).
		PassThrough(true).
		Style(
			s.Position(s.Absolute),
			s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
		)

	canvas.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 || cfg == nil {
			return
		}
		g := ui.Untrack(cfg.Get)
		if !g.Active() {
			return
		}
		va := 16.0 / 9.0
		if videoAspect != nil {
			if v := ui.Untrack(videoAspect.Get); v > 0 {
				va = v
			}
		}

		aspectRatio := g.Aspect.Ratio()
		box := ComputeAspectRect(float64(r.W), float64(r.H), va, aspectRatio)
		box.X += r.X
		box.Y += r.Y
		if box.W <= 0 || box.H <= 0 {
			return
		}

		// 1. Aspect mask dimming bars & crisp 1px guide border
		if aspectRatio > 0 {
			dim := s.RGBA(0, 0, 0, clampOpacity(g.DimOpacity))
			if box.Y > r.Y {
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: box.Y - r.Y}, dim, 0)
			}
			if bottom := box.Y + box.H; bottom < r.Y+r.H {
				p.Fill(ui.Rect{X: r.X, Y: bottom, W: r.W, H: (r.Y + r.H) - bottom}, dim, 0)
			}
			if box.X > r.X {
				p.Fill(ui.Rect{X: r.X, Y: box.Y, W: box.X - r.X, H: box.H}, dim, 0)
			}
			if right := box.X + box.W; right < r.X+r.W {
				p.Fill(ui.Rect{X: right, Y: box.Y, W: (r.X + r.W) - right, H: box.H}, dim, 0)
			}

			borderColor := s.RGBA(255, 255, 255, 0.68)
			if g.Aspect == GuideAspect916 {
				borderColor = DarkHUD.AccentCyan.Alpha(0.82)
			}
			p.Border(box, borderColor, 1, 0)

			// Corner registration ticks (especially crisp for 9:16 vertical crop)
			tick := min(float32(14), min(box.W, box.H)*0.12)
			tickColor := s.RGBA(255, 255, 255, 0.90)
			if g.Aspect == GuideAspect916 {
				tickColor = DarkHUD.AccentCyan
			}
			// Top-left
			p.Line(box.X, box.Y, box.X+tick, box.Y, 1.5, tickColor)
			p.Line(box.X, box.Y, box.X, box.Y+tick, 1.5, tickColor)
			// Top-right
			p.Line(box.X+box.W-tick, box.Y, box.X+box.W, box.Y, 1.5, tickColor)
			p.Line(box.X+box.W, box.Y, box.X+box.W, box.Y+tick, 1.5, tickColor)
			// Bottom-left
			p.Line(box.X, box.Y+box.H, box.X+tick, box.Y+box.H, 1.5, tickColor)
			p.Line(box.X, box.Y+box.H-tick, box.X, box.Y+box.H, 1.5, tickColor)
			// Bottom-right
			p.Line(box.X+box.W-tick, box.Y+box.H, box.X+box.W, box.Y+box.H, 1.5, tickColor)
			p.Line(box.X+box.W, box.Y+box.H-tick, box.X+box.W, box.Y+box.H, 1.5, tickColor)
		}

		// 2. 90% Action Safe dashed box
		if g.ActionSafe {
			actionRect := insetRectFraction(box, 0.90)
			p.StrokePath(dashedRectPath(actionRect, 6, 4), 1, s.RGBA(255, 255, 255, 0.45))
		}

		// 3. 80% Title Safe dashed box
		if g.TitleSafe {
			titleRect := insetRectFraction(box, 0.80)
			p.StrokePath(dashedRectPath(titleRect, 4, 4), 1, DarkHUD.AccentAmber.Alpha(0.55))
		}

		// 4. Rule-of-thirds grid
		if g.Thirds {
			gridColor := s.RGBA(255, 255, 255, 0.28)
			p.Line(box.X+box.W/3, box.Y, box.X+box.W/3, box.Y+box.H, 1, gridColor)
			p.Line(box.X+2*box.W/3, box.Y, box.X+2*box.W/3, box.Y+box.H, 1, gridColor)
			p.Line(box.X, box.Y+box.H/3, box.X+box.W, box.Y+box.H/3, 1, gridColor)
			p.Line(box.X, box.Y+2*box.H/3, box.X+box.W, box.Y+2*box.H/3, 1, gridColor)
		}

		// 5. Center crosshair reticle with open center gap
		if g.Crosshair {
			cx := box.X + box.W/2
			cy := box.Y + box.H/2
			arm := float32(14)
			gap := float32(4)
			crossColor := s.RGBA(255, 255, 255, 0.72)
			p.Line(cx-arm, cy, cx-gap, cy, 1.25, crossColor)
			p.Line(cx+gap, cy, cx+arm, cy, 1.25, crossColor)
			p.Line(cx, cy-arm, cx, cy-gap, 1.25, crossColor)
			p.Line(cx, cy+gap, cx, cy+arm, 1.25, crossColor)
		}
	})

	ui.Effect(func() {
		if cfg != nil {
			_ = cfg.Get()
		}
		if videoAspect != nil {
			_ = videoAspect.Get()
		}
		canvas.Repaint()
	})

	return canvas
}
