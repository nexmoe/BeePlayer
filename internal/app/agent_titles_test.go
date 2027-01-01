// Surface: Chinese Home launcher, chat history, rename dialog and model tools.
package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
)

func TestAgentSessionTitles(t *testing.T) {
	for _, tc := range []struct {
		name, manual, want string
	}{
		{"agent summarizes a Chinese chat and can rename it on request", "", "今晚选片"},
		{"user renames the chat while the first reply is still streaming", "我的片单", "我的片单"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given the real chat service and a model that waits before naming the conversation.
			a := v2App(t, t.TempDir())
			svc, err := a.EnsureAgent()
			checkPluginE2E(t, err)
			ready := make(chan struct{})
			release := sync.OnceFunc(func() { close(ready) })
			defer release()
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Input []struct {
						Role    string
						Content json.RawMessage
					}
					Tools []struct{ Name string }
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				var system string
				for _, msg := range body.Input {
					if msg.Role == "system" {
						system += string(msg.Content)
					}
				}
				switch requests.Add(1) {
				case 1:
					offered := false
					for _, tool := range body.Tools {
						offered = offered || tool.Name == "rename_conversation"
					}
					if !offered || strings.Contains(system, "Call rename_conversation once") {
						t.Error("unexpected automatic naming guidance or missing rename tool")
					}
					<-ready
					writeAgentResponse(w, 0, "", "", "推荐喜剧")
				case 2:
					if len(body.Tools) != 0 || !strings.Contains(system, "titles for chat conversations") {
						t.Error("expected an independent title request without tools")
					}
					writeAgentResponse(w, 1, "", "", "今晚选片")
				case 3:
					if !strings.Contains(system, "keep the existing title") || strings.Contains(system, "This chat is untitled") {
						t.Error("named conversation was prompted for automatic renaming again")
					}
					writeAgentResponse(w, 2, "rename_conversation", `{"title":"周五家庭影院"}`, "")
				default:
					writeAgentResponse(w, 3, "", "", "标题已保存")
				}
			}))
			t.Cleanup(server.Close)
			checkPluginE2E(t, svc.SaveProvider(t.Context(), harness.ProviderConfig{ID: "local", Kind: harness.ProviderBYOK, PresetID: "openai", Name: "Local", ModelID: "gpt-4.1", BaseURL: server.URL, Enabled: true}, "test-token"))
			tt := homeAgentView(t, a, 1280, 850)
			tt.SetLocale("zh-Hans")
			tt.Advance(time.Second)
			homeAgentClick(t, tt, "AI 助手")
			send := func(text string) {
				t.Helper()
				checkPluginE2E(t, tt.Focus("向 AI 助手提问"))
				tt.Type(text)
				tt.Frame()
				tt.KeyPress(0, ui.KeyEnter)
				tt.Frame()
			}
			chats, err := svc.ListThreads(t.Context(), "beeplayer:home")
			checkPluginE2E(t, err)
			if len(chats) != 1 || chats[0].Title != "" || !tt.HasText("新对话") {
				t.Fatalf("localized placeholder persisted: %+v", chats)
			}

			// When the user sends a first prompt, its title is available before any model output.
			const prompt = "帮我挑一部今晚看"
			send(prompt)
			homeAgentClick(t, tt, "历史")
			if _, ok := tt.Find("Open history " + prompt); !ok {
				t.Fatalf("missing provisional title: %v", tt.Texts())
			}
			if tc.manual != "" {
				checkPluginE2E(t, tt.RightClick("Open history "+prompt))
				checkPluginE2E(t, tt.ChooseMenuItem("重命名"))
				checkPluginE2E(t, tt.Focus("Rename thread input"))
				tt.Key(ui.Super, ui.KeyA)
				tt.Type(tc.manual)
				tt.Frame()
				homeAgentClick(t, tt, "保存")
			}
			release()
			waitForPlugin(t, "completed first reply and updated title", func() bool {
				tt.Frame()
				return tt.HasText("推荐喜剧") && tt.HasText(tc.want)
			})

			// Then the open history menu, launcher, and persisted title match.
			if _, ok := tt.Find("Agent Chat History"); !ok {
				homeAgentClick(t, tt, "历史")
			}
			homeAgentClick(t, tt, "Open history "+tc.want)
			th, err := svc.GetThread(t.Context(), chats[0].ID)
			checkPluginE2E(t, err)
			if th.Title != tc.want {
				t.Fatalf("saved %q, want %q", th.Title, tc.want)
			}
			homeAgentClick(t, tt, "最小化")
			if !tt.HasText(tc.want) {
				t.Fatalf("stale launcher: %v", tt.Texts())
			}
			if tc.manual == "" {
				homeAgentClick(t, tt, "向下还原")
				send("把这个对话改名叫周五家庭影院")
				waitForPlugin(t, "requested session name", func() bool {
					tt.Frame()
					return tt.HasText("标题已保存") && tt.HasText("周五家庭影院")
				})
				homeAgentClick(t, tt, "历史")
				homeAgentClick(t, tt, "Open history 周五家庭影院")
			}
		})
	}
}
