package welcome

import (
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

type stubPlayerRouteHost struct {
	mu       sync.Mutex
	snap     PlayerRouteSnapshot
	closed   bool
	toggled  int
	watchers []func()
}

func (h *stubPlayerRouteHost) EmbeddedView() func() {
	return func() {
		ui.Text("Embedded Player Stage").Label("Stub Embedded Player Stage")
	}
}

func (h *stubPlayerRouteHost) PlayerSnapshot() PlayerRouteSnapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.snap
}

func (h *stubPlayerRouteHost) TogglePlayPause() {
	h.mu.Lock()
	h.toggled++
	h.snap.Playing = !h.snap.Playing
	ws := append([]func(){}, h.watchers...)
	h.mu.Unlock()
	for _, fn := range ws {
		fn()
	}
}

func (h *stubPlayerRouteHost) ClosePlayerRoute() {
	h.mu.Lock()
	h.closed = true
	h.mu.Unlock()
}

func (h *stubPlayerRouteHost) WatchSnapshot(onChange func()) func() {
	h.mu.Lock()
	h.watchers = append(h.watchers, onChange)
	h.mu.Unlock()
	return func() {}
}

func TestWelcomeSingleWindowPlayerRouteAndMiniPlayer(t *testing.T) {
	w := New(WelcomeDeps{})
	tt := ui.NewTester(w.View(), 402, 874)
	defer tt.Close()

	host := &stubPlayerRouteHost{
		snap: PlayerRouteSnapshot{
			Title:    "Dune Part Two",
			Playing:  true,
			Position: 120,
			Duration: 3600,
		},
	}

	// 1. OpenPlayer mounts full-screen embedded Player Route inside WelcomeWindow.
	w.OpenPlayer(host)
	tt.Frame()
	if !w.IsPlayerFullScreen() {
		t.Fatal("expected IsPlayerFullScreen() == true after OpenPlayer")
	}
	if _, ok := tt.Find("Welcome Player Route"); !ok {
		t.Fatal("expected Welcome Player Route overlay to be mounted")
	}
	if _, ok := tt.Find("Stub Embedded Player Stage"); !ok {
		t.Fatal("expected embedded player view content to be mounted")
	}

	// 2. MinimizePlayer collapses to persistent MiniPlayer Bar while keeping playback active.
	w.MinimizePlayer()
	tt.Frame()
	if !w.IsPlayerMinimized() {
		t.Fatal("expected IsPlayerMinimized() == true after MinimizePlayer")
	}
	if _, ok := tt.Find("Welcome MiniPlayer Bar"); !ok {
		t.Fatal("expected Welcome MiniPlayer Bar to be rendered when minimized")
	}

	// 3. Clicking Play/Pause in MiniPlayer toggles playback without closing player.
	if _, ok := tt.Find("MiniPlayer Play Pause"); !ok {
		t.Fatal("expected MiniPlayer Play Pause button")
	}
	tt.Click("MiniPlayer Play Pause")
	tt.Frame()
	if host.toggled != 1 {
		t.Fatalf("expected TogglePlayPause count 1, got %d", host.toggled)
	}

	// 4. Clicking Restore restores full-screen Player Route.
	if _, ok := tt.Find("Restore Player"); !ok {
		t.Fatal("expected Restore Player area in MiniPlayer bar")
	}
	tt.Click("Restore Player")
	tt.Frame()
	if !w.IsPlayerFullScreen() {
		t.Fatal("expected IsPlayerFullScreen() == true after RestorePlayer")
	}

	// 5. NavigateBack dismisses full-screen Player Route and notifies ClosePlayerRoute.
	if !w.NavigateBack() {
		t.Fatal("expected NavigateBack() to consume full-screen Player Route")
	}
	tt.Frame()
	if w.HasActivePlayer() {
		t.Fatal("expected HasActivePlayer() == false after closing player route")
	}
	if !host.closed {
		t.Fatal("expected ClosePlayerRoute() to be invoked")
	}
}

func TestWelcomeInlineOpenURLModal(t *testing.T) {
	w := New(WelcomeDeps{})
	tt := ui.NewTester(w.View(), 466, 678) // iPhone Duo folded cover size
	defer tt.Close()

	var openedURL string
	w.OpenInlineURLDialog(func(rawURL string, _ bool) {
		openedURL = rawURL
	})
	tt.Frame()
	if _, ok := tt.Find("Inline Open URL Dialog"); !ok {
		t.Fatal("expected Inline Open URL Dialog to be visible")
	}
	w.openURLInput.Set("https://example.com/demo.m3u8")
	tt.Frame()
	if _, ok := tt.Find("Play URL"); !ok {
		t.Fatal("expected Play URL button")
	}
	tt.Click("Play URL")
	tt.Frame()
	if openedURL != "https://example.com/demo.m3u8" {
		t.Fatalf("openedURL = %q, want %q", openedURL, "https://example.com/demo.m3u8")
	}
}
