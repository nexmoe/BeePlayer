package mainwin

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func (w *MainWindow) renderPlaybackFailure() {
	failure := ui.NewMemo(func() *player.PlaybackFailure {
		snap := w.snapSig.Get()
		if snap.State == model.StateIdle {
			return snap.PlaybackFailure
		}
		return nil
	})
	ui.Dynamic(func() {
		current := failure.Get()
		if current == nil {
			return
		}
		retrying := ui.NewSignal(false)
		retryFailed := ui.NewSignal(false)
		var actions []emptystate.Action
		if current.CanRetry() {
			actions = append(actions, emptystate.Action{
				Label:    i18n.T("player.failure.retry"),
				Primary:  true,
				Disabled: retrying.Get,
				OnClick: func() {
					retrying.Set(true)
					retryFailed.Set(false)
					if err := w.core.RetryPlaybackFailure(current); err != nil {
						retrying.Set(false)
						retryFailed.Set(true)
					}
				},
			})
		}
		description := i18n.T("player.failure.media")
		if current.Network {
			description = i18n.T("player.failure.network")
		}
		if current.Title != "" {
			description = current.Title + "\n" + description
		}
		ui.Box().PassThrough(true).Style(
			s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
			s.Align(s.Center), s.Justify(s.Center), s.Padding(16),
		).Children(func() {
			ui.Column().Label(i18n.T("player.failure.title")).Style(
				s.Width(320), s.MaxWidth(s.Fill), s.Padding(14, 0, 2),
				s.Align(s.Center), s.Background(s.RGBA(26, 26, 30, 0.94)),
				s.Radius(18), s.BorderWidth(1), s.BorderColor(s.RGBA(255, 255, 255, 0.12)),
			).Children(func() {
				studio.LineIconView(line.Info(), 24, 1.7, func(bool) s.Color { return s.Hex("#F3AF72") })
				emptystate.Render(emptystate.Config{
					Title:       i18n.T("player.failure.title"),
					Description: description,
					Actions:     actions,
					Children: func() {
						ui.Show(retryFailed.Get, func() {
							ui.Text(i18n.T("player.failure.retryError")).Role(ui.RoleAlert).
								Style(s.Margin(8, 0, 0), s.FontSize(12), s.TextAlign(s.Center), s.TextColor(s.Hex("#F3AF72")))
						})
					},
				})
			})
		})
	})
}
