package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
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
