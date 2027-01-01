package components

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// BufferIndicatorProps configures the centered network buffering indicator pill.
type BufferIndicatorProps struct {
	Visible        func() bool
	PausedForCache func() bool
	Seeking        func() bool
	IsNetwork      func() bool
	CacheUsed      func() float64 // bytes buffered ahead of the playhead
	CacheDuration  func() float64 // seconds
	BufferPercent  func() int     // 0..100, negative if unknown
	UseLiquidGlass func() bool
	Palette        func() theme.Palette
}

// FormatByteSize formats bytes into a concise human-readable string (KB/MB/GB).
func FormatByteSize(bytes float64) string {
	if bytes <= 0 || math.IsNaN(bytes) {
		return "0 B"
	}
	const (
		kb = 1024.0
		mb = kb * 1024.0
		gb = mb * 1024.0
	)
	switch {
	case bytes >= gb:
		return fmt.Sprintf("%.2f GB", bytes/gb)
	case bytes >= mb:
		return fmt.Sprintf("%.1f MB", bytes/mb)
	case bytes >= kb:
		return fmt.Sprintf("%.0f KB", bytes/kb)
	default:
		return fmt.Sprintf("%.0f B", bytes)
	}
}

// BufferIndicatorView renders IINA's centered translucent pill showing an animated
// buffering spinner, percentage/status label, and cache usage detail.
func BufferIndicatorView(props BufferIndicatorProps) {
	isVisible := func() bool {
		if props.Visible != nil {
			return props.Visible()
		}
		return false
	}

	ui.Show(isVisible, func() {
		spin := ui.Loop(900*time.Millisecond, ui.Linear)
		viewSize := ui.Current().Size()

		ui.Box().
			IgnoreInput(true).
			Style(s.Of(
				s.Position(s.Absolute),
				s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
				s.Align(s.Center),
				s.Justify(s.Center),
			)).
			Children(func() {
				ui.Column().
					Style(s.Dynamic(func() s.Attr {
						pal := resolvePalette(props.Palette)
						minW := float32(150)
						maxW := float32(320)
						if cw := viewSize.Get().Width; cw > 0 {
							avail := max(float32(120), cw-32)
							if avail < maxW {
								maxW = avail
							}
							if avail < minW {
								minW = avail
							}
						}
						return s.Of(
							s.Align(s.Center),
							s.Gap(6),
							s.Padding(12, 18),
							s.MinWidth(minW),
							s.MaxWidth(maxW),
							s.Overflow(s.Clip),
							s.Radius(14),
							s.BorderWidth(1),
							s.BorderColor(pal.BorderSubtle),
							s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, 0.35)}),
						)
					})).
					MaterialFunc(func() ui.Material {
						pal := resolvePalette(props.Palette)
						dark := isDarkPalette(pal)
						if resolveLiquidGlass(props.UseLiquidGlass) {
							tint := s.RGBA(20, 20, 24, 0.55)
							if !dark {
								tint = s.RGBA(242, 242, 247, 0.68)
							}
							return glass.Glass{Style: glass.Regular, Tint: tint, Clarity: 0.12}
						}
						return glass.Blur{Radius: 20}
					}).
					Children(func() {
						// Animated circular spinner
						var spinner ui.Element
						spinner = ui.Box().
							Style(s.Of(s.Width(24), s.Height(24))).
							Draw(func(p *ui.Painter, r ui.Rect) {
								pal := ui.Untrack(func() theme.Palette { return resolvePalette(props.Palette) })
								cx, cy := r.X+r.W/2, r.Y+r.H/2
								rad := min(r.W, r.H)/2 - 2.5
								var ring ui.Path
								ring.Circle(cx, cy, rad)
								p.StrokePath(&ring, 2.5, pal.SliderTrack)
								t := spin.Peek()
								start := t
								end := t + 0.32
								if end <= 1 {
									p.StrokePath(ring.Trim(start, end), 2.5, pal.TextPrimary)
								} else {
									p.StrokePath(ring.Trim(start, 1), 2.5, pal.TextPrimary)
									p.StrokePath(ring.Trim(0, end-1), 2.5, pal.TextPrimary)
								}
							})
						ui.Effect(func() {
							_ = spin.Get()
							spinner.Repaint()
						})

						ui.Text(func() string {
							paused := props.PausedForCache != nil && props.PausedForCache()
							if paused {
								if props.BufferPercent != nil {
									if pct := props.BufferPercent(); pct >= 0 && pct <= 100 {
										return i18n.Tf("player.bufferingPercent", map[string]any{"percent": pct})
									}
								}
								return i18n.T("player.buffering")
							}
							if props.Seeking != nil && props.Seeking() {
								return i18n.T("player.seeking")
							}
							if props.IsNetwork != nil && props.IsNetwork() {
								return i18n.T("player.openingStream")
							}
							return i18n.T("player.loading")
						}).Style(s.Dynamic(func() s.Attr {
							pal := resolvePalette(props.Palette)
							return s.Of(
								s.FontSize(12.5),
								s.FontWeight(s.Medium),
								s.FontFeatures("tnum"),
								s.TextColor(pal.TextPrimary),
								s.NoWrap(true),
							)
						}))

						ui.Show(func() bool {
							used := float64(0)
							if props.CacheUsed != nil {
								used = props.CacheUsed()
							}
							dur := float64(0)
							if props.CacheDuration != nil {
								dur = props.CacheDuration()
							}
							return used > 0 || dur > 0
						}, func() {
							ui.Text(func() string {
								used := float64(0)
								if props.CacheUsed != nil {
									used = props.CacheUsed()
								}
								dur := float64(0)
								if props.CacheDuration != nil {
									dur = props.CacheDuration()
								}
								if used > 0 && dur > 0 {
									return fmt.Sprintf("%s (%.1fs)", FormatByteSize(used), dur)
								}
								if used > 0 {
									return FormatByteSize(used)
								}
								return i18n.Tf("player.bufferedSeconds", map[string]any{"seconds": fmt.Sprintf("%.1f", dur)})
							}).Style(s.Dynamic(func() s.Attr {
								pal := resolvePalette(props.Palette)
								return s.Of(
									s.FontSize(11),
									s.FontFeatures("tnum"),
									s.TextColor(pal.TextSecondary),
									s.NoWrap(true),
								)
							}))
						})
					})
			})
	})
}

// AdditionalInfoProps configures IINA's fullscreen top-right clock, battery & title overlay.
type AdditionalInfoProps struct {
	Visible        func() bool
	Title          func() string
	ClockText      func() string // optional override; defaults to current local HH:MM
	OnBattery      func() bool   // optional override; defaults to mygo.Power.IsOnBattery()
	UseLiquidGlass func() bool
	Palette        func() theme.Palette
	TopInset       func() float32
}

// AdditionalInfoView renders the fullscreen top-right translucent card showing
// the media title, current clock, and battery/power state via mygo.Power.IsOnBattery().
func AdditionalInfoView(props AdditionalInfoProps) {
	isVisible := func() bool {
		if props.Visible != nil {
			return props.Visible()
		}
		return false
	}

	ui.Show(isVisible, func() {
		c := ui.Current()
		viewSize := c.Size()
		clockSig := ui.NewSignal(c.Now().Format("15:04"))
		batterySig := ui.NewSignal(queryOnBattery(props.OnBattery))

		var cancelTimer func()
		var scheduleTick func()
		scheduleTick = func() {
			cancelTimer = c.After(15*time.Second, func() {
				clockSig.Set(c.Now().Format("15:04"))
				batterySig.Set(queryOnBattery(props.OnBattery))
				scheduleTick()
			})
		}
		scheduleTick()
		ui.OnCleanup(func() {
			if cancelTimer != nil {
				cancelTimer()
			}
		})

		ui.Column().
			IgnoreInput(true).
			Style(s.Dynamic(func() s.Attr {
				pal := resolvePalette(props.Palette)
				top := float32(18)
				if props.TopInset != nil {
					top = max(16, props.TopInset())
				}
				rad := float32(10)
				if resolveLiquidGlass(props.UseLiquidGlass) {
					rad = 14
				}
				maxCardW := float32(320)
				if cw := viewSize.Get().Width; cw > 0 {
					maxCardW = min(maxCardW, max(float32(140), cw-36))
				}
				return s.Of(
					s.Position(s.Absolute),
					s.Top(top),
					s.Right(18),
					s.Padding(8, 14),
					s.Radius(rad),
					s.MaxWidth(maxCardW),
					s.Overflow(s.Clip),
					s.Align(s.End),
					s.Gap(4),
					s.BorderWidth(1),
					s.BorderColor(pal.BorderSubtle),
					s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.35)}),
				)
			})).
			MaterialFunc(func() ui.Material {
				pal := resolvePalette(props.Palette)
				dark := isDarkPalette(pal)
				if resolveLiquidGlass(props.UseLiquidGlass) {
					tint := s.RGBA(20, 20, 24, 0.55)
					if !dark {
						tint = s.RGBA(242, 242, 247, 0.68)
					}
					return glass.Glass{Style: glass.Regular, Tint: tint, Clarity: 0.12}
				}
				return glass.Blur{Radius: 20}
			}).
			Children(func() {
				ui.Show(func() bool {
					return props.Title != nil && props.Title() != ""
				}, func() {
					ui.Text(func() string {
						if props.Title != nil {
							return props.Title()
						}
						return ""
					}).Style(s.Dynamic(func() s.Attr {
						pal := resolvePalette(props.Palette)
						titleMaxW := float32(290)
						if cw := viewSize.Get().Width; cw > 0 {
							titleMaxW = min(titleMaxW, max(float32(112), cw-64))
						}
						return s.Of(
							s.FontSize(13.5),
							s.FontWeight(s.Medium),
							s.TextColor(pal.TextPrimary),
							s.MaxWidth(titleMaxW),
							s.SingleLine(true),
							s.Ellipsis("…"),
						)
					}))
				})

				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Text(func() string {
						if props.ClockText != nil {
							return props.ClockText()
						}
						return clockSig.Get()
					}).Style(s.Dynamic(func() s.Attr {
						pal := resolvePalette(props.Palette)
						return s.Of(
							s.FontSize(15),
							s.FontWeight(s.Bold),
							s.FontFeatures("tnum"),
							s.TextColor(pal.TextPrimary),
							s.NoWrap(true),
						)
					}))

					// Separator dot
					ui.Box().Style(s.Dynamic(func() s.Attr {
						pal := resolvePalette(props.Palette)
						return s.Of(s.Width(1), s.Height(12), s.Background(pal.BorderStrong))
					}))

					ui.Text(func() string {
						onBat := batterySig.Get()
						if props.OnBattery != nil {
							onBat = props.OnBattery()
						}
						if onBat {
							return i18n.T("player.battery")
						}
						return i18n.T("player.acPower")
					}).Style(s.Dynamic(func() s.Attr {
						pal := resolvePalette(props.Palette)
						return s.Of(
							s.FontSize(11.5),
							s.FontWeight(s.Medium),
							s.TextColor(pal.TextSecondary),
							s.NoWrap(true),
						)
					}))
				})
			})
	})
}

func queryOnBattery(override func() bool) bool {
	if override != nil {
		return override()
	}
	if mygo.App.IsReady() {
		return mygo.Power.IsOnBattery()
	}
	return false
}
