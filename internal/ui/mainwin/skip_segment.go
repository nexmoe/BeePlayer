package mainwin

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	skipSegmentBottomWithOSC   = float32(96)
	skipSegmentBottomHiddenOSC = float32(24)
	skipSegmentRightInset      = float32(20)
)

// FormatSkipSegmentLabel returns the localized floating pill label for a skippable media segment.
func FormatSkipSegmentLabel(seg model.MediaSegment) string {
	switch seg.Kind {
	case model.SegmentIntro:
		return i18n.T("player.segment.skipIntro")
	case model.SegmentOutro:
		return i18n.T("player.segment.skipOutro")
	case model.SegmentRecap:
		return i18n.T("player.segment.skipRecap")
	case model.SegmentPreview:
		return i18n.T("player.segment.skipPreview")
	case model.SegmentCommercial:
		return i18n.T("player.segment.skipCommercial")
	default:
		if label := strings.TrimSpace(seg.Label); label != "" {
			return label
		}
		return i18n.T("player.segment.skipIntro")
	}
}

func (w *MainWindow) skipSegmentBottomInset() float32 {
	if w.isBigScreen() {
		return w.tvActionBottom(tvOverscanMinY)
	}
	if w.shouldShowFadeableControls() {
		return skipSegmentBottomWithOSC
	}
	return skipSegmentBottomHiddenOSC
}

func (w *MainWindow) renderSkipSegmentPill(stageSize ui.Reader[ui.Size], foldMetrics ui.Reader[TabletopFoldMetrics]) {
	safeArea := ui.Current().SafeArea()
	rightInsetFor := func(stageW, stageH float32, safe ui.Insets) float32 {
		if w.isBigScreen() {
			ovX, _ := ComputeTVOverscanPadding(stageW, 0)
			return ovX
		}
		if w.isMobileChrome() {
			_, right, _, _ := ComputeMobilePlayerOuterInsets(stageW, stageH, safe)
			return right
		}
		base := skipSegmentRightInset
		if stageW > 0 && stageW < cinemaOSCMediumBreakpoint {
			base = 12
		}
		return base + max(float32(0), safe.Right)
	}

	ui.Show(func() bool {
		snap := w.structSnapSig.Get()
		return snap.ActiveSegment != nil && !w.cropActiveSig.Get() && !snap.InMiniPlayer && (!w.isBigScreen() || !w.tvControlsOwnConfirm())
	}, func() {
		ui.Box().
			Style(s.Dynamic(func() s.Attr {
				safe := safeArea.Get()
				var stageW, stageH float32
				if stageSize != nil {
					sz := stageSize.Get()
					stageW, stageH = sz.Width, sz.Height
				}
				rightInset := rightInsetFor(stageW, stageH, safe)
				var bottomInset float32
				if foldMetrics != nil && foldMetrics.Get().Active {
					// Float cleanly in the bottom-right corner of the upper video pane above the fold crease.
					bottomInset = foldMetrics.Get().BottomReserve + 16
				} else {
					bottomInset = w.skipSegmentBottomInset() + max(float32(0), safe.Bottom)
				}
				if w.isBigScreen() {
					_, ovY := ComputeTVOverscanPadding(stageW, stageH)
					bottomInset = max(bottomInset, ovY)
				}
				return s.Of(
					s.Position(s.Absolute),
					s.Bottom(bottomInset),
					s.Right(rightInset),
				)
			})).
			Children(func() {
				pill := ui.Row().
					Role(ui.RoleNone).
					Label("Skip Segment Pill").
					Style(
						s.Radius(999),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Overflow(s.Clip),
						s.Enter(s.Opacity(0), s.Y(6)),
						s.Exit(s.Opacity(0), s.Y(6)),
						s.Dynamic(func() s.Attr {
							tv := w.isBigScreen()
							pillH := float32(36)
							padRight := float32(3)
							if tv {
								tk := studio.ResolveLayoutTokens(true, 0)
								pillH = tk.Chrome.CTAHeight
								padRight = 6
							}
							attrs := []s.Attr{
								s.Height(pillH),
								s.Padding(0, padRight, 0, 0),
							}
							var stageW, stageH float32
							if stageSize != nil {
								sz := stageSize.Get()
								stageW, stageH = sz.Width, sz.Height
							}
							if stageW > 0 {
								ri := rightInsetFor(stageW, stageH, safeArea.Get())
								attrs = append(attrs, s.MaxWidth(max(float32(120), stageW-2*ri)))
							}
							return s.Of(attrs...)
						}),
					)
				components.ApplyCinemaGlassSurface(pill, components.CinemaSurfaceOptions{
					Kind:           components.CinemaSurfaceControl,
					Radius:         999,
					UseLiquidGlass: w.useVideoGlass,
					IOS:            w.isIOSPlatform,
					DimFactor:      w.hdrSurfaceDimFactor,
				})
				if !w.disableAnimSig.Peek() {
					pill.Style(ui.Animate(hdrBadgeTransition))
				}
				pill.Children(func() {
					ui.ButtonBase().
						FocusRing(false).
						Label("Skip Active Segment").
						OnClick(func() {
							if w.core != nil {
								w.core.SkipActiveSegment()
							}
						}).
						Style(
							s.Shrink(1),
							s.MinWidth(0),
							s.Radius(999, 0, 0, 999),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(s.RGBA(255, 255, 255, 0.12))),
							s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.18))),
							s.Dynamic(func() s.Attr {
								if w.isBigScreen() {
									tk := studio.ResolveLayoutTokens(true, 0)
									return s.Of(s.Height(tk.Chrome.CTAHeight-2), s.Padding(0, 20, 0, 22), s.Gap(10), w.tvFocusRingStyle())
								}
								return s.Of(s.Height(34), s.Padding(0, 12, 0, 14), s.Gap(6))
							}),
						).
						Children(func() {
							ui.Show(w.isBigScreen, func() {
								tk := studio.ResolveLayoutTokens(true, 0)
								ui.Box().PassThrough(true).Style(
									s.Padding(2, 8),
									s.Radius(6),
									s.Background(s.RGBA(255, 255, 255, 0.16)),
								).Children(func() {
									ui.Text(func() string {
										return w.confirmGlyphLabel(w.bigScreen.inputDeviceSig.Get())
									}).PassThrough(true).Style(
										s.FontSize(tk.Type.Badge),
										s.FontWeight(s.Bold),
										s.TextColor(s.RGBA(255, 255, 255, 0.96)),
									)
								})
							})
							ui.Text(func() string {
								snap := w.structSnapSig.Get()
								if snap.ActiveSegment == nil {
									return ""
								}
								return FormatSkipSegmentLabel(*snap.ActiveSegment)
							}).
								PassThrough(true).
								Style(
									s.Shrink(1),
									s.MinWidth(0),
									s.FontWeight(s.Semibold),
									s.SingleLine(true),
									s.Ellipsis("…"),
									s.Dynamic(func() s.Attr {
										dim := w.hdrSurfaceDimFactor()
										fs := float32(12.5)
										if w.isBigScreen() {
											fs = studio.ResolveLayoutTokens(true, 0).Type.Control
										}
										return s.Of(
											s.FontSize(fs),
											s.TextColor(s.RGBA(255, 255, 255, 0.96*dim)),
										)
									}),
								)
							ui.Icon(theme.Icon("next")).
								Role(ui.RoleNone).
								PassThrough(true).
								Style(
									s.NoShrink(true),
									s.Dynamic(func() s.Attr {
										dim := w.hdrSurfaceDimFactor()
										sz := float32(13)
										if w.isBigScreen() {
											sz = 20
										}
										return s.Of(
											s.Width(sz),
											s.Height(sz),
											s.TextColor(s.RGBA(255, 255, 255, 0.86*dim)),
										)
									}),
								)
						})

					ui.Box().
						Role(ui.RoleNone).
						PassThrough(true).
						Style(
							s.Width(1),
							s.Height(14),
							s.NoShrink(true),
							s.Background(s.RGBA(255, 255, 255, 0.16)),
						)

					ui.ButtonBase().
						FocusRing(false).
						Label("Dismiss Skip Segment").
						Tooltip(i18n.T("common.dismiss")).
						OnClick(func() {
							if w.core != nil {
								w.core.DismissActiveSegment()
							}
						}).
						Style(
							s.Margin(0, 0, 0, 3),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.NoShrink(true),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14))),
							s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.20))),
							s.Dynamic(func() s.Attr {
								if w.isBigScreen() {
									return s.Of(s.Width(44), s.Height(44), s.Radius(22), w.tvFocusRingStyle())
								}
								return s.Of(s.Width(28), s.Height(28), s.Radius(14))
							}),
						).
						Children(func() {
							ui.Icon(theme.Icon("x")).
								Role(ui.RoleNone).
								PassThrough(true).
								Style(
									s.NoShrink(true),
									s.Dynamic(func() s.Attr {
										dim := w.hdrSurfaceDimFactor()
										sz := float32(12)
										if w.isBigScreen() {
											sz = 16
										}
										return s.Of(
											s.Width(sz),
											s.Height(sz),
											s.TextColor(s.RGBA(255, 255, 255, 0.78*dim)),
										)
									}),
								)
						})
				})
			})
	})
}
