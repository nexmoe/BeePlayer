// Package sidebartest supplies the shared headless player and Agent service fixtures.
package sidebartest

import (
	"context"
	"os"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
)

func emptyAgentTestHost(t *testing.T) acpcli.Host {
	t.Helper()
	return acpcli.Host{
		GOOS:     "linux",
		Home:     t.TempDir(),
		Getenv:   func(string) string { return "" },
		Environ:  func() []string { return nil },
		LookPath: func(string, string) (string, error) { return "", os.ErrNotExist },
		ExecProbe: func(context.Context, string, []string, []string) ([]byte, error) {
			return nil, os.ErrNotExist
		},
	}
}

func NewService(t *testing.T, withProvider bool) *agent.Service {
	t.Helper()
	svc, err := agent.NewService(agent.Config{
		DataDir: t.TempDir(),
		Secrets: &harness.MemorySecrets{},
		Host:    emptyAgentTestHost(t),
		Locale:  func() string { return "en" },
	})
	if err != nil {
		t.Fatalf("agent.NewService: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	if withProvider {
		err = svc.SaveProvider(context.Background(), harness.ProviderConfig{
			ID:       "test-openai",
			Kind:     harness.ProviderBYOK,
			PresetID: "openai",
			Name:     "OpenAI",
			ModelID:  "gpt-4.1",
			Enabled:  true,
		}, "sk-test-token")
		if err != nil {
			t.Fatalf("SaveProvider: %v", err)
		}
	}
	return svc
}

func NewPlayer(mediaURL string) *player.Core {
	core := player.NewCore(1, player.CoreDeps{})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.CurrentURL = mediaURL
		sn.Title = "Demo HDR Talk.mkv"
		sn.Duration = 180
		sn.Position = 15
		sn.SubTracks = []model.Track{{ID: 1, Type: model.TrackSub, Title: i18n.T("player.trackLang.en"), Lang: "en", Codec: "subrip", Selected: true}}
		sn.SID = 1
	})
	return core
}

func View(renderTrailing func()) func() {
	return func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Label("Video Stage").Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
			renderTrailing()
		})
	}
}

func OpenConfig(t *testing.T) *config.Store {
	t.Helper()
	store, err := config.OpenStore("")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	return store
}
