package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

func TestAgentControlsTheOriginatingPlayer(t *testing.T) {
	a := v2App(t, t.TempDir())
	first, second := a.Players.NewPlayerCore(), a.Players.NewPlayerCore()
	for _, core := range []*player.Core{first, second} {
		core.Info.Update(func(s *player.Snapshot) {
			s.CurrentURL, s.Title, s.State = "/movies/shared.mp4", "Shared video", model.StatePlaying
			s.Duration = 180
		})
	}
	firstSession, secondSession := a.session(first), a.session(second)
	svc, err := a.EnsureAgent()
	checkPluginE2E(t, err)
	var steps atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Input json.RawMessage
			Tools []struct{ Name string }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(string(body.Input), "Generate a concise title") {
			writeAgentResponse(w, 0, "", "", "Playback control")
			return
		}
		step := int(steps.Add(1)) - 1
		switch step {
		case 0:
			writeAgentResponse(w, step, "get_player_state", "{}", "")
		case 1:
			input := string(body.Input)
			if !strings.Contains(input, first.Label()) || strings.Contains(input, second.Label()) {
				t.Errorf("get_player_state targeted the wrong player: want %s, got %s", first.Label(), input)
			}
			writeAgentResponse(w, step, "ToolSearch", `{"query":"control_player_window"}`, "")
		case 2:
			writeAgentResponse(w, step, "control_player_window", `{"action":"panel","kind":"playlist"}`, "")
		case 3:
			// The same video was restarted before the model requested another change.
			first.Info.Update(func(s *player.Snapshot) { s.PlaybackGeneration++ })
			writeAgentResponse(w, step, "control_player_window", `{"action":"panel","kind":"transcript"}`, "")
		default:
			writeAgentResponse(w, step, "", "", "Playlist opened.")
		}
	}))
	t.Cleanup(server.Close)
	checkPluginE2E(t, svc.SaveProvider(t.Context(), harness.ProviderConfig{
		ID: "local", Kind: harness.ProviderBYOK, PresetID: "openai", ModelID: "gpt-4.1", BaseURL: server.URL, Enabled: true,
	}, "test-token"))
	firstSession.Sidebar.SetAgentService(svc)
	tt := ui.NewTester(firstSession.Main.View, 1080, 720)
	t.Cleanup(tt.Close)
	// Binding the second window last must not redirect tools sent by the first.
	secondSession.Sidebar.SetAgentService(svc)
	a.Players.SetActive(second)

	runs := make(chan harness.Run, 1)
	t.Cleanup(svc.Subscribe(func(e harness.Event) {
		if e.Patch != nil && e.Patch.Run != nil && e.Patch.Run.Status != harness.RunRunning {
			select {
			case runs <- *e.Patch.Run:
			default:
			}
		}
	}))
	checkPluginE2E(t, tt.Click(i18n.T("settings.ai.title")))
	tt.Advance(700 * time.Millisecond)
	checkPluginE2E(t, tt.Focus(i18n.T("sidebar.agent.composerLabel")))
	tt.Type("Show the playback playlist.")
	tt.KeyPress(0, ui.KeyEnter)

	deadline := time.After(5 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			tt.Frame()
		case run := <-runs:
			if run.Status != harness.RunCompleted || len(run.Tools) != 4 ||
				run.Tools[0].Status != harness.ToolCompleted || run.Tools[1].Name != "ToolSearch" ||
				run.Tools[1].Status != harness.ToolCompleted || run.Tools[2].Status != harness.ToolCompleted ||
				run.Tools[3].Status != harness.ToolError {
				t.Fatalf("expected successful discovery and window control, followed by a rejected stale command, got %+v", run)
			}
			if !firstSession.Sidebar.IsShowing(beeui.SidebarPlaylist) || secondSession.Sidebar.IsAnyShowing() {
				t.Fatal("the command did not open the playlist in the originating window only")
			}
			client := startDesktopMCP(t, a)
			args, err := json.Marshal(map[string]string{"player": first.Label(), "action": "panel", "kind": "transcript"})
			checkPluginE2E(t, err)
			result := make(chan error, 1)
			go func() {
				_, err := client.DevCall(t.Context(), ipc.DevRequest{Method: "control_player_window", Params: args, MCP: true})
				result <- err
			}()
			for {
				select {
				case <-tick.C:
					tt.Frame()
				case err := <-result:
					checkPluginE2E(t, err)
					tt.Frame()
					if !firstSession.Sidebar.IsShowing(beeui.SidebarTranscript) || secondSession.Sidebar.IsAnyShowing() {
						t.Fatal("desktop MCP did not open the transcript in the named player only")
					}
					return
				case <-deadline:
					t.Fatal("desktop MCP window command did not finish")
				}
			}
		case <-deadline:
			t.Fatalf("playback tools did not finish: %v", tt.Texts())
		}
	}
}
