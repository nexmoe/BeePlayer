package settings

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

// TestNativeIOSDetailStaleWindowDetachedOnRootTap verifies that tapping a
// Level 1 Settings category row while a previously pushed native iOS detail
// window has not yet delivered EventPopped:
// 1. detaches the stale pushedDetailWin BEFORE updating selectedPage so the
//    dying detail window does not re-render the newly selected page, and
// 2. pushes a fresh native detail window instead of reusing the dying one.
func TestNativeIOSDetailStaleWindowDetachedOnRootTap(t *testing.T) {
	var fakeHost mygo.Window
	var staleDetail mygo.Window

	w := newResponsiveTestWindow(t)
	w.goos = "ios"
	w.deps.HostWindow = func() *mygo.Window { return &fakeHost }
	w.deps.Subtitles = subtitle.NewRegistry(subtitle.NewSubDLProvider("http://127.0.0.1", "http://127.0.0.1", nil))

	var secretReads atomic.Int32
	w.deps.SubtitleSourceConfiguration = func(id string) SubtitleSourceConfiguration {
		secretReads.Add(1)
		return SubtitleSourceConfiguration{RequiresKey: true}
	}

	var pushedPages []string
	w.nativePushHook = func(hostWin *mygo.Window, page *Page) bool {
		pushedPages = append(pushedPages, page.ID)
		return true
	}

	ttRoot := ui.NewTester(w.EmbeddedView(), 402, 874)
	defer ttRoot.Close()
	ttRoot.Frame()

	// Simulate Playback detail previously pushed on iOS, still alive while
	// UIKit pop animation / EventPopped is in flight.
	w.setSelectedPage(PagePlayback)
	w.mu.Lock()
	w.pushedDetailWin = &staleDetail
	w.mu.Unlock()

	ttStaleDetail := ui.NewTester(w.renderNativeIOSDetailView(func() *mygo.Window { return &staleDetail }), 402, 874)
	defer ttStaleDetail.Close()
	ttStaleDetail.Frame()

	if _, ok := ttStaleDetail.Find("Settings Native Detail Scroll"); !ok {
		t.Fatal("expected initial Playback detail scroll view to mount")
	}

	// User swiped back and tapped Subtitles on Level 1 before EventPopped arrived.
	if err := ttRoot.Click("Subtitles"); err != nil {
		t.Fatalf("click Subtitles on Level 1: %v", err)
	}
	ttRoot.Frame()
	ttStaleDetail.Frame()

	if len(pushedPages) != 1 || pushedPages[0] != PageSubtitles {
		t.Fatalf("pushedPages = %v, want [%s]", pushedPages, PageSubtitles)
	}
	if got := secretReads.Load(); got != 0 {
		t.Fatalf("stale popped detail window rendered Subtitles and read secrets %d times; want 0", got)
	}
	if _, stillRendered := ttStaleDetail.Find("Settings Native Detail Scroll"); stillRendered {
		t.Fatal("expected stale detail window to skip re-rendering once detached by root tap")
	}
}

// TestSubtitleProviderRowLoadsSecretsOffMainThread verifies that rendering the
// online subtitle sources list never blocks the UI render pass waiting on OS
// keychain reads (which on mygo re-entrantly pump the native event loop and can
// close the window mid-render), and safely ignores completions after unmount.
func TestSubtitleProviderRowLoadsSecretsOffMainThread(t *testing.T) {
	t.Run("updates UI asynchronously without blocking render", func(t *testing.T) {
		started := make(chan struct{}, 1)
		release := make(chan struct{})

		w := newResponsiveTestWindow(t)
		w.goos = "ios"
		w.forceAsyncSecrets = true
		w.deps.Subtitles = subtitle.NewRegistry(subtitle.NewSubDLProvider("http://127.0.0.1", "http://127.0.0.1", nil))
		w.deps.SubtitleSourceConfiguration = func(id string) SubtitleSourceConfiguration {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			return SubtitleSourceConfiguration{RequiresKey: true, KeySaved: false}
		}
		w.setSelectedPage(PageSubtitles)

		tt := ui.NewTester(w.renderNativeIOSDetailView(nil), 402, 874)
		defer tt.Close()

		// Frame() MUST return immediately even though SubtitleSourceConfiguration is blocked.
		frameDone := make(chan struct{})
		go func() {
			tt.Frame()
			close(frameDone)
		}()
		select {
		case <-frameDone:
		case <-time.After(2 * time.Second):
			close(release)
			t.Fatal("Frame() blocked synchronously on SubtitleSourceConfiguration")
		}

		select {
		case <-started:
		case <-time.After(2 * time.Second):
			close(release)
			t.Fatal("expected background SubtitleSourceConfiguration load to start")
		}

		close(release)

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if tt.HasText(i18n.T("settings.subtitles.sourceNeedsSetup")) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("expected async SubtitleSourceConfiguration result to update UI to sourceNeedsSetup")
	})

	t.Run("unmounting while secret read is in flight does not panic", func(t *testing.T) {
		started := make(chan struct{}, 1)
		release := make(chan struct{})

		w := newResponsiveTestWindow(t)
		w.goos = "ios"
		w.forceAsyncSecrets = true
		w.deps.Subtitles = subtitle.NewRegistry(subtitle.NewSubDLProvider("http://127.0.0.1", "http://127.0.0.1", nil))
		w.deps.SubtitleSourceConfiguration = func(id string) SubtitleSourceConfiguration {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			return SubtitleSourceConfiguration{RequiresKey: true, KeySaved: true}
		}
		w.setSelectedPage(PageSubtitles)

		tt := ui.NewTester(w.renderNativeIOSDetailView(nil), 402, 874)
		tt.Frame()

		select {
		case <-started:
		case <-time.After(2 * time.Second):
			close(release)
			t.Fatal("expected background SubtitleSourceConfiguration load to start")
		}

		// Close the detail window before the keychain read completes (the exact iOS pop race).
		tt.Close()
		close(release)
		time.Sleep(30 * time.Millisecond)
	})
}
