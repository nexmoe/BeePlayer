// Surface: native Me cards, playback history, libmpv, SQLite library and download manager.
package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func openMeView(t *testing.T, a *Application) *ui.Tester {
	t.Helper()
	w := a.newWelcomeWindow("test")
	t.Cleanup(w.Close)
	w.SelectNav(welcome.NavMe)
	view := ui.NewTester(w.View(), 1200, 1050)
	t.Cleanup(view.Close)
	view.SetLocale(i18n.LangEnglish)
	t.Cleanup(func() { view.SetLocale("") })
	view.Frame()
	return view
}

func TestMeContextMenus(t *testing.T) {
	t.Run("user removes one recent stream without losing a local file", func(t *testing.T) {
		// Given one local file and one network stream in playback history.
		a := newV2App(t, t.TempDir())
		local := filepath.Join(t.TempDir(), "Walk.mp4")
		checkPluginE2E(t, a.History.Add(model.HistoryEntry{URL: local, Name: "Walk.mp4"}))
		checkPluginE2E(t, a.History.Add(model.HistoryEntry{URL: "rtsp://stream.invalid/news", Name: "News", IsNetwork: true}))
		view := openMeView(t, a)

		// When opening the menu on the local thumbnail and then the stream title.
		checkPluginE2E(t, view.RightClick("Recent Thumb Walk.mp4"))
		reveal := i18n.T("welcome.recents.reveal")
		play := i18n.T("welcome.spotlight.playNow")
		if menu := view.Menu(); !slices.Contains(menu, play) || !slices.Contains(menu, reveal) {
			t.Fatalf("local file should offer playback and reveal, got %v", menu)
		}
		view.CloseMenu()
		checkPluginE2E(t, view.RightClick("Recent Grid Title News"))
		if menu := view.Menu(); !slices.Contains(menu, play) || slices.Contains(menu, reveal) {
			t.Fatalf("stream should offer playback without file manager, got %v", menu)
		}
		checkPluginE2E(t, view.ChooseMenuItem(i18n.T("welcome.recents.removeTooltip")))

		// Then only the local entry remains in the history and on screen.
		if entries := a.History.Entries(); len(entries) != 1 || entries[0].URL != local || view.HasExactText("News") || !view.HasExactText("Walk.mp4") {
			t.Fatalf("unexpected history %v, visible %v", entries, view.Texts())
		}
	})

	t.Run("user plays a local file only after choosing playback from the Chinese menu", func(t *testing.T) {
		// Given a playable local recording in the Chinese interface.
		a := newV2App(t, t.TempDir())
		configureV2Player(t, a)
		path := filepath.Join(t.TempDir(), "Recording.wav")
		checkPluginE2E(t, os.WriteFile(path, pluginE2EWave(), 0600))
		checkPluginE2E(t, a.History.Add(model.HistoryEntry{URL: path}))
		view := openMeView(t, a)
		view.SetLocale(i18n.LangChineseSimplified)
		view.Frame()

		// When right-clicking even the corner action, nothing plays or gets removed.
		checkPluginE2E(t, view.RightClick("从历史记录移除 Recording.wav"))
		if len(a.Players.All()) != 0 || !view.HasExactText("Recording.wav") {
			t.Fatal("right-click activated the card or its remove button")
		}
		checkPluginE2E(t, view.ChooseMenuItem("立即播放"))

		// Then the native player starts the selected file.
		waitForPlayback(t, a.Players.Active(), func(s player.Snapshot) bool {
			return s.CurrentURL == path && s.State == model.StatePlaying && s.Duration > 0
		})
	})

	t.Run("user opens the same movie from all three menus and removes it from favorites", func(t *testing.T) {
		// Given a favorite with a history entry and a paused download linked to the movie.
		a := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.ensureMediaPlatform())
		ctx := t.Context()
		checkPluginE2E(t, a.LibraryDB.PutSource(ctx, library.Source{ID: "films", Kind: "local", Name: "Films", Endpoint: t.TempDir()}))
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, library.MediaItem{ID: "city", Kind: "movie", Title: "City Lights", Overview: "A night in the city"}))
		checkPluginE2E(t, a.LibraryDB.PutMediaFile(ctx, library.MediaFile{ID: "film", ItemID: "city", SourceID: "films", Path: "city.mkv", Size: 1024}))
		checkPluginE2E(t, a.LibraryDB.SetFavorite(ctx, "city", true))
		checkPluginE2E(t, a.History.Add(model.HistoryEntry{URL: "beeplayer-file:film"}))
		checkPluginE2E(t, a.LibraryDB.PutDownload(ctx, library.Download{
			ID: "copy", State: download.StatePaused, SourceID: "films", RemotePath: "city.mkv",
			LocalPath: filepath.Join(a.Config.String(config.KeyDownloadDir), "city.mkv"),
		}))
		view := openMeView(t, a)

		// When opening details from each card menu, returning and removing the favorite.
		for _, tab := range []string{"recents", "downloads", "favorites"} {
			if tab != "recents" {
				checkPluginE2E(t, view.Click(i18n.T("welcome.nav."+tab)))
			}
			checkPluginE2E(t, view.RightClick("City Lights"))
			menu := view.Menu()
			canPlay := slices.Contains(menu, i18n.T("welcome.spotlight.playNow"))
			if canPlay != (tab != "downloads") || slices.Contains(menu, i18n.T("welcome.recents.reveal")) || view.HasText("A night in the city") {
				t.Fatalf("unexpected %s menu %v", tab, menu)
			}
			checkPluginE2E(t, view.ChooseMenuItem(i18n.T("welcome.spotlight.details")))
			view.Advance(time.Second)
			if !view.HasText("A night in the city") {
				t.Fatalf("wrong detail from %s: %v", tab, view.Texts())
			}
			view.Key(0, ui.KeyEscape)
			view.Advance(time.Second)
		}
		checkPluginE2E(t, view.RightClick("Favorite Title City Lights"))
		checkPluginE2E(t, view.ChooseMenuItem("Mark Watched"))
		checkPluginE2E(t, view.RightClick("City Lights"))
		if !slices.Contains(view.Menu(), "Mark Unwatched") {
			t.Fatalf("favorite menu did not reflect watched status: %v", view.Menu())
		}
		checkPluginE2E(t, view.ChooseMenuItem(i18n.T("welcome.me.unfavorite")))

		// Then the empty Favorites page agrees with the saved collection.
		ids, err := a.LibraryDB.ListFavorites(ctx)
		checkPluginE2E(t, err)
		if len(ids) != 0 || !view.HasText(i18n.T("welcome.library.emptyFavoritesTitle")) {
			t.Fatalf("remaining favorites %v, visible %v", ids, view.Texts())
		}
	})

	t.Run("user controls downloads through menus appropriate to each state", func(t *testing.T) {
		// Given downloads in different states while the queue is held during playback.
		a := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.ensureMediaPlatform())
		a.Downloads.SetPlaybackActive(true)
		ctx := t.Context()
		offline := filepath.Join(a.Config.String(config.KeyDownloadDir), "completed.mkv")
		data := pluginE2EWave()
		checkPluginE2E(t, os.WriteFile(offline, data, 0600))
		for _, state := range []string{download.StateQueued, download.StateRunning, download.StateCompleted, download.StateFailed} {
			name := state + ".mkv"
			task := library.Download{
				ID: state, State: state, SourceID: "beeplayer.offline", RemotePath: name,
				LocalPath: filepath.Join(a.Config.String(config.KeyDownloadDir), name),
			}
			if state != download.StateFailed {
				task.TotalBytes = int64(len(data))
			}
			if state == download.StateCompleted {
				task.DoneBytes = task.TotalBytes
			}
			checkPluginE2E(t, a.LibraryDB.PutDownload(ctx, task))
		}
		view := openMeView(t, a)
		checkPluginE2E(t, view.Click(i18n.T("welcome.nav.downloads")))
		menu := func(name string, actions ...string) {
			t.Helper()
			checkPluginE2E(t, view.RightClick("Download Thumb "+name+".mkv"))
			var want []string
			for _, action := range actions {
				want = append(want, i18n.T("welcome.downloads."+action))
			}
			if got := slices.DeleteFunc(view.Menu(), func(s string) bool { return s == "-" }); !slices.Equal(got, want) {
				t.Fatalf("%s menu %v, want %v", name, got, want)
			}
		}
		choose := func(action string) {
			t.Helper()
			checkPluginE2E(t, view.ChooseMenuItem(i18n.T("welcome.downloads."+action)))
			view.Frame()
		}

		// When managing the queue and deleting both a paused retry and a saved copy.
		menu("running", "pause", "cancel")
		view.CloseMenu()
		menu("queued", "pause", "cancel")
		choose("pause")
		menu("queued", "resume", "delete")
		choose("resume")
		menu("queued", "pause", "cancel")
		choose("cancel")
		menu("queued", "delete")
		choose("delete")
		menu("failed", "retry", "delete")
		choose("retry")
		menu("failed", "pause", "cancel")
		choose("pause")
		menu("failed", "resume", "delete")
		choose("delete")
		menu("completed", "play", "reveal", "delete")
		choose("delete")

		// Then the untouched task is still running and the offline file is gone.
		rows, err := a.LibraryDB.ListDownloads(ctx)
		checkPluginE2E(t, err)
		if len(rows) != 1 || rows[0].ID != "running" || rows[0].State != download.StateRunning || !view.HasExactText("running.mkv") {
			t.Fatalf("remaining downloads %v, visible %v", rows, view.Texts())
		}
		if _, err := os.Stat(offline); !os.IsNotExist(err) {
			t.Fatalf("deleted download still present: %v", err)
		}
	})
}
