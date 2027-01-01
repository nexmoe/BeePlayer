package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func TestApplicationStorageLifecycle(t *testing.T) {
	// Given an isolated data directory, When the application saves a preference
	// and shuts down, Then a subsequent application can read that preference.
	dir := t.TempDir()
	a, err := NewApplication(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Config.Set(config.KeyAlwaysOpenInNewWindow, true); err != nil {
		t.Fatal(err)
	}
	if err := a.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if err := a.Shutdown(); err != nil {
		t.Fatal(err)
	}
	b, err := NewApplication(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Shutdown()
	if !b.Config.Bool(config.KeyAlwaysOpenInNewWindow) {
		t.Fatal("saved preference was lost")
	}
}

func TestApplicationRejectsInvalidDirectory(t *testing.T) {
	// Given a path beneath a regular file, When the application starts,
	// Then it reports the storage error instead of silently losing preferences.
	path := filepath.Join(t.TempDir(), "preferences")
	if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewApplication(filepath.Join(path, "child")); err == nil {
		t.Fatal("invalid directory accepted")
	}
}

func TestAgentLifecycle(t *testing.T) {
	t.Run("user can open a player without starting the agent and later resume conversations", func(t *testing.T) {
		// Given a fresh player data directory
		dir := t.TempDir()
		a, err := NewApplication(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer a.Shutdown()
		db := filepath.Join(dir, "agent", "agent.sqlite")
		if _, err = os.Stat(db); !os.IsNotExist(err) {
			t.Fatalf("unexpected database at startup: %v", err)
		}
		// When opening the agent for the first time
		if a.Agent() != nil {
			t.Fatal("eager agent startup")
		}
		if err = os.WriteFile(filepath.Dir(db), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = a.EnsureAgent(); err == nil {
			t.Fatal("invalid directory accepted")
		}
		if err = os.Remove(filepath.Dir(db)); err != nil {
			t.Fatal(err)
		}
		svc, err := a.EnsureAgent()
		if err != nil {
			t.Fatal(err)
		}
		if again, err := a.EnsureAgent(); err != nil || again != svc || a.Agent() != svc {
			t.Fatal("agent was not reused", err)
		}
		if _, err = os.Stat(db); err != nil {
			t.Fatal(err)
		}
		th, err := svc.CreateThread(t.Context(), "video", "first")
		if err != nil {
			t.Fatal(err)
		}
		// Then shutdown closes the database, and a new application can resume the thread.
		if err = a.Shutdown(); err != nil {
			t.Fatal(err)
		}
		if _, err = svc.GetThread(t.Context(), th.ID); err == nil {
			t.Fatal("agent still open")
		}
		if _, err = a.EnsureAgent(); err == nil {
			t.Fatal("agent reopened after shutdown")
		}
		b, err := NewApplication(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer b.Shutdown()
		svc, err = b.EnsureAgent()
		if err != nil {
			t.Fatal(err)
		}
		if got, err := svc.GetThread(t.Context(), th.ID); err != nil || got.Title != "first" {
			t.Fatal(got, err)
		}
	})

	t.Run("settings AI page and player sidebar wire the agent lazily", func(t *testing.T) {
		dir := t.TempDir()
		a, err := NewApplication(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer a.Shutdown()
		a.Secrets = config.NewMemorySecretsStore()
		a.SettingsWindow = settings.New(settings.SettingsDeps{
			Config:         a.Config,
			Secrets:        a.Secrets,
			OnPageSelected: a.prepareSettingsPage,
		})
		core := a.Players.NewPlayerCore()
		sess := a.session(core)
		if sess == nil || sess.Sidebar == nil {
			t.Fatal("expected player session and sidebar")
		}
		// Creating a player session and opening General settings must not initialize the agent.
		a.SettingsWindow.SelectPage(settings.PageGeneral)
		if a.Agent() != nil {
			t.Fatal("agent should remain uninitialized until AI UI is opened")
		}
		// Selecting PageAI lazily initializes and injects the shared AgentService.
		a.SettingsWindow.SelectPage(settings.PageAI)
		if a.Agent() == nil {
			t.Fatal("expected PageAI selection to lazily initialize Agent")
		}
	})
}

func TestShowSettingsRoutesInlineIntoWelcomeWindow(t *testing.T) {
	dir := t.TempDir()
	a, err := NewApplication(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Shutdown()
	a.Secrets = config.NewMemorySecretsStore()
	a.WelcomeWindow = a.newWelcomeWindow("test")
	a.WelcomeWindow.SetWorkspaceMode(review.ModeStudio)

	a.showSettings(settings.PageVideo)

	if a.SettingsWindow == nil {
		t.Fatal("expected showSettings to initialize SettingsWindow")
	}
	if got := a.SettingsWindow.SelectedPage(); got != settings.PageVideo {
		t.Fatalf("SelectedPage() = %q, want %q", got, settings.PageVideo)
	}
	if got := a.WelcomeWindow.WorkspaceMode(); got != review.ModeCinema {
		t.Fatalf("WorkspaceMode() = %v, want ModeCinema", got)
	}
	if a.SettingsWindow.Window() != a.WelcomeWindow.Window() {
		t.Fatal("expected SettingsWindow.Window() to share WelcomeWindow host, never a standalone window")
	}

	// Open() on SettingsWindow must not create a standalone window either.
	a.SettingsWindow.Open(settings.PageAudio)
	if got := a.SettingsWindow.SelectedPage(); got != settings.PageAudio {
		t.Fatalf("SelectedPage() after Open = %q, want %q", got, settings.PageAudio)
	}
	if a.SettingsWindow.Window() != a.WelcomeWindow.Window() {
		t.Fatal("SettingsWindow.Open() must not spawn a standalone window")
	}
	_ = welcome.NavSettings
}
