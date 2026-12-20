package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/menu"
)

func TestUserLimitsThumbnailDiskUsage(t *testing.T) {
	// Given an application with a cached preview.
	a, err := NewApplication(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown() })
	key := ffmpeg.CacheKey{FileHash: "clip", Width: 1}
	thumbnails := []model.Thumbnail{{Width: 1, Height: 1, RGBA: []byte{0, 0, 0, 255}}}
	if err := a.ThumbnailCache.Store(key, thumbnails); err != nil {
		t.Fatal(err)
	}
	// When the user sets the disk budget to zero.
	if err := a.Config.Set(config.KeyMaxThumbnailPreviewCacheSize, 0); err != nil {
		t.Fatal(err)
	}
	// Then existing entries are evicted and subsequent previews stay off disk.
	if err := a.ThumbnailCache.Store(key, thumbnails); err != nil {
		t.Fatal(err)
	}
	if size, err := a.CacheManager.SizeBytes(); err != nil || size != 0 {
		t.Fatalf("thumbnail disk usage = %d, error = %v", size, err)
	}
}

func TestUserControlsRecentMenuWithoutLosingPlaybackHistory(t *testing.T) {
	t.Run("user hides automatically played files from the Open Recent menu", func(t *testing.T) {
		// Given explicit and automatic entries in playback history.
		a, err := NewApplication(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.Shutdown() })
		for _, entry := range []model.HistoryEntry{
			{URL: "/media/Explicit.mkv"},
			{URL: "/media/Automatic.mkv", AutomaticPlaylistItem: true},
		} {
			if err := a.History.Add(entry); err != nil {
				t.Fatal(err)
			}
		}
		m := menu.New(menu.MenuDeps{Config: a.Config, History: a.History, Manager: a.Players})
		off := m.BindLifecycle()
		defer off()
		if item := m.CurrentMenu().ItemByID("file.openRecent.0"); item == nil || item.Label != "Automatic.mkv" {
			t.Fatalf("initial first recent item = %+v", item)
		}
		// When the user limits Open Recent to manually opened files.
		if err := a.Config.Set(config.KeyTrackAllFilesInRecentOpenMenu, false); err != nil {
			t.Fatal(err)
		}
		// Then only their explicit entry appears there, with both history entries retained.
		if item := m.CurrentMenu().ItemByID("file.openRecent.0"); item == nil || item.Label != "Explicit.mkv" {
			t.Fatalf("filtered first recent item = %+v", item)
		}
		if item := m.CurrentMenu().ItemByID("file.openRecent.1"); item != nil || len(a.History.Entries()) != 2 {
			t.Fatalf("filtered second item = %+v, history = %+v", item, a.History.Entries())
		}
		if err := a.History.Add(model.HistoryEntry{URL: "/media/Automatic.mkv"}); err != nil {
			t.Fatal(err)
		}
		if item := m.CurrentMenu().ItemByID("file.openRecent.0"); item == nil || item.Label != "Automatic.mkv" {
			t.Fatalf("explicit reopen recent item = %+v", item)
		}
	})
}

func TestUserChoosesBetaUpdatesAndStartupCacheBudget(t *testing.T) {
	t.Run("user restarts with prereleases enabled and the disk cache disabled", func(t *testing.T) {
		// Given saved settings and a cache that still contains a preview from the prior installation.
		dir := t.TempDir()
		cfg, err := config.OpenStore(filepath.Join(dir, "preferences.json"))
		if err != nil {
			t.Fatal(err)
		}
		cache, err := ffmpeg.NewThumbnailCache(filepath.Join(dir, "thumbnails"), 1)
		if err != nil {
			t.Fatal(err)
		}
		if err := cache.Store(ffmpeg.CacheKey{FileHash: "old-preview", Width: 1},
			[]model.Thumbnail{{Width: 1, Height: 1, RGBA: []byte{0, 0, 0, 255}}}); err != nil {
			t.Fatal(err)
		}
		if err := cfg.Set(config.KeyMaxThumbnailPreviewCacheSize, 0); err != nil {
			t.Fatal(err)
		}
		if err := cfg.Set(config.KeyReceiveBetaUpdate, true); err != nil {
			t.Fatal(err)
		}
		wasBeta := mygo.Updater.Prereleases()
		t.Cleanup(func() { mygo.Updater.SetPrereleases(wasBeta) })

		// When the app starts, then it honors both saved preferences without opening a window.
		a, err := NewApplication(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.Shutdown() })
		a.bindUpdateChannel()
		if size, err := a.CacheManager.SizeBytes(); err != nil || size != 0 {
			t.Fatalf("startup disk cache usage = %d, error = %v", size, err)
		}
		if !mygo.Updater.Prereleases() {
			t.Fatal("updater did not restore beta channel")
		}
		if err := a.Config.Set(config.KeyReceiveBetaUpdate, false); err != nil {
			t.Fatal(err)
		}
		if mygo.Updater.Prereleases() {
			t.Fatal("updater stayed on beta after switching to stable")
		}
	})
}
