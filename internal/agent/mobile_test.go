package agent

import (
	"errors"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
)

func TestMobileAgents(t *testing.T) {
	for _, target := range []string{"ios", "android"} {
		t.Run("user configures AI on "+target, func(t *testing.T) {
			// Given a mobile sandbox, when discovering or pinning CLI adapters,
			// then neither discovery nor an explicit command can start a CLI.
			h := acpcli.Host{GOOS: target, Home: t.TempDir()}
			if len(h.DiscoverCLIs(t.Context())) != 0 {
				t.Error("local adapters available")
			}
			if _, err := h.WithAdapter("cli-codex", "/missing"); !errors.Is(err, errors.ErrUnsupported) {
				t.Errorf("pin: %v", err)
			}
			if _, err := h.ResolveLaunch(t.Context(), "cli-codex"); !errors.Is(err, errors.ErrUnsupported) {
				t.Errorf("launch: %v", err)
			}
			if _, err := h.ProbeModels(t.Context(), "cli-codex"); !errors.Is(err, errors.ErrUnsupported) {
				t.Errorf("probe: %v", err)
			}
			if len(BuiltinPresets()) == 0 {
				t.Fatal("cloud providers unavailable")
			}
		})
	}
}
