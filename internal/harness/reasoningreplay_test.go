// Adapted from Alma server-go/internal/turns/reasoningreplay_test.go (53ed35a2f).
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
	"github.com/nexmoe/BeePlayer/internal/ai/openaicompat"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
)

const replayThought = "Let me think step by step about the secret plan."

// chatBody is the Chat Completions body a universally wrapped
// OpenAI-compatible model sends for a history with earlier thinking.
func chatBody(t *testing.T, modelID string) map[string]any {
	t.Helper()
	var body map[string]any
	fetch := func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &body); err != nil {
			t.Fatalf("body: %v", err)
		}
		return nil, errors.New("captured")
	}
	m := withReasoningReplay(openaicompat.New(openaicompat.Settings{Name: "opencode-zen", BaseURL: "https://gateway.invalid/v1", APIKey: "k", Fetch: fetch}).ChatModel(modelID))
	prompt := provider.Prompt{
		{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "hi"}}},
		{Role: provider.RoleAssistant, Content: []provider.Part{{Type: provider.PartReasoning, Text: replayThought}, {Type: provider.PartText, Text: "Hello!"}}},
		{Role: provider.RoleAssistant, Content: []provider.Part{{Type: provider.PartReasoning, Text: replayThought}}},
		{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "again"}}},
	}
	_, _ = m.DoGenerate(context.Background(), provider.CallOptions{Prompt: prompt})
	if body == nil {
		t.Fatal("no request sent")
	}
	return body
}

// Discord 琪露诺: Claude on a Chat Completions gateway got earlier turns'
// thinking as reasoning_content and was blocked for distillation.
func TestClaudeOnChatCompletionsGetsNoReasoningReplay(t *testing.T) {
	body := chatBody(t, "claude-opus-5-5")
	raw, _ := json.Marshal(body)
	if strings.Contains(string(raw), replayThought) {
		t.Fatalf("thinking replayed: %s", raw)
	}
	msgs := body["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages %s", raw)
	}
	if a := msgs[1].(map[string]any); a["role"] != "assistant" || a["content"] != "Hello!" {
		t.Fatalf("assistant %v", a)
	}
}

func TestReasoningReplayKeptForOtherChatModels(t *testing.T) {
	msgs := chatBody(t, "deepseek-v4.1-flash")["messages"].([]any)
	if got := msgs[1].(map[string]any)["reasoning_content"]; got != replayThought {
		t.Fatalf("reasoning_content %v", got)
	}
}

// roomBody is the Chat Completions body for a bot room's history: the first
// bot answered (thinking first when firstThinks), the second answered without
// thinking.
func roomBody(t *testing.T, modelID string, firstThinks bool) []any {
	t.Helper()
	var body map[string]any
	fetch := func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &body); err != nil {
			t.Fatalf("body: %v", err)
		}
		return nil, errors.New("captured")
	}
	m := withReasoningReplay(openaicompat.New(openaicompat.Settings{Name: "magpie", BaseURL: "http://127.0.0.1:3425/v1", APIKey: "k", Fetch: fetch}).ChatModel(modelID))
	first := []provider.Part{{Type: provider.PartText, Text: "别 逗 你"}}
	if firstThinks {
		first = append([]provider.Part{{Type: provider.PartReasoning, Text: replayThought}}, first...)
	}
	prompt := provider.Prompt{
		{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "say it one by one"}}},
		{Role: provider.RoleAssistant, Content: first},
		{Role: provider.RoleAssistant, Content: []provider.Part{{Type: provider.PartText, Text: "别、逗、你"}},
			ProviderOptions: provider.ProviderOptions{"openaiCompatible": jsjson.Obj("name", "designer")}},
	}
	_, _ = m.DoGenerate(context.Background(), provider.CallOptions{Prompt: prompt})
	if body == nil {
		t.Fatal("no request sent")
	}
	return body["messages"].([]any)
}

// A bot room on DeepSeek through a Magpie routing group: Alma thought,
// Designer answered with 0 reasoning tokens, and the next turn failed with
// "The 'reasoning_content' in the thinking mode must be passed back to the API".
func TestDeepSeekGetsReasoningContentOnEveryAssistantMessage(t *testing.T) {
	for _, firstThinks := range []bool{true, false} {
		msgs := roomBody(t, "auto/deepseek-flash", firstThinks)
		raw, _ := json.Marshal(msgs)
		if len(msgs) != 3 {
			t.Fatalf("messages %s", raw)
		}
		alma, designer := msgs[1].(map[string]any), msgs[2].(map[string]any)
		want := ""
		if firstThinks {
			want = replayThought
		}
		if rc, ok := alma["reasoning_content"]; !ok || rc != want {
			t.Fatalf("first assistant reasoning_content %q (present %v): %s", rc, ok, raw)
		}
		if rc, ok := designer["reasoning_content"]; !ok || rc != "" {
			t.Fatalf("second assistant reasoning_content %q (present %v): %s", rc, ok, raw)
		}
		if designer["name"] != "designer" || designer["content"] != "别、逗、你" {
			t.Fatalf("second assistant lost its fields: %s", raw)
		}
	}
}

// Kimi and other thinking models: once the history replays reasoning, an
// assistant message that thought nothing gets an empty reasoning_content too.
func TestReplayedReasoningHistoryFillsEmptyReasoningContent(t *testing.T) {
	msgs := roomBody(t, "kimi-k2-thinking", true)
	if rc, ok := msgs[2].(map[string]any)["reasoning_content"]; !ok || rc != "" {
		t.Fatalf("reasoning_content %q (present %v)", rc, ok)
	}
}

// A model with no reasoning anywhere in its history, and Claude on Chat
// Completions, keep the field off.
func TestNoEmptyReasoningContentWithoutThinking(t *testing.T) {
	for _, c := range []struct {
		model       string
		firstThinks bool
	}{{"gpt-4o", false}, {"claude-opus-5-5", true}} {
		for _, m := range roomBody(t, c.model, c.firstThinks)[1:] {
			if _, ok := m.(map[string]any)["reasoning_content"]; ok {
				t.Fatalf("%s: reasoning_content sent: %v", c.model, m)
			}
		}
	}
}

func TestToolImagesOnCompatibleGateway(t *testing.T) {
	var body struct {
		Messages []struct {
			Role    string
			Content json.RawMessage
		}
	}
	fetch := func(r *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		return nil, errors.New("captured")
	}
	model := withReasoningReplay(openaicompat.New(openaicompat.Settings{Name: "custom", BaseURL: "https://gateway.invalid/v1", APIKey: "k", Fetch: fetch}).ChatModel("demo"))
	prompt := provider.Prompt{
		{Role: "assistant", Content: []provider.Part{{Type: "tool-call", ToolName: "frame", ToolCallID: "shot", Input: map[string]any{}}}},
		{Role: "tool", Content: []provider.Part{{Type: "tool-result", ToolName: "frame", ToolCallID: "shot", Output: &provider.ToolResultOutput{
			Type: "content", Content: []provider.ToolResultContent{{Type: "file", MediaType: "image/png", Data: provider.DataFromBase64("AQID")}},
		}}}},
	}
	_, _ = model.DoStream(t.Context(), provider.CallOptions{Prompt: prompt})
	msgs := body.Messages
	if len(msgs) != 3 || msgs[1].Role != "tool" || strings.Contains(string(msgs[1].Content), "AQID") || msgs[2].Role != "user" || !strings.Contains(string(msgs[2].Content), "data:image/png;base64,AQID") {
		t.Fatalf("incorrect image placement: %+v", msgs)
	}
}
