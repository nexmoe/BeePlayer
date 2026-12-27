package mainwin

import (
	"fmt"
	"net/url"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
)

const cinemaNetworkPopoverDefaultW = float32(280)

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
		return fmt.Sprintf("%.2f GB/s", v/gb)
	case v >= 10*mb:
		return fmt.Sprintf("%.1f MB/s", v/mb)
	case v >= mb:
		return fmt.Sprintf("%.2f MB/s", v/mb)
	case v >= 100*kb:
		return fmt.Sprintf("%.0f KB/s", v/kb)
	case v >= kb:
		return fmt.Sprintf("%.1f KB/s", v/kb)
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
	if snap.State == model.StateLoading || snap.PausedForCache || snap.Buffering {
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
	return i18n.T("osc.network.statusHealthy")
}

func (w *MainWindow) renderCinemaNetworkControl(layout ui.Reader[CinemaOSCLayout], stageWidth ui.Reader[float32]) {
	visible := func() bool {
		snap := w.snapSig.Get()
		return snap.IsNetworkResource && (snap.State == model.StateLoading || snap.State == model.StatePaused || snap.State == model.StatePlaying)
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
				s.Gap(5),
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
				btnW := float32(110)
				marginL := float32(6)
				switch lay.Mode {
				case CinemaOSCModeNarrow:
					btnW = 92
					marginL = 4
				case CinemaOSCModeUltraNarrow:
					btnW = 86
					marginL = 4
				}
				return s.Of(
					s.Width(btnW),
					s.Margin(0, 0, 0, marginL),
					s.Padding(3, lay.SpeedPadX),
					s.Background(bg),
				)
			})).
			OnClick(func() {
				w.setExclusivePopover(w.networkPopoverOpen, !w.networkPopoverOpen.Peek())
			})

		netBtn.Children(func() {
			// Status dot (green = healthy, amber = buffering/connecting)
			ui.Box().
				Role(ui.RoleNone).
				Style(s.Dynamic(func() s.Attr {
					return s.Of(
						s.Width(6),
						s.Height(6),
						s.Radius(3),
						s.NoShrink(true),
						s.Background(networkStatusColor(w.snapSig.Get())),
					)
				}))

			// Live tabular download speed
			ui.Text(func() string {
				return "↓ " + FormatNetworkSpeed(w.snapSig.Get().CacheSpeed)
			}).
				Role(ui.RoleNone).
				Label("OSC Network Speed").
				Style(s.Dynamic(func() s.Attr {
					col := s.RGBA(255, 255, 255, 0.88)
					if w.networkPopoverOpen.Get() {
						col = w.palette().Accent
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
	ui.PopoverBase(anchor, w.networkPopoverOpen, func(panel ui.Element) {
		components.StyleCinemaPopoverSurface(panel, components.CinemaPopoverRadius, w.useVideoGlass)
		panel.
			Label("Network Info Popover").
			OnHover(w.setControlsHovered).
			Style(s.Dynamic(func() s.Attr {
				pw := clampCinemaPopoverWidth(cinemaNetworkPopoverDefaultW, stageWidth.Get())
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
						s.FontSize(12.5),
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
								s.FontSize(11),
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
						s.Radius(9),
						s.Background(s.RGBA(255, 255, 255, 0.06)),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Gap(10),
					).Children(func() {
					ui.Column().Style(s.Align(s.Start), s.Gap(2)).Children(func() {
						ui.Text(i18n.T("osc.network.downloadSpeed")).Style(
							s.FontSize(10.5),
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
							s.FontSize(10.5),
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
							s.FontSize(11.5),
							s.TextColor(s.RGBA(255, 255, 255, 0.56)),
							s.NoShrink(true),
						)
						ui.Text(valueFn).Style(
							s.Grow(1),
							s.MinWidth(0),
							s.Font("monospace"),
							s.FontSize(11.5),
							s.FontFeatures("tnum"),
							s.TextAlign(s.End),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.TextColor(s.RGBA(255, 255, 255, 0.88)),
						)
					})
				}

				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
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
			})
	}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 12, EdgeMargin: cinemaPopoverEdgeMargin})
}
