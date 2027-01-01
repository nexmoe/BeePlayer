package streaminfo

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func SmartRow(label string, recommendation func() string, colors func() studio.Colors) {
	ui.Box().Style(s.Width(28), s.Height(28), s.NoShrink(true), s.Radius(8), s.Align(s.Center), s.Justify(s.Center),
		s.Dynamic(func() s.Attr { return s.Background(colors().Brand.Alpha(0.14)) }),
	).Children(func() {
		studio.LineIconView(line.Sparkles(), 16, 1.8, func(bool) s.Color { return colors().Brand })
	})
	ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Direction(s.Vertical), s.Gap(2)).Children(func() {
		ui.Text(label).Style(s.FontSize(14), s.FontWeight(s.Semibold),
			s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }))
		ui.Text(recommendation).Style(s.FontSize(11.5), s.SingleLine(true), s.Ellipsis("…"),
			s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }))
	})
}

func SourceRow(label string, metadata func() string, recommended func() bool, colors func() studio.Colors) {
	ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Direction(s.Vertical), s.Gap(3)).Children(func() {
		ui.Box().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(5)).Children(func() {
			ui.Text(label).Role(ui.RoleNone).Tooltip(label).Style(s.MinWidth(0), s.FontSize(13.5), s.FontWeight(s.Semibold),
				s.SingleLine(true), s.Ellipsis("…"), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }))
			ui.Show(recommended, func() {
				ui.Text(i18n.T("playbackSource.recommended")).Style(s.FontSize(10), s.FontWeight(s.Semibold),
					s.Padding(1, 5), s.Radius(4), s.SingleLine(true), s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						return s.Of(s.TextColor(colors().Brand), s.Background(colors().Brand.Alpha(0.12)))
					}))
			})
		})
		ui.Text(func() string {
			if text := metadata(); text != "—" {
				return text
			}
			return ""
		}).Style(s.MinWidth(0), s.FontSize(11), s.SingleLine(true), s.Ellipsis("…"),
			s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }))
	})
}

// SourceNetwork keeps latency and bandwidth aligned across all stations.
func SourceNetwork(info func() (model.StreamNetworkSample, bool), colors func() studio.Colors) {
	// For a narrow popover, stack the two measurements with their icons.
	// Reserve enough space for the station name and its quality below.
	w := ui.Current().Size().Peek().Width
	stacked := w > 0 && w < 340
	layout := s.Of(s.Width(136), s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.End))
	if stacked {
		layout = s.Of(s.Width(93), s.Direction(s.Vertical), s.Align(s.End), s.Justify(s.Center), s.Gap(3))
	}
	ui.Box().Style(layout, s.NoShrink(true)).Children(func() {
		ui.Show(func() bool {
			sample, pending := info()
			return !pending && sample.TTFBMillis > 0 && sample.BytesPerSecond > 0
		}, func() {
			networkMetric(stacked, line.Clock(), i18n.T("playbackSource.latency"), 55, func() string {
				sample, _ := info()
				return fmt.Sprintf("%d ms", sample.TTFBMillis)
			}, colors)
			networkMetric(stacked, line.Download(), i18n.T("playbackSource.speed"), 81, func() string {
				sample, _ := info()
				return Bytes(sample.BytesPerSecond) + "/s"
			}, colors)
		}, func() {
			ui.Text(func() string {
				if _, pending := info(); pending {
					return Testing()
				}
				return i18n.T("playbackSource.unavailable")
			}).Style(s.FontSize(11), s.SingleLine(true), s.Ellipsis("…"),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }))
		})
	})
}

func networkMetric(stacked bool, icon *line.Icon, label string, width float32, value func() string, colors func() studio.Colors) {
	if stacked {
		ui.Box().Label(label).Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(4)).Children(func() {
			studio.LineIconView(icon, 11, 1.8, func(bool) s.Color { return colors().TextMuted })
			ui.Text(value).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.SingleLine(true), s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }))
		})
		return
	}
	ui.Box().Style(s.Width(width), s.NoShrink(true), s.Direction(s.Vertical), s.Align(s.End), s.Gap(3)).Children(func() {
		ui.Box().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(3)).Children(func() {
			studio.LineIconView(icon, 10, 1.8, func(bool) s.Color { return colors().TextMuted })
			ui.Text(label).Style(s.FontSize(10), s.SingleLine(true),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }))
		})
		ui.Text(value).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.SingleLine(true),
			s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }))
	})
}
