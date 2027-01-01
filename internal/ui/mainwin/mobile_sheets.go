package mainwin

import (
	"errors"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

type mobileSheetKind uint8

const (
	mobileSheetNone mobileSheetKind = iota
	mobileSheetSettings
	mobileSheetSpeed
	mobileSheetChapters
	mobileSheetNetwork
	mobileSheetSource
)

const (
	mobileSheetLandscapeMaxW  float32 = 360
	mobileSheetLandscapeWFrac float32 = 0.46
	mobileSheetPortraitMaxW   float32 = 336
	mobileSheetPortraitMaxH   float32 = 540
	mobileSheetDrawerRadius   float32 = 20
	mobileCenterPlaySize      float32 = 64
	mobileCenterSkipSize      float32 = 48
)

var (
	mobileSheetGlassFill    = s.RGBA(20, 22, 28, 0.92)
	mobileSheetGlassTint    = s.RGBA(18, 20, 26, 0.68)
	mobileSheetBackdropFill = s.RGBA(0, 0, 0, 0.44)

	// Apple-style non-linear spring slide from the right edge for both enter and exit.
	mobileSheetEnterTransition = &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{
				Duration:  340 * time.Millisecond,
				Bounce:    0.08,
				Precision: 0.006,
			},
			Oklab: true,
		},
		Opacity: true,
		Pose:    true,
	}
	mobileSheetBackdropTransition = &ui.Transition{
		Animation:    ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut},
		ExitDuration: 160 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Opacity:      true,
	}
)

// MobileSheetLayout describes responsive mobile right-side floating glass drawer
// geometry derived from the live Video Stage dimensions and platform SafeArea insets.
type MobileSheetLayout struct {
	Landscape    bool
	Width        float32
	MaxHeight    float32
	MarginTop    float32
	MarginRight  float32
	MarginBottom float32
	PadLeft      float32
	PadRight     float32
	PadBottom    float32
}

// ComputeMobileSheetLayout returns unified right-side floating glass drawer metrics
// for both landscape and portrait mobile viewports, symmetrically dodging Dynamic
// Island / cutout horizontal insets and bounding height inside SafeArea.
func ComputeMobileSheetLayout(stageW, stageH float32, safe ui.Insets) MobileSheetLayout {
	topInset, rightInset, bottomInset, leftInset := ComputeMobilePlayerOuterInsets(stageW, stageH, safe)
	isLand := stageW > stageH && stageW > 0

	if isLand {
		const margin = float32(20)
		drawerW := min(mobileSheetLandscapeMaxW, stageW*mobileSheetLandscapeWFrac)
		maxAvailW := max(float32(200), stageW-leftInset-rightInset)
		if drawerW > maxAvailW {
			drawerW = maxAvailW
		}
		if drawerW < 240 && maxAvailW >= 240 {
			drawerW = 240
		}
		maxH := max(float32(180), stageH-2*margin)
		return MobileSheetLayout{
			Landscape:    true,
			Width:        drawerW,
			MaxHeight:    maxH,
			MarginTop:    margin,
			MarginRight:  rightInset,
			MarginBottom: margin,
			PadBottom:    8,
		}
	}

	marginTop := max(topInset, float32(20))
	marginBottom := max(bottomInset, float32(20))
	marginRight := max(float32(12), rightInset)
	maxAvailW := max(float32(220), stageW-marginRight-max(float32(12), leftInset))
	drawerW := min(mobileSheetPortraitMaxW, maxAvailW)
	availH := max(float32(220), stageH-marginTop-marginBottom)
	maxH := min(mobileSheetPortraitMaxH, availH)

	return MobileSheetLayout{
		Landscape:    false,
		Width:        drawerW,
		MaxHeight:    maxH,
		MarginTop:    marginTop,
		MarginRight:  marginRight,
		MarginBottom: marginBottom,
		PadBottom:    8,
	}
}

func (w *MainWindow) activeMobileSheet() mobileSheetKind {
	if w.settingsPopoverOpen != nil && w.settingsPopoverOpen.Get() {
		return mobileSheetSettings
	}
	if w.speedPopoverOpen != nil && w.speedPopoverOpen.Get() {
		return mobileSheetSpeed
	}
	if w.chaptersPopoverOpen != nil && w.chaptersPopoverOpen.Get() {
		return mobileSheetChapters
	}
	if w.networkPopoverOpen != nil && w.networkPopoverOpen.Get() {
		return mobileSheetNetwork
	}
	if w.sourcePopoverOpen != nil && w.sourcePopoverOpen.Get() {
		return mobileSheetSource
	}
	return mobileSheetNone
}

func (w *MainWindow) closeMobileSheets() {
	if w.settingsPopoverOpen != nil && w.settingsPopoverOpen.Peek() {
		w.closeSettingsPopover()
	}
	if w.speedPopoverOpen != nil && w.speedPopoverOpen.Peek() {
		w.speedPopoverOpen.Set(false)
	}
	if w.chaptersPopoverOpen != nil && w.chaptersPopoverOpen.Peek() {
		w.chaptersPopoverOpen.Set(false)
	}
	if w.networkPopoverOpen != nil && w.networkPopoverOpen.Peek() {
		w.networkPopoverOpen.Set(false)
	}
	if w.sourcePopoverOpen != nil && w.sourcePopoverOpen.Peek() {
		w.sourcePopoverOpen.Set(false)
	}
	w.scheduleControlsAutoHide()
}

// IsVideoFillEnabled reports whether mobile Video Fill (panscan=1) is currently active.
func (w *MainWindow) IsVideoFillEnabled() bool {
	return w.videoFillSig != nil && w.videoFillSig.Peek()
}

// SetVideoFill toggles between Fit (panscan=0) and Fill (panscan=1) via mpv's panscan property.
func (w *MainWindow) SetVideoFill(fill bool) {
	if w.videoFillSig != nil {
		w.videoFillSig.Set(fill)
	}
	_ = w.applyVideoFill(fill)
}

func (w *MainWindow) applyVideoFill(fill bool) error {
	if w.core == nil || w.core.MPV == nil {
		return errors.New("video fill requires an active playback engine")
	}
	panscan := 0.0
	if fill {
		panscan = 1.0
	}
	return w.core.MPV.SetDouble("panscan", panscan)
}

func (w *MainWindow) toggleVideoFill() {
	w.SetVideoFill(!w.IsVideoFillEnabled())
	mygo.Haptics.Selection()
}

// renderMobileSheetsOverlay renders BeePlayer's unified right-side floating Liquid Glass
// drawer on mobile, hosting the exact same shared components used by desktop popovers
// (QuickSettingsPopoverContent for Settings/Subtitles/Audio/Plugins, SpeedPopoverContent,
// and ChaptersPopoverContent) with a smooth Apple spring slide-in/out from the right edge.
func (w *MainWindow) renderMobileSheetsOverlay(stageSize ui.Reader[ui.Size], foldMetrics ui.Reader[TabletopFoldMetrics]) {
	ctx := ui.Current()
	winSize := ctx.Size()
	safeArea := ctx.SafeArea()

	sheetActive := ui.NewMemo(func() mobileSheetKind {
		if !w.isMobileChrome() || w.cropActiveSig.Get() || w.isStudioMode() {
			return mobileSheetNone
		}
		if foldMetrics != nil && foldMetrics.Get().Active {
			return mobileSheetNone
		}
		return w.activeMobileSheet()
	})

	sheetLayout := ui.NewMemo(func() MobileSheetLayout {
		var sz ui.Size
		if stageSize != nil {
			sz = stageSize.Get()
		}
		if sz.Width <= 0 || sz.Height <= 0 {
			sz = winSize.Get()
		}
		return ComputeMobileSheetLayout(sz.Width, sz.Height, safeArea.Get())
	})

	isOpen := func() bool {
		return sheetActive.Get() != mobileSheetNone
	}

	// Keep the outer overlay container mounted so both backdrop and right-side drawer
	// are direct children of ui.Show inside a persistent parent, guaranteeing MyGo
	// fires both Enter and Exit spring transitions smoothly every time.
	ui.Box().
		Label("Mobile Sheet Overlay").
		PassThrough(func() bool { return !isOpen() }).
		Style(s.Of(
			s.Position(s.Absolute),
			s.Insets(0),
			s.ZIndex(60),
			s.Overflow(s.Clip),
		)).
		Children(func() {
			// 1. Dimming tap-outside backdrop scrim.
			ui.Show(isOpen, func() {
				backdrop := ui.Box().
					Label("Mobile Sheet Backdrop").
					Style(s.Of(
						s.Position(s.Absolute),
						s.Insets(0),
						s.Background(mobileSheetBackdropFill),
						s.Enter(s.Opacity(0)),
						s.Exit(s.Opacity(0)),
					)).
					OnClick(func() {
						mygo.Haptics.Selection()
						w.closeMobileSheets()
					})
				if !w.disableAnimSig.Peek() {
					backdrop.Style(ui.Animate(mobileSheetBackdropTransition))
				}
			})

			// 2. Right-side floating Liquid Glass drawer with Apple spring slide-in/out.
			ui.Show(isOpen, func() {
				mountedKind := sheetActive.Peek()
				drawerFrame := ui.Box().
					PassThrough(true).
					Style(s.Dynamic(func() s.Attr {
						lay := sheetLayout.Get()
						attrs := []s.Attr{
							s.Position(s.Absolute),
							s.Top(lay.MarginTop),
							s.Right(lay.MarginRight),
							s.Bottom(lay.MarginBottom),
							s.Left(0),
							s.Direction(s.Horizontal),
							s.Justify(s.End),
							s.Align(s.Center),
							s.Enter(s.Opacity(0), s.X(48), s.Scale(0.96)),
							s.Exit(s.Opacity(0), s.X(48), s.Scale(0.96)),
						}
						if !w.disableAnimSig.Get() {
							attrs = append(attrs, ui.Animate(mobileSheetEnterTransition))
						}
						return s.Of(attrs...)
					}))

				drawerFrame.Children(func() {
					sheet := ui.Column().
						Label("Mobile Sheet Surface").
						OnPointer(func(ui.PointerEvent) {
							// Absorb taps inside the drawer so they never leak to the backdrop or stage.
						}).
						Style(s.Dynamic(func() s.Attr {
							lay := sheetLayout.Get()
							return s.Of(
								s.Width(lay.Width),
								s.MaxHeight(lay.MaxHeight),
								s.Radius(mobileSheetDrawerRadius),
								s.Padding(0, 0, lay.PadBottom, 0),
								s.Align(s.Stretch),
								s.Overflow(s.Clip),
								s.Shadow(s.BoxShadow{X: -6, Y: 10, Blur: 30, Color: s.RGBA(0, 0, 0, 0.48)}),
							)
						}))
					components.ApplyCinemaGlassSurface(sheet, components.CinemaSurfaceOptions{
						Kind:           components.CinemaSurfaceSheet,
						Radius:         mobileSheetDrawerRadius,
						UseLiquidGlass: w.useVideoGlass,
						IOS:            w.isIOSPlatform,
						Tint:           mobileSheetGlassTint,
						FallbackBg:     mobileSheetGlassFill,
						TopSheen:       true,
					})

					sheet.Children(func() {
						// Retain the active kind while exiting so the drawer stays populated
						// throughout the exit spring instead of flashing blank.
						renderKind := func() mobileSheetKind {
							if k := sheetActive.Get(); k != mobileSheetNone {
								mountedKind = k
							}
							return mountedKind
						}
						ui.DynamicOn(renderKind, func(kind mobileSheetKind) {
							maxW := func() float32 { return sheetLayout.Get().Width }
							maxH := func() float32 { return sheetLayout.Get().MaxHeight }

							ui.ScrollView().
								Style(s.Dynamic(func() s.Attr {
									return s.Of(s.Width(s.Fill), s.MinHeight(0), s.MaxHeight(sheetLayout.Get().MaxHeight))
								})).
								Children(func() {
									panel := ui.Column()
									switch kind {
									case mobileSheetSettings:
										components.QuickSettingsPopoverContent(panel, w.buildQuickSettingsPopoverProps(true, true, maxW, maxH))
									case mobileSheetSpeed:
										components.SpeedPopoverContent(panel, w.buildSpeedPopoverProps(true, true, maxW))
									case mobileSheetChapters:
										components.ChaptersPopoverContent(panel, w.buildChaptersPopoverProps(true, true, maxW, maxH))
									case mobileSheetNetwork:
										w.renderNetworkDiagnosticsContent(panel, true, true, maxW)
									case mobileSheetSource:
										w.renderPlaybackSourceContent(panel, true, true, maxW, maxH)
									}
								})
						})
					})
				})
			})
		})
}

// renderMobileCenterTransport renders the translucent centered transport cluster
// (-10s | Play/Pause | +10s) on mobile video stages whenever OSC controls are visible,
// unlocked, and no sheet/HUD is active. The outer centering wrapper uses PassThrough(true)
// so tapping outside the three buttons still toggles OSC or drags touch gestures cleanly.
func (w *MainWindow) renderMobileCenterTransport(foldMetrics ui.Reader[TabletopFoldMetrics]) {
	visible := ui.NewMemo(func() bool {
		if !w.isMobileChrome() || w.isBigScreen() {
			return false
		}
		if !w.shouldShowFadeableControls() || w.cropActiveSig.Get() || w.isStudioMode() {
			return false
		}
		if foldMetrics != nil && foldMetrics.Get().Active {
			return false
		}
		if w.anyOSCPopoverOpen() {
			return false
		}
		if w.touchLockedSig != nil && w.touchLockedSig.Get() {
			return false
		}
		if w.touchHUDSig != nil && w.touchHUDSig.Get().Active {
			return false
		}
		return true
	})

	ui.Show(visible.Get, func() {
		ui.Box().
			PassThrough(true).
			Style(s.Of(
				s.Position(s.Absolute),
				s.Insets(0),
				s.Align(s.Center),
				s.Justify(s.Center),
			)).
			Children(func() {
				cluster := ui.Row().
					Label("Center Transport Controls").
					PassThrough(true).
					Style(s.Of(
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(32),
						s.Enter(s.Opacity(0), s.Scale(0.94)),
						s.Exit(s.Opacity(0), s.Scale(0.94)),
					))
				if !w.disableAnimSig.Peek() {
					cluster.Style(ui.Animate(fadeTransition))
				}

				seekStep := func(delta float64) {
					w.FadeInControls()
					mygo.Haptics.Light()
					if w.core != nil {
						exact := w.exactSeekSig != nil && w.exactSeekSig.Peek() == config.SeekOptionExact
						_ = w.core.Seek(delta, exact)
					}
				}

				skipCircleBtn := func(label, iconName, tag string, delta float64) {
					components.CinemaGlassButton(components.CinemaGlassButtonOptions{
						Label:          label,
						Tooltip:        tag,
						Width:          mobileCenterSkipSize,
						Height:         mobileCenterSkipSize,
						Radius:         mobileCenterSkipSize / 2,
						UseLiquidGlass: w.useVideoGlass,
						IOS:            w.isIOSPlatform,
						OnClick:        func() { seekStep(delta) },
						Children: func() {
							ui.Column().PassThrough(true).Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(1)).Children(func() {
								ui.Icon(theme.Icon(iconName)).PassThrough(true).Style(s.Width(18), s.Height(18), s.NoShrink(true))
								ui.Text("10").PassThrough(true).Style(s.Of(
									s.Font("monospace"),
									s.FontSize(9.5),
									s.FontWeight(s.Bold),
									s.FontFeatures("tnum"),
									s.TextColor(s.RGBA(255, 255, 255, 0.86)),
								))
							})
						},
					})
				}

				cluster.Children(func() {
					skipCircleBtn("Seek Back 10s", "backward", "-10s", -10)

					// 64×64 primary Play / Pause borderless Liquid Glass circle
					components.CinemaGlassButton(components.CinemaGlassButtonOptions{
						Label: "Center Play Pause",
						TooltipFunc: func() string {
							if w.structSnapSig.Get().State == model.StatePlaying {
								return i18n.T("common.pause")
							}
							return i18n.T("common.play")
						},
						IconFunc: func() *ui.SVG {
							if w.structSnapSig.Get().State == model.StatePlaying {
								return theme.Icon("cinema-pause")
							}
							return theme.Icon("cinema-play")
						},
						IconSize:       28,
						Width:          mobileCenterPlaySize,
						Height:         mobileCenterPlaySize,
						Radius:         mobileCenterPlaySize / 2,
						UseLiquidGlass: w.useVideoGlass,
						IOS:            w.isIOSPlatform,
						OnClick: func() {
							w.FadeInControls()
							mygo.Haptics.Light()
							w.TogglePlayPause()
						},
					})

					skipCircleBtn("Seek Forward 10s", "forward", "+10s", +10)
				})
			})
	})
}
