package app

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// embeddedExitShutdownDelay waits for the mobile card-collapse spring (~360ms)
// to finish before running libmpv teardown, SQLite resume-position flush, and
// WelcomeWindow history refresh so the exit animation stays smooth at 120Hz.
const embeddedExitShutdownDelay = 420 * time.Millisecond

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
	s.Main.PrepareExitTransition()
	s.closePanels()
	if s.Core != nil {
		if h.app.Players.Active() == s.Core {
			h.app.Players.SetActive(nil)
		}
		core := s.Core
		// Freeze the last decoded video frame and silence audio immediately,
		// then defer mpv teardown + SQLite/history refresh until after the
		// card-collapse spring finishes so exit stays smooth at 120Hz.
		core.PauseSilent()
		if platform.IsSingleWindow() {
			time.AfterFunc(embeddedExitShutdownDelay, func() {
				core.Shutdown()
			})
		} else {
			go core.Shutdown()
		}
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
	if a.WelcomeWindow == nil {
		a.WelcomeWindow = a.newWelcomeWindow(Version)
	}
	if a.WelcomeWindow == nil {
		return
	}
	host := &embeddedPlayerRouteHost{app: a, session: s}
	s.Main.SetEmbeddedHost(
		func() *mygo.Window { return a.WelcomeWindow.Window() },
		func() {
			// Freeze playback & hide glass chrome BEFORE starting the exit spring
			// so the very first collapse frame runs cleanly at 120Hz.
			if s.Core != nil {
				s.Core.PauseSilent()
			}
			// A different session may already occupy the single player route.
			a.WelcomeWindow.DetachPlayer(host)
			host.ClosePlayerRoute()
		},
		func() { a.WelcomeWindow.MinimizePlayer() },
	)
	if s.Mini != nil && s.Mini.IsOpen() {
		s.Mini.Window().Hide()
	}
	if s.Core.Info.Snapshot().InMiniPlayer {
		s.Core.Info.Update(func(p *player.Snapshot) { p.InMiniPlayer = false })
	}
	a.showWelcome()
	a.WelcomeWindow.OpenPlayer(host)
}
