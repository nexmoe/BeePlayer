package mainwin

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// CropAspectPresets lists IINA's interactive crop aspect ratio presets.
var CropAspectPresets = []string{"4:3", "16:9", "16:10", "2.35:1", "Free"}

// CropHandle identifies which edge, corner, or interior of the crop box is being dragged.
type CropHandle uint8

const (
	CropHandleNone CropHandle = iota
	CropHandleMove
	CropHandleTop
	CropHandleBottom
	CropHandleLeft
	CropHandleRight
	CropHandleTopLeft
	CropHandleTopRight
	CropHandleBottomLeft
	CropHandleBottomRight
)

// CropState tracks the active interactive crop rectangle in normalized [0..1] video coordinates.
type CropState struct {
	X, Y, W, H  float64 // normalized [0..1] within the video display frame
	VideoW      int     // original video pixel width
	VideoH      int     // original video pixel height
	PresetLabel string  // active aspect preset label ("Free", "16:9", etc.)
}

func defaultCropState(videoW, videoH int) CropState {
	if videoW <= 0 {
		videoW = 1920
	}
	if videoH <= 0 {
		videoH = 1080
	}
	return CropState{
		X: 0, Y: 0, W: 1, H: 1,
		VideoW:      videoW,
		VideoH:      videoH,
		PresetLabel: "Free",
	}
}

// PixelRect returns the crop rectangle in video source pixels.
func (cs CropState) PixelRect() (x, y, w, h int) {
	vw := max(1, cs.VideoW)
	vh := max(1, cs.VideoH)
	x = int(math.Round(clamp01(cs.X) * float64(vw)))
	y = int(math.Round(clamp01(cs.Y) * float64(vh)))
	w = max(1, int(math.Round(clamp01(cs.W)*float64(vw))))
	h = max(1, int(math.Round(clamp01(cs.H)*float64(vh))))
	if x+w > vw {
		w = max(1, vw-x)
	}
	if y+h > vh {
		h = max(1, vh-y)
	}
	return x, y, w, h
}

// MPVCropString formats the crop rectangle for mpv's `video-crop` property (`WxH+X+Y`),
// returning `""` when the entire video frame is selected (clears crop).
func (cs CropState) MPVCropString() string {
	x, y, w, h := cs.PixelRect()
	vw := max(1, cs.VideoW)
	vh := max(1, cs.VideoH)
	if x <= 0 && y <= 0 && w >= vw && h >= vh {
		return ""
	}
	return fmt.Sprintf("%dx%d+%d+%d", w, h, x, y)
}

// ReadableLabel formats the pixel summary shown in the bottom interactive crop bar.
func (cs CropState) ReadableLabel() string {
	x, y, w, h := cs.PixelRect()
	return fmt.Sprintf("(%d, %d)  %d×%d", x, y, w, h)
}

// ApplyCropPreset centers the largest rectangle matching the given preset label inside the video.
func ApplyCropPreset(cs CropState, label string) CropState {
	cs.PresetLabel = label
	if label == "Free" {
		cs.X, cs.Y, cs.W, cs.H = 0, 0, 1, 1
		return cs
	}
	aspect, ok := model.ParseAspect(label)
	if !ok || aspect.Value() <= 0 {
		return cs
	}
	vw := float64(max(1, cs.VideoW))
	vh := float64(max(1, cs.VideoH))
	videoAspect := vw / vh
	target := aspect.Value()

	if target > videoAspect {
		// Fit width, shrink height
		cs.W = 1
		cs.H = clamp01(videoAspect / target)
		cs.X = 0
		cs.Y = (1 - cs.H) / 2
	} else {
		// Fit height, shrink width
		cs.H = 1
		cs.W = clamp01(target / videoAspect)
		cs.Y = 0
		cs.X = (1 - cs.W) / 2
	}
	return cs
}

// HitTestCropHandle tests pointer coordinates (px, py) against the screen-space crop box.
func HitTestCropHandle(px, py float32, box ui.Rect, margin float32) CropHandle {
	nearL := float32(math.Abs(float64(px-box.X))) <= margin
	nearR := float32(math.Abs(float64(px-(box.X+box.W)))) <= margin
	nearT := float32(math.Abs(float64(py-box.Y))) <= margin
	nearB := float32(math.Abs(float64(py-(box.Y+box.H)))) <= margin
	inX := px >= box.X-margin && px <= box.X+box.W+margin
	inY := py >= box.Y-margin && py <= box.Y+box.H+margin

	switch {
	case nearT && nearL:
		return CropHandleTopLeft
	case nearT && nearR:
		return CropHandleTopRight
	case nearB && nearL:
		return CropHandleBottomLeft
	case nearB && nearR:
		return CropHandleBottomRight
	case nearT && inX:
		return CropHandleTop
	case nearB && inX:
		return CropHandleBottom
	case nearL && inY:
		return CropHandleLeft
	case nearR && inY:
		return CropHandleRight
	case px >= box.X && px <= box.X+box.W && py >= box.Y && py <= box.Y+box.H:
		return CropHandleMove
	default:
		return CropHandleNone
	}
}

// DragCropState applies a normalized drag delta (dx, dy) to start according to handle,
// keeping the crop box clamped inside [0..1] with a minimum size of 5%.
func DragCropState(start CropState, handle CropHandle, dx, dy float64) CropState {
	const minSize = 0.05
	next := start
	next.PresetLabel = "Free"

	x0, y0 := start.X, start.Y
	x1, y1 := start.X+start.W, start.Y+start.H

	switch handle {
	case CropHandleMove:
		nx := max(0.0, min(1.0-start.W, start.X+dx))
		ny := max(0.0, min(1.0-start.H, start.Y+dy))
		next.X, next.Y = nx, ny
		return next
	case CropHandleLeft:
		x0 = max(0.0, min(x1-minSize, x0+dx))
	case CropHandleRight:
		x1 = min(1.0, max(x0+minSize, x1+dx))
	case CropHandleTop:
		y0 = max(0.0, min(y1-minSize, y0+dy))
	case CropHandleBottom:
		y1 = min(1.0, max(y0+minSize, y1+dy))
	case CropHandleTopLeft:
		x0 = max(0.0, min(x1-minSize, x0+dx))
		y0 = max(0.0, min(y1-minSize, y0+dy))
	case CropHandleTopRight:
		x1 = min(1.0, max(x0+minSize, x1+dx))
		y0 = max(0.0, min(y1-minSize, y0+dy))
	case CropHandleBottomLeft:
		x0 = max(0.0, min(x1-minSize, x0+dx))
		y1 = min(1.0, max(y0+minSize, y1+dy))
	case CropHandleBottomRight:
		x1 = min(1.0, max(x0+minSize, x1+dx))
		y1 = min(1.0, max(y0+minSize, y1+dy))
	default:
		return start
	}

	next.X = x0
	next.Y = y0
	next.W = max(minSize, x1-x0)
	next.H = max(minSize, y1-y0)
	return next
}

// EnterInteractiveCrop activates IINA's interactive crop mode: pauses playback,
// hides normal OSC/titlebar controls, and shows the draggable crop overlay.
func (w *MainWindow) EnterInteractiveCrop() {
	if w.cropActiveSig.Peek() {
		return
	}
	w.cancelArrowHold(true)
	snap := w.snapSig.Peek()
	w.wasPausedBeforeOp = snap.State == model.StatePaused
	if w.core != nil && !w.wasPausedBeforeOp {
		_ = w.core.Pause()
	}
	w.dispatch(func() {
		w.cancelControlsAutoHide()
		w.cancelPendingSingleClick()
		w.clearRecentSingleClick()
		w.clearThumbnailPeek()
		w.controlsVisible.Set(false)
		w.cropStateSig.Set(defaultCropState(snap.VideoWidth, snap.VideoHeight))
		w.cropActiveSig.Set(true)
	})
}

// ExitInteractiveCrop exits interactive crop mode. When apply is true, it commits the
// chosen crop rectangle via core.SetCrop(...), then restores previous play/pause state.
func (w *MainWindow) ExitInteractiveCrop(apply bool) {
	if !w.cropActiveSig.Peek() {
		return
	}
	cropStr := ""
	if apply {
		cropStr = w.cropStateSig.Peek().MPVCropString()
	}
	w.dispatch(func() {
		w.cropActiveSig.Set(false)
		w.controlsVisible.Set(true)
		w.scheduleControlsAutoHide()
	})
	if apply && w.core != nil {
		_ = w.core.SetCrop(cropStr)
	}
	if w.core != nil && !w.wasPausedBeforeOp {
		_ = w.core.Resume()
	}
}

func computeVideoStageRect(area ui.Rect, videoW, videoH int) ui.Rect {
	if area.W <= 0 || area.H <= 0 {
		return ui.Rect{}
	}
	if videoW <= 0 || videoH <= 0 {
		return area
	}
	va := float32(videoW) / float32(videoH)
	aa := area.W / area.H
	if va > aa {
		h := area.W / va
		return ui.Rect{X: area.X, Y: area.Y + (area.H-h)/2, W: area.W, H: h}
	}
	w := area.H * va
	return ui.Rect{X: area.X + (area.W-w)/2, Y: area.Y, W: w, H: area.H}
}

func (w *MainWindow) renderInteractiveCropOverlay(winSize ui.Reader[ui.Size]) {
	const bottomBarH = float32(60)

	activeHandle := CropHandleNone
	var dragStartPt ui.Point
	var dragStartState CropState
	var stageEl ui.Element

	ui.Column().
		Label("Interactive Crop Mode").
		Style(s.Of(
			s.Position(s.Absolute),
			s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
		)).
		Children(func() {
			// Upper interactive crop canvas
			stageEl = ui.Box().
				Label("Crop Region").
				Style(s.Of(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorCrosshair))).
				OnPointer(func(ev ui.PointerEvent) {
					bounds := stageEl.Bounds()
					cs := w.cropStateSig.Peek()
					videoRect := computeVideoStageRect(ui.Rect{X: 0, Y: 0, W: bounds.W, H: bounds.H}, cs.VideoW, cs.VideoH)
					if videoRect.W <= 0 || videoRect.H <= 0 {
						return
					}
					cropBox := ui.Rect{
						X: videoRect.X + float32(cs.X)*videoRect.W,
						Y: videoRect.Y + float32(cs.Y)*videoRect.H,
						W: float32(cs.W) * videoRect.W,
						H: float32(cs.H) * videoRect.H,
					}

					switch ev.Kind {
					case ui.PointerPress:
						if ev.Button != 0 {
							return
						}
						h := HitTestCropHandle(ev.X, ev.Y, cropBox, 12)
						if h == CropHandleNone {
							return
						}
						activeHandle = h
						dragStartPt = ui.Point{X: ev.X, Y: ev.Y}
						dragStartState = cs

					case ui.PointerMove:
						if activeHandle == CropHandleNone {
							return
						}
						dx := float64(ev.X-dragStartPt.X) / float64(videoRect.W)
						dy := float64(ev.Y-dragStartPt.Y) / float64(videoRect.H)
						w.cropStateSig.Set(DragCropState(dragStartState, activeHandle, dx, dy))
						stageEl.Repaint()

					case ui.PointerRelease, ui.PointerCancel:
						activeHandle = CropHandleNone
					}
				})

			stageEl.Draw(func(p *ui.Painter, r ui.Rect) {
				if r.W <= 0 || r.H <= 0 {
					return
				}
				cs := w.cropStateSig.Peek()
				pal := ui.Untrack(w.palette)
				videoRect := computeVideoStageRect(r, cs.VideoW, cs.VideoH)
				box := ui.Rect{
					X: videoRect.X + float32(cs.X)*videoRect.W,
					Y: videoRect.Y + float32(cs.Y)*videoRect.H,
					W: float32(cs.W) * videoRect.W,
					H: float32(cs.H) * videoRect.H,
				}

				// Dim outside crop rectangle using 4 surrounding bands
				dim := s.RGBA(0, 0, 0, 0.58)
				if box.Y > r.Y {
					p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: box.Y - r.Y}, dim, 0)
				}
				if box.Y+box.H < r.Y+r.H {
					p.Fill(ui.Rect{X: r.X, Y: box.Y + box.H, W: r.W, H: (r.Y + r.H) - (box.Y + box.H)}, dim, 0)
				}
				if box.X > r.X {
					p.Fill(ui.Rect{X: r.X, Y: box.Y, W: box.X - r.X, H: box.H}, dim, 0)
				}
				if box.X+box.W < r.X+r.W {
					p.Fill(ui.Rect{X: box.X + box.W, Y: box.Y, W: (r.X + r.W) - (box.X + box.W), H: box.H}, dim, 0)
				}

				// Rule-of-thirds guides
				guideColor := s.RGBA(255, 255, 255, 0.28)
				p.Line(box.X+box.W/3, box.Y, box.X+box.W/3, box.Y+box.H, 1, guideColor)
				p.Line(box.X+2*box.W/3, box.Y, box.X+2*box.W/3, box.Y+box.H, 1, guideColor)
				p.Line(box.X, box.Y+box.H/3, box.X+box.W, box.Y+box.H/3, 1, guideColor)
				p.Line(box.X, box.Y+2*box.H/3, box.X+box.W, box.Y+2*box.H/3, 1, guideColor)

				// Accent border around crop rectangle
				p.Border(box, pal.Accent, 2, 0)

				// 8 draggable handle dots (4 corners + 4 edge midpoints)
				const hs = float32(8)
				handles := [8]ui.Point{
					{X: box.X, Y: box.Y},
					{X: box.X + box.W/2, Y: box.Y},
					{X: box.X + box.W, Y: box.Y},
					{X: box.X + box.W, Y: box.Y + box.H/2},
					{X: box.X + box.W, Y: box.Y + box.H},
					{X: box.X + box.W/2, Y: box.Y + box.H},
					{X: box.X, Y: box.Y + box.H},
					{X: box.X, Y: box.Y + box.H/2},
				}
				for _, pt := range handles {
					hr := ui.Rect{X: pt.X - hs/2, Y: pt.Y - hs/2, W: hs, H: hs}
					p.Fill(hr, s.RGB(255, 255, 255), hs/2)
					p.Border(hr, pal.Accent, 1.5, hs/2)
				}
			})

			ui.Effect(func() {
				_ = w.cropStateSig.Get()
				_ = winSize.Get()
				stageEl.Repaint()
			})

			// Bottom Apply / Cancel + Aspect Ratio Preset bar:
			//   - Desktop (>= 640 DIP): single-row 60px bar (Readout | Presets | Cancel & Apply).
			//   - Narrow (< 640 DIP): clean 2-row responsive bar (Wrapping Presets row + Readout / Actions row)
			//     so presets and action buttons never clip off-screen on narrow mobile widths.
			safeArea := ui.Current().SafeArea()
			compactCropBar := ui.NewMemo(func() bool {
				ww := winSize.Get().Width
				return ww > 0 && ww < 640
			})

			renderReadout := func() {
				ui.Text(func() string {
					return w.cropStateSig.Get().ReadableLabel()
				}).Style(s.Dynamic(func() s.Attr {
					attrs := []s.Attr{
						s.FontSize(12),
						s.FontFeatures("tnum"),
						s.TextColor(w.palette().TextSecondary),
						s.SingleLine(true),
						s.Ellipsis("…"),
					}
					if compactCropBar.Get() {
						attrs = append(attrs, s.Grow(1), s.Shrink(1), s.MinWidth(0))
					} else {
						attrs = append(attrs, s.NoWrap(true))
					}
					return s.Of(attrs...)
				}))
			}

			renderPresets := func(wrap bool) {
				rowAttrs := []s.Attr{s.Align(s.Center), s.Gap(4)}
				if wrap {
					rowAttrs = append(rowAttrs, s.Width(s.Fill), s.Wrap(true), s.Justify(s.Center))
				}
				ui.Row().Style(s.Of(rowAttrs...)).Children(func() {
					for _, preset := range CropAspectPresets {
						label := preset
						displayLabel := label
						if label == "Free" {
							displayLabel = i18n.T("osc.crop.free")
						}
						ui.ButtonBase().
							Label(i18n.Tf("osc.crop.namedField", map[string]any{"field": displayLabel})).
							Style(s.Dynamic(func() s.Attr {
								pal := w.palette()
								active := w.cropStateSig.Get().PresetLabel == label
								bg := pal.ControlBg
								fg := pal.TextPrimary
								if active {
									bg = pal.Accent
									fg = pal.AccentText
								}
								padV, padH := float32(5), float32(10)
								if wrap {
									padV, padH = 4, 9
								}
								return s.Of(
									s.Padding(padV, padH),
									s.Radius(6),
									s.NoShrink(true),
									s.Background(bg),
									s.Hover(s.Background(pal.ControlHoverBg)),
									s.TextColor(fg),
									s.FontSize(12),
									s.FontWeight(s.Medium),
									s.Cursor(s.CursorPointer),
								)
							})).
							OnClick(func() {
								w.cropStateSig.Set(ApplyCropPreset(w.cropStateSig.Peek(), label))
							}).
							Children(func() {
								ui.Text(displayLabel).Style(s.NoWrap(true))
							})
					}
				})
			}

			renderActions := func(compact bool) {
				gap := float32(8)
				padH := float32(14)
				if compact {
					gap = 6
					padH = 12
				}
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(gap), s.NoShrink(true))).Children(func() {
					ui.ButtonBase().
						Label(i18n.T("osc.crop.cancel")).
						Style(s.Dynamic(func() s.Attr {
							pal := w.palette()
							return s.Of(
								s.Padding(6, padH),
								s.Radius(6),
								s.NoShrink(true),
								s.Background(pal.ControlBg),
								s.Hover(s.Background(pal.ControlHoverBg)),
								s.TextColor(pal.TextPrimary),
								s.FontSize(12.5),
								s.FontWeight(s.Medium),
								s.Cursor(s.CursorPointer),
							)
						})).
						OnClick(func() { w.ExitInteractiveCrop(false) }).
						Children(func() { ui.Text(i18n.T("common.cancel")).Style(s.NoWrap(true)) })

					ui.ButtonBase().
						Label(i18n.T("osc.crop.apply")).
						Style(s.Dynamic(func() s.Attr {
							pal := w.palette()
							return s.Of(
								s.Padding(6, padH),
								s.Radius(6),
								s.NoShrink(true),
								s.Background(pal.Accent),
								s.TextColor(pal.AccentText),
								s.FontSize(12.5),
								s.FontWeight(s.Semibold),
								s.Cursor(s.CursorPointer),
							)
						})).
						OnClick(func() { w.ExitInteractiveCrop(true) }).
						Children(func() { ui.Text(i18n.T("common.apply")).Style(s.NoWrap(true)) })
				})
			}

			ui.Show(compactCropBar.Get, func() {
				ui.Column().
					Label("Interactive Crop Controls").
					Style(s.Dynamic(func() s.Attr {
						pal := w.palette()
						bottomSafe := max(float32(0), safeArea.Get().Bottom)
						return s.Of(
							s.Width(s.Fill),
							s.NoShrink(true),
							s.Padding(8, 12, 8+bottomSafe, 12),
							s.Gap(8),
							s.Align(s.Stretch),
							s.BorderWidth(1, 0, 0, 0),
							s.BorderColor(pal.BorderSubtle),
						)
					})).
					MaterialFunc(func() ui.Material {
						pal := w.palette()
						return theme.SurfaceMaterial(true, false, pal.GlassTint)
					}).
					Children(func() {
						renderPresets(true)
						ui.Row().
							Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8))).
							Children(func() {
								renderReadout()
								renderActions(true)
							})
					})
			}, func() {
				ui.Row().
					Label("Interactive Crop Controls").
					Style(s.Dynamic(func() s.Attr {
						pal := w.palette()
						bottomSafe := max(float32(0), safeArea.Get().Bottom)
						return s.Of(
							s.Width(s.Fill),
							s.Height(bottomBarH+bottomSafe),
							s.Padding(0, 16, bottomSafe, 16),
							s.Align(s.Center),
							s.Justify(s.SpaceBetween),
							s.Gap(12),
							s.BorderWidth(1, 0, 0, 0),
							s.BorderColor(pal.BorderSubtle),
						)
					})).
					MaterialFunc(func() ui.Material {
						pal := w.palette()
						return theme.SurfaceMaterial(true, false, pal.GlassTint)
					}).
					Children(func() {
						renderReadout()
						renderPresets(false)
						renderActions(false)
					})
			})
		})
}
