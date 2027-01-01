package welcome

import (
	"errors"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

type stubDefaultPlayer struct {
	mu          sync.Mutex
	active      []string
	setErr      error
	settingsErr error
}

func (s *stubDefaultPlayer) DefaultVideoFormats() ([]string, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active, len(QuickVideoFormats)
}

func (s *stubDefaultPlayer) OpenDefaultAppsSettings() error { return s.settingsErr }

func (s *stubDefaultPlayer) SetAsDefaultVideoPlayer(ext string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.setErr != nil {
		return s.setErr
	}
	if ext == "" {
		s.active = QuickVideoFormats
	} else {
		s.active = append(s.active, ext)
	}
	return nil
}

func waitForCondition(t *testing.T, tt *ui.Tester, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("timed out waiting for %s; texts=%v", desc, tt.Texts())
}

func TestHomeDefaultPlayerBannerLifecycle(t *testing.T) {
	prevLocale := i18n.Locale()
	i18n.ApplyLocale(i18n.LangEnglish)
	t.Cleanup(func() { i18n.ApplyLocale(prevLocale) })

	home := func(t *testing.T, os string, player *stubDefaultPlayer) (*WelcomeWindow, *ui.Tester) {
		t.Helper()
		cfg, err := config.OpenStore(filepath.Join(t.TempDir(), "config.json"))
		if err != nil {
			t.Fatal(err)
		}
		w := New(WelcomeDeps{Config: cfg, DefaultPlayer: player})
		w.goos = os
		tt := ui.NewTester(w.View(), 1180, 780)
		t.Cleanup(tt.Close)
		waitForCondition(t, tt, "Home Default Player Banner visible", func() bool {
			_, ok := tt.Find("Home Default Player Banner")
			return ok
		})
		if !tt.HasText("Open a video or add a source") {
			t.Fatalf("missing onboarding title, texts=%v", tt.Texts())
		}
		return w, tt
	}

	t.Run("user chooses a single video format on macOS", func(t *testing.T) {
		// Given the three common formats still open in another app.
		w, tt := home(t, "darwin", &stubDefaultPlayer{})
		for _, format := range []string{"MP4", "MKV", "MOV"} {
			if _, ok := tt.Find(format); !ok {
				t.Fatalf("missing %s choice, texts=%v", format, tt.Texts())
			}
		}
		// When the user chooses MKV.
		if err := tt.Click("MKV"); err != nil {
			t.Fatal(err)
		}
		// Then only MKV is reported as changed and the prompt will not return on restart.
		waitForCondition(t, tt, "MKV confirmation", func() bool {
			return tt.HasText("MKV files now open in BeePlayer")
		})
		if !w.deps.Config.Bool(config.KeyDismissDefaultPlayerPrompt) {
			t.Fatal("Home would prompt again after confirmation")
		}
	})

	t.Run("user cancels on macOS and can retry without losing the other formats", func(t *testing.T) {
		// Given a user who wants to keep their current app for MP4.
		player := &stubDefaultPlayer{setErr: platform.ErrAssociationCancelled}
		w, tt := home(t, "darwin", player)
		// When they cancel the system confirmation on a small screen.
		tt.Resize(360, 640)
		tt.Frame()
		if err := tt.Click("MP4"); err != nil {
			t.Fatal(err)
		}
		// Then every choice remains reachable and Home still offers setup.
		waitForCondition(t, tt, "cancelled change", func() bool {
			return tt.HasText("Default player unchanged.")
		})
		if w.deps.Config.Bool(config.KeyDismissDefaultPlayerPrompt) {
			t.Fatal("cancelling was remembered as success")
		}
		for _, label := range []string{"MP4", "MKV", "MOV", "More formats…", "Dismiss Default Player Prompt"} {
			assertWithinViewportX(t, label, findUnclipped(t, tt, label), 360)
		}
		player.mu.Lock()
		player.setErr = nil
		player.mu.Unlock()
		if err := tt.Click("MOV"); err != nil {
			t.Fatal(err)
		}
		waitForCondition(t, tt, "retry confirmed", func() bool {
			return tt.HasText("MOV files now open in BeePlayer")
		})
		if err := tt.Click("MKV"); err != nil {
			t.Fatal(err)
		}
		waitForCondition(t, tt, "second change confirmed", func() bool {
			return tt.HasText("MKV files now open in BeePlayer")
		})
		if _, ok := tt.Find("MP4"); !ok {
			t.Fatal("unconfirmed MP4 is no longer available")
		}
	})

	t.Run("user can choose other formats directly from Home", func(t *testing.T) {
		// Given the embedded settings are available.
		w, _, _ := newEmbeddedSettingsFixture(t)
		w.deps.DefaultPlayer = &stubDefaultPlayer{}
		w.goos = "darwin"
		tt := ui.NewTester(w.View(), 1180, 780)
		t.Cleanup(tt.Close)
		waitForCondition(t, tt, "Home Default Player Banner visible", func() bool {
			_, ok := tt.Find("Home Default Player Banner")
			return ok
		})
		// When the user scrolls past the Hero to configure other formats.
		tt.Scroll(ui.Point{X: 590, Y: 680}, 0, 160)
		tt.Frame()
		if err := tt.Click("More formats…"); err != nil {
			t.Fatal(err)
		}
		// Then the file associations page opens without applying the preselected formats.
		tt.Frame()
		if !tt.HasText("Associated formats") || w.deps.Config.Bool(config.KeyDismissDefaultPlayerPrompt) {
			t.Fatalf("expected an unapplied association selection, texts=%v", tt.Texts())
		}
	})

	t.Run("user registers every video format without leaving BeePlayer on Windows", func(t *testing.T) {
		// Given the existing Windows defaults do not use BeePlayer.
		player := &stubDefaultPlayer{setErr: platform.ErrUserActionRequired}
		w, tt := home(t, "windows", player)
		tt.Resize(360, 640)
		tt.Frame()
		for _, label := range []string{"Register Video Formats", "Open Windows Settings", "Dismiss Default Player Prompt"} {
			assertWithinViewportX(t, label, findUnclipped(t, tt, label), 360)
		}
		// When the user registers every format in the application.
		if err := tt.Click("Register Video Formats"); err != nil {
			t.Fatal(err)
		}
		// Then the result distinguishes registered formats from defaults.
		waitForCondition(t, tt, "registered formats", func() bool {
			return tt.HasText("Registered 3 formats. BeePlayer is the default for 0 of them.")
		})
		if w.deps.Config.Bool(config.KeyDismissDefaultPlayerPrompt) {
			t.Fatal("registration alone was treated as success")
		}

		// When the user chooses only MP4 in Windows and returns.
		if err := tt.Click("Open Windows Settings"); err != nil {
			t.Fatal(err)
		}
		waitForCondition(t, tt, "Windows instructions", func() bool {
			return tt.HasText("Choose a video format in Windows, then select BeePlayer.")
		})
		tt.SetWindowActive(false)
		tt.Frame()
		player.mu.Lock()
		player.active = []string{"mp4"}
		player.mu.Unlock()
		tt.SetWindowActive(true)
		// Then Home reports partial completion and keeps the remaining choices available.
		waitForCondition(t, tt, "partial result", func() bool {
			return tt.HasText("Registered 3 formats. BeePlayer is the default for 1 of them.")
		})
		if w.deps.Config.Bool(config.KeyDismissDefaultPlayerPrompt) || tt.HasText("BeePlayer is now your default video player") {
			t.Fatal("one association should not mark all formats as configured")
		}
		tt.SetWindowActive(false)
		tt.Frame()
		player.mu.Lock()
		player.active = []string{"mp4", "mov", "mkv"}
		player.mu.Unlock()
		tt.SetWindowActive(true)
		waitForCondition(t, tt, "verified defaults", func() bool {
			return tt.HasText("BeePlayer is now your default video player")
		})
		if !w.deps.Config.Bool(config.KeyDismissDefaultPlayerPrompt) {
			t.Fatal("confirmed defaults were not remembered")
		}
	})

	t.Run("user can still reach Windows defaults in one click with partial associations", func(t *testing.T) {
		// Given one format already uses BeePlayer.
		player := &stubDefaultPlayer{active: []string{"mkv"}, setErr: platform.ErrUserActionRequired}
		_, tt := home(t, "windows", player)
		// When the user explicitly chooses the system shortcut.
		if err := tt.Click("Open Windows Settings"); err != nil {
			t.Fatal(err)
		}
		// Then Windows guidance appears without a separate registration step.
		waitForCondition(t, tt, "Windows instructions", func() bool {
			return tt.HasText("Choose a video format in Windows, then select BeePlayer.")
		})
	})

	t.Run("user can register video formats even when Windows Settings cannot open", func(t *testing.T) {
		// Given the Settings shortcut is unavailable and only MKV uses BeePlayer.
		player := &stubDefaultPlayer{
			active: []string{"mkv"}, setErr: platform.ErrUserActionRequired,
			settingsErr: errors.New("Windows Settings unavailable"),
		}
		w, tt := home(t, "windows", player)
		// When the user registers all formats, the failed shortcut must not interfere.
		if err := tt.Click("Register Video Formats"); err != nil {
			t.Fatal(err)
		}
		waitForCondition(t, tt, "partial registration", func() bool {
			return tt.HasText("Registered 3 formats. BeePlayer is the default for 1 of them.")
		})
		// Then the error only appears if they explicitly try to open Settings.
		if err := tt.Click("Open Windows Settings"); err != nil {
			t.Fatal(err)
		}
		waitForCondition(t, tt, "shortcut error", func() bool {
			return tt.HasText("Windows Settings unavailable")
		})
		if w.deps.Config.Bool(config.KeyDismissDefaultPlayerPrompt) {
			t.Fatal("failed Settings shortcut was reported as success")
		}
	})

	t.Run("user sets the default player on Linux in one click", func(t *testing.T) {
		// Given Linux can apply the default directly.
		_, tt := home(t, "linux", &stubDefaultPlayer{})
		// When the user chooses the existing default action.
		if err := tt.Click("Set as Default"); err != nil {
			t.Fatal(err)
		}
		// Then Home confirms the change.
		waitForCondition(t, tt, "success confirmation", func() bool {
			return tt.HasText("BeePlayer is now your default video player")
		})
	})
}

func TestHomeDefaultPlayerBannerHiddenWhenAlreadyDefaultOrDismissed(t *testing.T) {
	prevLocale := i18n.Locale()
	i18n.ApplyLocale(i18n.LangEnglish)
	t.Cleanup(func() { i18n.ApplyLocale(prevLocale) })

	t.Run("hidden when already default", func(t *testing.T) {
		cfg, err := config.OpenStore(filepath.Join(t.TempDir(), "config.json"))
		if err != nil {
			t.Fatalf("config.OpenStore: %v", err)
		}
		provider := &stubDefaultPlayer{active: QuickVideoFormats}
		w := New(WelcomeDeps{
			Config:        cfg,
			DefaultPlayer: provider,
		})
		tt := ui.NewTester(w.View(), 1180, 780)
		t.Cleanup(tt.Close)

		waitForCondition(t, tt, "default player check completed", func() bool {
			return w.defaultPlayerChecked.Peek()
		})
		tt.Frame()
		if _, ok := tt.Find("Home Default Player Banner"); ok {
			t.Fatal("did not expect Home Default Player Banner when already default")
		}
		if _, ok := tt.Find("Empty Home Onboarding"); !ok {
			t.Fatal("expected Empty Home Onboarding even when already default player")
		}
	})

	t.Run("dismiss persists across restarts", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "config.json")
		cfg, err := config.OpenStore(cfgPath)
		if err != nil {
			t.Fatalf("config.OpenStore: %v", err)
		}
		provider := &stubDefaultPlayer{}
		w := New(WelcomeDeps{
			Config:        cfg,
			DefaultPlayer: provider,
		})
		tt := ui.NewTester(w.View(), 1180, 780)
		t.Cleanup(tt.Close)

		waitForCondition(t, tt, "Home Default Player Banner visible", func() bool {
			_, ok := tt.Find("Home Default Player Banner")
			return ok
		})
		if err := tt.Click("Dismiss Default Player Prompt"); err != nil {
			t.Fatalf("click dismiss: %v", err)
		}
		tt.Frame()
		if _, ok := tt.Find("Home Default Player Banner"); ok {
			t.Fatal("expected Home Default Player Banner hidden after dismiss")
		}
		if !cfg.Bool(config.KeyDismissDefaultPlayerPrompt) {
			t.Fatal("expected KeyDismissDefaultPlayerPrompt persisted as true")
		}

		// Reopen config store and WelcomeWindow — banner must stay hidden.
		cfg2, err := config.OpenStore(cfgPath)
		if err != nil {
			t.Fatalf("reopen config: %v", err)
		}
		w2 := New(WelcomeDeps{
			Config:        cfg2,
			DefaultPlayer: provider,
		})
		tt2 := ui.NewTester(w2.View(), 1180, 780)
		t.Cleanup(tt2.Close)
		tt2.Frame()
		if _, ok := tt2.Find("Home Default Player Banner"); ok {
			t.Fatal("expected dismissed banner to stay hidden after restart")
		}
	})
}
