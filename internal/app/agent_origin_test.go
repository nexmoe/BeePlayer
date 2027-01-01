package app

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestAgentHistoryPlaybackLocation(t *testing.T) {
	a := v2App(t, t.TempDir())
	local := filepath.Join(t.TempDir(), "The River.mkv")
	checkPluginE2E(t, os.WriteFile(local, nil, 0600))
	catalog := catalogPlayURL("catalog:film", "source-a", "episodes/one.mkv", "")
	remote := "rtsp://source.invalid/film.mkv"
	checkPluginE2E(t, a.History.Add(model.HistoryEntry{URL: catalog}))
	checkPluginE2E(t, a.History.Add(model.HistoryEntry{URL: remote}))
	u, err := url.Parse(catalog)
	checkPluginE2E(t, err)
	for key, want := range map[string]string{
		local: local, historyProgressKey(u, catalog): catalog, agent.MediaKeyForURL(remote): remote,
		filepath.Join(t.TempDir(), "The River.mkv"): "",
	} {
		if got := a.agentHistoryPlaybackLocation(key); got != want {
			t.Errorf("location for %q = %q, want %q", key, got, want)
		}
	}
}
