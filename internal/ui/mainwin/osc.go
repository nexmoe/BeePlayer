package mainwin

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

func oscGlassMaterial(useLiquidGlass, isDark bool) ui.Material {
	if useLiquidGlass {
		tint := s.RGBA(24, 24, 28, 0.42)
		if !isDark {
			tint = s.RGBA(245, 245, 248, 0.52)
		}
		return glass.Glass{
			Style:   glass.Regular,
			Tint:    tint,
			Clarity: 0.15,
		}
	}
	return glass.Blur{Radius: 20}
}

// FloatingOSCMetrics returns exact IINA 1.5+ Floating OSC dimensions (standard 460x67, compact 420x60).
func FloatingOSCMetrics(compact bool) (width, height, radius, padTop, padBottom, padH float32) {
	if compact {
		return 420, 60, 12, 9, 6, 10
	}
	return 460, 67, 12, 12, 8, 12
}

// FloatingOSCPosition calculates clamped pixel top-left coordinates for the draggable
// floating OSC card from normalized horizontal (0..1 center) and vertical (0..1 bottom) ratios.
func FloatingOSCPosition(normX, normY float64, cardW, cardH, winW, winH float32) (left, top float32) {
	const (
		marginX   = float32(10)
		marginTop = float32(46)
		marginBot = float32(10)
	)
	if winW <= 0 || winH <= 0 {
		return marginX, marginTop
	}
	cx := float32(clamp01(normX)) * winW
	left = cx - cardW/2
	maxLeft := max(marginX, winW-cardW-marginX)
	if left < marginX {
		left = marginX
	} else if left > maxLeft {
		left = maxLeft
	}

	bottomOffset := float32(clamp01(normY)) * winH
	top = winH - cardH - bottomOffset
	maxTop := max(marginTop, winH-cardH-marginBot)
	if top < marginTop {
		top = marginTop
	} else if top > maxTop {
		top = maxTop
	}
	return left, top
}

// SnapFloatingHorizontal snaps a floating OSC normalized X coordinate to 0.5 when within
// thresholdPx of horizontal center and stickToCenter is enabled.
func SnapFloatingHorizontal(left, cardW, winW, thresholdPx float32, stickToCenter bool) (snappedLeft float32, normX float64) {
	if winW <= 0 {
		return left, 0.5
	}
	centerLeft := (winW - cardW) / 2
	if stickToCenter && float32(math.Abs(float64(left-centerLeft))) <= thresholdPx {
		return centerLeft, 0.5
	}
	return left, clamp01(float64(left+cardW/2) / float64(winW))
}

// ToolbarButtonMetrics computes OSC toolbar button dimensions, automatically shrinking
// when 5 buttons are configured (matching IINA's floating OSC compact sizing).
func ToolbarButtonMetrics(buttonCount int, compact bool) (btnSize, iconSize float32) {
	btnSize = 24
	iconSize = 15.5
	if compact {
		btnSize = 20
		iconSize = 13.5
	}
	if buttonCount >= 5 {
		btnSize = max(18, btnSize-3)
		iconSize = max(12, iconSize-1.5)
	}
	return btnSize, iconSize
}

// FormatRightTimeLabel formats either total duration or remaining time (optionally
// scaled by playback speed when scaleRemaining is true).
func FormatRightTimeLabel(pos, dur, speed float64, showRemaining, scaleRemaining bool) string {
	if dur <= 0 {
		return "--:--"
	}
	if !showRemaining {
		return model.FormatVideoTime(dur, false)
	}
	rem := max(0, dur-pos)
	if scaleRemaining && speed > 0 {
		rem /= speed
	}
	return "-" + model.FormatVideoTime(rem, false)
}

func (w *MainWindow) effectiveToolbarButtons() []config.ToolBarButton {
	raw := w.toolbarBtnsSig.Get()
	liveAvail := w.extras.SupportsLiveText() || w.liveTextEnabledSig.Get()
	out := make([]config.ToolBarButton, 0, len(raw))
	for _, b := range raw {
		if b == config.ToolBarButtonLiveText && !liveAvail {
			continue
		}
		out = append(out, b)
	}
	return out
}

func (w *MainWindow) renderOverlayOSC(winSize ui.Reader[ui.Size]) {
	ui.Show(func() bool {
		return w.oscPosSig.Get() == config.OSCPositionFloating && !w.cropActiveSig.Get()
	}, func() {
		w.renderFloatingOSC(winSize)
	})

	ui.Show(func() bool {
		return w.oscPosSig.Get() == config.OSCPositionBottom && !w.isBottomOutside() && !w.cropActiveSig.Get()
	}, func() {
		w.renderBottomOSC(true)
	})

	ui.Show(func() bool {
		return w.oscPosSig.Get() == config.OSCPositionMinimal && !w.cropActiveSig.Get()
	}, func() {
		w.renderMinimalOSC(winSize)
	})
}

// 1. Floating OSC (default IINA layout): freely draggable rounded Liquid Glass card.
func (w *MainWindow) renderFloatingOSC(winSize ui.Reader[ui.Size]) {
	dragging := false
	var dragGrabDX, dragGrabDY float32

	card := ui.Column().
		Label("Floating Playback Controls").
		IgnoreInput(func() bool { return !w.shouldShowFadeableControls() }).
		OnHover(func(in bool) {
			w.setControlsHovered(in)
		}).
		Style(s.Of(ui.Animate(fadeTransition))).
		Style(s.Dynamic(func() s.Attr {
			pal := w.palette()
			dark := titlebarIsDark(pal)
			baseW, cardH, rad, padT, padB, padH := FloatingOSCMetrics(w.compactUISig.Get())
			sz := winSize.Get()
			cardW := min(baseW, max(240, sz.Width-24))
			left, top := FloatingOSCPosition(w.floatPosXSig.Get(), w.floatPosYSig.Get(), cardW, cardH, sz.Width, sz.Height)

			op := float32(0)
			if w.shouldShowFadeableControls() {
				op = 1
			}
			rim := s.RGBA(255, 255, 255, 0.14)
			if !dark {
				rim = s.RGBA(0, 0, 0, 0.12)
			}
			return s.Of(
				s.Position(s.Absolute),
				s.Left(left),
				s.Top(top),
				s.Width(cardW),
				s.MinHeight(cardH),
				s.Padding(padT, padH, padB, padH),
				s.Radius(rad),
				s.Gap(6),
				s.Opacity(op),
				s.BorderWidth(1),
				s.BorderColor(rim),
				s.Shadow(s.BoxShadow{Y: 6, Blur: 22, Color: s.RGBA(0, 0, 0, 0.42)}),
			)
		})).
		MaterialFunc(func() ui.Material {
			return oscGlassMaterial(w.liquidGlassOSCSig.Get(), titlebarIsDark(w.palette()))
		})

	card.Draw(func(p *ui.Painter, r ui.Rect) {
		if ui.Untrack(w.liquidGlassOSCSig.Get) {
			return
		}
		dark := titlebarIsDark(ui.Untrack(w.palette))
		_, _, rad, _, _, _ := FloatingOSCMetrics(ui.Untrack(w.compactUISig.Get))
		bg := s.RGBA(26, 26, 30, 0.68)
		if !dark {
			bg = s.RGBA(245, 245, 248, 0.78)
		}
		p.Fill(r, bg, rad)
	})

	card.OnPointer(func(ev ui.PointerEvent) {
		sz := winSize.Peek()
		baseW, cardH, _, _, _, _ := FloatingOSCMetrics(w.compactUISig.Peek())
		cardW := min(baseW, max(240, sz.Width-24))

		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			dragging = true
			curLeft, curTop := FloatingOSCPosition(w.floatPosXSig.Peek(), w.floatPosYSig.Peek(), cardW, cardH, sz.Width, sz.Height)
			dragGrabDX = ev.Window.X - curLeft
			dragGrabDY = ev.Window.Y - curTop
			w.cancelControlsAutoHide()

		case ui.PointerMove:
			if !dragging || sz.Width <= 0 || sz.Height <= 0 {
				return
			}
			rawLeft := ev.Window.X - dragGrabDX
			rawTop := ev.Window.Y - dragGrabDY
			_, normX := SnapFloatingHorizontal(rawLeft, cardW, sz.Width, 6, w.stickToCenterSig.Peek())
			normY := clamp01(float64(sz.Height-cardH-rawTop) / float64(sz.Height))
			w.floatPosXSig.Set(normX)
			w.floatPosYSig.Set(normY)

		case ui.PointerRelease, ui.PointerCancel:
			if !dragging {
				return
			}
			dragging = false
			_ = w.cfg.Set(config.KeyControlBarPositionHorizontal, w.floatPosXSig.Peek())
			_ = w.cfg.Set(config.KeyControlBarPositionVertical, w.floatPosYSig.Peek())
			w.scheduleControlsAutoHide()
		}
	})

	card.Children(func() {
		// Top row (oscTopView): Volume (leading ~94px) | Play & Arrows (center) | Customizable Toolbar (trailing)
		ui.Row().
			Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8))).
			Children(func() {
				// Leading: horizontal VolumeControl ([mute 16px] + 4px gap + [slider 70px])
				ui.Row().Style(s.Of(s.Align(s.Center), s.MinWidth(94))).Children(func() {
					w.renderVolumeControl(70)
				})

				// Center: Speed/Playlist/Seek arrows + Play/Pause + Speed badge
				w.renderPlayTransport(true, false, true)

				// Trailing: Clean borderless customizable toolbar icons
				ui.Row().Style(s.Of(s.Align(s.Center), s.Justify(s.End), s.MinWidth(94), s.Gap(2))).Children(func() {
					w.renderToolbarButtons(true)
				})
			})

		// Bottom row (oscBottomView): Left time (46px) + PlaySlider (Grow 1) + Right time (46px)
		w.renderTimelineRow()
	})
}

// 2. Top OSC: integrated directly beneath the titlebar.
func (w *MainWindow) renderTopOSC() {
	ui.Row().
		Label("Top Playback Controls").
		Style(s.Dynamic(func() s.Attr {
			m := w.metrics()
			return s.Of(
				s.Width(s.Fill),
				s.Padding(4, m.PadMD, 8, m.PadMD),
				s.Align(s.Center),
				s.Gap(10),
			)
		})).
		Children(func() {
			w.renderPlayTransport(false, false, false)
			ui.Row().Style(s.Of(s.Grow(1), s.Align(s.Center))).Children(func() {
				w.renderTimelineRow()
			})
			w.renderToolbarButtons(false)
			w.renderVolumeControl(70)
		})
}

// 3. Bottom OSC: full-width bottom bar (overlaid inside video OR docked cleanly outside video).
func (w *MainWindow) renderBottomOSC(overlaid bool) {
	bar := ui.Row().
		Label("Bottom Playback Controls").
		OnHover(func(in bool) {
			if overlaid {
				w.setControlsHovered(in)
			}
		}).
		Style(s.Of(ui.Animate(fadeTransition))).
		Style(s.Dynamic(func() s.Attr {
			pal := w.palette()
			m := w.metrics()
			padV := float32(10)
			if m.Compact {
				padV = 7
			}
			attrs := []s.Attr{
				s.Width(s.Fill),
				s.Padding(padV, m.PadMD),
				s.Align(s.Center),
				s.Gap(12),
				s.BorderWidth(1, 0, 0, 0),
				s.BorderColor(pal.BorderSubtle),
			}
			if overlaid {
				op := float32(0)
				if w.shouldShowFadeableControls() {
					op = 1
				}
				attrs = append(attrs,
					s.Position(s.Absolute),
					s.Left(0), s.Right(0), s.Bottom(0),
					s.Opacity(op),
				)
			} else {
				attrs = append(attrs, s.Background(pal.SurfaceBg))
			}
			return s.Of(attrs...)
		}))

	if overlaid {
		bar.IgnoreInput(func() bool { return !w.shouldShowFadeableControls() })
		bar.MaterialFunc(func() ui.Material {
			return oscGlassMaterial(w.liquidGlassOSCSig.Get(), titlebarIsDark(w.palette()))
		})
		bar.Draw(func(p *ui.Painter, r ui.Rect) {
			if ui.Untrack(w.liquidGlassOSCSig.Get) {
				return
			}
			bg := s.RGBA(26, 26, 30, 0.68)
			if !titlebarIsDark(ui.Untrack(w.palette)) {
				bg = s.RGBA(245, 245, 248, 0.78)
			}
			p.Fill(r, bg, 0)
		})
	}

	bar.Children(func() {
		w.renderPlayTransport(false, false, false)
		ui.Row().Style(s.Of(s.Grow(1), s.Align(s.Center))).Children(func() {
			w.renderTimelineRow()
		})
		w.renderToolbarButtons(false)
		w.renderVolumeControl(70)
	})
}

// 4. Minimal OSC: centered glass transport buttons + sleek bottom timeline pill + optional toolbar pill.
func (w *MainWindow) renderMinimalOSC(winSize ui.Reader[ui.Size]) {
	container := ui.Box().
		Label("Minimal Playback Controls").
		PassThrough(true).
		IgnoreInput(func() bool { return !w.shouldShowFadeableControls() }).
		Style(s.Of(
			s.Position(s.Absolute),
			s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
			ui.Animate(fadeTransition),
		)).
		Style(s.Dynamic(func() s.Attr {
			op := float32(0)
			if w.shouldShowFadeableControls() {
				op = 1
			}
			return s.Opacity(op)
		}))

	container.Children(func() {
		// Centered circular glass transport controls
		ui.Box().
			PassThrough(true).
			Style(s.Of(
				s.Position(s.Absolute),
				s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
				s.Align(s.Center),
				s.Justify(s.Center),
			)).
			Children(func() {
				ui.Row().
					OnHover(w.setControlsHovered).
					Style(s.Of(s.Align(s.Center), s.Gap(20))).
					Children(func() {
						w.renderPlayTransport(false, true, false)
					})
			})

		// Compact floating toolbar pill above right side of timeline (hidden on very small windows)
		ui.Show(func() bool {
			return winSize.Get().Height >= 260 && len(w.effectiveToolbarButtons()) > 0
		}, func() {
			pill := ui.Row().
				OnHover(w.setControlsHovered).
				Style(s.Dynamic(func() s.Attr {
					dark := titlebarIsDark(w.palette())
					rim := s.RGBA(255, 255, 255, 0.14)
					if !dark {
						rim = s.RGBA(0, 0, 0, 0.12)
					}
					return s.Of(
						s.Position(s.Absolute),
						s.Right(14),
						s.Bottom(58),
						s.Padding(5, 10),
						s.Radius(18),
						s.Align(s.Center),
						s.Gap(4),
						s.BorderWidth(1),
						s.BorderColor(rim),
					)
				})).
				MaterialFunc(func() ui.Material {
					return oscGlassMaterial(w.liquidGlassOSCSig.Get(), titlebarIsDark(w.palette()))
				})
			pill.Draw(func(p *ui.Painter, r ui.Rect) {
				if ui.Untrack(w.liquidGlassOSCSig.Get) {
					return
				}
				bg := s.RGBA(26, 26, 30, 0.68)
				if !titlebarIsDark(ui.Untrack(w.palette)) {
					bg = s.RGBA(245, 245, 248, 0.78)
				}
				p.Fill(r, bg, 18)
			})
			pill.Children(func() {
				w.renderToolbarButtons(false)
			})
		})

		// Sleek bottom minimal play/progress/time/volume strip
		ui.Show(func() bool { return winSize.Get().Height >= 160 }, func() {
			strip := ui.Row().
				OnHover(w.setControlsHovered).
				Style(s.Dynamic(func() s.Attr {
					dark := titlebarIsDark(w.palette())
					rim := s.RGBA(255, 255, 255, 0.14)
					if !dark {
						rim = s.RGBA(0, 0, 0, 0.12)
					}
					return s.Of(
						s.Position(s.Absolute),
						s.Left(14),
						s.Right(14),
						s.Bottom(12),
						s.Padding(6, 12),
						s.Radius(20),
						s.Align(s.Center),
						s.Gap(10),
						s.BorderWidth(1),
						s.BorderColor(rim),
					)
				})).
				MaterialFunc(func() ui.Material {
					return oscGlassMaterial(w.liquidGlassOSCSig.Get(), titlebarIsDark(w.palette()))
				})
			strip.Draw(func(p *ui.Painter, r ui.Rect) {
				if ui.Untrack(w.liquidGlassOSCSig.Get) {
					return
				}
				bg := s.RGBA(26, 26, 30, 0.68)
				if !titlebarIsDark(ui.Untrack(w.palette)) {
					bg = s.RGBA(245, 245, 248, 0.78)
				}
				p.Fill(r, bg, 20)
			})
			strip.Children(func() {
				ui.Row().Style(s.Of(s.Grow(1), s.Align(s.Center))).Children(func() {
					w.renderTimelineRow()
				})
				w.renderVolumeControl(70)
			})
		})
	})
}

func (w *MainWindow) renderPlayTransport(showSpeedLabels bool, minimalGlass bool, floatingLayout bool) {
	isPlaying := func() bool { return w.snapSig.Get().State == model.StatePlaying }
	arrowMode := func() config.ArrowButtonAction { return w.arrowActionSig.Get() }

	leftTooltip := func() string {
		switch arrowMode() {
		case config.ArrowButtonActionPlaylist:
			return "Previous Item"
		case config.ArrowButtonActionSeek:
			return "Seek Backward"
		default:
			return "Decrease Speed"
		}
	}
	rightTooltip := func() string {
		switch arrowMode() {
		case config.ArrowButtonActionPlaylist:
			return "Next Item"
		case config.ArrowButtonActionSeek:
			return "Seek Forward"
		default:
			return "Increase Speed"
		}
	}

	ui.Row().Style(s.Dynamic(func() s.Attr {
		gap := float32(16)
		if minimalGlass {
			gap = 20
		} else if floatingLayout {
			gap = 24
			if w.compactUISig.Get() {
				gap = 18
			}
		}
		return s.Of(s.Align(s.Center), s.Gap(gap))
	})).Children(func() {
		if showSpeedLabels {
			ui.Show(func() bool {
				sp := w.snapSig.Get().Speed
				return sp > 0 && sp < 0.99
			}, func() {
				ui.Text(func() string {
					return fmt.Sprintf("%.2gx", w.snapSig.Get().Speed)
				}).Style(s.Dynamic(func() s.Attr {
					return s.Of(s.FontSize(10), s.FontFeatures("tnum"), s.TextColor(w.palette().TextSecondary))
				}))
			})
		}

		// Left Arrow Button (20px icon in 24px button frame in Floating/Top/Bottom; 48px glass circle in Minimal)
		components.IconButton(components.IconButtonOptions{
			Label:       "Left Action",
			TooltipFunc: leftTooltip,
			IconFunc: func() *ui.SVG {
				if arrowMode() == config.ArrowButtonActionPlaylist {
					return theme.Icon("prev")
				}
				return theme.Icon("backward")
			},
			SizeFunc: func() float32 {
				if minimalGlass {
					return 46
				}
				if w.compactUISig.Get() {
					return 22
				}
				return 24
			},
			IconSizeFunc: func() float32 {
				if minimalGlass {
					return 20
				}
				if w.compactUISig.Get() {
					return 17
				}
				return 20
			},
			Borderless:     !minimalGlass,
			Glass:          minimalGlass,
			UseLiquidGlass: w.liquidGlassOSCSig.Get,
			Palette:        w.palette,
			HitSlop:        4,
			OnClick:        func() { w.handleArrowButton(false) },
		})

		// Play / Pause Button (24px icon in 26px frame in Floating/Top/Bottom; 60px glass circle in Minimal)
		components.IconButton(components.IconButtonOptions{
			Label: "Play or Pause",
			TooltipFunc: func() string {
				if isPlaying() {
					return "Pause"
				}
				return "Play"
			},
			IconFunc: func() *ui.SVG {
				if isPlaying() {
					return theme.Icon("pause")
				}
				return theme.Icon("play")
			},
			SizeFunc: func() float32 {
				if minimalGlass {
					return 60
				}
				if w.compactUISig.Get() {
					return 24
				}
				return 26
			},
			IconSizeFunc: func() float32 {
				if minimalGlass {
					return 26
				}
				if w.compactUISig.Get() {
					return 20
				}
				return 24
			},
			Borderless:     !minimalGlass,
			Glass:          minimalGlass,
			UseLiquidGlass: w.liquidGlassOSCSig.Get,
			Palette:        w.palette,
			HitSlop:        4,
			OnClick: func() {
				if w.core != nil {
					_ = w.core.TogglePause()
				}
			},
		})

		// Right Arrow Button
		components.IconButton(components.IconButtonOptions{
			Label:       "Right Action",
			TooltipFunc: rightTooltip,
			IconFunc: func() *ui.SVG {
				if arrowMode() == config.ArrowButtonActionPlaylist {
					return theme.Icon("next")
				}
				return theme.Icon("forward")
			},
			SizeFunc: func() float32 {
				if minimalGlass {
					return 46
				}
				if w.compactUISig.Get() {
					return 22
				}
				return 24
			},
			IconSizeFunc: func() float32 {
				if minimalGlass {
					return 20
				}
				if w.compactUISig.Get() {
					return 17
				}
				return 20
			},
			Borderless:     !minimalGlass,
			Glass:          minimalGlass,
			UseLiquidGlass: w.liquidGlassOSCSig.Get,
			Palette:        w.palette,
			HitSlop:        4,
			OnClick:        func() { w.handleArrowButton(true) },
		})

		if showSpeedLabels {
			ui.Show(func() bool {
				return w.snapSig.Get().Speed > 1.01
			}, func() {
				ui.Text(func() string {
					return fmt.Sprintf("%.2gx", w.snapSig.Get().Speed)
				}).Style(s.Dynamic(func() s.Attr {
					return s.Of(s.FontSize(10), s.FontFeatures("tnum"), s.TextColor(w.palette().TextSecondary))
				}))
			})
		}
	})
}

func (w *MainWindow) handleArrowButton(forward bool) {
	if w.core == nil {
		return
	}
	switch w.arrowActionSig.Peek() {
	case config.ArrowButtonActionPlaylist:
		if forward {
			_ = w.core.PlaylistNext()
		} else {
			_ = w.core.PlaylistPrev()
		}
	case config.ArrowButtonActionSeek:
		delta := w.seekStepAmount()
		if !forward {
			delta = -delta
		}
		_ = w.core.Seek(delta, w.exactSeekSig.Peek() == config.SeekOptionExact)
	default: // Speed
		if forward {
			_ = w.core.SpeedUp(false)
		} else {
			_ = w.core.SpeedDown(false)
		}
	}
}

func (w *MainWindow) renderVolumeControl(sliderWidth float32) {
	components.VolumeControl(components.VolumeControlProps{
		Volume:           func() float64 { return w.snapSig.Get().Volume },
		MaxVolume:        w.maxVolumeSig.Get,
		Muted:            func() bool { return w.snapSig.Get().Muted },
		DisableScrolling: w.disableVolScrSig.Get,
		Compact:          w.compactUISig.Get,
		Palette:          w.palette,
		SliderWidth:      sliderWidth,
		OnToggleMute: func() {
			if w.core != nil {
				_ = w.core.ToggleMute()
			}
		},
		OnVolumeChange: func(vol float64) {
			if w.core != nil {
				_ = w.core.SetVolume(vol)
			}
		},
	})
}

func (w *MainWindow) renderTimelineRow() {
	var sliderEl ui.Element

	ui.Row().
		Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(4))).
		Children(func() {
			// Left time label (elapsed, 46px centered 12px monospace matching IINA OSCView.swift)
			ui.Text(func() string {
				snap := w.snapSig.Get()
				if snap.Duration <= 0 && snap.Position <= 0 {
					return "00:00"
				}
				return model.FormatVideoTime(snap.Position, false)
			}).Style(s.Dynamic(func() s.Attr {
				pal := w.palette()
				fs := float32(12)
				if w.compactUISig.Get() {
					fs = 11
				}
				return s.Of(
					s.MinWidth(46),
					s.FontSize(fs),
					s.FontFeatures("tnum"),
					s.TextColor(pal.TextPrimary),
					s.TextAlign(s.Center),
					s.NoWrap(true),
				)
			}))

			// Custom IINA PlaySlider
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
				Compact:          w.compactUISig.Get,
				Palette:          w.palette,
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
					anchorY := bounds.Y
					if w.oscPosSig.Peek() == config.OSCPositionFloating {
						// Clear the Floating OSC top row so the thumbnail + time pill float cleanly above the card.
						anchorY = max(0, bounds.Y-38)
					}
					w.peekStateSig.Set(components.ThumbnailPeekState{
						Visible:      true,
						TimeSec:      sec,
						AnchorX:      bounds.X + relX,
						AnchorY:      anchorY,
						Thumbnail:    thumb,
						ChapterTitle: chTitle,
					})
				},
				OnHoverExit: w.clearThumbnailPeek,
			})

			// Right time label (duration / remaining — 46px centered 12px monospace, click to toggle)
			ui.ButtonBase().
				Label("Toggle Remaining Time").
				Tooltip("Click to toggle remaining time").
				Style(s.Of(s.Cursor(s.CursorPointer), s.Padding(2, 2), s.Radius(4))).
				OnClick(func() {
					next := !w.showRemainingSig.Peek()
					w.showRemainingSig.Set(next)
					_ = w.cfg.Set(config.KeyShowRemainingTime, next)
				}).
				Children(func() {
					ui.Text(func() string {
						snap := w.snapSig.Get()
						return FormatRightTimeLabel(
							snap.Position, snap.Duration, snap.Speed,
							w.showRemainingSig.Get(), w.scaleRemainingSig.Get(),
						)
					}).Style(s.Dynamic(func() s.Attr {
						pal := w.palette()
						fs := float32(12)
						if w.compactUISig.Get() {
							fs = 11
						}
						return s.Of(
							s.MinWidth(46),
							s.FontSize(fs),
							s.FontFeatures("tnum"),
							s.TextColor(pal.TextPrimary),
							s.TextAlign(s.Center),
							s.NoWrap(true),
						)
					}))
				})
		})
}

func (w *MainWindow) renderToolbarButtons(allowCompactFive bool) {
	ui.Dynamic(func() {
		btns := w.effectiveToolbarButtons()
		count := len(btns)
		ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(2))).Children(func() {
			for _, btnType := range btns {
				bt := btnType
				components.IconButton(components.IconButtonOptions{
					Label:   bt.Label(),
					Tooltip: bt.Label(),
					IconFunc: func() *ui.SVG {
						return theme.Icon(w.toolbarButtonIconName(bt))
					},
					SizeFunc: func() float32 {
						c := count
						if !allowCompactFive {
							c = min(c, 4)
						}
						sz, _ := ToolbarButtonMetrics(c, w.compactUISig.Get())
						return sz
					},
					IconSizeFunc: func() float32 {
						c := count
						if !allowCompactFive {
							c = min(c, 4)
						}
						_, isz := ToolbarButtonMetrics(c, w.compactUISig.Get())
						return isz
					},
					Borderless: true,
					ActiveFunc: func() bool { return w.isToolbarButtonActive(bt) },
					Palette:    w.palette,
					HitSlop:    3,
					OnClick:    func() { w.handleToolbarButton(bt) },
				})
			}
		})
	})
}

func (w *MainWindow) toolbarButtonIconName(bt config.ToolBarButton) string {
	switch bt {
	case config.ToolBarButtonSettings:
		return "settings"
	case config.ToolBarButtonPlaylist:
		return "playlist"
	case config.ToolBarButtonPip:
		return "pip"
	case config.ToolBarButtonFullScreen:
		if w.isFullScreenSig.Get() {
			return "exit-fs"
		}
		return "fullscreen"
	case config.ToolBarButtonMusicMode:
		return "music"
	case config.ToolBarButtonSubTrack:
		return "subtitles"
	case config.ToolBarButtonScreenshot:
		return "screenshot"
	case config.ToolBarButtonPlugins:
		return "plugins"
	case config.ToolBarButtonLiveText:
		return "livetext"
	default:
		return "circle"
	}
}

func (w *MainWindow) isToolbarButtonActive(bt config.ToolBarButton) bool {
	switch bt {
	case config.ToolBarButtonSettings:
		return w.isSidebarShowing(appuib.SidebarVideo) ||
			w.isSidebarShowing(appuib.SidebarAudio) ||
			w.isSidebarShowing(appuib.SidebarLayout)
	case config.ToolBarButtonPlaylist:
		return w.isSidebarShowing(appuib.SidebarPlaylist) || w.isSidebarShowing(appuib.SidebarChapters)
	case config.ToolBarButtonPip:
		return w.pipStatusSig.Get() == platform.PIPInPIP
	case config.ToolBarButtonFullScreen:
		return w.isFullScreenSig.Get()
	case config.ToolBarButtonMusicMode:
		return w.snapSig.Get().InMiniPlayer
	case config.ToolBarButtonSubTrack:
		return w.isSidebarShowing(appuib.SidebarSubtitles)
	case config.ToolBarButtonPlugins:
		return w.isSidebarShowing(appuib.SidebarPlugins)
	case config.ToolBarButtonLiveText:
		return w.liveTextEnabledSig.Get()
	default:
		return false
	}
}

func (w *MainWindow) handleToolbarButton(bt config.ToolBarButton) {
	switch bt {
	case config.ToolBarButtonSettings:
		w.toggleSidebarTab(appuib.SidebarVideo)
	case config.ToolBarButtonPlaylist:
		w.toggleSidebarTab(appuib.SidebarPlaylist)
	case config.ToolBarButtonPip:
		w.TogglePIP()
	case config.ToolBarButtonFullScreen:
		if w.actions.ToggleFullScreen != nil {
			w.actions.ToggleFullScreen(w.core)
		} else {
			w.ToggleFullScreen()
		}
	case config.ToolBarButtonMusicMode:
		if w.actions.ToggleMusicMode != nil {
			w.actions.ToggleMusicMode(w.core)
		}
	case config.ToolBarButtonSubTrack:
		w.toggleSidebarTab(appuib.SidebarSubtitles)
	case config.ToolBarButtonScreenshot:
		if w.core != nil {
			_ = w.core.Screenshot(w.cfg.Bool(config.KeyScreenshotIncludeSubtitle))
		}
	case config.ToolBarButtonPlugins:
		w.toggleSidebarTab(appuib.SidebarPlugins)
	case config.ToolBarButtonLiveText:
		next := !w.liveTextEnabledSig.Peek()
		w.liveTextEnabledSig.Set(next)
		_ = w.cfg.Set(config.KeyEnableLiveText, next)
	}
}
