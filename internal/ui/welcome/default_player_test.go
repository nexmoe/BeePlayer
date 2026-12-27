package welcome

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

type stubDefaultPlayer struct {
	mu        sync.Mutex
	isDefault bool
	setErr    error
	setCalls  int
}

func (s *stubDefaultPlayer) IsDefaultVideoPlayer() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.isDefault
}

func (s *stubDefaultPlayer) SetAsDefaultVideoPlayer() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setCalls++
	if s.setErr != nil {
		return s.setErr
	}
	s.isDefault = true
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
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; texts=%v", desc, tt.Texts())
}

func TestHomeDefaultPlayerBannerLifecycle(t *testing.T) {
	prevLocale := i18n.Locale()
	i18n.ApplyLocale(i18n.LangEnglish)
	t.Cleanup(func() { i18n.ApplyLocale(prevLocale) })

	cfg, err := config.OpenStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatalf("config.OpenStore: %v", err)
	}

	provider := &stubDefaultPlayer{isDefault: false}
	w := New(WelcomeDeps{
		Config:        cfg,
		DefaultPlayer: provider,
	})

	tt := ui.NewTester(w.View(), 1180, 780)
	t.Cleanup(tt.Close)

	// 1. Fresh empty Home shows one focused onboarding prompt and the subtle default player bar.
	waitForCondition(t, tt, "Home Default Player Banner visible", func() bool {
		_, ok := tt.Find("Home Default Player Banner")
		return ok
	})
	if _, ok := tt.Find("Empty Home Onboarding"); !ok {
		t.Fatal("expected Empty Home Onboarding when Home has no sources or history")
	}
	if !tt.HasText("Open a video or add a source") {
		t.Fatalf("expected focused onboarding title, texts=%v", tt.Texts())
	}
	if !tt.HasText("Set BeePlayer as your default video player") {
		t.Fatalf("expected default player prompt on Home, texts=%v", tt.Texts())
	}

	// 2. When OS requires manual confirmation (Windows), bar shows info feedback and stays visible.
	provider.mu.Lock()
	provider.setErr = platform.ErrUserActionRequired
	provider.mu.Unlock()
	if err := tt.Click("Set as Default"); err != nil {
		t.Fatalf("click Set as Default (action required): %v", err)
	}
	waitForCondition(t, tt, "action required feedback", func() bool {
		return tt.HasText("System Default Apps settings opened — choose BeePlayer to finish.")
	})
	if _, ok := tt.Find("Home Default Player Banner"); !ok {
		t.Fatal("expected banner to remain visible after ErrUserActionRequired")
	}

	// 3. Succeeding shows confirmation and persists configured flag so it never prompts again.
	provider.mu.Lock()
	provider.setErr = nil
	provider.mu.Unlock()
	if err := tt.Click("Set as Default"); err != nil {
		t.Fatalf("click Set as Default (success): %v", err)
	}
	waitForCondition(t, tt, "success confirmation", func() bool {
		return tt.HasText("BeePlayer is now your default video player")
	})
	if !cfg.Bool(config.KeyDismissDefaultPlayerPrompt) {
		t.Fatal("expected KeyDismissDefaultPlayerPrompt persisted after successful setup")
	}
	provider.mu.Lock()
	calls := provider.setCalls
	provider.mu.Unlock()
	if calls != 2 {
		t.Fatalf("SetAsDefaultVideoPlayer calls = %d, want 2", calls)
	}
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
		provider := &stubDefaultPlayer{isDefault: true}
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
		provider := &stubDefaultPlayer{isDefault: false}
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
