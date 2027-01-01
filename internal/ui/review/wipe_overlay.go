package review

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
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

// RenderWipeOverlay renders the calibrated Dark-Room interactive A/B comparison overlay:
//   - Draggable vertical/horizontal wipe divider line with precision thumb grip
//   - Floating "A: <name>" and "B: <name>" source badges
//   - Compact bottom-center compare toolbar cleanly above the 80px transport console.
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
						p.Border(pill, s.RGBA(255, 255, 255, 0.36), 1, 10)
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
						p.Border(pill, s.RGBA(255, 255, 255, 0.36), 1, 10)
						p.Line(x-3, cy-8, x-3, cy+8, 1.25, lineColor)
						p.Line(x+3, cy-8, x+3, cy+8, 1.25, lineColor)
					}
				}
			})

			ui.Effect(func() {
				_ = state.Get().CompareSession
				stageEl.Repaint()
			})

			// Floating "A: <name>" badge (top-left below 40px top bar)
			compareSourceBadge("Compare Badge A", "A", func() string {
				name := state.Get().CompareNameA
				if name == "" {
					return "Source A"
				}
				return name
			}, func() bool {
				sess := state.Get().CompareSession
				return sess.Mode != compare.ModeToggle || !sess.ShowB
			}, DarkHUD.AccentBrand, s.Of(s.Position(s.Absolute), s.Left(14), s.Top(50)))

			// Floating "B: <name>" badge (top-right below 40px top bar)
			compareSourceBadge("Compare Badge B", "B", func() string {
				name := state.Get().CompareNameB
				if name == "" {
					return "Source B"
				}
				return name
			}, func() bool {
				sess := state.Get().CompareSession
				return sess.Mode != compare.ModeToggle || sess.ShowB
			}, DarkHUD.AccentAmber, s.Of(s.Position(s.Absolute), s.Right(14), s.Top(50)))

			// Compact bottom-center compare toolbar (above 80px bottom console)
			ui.Row().
				Style(
					s.Position(s.Absolute),
					s.Left(0),
					s.Right(0),
					s.Bottom(92),
					s.Justify(s.Center),
					s.Align(s.Center),
				).Children(func() {
				ui.Row().
					Label("Studio Compare Toolbar").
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
					// Mode pills: Wipe / Split / Diff / Toggle
					ui.Row().
						Style(
							s.Padding(2),
							s.Radius(6),
							s.Background(DarkHUD.WellBg),
							s.BorderWidth(1),
							s.BorderColor(DarkHUD.BorderHairline),
							s.Gap(2),
						).Children(func() {
						modeBtn := func(m compare.Mode, ariaLbl, i18nKey string) {
							ui.ButtonBase().
								Label("Compare Mode " + ariaLbl).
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
									return s.Of(HUDNeutralPillStyle(active), s.Height(22), s.Padding(0, 8), s.Radius(4))
								})).Children(func() {
								ui.Text(revT(i18nKey, ariaLbl)).Style(s.FontSize(11), s.FontWeight(s.Medium))
							})
						}
						modeBtn(compare.ModeWipe, "Wipe", "review.compare.wipe")
						modeBtn(compare.ModeSideBySide, "Split", "review.compare.sideBySide")
						modeBtn(compare.ModeDifference, "Diff", "review.compare.difference")
						modeBtn(compare.ModeToggle, "Toggle", "review.compare.toggle")
					})

					toolbarDivider()

					// Orientation toggle (V / H)
					ui.ButtonBase().
						Label("Compare Flip Orientation").
						Tooltip(revT("review.compare.orientation", "Divider orientation")).
						OnClick(func() {
							updateSession(func(ss *compare.Session) {
								if ss.Orientation == compare.Horizontal {
									ss.Orientation = compare.Vertical
								} else {
									ss.Orientation = compare.Horizontal
								}
							})
						}).
						Style(HUDNeutralPillStyle(false), s.Height(24), s.Padding(0, 7)).
						Children(func() {
							revIconDyn(func() string {
								if state.Get().CompareSession.Orientation == compare.Horizontal {
									return "compare-h"
								}
								return "compare"
							}, 13, nil)
							ui.Text(func() string {
								if state.Get().CompareSession.Orientation == compare.Horizontal {
									return "H"
								}
								return "V"
							}).Style(MonoMetricStyle(10.5, DarkHUD.TextPrimary))
						})

					// Diff Gain selector (1x / 4x / 16x) shown in Difference mode
					ui.Show(func() bool {
						return state.Get().CompareSession.Mode == compare.ModeDifference
					}, func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(2)).Children(func() {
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
									ui.Text(fmt.Sprintf("%dx", g)).Style(MonoMetricStyle(10.5, DarkHUD.TextPrimary))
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
							s.Radius(5),
							s.Background(DarkHUD.WellBg),
							s.BorderWidth(1),
							s.BorderColor(DarkHUD.BorderHairline),
							s.Align(s.Center),
							s.Justify(s.Center),
						).Children(func() {
						ui.Text(func() string {
							if state.Get().CompareSession.Alignment == compare.AlignTimecode {
								return i18n.T("review.compare.alignTC")
							}
							return i18n.T("review.compare.alignF0")
						}).Style(MonoMetricStyle(10, DarkHUD.AccentGreen))
					})

					// B-frame offset ±1f nudge cluster
					ui.ButtonBase().
						Label("Compare Offset -1f").
						Tooltip(revT("review.compare.nudgeBack", "Move B back one frame")).
						OnClick(func() {
							updateSession(func(ss *compare.Session) { ss.FrameOffset-- })
						}).
						Style(HUDNeutralPillStyle(false), s.Height(24), s.Padding(0, 6)).
						Children(func() { ui.Text("-1f").Style(MonoMetricStyle(10.5, DarkHUD.TextPrimary)) })

					ui.Text(func() string {
						off := state.Get().CompareSession.FrameOffset
						if off > 0 {
							return fmt.Sprintf("+%df", off)
						}
						return fmt.Sprintf("%df", off)
					}).Label("Compare Frame Offset").Style(
						MonoMetricStyle(10.5, DarkHUD.TextPrimary),
						s.MinWidth(30),
						s.TextAlign(s.Center),
					)

					ui.ButtonBase().
						Label("Compare Offset +1f").
						Tooltip(revT("review.compare.nudgeForward", "Move B forward one frame")).
						OnClick(func() {
							updateSession(func(ss *compare.Session) { ss.FrameOffset++ })
						}).
						Style(HUDNeutralPillStyle(false), s.Height(24), s.Padding(0, 6)).
						Children(func() { ui.Text("+1f").Style(MonoMetricStyle(10.5, DarkHUD.TextPrimary)) })

					toolbarDivider()

					// Close Compare
					ui.ButtonBase().
						Label("Close Compare").
						Tooltip(revT("review.compare.close", "End comparison")).
						OnClick(func() {
							if actions.OnCloseCompare != nil {
								actions.OnCloseCompare()
							} else if actions.OnToggleCompare != nil {
								actions.OnToggleCompare()
							}
						}).
						Style(HUDNeutralPillStyle(false), s.Height(24), s.Width(24), s.Padding(0), s.TextColor(DarkHUD.TextSecondary)).
						Children(func() { revIconInherit("x", 13) })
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
			s.Height(24),
			s.Padding(0, 8),
			s.Radius(6),
			s.BorderWidth(1),
			s.Align(s.Center),
			s.Gap(6),
			s.Dynamic(func() s.Attr {
				if activeFn != nil && activeFn() {
					return s.Of(
						s.Background(DarkHUD.SurfaceObsidian),
						s.BorderColor(DarkHUD.BorderSubtle),
					)
				}
				return s.Of(
					s.Background(DarkHUD.SurfaceObsidian.Alpha(0.55)),
					s.BorderColor(DarkHUD.BorderHairline),
				)
			}),
		).Children(func() {
		ui.Text(tag).Style(MonoMetricStyle(10.5, accent), s.FontWeight(s.Bold))
		ui.Text(nameFn).Style(
			s.FontSize(11),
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
		s.Height(14),
		s.Background(DarkHUD.BorderHairline),
		s.NoShrink(true),
	)
}
