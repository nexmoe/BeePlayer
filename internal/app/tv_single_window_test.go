// Surface: MyGo's simulated desktop with the real Welcome and player routes.
package app

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apptest"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func TestTVSingleWindow(t *testing.T) {
	a := newBigScreenDesktop(t)
	if a == nil {
		return
	}
	w := a.WelcomeWindow
	mygo.RunOnMain(func() { a.Players.Deps.NewMPV = newReviewDecoder })
	tap := func(action gamepad.Action) {
		ev := gamepad.Event{Device: gamepad.DeviceSwitch, Action: action, Pressed: true}
		a.gamepadManager.InjectEvent(ev)
		ev.Pressed = false
		a.gamepadManager.InjectEvent(ev)
		mygo.RunOnMain(func() {})
	}
	t.Run("user opens several movies and closes playback before leaving TV mode", func(t *testing.T) {
		// Given desktop preferences that normally open each file separately.
		checkPluginE2E(t, a.Config.Set(config.KeyAlwaysOpenInNewWindow, true))
		checkPluginE2E(t, a.Config.Set(config.KeyGroupSimultaneousOpensInPlaylist, false))
		dir := t.TempDir()
		paths := []string{filepath.Join(dir, "one.mkv"), filepath.Join(dir, "two.mkv"), filepath.Join(dir, "three.mkv")}
		for _, p := range paths {
			checkPluginE2E(t, os.WriteFile(p, []byte("test"), 0600))
		}
		// When opening files through the picker, an IPC request and the Welcome page.
		mygo.RunOnMain(func() {
			a.SetBigScreenMode(true)
			w.Window().Blur()
			apptest.AnswerOpen(paths[:2])
			a.Actions.OpenFileDialog(false)
		})
		waitForTVUI(t, "player in Welcome", w.IsPlayerFullScreen)
		if w.Window().IsFocused() {
			t.Error("opening media refocused a visible background window")
		}
		first := a.Players.Active()
		route := w.ActivePlayerRoute()
		if first == nil {
			t.Fatal("no current movie")
		}
		var err error
		mygo.RunOnMain(func() { _, err = a.openRequest(ipc.OpenRequest{Files: paths[:2], SeparateWindows: true}) })
		checkPluginE2E(t, err)
		mygo.RunOnMain(func() { a.playWelcomeURL(paths[2]) })
		waitForTVUI(t, "last file opened", func() bool { s := a.activeSession(); return s != nil && s.Core.Info.Snapshot().CurrentURL == paths[2] })
		mygo.RunOnMain(func() {
			a.Actions.NewWindow()
			err = a.HandleURL("beeplayer://open?pip=1&url=" + url.QueryEscape(paths[1]))
		})
		checkPluginE2E(t, err)
		waitForTVUI(t, "PiP in the same window", func() bool {
			return w.IsPlayerMinimized() && first.Info.Snapshot().CurrentURL == paths[1]
		})
		mygo.RunOnMain(func() {
			w.Window().Minimize()
			err = a.HandleURL("beeplayer://open?new_window=1&url=" + url.QueryEscape(paths[0]))
		})
		checkPluginE2E(t, err)
		waitForTVUI(t, "restored player after deep link", func() bool {
			return w.IsPlayerFullScreen() && !w.Window().IsMinimized() && first.Info.Snapshot().CurrentURL == paths[0]
		})
		// Then all opens reuse a single embedded session and one platform window.
		if n := len(a.Players.All()); n != 1 || a.Players.Active() != first {
			t.Errorf("opened %d playback sessions in one TV route", n)
		}
		if s := a.activeSession(); w.ActivePlayerRoute() != route || !s.Main.IsEmbedded() || s.Main.Window() != w.Window() || len(apptest.Windows()) != 1 {
			t.Error("playback escaped the Welcome window")
		}
		mygo.RunOnMain(func() { w.ClosePlayer(); a.SetBigScreenMode(false) })
		if n := len(apptest.Windows()); n != 1 {
			t.Errorf("leaving TV during the close animation created %d extra player windows", n-1)
		}
		waitForTVUI(t, "previous playback shutdown", func() bool { return first.Info.State() == model.StateShutDown })
	})
	t.Run("user returns to the library while other desktop players are parked", func(t *testing.T) {
		// Given two desktop movies, with the current one in Picture-in-Picture.
		var other, current *PlayerSession
		mygo.RunOnMain(func() {
			other = a.session(a.Players.NewPlayerCore())
			other.Core.Info.SetState(model.StatePlaying)
			current = a.session(a.Players.NewPlayerCore())
			current.Core.Info.Update(func(p *player.Snapshot) {
				p.State, p.VideoWidth, p.VideoHeight = model.StatePlaying, 1920, 1080
			})
			current.Main.TogglePIP()
		})
		waitForTVUI(t, "desktop PiP", func() bool {
			return current.Core.Info.Snapshot().PIPStatus == platform.PIPInPIP
		})
		old := other.Main.Window()
		mygo.RunOnMain(func() { a.SetBigScreenMode(true) })
		waitForTVUI(t, "current movie embedded", w.IsPlayerFullScreen)
		if current.Core.Info.Snapshot().PIPStatus != platform.PIPNotInPIP {
			t.Error("desktop PiP stayed open in TV mode")
		}
		for _, win := range apptest.Windows() {
			if win != w.Window() && win.IsVisible() {
				t.Error("another desktop player is still visible in TV mode")
			}
		}
		// When a late focus event refers to the parked player, Back still acts on the visible player.
		mygo.RunOnMain(func() {
			w.SelectNav(welcome.NavHome)
			a.Players.SetActive(other.Core)
		})
		tap(gamepad.ActionBack)
		tap(gamepad.ActionBack)
		if current.Main.BackGuardToast() == "" || other.Main.BackGuardToast() != "" {
			t.Error("Back reached the wrong player")
		}
		tap(gamepad.ActionBack)
		if w.ActivePlayerRoute() != nil {
			t.Fatal("Back did not close the active player")
		}
		mygo.RunOnMain(func() { a.Actions.ToggleMusicMode(current.Core) })
		if w.ActivePlayerRoute() != nil {
			t.Fatal("a delayed music-mode request reopened the closed player")
		}
		// Then input belongs to Welcome immediately, regardless of a stale active core.
		tap(gamepad.ActionNextTab)
		if w.CurrentNav() != welcome.NavAllMedia {
			t.Errorf("controller input after close did not reach the library: %s", w.CurrentNav())
		}
		movie := filepath.Join(t.TempDir(), "new.mkv")
		checkPluginE2E(t, os.WriteFile(movie, []byte("test"), 0600))
		mygo.RunOnMain(func() {
			a.Players.SetActive(other.Core)
			a.playWelcomeURL(movie)
		})
		waitForTVUI(t, "next movie in the same window", func() bool {
			s := a.embeddedSession()
			return s != nil && w.IsPlayerFullScreen() && s.Core.Info.Snapshot().CurrentURL == movie
		})
		next := a.Players.Active()
		if next == other.Core || next == current.Core || other.Core.Info.Snapshot().CurrentURL != "" {
			t.Error("opening a movie replaced a parked or closing desktop player")
		}
		mygo.RunOnMain(func() { w.ClosePlayer(); a.SetBigScreenMode(false) })
		if !old.IsVisible() {
			t.Error("parked desktop player did not return")
		}
		waitForTVUI(t, "embedded playback shutdown", func() bool { return current.Core.Info.State() == model.StateShutDown })
		waitForTVUI(t, "last movie shutdown", func() bool { return next.Info.State() == model.StateShutDown })
	})
	t.Run("user closes a desktop movie from the minimized TV player", func(t *testing.T) {
		// Given two desktop players, one already in music mode.
		var other, movie *PlayerSession
		mygo.RunOnMain(func() {
			other = a.session(a.Players.NewPlayerCore())
			other.Core.Info.SetState(model.StatePaused)
			movie = a.session(a.Players.NewPlayerCore())
			movie.Core.Info.SetState(model.StatePlaying)
			a.Actions.ToggleMusicMode(movie.Core)
		})
		desktop, mini := movie.Main.Window(), movie.Mini.Window()
		if desktop == nil || mini == nil || !mini.IsVisible() {
			t.Fatal("desktop music player not shown")
		}
		// When closing from the inline bar, Welcome owns the close action.
		mygo.RunOnMain(func() { a.SetBigScreenMode(true) })
		waitForTVUI(t, "music player in Welcome", w.IsPlayerFullScreen)
		mygo.RunOnMain(w.MinimizePlayer)
		waitForTVUI(t, "inline player bar", w.IsPlayerMinimized)
		mygo.RunOnMain(w.ClosePlayer)
		waitForTVUI(t, "closed movie shutdown", func() bool { return movie.Core.Info.State() == model.StateShutDown })
		// Then only that movie's hidden windows are destroyed.
		if !desktop.IsDestroyed() || !mini.IsDestroyed() || !w.IsOpen() {
			t.Errorf("closed main=%t mini=%t Welcome open=%t", desktop.IsDestroyed(), mini.IsDestroyed(), w.IsOpen())
		}
		mygo.RunOnMain(func() { a.SetBigScreenMode(false) })
		if !other.Main.Window().IsVisible() || other.Core.Info.State() != model.StatePaused {
			t.Error("closing a movie also closed another desktop player")
		}
	})
}
