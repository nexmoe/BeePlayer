package app

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

type mockDefaultPlayerExtras struct {
	platform.PlatformExtras
	defaults map[string]bool
	applied  []platform.FileAssociationRequest
	applyErr error
}

func (m *mockDefaultPlayerExtras) ApplyFileAssociations(req platform.FileAssociationRequest) error {
	m.applied = append(m.applied, req)
	if m.applyErr != nil {
		return m.applyErr
	}
	if m.defaults == nil {
		m.defaults = make(map[string]bool)
	}
	for _, ext := range req.Extensions {
		m.defaults[ext] = true
	}
	return nil
}

func (m *mockDefaultPlayerExtras) RefreshFileIcons() error        { return nil }
func (m *mockDefaultPlayerExtras) OpenDefaultAppsSettings() error { return nil }
func (m *mockDefaultPlayerExtras) QueryDefaultExtensions(exts []string) map[string]bool {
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
	extras := &mockDefaultPlayerExtras{
		defaults: map[string]bool{"mp4": false, "mkv": false, "mov": false},
	}
	a := &Application{Config: cfg, Extras: extras}
	dp := welcomeDefaultPlayer{app: a}

	if dp.IsDefaultVideoPlayer() {
		t.Fatal("expected IsDefaultVideoPlayer = false when no core video extension is default")
	}

	// If user already manually set a common video format (e.g. mp4) to BeePlayer, do not keep prompting.
	extras.defaults["mp4"] = true
	if !dp.IsDefaultVideoPlayer() {
		t.Fatal("expected IsDefaultVideoPlayer = true when a core video extension is already default")
	}

	extras.defaults["mp4"] = false
	if err := dp.SetAsDefaultVideoPlayer(); err != nil {
		t.Fatalf("SetAsDefaultVideoPlayer: %v", err)
	}
	if len(extras.applied) != 1 {
		t.Fatalf("ApplyFileAssociations calls = %d, want 1", len(extras.applied))
	}
	if !dp.IsDefaultVideoPlayer() {
		t.Fatal("expected IsDefaultVideoPlayer = true after SetAsDefaultVideoPlayer")
	}
}
