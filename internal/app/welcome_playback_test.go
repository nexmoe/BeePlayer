package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type pendingWelcomeSource struct {
	vfs.Provider
	started  chan struct{}
	canceled chan struct{}
}

type welcomePlaybackDecoder struct {
	reviewPlayback
	initialized bool
}

func (b *welcomePlaybackDecoder) SetPreInitOptions(map[string]string) error {
	b.initialized = true
	return nil
}

func (p pendingWelcomeSource) Stat(ctx context.Context, name string) (vfs.Entry, error) {
	if name != "movie.mp4" {
		return p.Provider.Stat(ctx, name)
	}
	close(p.started)
	<-ctx.Done()
	close(p.canceled)
	return vfs.Entry{}, ctx.Err()
}

func TestWelcomeOpensPlayerWhileResolvingSource(t *testing.T) {
	if os.Getenv(storageDesktopTest) != "1" {
		exe, err := os.Executable()
		checkPluginE2E(t, err)
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestWelcomeOpensPlayerWhileResolvingSource$", "-test.v")
		home := t.TempDir()
		cmd.Env = append(os.Environ(), storageDesktopTest+"=1", "APPDATA="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME="+home)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("desktop: %v\n%s", err, out)
		}
		return
	}
	a, err := NewApplication(t.TempDir())
	checkPluginE2E(t, err)
	a.Secrets = config.NewMemorySecretsStore()
	decoder := &welcomePlaybackDecoder{reviewPlayback: reviewPlayback{wake: make(chan struct{})}}
	a.Players.Deps.NewMPV = func() *mpv.Controller { return mpv.NewController(decoder) }
	setStoragePreference(t, a.Config, config.KeyDownloadDir, t.TempDir())
	t.Cleanup(func() { checkPluginE2E(t, a.Shutdown()) })
	mygo.RunOnMain(func() {
		a.initializeWindows("test", "test")
		a.showWelcome()
	})
	checkPluginE2E(t, a.ensureMediaPlatform())
	dir := t.TempDir()
	local, err := vfs.NewLocal("pending-source", dir)
	checkPluginE2E(t, err)
	p := pendingWelcomeSource{Provider: local, started: make(chan struct{}), canceled: make(chan struct{})}
	checkPluginE2E(t, a.LibraryDB.PutSource(t.Context(), library.Source{ID: p.ID(), Kind: string(p.Kind()), Name: "Pending source"}))
	checkPluginE2E(t, a.VFSRegistry.Register(p))
	mygo.RunOnMain(func() { a.playWelcomeURL(sourcePlayURL(p.ID(), "movie.mp4")) })
	select {
	case <-p.started:
	case <-time.After(5 * time.Second):
		t.Fatal("source resolution did not start")
	}
	var visible, idle, initialized bool
	mygo.RunOnMain(func() {
		initialized = decoder.initialized
		if session := a.activeSession(); session != nil {
			win := session.Main.Window()
			visible = win != nil && win.IsVisible() && win != a.WelcomeWindow.Window()
			idle = session.Core.Info.State() == model.StateIdle
			session.Main.Close()
		}
	})
	if !visible || !idle || initialized {
		t.Fatalf("expected a visible idle player before source resolution or decoder startup, visible=%t idle=%t decoder initialized=%t", visible, idle, initialized)
	}
	select {
	case <-p.canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("closing the player did not cancel source resolution")
	}
	if len(a.Players.All()) != 1 {
		t.Fatal("source resolution created another player")
	}

	const clip = "clip.wav"
	checkPluginE2E(t, os.WriteFile(filepath.Join(dir, clip), pluginE2EWave(), 0o600))
	mygo.RunOnMain(func() {
		a.Players.Deps.NewMPV = newReviewDecoder
		a.playWelcomeURL(sourcePlayURL(p.ID(), clip))
	})
	waitForTVUI(t, "playback in the presented player", func() bool {
		s := a.activeSession()
		if s == nil || s.Main.Window() == nil || !s.Main.Window().IsVisible() {
			return false
		}
		snap := s.Core.Info.Snapshot()
		return snap.CurrentURL != "" && snap.MediaKey == library.MediaFileID(p.ID(), clip)
	})
	if len(a.Players.All()) != 2 {
		t.Fatal("ready media opened a window other than the one presented during preparation")
	}
}
