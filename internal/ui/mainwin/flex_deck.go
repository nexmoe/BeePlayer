package mainwin

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	flexDeckPlayButtonSize   float32 = 64
	flexDeckSkipButtonSize   float32 = 48
	flexDeckActionPillHeight float32 = 44
)

// renderTabletopFlexDeck mounts a dedicated tactile dark Cupertino touch control deck
// in the lower half below the horizontal fold crease whenever iPhone Duo (or any foldable)
// is half-open in tabletop posture (foldReserveBottom > 120 DIP).
// The upper half above the fold remains 100% pure, unobstructed edge-to-edge video.
func (w *MainWindow) renderTabletopFlexDeck(foldMetrics ui.Reader[TabletopFoldMetrics], stageSize ui.Reader[ui.Size]) {
	if foldMetrics == nil {
		return
	}
	safeArea := ui.Current().SafeArea()
	winSize := ui.Current().Size()

	stageWidth := ui.NewMemo(func() float32 {
		if stageSize != nil {
			if sw := stageSize.Get().Width; sw > 0 {
				return sw
			}
		}
		return winSize.Get().Width
	})

	ui.Show(func() bool {
		return foldMetrics.Get().Active && !w.cropActiveSig.Get() && !w.isStudioMode()
	}, func() {
		deck := ui.Column().
			Label("Tabletop Flex Deck").
			OnPointer(func(ui.PointerEvent) {
				// Absorb stray deck touches so they never leak into video stage gestures.
			}).
			Style(s.Dynamic(func() s.Attr {
				fm := foldMetrics.Get()
				safe := safeArea.Get()
				compact := fm.DeckHeight < 250
				padTop := float32(16)
				padBottom := float32(16) + max(float32(0), safe.Bottom)
				gap := float32(14)
				if compact {
					padTop = 10
					padBottom = float32(10) + max(float32(0), safe.Bottom)
					gap = 8
				}
				padLeft := float32(20) + max(float32(0), safe.Left)
				padRight := float32(20) + max(float32(0), safe.Right)
				return s.Of(
					s.Position(s.Absolute),
					s.Left(0),
					s.Right(0),
					s.Bottom(0),
					s.Height(fm.DeckHeight),
					s.Padding(padTop, padRight, padBottom, padLeft),
					s.Gap(gap),
					s.Align(s.Stretch),
					s.Justify(s.SpaceBetween),
					s.Background(s.Hex("#0D0E12")),
					s.BorderWidth(1, 0, 0, 0),
					s.BorderColor(s.RGBA(255, 255, 255, 0.12)),
					s.Overflow(s.Clip),
				)
			}))

		deck.Children(func() {
			// When Screen Lock is enabled, keep the lower deck inert with only an Unlock button.
			ui.Show(func() bool {
				return w.touchLockedSig != nil && w.touchLockedSig.Get()
			}, func() {
				ui.Column().
					Style(
						s.Grow(1),
						s.Width(s.Fill),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(12),
					).
					Children(func() {
						ui.Text("Touch Controls Locked").Style(
							s.FontSize(13),
							s.FontWeight(s.Medium),
							s.TextColor(s.RGBA(255, 255, 255, 0.62)),
						)
						ui.ButtonBase().
							Label("Flex Deck Unlock").
							OnClick(func() { w.SetTouchLocked(false) }).
							Style(
								s.MinWidth(132),
								s.Height(flexDeckActionPillHeight),
								s.Padding(0, 20),
								s.Radius(22),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Gap(8),
								s.Cursor(s.CursorPointer),
								s.Background(s.RGBA(255, 255, 255, 0.14)),
								s.TextColor(s.RGBA(255, 255, 255, 0.96)),
								s.Hover(s.Background(s.RGBA(255, 255, 255, 0.20))),
								s.Pressed(s.Scale(0.95)),
							).
							Children(func() {
								if ic := mobileUnlockIcon(); ic != nil {
									ui.Icon(ic).PassThrough(true).Style(s.Width(17), s.Height(17), s.NoShrink(true))
								}
								ui.Text("Unlock").PassThrough(true).Style(s.FontSize(14), s.FontWeight(s.Semibold))
							})
					})
			}, func() {
				// 1. Media title & tabular current / total timestamp header
				ui.Row().
					Label("Flex Deck Header").
					Style(
						s.Width(s.Fill),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Gap(12),
					).
					Children(func() {
						ui.Text(func() string {
							return titleFromSnapshot(w.snapSig.Get(), w.useMediaTitleSig.Get())
						}).
							Label("Flex Deck Title").
							Style(
								s.Grow(1),
								s.Shrink(1),
								s.MinWidth(0),
								s.FontSize(15),
								s.FontWeight(s.Semibold),
								s.TextColor(s.RGBA(255, 255, 255, 0.94)),
								s.SingleLine(true),
								s.Ellipsis("…"),
							)

						ui.ButtonBase().
							Label("Flex Deck Time").
							OnClick(func() {
								next := !w.showRemainingSig.Peek()
								w.showRemainingSig.Set(next)
								_ = w.cfg.Set(config.KeyShowRemainingTime, next)
							}).
							Style(
								s.NoShrink(true),
								s.Padding(4, 8),
								s.Radius(8),
								s.Cursor(s.CursorPointer),
								s.Background(s.Transparent),
								s.Hover(s.Background(s.RGBA(255, 255, 255, 0.10))),
							).
							Children(func() {
								ui.Text(func() string {
									snap := w.snapSig.Get()
									primary, total := formatCinemaTimeDisplay(
										snap.Position, snap.Duration, snap.Speed,
										w.showRemainingSig.Get(), w.scaleRemainingSig.Get(), w.timeMillisecondsSig.Get(),
									)
									if !snap.CanSeek() {
										if snap.Live {
											return i18n.T("welcome.card.live")
										}
										return primary
									}
									return fmt.Sprintf("%s / %s", primary, total)
								}).
									PassThrough(true).
									Style(
										s.Font("monospace"),
										s.FontSize(13),
										s.FontWeight(s.Medium),
										s.FontFeatures("tnum"),
										s.TextColor(s.RGBA(255, 255, 255, 0.78)),
										s.NoWrap(true),
									)
							})
					})

				// 2. Full-width finger-friendly scrubber slider
				ui.Box().
					Label("Flex Deck Scrubber").
					Style(
						s.Width(s.Fill),
						s.MinHeight(36),
						s.Align(s.Center),
						s.Justify(s.Center),
					).
					Children(func() {
						ui.Dynamic(func() {
							if !w.snapSig.Get().CanSeek() {
								ui.Text(func() string {
									snap := w.snapSig.Get()
									if snap.Live {
										return i18n.T("welcome.card.live")
									}
									return networkStatusLabel(snap)
								}).Style(
									s.FontSize(12.5),
									s.FontWeight(s.Medium),
									s.TextColor(s.RGBA(255, 255, 255, 0.72)),
								)
								return
							}
							components.PlaySlider(components.PlaySliderProps{
								Position: func() float64 { return w.snapSig.Get().Position },
								Duration: func() float64 { return w.snapSig.Get().Duration },
								Buffered: func() float64 {
									snap := w.snapSig.Get()
									if snap.CacheDuration > 0 {
										return snap.Position + snap.CacheDuration
									}
									return 0
								},
								Chapters:   func() []model.Chapter { return w.snapSig.Get().Chapters },
								LoopStatus: func() model.LoopStatus { return w.snapSig.Get().LoopStatus },
								ABLoopA:    func() float64 { return w.snapSig.Get().ABLoopA },
								ABLoopB:    func() float64 { return w.snapSig.Get().ABLoopB },
								ExactSeek: func() bool {
									return w.cfg.Bool(config.KeyFollowGlobalSeekTypeWhenAdjustSlider) && w.exactSeekSig.Get() == config.SeekOptionExact
								},
								DisableScrolling: w.disablePlayScrSig.Get,
								TouchMode:        w.isMobileChrome,
								Palette:          func() theme.Palette { return theme.Dark },
								StageState:       w.pluginStageSig.Get(),
								OnScrubStart:     w.beginTimelineScrub,
								OnScrubEnd:       w.endTimelineScrub,
								OnSeek: func(sec float64, exact bool) {
									if w.core != nil {
										_ = w.core.SeekAbsolute(sec, exact)
									}
								},
							})
						})
					})

				// 3. Large centered transport cluster (-10s, 64×64 Play/Pause, +10s)
				ui.Row().
					Label("Flex Deck Transport").
					Style(
						s.Width(s.Fill),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(32),
					).
					Children(func() {
						// -10s seek back
						ui.ButtonBase().
							Label("Flex Deck Seek Back 10s").
							Tooltip("-10s").
							OnClick(func() {
								if w.core != nil {
									exact := w.exactSeekSig != nil && w.exactSeekSig.Peek() == config.SeekOptionExact
									_ = w.core.Seek(-10, exact)
								}
								mygo.Haptics.Light()
							}).
							Style(
								s.Width(flexDeckSkipButtonSize),
								s.Height(flexDeckSkipButtonSize),
								s.Radius(flexDeckSkipButtonSize/2),
								s.NoShrink(true),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorPointer),
								s.Background(s.RGBA(255, 255, 255, 0.10)),
								s.TextColor(s.RGBA(255, 255, 255, 0.94)),
								s.Hover(s.Background(s.RGBA(255, 255, 255, 0.18))),
								s.Pressed(s.Scale(0.92), s.Background(s.RGBA(255, 255, 255, 0.24))),
								ui.Animate(cinemaBtnTransition),
							).
							Children(func() {
								ui.Column().PassThrough(true).Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(1)).Children(func() {
									ui.Icon(theme.Icon("backward")).PassThrough(true).Style(s.Width(18), s.Height(18))
									ui.Text("-10s").PassThrough(true).Style(
										s.Font("monospace"),
										s.FontSize(9.5),
										s.FontWeight(s.Semibold),
										s.FontFeatures("tnum"),
										s.TextColor(s.RGBA(255, 255, 255, 0.82)),
									)
								})
							})

						// 64×64 Play / Pause primary hero button
						ui.ButtonBase().
							Label("Flex Deck Play Pause").
							Tooltip(func() string {
								if w.snapSig.Get().State == model.StatePlaying {
									return i18n.T("common.pause")
								}
								return i18n.T("common.play")
							}).
							OnClick(func() {
								w.TogglePlayPause()
								mygo.Haptics.Light()
							}).
							Style(
								s.Width(flexDeckPlayButtonSize),
								s.Height(flexDeckPlayButtonSize),
								s.Radius(flexDeckPlayButtonSize/2),
								s.NoShrink(true),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorPointer),
								s.Background(s.RGBA(255, 255, 255, 0.95)),
								s.TextColor(s.RGB(14, 15, 20)),
								s.Hover(s.Scale(1.04), s.Background(s.RGB(255, 255, 255))),
								s.Pressed(s.Scale(0.94), s.Background(s.RGBA(255, 255, 255, 0.85))),
								s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, 0.36)}),
								ui.Animate(cinemaBtnTransition),
							).
							Children(func() {
								ui.Icon(func() *ui.SVG {
									if w.snapSig.Get().State == model.StatePlaying {
										return theme.Icon("cinema-pause")
									}
									return theme.Icon("cinema-play")
								}).PassThrough(true).Style(s.Width(28), s.Height(28), s.NoShrink(true))
							})

						// +10s seek forward
						ui.ButtonBase().
							Label("Flex Deck Seek Forward 10s").
							Tooltip("+10s").
							OnClick(func() {
								if w.core != nil {
									exact := w.exactSeekSig != nil && w.exactSeekSig.Peek() == config.SeekOptionExact
									_ = w.core.Seek(10, exact)
								}
								mygo.Haptics.Light()
							}).
							Style(
								s.Width(flexDeckSkipButtonSize),
								s.Height(flexDeckSkipButtonSize),
								s.Radius(flexDeckSkipButtonSize/2),
								s.NoShrink(true),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorPointer),
								s.Background(s.RGBA(255, 255, 255, 0.10)),
								s.TextColor(s.RGBA(255, 255, 255, 0.94)),
								s.Hover(s.Background(s.RGBA(255, 255, 255, 0.18))),
								s.Pressed(s.Scale(0.92), s.Background(s.RGBA(255, 255, 255, 0.24))),
								ui.Animate(cinemaBtnTransition),
							).
							Children(func() {
								ui.Column().PassThrough(true).Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(1)).Children(func() {
									ui.Icon(theme.Icon("forward")).PassThrough(true).Style(s.Width(18), s.Height(18))
									ui.Text("+10s").PassThrough(true).Style(
										s.Font("monospace"),
										s.FontSize(9.5),
										s.FontWeight(s.Semibold),
										s.FontFeatures("tnum"),
										s.TextColor(s.RGBA(255, 255, 255, 0.82)),
									)
								})
							})
					})

				// 4. Quick action pills (>= 44 DIP touch targets): Speed, Subtitles, Audio, Lock, Minimize/Exit
				showPillLabels := ui.NewMemo(func() bool {
					return stageWidth.Get() >= 520
				})

				ui.Row().
					Label("Flex Deck Quick Actions").
					Style(
						s.Width(s.Fill),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(10),
					).
					Children(func() {
						// Speed pill + popover
						speedPill := w.flexDeckActionPill(
							"Flex Deck Speed",
							func() *ui.SVG { return theme.Icon("speed") },
							func() string { return FormatCinemaSpeed(w.snapSig.Get().Speed) },
							func() bool { return true }, // Always show numeric speed readout (e.g. "1.0x")
							func() bool { return w.speedPopoverOpen.Get() },
							func() {
								w.setExclusivePopover(w.speedPopoverOpen, !w.speedPopoverOpen.Peek())
							},
						)
						w.renderAnchoredSpeedPopover(speedPill, stageWidth)

						// Subtitles pill + shared Quick Settings popover anchor
						subPill := w.flexDeckActionPill(
							"Flex Deck Subtitles",
							func() *ui.SVG { return theme.Icon("cinema-subtitles") },
							func() string { return i18n.T("osc.subtitles") },
							showPillLabels.Get,
							func() bool {
								if !w.settingsPopoverOpen.Get() {
									return false
								}
								pg := w.settingsPopoverPage.Get()
								return pg == components.QuickSettingsPagePrimarySub || pg == components.QuickSettingsPageSecondarySub
							},
							w.togglePrimarySubtitlePopover,
						)
						w.renderAnchoredQuickSettingsPopover(subPill, stageWidth)

						// Audio pill
						w.flexDeckActionPill(
							"Flex Deck Audio",
							func() *ui.SVG { return theme.Icon("cinema-audio") },
							func() string {
								if t := strings.TrimSpace(i18n.T("common.audio")); t != "" && t != "common.audio" {
									return t
								}
								return "Audio"
							},
							showPillLabels.Get,
							func() bool {
								return w.settingsPopoverOpen.Get() && w.settingsPopoverPage.Get() == components.QuickSettingsPageAudio
							},
							w.toggleAudioTrackPopover,
						)

						// Lock pill
						w.flexDeckActionPill(
							"Flex Deck Lock",
							func() *ui.SVG { return mobileLockIcon() },
							func() string { return "Lock" },
							showPillLabels.Get,
							func() bool { return w.touchLockedSig != nil && w.touchLockedSig.Get() },
							w.ToggleTouchLock,
						)

						// Minimize / Exit pill
						exitLabel := "Exit"
						exitIcon := "x"
						exitAction := w.Close
						if w.IsEmbedded() {
							exitLabel = "Minimize"
							exitIcon = "chevron-down"
							exitAction = w.requestEmbeddedMinimize
						}
						w.flexDeckActionPill(
							"Flex Deck "+exitLabel,
							func() *ui.SVG { return theme.Icon(exitIcon) },
							func() string { return exitLabel },
							showPillLabels.Get,
							nil,
							exitAction,
						)
					})
			})
		})
	})
}

func (w *MainWindow) flexDeckActionPill(
	label string,
	iconFn func() *ui.SVG,
	textFn func() string,
	showText func() bool,
	activeFn func() bool,
	onClick func(),
) ui.Element {
	btn := ui.ButtonBase().
		Label(label).
		Tooltip(label).
		OnClick(func() {
			mygo.Haptics.Selection()
			if onClick != nil {
				onClick()
			}
		}).
		Style(
			s.MinWidth(flexDeckActionPillHeight),
			s.Height(flexDeckActionPillHeight),
			s.Radius(flexDeckActionPillHeight/2),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Gap(7),
			s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			s.Pressed(s.Scale(0.95)),
			ui.Animate(cinemaBtnTransition),
			s.Dynamic(func() s.Attr {
				padX := float32(12)
				if showText != nil && showText() {
					padX = 14
				}
				if activeFn != nil && activeFn() {
					return s.Of(
						s.Padding(0, padX),
						s.Background(s.RGBA(255, 255, 255, 0.22)),
						s.TextColor(s.RGB(255, 255, 255)),
						s.Hover(s.Background(s.RGBA(255, 255, 255, 0.28))),
					)
				}
				return s.Of(
					s.Padding(0, padX),
					s.Background(s.RGBA(255, 255, 255, 0.10)),
					s.TextColor(s.RGBA(255, 255, 255, 0.90)),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.17)), s.TextColor(s.RGB(255, 255, 255))),
				)
			}),
		)
	btn.Children(func() {
		ui.Icon(iconFn).PassThrough(true).Style(s.Width(17), s.Height(17), s.NoShrink(true))
		ui.Show(func() bool {
			return showText != nil && showText()
		}, func() {
			ui.Text(textFn).PassThrough(true).Style(
				s.FontSize(13),
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.NoWrap(true),
			)
		})
	})
	return btn
}
