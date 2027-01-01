package app

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

type desktopAssociations struct {
	platform.PlatformExtras
	defaults map[string]bool
}

func (m *desktopAssociations) ApplyFileAssociations(req platform.FileAssociationRequest) error {
	if m.defaults == nil {
		m.defaults = make(map[string]bool)
	}
	for _, ext := range req.Extensions {
		m.defaults[ext] = true
	}
	return nil
}

func (m *desktopAssociations) RefreshFileIcons() error        { return nil }
func (m *desktopAssociations) OpenDefaultAppsSettings() error { return nil }
func (m *desktopAssociations) QueryDefaultExtensions(exts []string) map[string]bool {
	out := make(map[string]bool, len(exts))
	for _, ext := range exts {
		out[ext] = m.defaults[ext]
	}
	return out
}

func TestDefaultVideoPlayerExtensionsExcludeAnimatedImagesAndAudio(t *testing.T) {
	exts := defaultVideoPlayerExtensions()
	for _, want := range []string{"mp4", "mkv", "mov", "avi", "webm", "m4v"} {
		if !slices.Contains(exts, want) {
			t.Fatalf("defaultVideoPlayerExtensions missing %q", want)
		}
	}
	for _, forbid := range []string{"gif", "webp", "apng", "mp3", "flac", "srt"} {
		if slices.Contains(exts, forbid) {
			t.Fatalf("defaultVideoPlayerExtensions unexpectedly contains %q", forbid)
		}
	}
}

func TestWelcomeDefaultPlayerBridge(t *testing.T) {
	cfg, err := config.OpenStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatalf("config.OpenStore: %v", err)
	}
	extras := &desktopAssociations{
		defaults: map[string]bool{"mp4": false, "mkv": false, "mov": false},
	}
	a := &Application{Config: cfg, Extras: extras}
	dp := welcomeDefaultPlayer{app: a}

	t.Run("user changes MKV without changing any other file types", func(t *testing.T) {
		// Given MP4 already opens in BeePlayer and MOV opens elsewhere.
		extras.defaults["mp4"] = true
		if got, total := dp.DefaultVideoFormats(); !slices.Equal(got, []string{"mp4"}) || total < 3 {
			t.Fatalf("initial defaults = %v", got)
		}
		// When the user selects MKV on Home.
		if err := dp.SetAsDefaultVideoPlayer("mkv"); err != nil {
			t.Fatal(err)
		}
		// Then MP4 and MKV use BeePlayer and every other format is unchanged.
		if !extras.defaults["mp4"] || !extras.defaults["mkv"] || extras.defaults["mov"] || len(extras.defaults) != 3 {
			t.Fatalf("unexpected file defaults: %v", extras.defaults)
		}
	})

	t.Run("user cannot accidentally associate images from Home", func(t *testing.T) {
		// Given the user has not selected an image viewer.
		// When a non-video extension is supplied to the Home action.
		err := dp.SetAsDefaultVideoPlayer("gif")
		// Then the file is left alone.
		if err == nil || extras.defaults["gif"] {
			t.Fatalf("unexpected GIF association: %v, %v", extras.defaults, err)
		}
	})
}
