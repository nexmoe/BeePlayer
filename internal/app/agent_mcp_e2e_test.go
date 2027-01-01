// Surface: floating chat, Responses tool calls, authenticated MCP and desktop IPC.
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
	"github.com/nexmoe/BeePlayer/internal/harness/mcp"
)

func TestAgentBuiltinMCP(t *testing.T) {
	t.Run("user asks how to connect a NAS and gets the local integrations without approval prompts", func(t *testing.T) {
		// Given a lazy source plugin and a real desktop MCP endpoint.
		dir := t.TempDir()
		const id = "org.example.nas"
		installV2(t, dir, id, false, map[string]any{"permissions": []string{"beeplayer-source"}, "activationEvents": []string{"onSource:" + id}},
			`beeplayer.vfs.registerProvider({id:"nas",name:"Example NAS",multiInstance:true,list:()=>[],stat:path=>({path}),resolveStream:()=>({})})`)
		a := v2App(t, dir, id)
		startDesktopMCP(t, a)
		_, auth := a.mcpHTTPConnection()
		svc, err := a.EnsureAgent()
		checkPluginE2E(t, err)
		steps := []struct{ name, arguments, want string }{
			{"plugin_list", `{"includeBuiltin":true}`, id},
			{"plugin_sources", `{"pluginId":"` + id + `"}`, "Example NAS"},
			{"source_list", `{"offset":0,"limit":100}`, "beeplayer.offline"},
		}
		toolName := func(name string) string { return mcp.FormatToolName(harness.BeePlayerMCPServerID, name) }
		// Script only the model. Each result has to come back over the real transport.
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Input []struct {
					Role, Type      string
					Content, Output json.RawMessage
				}
				Tools []struct{ Name string }
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				return
			}
			var system string
			i := 0
			for _, msg := range body.Input {
				if msg.Role == "system" {
					system += string(msg.Content)
				}
				if msg.Type == "function_call_output" {
					if i >= len(steps) || !strings.Contains(string(msg.Output), steps[i].want) || strings.Contains(string(msg.Output), strings.TrimPrefix(auth, "Bearer ")) {
						t.Errorf("unexpected result for inspection %d: %.300s", i, msg.Output)
					}
					i++
				}
			}
			if strings.Contains(system, "titles for chat conversations") || strings.Contains(system, "skill extraction analyst") {
				writeAgentResponse(w, 0, "", "", "Example NAS")
				return
			}
			if i == 0 {
				names := map[string]bool{}
				for _, tool := range body.Tools {
					names[tool.Name] = true
				}
				for _, name := range []string{"plugin_list", "plugin_sources", "source_list", "plugin_store_list"} {
					if !names[toolName(name)] || !strings.Contains(system, toolName(name)) {
						t.Errorf("missing local guidance or tool %s (available=%t)", name, names[toolName(name)])
					}
				}
				if !strings.Contains(system, "before web search") {
					t.Error("missing priority for BeePlayer tools")
				}
			}
			if i < len(steps) {
				writeAgentModelStep(w, i, steps[i].name, steps[i].arguments, "")
			} else {
				writeAgentModelStep(w, i, "", "", "Example NAS")
			}
		}))
		t.Cleanup(server.Close)
		checkPluginE2E(t, svc.SaveProvider(t.Context(), harness.ProviderConfig{ID: "local", Kind: harness.ProviderBYOK, PresetID: "openai", Name: "Local", ModelID: "gpt-4.1", BaseURL: server.URL, Enabled: true}, "test-token"))
		events := make(chan harness.Event, 64)
		t.Cleanup(svc.Subscribe(func(e harness.Event) {
			if e.Type == "approval.requested" || e.Patch != nil && e.Patch.Run != nil && e.Patch.Run.Status != harness.RunRunning {
				events <- e
			}
		}))
		// When the user sends the question without any attached video.
		tt := homeAgentView(t, a, 1280, 850)
		homeAgentClick(t, tt, "AI Assistant")
		checkPluginE2E(t, tt.Focus("Message Agent"))
		tt.Type("我想接小米 NAS 怎么弄")
		tt.Frame()
		tt.KeyPress(0, ui.KeyEnter)
		tt.Frame()
		// Then the trusted inspections complete without even briefly entering approval.
		select {
		case e := <-events:
			if e.Type == "approval.requested" {
				t.Fatalf("read required manual approval: %s", e.Approval.ToolName)
			}
			run := e.Patch.Run
			if run.Status != harness.RunCompleted || len(run.Tools) != len(steps) {
				t.Fatalf("run %s: %s, %d inspections", run.Status, run.Error, len(run.Tools))
			}
			for i, call := range run.Tools {
				if call.Name != toolName(steps[i].name) || call.Status != harness.ToolCompleted {
					t.Fatalf("unexpected inspection: %+v", call)
				}
			}
			tt.Advance(time.Second)
			if tt.HasText("Allow & Remember") || !tt.HasText("Example NAS") {
				t.Fatalf("expected the answer without an approval card: %v", tt.Texts())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("NAS inspection did not complete")
		}
	})
}

func writeAgentModelStep(w http.ResponseWriter, i int, name, arguments, text string) {
	if name != "" {
		name = mcp.FormatToolName(harness.BeePlayerMCPServerID, name)
	}
	writeAgentResponse(w, i, name, arguments, text)
}

func writeAgentResponse(w http.ResponseWriter, i int, name, arguments, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(event any) { b, _ := json.Marshal(event); fmt.Fprintf(w, "data: %s\n\n", b) }
	type obj = map[string]any
	item := obj{"type": "message", "id": "answer", "role": "assistant", "content": []any{}}
	if name != "" {
		item = obj{"type": "function_call", "id": fmt.Sprintf("fc_%d", i), "call_id": fmt.Sprintf("call_%d", i), "name": name, "arguments": ""}
	}
	send(obj{"type": "response.output_item.added", "output_index": 0, "item": item})
	if name != "" {
		send(obj{"type": "response.function_call_arguments.delta", "item_id": item["id"], "output_index": 0, "delta": arguments})
		item["arguments"], item["status"] = arguments, "completed"
	} else {
		send(obj{"type": "response.output_text.delta", "item_id": "answer", "output_index": 0, "content_index": 0, "delta": text})
	}
	send(obj{"type": "response.output_item.done", "output_index": 0, "item": item})
	send(obj{"type": "response.completed", "response": obj{"usage": obj{"input_tokens": 1, "output_tokens": 1}}})
}
