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

func TestLegacyThumbnailBudgetDoesNotDisableSharedCache(t *testing.T) {
	// Given an application with a cached preview.
	dir := t.TempDir()
	cfg, err := config.OpenStore(filepath.Join(dir, "preferences.json"))
	if err != nil {
		t.Fatal(err)
	}
	setStoragePreference(t, cfg, config.KeyTempStorageFolder, filepath.Join(dir, "temp"))
	a, err := NewApplication(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown() })
	key := ffmpeg.CacheKey{FileHash: "clip", Width: 1}
	thumbnails := []model.Thumbnail{{Width: 1, Height: 1, RGBA: []byte{0, 0, 0, 255}}}
	if err := a.ThumbnailCache.Store(key, thumbnails); err != nil {
		t.Fatal(err)
	}
	// A legacy preference write must leave the shared cache usable.
	if err := a.Config.Set(config.KeyMaxThumbnailPreviewCacheSize, 0); err != nil {
		t.Fatal(err)
	}
	size, err := a.ThumbnailCache.SizeBytes()
	if err != nil || size <= 0 {
		t.Fatalf("existing thumbnail disk usage = %d, error = %v", size, err)
	}
	key.FileHash = "another-clip"
	if err := a.ThumbnailCache.Store(key, thumbnails); err != nil {
		t.Fatal(err)
	}
	if size, err := a.CacheManager.SizeBytes(); err != nil || size <= 0 {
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

func TestLegacyThumbnailBudgetKeepsPreviewsAtStartup(t *testing.T) {
	t.Run("user restarts with a legacy zero budget saved", func(t *testing.T) {
		// Given saved settings and a cache that still contains a preview from the prior installation.
		dir := t.TempDir()
		cfg, err := config.OpenStore(filepath.Join(dir, "preferences.json"))
		if err != nil {
			t.Fatal(err)
		}
		temp := filepath.Join(dir, "temp")
		setStoragePreference(t, cfg, config.KeyTempStorageFolder, temp)
		cache, err := ffmpeg.NewThumbnailCache(filepath.Join(temp, "thumbnails"), 1)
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

		// The shared cache keeps existing previews when the app starts.
		a, err := NewApplication(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.Shutdown() })
		if size, err := a.CacheManager.SizeBytes(); err != nil || size <= 0 {
			t.Fatalf("startup disk cache usage = %d, error = %v", size, err)
		}
	})
}

func TestBindThemeDefaultsDarkAndTracksPreference(t *testing.T) {
	a, err := NewApplication(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown() })

	if got := config.Theme(a.Config.Int(config.KeyThemeMaterial)); got != config.ThemeDark {
		t.Fatalf("default KeyThemeMaterial = %v, want ThemeDark", got)
	}

	var applied []mygo.ThemeSource
	a.bindThemeWith(func(src mygo.ThemeSource) {
		applied = append(applied, src)
	})
	if len(applied) != 1 || applied[0] != mygo.ThemeDark {
		t.Fatalf("initial applied theme sources = %v, want [%q]", applied, mygo.ThemeDark)
	}

	for _, tc := range []struct {
		pref config.Theme
		want mygo.ThemeSource
	}{
		{config.ThemeLight, mygo.ThemeLight},
		{config.ThemeSystem, mygo.ThemeSystem},
		{config.ThemeDark, mygo.ThemeDark},
	} {
		if err := a.Config.Set(config.KeyThemeMaterial, tc.pref); err != nil {
			t.Fatal(err)
		}
		if got := applied[len(applied)-1]; got != tc.want {
			t.Fatalf("applied theme source after %v = %q, want %q", tc.pref, got, tc.want)
		}
	}
}
