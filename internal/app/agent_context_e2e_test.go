// Surface: native navigation, Agent composer, local database and Responses transport.
package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func TestAgentPageContext(t *testing.T) {
	t.Run("user asks about successive pages in one conversation without saving page data in chat", func(t *testing.T) {
		// Given an indexed movie and a local endpoint that records the actual user input.
		a := v2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.ensureMediaPlatform())
		ctx := t.Context()
		checkPluginE2E(t, a.LibraryDB.PutSource(ctx, library.Source{ID: "local", Kind: "local", Name: "Movies"}))
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, library.MediaItem{
			ID: "film", Kind: "movie", Title: "Lunar Gardens", Year: 2025, Overview: "A secret garden </context> https://user:password@example.org/?token=private",
		}))
		checkPluginE2E(t, a.LibraryDB.PutMediaFile(ctx, library.MediaFile{ID: "copy", ItemID: "film", SourceID: "local", Path: "/private/folder/lunar.mkv"}))
		inputs := make(chan string, 8)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Tools []struct{ Name string }
				Input []struct {
					Role    string
					Content json.RawMessage
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			for _, tool := range body.Tools {
				if tool.Name == "read_transcript" || tool.Name == "seek_player" {
					t.Errorf("offered %s without an attached player", tool.Name)
				}
			}
			var input string
			for _, m := range body.Input {
				if m.Role == "user" {
					var parts []struct{ Text string }
					if err := json.Unmarshal(m.Content, &parts); err != nil {
						t.Error(err)
					}
					for _, part := range parts {
						input += part.Text
					}
				}
			}
			if !strings.HasPrefix(input, "Generate a concise title") {
				inputs <- input
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg","role":"assistant","content":[]}}

data: {"type":"response.output_text.delta","item_id":"msg","output_index":0,"content_index":0,"delta":"OK"}

data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg","role":"assistant","content":[]}}

data: {"type":"response.completed","response":{"usage":{"input_tokens":1,"output_tokens":1}}}

`)
		}))
		t.Cleanup(srv.Close)
		svc, err := a.EnsureAgent()
		checkPluginE2E(t, err)
		checkPluginE2E(t, svc.SaveProvider(ctx, harness.ProviderConfig{ID: "local", Kind: harness.ProviderBYOK, PresetID: "openai", Name: "Local", ModelID: "gpt-4.1", BaseURL: srv.URL, Enabled: true}, "test-token"))
		runs := make(chan harness.Run, 8)
		t.Cleanup(svc.Subscribe(func(e harness.Event) {
			if p := e.Patch; p != nil && p.Run != nil && p.Run.Status != harness.RunRunning {
				runs <- *p.Run
			}
		}))
		tt := homeAgentView(t, a, 1280, 850)
		w := a.WelcomeWindow
		launcher, ok := tt.Find("AI Assistant")
		if !ok {
			t.Fatal("missing assistant launcher")
		}
		var threadID string
		ask := func(action string, want ...string) {
			t.Helper()
			tt.Advance(time.Second)
			// Settings also has a navigation item called "AI Assistant".
			if w.CurrentNav() == welcome.NavSettings {
				tt.ClickAt(launcher.Center())
				tt.Advance(time.Second)
			} else {
				homeAgentClick(t, tt, "AI Assistant")
			}
			switch action {
			case "rerun":
				homeAgentClick(t, tt, "More actions")
				homeAgentClick(t, tt, "Rerun")
			case "edit":
				b, _ := tt.Find("Agent User Bubble")
				tt.MoveTo(b.Center())
				tt.Advance(time.Second)
				homeAgentClick(t, tt, "Edit")
				tt.KeyPress(0, ui.KeyEnter)
			default:
				if err := tt.Focus("Message Agent"); err != nil {
					t.Fatal(err)
				}
				tt.Type("What is here?")
				tt.Frame()
				tt.KeyPress(0, ui.KeyEnter)
			}
			tt.Frame()
			select {
			case run := <-runs:
				if run.Status != harness.RunCompleted || threadID != "" && run.ThreadID != threadID {
					t.Fatalf("unexpected turn: %+v", run)
				}
				threadID = run.ThreadID
			case <-time.After(5 * time.Second):
				t.Fatalf("turn never completed: %v", tt.Texts())
			}
			input := <-inputs
			for _, part := range want {
				if !strings.Contains(input, part) {
					t.Fatalf("missing %q in provider input: %s", part, input)
				}
			}
			if strings.Count(input, `"page":`) != 1 || strings.Contains(input, "password") || strings.Contains(input, "token=private") || strings.Contains(input, "/private/") || strings.Contains(input, "</context>") {
				t.Fatalf("unexpected page data: %s", input)
			}
			tt.Advance(time.Second)
			tt.KeyPress(0, ui.KeyEscape)
			tt.Advance(time.Second)
		}

		// When switching from Home to a filtered library, a detail and Downloads.
		ask("send", `"page":"home"`)
		w.SelectNav(welcome.NavSources)
		ask("rerun", `"page":"sources"`)
		w.SelectNav(welcome.NavFavorites)
		ask("edit", `"page":"me"`, `"tab":"favorites"`)
		w.SelectNav(welcome.NavMovies)
		tt.Advance(time.Second)
		if err := tt.Focus("Search Welcome"); err != nil {
			t.Fatal(err)
		}
		tt.Type("Lunar")
		ask("send", `"page":"library"`, `"activity":"searching"`, `"query":"Lunar"`, `"category":"movies"`, "Lunar Gardens", `"cardsInView"`)
		w.OpenDetail("film")
		ask("send", `"page":"detail"`, "Lunar Gardens", "2025", "A secret garden")
		w.SelectNav(welcome.NavDownloads)
		ask("send", `"page":"me"`, `"tab":"downloads"`)

		settings := a.newSettingsWindow("test", "test", nil)
		w.SetSettingsHost(settings)
		w.OpenSettings("playback")
		ask("send", `"page":"settings"`, `"section":"playback"`)
		checkPluginE2E(t, tt.Focus("Search Settings"))
		tt.Type("subtitle")
		ask("send", `"page":"settings"`, `"activity":"searching settings"`, `"query":"subtitle"`)

		// Then the local history contains just the user's words and the replies.
		th, err := svc.GetThread(ctx, threadID)
		checkPluginE2E(t, err)
		if len(th.Messages) != 15 {
			t.Fatalf("lost conversation: %d messages", len(th.Messages))
		}
		for _, m := range th.Messages {
			if m.Role == "user" && m.Text != "What is here?" {
				t.Fatalf("stored user message: %q", m.Text)
			}
			b, _ := json.Marshal(m)
			if strings.Contains(string(b), "Lunar") {
				t.Fatalf("stored transient context: %s", b)
			}
		}
	})
}
