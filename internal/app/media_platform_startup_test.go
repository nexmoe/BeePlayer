package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type stubVFSProvider struct{ id string }

func (p stubVFSProvider) ID() string          { return p.id }
func (stubVFSProvider) Kind() vfs.SourceKind  { return vfs.SourcePlugin }
func (stubVFSProvider) Close() error          { return nil }
func (stubVFSProvider) Stat(context.Context, string) (vfs.Entry, error) {
	return vfs.Entry{}, fs.ErrNotExist
}
func (stubVFSProvider) List(context.Context, string) ([]vfs.Entry, error) { return nil, nil }
func (stubVFSProvider) OpenRange(context.Context, string, int64, int64) (vfs.ReadSeekCloser, int64, error) {
	return nil, 0, fs.ErrNotExist
}

func TestMediaPlatformInitDoesNotBlockPluginRegistration(t *testing.T) {
	t.Run("sourceHost.Register does not wait on media platform initialization lock", func(t *testing.T) {
		a := newV2App(t, t.TempDir())

		// Hold initMu to simulate a slow openMediaPlatform() running concurrently
		// with startup plugin activation.
		a.media.initMu.Lock()
		defer a.media.initMu.Unlock()

		done := make(chan error, 1)
		go func() {
			done <- (sourceHost{app: a}).Register(stubVFSProvider{id: "test.concurrent.source"})
		}()

		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("sourceHost.Register failed: %v", err)
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatal("sourceHost.Register blocked on media platform initialization")
		}

		if _, ok := a.media.sources.Get("test.concurrent.source"); !ok {
			t.Fatal("registered provider missing from VFS registry")
		}
	})

	t.Run("ensureMediaPlatform does not touch configured download directory at startup", func(t *testing.T) {
		dir := t.TempDir()
		a := newV2App(t, dir)
		downloadDir := filepath.Join(dir, "never-created-at-startup")
		checkPluginE2E(t, a.Config.Set(config.KeyDownloadDir, downloadDir))

		checkPluginE2E(t, a.ensureMediaPlatform())
		if _, err := os.Stat(downloadDir); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("ensureMediaPlatform touched download dir at startup: %v", err)
		}
	})

	t.Run("concurrent plugin registration, media init, and shutdown stay race-free", func(t *testing.T) {
		a := newV2App(t, t.TempDir())
		initDone := make(chan error, 1)
		regDone := make(chan error, 1)
		go func() { initDone <- a.ensureMediaPlatform() }()
		go func() { regDone <- (sourceHost{app: a}).Register(stubVFSProvider{id: "test.race.source"}) }()

		if err := <-regDone; err != nil {
			t.Fatalf("concurrent register: %v", err)
		}
		if err := <-initDone; err != nil {
			t.Fatalf("concurrent ensureMediaPlatform: %v", err)
		}
		if err := a.closeMediaPlatform(); err != nil {
			t.Fatalf("closeMediaPlatform: %v", err)
		}
		if err := (sourceHost{app: a}).Register(stubVFSProvider{id: "test.after.close"}); !errors.Is(err, fs.ErrClosed) {
			t.Fatalf("register after close = %v, want fs.ErrClosed", err)
		}
	})
}
