package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
)

func TestPrepareOpenedPathsNormalizesExpandsAndSplitsSubtitles(t *testing.T) {
	dir := t.TempDir()
	ep1 := filepath.Join(dir, "Episode 1.mkv")
	ep2 := filepath.Join(dir, "Episode 2.mkv")
	ep10 := filepath.Join(dir, "Episode 10.mkv")
	subDir := filepath.Join(dir, "Bonus")
	bonus := filepath.Join(subDir, "01_making_of.mp4")
	hiddenDir := filepath.Join(dir, ".hidden")
	hiddenVid := filepath.Join(hiddenDir, "secret.mp4")
	pluginDir := filepath.Join(dir, "sample.iinaplugin")
	pluginVid := filepath.Join(pluginDir, "demo.mp4")
	cover := filepath.Join(dir, "poster.jpg")
	nfo := filepath.Join(dir, "tvshow.nfo")
	dotFile := filepath.Join(dir, ".DS_Store")

	for _, d := range []string{subDir, hiddenDir, pluginDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{ep1, ep2, ep10, bonus, hiddenVid, pluginVid, cover, nfo, dotFile} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("folder_expands_naturally_and_skips_non_media", func(t *testing.T) {
		media, subs, expanded := prepareOpenedPaths([]string{dir})
		if !expanded {
			t.Fatal("expected expandedDir = true")
		}
		if len(subs) != 0 {
			t.Fatalf("unexpected subtitles: %v", subs)
		}
		want := []string{bonus, ep1, ep2, ep10}
		if !slices.Equal(media, want) {
			t.Fatalf("media = %v, want %v", media, want)
		}
	})

	t.Run("video_and_subtitle_dropped_together_are_partitioned", func(t *testing.T) {
		subPath := filepath.Join(dir, "Episode 1.srt")
		media, subs, expanded := prepareOpenedPaths([]string{
			"file://" + filepath.ToSlash(ep1),
			subPath,
			ep1, // duplicate after normalization
		})
		if expanded {
			t.Fatal("expected expandedDir = false for individual files")
		}
		if !slices.Equal(media, []string{ep1}) {
			t.Fatalf("media = %v, want [%s]", media, ep1)
		}
		if !slices.Equal(subs, []string{subPath}) {
			t.Fatalf("subtitles = %v, want [%s]", subs, subPath)
		}
	})

	t.Run("plugin_package_stays_in_media_for_installer", func(t *testing.T) {
		pkg := filepath.Join(dir, "ext.beeplugin")
		media, subs, expanded := prepareOpenedPaths([]string{pkg})
		if expanded || len(subs) != 0 || !slices.Equal(media, []string{pkg}) {
			t.Fatalf("got media=%v subs=%v expanded=%v", media, subs, expanded)
		}
	})
}

func TestWelcomeHomeDropPlaysLocalFileAndFolderDirectly(t *testing.T) {
	lib, err := mpv.LoadLibrary()
	if err != nil {
		t.Skipf("libmpv unavailable: %v", err)
	}
	dataDir := t.TempDir()
	a, err := NewApplication(dataDir)
	checkPluginE2E(t, err)
	a.Secrets = config.NewMemorySecretsStore()
	t.Cleanup(func() { checkPluginE2E(t, a.Shutdown()) })
	a.Players.Deps.NewMPV = func() *mpv.Controller { return mpv.NewNativeController(lib) }
	a.Players.Deps.Hardware = nil
	checkPluginE2E(t, a.Config.Set(config.KeyEnableAdvancedSettings, true))
	checkPluginE2E(t, a.Config.Set(config.KeyUserOptions, [][]string{
		{"config", "no"}, {"vo", "null"}, {"ao", "null"}, {"pause", "yes"},
	}))
	a.initializeHistoryWindows("dev")

	mediaDir := t.TempDir()
	clip1 := filepath.Join(mediaDir, "Clip 1.wav")
	clip2 := filepath.Join(mediaDir, "Clip 2.wav")
	for _, f := range []string{clip1, clip2} {
		checkPluginE2E(t, os.WriteFile(f, pluginE2EWave(), 0o600))
	}
	checkPluginE2E(t, os.WriteFile(filepath.Join(mediaDir, "cover.jpg"), []byte("not media"), 0o600))

	tt := ui.NewTester(a.WelcomeWindow.View(), 1080, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Dropping a local file via transfer.Data (FileData) onto Home starts playback immediately.
	fd, err := transfer.FileData(clip1)
	checkPluginE2E(t, err)
	if op := tt.DropData(ui.Point{X: 540, Y: 360}, fd, transfer.Copy); op == transfer.None {
		t.Fatal("DropData(FileData) on Home returned None")
	}
	core := a.Players.Active()
	if core == nil {
		t.Fatal("expected active player core after dropping local file onto Home")
	}
	waitForPlayback(t, core, func(s player.Snapshot) bool {
		return (s.State == model.StatePaused || s.State == model.StatePlaying) && s.CurrentURL == clip1
	})

	// Dropping a local folder onto Home opens all media files in one playlist window (even with separate-window default).
	if !tt.DropFiles(ui.Point{X: 540, Y: 360}, mediaDir) {
		t.Fatal("DropFiles(folder) on Home returned false")
	}
	folderCore := a.Players.Active()
	if folderCore == nil || folderCore == core {
		t.Fatalf("expected new player core for dropped folder (alwaysOpenInNewWindow=true)")
	}
	if got := len(a.Players.All()); got != 2 {
		t.Fatalf("expected 2 total cores (1 single file + 1 grouped folder playlist), got %d", got)
	}
	waitForPlayback(t, folderCore, func(s player.Snapshot) bool {
		return (s.State == model.StatePaused || s.State == model.StatePlaying) && len(s.Playlist) == 2
	})
}
