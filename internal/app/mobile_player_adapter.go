package app

import (
	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

type embeddedPlayerRouteHost struct {
	app     *Application
	session *PlayerSession
}

func (h *embeddedPlayerRouteHost) EmbeddedView() func() {
	return h.session.Main.EmbeddedView()
}

func (h *embeddedPlayerRouteHost) PlayerSnapshot() welcome.PlayerRouteSnapshot {
	snap := h.session.Main.CurrentSnapshot()
	title := snap.DisplayTitle(true)
	if title == "" {
		title = "BeePlayer"
	}
	return welcome.PlayerRouteSnapshot{
		Title:     title,
		Subtitle:  snap.Artist,
		Playing:   snap.State == model.StatePlaying,
		Position:  snap.Position,
		Duration:  snap.Duration,
		AudioOnly: snap.IsAudioOnly == model.MediaIsAudio,
	}
}

func (h *embeddedPlayerRouteHost) TogglePlayPause() {
	h.session.Main.TogglePlayPause()
}

func (h *embeddedPlayerRouteHost) ClosePlayerRoute() {
	s := h.session
	if s == nil {
		return
	}
	s.closePanels()
	if s.Core != nil {
		go s.Core.Shutdown()
	}
}

func (h *embeddedPlayerRouteHost) WatchSnapshot(onChange func()) func() {
	return h.session.Main.WatchSnapshot(onChange)
}

// presentPlayer shows the session's MainWindow on desktop, or mounts it as an
// inline full-screen Player Route inside WelcomeWindow on single-window platforms
// (iOS, Android, TV).
func (a *Application) presentPlayer(s *PlayerSession) {
	if s == nil || s.Main == nil {
		return
	}
	if !platform.IsSingleWindow() {
		s.Main.Show()
		return
	}
	a.showWelcome()
	if a.WelcomeWindow == nil {
		s.Main.Show()
		return
	}
	host := &embeddedPlayerRouteHost{app: a, session: s}
	s.Main.SetEmbeddedHost(
		func() *mygo.Window { return a.WelcomeWindow.Window() },
		func() { a.WelcomeWindow.ClosePlayer() },
		func() { a.WelcomeWindow.MinimizePlayer() },
	)
	a.WelcomeWindow.OpenPlayer(host)
}
