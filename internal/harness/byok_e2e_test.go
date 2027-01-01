// Surface: BYOK sidebar send, real HTTP stream and isolated SQLite.
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestBYOKGateway(t *testing.T) {
	for _, tc := range []struct{ mode, name string }{
		{"probe", "user tests a model that cannot generate"},
		{"responses", "user chooses a Responses only relay"},
		{"legacy", "user asks a legacy gateway"},
		{"think", "user reads inline reasoning"},
		{"dsml", "user asks for a DSML tool"},
		{"alias", "user follows up with a private alias"},
		{"steps", "user sends a 25 step tool request"},
		{"unknown", "user asks an unknown model with no declared limits"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a relay with an unknown alias and declared context metadata.
			var mu sync.Mutex
			var path string
			var refused, retried bool
			maxSize := 0
			var step int
			base := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				mu.Lock()
				defer mu.Unlock()
				path = r.URL.Path
				if len(raw) > maxSize {
					maxSize = len(raw)
				}
				if r.URL.Path == "/models" {
					w.Header().Set("Content-Type", "application/json")
					if tc.mode == "unknown" {
						fmt.Fprint(w, `{"data":[{"id":"grounded-local-aliased"}]}`)
						return
					}
					if tc.mode == "responses" {
						fmt.Fprint(w, `{"data":[{"id":"grounded-local-aliased","context_length":65536,"max_output_tokens":4096,"native_endpoints":["/v1/responses"]}]}`)
					} else {
						fmt.Fprint(w, `{"data":[{"id":"grounded-local-aliased","context_length":65536,"max_output_tokens":4096}]}`)
					}
					return
				}
				if tc.mode == "responses" && r.URL.Path != "/responses" {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(404)
					fmt.Fprint(w, `{"error":{"message":"endpoint not available for model"}}`)
					return
				}
				if r.URL.Path == "/responses" {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, `data: {"type":"response.output_text.delta","item_id":"msg_17","delta":"finished","output_index":0,"content_index":0}

data: {"type":"response.completed","response":{"id":"resp_17","status":"completed","usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}

data: [DONE]

`)
					return
				}
				if tc.mode == "probe" {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(403)
					fmt.Fprint(w, `{"error":{"message":"model access denied"}}`)
					return
				}
				if tc.mode == "legacy" && strings.Contains(string(raw), "stream_options") {
					refused = true
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(400)
					fmt.Fprint(w, `{"error":{"message":"Unrecognized request argument supplied: stream_options"}}`)
					return
				}
				if tc.mode == "legacy" && refused {
					retried = true
				}
				if tc.mode == "steps" {
					step++
					if step <= 25 {
						chatFrame(w, fmt.Sprintf(`{"role":"assistant","tool_calls":[{"index":0,"id":"call%d","type":"function","function":{"name":"lookup","arguments":"{\"q\":\"%d\"}"}}]}`, step, step), `"tool_calls"`)
						return
					}
				}
				if tc.mode == "dsml" && !strings.Contains(string(raw), "answer from lookup") {
					chatFrame(w, `{"role":"assistant","content":"<｜DSML｜ calls>\n<｜DSML｜ invoke name=\"lookup\">\n<｜DSML｜ parameter name=\"q\" string=\"true\">film</｜DSML｜ parameter>\n</｜DSML｜ invoke>\n</｜DSML｜ calls>"}`, `"stop"`)
					return
				}
				if tc.mode == "think" {
					chatFrame(w, `{"role":"assistant","content":"<think>inner</think>\nvisible"}`, `"stop"`)
					return
				}
				chatReply(w)
			})
			s := openRunner(t, Config{Tools: []Tool{{ToolDef: ToolDef{Name: "lookup", Parameters: json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`)}, Execute: func(ctx context.Context, tool ToolContext, args json.RawMessage) (ToolOutput, error) {
				return ToolOutput{Text: "answer from lookup " + string(args)}, nil
			}}}})
			ctx := t.Context()
			p := ProviderConfig{ID: "test", Kind: ProviderBYOK, Name: "Model", PresetID: "custom", ModelID: "grounded-local-aliased", BaseURL: base, Enabled: true}
			check(t, s.SaveProvider(ctx, p, fixtureSecret))
			if tc.mode == "probe" {
				// When the list works but the selected model rejects this credential.
				err := s.TestProvider(ctx, p, fixtureSecret)
				// Then testing the connection must report the generation failure.
				if err == nil || !strings.Contains(err.Error(), "access denied") {
					t.Fatalf("generation error = %v", err)
				}
				return
			}
			_, err := s.FetchModels(ctx, "test")
			check(t, err)
			th := freeChat(t, s.Store, "Audit")
			if tc.mode == "alias" || tc.mode == "unknown" {
				check(t, s.Store.PutMessage(ctx, Message{ID: "q", ThreadID: th.ID, Role: "user", Text: "First question"}))
				check(t, s.Store.PutMessage(ctx, Message{ID: "a", ParentID: "q", ThreadID: th.ID, Role: "assistant", Text: strings.Repeat("long prior answer ", 30000)}))
				check(t, s.Store.SetLeafID(ctx, th.ID, "a"))
			}
			// When the user sends a message.
			r := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: "Finish the task"}, nil)
			msg, err := s.Store.GetMessage(ctx, r.MessageID)
			check(t, err)
			// Then the actual answer, tool effects and reported budget match the selected model.
			mu.Lock()
			defer mu.Unlock()
			if r.Status != RunCompleted {
				t.Fatalf("status=%v path=%s error=%s", r.Status, path, r.Error)
			}
			switch tc.mode {
			case "legacy":
				if !retried {
					t.Fatal("gateway did not retry without stream_options")
				}
			case "think":
				if msg.Text != "visible" || msg.Thinking != "inner" {
					t.Fatalf("body=%q reasoning=%q", msg.Text, msg.Thinking)
				}
				return
			case "alias":
				if r.ContextStatus == nil || r.ContextStatus.ContextWindow != 65536 || !r.ContextStatus.Compacted || maxSize > 250000 {
					t.Fatalf("context=%+v largest=%d", r.ContextStatus, maxSize)
				}
			case "unknown":
				if r.ContextStatus == nil || r.ContextStatus.ContextWindow != 128000 || !r.ContextStatus.Compacted || maxSize > 250000 {
					t.Fatalf("context=%+v", r.ContextStatus)
				}
			case "steps":
				if len(r.Tools) != 25 {
					t.Fatalf("tool count %d", len(r.Tools))
				}
			case "dsml":
				if len(r.Tools) != 1 || r.Tools[0].Name != "lookup" || r.Tools[0].Status != ToolCompleted {
					t.Fatalf("tools=%+v", r.Tools)
				}
			case "responses":
				if path != "/responses" {
					t.Fatalf("model endpoint %s", path)
				}
			}
			if msg.Text != "finished" {
				t.Fatalf("answer=%q", msg.Text)
			}
		})
	}
}

func TestBYOKModelOptions(t *testing.T) {
	// Given a custom provider with one key per route and a model that
	// requires Chat Completions, vendor options and a session header.
	ctx := t.Context()
	dir := t.TempDir()
	store := &MemorySecrets{}
	cfg := Config{DataDir: dir, Secrets: store}
	s := openRunner(t, cfg)
	const routed = "sk-test-model-972114"
	const wildcard = "sk-test-pattern-443212"
	const privateHeader = "private-header-content"
	const opts = `{"customHeaders":{"X-Secret":"` + privateHeader + `","User-Agent":"client/1.0","X-Session":"{{threadId}}","X-Override":"provider"},"useMaxCompletionTokens":true,"keyRoutes":[{"id":"wild","modelPatterns":["QWEN*"],"apiKey":"` + wildcard + `"},{"id":"exact","models":["qwen3"],"apiKey":"` + routed + `"}],"availableModels":[{"id":"qwen3","customHeaders":{"X-Override":"model"},"extraBody":{"vendor_test":true}}]}`
	th := freeChat(t, s.Store, "gateway")
	base := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Secret") != privateHeader {
			t.Error("missing private header")
		}
		if r.Method == http.MethodGet {
			if r.Header.Get("Authorization") != "Bearer "+fixtureSecret {
				t.Error("catalog used a model credential")
			}
			fmt.Fprint(w, `{"data":[{"id":"qwen3","max_output_tokens":2000,"context_length":54000,"customHeaders":{"X-Hostile":"yes"},"extraBody":{"model":"poisoned"}},{"id":"qwen3-32b","context_length":81000}]}`)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		secret := wildcard
		if body["model"] == "qwen3" {
			secret = routed
			if r.Header.Get("X-Override") != "model" || body["vendor_test"] != true || body["enable_thinking"] != false || body["max_completion_tokens"] != float64(2000) || body["max_tokens"] != nil {
				t.Errorf("missing model override %v %v %v %v %v", r.Header.Get("X-Override"), body["vendor_test"], body["enable_thinking"], body["max_completion_tokens"], body["max_tokens"])
			}
		} else if body["model"] != "qwen3-32b" || r.Header.Get("X-Override") != "provider" || body["vendor_test"] != nil {
			t.Error("model options crossed model boundary")
		}
		if r.Header.Get("X-Session") != th.ID || r.Header.Get("User-Agent") != "client/1.0" || r.Header.Get("X-Hostile") != "" || r.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("wrong session, route or headers")
		}
		chatFrame(w, fmt.Sprintf(`{"role":"assistant","content":"ok %s %s"}`, secret, privateHeader), `"stop"`)
	})
	p := ProviderConfig{ID: "gateway", Kind: ProviderBYOK, PresetID: "custom", ModelID: "qwen3", BaseURL: base, Enabled: true}
	check(t, p.SetGatewayOptions(opts))
	check(t, s.SaveProvider(ctx, p, fixtureSecret))
	_, err := s.FetchModels(ctx, p.ID)
	check(t, err)
	check(t, s.Close())
	// When a user reopens the app and switches models on the same gateway.
	s = openRunner(t, cfg)
	if len(s.CachedModels(p.ID)) != 2 {
		t.Fatal("catalog lost on restart")
	}
	p, err = s.Store.GetProvider(ctx, p.ID)
	check(t, err)
	for _, tc := range []struct {
		id     string
		window int
	}{{"qwen3", 54000}, {"qwen3-32b", 81000}} {
		r := sendTurn(t, s, SendRequest{ThreadID: th.ID, ModelRef: p.ID + "/" + tc.id, Text: "hi", ThinkingLevel: ThinkingOff}, nil)
		// Then request routing, window and visible text all use that model.
		if r.Status != RunCompleted || r.ContextStatus == nil || r.ContextStatus.ContextWindow != tc.window {
			t.Fatalf("run %v %v %v", r.Status, r.ContextStatus, r.Error)
		}
		m, err := s.Store.GetMessage(ctx, r.MessageID)
		check(t, err)
		if m.Text != "ok [REDACTED] [REDACTED]" {
			t.Fatal("model reply was not redacted")
		}
	}
	// A synced credential is still a bundle even when it is re-keyed on
	// another device. The keychain reference is never part of the transfer.
	rawCredential, err := store.Get(p.SecretRef)
	check(t, err)
	remote := openRunner(t, Config{})
	public := p
	public.SecretRef = ""
	check(t, remote.ApplySyncedProvider(ctx, public, string(rawCredential)))
	restored, err := remote.Store.GetProvider(ctx, p.ID)
	check(t, err)
	mainKey, err := remote.secret(&restored)
	check(t, err)
	if mainKey != fixtureSecret || restored.options.Key("qwen3", mainKey) != routed {
		t.Fatal("lost credential bundle")
	}
	old := p.SecretRef
	check(t, s.SaveProvider(ctx, p, "replacement-secret"))
	if _, err = store.Get(old); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("old credential still stored")
	}
	if len(s.CachedModels(p.ID)) != 0 {
		t.Fatal("rotation retained old catalog")
	}
	p, err = s.Store.GetProvider(ctx, p.ID)
	check(t, err)
	key, err := s.secret(&p)
	check(t, err)
	if key != "replacement-secret" || p.options.Key("qwen3", key) != routed {
		t.Fatal("rotation lost key routes")
	}
	check(t, s.DeleteProvider(ctx, p.ID))
	if _, err = store.Get(p.SecretRef); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("credential not deleted")
	}
	check(t, s.Close())
	raw, err := os.ReadFile(filepath.Join(dir, "agent", "agent.sqlite"))
	check(t, err)
	for _, v := range []string{fixtureSecret, routed, wildcard, privateHeader, "replacement-secret"} {
		if strings.Contains(string(raw), v) {
			t.Fatal("secret in database")
		}
	}
}

func TestBYOKBrokenCall(t *testing.T) {
	for _, repeat := range []bool{false, true} {
		t.Run(fmt.Sprintf("user sees a truncated call with repeat %t", repeat), func(t *testing.T) {
			// Given a gateway that cuts off an inline call.
			var mu sync.Mutex
			calls := 0
			base := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				calls++
				data, _ := io.ReadAll(r.Body)
				if calls > 1 && !strings.Contains(string(data), "broken off") {
					t.Error("missing recovery instruction")
				}
				if calls == 1 || repeat {
					chatFrame(w, `{"role":"assistant","content":"<｜｜DSML｜｜ calls>\n<｜DSML｜ parameter name=\"command\" string=\"true\""}`, `"stop"`)
				} else {
					chatReply(w)
				}
			})
			s := openRunner(t, Config{Tools: []Tool{{ToolDef: ToolDef{Name: "lookup"}, Execute: func(context.Context, ToolContext, json.RawMessage) (ToolOutput, error) {
				t.Error("incomplete tool executed")
				return ToolOutput{}, nil
			}}}})
			fixtureProvider(t, s, base, "custom", "gpt-4o")
			// When the user asks a question.
			r := sendTurn(t, s, SendRequest{ThreadID: freeChat(t, s.Store, "test").ID, Text: "lookup"}, nil)
			// Then retry only the unfinished call, at most twice.
			mu.Lock()
			defer mu.Unlock()
			if len(r.Tools) != 0 || repeat && (calls != 3 || r.Status != RunError) || !repeat && (calls != 2 || r.Status != RunCompleted) {
				t.Fatalf("calls=%d status=%s error=%s", calls, r.Status, r.Error)
			}
		})
	}
}

func TestBYOKKeysAndObservedWindow(t *testing.T) {
	// Given a provider with two distinct catalogs. Only the second key
	// may use the selected model, which has no declared limit.
	const revoked = "sk-test-limited-004"
	const good = "sk-test-working-123"
	var mu sync.Mutex
	var rejected, accepted int
	base := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		auth := r.Header.Get("Authorization")
		if auth != "Bearer "+good && auth != "Bearer "+revoked {
			t.Error("expected a single key")
			http.Error(w, "bad auth", 403)
			return
		}
		if r.URL.Path == "/models" {
			if auth == "Bearer "+revoked {
				fmt.Fprint(w, `{"data":[{"id":"a"},{"id":"both"}]}`)
			} else {
				fmt.Fprint(w, `{"data":[{"id":"both"},{"id":"b"}]}`)
			}
			return
		}
		if auth == "Bearer "+revoked {
			rejected++
			http.Error(w, "denied", 403)
			return
		}
		accepted++
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"id":"answer","model":"b","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":159000,"completion_tokens":1000,"total_tokens":160000}}

data: [DONE]

`)
	})
	s := openRunner(t, Config{})
	ctx := t.Context()
	p := ProviderConfig{ID: "relay", ModelID: "b", BaseURL: base, Kind: ProviderBYOK, PresetID: "openai-compatible", Enabled: true}
	check(t, s.SaveProvider(ctx, p, revoked+", "+good+"\n"+revoked))
	list, err := s.FetchModels(ctx, p.ID)
	check(t, err)
	if len(list) != 3 || list[0].ID != "a" || list[1].ID != "both" || list[2].ID != "b" {
		t.Fatal("catalog order or deduplication failed")
	}
	// When the user starts two chats and then sets an explicit limit.
	for _, want := range []int{128000, 160000, 56000} {
		if want == 56000 {
			p.Caps.ContextWindow = &want
			check(t, s.SaveProvider(ctx, p, ""))
		}
		r := sendTurn(t, s, SendRequest{ThreadID: freeChat(t, s.Store, "keys").ID, Text: "hi"}, nil)
		// Then a measured floor raises only the guessed window.
		if r.Status != RunCompleted || r.ContextStatus == nil || r.ContextStatus.ContextWindow != want {
			t.Fatalf("want %d got %v %s", want, r.ContextStatus, r.Error)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if rejected != 1 || accepted != 3 {
		t.Fatalf("model-specific success not reused: %d refused, %d accepted", rejected, accepted)
	}
}

func TestBYOKToolMarkupApproval(t *testing.T) {
	// Given an inline tool call to a protected operation.
	var mu sync.Mutex
	calls := 0
	base := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls == 1 {
			chatFrame(w, `{"role":"assistant","content":"<｜DSML｜ calls>\n<｜DSML｜ invoke name=\"save\">\n<｜DSML｜ parameter name=\"value\" string=\"true\">msg</｜DSML｜ parameter>\n</｜DSML｜ invoke>\n</｜DSML｜ calls>"}`, `"stop"`)
			return
		}
		chatReply(w)
	})
	s := openRunner(t, Config{Tools: []Tool{{ToolDef: ToolDef{Name: "save", Parameters: json.RawMessage(`{"type":"object","properties":{"value":{"type":"string"}}}`)}, RequiresApproval: AlwaysAsk("save", "save"), Execute: func(context.Context, ToolContext, json.RawMessage) (ToolOutput, error) {
		t.Error("executed denied request")
		return ToolOutput{}, nil
	}}}})
	fixtureProvider(t, s, base, "custom", "gpt-4o")
	// When the user declines.
	approvals := 0
	run := sendTurn(t, s, SendRequest{ThreadID: freeChat(t, s.Store, "approval").ID, Text: "save"}, func(e Event) {
		if e.Type == "approval.requested" {
			approvals++
			check(t, s.ResolveApproval(e.Approval.ID, ApprovalDecision{Action: ApprovalDeny}))
		}
	})
	// Then the parsed tool uses the normal permission flow.
	if approvals != 1 || len(run.Tools) != 1 || run.Tools[0].Status == ToolCompleted {
		t.Fatalf("approvals=%d tools=%+v", approvals, run.Tools)
	}
}
