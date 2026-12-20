package mainwin

import (
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// cinemaScrimGradient renders the smooth dark bottom-to-top cinema vignette scrim.
// MyGo linear gradients follow CSS angles where 0deg points upward (At: 0 = bottom, At: 1 = top).
var cinemaScrimGradient = ui.LinearGradient{
	Angle: 0,
	Stops: []ui.GradientStop{
		{Color: s.RGBA(0, 0, 0, 0.72), At: 0},
		{Color: s.RGBA(0, 0, 0, 0.36), At: 0.55},
		{Color: s.Transparent, At: 1},
	},
}

var cinemaBtnTransition = &ui.Transition{
	Animation: ui.Animation{Duration: 130 * time.Millisecond, Ease: ui.EaseOut},
	Colors:    true,
	Pose:      true,
}

// CinemaSpeedPresets lists the playback speeds exposed in the cinema speed popover.
var CinemaSpeedPresets = components.SpeedPresets

// FormatCinemaTime formats seconds as fixed-width HH:MM:SS (e.g. "00:00:04", "00:07:26").
func FormatCinemaTime(sec float64) string {
	if math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 {
		sec = 0
	}
	total := int64(math.Floor(sec))
	h := total / 3600
	m := (total % 3600) / 60
	sc := total % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, sc)
}

// FormatCinemaRightTime formats duration or remaining time as HH:MM:SS (e.g. "00:07:26" or "-00:07:22").
func FormatCinemaRightTime(pos, dur, speed float64, showRemaining, scaleRemaining bool) string {
	if dur <= 0 || math.IsNaN(dur) || math.IsInf(dur, 0) {
		return "00:00:00"
	}
	if !showRemaining {
		return FormatCinemaTime(dur)
	}
	rem := max(0, dur-pos)
	if scaleRemaining && speed > 0 {
		rem /= speed
	}
	return "-" + FormatCinemaTime(rem)
}

// FormatCinemaSpeed formats playback speed for the cinema control bar (e.g. "1.0x", "1.25x", "2.0x").
func FormatCinemaSpeed(speed float64) string {
	if speed <= 0 || math.IsNaN(speed) || math.IsInf(speed, 0) {
		speed = 1.0
	}
	rounded := math.Round(speed*100) / 100
	if math.Abs(rounded*10-math.Round(rounded*10)) < 0.001 {
		return fmt.Sprintf("%.1fx", rounded)
	}
	return fmt.Sprintf("%.2fx", rounded)
}

func cinemaVolumeIconName(volume float64, muted bool) string {
	if muted || volume <= 0 {
		return "cinema-volume-mute"
	}
	if volume < 50 {
		return "cinema-volume-low"
	}
	return "cinema-volume"
}

// renderCinemaBottomOSC renders BeePlayer's signature bottom-scrim cinema control bar:
//   - Smooth bottom-to-top dark gradient scrim anchored flush at bottom
//   - Row 1: Monospace HH:MM:SS | full-width PlaySlider (circular white knob) | Monospace HH:MM:SS (click for remaining)
//   - Row 2: [Speaker + 1.0x] | Dead-Center Play/Pause | [Audio + Subtitles + Fullscreen]
func (w *MainWindow) renderCinemaBottomOSC() {
	bar := ui.Column().
		Label("Bottom Playback Controls").
		IgnoreInput(func() bool { return !w.shouldShowFadeableControls() }).
		OnHover(w.setControlsHovered).
		Style(s.Of(
			s.Position(s.Absolute),
			s.Left(0), s.Right(0), s.Bottom(0),
			s.Width(s.Fill),
			s.MinHeight(106),
			s.Justify(s.End),
			s.Padding(28, 22, 14, 22),
			s.Gap(12),
			ui.GradientFill(cinemaScrimGradient),
			ui.Animate(fadeTransition),
		)).
		Style(s.Dynamic(func() s.Attr {
			if w.shouldShowFadeableControls() {
				return s.Of(s.Opacity(1), s.Y(0))
			}
			return s.Of(s.Opacity(0), s.Y(8))
		}))

	bar.Children(func() {
		// Row 1: Full-width seek bar with HH:MM:SS timestamps on both sides
		w.renderCinemaTimelineRow()

		// Row 2: 3-zone mathematically centered transport bar
		ui.Row().
			Style(s.Of(s.Width(s.Fill), s.Align(s.Center))).
			Children(func() {
				// Left Zone: Outlined Speaker | 1.0x Speed
				ui.Row().
					Style(s.Of(
						s.Grow(1),
						s.Basis(0),
						s.MinWidth(0),
						s.Align(s.Center),
						s.Justify(s.Start),
						s.Gap(18),
					)).
					Children(func() {
						w.renderCinemaVolumeControl()
						w.renderCinemaSpeedControl()
					})

				// Center Zone: Mathematically centered pure white Play/Pause icon (zero box background)
				ui.Row().
					Style(s.Of(
						s.Shrink(0),
						s.Align(s.Center),
						s.Justify(s.Center),
					)).
					Children(func() {
						isPlaying := func() bool { return w.snapSig.Get().State == model.StatePlaying }
						w.cinemaIconButton(cinemaIconButtonOpts{
							Label: "Play or Pause",
							TooltipFunc: func() string {
								if isPlaying() {
									return "Pause"
								}
								return "Play"
							},
							IconFunc: func() *ui.SVG {
								if isPlaying() {
									return theme.Icon("cinema-pause")
								}
								return theme.Icon("cinema-play")
							},
							ButtonSize: 34,
							IconSize:   25,
							HitSlop:    6,
							Color:      s.RGB(255, 255, 255),
							NoHoverBg:  true,
							OnClick: func() {
								if w.core != nil {
									_ = w.core.TogglePause()
								}
							},
						})
					})

				// Right Zone: Audio Waveform-in-Circle | Subtitles Box | 4-Corner Fullscreen
				ui.Row().
					Style(s.Of(
						s.Grow(1),
						s.Basis(0),
						s.MinWidth(0),
						s.Align(s.Center),
						s.Justify(s.End),
						s.Gap(18),
					)).
					Children(func() {
						w.cinemaIconButton(cinemaIconButtonOpts{
							Label:      "Audio",
							Tooltip:    "Audio Settings",
							IconFunc:   func() *ui.SVG { return theme.Icon("cinema-audio") },
							ButtonSize: 28,
							IconSize:   22,
							HitSlop:    4,
							ActiveFunc: func() bool { return w.isSidebarShowing(appuib.SidebarAudio) },
							Color:      s.RGBA(255, 255, 255, 0.94),
							OnClick:    func() { w.toggleSidebarTab(appuib.SidebarAudio) },
						})

						w.cinemaIconButton(cinemaIconButtonOpts{
							Label:      "Subtitles",
							Tooltip:    "Subtitle Settings",
							IconFunc:   func() *ui.SVG { return theme.Icon("cinema-subtitles") },
							ButtonSize: 28,
							IconSize:   22,
							HitSlop:    4,
							ActiveFunc: func() bool { return w.isSidebarShowing(appuib.SidebarSubtitles) },
							Color:      s.RGBA(255, 255, 255, 0.94),
							OnClick:    func() { w.toggleSidebarTab(appuib.SidebarSubtitles) },
						})

						w.cinemaIconButton(cinemaIconButtonOpts{
							Label: "Full Screen",
							TooltipFunc: func() string {
								if w.isFullScreenSig.Get() {
									return "Exit Full Screen"
								}
								return "Full Screen"
							},
							IconFunc: func() *ui.SVG {
								if w.isFullScreenSig.Get() {
									return theme.Icon("cinema-exit-fs")
								}
								return theme.Icon("cinema-fullscreen")
							},
							ButtonSize: 28,
							IconSize:   20,
							HitSlop:    4,
							ActiveFunc: w.isFullScreenSig.Get,
							Color:      s.RGBA(255, 255, 255, 0.94),
							OnClick: func() {
								if w.actions.ToggleFullScreen != nil {
									w.actions.ToggleFullScreen(w.core)
								} else {
									w.ToggleFullScreen()
								}
							},
						})
					})
			})
	})
}

type cinemaIconButtonOpts struct {
	Label       string
	Tooltip     string
	TooltipFunc func() string
	IconFunc    func() *ui.SVG
	ButtonSize  float32
	IconSize    float32
	HitSlop     float32
	ActiveFunc  func() bool
	Color       s.Color
	NoHoverBg   bool
	OnClick     func()
}

func (w *MainWindow) cinemaIconButton(opts cinemaIconButtonOpts) ui.Element {
	hoverAttr := s.Hover(s.Scale(1.07), s.TextColor(s.RGB(255, 255, 255)), s.Background(s.RGBA(255, 255, 255, 0.11)))
	pressAttr := s.Pressed(s.Scale(0.92), s.Background(s.RGBA(255, 255, 255, 0.18)))
	if opts.NoHoverBg {
		hoverAttr = s.Hover(s.Scale(1.08), s.TextColor(s.RGB(255, 255, 255)))
		pressAttr = s.Pressed(s.Scale(0.92))
	}

	btn := ui.ButtonBase().
		Label(opts.Label).
		Style(s.Of(
			s.Width(opts.ButtonSize),
			s.Height(opts.ButtonSize),
			s.Radius(opts.ButtonSize/2),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Background(s.Transparent),
			s.Cursor(s.CursorPointer),
			hoverAttr,
			pressAttr,
			ui.Animate(cinemaBtnTransition),
		)).
		Style(s.Dynamic(func() s.Attr {
			fg := opts.Color
			if opts.ActiveFunc != nil && opts.ActiveFunc() {
				fg = w.palette().Accent
			}
			if opts.HitSlop > 0 {
				return s.Of(s.TextColor(fg), s.HitSlop(opts.HitSlop))
			}
			return s.TextColor(fg)
		}))

	if opts.TooltipFunc != nil {
		btn.Tooltip(opts.TooltipFunc)
	} else if opts.Tooltip != "" {
		btn.Tooltip(opts.Tooltip)
	}
	if opts.OnClick != nil {
		btn.OnClick(opts.OnClick)
	}

	btn.Children(func() {
		ui.Icon(opts.IconFunc).Style(s.Of(s.Width(opts.IconSize), s.Height(opts.IconSize)))
	})
	return btn
}

func (w *MainWindow) renderCinemaTimelineRow() {
	var sliderEl ui.Element

	ui.Row().
		Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(12))).
		Children(func() {
			// Left timestamp: HH:MM:SS (e.g. 00:00:04)
			ui.Text(func() string {
				return FormatCinemaTime(w.snapSig.Get().Position)
			}).Style(s.Of(
				s.Font("monospace"),
				s.FontSize(12.5),
				s.FontFeatures("tnum"),
				s.TextColor(s.RGBA(255, 255, 255, 0.92)),
				s.NoWrap(true),
			))

			// Full-width PlaySlider with circular white knob
			sliderEl = components.PlaySlider(components.PlaySliderProps{
				Position: func() float64 { return w.snapSig.Get().Position },
				Duration: func() float64 { return w.snapSig.Get().Duration },
				Buffered: func() float64 {
					snap := w.snapSig.Get()
					if snap.CacheDuration > 0 {
						return snap.Position + snap.CacheDuration
					}
					return 0
				},
				Chapters:         func() []model.Chapter { return w.snapSig.Get().Chapters },
				ShowChapters:     w.showChaptersSig.Get,
				LoopStatus:       func() model.LoopStatus { return w.snapSig.Get().LoopStatus },
				ABLoopA:          func() float64 { return w.snapSig.Get().ABLoopA },
				ABLoopB:          func() float64 { return w.snapSig.Get().ABLoopB },
				ExactSeek:        func() bool { return w.exactSeekSig.Get() == config.SeekOptionExact },
				DisableScrolling: w.disablePlayScrSig.Get,
				Palette:          func() theme.Palette { return theme.Dark },
				OnScrubStart: func() {
					w.clearThumbnailPeek()
					if w.core != nil {
						w.scrubWasPaused = w.core.Info.Snapshot().State == model.StatePaused
						if !w.scrubWasPaused {
							_ = w.core.Pause()
						}
					}
				},
				OnScrubEnd: func() {
					if w.core != nil && !w.scrubWasPaused {
						_ = w.core.Resume()
					}
				},
				OnSeek: func(sec float64, exact bool) {
					if w.core != nil {
						_ = w.core.SeekAbsolute(sec, exact)
					}
				},
				OnLoopAChange: func(sec float64) {
					if w.core != nil {
						_ = w.core.SetABLoopA(sec)
					}
				},
				OnLoopBChange: func(sec float64) {
					if w.core != nil {
						_ = w.core.SetABLoopB(sec)
					}
				},
				OnHover: func(sec float64, relX float32) {
					bounds := sliderEl.Bounds()
					snap := w.snapSig.Peek()
					var thumb *model.Thumbnail
					if w.core != nil && w.core.Info != nil {
						thumb = w.core.Info.ThumbnailAt(sec)
					}
					chTitle := ""
					if ch, ok := components.ChapterAtTime(snap.Chapters, sec); ok {
						chTitle = ch.Title
					}
					w.peekStateSig.Set(components.ThumbnailPeekState{
						Visible:      true,
						TimeSec:      sec,
						AnchorX:      bounds.X + relX,
						AnchorY:      bounds.Y,
						Thumbnail:    thumb,
						ChapterTitle: chTitle,
					})
				},
				OnHoverExit: w.clearThumbnailPeek,
			})

			// Right timestamp: HH:MM:SS (e.g. 00:07:26, click toggles remaining -00:07:22)
			ui.ButtonBase().
				Label("Toggle Remaining Time").
				Tooltip("Click to toggle remaining time").
				Style(s.Of(
					s.Cursor(s.CursorPointer),
					s.Background(s.Transparent),
					s.Padding(2, 4),
					s.Radius(5),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11))),
					s.Pressed(s.Scale(0.95), s.Background(s.RGBA(255, 255, 255, 0.17))),
					ui.Animate(cinemaBtnTransition),
				)).
				OnClick(func() {
					next := !w.showRemainingSig.Peek()
					w.showRemainingSig.Set(next)
					_ = w.cfg.Set(config.KeyShowRemainingTime, next)
				}).
				Children(func() {
					ui.Text(func() string {
						snap := w.snapSig.Get()
						return FormatCinemaRightTime(
							snap.Position, snap.Duration, snap.Speed,
							w.showRemainingSig.Get(), w.scaleRemainingSig.Get(),
						)
					}).Style(s.Of(
						s.Font("monospace"),
						s.FontSize(12.5),
						s.FontFeatures("tnum"),
						s.TextColor(s.RGBA(255, 255, 255, 0.92)),
						s.NoWrap(true),
					))
				})
		})
}

func (w *MainWindow) setExclusivePopover(target *ui.Signal[bool], open bool) {
	if !open {
		target.Set(false)
		return
	}
	for _, sig := range []*ui.Signal[bool]{w.volumePopoverOpen, w.speedPopoverOpen} {
		if sig != target && sig.Peek() {
			sig.Set(false)
		}
	}
	target.Set(true)
}

func (w *MainWindow) styleCinemaPopover(panel ui.Element) {
	components.StyleCinemaPopoverSurface(panel, components.CinemaPopoverRadius, func() bool { return true })
	panel.OnHover(w.setControlsHovered)
}

func (w *MainWindow) renderCinemaVolumeControl() {
	c := ui.Current()
	anchorHovered := false
	panelHovered := false
	var closeTimer func()

	cancelClose := func() {
		if closeTimer != nil {
			closeTimer()
			closeTimer = nil
		}
	}
	scheduleClose := func() {
		cancelClose()
		closeTimer = c.After(200*time.Millisecond, func() {
			closeTimer = nil
			if !anchorHovered && !panelHovered {
				w.volumePopoverOpen.Set(false)
			}
		})
	}
	ui.OnCleanup(cancelClose)

	getVol := func() float64 { return w.snapSig.Get().Volume }
	getMax := func() float64 { return w.maxVolumeSig.Get() }
	getMuted := func() bool { return w.snapSig.Get().Muted }

	speakerBtn := w.cinemaIconButton(cinemaIconButtonOpts{
		Label: "Toggle Mute",
		TooltipFunc: func() string {
			if getMuted() {
				return "Unmute"
			}
			return fmt.Sprintf("Mute (%.0f%%)", getVol())
		},
		IconFunc: func() *ui.SVG {
			return theme.Icon(cinemaVolumeIconName(getVol(), getMuted()))
		},
		ButtonSize: 28,
		IconSize:   22,
		HitSlop:    4,
		Color:      s.RGBA(255, 255, 255, 0.94),
		OnClick: func() {
			if w.core != nil {
				_ = w.core.ToggleMute()
			}
		},
	})

	speakerBtn.
		OnHover(func(in bool) {
			anchorHovered = in
			if in {
				cancelClose()
				if !w.speedPopoverOpen.Peek() {
					w.setExclusivePopover(w.volumePopoverOpen, true)
				}
			} else if !panelHovered {
				scheduleClose()
			}
		}).
		OnScroll(func(ev ui.ScrollEvent) bool {
			if w.disableVolScrSig.Peek() {
				return true
			}
			_, dy := ev.Distance()
			if dy == 0 {
				return false
			}
			next := components.ClampVolume(w.snapSig.Peek().Volume-float64(dy)*0.15, w.maxVolumeSig.Peek())
			if w.core != nil {
				_ = w.core.SetVolume(next)
			}
			return true
		})

	ui.PopoverBase(speakerBtn, w.volumePopoverOpen, func(panel ui.Element) {
		w.styleCinemaPopover(panel)
		panel.
			OnHover(func(in bool) {
				panelHovered = in
				w.setControlsHovered(in)
				if in {
					cancelClose()
				} else if !anchorHovered {
					scheduleClose()
				}
			}).
			Style(s.Of(
				s.Padding(12, 16),
				s.Align(s.Center),
			)).
			Children(func() {
				sliderVal := ui.NewSignal(ui.Untrack(func() float64 {
					return components.ClampVolume(getVol(), getMax())
				}))
				dragging := ui.NewSignal(false)

				ui.Watch(func() float64 {
					return components.ClampVolume(getVol(), getMax())
				}, func(v, _ float64) {
					if !dragging.Peek() && math.Abs(sliderVal.Peek()-v) > 0.01 {
						sliderVal.Set(v)
					}
				})

				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(10))).Children(func() {
					var track ui.Element
					track = ui.SliderBase(sliderVal, 0.0, getMax).
						Label("Volume").
						Style(s.Of(
							s.Width(110),
							s.Height(20),
							s.Cursor(s.CursorPointer),
						)).
						OnPointer(func(ev ui.PointerEvent) {
							switch ev.Kind {
							case ui.PointerPress:
								if ev.Button == 0 {
									dragging.Set(true)
								}
							case ui.PointerRelease, ui.PointerCancel:
								dragging.Set(false)
							}
						}).
						OnScroll(func(ev ui.ScrollEvent) bool {
							if w.disableVolScrSig.Peek() {
								return true
							}
							_, dy := ev.Distance()
							next := components.ClampVolume(getVol()-float64(dy)*0.15, getMax())
							sliderVal.Set(next)
							if w.core != nil {
								_ = w.core.SetVolume(next)
							}
							return true
						})

					ui.Watch(sliderVal.Get, func(next, _ float64) {
						if w.core != nil {
							cur := ui.Untrack(func() float64 { return components.ClampVolume(getVol(), getMax()) })
							if dragging.Peek() || math.Abs(next-cur) > 0.5 {
								_ = w.core.SetVolume(components.ClampVolume(next, ui.Untrack(getMax)))
							}
						}
					})

					track.Draw(func(p *ui.Painter, r ui.Rect) {
						if r.W <= 0 || r.H <= 0 {
							return
						}
						maxV := ui.Untrack(getMax)
						muted := ui.Untrack(getMuted)
						vol := sliderVal.Peek()
						if muted {
							vol = 0
						}
						ratio := float32(max(0, min(1, vol/max(1, maxV))))
						const (
							barH     = float32(3.0)
							knobSize = float32(12.0)
						)
						barY := r.Y + (r.H-barH)/2
						barRadius := barH / 2
						usable := max(0, r.W-knobSize)
						knobX := r.X + ratio*usable
						fillW := max(0, min(r.W, (knobX+knobSize/2)-r.X))

						p.Fill(ui.Rect{X: r.X, Y: barY, W: r.W, H: barH}, s.RGBA(255, 255, 255, 0.28), barRadius)
						filledCol := s.RGB(255, 255, 255)
						if vol > 100 && !muted {
							filledCol = ui.Untrack(w.palette).Accent
						}
						if fillW > 0 {
							p.Fill(ui.Rect{X: r.X, Y: barY, W: fillW, H: barH}, filledCol, barRadius)
						}
						knobRect := ui.Rect{X: knobX, Y: r.Y + (r.H-knobSize)/2, W: knobSize, H: knobSize}
						p.Shadow(knobRect, knobSize/2, 0, 1, 3, 0, s.RGBA(0, 0, 0, 0.35))
						p.Fill(knobRect, s.RGB(255, 255, 255), knobSize/2)
					})

					ui.Effect(func() {
						_ = sliderVal.Get()
						_ = getMax()
						_ = getMuted()
						track.Repaint()
					})

					ui.Text(func() string {
						if getMuted() {
							return "0%"
						}
						return fmt.Sprintf("%.0f%%", getVol())
					}).Style(s.Of(
						s.MinWidth(34),
						s.Font("monospace"),
						s.FontSize(12),
						s.FontFeatures("tnum"),
						s.TextColor(s.RGBA(255, 255, 255, 0.90)),
						s.TextAlign(s.End),
						s.NoWrap(true),
					))
				})
			})
	}, ui.Placement{Side: ui.SideTop, Align: s.Start, Offset: 12, EdgeMargin: 12})
}

func (w *MainWindow) renderCinemaSpeedControl() {
	var speedWheel components.SpeedWheelAccumulator
	lastSpeed := components.ClampSpeed(ui.Untrack(func() float64 { return w.snapSig.Get().Speed }))
	ui.Watch(func() float64 { return w.snapSig.Get().Speed }, func(v, _ float64) {
		lastSpeed = components.ClampSpeed(v)
	})

	speedBtn := ui.ButtonBase().
		Label("Playback Speed").
		Tooltip("Playback Speed").
		Style(s.Of(
			s.Cursor(s.CursorPointer),
			s.Padding(3, 6),
			s.Radius(6),
			s.Hover(s.Background(s.RGBA(255, 255, 255, 0.13))),
			s.Pressed(s.Scale(0.94), s.Background(s.RGBA(255, 255, 255, 0.20))),
			ui.Animate(cinemaBtnTransition),
		)).
		Style(s.Dynamic(func() s.Attr {
			if w.speedPopoverOpen.Get() {
				return s.Background(s.RGBA(255, 255, 255, 0.14))
			}
			return s.Background(s.Transparent)
		})).
		OnClick(func() {
			w.setExclusivePopover(w.speedPopoverOpen, !w.speedPopoverOpen.Peek())
		}).
		OnScroll(func(ev ui.ScrollEvent) bool {
			if next, ok := speedWheel.Apply(ev, lastSpeed, time.Now()); ok {
				if w.core != nil && w.core.SetSpeed(next) == nil {
					lastSpeed = next
				}
			}
			return true
		})

	speedBtn.Children(func() {
		ui.Text(func() string {
			return FormatCinemaSpeed(w.snapSig.Get().Speed)
		}).Style(s.Dynamic(func() s.Attr {
			col := s.RGBA(255, 255, 255, 0.94)
			if w.speedPopoverOpen.Get() {
				col = w.palette().Accent
			}
			return s.Of(
				s.Font("monospace"),
				s.FontSize(13.5),
				s.FontFeatures("tnum"),
				s.TextColor(col),
				s.NoWrap(true),
			)
		}))
	})

	ui.PopoverBase(speedBtn, w.speedPopoverOpen, func(panel ui.Element) {
		components.SpeedPopoverContent(panel, components.SpeedPopoverProps{
			Speed:          func() float64 { return w.snapSig.Get().Speed },
			UseLiquidGlass: func() bool { return true },
			Palette:        w.palette,
			OnHover:        w.setControlsHovered,
			OnSpeedChange: func(sp float64) {
				if w.core != nil {
					_ = w.core.SetSpeed(sp)
				}
			},
		})
	}, ui.Placement{Side: ui.SideTop, Align: s.Start, Offset: 12, EdgeMargin: 12})
}
