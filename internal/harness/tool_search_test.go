// Surface: SQLite turns using the Chat Completions and MCP HTTP protocols.
package harness

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestConversationModelToolSearch(t *testing.T) {
	t.Run("user discovers tools semantically, reuses results, and gets a fresh selection after the catalog changes", func(t *testing.T) {
		// Given a connected MCP catalog and a model whose semantic choices
		// include an unknown ID and a duplicate.
		const (
			arrange = "mcp__photos__arrange"
			browse  = "mcp__photos__browse"
			archive = "mcp__photos__archive"
			private = "private conversation context"
		)
		var catalogChanged, rankerUnavailable atomic.Bool
		model := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Model    string
				Messages []struct{ Role, Content string }
				Tools    []struct{ Function struct{ Name string } }
			}
			// Tool call and result messages can use null content. Neither can
			// occur in the independent ranking request.
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("invalid chat request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			modelInstructions := ""
			for _, msg := range req.Messages {
				if msg.Role == "system" {
					modelInstructions += msg.Content
				}
			}
			if strings.Contains(modelInstructions, "You are a tool search assistant") {
				input := jsonText(req.Messages)
				if req.Model != "gpt-4o" || len(req.Tools) != 0 || strings.Contains(input, private) || !strings.Contains(input, arrange) {
					t.Errorf("ranking request included unexpected data: %s", input)
				}
				switch {
				case strings.Contains(input, "browse anniversary"):
					chatFrame(w, `{"role":"assistant","content":"unstructured ranking"}`, `"stop"`)
					return
				case strings.Contains(input, "browse unrelated workbooks"):
					chatFrame(w, `{"role":"assistant","content":"{\"tools\":[]}"}`, `"stop"`)
					return
				case !strings.Contains(input, "organiser mes souvenirs"):
					t.Errorf("unexpected ranking query: %s", input)
				}
				if rankerUnavailable.Load() {
					http.Error(w, "ranking is temporarily unavailable", http.StatusBadRequest)
					return
				}
				ranked := []any{"mcp__invented__tool", arrange, arrange, 42, browse, archive}
				if catalogChanged.Load() {
					ranked = []any{archive}
				}
				answer := "```json\n" + jsonText(map[string]any{"tools": ranked}) + "\n```"
				chatFrame(w, jsonText(map[string]any{"role": "assistant", "content": answer}), `"stop"`)
				return
			}
			query := ""
			for _, msg := range req.Messages {
				if msg.Role == "user" && strings.HasPrefix(msg.Content, private) {
					query = strings.TrimSpace(strings.TrimPrefix(msg.Content, private))
				}
			}
			var active []string
			for _, tool := range req.Tools {
				if tool.Function.Name != "ToolSearch" {
					active = append(active, tool.Function.Name)
				}
			}
			if slices.ContainsFunc(req.Messages, func(m struct{ Role, Content string }) bool { return m.Role == "tool" }) {
				chatFrame(w, jsonText(map[string]any{"role": "assistant", "content": strings.Join(active, " ")}), `"stop"`)
			} else {
				args := jsonText(map[string]any{"query": query, "limit": 2})
				chatFrame(w, fmt.Sprintf(`{"role":"assistant","tool_calls":[{"index":0,"id":"discover","type":"function","function":{"name":"ToolSearch","arguments":%q}}]}`, args), `"tool_calls"`)
			}
		})
		catalog := serverFor(t, func(w http.ResponseWriter, r *http.Request) {
			var q struct {
				ID     json.RawMessage
				Method string
			}
			if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if len(q.ID) == 0 {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			result := "{}"
			switch q.Method {
			case "initialize":
				result = `{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"photos","version":"1"}}`
			case "tools/list":
				description := "Store a set of photos"
				if catalogChanged.Load() {
					description = "Arrange a collection by occasion"
				}
				result = fmt.Sprintf(`{"tools":[{"name":"arrange","description":%q,"inputSchema":{"type":"object"}},{"name":"browse","inputSchema":{"type":"object"}},{"name":"archive","inputSchema":{"type":"object"}},{"name":"tag","inputSchema":{"type":"object"}}]}`, description)
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, q.ID, result)
		})
		s := openRunner(t, Config{})
		fixtureProvider(t, s, model, "openai-chat", "gpt-4o")
		connect := func() {
			t.Helper()
			check(t, s.MCP.ConnectLoopback(t.Context(), "photos", catalog, "Bearer photos-fixture"))
		}
		connect()
		search := func(query string, want ...string) {
			t.Helper()
			th := freeChat(t, s.Store, "Photos")
			run := sendTurn(t, s, SendRequest{ThreadID: th.ID, Text: private + " " + query}, nil)
			if run.Status != RunCompleted {
				t.Fatalf("search turn ended as %s: %s", run.Status, run.Error)
			}
			reply, err := s.Store.GetMessage(t.Context(), run.MessageID)
			check(t, err)
			if got := strings.Fields(reply.Text); !slices.Equal(got, want) {
				t.Fatalf("model received tools %v, want %v", got, want)
			}
			for _, p := range reply.Parts {
				if p.Type == PartToolResult && p.ToolName == "ToolSearch" {
					var hits []struct{ Name string }
					check(t, json.Unmarshal([]byte(jsonText(p.Output)), &hits))
					var names []string
					for _, hit := range hits {
						names = append(names, hit.Name)
					}
					if !slices.Equal(names, want) {
						t.Fatalf("saved ToolSearch ranking = %v, want %v", names, want)
					}
					return
				}
			}
			t.Fatal("saved reply is missing ToolSearch results")
		}
		// When a user searches twice, even though the ranking endpoint becomes
		// unavailable before the second conversation.
		search("organiser mes souvenirs", arrange, browse)
		rankerUnavailable.Store(true)
		search("organiser mes souvenirs", arrange, browse)
		// Then the current catalog is searched afresh when a description
		// changes, even with the same IDs and query.
		rankerUnavailable.Store(false)
		catalogChanged.Store(true)
		connect()
		search("organiser mes souvenirs", archive)
		search("browse anniversary", browse)
		search("browse unrelated workbooks")
	})
}

func TestToolSearchCacheLifetime(t *testing.T) {
	t.Run("user gets fresh rankings after thirty minutes", func(t *testing.T) {
		// Given a successful ranking, even if it found no relevant tools.
		now := time.Unix(0, 0)
		var cache toolSearchCache
		key := [32]byte{1}
		cache.put(key, []string{}, now)

		// When the user repeats the search immediately before the 30-minute expiry.
		ids, ok := cache.get(key, now.Add(30*time.Minute-time.Nanosecond))
		if !ok || len(ids) != 0 {
			t.Fatal("an empty ranking should be reused during its lifetime")
		}

		// Then at expiry the next search must ask the model for fresh results.
		if _, ok := cache.get(key, now.Add(30*time.Minute)); ok {
			t.Fatal("the ranking should expire after 30 minutes")
		}
	})
}
