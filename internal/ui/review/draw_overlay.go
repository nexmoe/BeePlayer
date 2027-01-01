package review

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/review/store"
)

// DrawStrokePreset defines selectable normalized stroke widths for vector annotations.
type DrawStrokePreset struct {
	Label string
	Width float64 // normalized [0..1] relative to video width
}

// DefaultDrawStrokePresets lists thin, medium, and bold normalized stroke widths.
var DefaultDrawStrokePresets = []DrawStrokePreset{
	{Label: "S", Width: 0.0025},
	{Label: "M", Width: 0.0045},
	{Label: "L", Width: 0.0080},
}

// NormalizePoint maps a pointer coordinate (x, y) inside videoRect into clamped [0..1] store.Point.
func NormalizePoint(x, y float32, videoRect ui.Rect) store.Point {
	if videoRect.W <= 0 || videoRect.H <= 0 {
		return store.Point{}
	}
	nx := max(0.0, min(1.0, float64(x-videoRect.X)/float64(videoRect.W)))
	ny := max(0.0, min(1.0, float64(y-videoRect.Y)/float64(videoRect.H)))
	return store.Point{X: nx, Y: ny}
}

// DenormalizePoint maps a normalized [0..1] store.Point back into DIP coordinates in videoRect.
func DenormalizePoint(pt store.Point, videoRect ui.Rect) ui.Point {
	return ui.Point{
		X: videoRect.X + float32(pt.X)*videoRect.W,
		Y: videoRect.Y + float32(pt.Y)*videoRect.H,
	}
}

// ArrowheadPoints computes the 3 vertices of a filled triangular arrowhead pointing from a -> b
// in normalized [0..1] coordinates, matching export/report.go's arrowhead proportions.
func ArrowheadPoints(a, b store.Point, strokeWidth float64) [3]store.Point {
	dist := math.Hypot(b.X-a.X, b.Y-a.Y)
	if dist <= 1e-6 {
		return [3]store.Point{b, b, b}
	}
	dx := (b.X - a.X) / dist
	dy := (b.Y - a.Y) / dist
	size := min(dist, max(0.018, strokeWidth*4.2))
	baseX := b.X - dx*size
	baseY := b.Y - dy*size
	wing := size * 0.52
	return [3]store.Point{
		b,
		{X: baseX - dy*wing, Y: baseY + dx*wing},
		{X: baseX + dy*wing, Y: baseY - dx*wing},
	}
}

// PaintVectorDrawings paints a slice of normalized store.VectorDrawing shapes into videoRect.
func PaintVectorDrawings(p *ui.Painter, videoRect ui.Rect, drawings []store.VectorDrawing) {
	if videoRect.W <= 0 || videoRect.H <= 0 || len(drawings) == 0 {
		return
	}
	for _, d := range drawings {
		if len(d.Points) < 2 {
			continue
		}
		col := ParseHexColor(d.Color, DarkHUD.AccentRed)
		sw := float32(d.StrokeWidth) * videoRect.W
		if sw < 1.75 {
			sw = 1.75
		}

		switch d.Shape {
		case store.ShapePen:
			pts := make([][2]float32, len(d.Points))
			for i, pt := range d.Points {
				dp := DenormalizePoint(pt, videoRect)
				pts[i] = [2]float32{dp.X, dp.Y}
			}
			p.StrokePolyline(pts, sw, col)

		case store.ShapeArrow:
			a, b := d.Points[0], d.Points[len(d.Points)-1]
			pa := DenormalizePoint(a, videoRect)
			pb := DenormalizePoint(b, videoRect)
			p.Line(pa.X, pa.Y, pb.X, pb.Y, sw, col)

			head := ArrowheadPoints(a, b, d.StrokeWidth)
			h0 := DenormalizePoint(head[0], videoRect)
			h1 := DenormalizePoint(head[1], videoRect)
			h2 := DenormalizePoint(head[2], videoRect)
			var tri ui.Path
			tri.MoveTo(h0.X, h0.Y)
			tri.LineTo(h1.X, h1.Y)
			tri.LineTo(h2.X, h2.Y)
			tri.Close()
			p.FillPath(&tri, col)

		case store.ShapeRect:
			a, b := d.Points[0], d.Points[len(d.Points)-1]
			pa := DenormalizePoint(a, videoRect)
			pb := DenormalizePoint(b, videoRect)
			rect := ui.Rect{
				X: min(pa.X, pb.X),
				Y: min(pa.Y, pb.Y),
				W: float32(math.Abs(float64(pb.X - pa.X))),
				H: float32(math.Abs(float64(pb.Y - pa.Y))),
			}
			if rect.W > 0.5 && rect.H > 0.5 {
				p.Border(rect, col, sw, 2)
			}

		case store.ShapeEllipse:
			a, b := d.Points[0], d.Points[len(d.Points)-1]
			pa := DenormalizePoint(a, videoRect)
			pb := DenormalizePoint(b, videoRect)
			cx := (pa.X + pb.X) / 2
			cy := (pa.Y + pb.Y) / 2
			rx := float32(math.Abs(float64(pb.X-pa.X))) / 2
			ry := float32(math.Abs(float64(pb.Y-pa.Y))) / 2
			if rx > 0.5 && ry > 0.5 {
				const k = float32(0.5522847498)
				var ep ui.Path
				ep.MoveTo(cx+rx, cy)
				ep.CubeTo(cx+rx, cy+ry*k, cx+rx*k, cy+ry, cx, cy+ry)
				ep.CubeTo(cx-rx*k, cy+ry, cx-rx, cy+ry*k, cx-rx, cy)
				ep.CubeTo(cx-rx, cy-ry*k, cx-rx*k, cy-ry, cx, cy-ry)
				ep.CubeTo(cx+rx*k, cy-ry, cx+rx, cy-ry*k, cx+rx, cy)
				ep.Close()
				p.StrokePath(&ep, sw, col)
			}
		}
	}
}

// DrawController manages interactive frame annotation state reactively for RenderDrawOverlay.
type DrawController struct {
	State *ui.Signal[DrawState]
	Draft *ui.Signal[*store.VectorDrawing]
}

// NewDrawController creates a DrawController with pro review defaults.
func NewDrawController() *DrawController {
	return &DrawController{
		State: ui.NewSignalFunc(NewDrawState(), nil),
		Draft: ui.NewSignal[*store.VectorDrawing](nil),
	}
}

// SetActive toggles interactive drawing mode.
func (c *DrawController) SetActive(on bool) {
	st := c.State.Peek()
	st.Active = on
	c.State.Set(st)
	if !on {
		c.Draft.Set(nil)
	}
}

// SetTool selects the active drawing tool.
func (c *DrawController) SetTool(tool DrawTool) {
	st := c.State.Peek()
	st.Tool = tool
	c.State.Set(st)
}

// SetColor selects the active drawing stroke color hex string.
func (c *DrawController) SetColor(hex string) {
	st := c.State.Peek()
	st.Color = hex
	c.State.Set(st)
}

// SetStrokeWidth selects the normalized stroke width.
func (c *DrawController) SetStrokeWidth(w float64) {
	st := c.State.Peek()
	st.StrokeWidth = max(0.001, min(0.05, w))
	c.State.Set(st)
}

// Undo reverts the last stroke.
func (c *DrawController) Undo() bool {
	st := c.State.Peek()
	if !st.Undo() {
		return false
	}
	c.State.Set(st)
	return true
}

// Redo restores the last undone stroke.
func (c *DrawController) Redo() bool {
	st := c.State.Peek()
	if !st.Redo() {
		return false
	}
	c.State.Set(st)
	return true
}

// Clear clears all drawings on the current frame (undoable).
func (c *DrawController) Clear() {
	st := c.State.Peek()
	st.Clear()
	c.State.Set(st)
	c.Draft.Set(nil)
}

// ExportJSON returns the normalized []store.VectorDrawing JSON string.
func (c *DrawController) ExportJSON() (string, error) {
	return c.State.Peek().ToJSON()
}

// LoadJSON loads drawings from a store.Marker.DrawingJSON payload.
func (c *DrawController) LoadJSON(raw string) error {
	st := c.State.Peek()
	if err := st.LoadJSON(raw); err != nil {
		return err
	}
	c.State.Set(st)
	c.Draft.Set(nil)
	return nil
}

// RenderPassiveDrawings renders saved marker vector drawings passively over the video
// stage (input-transparent) when playback pauses on an annotated frame.
func RenderPassiveDrawings(drawings ui.Reader[[]store.VectorDrawing], videoAspect ui.Reader[float64]) ui.Element {
	canvas := ui.Box().
		Label("Studio Passive Annotations").
		Role(ui.RoleNone).
		PassThrough(true).
		Style(
			s.Position(s.Absolute),
			s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
		)

	canvas.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 || drawings == nil {
			return
		}
		items := ui.Untrack(drawings.Get)
		if len(items) == 0 {
			return
		}
		va := 16.0 / 9.0
		if videoAspect != nil {
			if v := ui.Untrack(videoAspect.Get); v > 0 {
				va = v
			}
		}
		videoRect := ComputeAspectRect(float64(r.W), float64(r.H), va, 0)
		videoRect.X += r.X
		videoRect.Y += r.Y
		PaintVectorDrawings(p, videoRect, items)
	})

	ui.Effect(func() {
		if drawings != nil {
			_ = drawings.Get()
		}
		if videoAspect != nil {
			_ = videoAspect.Get()
		}
		canvas.Repaint()
	})

	return canvas
}

// RenderDrawOverlay renders the interactive non-destructive vector drawing canvas
// and calibrated Dark-Room floating vector tool palette when drawing mode is active.
func RenderDrawOverlay(ctrl *DrawController, videoAspect ui.Reader[float64], onDone func()) {
	if ctrl == nil {
		return
	}
	ui.Show(func() bool {
		return ctrl.State.Get().Active
	}, func() {
		var canvas ui.Element

		getVideoRect := func(r ui.Rect) ui.Rect {
			va := 16.0 / 9.0
			if videoAspect != nil {
				if v := ui.Untrack(videoAspect.Get); v > 0 {
					va = v
				}
			}
			vr := ComputeAspectRect(float64(r.W), float64(r.H), va, 0)
			vr.X += r.X
			vr.Y += r.Y
			return vr
		}

		ui.Box().
			Label("Studio Draw Overlay").
			Style(
				s.Position(s.Absolute),
				s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
			).Children(func() {
			canvas = ui.Box().
				Label("Studio Draw Canvas").
				Style(
					s.Position(s.Absolute),
					s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
					s.Cursor(s.CursorCrosshair),
				).
				OnPointer(func(ev ui.PointerEvent) {
					bounds := canvas.Bounds()
					if bounds.W <= 0 || bounds.H <= 0 {
						return
					}
					vr := getVideoRect(ui.Rect{X: 0, Y: 0, W: bounds.W, H: bounds.H})
					pt := NormalizePoint(ev.X, ev.Y, vr)
					st := ctrl.State.Peek()

					switch ev.Kind {
					case ui.PointerPress:
						if ev.Button != 0 {
							return
						}
						draft := &store.VectorDrawing{
							Shape:       st.Tool.Shape(),
							Points:      []store.Point{pt, pt},
							Color:       st.Color,
							StrokeWidth: st.StrokeWidth,
						}
						ctrl.Draft.Set(draft)
						canvas.Repaint()

					case ui.PointerMove:
						draft := ctrl.Draft.Peek()
						if draft == nil {
							return
						}
						cp := *draft
						cp.Points = append([]store.Point(nil), draft.Points...)
						if cp.Shape == store.ShapePen {
							last := cp.Points[len(cp.Points)-1]
							if math.Hypot(pt.X-last.X, pt.Y-last.Y) >= 0.002 {
								cp.Points = append(cp.Points, pt)
							}
						} else {
							cp.Points[1] = pt
						}
						ctrl.Draft.Set(&cp)
						canvas.Repaint()

					case ui.PointerRelease, ui.PointerCancel:
						draft := ctrl.Draft.Peek()
						if draft == nil {
							return
						}
						ctrl.Draft.Set(nil)
						if ev.Kind == ui.PointerRelease && len(draft.Points) >= 2 {
							a, b := draft.Points[0], draft.Points[len(draft.Points)-1]
							if len(draft.Points) > 2 || math.Hypot(b.X-a.X, b.Y-a.Y) >= 0.003 {
								next := ctrl.State.Peek()
								next.Commit(*draft)
								ctrl.State.Set(next)
							}
						}
						canvas.Repaint()
					}
				})

			canvas.Draw(func(p *ui.Painter, r ui.Rect) {
				if r.W <= 0 || r.H <= 0 {
					return
				}
				vr := getVideoRect(r)
				st := ctrl.State.Peek()
				PaintVectorDrawings(p, vr, st.Drawings)
				if draft := ctrl.Draft.Peek(); draft != nil {
					PaintVectorDrawings(p, vr, []store.VectorDrawing{*draft})
				}
			})

			ui.Effect(func() {
				_ = ctrl.State.Get()
				_ = ctrl.Draft.Get()
				if videoAspect != nil {
					_ = videoAspect.Get()
				}
				canvas.Repaint()
			})

			// Floating top-center Drawing Tool Palette (cleanly below 40px Top Bar)
			ui.Row().
				Style(
					s.Position(s.Absolute),
					s.Left(0),
					s.Right(0),
					s.Top(52),
					s.Justify(s.Center),
				).Children(func() {
				ui.Row().
					Label("Studio Draw Toolbar").
					Style(
						s.Padding(5, 8),
						s.Radius(8),
						s.BorderWidth(1),
						s.Background(DarkHUD.SurfaceObsidian),
						s.BorderColor(DarkHUD.BorderSubtle),
						s.Shadow(s.BoxShadow{Y: 10, Blur: 26, Color: DarkHUD.Shadow}),
						s.Align(s.Center),
						s.Gap(6),
					).Children(func() {
					// Tool buttons with crisp vector icons
					type toolSpec struct {
						tool    DrawTool
						ariaLbl string
						i18nKey string
						icon    string
					}
					tools := []toolSpec{
						{DrawToolPen, "Pen", "review.draw.pen", "draw"},
						{DrawToolArrow, "Arrow", "review.draw.arrow", "tool-arrow"},
						{DrawToolRect, "Rect", "review.draw.rectangle", "tool-rect"},
						{DrawToolEllipse, "Ellipse", "review.draw.ellipse", "tool-ellipse"},
					}
					ui.Row().
						Style(
							s.Padding(2),
							s.Radius(6),
							s.Background(DarkHUD.WellBg),
							s.BorderWidth(1),
							s.BorderColor(DarkHUD.BorderHairline),
							s.Gap(2),
						).Children(func() {
						for _, spec := range tools {
							ts := spec
							ui.ButtonBase().
								Label("Draw Tool " + ts.ariaLbl).
								Tooltip(revT(ts.i18nKey, ts.ariaLbl)).
								OnClick(func() { ctrl.SetTool(ts.tool) }).
								Style(s.Dynamic(func() s.Attr {
									active := ctrl.State.Get().Tool == ts.tool
									if active {
										return s.Of(HUDPillStyle(true, DarkHUD.AccentAmber), s.Height(22), s.Width(26), s.Padding(0), s.Radius(4), s.TextColor(DarkHUD.AccentAmber))
									}
									return s.Of(HUDNeutralPillStyle(false), s.Height(22), s.Width(26), s.Padding(0), s.Radius(4))
								})).Children(func() { revIconInherit(ts.icon, 13.5) })
						}
					})

					toolbarDivider()

					// 6 high-contrast pro color swatches
					ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
						for _, hexColor := range DrawColorSwatches {
							hx := hexColor
							swatchCol := s.Hex(hx)
							ui.ButtonBase().
								Label("Draw Color "+hx).
								OnClick(func() { ctrl.SetColor(hx) }).
								Style(
									s.Width(16),
									s.Height(16),
									s.Radius(8),
									s.Background(swatchCol),
									s.Cursor(s.CursorPointer),
									s.Dynamic(func() s.Attr {
										if ctrl.State.Get().Color == hx {
											return s.Of(s.BorderWidth(2), s.BorderColor(s.Hex("#FFFFFF")))
										}
										return s.Of(s.BorderWidth(1), s.BorderColor(s.RGBA(255, 255, 255, 0.25)))
									}),
								)
						}
					})

					toolbarDivider()

					// Stroke width presets (S / M / L)
					ui.Row().Style(s.Align(s.Center), s.Gap(2)).Children(func() {
						for _, preset := range DefaultDrawStrokePresets {
							pr := preset
							ui.ButtonBase().
								Label("Draw Stroke " + pr.Label).
								Tooltip(revT("review.draw.strokeWidth", "Stroke width") + " " + pr.Label).
								OnClick(func() { ctrl.SetStrokeWidth(pr.Width) }).
								Style(s.Dynamic(func() s.Attr {
									active := math.Abs(ctrl.State.Get().StrokeWidth-pr.Width) < 0.001
									return s.Of(HUDNeutralPillStyle(active), s.Height(22), s.Width(22), s.Padding(0))
								})).Children(func() {
								ui.Text(pr.Label).Style(MonoMetricStyle(10, DarkHUD.TextPrimary))
							})
						}
					})

					toolbarDivider()

					// Undo / Redo / Clear / Done
					ui.ButtonBase().
						Label("Draw Undo").
						Tooltip(revT("review.draw.undo", "Undo stroke")).
						OnClick(func() { ctrl.Undo() }).
						Style(HUDNeutralPillStyle(false), s.Height(24), s.Width(24), s.Padding(0)).
						Children(func() { revIconInherit("undo", 13) })

					ui.ButtonBase().
						Label("Draw Redo").
						Tooltip(revT("review.draw.redo", "Redo stroke")).
						OnClick(func() { ctrl.Redo() }).
						Style(HUDNeutralPillStyle(false), s.Height(24), s.Width(24), s.Padding(0)).
						Children(func() { revIconInherit("redo", 13) })

					ui.ButtonBase().
						Label("Draw Clear").
						Tooltip(revT("review.draw.clear", "Clear drawing")).
						OnClick(func() { ctrl.Clear() }).
						Style(HUDNeutralPillStyle(false), s.Height(24), s.Width(24), s.Padding(0), s.TextColor(DarkHUD.AccentRed)).
						Children(func() { revIconInherit("trash", 13) })

					ui.ButtonBase().
						Label("Draw Done").
						OnClick(func() {
							ctrl.SetActive(false)
							if onDone != nil {
								onDone()
							}
						}).
						Style(
							s.Height(24),
							s.Padding(0, 10),
							s.Radius(5),
							s.Background(DarkHUD.AccentBrand),
							s.Hover(s.Background(s.Hex("#2563EB"))),
							s.Cursor(s.CursorPointer),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Gap(4),
						).Children(func() {
						revIcon("check", 12, s.Hex("#FFFFFF"))
						ui.Text(i18n.T("review.draw.done")).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")))
					})
				})
			})
		})
	})
}
