package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apptest"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

const storageDesktopTest = "BEEPLAYER_STORAGE_FAKE_DESKTOP"

func TestStorageDesktop(t *testing.T) {
	if os.Getenv(storageDesktopTest) != "1" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestStorageDesktop$", "-test.v")
		home := t.TempDir()
		cmd.Env = append(os.Environ(), storageDesktopTest+"=1", "APPDATA="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME="+home)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fake desktop: %v\n%s", err, out)
		}
		return
	}

	a, err := NewApplication(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a.Secrets = config.NewMemorySecretsStore()
	setStoragePreference(t, a.Config, config.KeyDownloadDir, t.TempDir())
	t.Cleanup(func() { _ = a.Shutdown() })
	mygo.RunOnMain(func() { a.initializeWindows("test", "test") })

	t.Run("welcome ignores old launch preferences", func(t *testing.T) {
		const oldKey config.Key = "actionAfterLaunch"
		if _, ok := config.LookupKeyMeta(oldKey); ok {
			t.Fatalf("retired launch preference %q is still registered", oldKey)
		}
		// Older preferences saved 0 for Welcome, 1 for the file dialog, and 2 for no action.
		for _, oldAction := range []int{0, 1, 2} {
			apptest.Reset()
			setStoragePreference(t, a.Config, oldKey, oldAction)
			mygo.RunOnMain(a.activate)
			if wins := apptest.Windows(); len(wins) != 1 || wins[0].Title() != i18n.T("welcome.windowTitle") || !wins[0].IsVisible() {
				t.Fatalf("stored launch action %d did not show the Welcome Window: %v", oldAction, wins)
			}
			if dialogs := apptest.Dialogs(); len(dialogs) != 0 {
				t.Fatalf("stored launch action %d opened a dialog: %v", oldAction, dialogs)
			}
			mygo.RunOnMain(a.WelcomeWindow.Close)
		}
	})
	t.Run("a player window takes precedence", func(t *testing.T) {
		var session *PlayerSession
		mygo.RunOnMain(func() {
			c := player.NewCore(1, player.CoreDeps{Config: a.Config})
			session = a.session(c)
			session.Mini.Show().Hide()
			a.activate()
		})
		if a.WelcomeWindow.IsOpen() {
			t.Fatal("activation opened Welcome while a player window was open")
		}
		mygo.RunOnMain(func() {
			session.Mini.Close()
			session.Core.Shutdown()
			a.activate()
		})
		if !a.WelcomeWindow.IsOpen() {
			t.Fatal("activation did not reopen Welcome after the player window closed")
		}
		mygo.RunOnMain(a.WelcomeWindow.Close)
	})
	t.Run("dialogs follow folder changes", func(t *testing.T) {
		apptest.Reset()
		openDir := t.TempDir()
		playlists := filepath.Join(t.TempDir(), "new", "playlists")
		setStoragePreference(t, a.Config, config.KeyDefaultOpenFolder, openDir)
		setStoragePreference(t, a.Config, config.KeyPlaylistFolder, playlists)
		mygo.RunOnMain(func() {
			a.Actions.OpenFileDialog(false)
			a.Actions.SavePlaylistDialog(nil)
		})
		dialogs := apptest.Dialogs()
		if len(dialogs) != 2 || dialogs[0].Open == nil || dialogs[0].Open.DefaultPath != openDir ||
			dialogs[1].Save == nil || dialogs[1].Save.DefaultPath != playlists {
			t.Fatalf("dialog initial directories = %+v", dialogs)
		}
		if info, err := os.Stat(playlists); err != nil || !info.IsDir() {
			t.Fatalf("playlist directory was not created: %v", err)
		}
		setStoragePreference(t, a.Config, config.KeyDefaultOpenFolder, filepath.Join(openDir, "missing"))
		mygo.RunOnMain(func() { a.Actions.OpenFileDialog(false) })
		if got := apptest.Dialogs()[2].Open.DefaultPath; got != "" {
			t.Fatalf("dialog used missing open directory %q", got)
		}
	})
	t.Run("online subtitles use the selected cache", func(t *testing.T) {
		root := t.TempDir()
		setStoragePreference(t, a.Config, config.KeySubStorageFolder, root)
		candidate := subtitle.Candidate{ID: "one", Name: "Clip"}
		var paths []string
		var downloadErr error
		mygo.RunOnMain(func() {
			a.showSubtitleCandidates(nil, []subtitle.Candidate{candidate})
			a.SubChooseWindow.DownloadFunc = func(context.Context, subtitle.Candidate) ([]subtitle.DownloadedFile, error) {
				return []subtitle.DownloadedFile{{Name: "clip.srt", Data: []byte("subtitle")}}, nil
			}
			a.SubChooseWindow.ToggleCandidate(candidate)
			paths, downloadErr = a.SubChooseWindow.DownloadSelected(t.Context())
			a.SubChooseWindow.Close()
		})
		if want := filepath.Join(root, "online", "clip.srt"); downloadErr != nil || len(paths) != 1 || paths[0] != want {
			t.Fatalf("subtitle paths = %v, error = %v, want %q", paths, downloadErr, want)
		}
	})
}

func setStoragePreference(t *testing.T, cfg *config.Store, key config.Key, value any) {
	t.Helper()
	if err := cfg.Set(key, value); err != nil {
		t.Fatal(err)
	}
}

func TestThumbnailCacheUsesTemporaryStorage(t *testing.T) {
	root := t.TempDir()
	for _, variable := range []string{"HOME", "LOCALAPPDATA", "XDG_CACHE_HOME"} {
		t.Setenv(variable, root)
	}
	a, err := NewApplication(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown() })
	dir := filepath.Join(config.ConfiguredStorageFolder(a.Config, config.StorageTemp), "thumbnails")
	if _, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	}
	if a.Players.Deps.ThumbnailCache != a.ThumbnailCache || a.CacheManager.Cache() != a.ThumbnailCache {
		t.Fatal("the player and settings do not share a thumbnail cache")
	}
	selected := t.TempDir()
	setStoragePreference(t, a.Config, config.KeyTempStorageFolder, selected)
	if err := a.ThumbnailCache.Store(ffmpeg.CacheKey{FileHash: "test", Width: 1}, []model.Thumbnail{
		{Width: 1, Height: 1, RGBA: []byte{0, 0, 0, 255}},
	}); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(filepath.Join(selected, "thumbnails")); err != nil || len(entries) != 1 {
		t.Fatalf("selected folder contains %v, %v", entries, err)
	}
	if size, err := a.CacheManager.SizeBytes(); err != nil || size == 0 {
		t.Fatalf("settings cache size = %d, %v", size, err)
	}
	if err := a.CacheManager.Clear(); err != nil {
		t.Fatal(err)
	}
	if size, err := a.CacheManager.SizeBytes(); err != nil || size != 0 {
		t.Fatalf("settings cache size after clearing = %d, %v", size, err)
	}
}
