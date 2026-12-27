package review

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/review/compare"
)

// ClampSplitPos clamps an A/B wipe split ratio into [0, 1].
func ClampSplitPos(pos float64) float64 {
	if math.IsNaN(pos) || math.IsInf(pos, 0) {
		return 0.5
	}
	return max(0.0, min(1.0, pos))
}

// SplitPosFromPointer maps a pointer position inside a stage rect (w x h) to a
// clamped [0..1] wipe split position along the session's orientation axis.
func SplitPosFromPointer(x, y, w, h float32, orient compare.Orientation) float64 {
	if orient == compare.Horizontal {
		if h <= 0 {
			return 0.5
		}
		return ClampSplitPos(float64(y) / float64(h))
	}
	if w <= 0 {
		return 0.5
	}
	return ClampSplitPos(float64(x) / float64(w))
}

// RenderWipeOverlay renders the interactive A/B comparison overlay:
//   - Draggable vertical/horizontal wipe divider line with precision thumb grip
//   - Floating "A: <name>" and "B: <name>" source badges
//   - Compact bottom-center compare toolbar (Wipe / Split / Difference / Toggle,
//     orientation flip, Diff Gain 1x/4x/16x, TC/Frame 0 alignment badge, ±1f B-frame
//     offset nudge controls, and close compare button).
func RenderWipeOverlay(state ui.Reader[HUDState], actions HUDActions) {
	ui.Show(func() bool {
		if state == nil {
			return false
		}
		return state.Get().CompareActive
	}, func() {
		var dragging bool
		var stageEl ui.Element

		updateSession := func(mutate func(*compare.Session)) {
			if actions.OnUpdateCompare == nil {
				return
			}
			sess := ui.Untrack(state.Get).CompareSession
			if sess.Mode == "" {
				sess = compare.NewSession()
			}
			mutate(&sess)
			sess.SplitPos = ClampSplitPos(sess.SplitPos)
			actions.OnUpdateCompare(sess)
		}

		ui.Box().
			Label("Studio A/B Compare Overlay").
			Style(
				s.Position(s.Absolute),
				s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
			).Children(func() {
			// Interactive divider stage (active for wipe dragging)
			stageEl = ui.Box().
				Label("Studio Wipe Divider Canvas").
				Style(
					s.Position(s.Absolute),
					s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
					s.Dynamic(func() s.Attr {
						sess := state.Get().CompareSession
						if sess.Mode != compare.ModeWipe {
							return s.Of()
						}
						if sess.Orientation == compare.Horizontal {
							return s.Cursor(s.CursorResizeRow)
						}
						return s.Cursor(s.CursorResizeColumn)
					}),
				).
				OnPointer(func(ev ui.PointerEvent) {
					sess := ui.Untrack(state.Get).CompareSession
					if sess.Mode != compare.ModeWipe {
						return
					}
					bounds := stageEl.Bounds()
					if bounds.W <= 0 || bounds.H <= 0 {
						return
					}
					switch ev.Kind {
					case ui.PointerPress:
						if ev.Button != 0 {
							return
						}
						dragging = true
						pos := SplitPosFromPointer(ev.X, ev.Y, bounds.W, bounds.H, sess.Orientation)
						updateSession(func(ss *compare.Session) { ss.SplitPos = pos })
						stageEl.Repaint()
					case ui.PointerMove:
						if !dragging {
							return
						}
						pos := SplitPosFromPointer(ev.X, ev.Y, bounds.W, bounds.H, sess.Orientation)
						updateSession(func(ss *compare.Session) { ss.SplitPos = pos })
						stageEl.Repaint()
					case ui.PointerRelease, ui.PointerCancel:
						dragging = false
					}
				})

			stageEl.Draw(func(p *ui.Painter, r ui.Rect) {
				if r.W <= 0 || r.H <= 0 {
					return
				}
				sess := ui.Untrack(state.Get).CompareSession
				if sess.Mode == "" {
					sess = compare.NewSession()
				}
				if sess.Mode != compare.ModeWipe && sess.Mode != compare.ModeSideBySide {
					return
				}

				split := float32(ClampSplitPos(sess.SplitPos))
				if sess.Mode == compare.ModeSideBySide {
					split = 0.5
				}
				lineColor := s.RGBA(255, 255, 255, 0.92)
				shadowColor := s.RGBA(0, 0, 0, 0.55)

				if sess.Orientation == compare.Horizontal {
					y := r.Y + r.H*split
					p.Line(r.X, y+1, r.X+r.W, y+1, 2, shadowColor)
					p.Line(r.X, y, r.X+r.W, y, 1.5, lineColor)
					if sess.Mode == compare.ModeWipe {
						cx := r.X + r.W/2
						pill := ui.Rect{X: cx - 22, Y: y - 10, W: 44, H: 20}
						p.Fill(pill, DarkHUD.SurfaceObsidian, 10)
						p.Border(pill, s.RGBA(255, 255, 255, 0.42), 1, 10)
						// Precision grip dots
						p.Line(cx-8, y-3, cx+8, y-3, 1.25, lineColor)
						p.Line(cx-8, y+3, cx+8, y+3, 1.25, lineColor)
					}
				} else {
					x := r.X + r.W*split
					p.Line(x+1, r.Y, x+1, r.Y+r.H, 2, shadowColor)
					p.Line(x, r.Y, x, r.Y+r.H, 1.5, lineColor)
					if sess.Mode == compare.ModeWipe {
						cy := r.Y + r.H/2
						pill := ui.Rect{X: x - 10, Y: cy - 22, W: 20, H: 44}
						p.Fill(pill, DarkHUD.SurfaceObsidian, 10)
						p.Border(pill, s.RGBA(255, 255, 255, 0.42), 1, 10)
						// Precision grip bars
						p.Line(x-3, cy-8, x-3, cy+8, 1.25, lineColor)
						p.Line(x+3, cy-8, x+3, cy+8, 1.25, lineColor)
					}
				}
			})

			ui.Effect(func() {
				_ = state.Get().CompareSession
				stageEl.Repaint()
			})

			// Floating "A: <name>" badge (top-left)
			compareSourceBadge("Compare Badge A", "A", func() string {
				name := state.Get().CompareNameA
				if name == "" {
					return "Source A"
				}
				return name
			}, func() bool {
				sess := state.Get().CompareSession
				return sess.Mode != compare.ModeToggle || !sess.ShowB
			}, DarkHUD.AccentCyan, s.Of(s.Position(s.Absolute), s.Left(16), s.Top(56)))

			// Floating "B: <name>" badge (top-right)
			compareSourceBadge("Compare Badge B", "B", func() string {
				name := state.Get().CompareNameB
				if name == "" {
					return "Source B"
				}
				return name
			}, func() bool {
				sess := state.Get().CompareSession
				return sess.Mode != compare.ModeToggle || sess.ShowB
			}, DarkHUD.AccentAmber, s.Of(s.Position(s.Absolute), s.Right(16), s.Top(56)))

			// Compact bottom-center compare toolbar
			ui.Row().
				Style(
					s.Position(s.Absolute),
					s.Left(0),
					s.Right(0),
					s.Bottom(72),
					s.Justify(s.Center),
					s.Align(s.Center),
				).Children(func() {
				ui.Row().
					Label("Studio Compare Toolbar").
					Style(
						s.Padding(6, 10),
						s.Radius(10),
						s.BorderWidth(1),
						s.Background(DarkHUD.SurfaceObsidian),
						s.BorderColor(DarkHUD.BorderSubtle),
						s.Shadow(s.BoxShadow{Y: 8, Blur: 22, Color: DarkHUD.Shadow}),
						s.Align(s.Center),
						s.Gap(6),
					).Children(func() {
					// Mode pills: Wipe / Split / Diff / Toggle
					modeBtn := func(m compare.Mode, lbl string) {
						ui.ButtonBase().
							Label("Compare Mode " + lbl).
							OnClick(func() {
								updateSession(func(ss *compare.Session) {
									if ss.Mode == compare.ModeToggle && m == compare.ModeToggle {
										ss.ShowB = !ss.ShowB
									}
									ss.Mode = m
								})
							}).
							Style(s.Dynamic(func() s.Attr {
								active := state.Get().CompareSession.Mode == m
								return s.Of(HUDPillStyle(active, DarkHUD.AccentCyan), s.Height(24), s.Padding(0, 8))
							})).Children(func() {
							ui.Text(lbl).Style(s.FontSize(11.5), s.FontWeight(s.Medium))
						})
					}
					modeBtn(compare.ModeWipe, "Wipe")
					modeBtn(compare.ModeSideBySide, "Split")
					modeBtn(compare.ModeDifference, "Diff")
					modeBtn(compare.ModeToggle, "Toggle")

					toolbarDivider()

					// Orientation toggle (V / H)
					ui.ButtonBase().
						Label("Compare Flip Orientation").
						OnClick(func() {
							updateSession(func(ss *compare.Session) {
								if ss.Orientation == compare.Horizontal {
									ss.Orientation = compare.Vertical
								} else {
									ss.Orientation = compare.Horizontal
								}
							})
						}).
						Style(HUDPillStyle(false, DarkHUD.AccentBrand), s.Height(24), s.Padding(0, 8)).
						Children(func() {
							ui.Text(func() string {
								if state.Get().CompareSession.Orientation == compare.Horizontal {
									return "H-Split"
								}
								return "V-Split"
							}).Style(s.FontSize(11), s.FontWeight(s.Medium))
						})

					// Diff Gain selector (1x / 4x / 16x) shown in Difference mode
					ui.Show(func() bool {
						return state.Get().CompareSession.Mode == compare.ModeDifference
					}, func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(3)).Children(func() {
							for _, gain := range []int{1, 4, 16} {
								g := gain
								ui.ButtonBase().
									Label(fmt.Sprintf("Diff Gain %dx", g)).
									OnClick(func() {
										updateSession(func(ss *compare.Session) { ss.DiffGain = g })
									}).
									Style(s.Dynamic(func() s.Attr {
										active := state.Get().CompareSession.DiffGain == g
										return s.Of(HUDPillStyle(active, DarkHUD.AccentAmber), s.Height(24), s.Padding(0, 6))
									})).Children(func() {
									ui.Text(fmt.Sprintf("%dx", g)).Style(MonoMetricStyle(11, DarkHUD.TextPrimary))
								})
							}
						})
					})

					toolbarDivider()

					// Alignment badge (TC / Frame 0)
					ui.Box().
						Label("Compare Alignment Badge").
						Style(
							s.Height(24),
							s.Padding(0, 7),
							s.Radius(6),
							s.Background(DarkHUD.WellBg),
							s.BorderWidth(1),
							s.BorderColor(DarkHUD.BorderHairline),
							s.Align(s.Center),
							s.Justify(s.Center),
						).Children(func() {
						ui.Text(func() string {
							if state.Get().CompareSession.Alignment == compare.AlignTimecode {
								return "ALIGN: TC"
							}
							return "ALIGN: F0"
						}).Style(MonoMetricStyle(10.5, DarkHUD.AccentGreen))
					})

					// B-frame offset ±1f nudge cluster
					ui.ButtonBase().
						Label("Compare Offset -1f").
						OnClick(func() {
							updateSession(func(ss *compare.Session) { ss.FrameOffset-- })
						}).
						Style(HUDPillStyle(false, DarkHUD.AccentBrand), s.Height(24), s.Padding(0, 7)).
						Children(func() { ui.Text("-1f").Style(MonoMetricStyle(11, DarkHUD.TextPrimary)) })

					ui.Text(func() string {
						off := state.Get().CompareSession.FrameOffset
						if off > 0 {
							return fmt.Sprintf("+%df", off)
						}
						return fmt.Sprintf("%df", off)
					}).Label("Compare Frame Offset").Style(
						MonoMetricStyle(11, DarkHUD.TextPrimary),
						s.MinWidth(32),
						s.TextAlign(s.Center),
					)

					ui.ButtonBase().
						Label("Compare Offset +1f").
						OnClick(func() {
							updateSession(func(ss *compare.Session) { ss.FrameOffset++ })
						}).
						Style(HUDPillStyle(false, DarkHUD.AccentBrand), s.Height(24), s.Padding(0, 7)).
						Children(func() { ui.Text("+1f").Style(MonoMetricStyle(11, DarkHUD.TextPrimary)) })

					toolbarDivider()

					// Close Compare
					ui.ButtonBase().
						Label("Close Compare").
						OnClick(func() {
							if actions.OnCloseCompare != nil {
								actions.OnCloseCompare()
							} else if actions.OnToggleCompare != nil {
								actions.OnToggleCompare()
							}
						}).
						Style(HUDPillStyle(false, DarkHUD.AccentRed), s.Height(24), s.Padding(0, 8)).
						Children(func() {
							ui.Text("Close").Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(DarkHUD.AccentRed))
						})
				})
			})
		})
	})
}

func compareSourceBadge(label, tag string, nameFn func() string, activeFn func() bool, accent s.Color, pos s.Attr) {
	ui.Row().
		Label(label).
		PassThrough(true).
		Style(
			pos,
			s.Height(26),
			s.Padding(0, 9),
			s.Radius(7),
			s.BorderWidth(1),
			s.Align(s.Center),
			s.Gap(6),
			s.Dynamic(func() s.Attr {
				if activeFn != nil && activeFn() {
					return s.Of(
						s.Background(DarkHUD.SurfaceObsidian),
						s.BorderColor(accent.Alpha(0.55)),
					)
				}
				return s.Of(
					s.Background(DarkHUD.SurfaceObsidian.Alpha(0.55)),
					s.BorderColor(DarkHUD.BorderHairline),
				)
			}),
		).Children(func() {
		ui.Text(tag).Style(MonoMetricStyle(11, accent), s.FontWeight(s.Bold))
		ui.Text(nameFn).Style(
			s.FontSize(11.5),
			s.FontWeight(s.Medium),
			s.TextColor(DarkHUD.TextPrimary),
			s.SingleLine(true),
			s.MaxWidth(200),
			s.Ellipsis("…"),
		)
	})
}

func toolbarDivider() {
	ui.Box().Style(
		s.Width(1),
		s.Height(16),
		s.Background(DarkHUD.BorderHairline),
		s.NoShrink(true),
	)
}
