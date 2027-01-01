package welcome

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type playbackLaunch struct {
	url     string
	started bool
	failed  bool
}

func (w *WelcomeWindow) launchPlayback(url string) {
	if current := w.playbackLaunch.Peek(); current != nil && !current.failed {
		return
	}
	w.playbackLaunch.Set(&playbackLaunch{url: url})
}

func (w *WelcomeWindow) startPlaybackLaunch() {
	request := w.playbackLaunch.Peek()
	if request == nil || request.started {
		return
	}
	request.started = true
	w.deps.Actions.LaunchPlayback(request.url, func(err error) {
		if w.playbackLaunch.Peek() != request {
			return
		}
		if err == nil {
			w.playbackLaunch.Set(nil)
			return
		}
		w.playbackLaunch.Set(&playbackLaunch{url: request.url, started: true, failed: true})
	})
}

func (w *WelcomeWindow) renderPlaybackLaunchStatus(colors func() studio.Colors) {
	// Present the feedback before starting work that may occupy the UI thread.
	ui.AfterFrame(w.startPlaybackLaunch)
	ui.Dynamic(func() {
		request := w.playbackLaunch.Get()
		if request == nil {
			return
		}
		ui.Box().PassThrough(true).Style(
			s.Position(s.Absolute), s.Left(16), s.Right(16), s.ZIndex(19),
			s.Direction(s.Vertical), s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				bottom := bottomNavTotalHeight() + 24
				if w.playerOpen.Get() && w.playerMinimized.Get() {
					bottom += 72
				}
				return s.Bottom(bottom)
			}),
		).Children(func() {
			ui.Row().PassThrough(true).Style(
				s.Align(s.Center), s.Justify(s.Center), s.Wrap(true), s.Gap(10), s.MaxWidth(s.Fill),
				s.Padding(10, 16), s.Radius(16), s.BorderWidth(1),
				s.Shadow(s.BoxShadow{Y: 6, Blur: 20, Color: s.RGBA(0, 0, 0, 0.24)}),
				s.Dynamic(func() s.Attr {
					sc := colors()
					return s.Of(s.Background(sc.CardBg), s.BorderColor(sc.CardBorder), s.TextColor(sc.TextPrimary))
				}),
			).Children(func() {
				message := "welcome.playback.opening"
				if request.failed {
					message = "welcome.playback.openFailed"
				} else {
					ui.Spinner().PassThrough(true).Role(ui.RoleNone).
						Style(s.Width(16), s.Height(16), s.NoShrink(true))
				}
				ui.Text(i18n.T(message)).Role(ui.RoleStatus).PassThrough(true).
					Style(s.FontSize(14), s.FontWeight(s.Medium))
				if request.failed {
					playbackStatusButton(i18n.T("common.retry"), func() { w.launchPlayback(request.url) })
					playbackStatusButton(i18n.T("common.close"), func() { w.playbackLaunch.Set(nil) })
				}
			})
		})
	})
}

func playbackStatusButton(label string, onClick func()) {
	ui.ButtonBase().Label(label).OnClick(onClick).Style(
		s.Padding(6, 10), s.Radius(8), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.RGBA(128, 128, 128, 0.18))),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(14), s.FontWeight(s.Semibold))
	})
}
