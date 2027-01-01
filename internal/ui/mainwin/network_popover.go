package mainwin

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
)

const cinemaNetworkPopoverDefaultW = float32(314)

// FormatNetworkSpeed formats bytes-per-second into a compact tabular speed string.
func FormatNetworkSpeed(bytesPerSec int64) string {
	if bytesPerSec <= 0 {
		return "0 B/s"
	}
	const (
		kb = 1024.0
		mb = 1024.0 * 1024.0
		gb = 1024.0 * 1024.0 * 1024.0
	)
	v := float64(bytesPerSec)
	switch {
	case v >= gb:
		return fmt.Sprintf("%.2f GiB/s", v/gb)
	case v >= 10*mb:
		return fmt.Sprintf("%.1f MiB/s", v/mb)
	case v >= mb:
		return fmt.Sprintf("%.2f MiB/s", v/mb)
	case v >= 100*kb:
		return fmt.Sprintf("%.0f KiB/s", v/kb)
	case v >= kb:
		return fmt.Sprintf("%.1f KiB/s", v/kb)
	default:
		return fmt.Sprintf("%d B/s", bytesPerSec)
	}
}

func formatNetworkCacheBytes(bytes float64) string {
	if bytes <= 0 {
		return "0 B"
	}
	const (
		kb = 1024.0
		mb = 1024.0 * 1024.0
		gb = 1024.0 * 1024.0 * 1024.0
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

func formatNetworkBitrate(bps int64) string {
	if bps <= 0 {
		return "—"
	}
	if bps >= 1_000_000 {
		return fmt.Sprintf("%.2f Mbps", float64(bps)/1_000_000.0)
	}
	if bps >= 1_000 {
		return fmt.Sprintf("%.0f kbps", float64(bps)/1_000.0)
	}
	return fmt.Sprintf("%d bps", bps)
}

func formatNetworkBufferDuration(secs float64) string {
	if secs <= 0 {
		return "0.0 s"
	}
	if secs >= 60 {
		mins := int(secs) / 60
		rem := int(secs) % 60
		return fmt.Sprintf("%dm %02ds", mins, rem)
	}
	return fmt.Sprintf("%.1f s", secs)
}

func formatNetworkSourceHost(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" {
		return "—"
	}
	// Stream paths and query strings can contain account IDs and signed tokens.
	return u.Host
}

func networkStatusColor(snap player.Snapshot) s.Color {
	if snap.State == model.StateLoading || snap.PausedForCache || snap.Buffering || snap.Quality.AtRisk || snap.Quality.Cause == "frame-drops" || snap.Quality.Cause == "av-sync" {
		return s.Hex("#F59E0B") // Amber: connecting / buffering
	}
	return s.Hex("#22C55E") // Green: healthy stream
}

func networkStatusLabel(snap player.Snapshot) string {
	if snap.State == model.StateLoading {
		return i18n.T("osc.network.statusConnecting")
	}
	if snap.PausedForCache || snap.Buffering {
		if snap.CacheBufferingState > 0 && snap.CacheBufferingState < 100 {
			return fmt.Sprintf("%s %d%%", i18n.T("osc.network.statusBuffering"), snap.CacheBufferingState)
		}
		return i18n.T("osc.network.statusBuffering")
	}
	if snap.State == model.StatePaused {
		return i18n.T("osc.network.paused")
	}
	switch snap.Quality.Cause {
	case "frame-drops":
		return i18n.T("osc.network.drops")
	case "av-sync":
		return i18n.T("osc.network.sync")
	}
	if snap.Quality.AtRisk {
		return i18n.T("osc.network.atRisk")
	}
	return i18n.T("osc.network.statusHealthy")
}

func shouldShowNetworkControl(snap player.Snapshot, _ bool) bool {
	if !snap.IsNetworkResource {
		return false
	}
	return snap.State == model.StateLoading || snap.State == model.StatePaused || snap.State == model.StatePlaying
}

func (w *MainWindow) renderCinemaNetworkControl(layout ui.Reader[CinemaOSCLayout], stageWidth ui.Reader[float32]) {
	visible := func() bool {
		return shouldShowNetworkControl(w.snapSig.Get(), w.isMobileChrome())
	}
	ui.Watch(visible, func(on, _ bool) {
		if !on {
			w.networkPopoverOpen.Set(false)
		}
	})
	ui.Show(visible, func() {
		netBtn := ui.ButtonBase().
			Label(i18n.T("osc.network.label")).
			Tooltip(i18n.T("osc.network.tooltip")).
			Style(s.Of(
				s.NoShrink(true),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Radius(6),
				s.Hover(s.Background(s.RGBA(255, 255, 255, 0.13))),
				s.Pressed(s.Scale(0.95), s.Background(s.RGBA(255, 255, 255, 0.20))),
				ui.Animate(cinemaBtnTransition),
			)).
			Style(s.Dynamic(func() s.Attr {
				lay := layout.Get()
				bg := s.Transparent
				if w.networkPopoverOpen.Get() {
					bg = s.RGBA(255, 255, 255, 0.14)
				}
				btnW := float32(88)
				marginL := float32(6)
				switch lay.Mode {
				case CinemaOSCModeNarrow:
					btnW = 74
					marginL = 4
				case CinemaOSCModeUltraNarrow:
					btnW = 70
					marginL = 4
				}
				return s.Of(
					s.Width(btnW),
					s.Margin(0, 0, 0, marginL),
					s.Padding(3, min(lay.SpeedPadX, float32(3))),
					s.Background(bg),
				)
			})).
			OnClick(func() {
				if w.isMobileChromePeek() {
					mygo.Haptics.Selection()
				}
				w.FadeInControls()
				w.setExclusivePopover(w.networkPopoverOpen, !w.networkPopoverOpen.Peek())
			})

		netBtn.Children(func() {
			// Live tabular download speed
			ui.Text(func() string {
				return FormatNetworkSpeed(w.snapSig.Get().CacheSpeed)
			}).
				Role(ui.RoleNone).
				Label("OSC Network Speed").
				Style(s.Dynamic(func() s.Attr {
					col := s.RGBA(255, 255, 255, 0.88)
					if w.networkPopoverOpen.Get() {
						col = s.RGB(255, 255, 255)
					}
					lay := layout.Get()
					fs := max(11.5, lay.SpeedFontSize-0.5)
					if lay.Mode == CinemaOSCModeNarrow || lay.Mode == CinemaOSCModeUltraNarrow {
						fs = 10.5
					}
					return s.Of(
						s.Font("monospace"),
						s.FontSize(fs),
						s.FontFeatures("tnum"),
						s.TextColor(col),
						s.NoWrap(true),
					)
				}))
		})

		w.renderCinemaNetworkPopover(netBtn, stageWidth)
	})
}

func (w *MainWindow) renderCinemaNetworkPopover(anchor ui.Element, stageWidth ui.Reader[float32]) {
	ui.Show(func() bool { return !w.isMobileChrome() }, func() {
		ui.PopoverBase(anchor, w.networkPopoverOpen, func(panel ui.Element) {
			w.renderNetworkDiagnosticsContent(panel, false, false, func() float32 {
				return clampCinemaPopoverWidth(cinemaNetworkPopoverDefaultW, stageWidth.Get())
			})
		}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 12, EdgeMargin: cinemaPopoverEdgeMargin})
	})
}

func (w *MainWindow) renderNetworkDiagnosticsContent(panel ui.Element, embedded, touch bool, maxW func() float32) {
	if !embedded {
		components.StyleCinemaPopoverSurface(panel, components.CinemaPopoverRadius, w.useVideoGlass)
		panel.OnHover(w.setControlsHovered)
	}

	titleFS := float32(12.5)
	statusFS := float32(11)
	labelFS := float32(11.5)
	tabH := float32(23)
	tabFS := float32(11)
	rowGap := float32(5)
	if touch {
		titleFS = 14.5
		statusFS = 12
		labelFS = 13
		tabH = 34
		tabFS = 12.5
		rowGap = 8
	}

	panel.
		Label("Network Info Popover").
		Style(s.Dynamic(func() s.Attr {
			if embedded {
				return s.Of(
					s.Width(s.Fill),
					s.Direction(s.Vertical),
					s.Padding(16, 16),
					s.Gap(12),
					s.Overflow(s.Clip),
				)
			}
			pw := cinemaNetworkPopoverDefaultW
			if maxW != nil {
				if m := maxW(); m > 0 {
					pw = m
				}
			}
			return s.Of(
				s.Width(pw),
				s.MaxWidth(pw),
				s.Direction(s.Vertical),
				s.Padding(14, 16),
				s.Gap(11),
				s.Overflow(s.Clip),
			)
		})).
		Children(func() {
			// Header: Title + live status pill
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
				ui.Text(i18n.T("osc.network.title")).Style(
					s.Shrink(1),
					s.MinWidth(0),
					s.FontSize(titleFS),
					s.FontWeight(s.Semibold),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.TextColor(s.RGBA(255, 255, 255, 0.94)),
				)
				ui.Row().Style(s.Align(s.Center), s.Gap(5), s.NoShrink(true)).Children(func() {
					ui.Box().Role(ui.RoleNone).Style(s.Dynamic(func() s.Attr {
						return s.Of(
							s.Width(6),
							s.Height(6),
							s.Radius(3),
							s.Background(networkStatusColor(w.snapSig.Get())),
						)
					}))
					ui.Text(func() string {
						return networkStatusLabel(w.snapSig.Get())
					}).Style(s.Dynamic(func() s.Attr {
						return s.Of(
							s.FontSize(statusFS),
							s.FontWeight(s.Medium),
							s.FontFeatures("tnum"),
							s.TextColor(s.RGBA(255, 255, 255, 0.72)),
						)
					}))
				})
			})

			// Hero speed + buffered duration highlight
			ui.Row().
				Style(
					s.Width(s.Fill),
					s.Padding(10, 12),
					s.Radius(10),
					s.Background(s.RGBA(255, 255, 255, 0.06)),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(10),
				).Children(func() {
				ui.Column().Style(s.Align(s.Start), s.Gap(2)).Children(func() {
					ui.Text(i18n.T("osc.network.downloadSpeed")).Style(
						s.FontSize(statusFS),
						s.TextColor(s.RGBA(255, 255, 255, 0.55)),
					)
					ui.Text(func() string {
						return FormatNetworkSpeed(w.snapSig.Get().CacheSpeed)
					}).Style(
						s.Font("monospace"),
						s.FontSize(16),
						s.FontWeight(s.Semibold),
						s.FontFeatures("tnum"),
						s.TextColor(s.RGBA(255, 255, 255, 0.96)),
					)
				})
				ui.Column().Style(s.Align(s.End), s.Gap(2)).Children(func() {
					ui.Text(i18n.T("osc.network.buffered")).Style(
						s.FontSize(statusFS),
						s.TextColor(s.RGBA(255, 255, 255, 0.55)),
					)
					ui.Text(func() string {
						return formatNetworkBufferDuration(w.snapSig.Get().DemuxCacheDuration)
					}).Style(
						s.Font("monospace"),
						s.FontSize(13.5),
						s.FontWeight(s.Medium),
						s.FontFeatures("tnum"),
						s.TextColor(s.RGBA(255, 255, 255, 0.88)),
					)
				})
			})

			// Key-value detail rows
			kvRow := func(label string, valueFn func() string) {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
					ui.Text(label).Style(
						s.FontSize(labelFS),
						s.TextColor(s.RGBA(255, 255, 255, 0.56)),
						s.NoShrink(true),
					)
					ui.Text(valueFn).Style(
						s.Grow(1),
						s.MinWidth(0),
						s.Font("monospace"),
						s.FontSize(labelFS),
						s.FontFeatures("tnum"),
						s.TextAlign(s.End),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.TextColor(s.RGBA(255, 255, 255, 0.88)),
					)
				})
			}

			section := ui.NewSignal(0)
			ui.Row().Style(s.Width(s.Fill), s.Gap(3), s.Padding(3), s.Radius(9), s.Background(s.RGBA(255, 255, 255, .07))).Children(func() {
				for i, key := range []string{"overview", "quality", "cache"} {
					idx := i
					label := i18n.T("osc.network." + key)
					ui.ButtonBase().Label(label).Style(s.Dynamic(func() s.Attr {
						bg := s.Transparent
						if section.Get() == idx {
							bg = s.RGBA(255, 255, 255, .15)
						}
						return s.Of(s.Width(0), s.Grow(1), s.Height(tabH), s.MinWidth(0), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.Background(bg), s.Hover(s.Background(s.RGBA(255, 255, 255, .2))))
					})).OnClick(func() {
						if touch {
							mygo.Haptics.Selection()
						}
						section.Set(idx)
					}).Children(func() {
						ui.Text(label).Style(s.FontSize(tabFS), s.FontWeight(s.Medium), s.TextColor(s.RGBA(255, 255, 255, .95)), s.SingleLine(true), s.Ellipsis("…"))
					})
				}
			})
			quality := func() player.StreamQuality { return w.snapSig.Get().Quality }
			detail := func(key string, read func(player.StreamQuality) string) {
				kvRow(i18n.T("osc.network."+key), func() string { return read(quality()) })
			}
			millis := func(v int64) string {
				if v <= 0 {
					return "—"
				}
				return fmt.Sprintf("%d ms", v)
			}
			seconds := func(sec float64) string {
				if sec <= 0 {
					return "—"
				}
				return formatNetworkBufferDuration(sec)
			}
			page := func(index int, body func()) {
				ui.Show(func() bool { return section.Get() == index }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(rowGap)).Children(body)
				})
			}
			page(0, func() {
				detail("route", func(q player.StreamQuality) string {
					if q.Route != "" {
						return q.Route
					}
					return "—"
				})
				detail("backup", func(q player.StreamQuality) string { return fmt.Sprint(q.Alternatives) })
				kvRow(i18n.T("osc.network.cacheUsed"), func() string {
					return formatNetworkCacheBytes(w.snapSig.Get().CacheUsed)
				})
				kvRow(i18n.T("osc.network.videoBitrate"), func() string {
					return formatNetworkBitrate(w.snapSig.Get().VideoBitrate)
				})
				kvRow(i18n.T("osc.network.audioBitrate"), func() string {
					return formatNetworkBitrate(w.snapSig.Get().AudioBitrate)
				})
				kvRow(i18n.T("osc.network.format"), func() string {
					if f := strings.TrimSpace(w.snapSig.Get().FileFormat); f != "" {
						return f
					}
					return "—"
				})
				kvRow(i18n.T("osc.network.source"), func() string {
					return formatNetworkSourceHost(w.snapSig.Get().CurrentURL)
				})
			})
			page(1, func() {
				detail("rate", func(q player.StreamQuality) string {
					if q.Consumption <= 0 {
						return "—"
					}
					return FormatNetworkSpeed(q.Consumption)
				})
				detail("ratio", func(q player.StreamQuality) string {
					if q.Consumption <= 0 {
						return "—"
					}
					return fmt.Sprintf("%.2f×", q.Ratio)
				})
				detail("depletion", func(q player.StreamQuality) string { return seconds(q.DepletionSeconds) })
				detail("initial", func(q player.StreamQuality) string { return millis(q.StartupMillis) })
				detail("stalls", func(q player.StreamQuality) string { return fmt.Sprintf("%d / %.1f s", q.Stalls, q.StallSeconds) })
				detail("switches", func(q player.StreamQuality) string { return fmt.Sprint(q.Switches) })
				detail("abr", func(q player.StreamQuality) string { return fmt.Sprint(q.ABRSwitches) })
				detail("frameLoss", func(q player.StreamQuality) string { return fmt.Sprintf("%.2f%%", q.DroppedPercent) })
			})
			page(2, func() {
				detail("memory", func(q player.StreamQuality) string { return formatNetworkCacheBytes(float64(q.MemoryBytes)) })
				detail("disk", func(q player.StreamQuality) string { return formatNetworkCacheBytes(float64(q.DiskBytes)) })
				detail("goal", func(q player.StreamQuality) string { return seconds(float64(q.TargetSeconds)) })
				detail("recovery", func(q player.StreamQuality) string { return seconds(q.Recovery) })
				detail("requests", func(q player.StreamQuality) string {
					if q.Target <= 0 {
						return "—"
					}
					return fmt.Sprintf("%d / %d", q.Active, q.Target)
				})
				detail("firstByte", func(q player.StreamQuality) string { return millis(q.TTFBMillis) })
				detail("retry", func(q player.StreamQuality) string { return fmt.Sprint(q.Retries) })
				detail("segmentHits", func(q player.StreamQuality) string { return fmt.Sprint(q.CacheHits) })
				detail("preload", func(q player.StreamQuality) string {
					switch q.NextEpisode {
					case "ready", "failed":
						return i18n.T("osc.network." + q.NextEpisode)
					case "resolving":
						return i18n.T("osc.network.preparing")
					}
					return "—"
				})
			})
		})
}
