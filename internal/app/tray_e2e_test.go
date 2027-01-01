// Surface: desktop tray and BeePlayer logo menus.
package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apptest"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func TestUpdateMenusDesktop(t *testing.T) {
	updates := &UpdateController{version: "1.2.3"}
	a := newDesktopWithUpdater(t, updates)
	if a == nil {
		return
	}
	// Use the same local release endpoint and transport as the updater tests.
	releases := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/nexmoe/BeePlayer/releases" {
			fmt.Fprint(w, "[]")
			return
		}
		select {
		case tag := <-releases:
			switch tag {
			case "":
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
			case "unreleased":
				http.NotFound(w, r)
			default:
				fmt.Fprintf(w, `{"tag_name":%q}`, tag)
			}
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(releases)
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	updates.client.Store(&http.Client{Transport: releaseTestTransport{target}})
	trayShows := func(label string) bool {
		for _, item := range a.quickMenu.Items() {
			if item.Label == label && item.Disabled && item.Click == nil {
				return true
			}
		}
		return false
	}
	t.Run("user checks for updates from the logo and sees the result in the tray", func(t *testing.T) {
		// Given an installation that has not checked for updates yet.
		mygo.RunOnMain(func() {
			i18n.ApplyLocale("zh-Hans")
			w := a.newWelcomeWindow(updates.version)
			defer w.Close()
			view := ui.NewTester(w.View(), 1280, 800)
			defer view.Close()
			view.Advance(time.Second)
			if err := view.Click("BeePlayer Brand Lettering"); err != nil {
				t.Error(err)
				return
			}
			items := view.Menu()
			i := slices.Index(items, "版本：1.2.3")
			if i < 1 || i+3 >= len(items) || !slices.Equal(items[i-1:i+4], []string{"-", "版本：1.2.3", "尚未检查更新", "检查更新…", "-"}) {
				t.Errorf("logo menu = %v", items)
				return
			}
			if view.SystemMenu().Items[i].Enabled || view.SystemMenu().Items[i+1].Enabled || !trayShows("版本：1.2.3") || !trayShows("尚未检查更新") {
				t.Error("expected read-only version and status in both menus")
			}
			// When the user chooses the only action in the update group.
			if err := view.ChooseMenuItem("检查更新…"); err != nil {
				t.Error(err)
			}
		})
		if t.Failed() {
			return
		}
		waitForTVUI(t, "update check", func() bool {
			for _, item := range a.quickMenu.Items() {
				if item.Label == "检查更新…" {
					return item.Disabled && trayShows("正在检查更新…")
				}
			}
			return false
		})
		releases <- "v1.2.3"
		// Then the status updates without reopening the app.
		waitForTVUI(t, "up to date", func() bool { return !updates.checking.Load() && trayShows("已是最新版本") })
		dialogs := apptest.Dialogs()
		if len(dialogs) != 1 || dialogs[0].Message == nil || dialogs[0].Message.Message != "已是最新版本" {
			t.Error("expected the update dialog to show the same localized result as the menu")
		}
	})
	if t.Failed() {
		return
	}
	t.Run("user retries a failed tray check and reads the new version from the logo in another language", func(t *testing.T) {
		// Given an unavailable release server, the previous success must not persist.
		mygo.RunOnMain(func() { i18n.ApplyLocale("zh-Hans") })
		releases <- ""
		chooseTrayItem(t, a, "检查更新…")
		waitForTVUI(t, "check failed", func() bool { return !updates.checking.Load() && trayShows("检查更新失败") })
		// When the server recovers and a newer release exists.
		releases <- "v1.3.0"
		chooseTrayItem(t, a, "检查更新…")
		waitForTVUI(t, "new version", func() bool { return !updates.checking.Load() && trayShows("发现新版本 1.3.0") })
		// Then changing languages keeps the result and current version distinct.
		mygo.RunOnMain(func() {
			i18n.ApplyLocale("en")
			w := a.newWelcomeWindow(updates.version)
			defer w.Close()
			view := ui.NewTester(w.View(), 1280, 800)
			defer view.Close()
			view.Advance(time.Second)
			if err := view.Click("BeePlayer Brand Lettering"); err != nil {
				t.Error(err)
				return
			}
			for _, label := range []string{"Version: 1.2.3", "Version 1.3.0 available", "Check for Updates…"} {
				if !slices.Contains(view.Menu(), label) {
					t.Errorf("missing %q in %v", label, view.Menu())
				}
			}
		})
	})
	if t.Failed() {
		return
	}
	t.Run("user checks a feed with no published release", func(t *testing.T) {
		// Given a release feed with no stable builds.
		mygo.RunOnMain(func() { i18n.ApplyLocale("en") })
		releases <- "unreleased"
		// When the user checks again.
		chooseTrayItem(t, a, "Check for Updates…")
		// Then an empty feed is distinct from being up to date.
		waitForTVUI(t, "no releases", func() bool { return !updates.checking.Load() && trayShows("No releases available") })
	})
}

func TestLogoMenuDesktop(t *testing.T) {
	a := newBigScreenDesktop(t)
	if a == nil {
		return
	}
	t.Run("user clicks the BeePlayer logo once to enter and leave Big Screen", func(t *testing.T) {
		// Given the desktop home page and a windowed library.
		mygo.RunOnMain(func() {
			i18n.ApplyLocale("zh-Hans")
			win := a.WelcomeWindow.Show()
			win.SetFullScreen(false)
			w := a.newWelcomeWindow("test")
			defer w.Close()
			view := ui.NewTester(w.View(), 1280, 800)
			defer view.Close()
			view.Advance(time.Second)
			// When the user clicks the lettering, the menu opens without switching modes.
			if err := view.Click("BeePlayer Brand Lettering"); err != nil {
				t.Error(err)
				return
			}
			items := view.Menu()
			if len(items) == 0 || items[0] != "进入大屏模式" || !slices.Contains(items, "设置…") || platform.IsBigScreen() {
				t.Errorf("unexpected logo menu %v, Big Screen = %v", items, platform.IsBigScreen())
				return
			}
			// Then the first action switches the existing library, and the logo offers a way back.
			if err := view.ChooseMenuItem("进入大屏模式"); err != nil {
				t.Error(err)
				return
			}
			if !platform.IsBigScreen() || !fillsBigScreen(win) || len(apptest.Windows()) != 1 {
				t.Error("logo did not switch the library to Big Screen")
			}
			view.Advance(time.Second)
			if err := view.Click("BeePlayer Brand Lettering"); err != nil {
				t.Error(err)
				return
			}
			if err := view.ChooseMenuItem("退出大屏模式"); err != nil {
				t.Errorf("return to desktop: %v, menu %v", err, view.Menu())
			}
			if platform.IsBigScreen() || win.IsFullScreen() {
				t.Error("logo did not restore the windowed library")
			}
		})
	})
	t.Run("user opens the menu from the compact library header", func(t *testing.T) {
		// Given a narrow library with the logo above the tabs.
		mygo.RunOnMain(func() {
			w := a.newWelcomeWindow("test")
			defer w.Close()
			w.SelectNav(welcome.NavAllMedia)
			view := ui.NewTester(w.View(), 390, 844)
			defer view.Close()
			view.Advance(time.Second)
			// When the user clicks the logo and chooses Open File.
			if err := view.Click("BeePlayer Brand Lettering"); err != nil {
				t.Error(err)
				return
			}
			if err := view.ChooseMenuItem(i18n.T("welcome.quickOpen.openFile")); err != nil {
				t.Errorf("open file: %v, menu %v", err, view.Menu())
				return
			}
			// Then the file chooser appears without leaving the library.
			dialogs := apptest.Dialogs()
			if len(dialogs) != 1 || dialogs[0].Open == nil || w.CurrentNav() != welcome.NavAllMedia {
				t.Errorf("dialogs = %v, page = %s", dialogs, w.CurrentNav())
			}
		})
	})
	t.Run("user opens settings from the About logo", func(t *testing.T) {
		// Given the logo on the About page.
		mygo.RunOnMain(func() {
			w := a.newWelcomeWindow("test")
			defer w.Close()
			w.SelectNav(welcome.NavAbout)
			view := ui.NewTester(w.View(), 1280, 800)
			defer view.Close()
			view.Advance(time.Second)
			// When the user opens the logo menu and selects Settings.
			if err := view.Click("About BeePlayer Logo"); err != nil {
				t.Error(err)
				return
			}
			if err := view.ChooseMenuItem(i18n.T("menu.app.settings")); err != nil {
				t.Error(err)
			}
		})
		// Then the existing window navigates to Settings.
		waitForTVUI(t, "settings", func() bool { return a.WelcomeWindow.CurrentNav() == welcome.NavSettings })
	})
}

// MyGo's desktop harness exposes the tray's visibility but has no tray item
// picker. Select the enabled item on the menu installed on the tray.
func chooseTrayItem(t *testing.T, a *Application, label string) {
	t.Helper()
	var found bool
	mygo.RunOnMain(func() {
		if a.tray == nil || !a.tray.Visible() || a.quickMenu == nil {
			return
		}
		for _, item := range a.quickMenu.Items() {
			if item.Label == label && !item.Disabled && !item.Hidden && item.Click != nil {
				found = true
				item.Click(item, nil)
				return
			}
		}
	})
	if !found {
		t.Fatalf("no visible tray offering %q", label)
	}
}

func TestTrayDesktop(t *testing.T) {
	a := newBigScreenDesktop(t)
	if a == nil {
		return
	}
	w := a.WelcomeWindow
	t.Run("user brings a parked preview into Big Screen and opens a URL in the same window", func(t *testing.T) {
		// Given the development window parked without focus on startup.
		mygo.RunOnMain(func() {
			i18n.ApplyLocale("en")
			win := w.Show()
			win.SetFullScreen(false)
			win.Blur()
			w.PrepareBackgroundPreview()
		})
		// When Big Screen is explicitly requested, the preview comes forward.
		chooseTrayItem(t, a, "Enter Big Screen Mode")
		if w.IsBackgroundPreview() || !fillsBigScreen(w.Window()) || !w.Window().IsFocused() {
			t.Fatal("tray left the preview at the edge of the display")
		}
		chooseTrayItem(t, a, "Open URL…")
		// Then the URL sheet opens in the library without an extra desktop window.
		waitForTVUI(t, "URL sheet", w.HasModalOverlay)
		if len(apptest.Windows()) != 1 {
			t.Fatal("tray opened a separate desktop window in Big Screen")
		}
		mygo.RunOnMain(func() { w.NavigateBack(); a.SetBigScreenMode(false) })
	})
	t.Run("user enters Big Screen from the tray with a minimized library", func(t *testing.T) {
		// Given a minimized window and no active player.
		mygo.RunOnMain(func() {
			i18n.ApplyLocale("en")
			win := w.Show()
			win.SetFullScreen(false)
			win.Minimize()
			win.Blur()
		})
		// When the user selects Big Screen from the tray.
		chooseTrayItem(t, a, "Enter Big Screen Mode")
		// Then a single focused library fills the screen and the menu switches to Exit.
		win := w.Window()
		if !platform.IsBigScreen() || win.IsMinimized() || !win.IsVisible() || !fillsBigScreen(win) || !win.IsFocused() || len(apptest.Windows()) != 1 || a.Players.Active() != nil {
			t.Fatal("expected the existing library in full-screen TV mode")
		}
		chooseTrayItem(t, a, "Exit Big Screen Mode")
		if platform.IsBigScreen() || win.IsFullScreen() {
			t.Fatal("exiting did not restore the windowed desktop")
		}
	})
	t.Run("user reopens a closed library and switches languages while in Big Screen", func(t *testing.T) {
		// Given the application is still running without its library window.
		mygo.RunOnMain(func() {
			i18n.ApplyLocale("zh-Hans")
			w.Close()
		})
		// When the user enters through the tray and switches to Japanese.
		chooseTrayItem(t, a, "进入大屏模式")
		if win := w.Window(); win == nil || !win.IsVisible() || !fillsBigScreen(win) || !platform.IsBigScreen() {
			t.Fatal("tray did not reopen a fullscreen library")
		}
		mygo.RunOnMain(func() { i18n.ApplyLocale("ja") })
		// Then the localized tray can return to desktop and bring the hidden window back.
		chooseTrayItem(t, a, "大画面モードを終了")
		mygo.RunOnMain(func() {
			w.Show().Hide()
			i18n.ApplyLocale("ko")
		})
		chooseTrayItem(t, a, "메인 창 표시")
		if !w.Window().IsVisible() || platform.IsBigScreen() {
			t.Fatal("expected a visible desktop library")
		}
	})
	t.Run("user switches a paused recording between the desktop player and Big Screen", func(t *testing.T) {
		// Given a local recording paused one second in, with the library hidden.
		configureV2Player(t, a)
		setStoragePreference(t, a.Config, config.KeyAutoSwitchToMusicMode, false)
		setStoragePreference(t, a.Config, config.KeyPauseWhenOpen, true)
		path := filepath.Join(t.TempDir(), "Recording.wav")
		checkPluginE2E(t, os.WriteFile(path, pluginE2EWave(), 0600))
		mygo.RunOnMain(func() {
			i18n.ApplyLocale("en")
			w.Show().Hide()
			apptest.AnswerOpen([]string{path})
		})
		chooseTrayItem(t, a, "Open File…")
		core := a.Players.Active()
		waitForPlayback(t, core, func(s player.Snapshot) bool { return s.State == model.StatePaused && s.Duration > 0 })
		checkPluginE2E(t, core.SeekTo(1))
		waitForPlayback(t, core, func(s player.Snapshot) bool { return s.Position >= 0.95 })
		// When the user enters Big Screen and opens Settings from the tray.
		chooseTrayItem(t, a, "Enter Big Screen Mode")
		waitForTVUI(t, "embedded recording", func() bool {
			return w.IsPlayerFullScreen() && fillsBigScreen(w.Window()) && w.Window().IsVisible()
		})
		chooseTrayItem(t, a, "Settings…")
		waitForTVUI(t, "settings over minimized recording", func() bool {
			return w.IsPlayerMinimized() && w.CurrentNav() == welcome.NavSettings
		})
		// Then leaving Big Screen returns to the same paused file and position.
		chooseTrayItem(t, a, "Exit Big Screen Mode")
		waitForTVUI(t, "desktop recording", func() bool {
			s := a.activeSession()
			return !w.HasActivePlayer() && s != nil && s.Main.Window() != nil && s.Main.Window().IsVisible()
		})
		s := core.Info.Snapshot()
		if a.Players.Active() != core || s.CurrentURL != path || s.State != model.StatePaused || s.Position < .95 || s.Position > 1.05 {
			t.Fatalf("returned to %q, %v at %f", s.CurrentURL, s.State, s.Position)
		}
	})
}
