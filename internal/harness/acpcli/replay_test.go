package acpcli

import (
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
)

func TestACPReplayParts(t *testing.T) {
	t.Run("user starts a fresh session with the old tool exchange intact but abbreviated", func(t *testing.T) {
		// Given an old tool exchange and picture that would consume the replay.
		const image = "image/png"
		long := "begin " + strings.Repeat("日本語🎞️", 3_000) + " end"
		original := []ai.ModelMessage{
			ai.SystemMessage("System instructions"),
			{Role: "user", Parts: []ai.ModelPart{ai.TextPart("Previous question"), {Type: "image", MediaType: image, Data: strings.Repeat("x", 50_000)}}},
			{Role: "assistant", Parts: []ai.ModelPart{{Type: "tool-call", ToolCallID: "matching-id", ToolName: "lookup", Input: map[string]any{"query": long}}}},
			{Role: "tool", Parts: []ai.ModelPart{{Type: "tool-result", ToolCallID: "matching-id", ToolName: "lookup", Output: &provider.ToolResultOutput{Type: "text", Value: long}}}},
			{Role: "user", Parts: []ai.ModelPart{ai.TextPart("Latest question"), {Type: "image", MediaType: image, Data: "current-image"}}},
		}
		// When a fresh ACP session must fit its replay into 16,000 tokens.
		replay := PrepareReplay(original, 64_000, "cli-gemini", "").Messages

		// Then it retains the recent question and its image, abbreviates both
		// sides of the old tool exchange, and leaves saved material untouched.
		if len(replay) != len(original) || replay[4].Parts[1].Data != "current-image" || replay[1].Parts[1].Text != "[image/png attachment left out of this replay]" {
			t.Fatalf("old or recent parts were lost: %d replay messages", len(replay))
		}
		call, result := replay[2].Parts[0], replay[3].Parts[0]
		input, ok := call.Input.(map[string]any)
		if !ok || call.ToolCallID != "matching-id" || result.ToolCallID != "matching-id" {
			t.Fatal("the request and result are no longer paired")
		}
		for _, value := range []any{input["truncated"], result.Output.Value} {
			text, ok := value.(string)
			if !ok || !strings.Contains(text, "begin") || !strings.Contains(text, "end") ||
				!strings.Contains(text, "characters left out") || strings.ContainsRune(text, '�') {
				t.Fatal("clipping lost a boundary of the original text or cut a Unicode character")
			}
		}
		if original[2].Parts[0].Input.(map[string]any)["query"] != long || original[3].Parts[0].Output.Value != long {
			t.Fatal("the original tool exchange changed")
		}
	})

	t.Run("user keeps a recent request that alone needs more than the replay allowance", func(t *testing.T) {
		// Given a request too large to fit even when its older turn is removed.
		question := strings.Repeat("最新问题", 10_000)
		system := ai.SystemMessage("Important instructions")
		original := []ai.ModelMessage{system, ai.UserMessage("Earlier question"), ai.AssistantMessage("Earlier reply"), ai.UserMessage(question)}
		// When the locally spawned CLI receives the rebuilt session.
		replay := PrepareReplay(original, 20_000, "cli-gemini", "").Messages
		// Then only optional history is removed, with its omission explained.
		if len(replay) != 3 || replay[0].Content != system.Content || !strings.Contains(replay[1].Content, "The 2 earliest messages") ||
			replay[2].Content != question {
			t.Fatal("the newest question or system instructions were shortened")
		}
	})

	t.Run("user keeps the current question when a completed tool result is too large to replay", func(t *testing.T) {
		// Given a tool output saved before a stream interruption on the first turn.
		const question = "Which films match my preferences?"
		result := strings.Repeat("movie list ", 10_000)
		original := []ai.ModelMessage{
			ai.SystemMessage("System instructions"),
			ai.UserMessage(question),
			{Role: "assistant", Parts: []ai.ModelPart{{Type: "tool-call", ToolCallID: "lookup-1", ToolName: "lookup"}}},
			{Role: "tool", Parts: []ai.ModelPart{{Type: "tool-result", ToolCallID: "lookup-1", ToolName: "lookup", Output: &provider.ToolResultOutput{Type: "text", Value: result}}}},
		}
		// When the completed exchange is sent in a new ACP session.
		replay := PrepareReplay(original, 40_000, "cli-codex", "")
		// Then it keeps the question, a usable tool result, and the stored answer.
		if !replay.Changed || len(replay.Messages) != len(original) || replay.Messages[1].Content != question {
			t.Fatal("replay should shorten only the oversized tool output")
		}
		got := replay.Messages[3].Parts[0].Output.Value.(string)
		if !strings.Contains(got, "characters left out") || original[3].Parts[0].Output.Value != result {
			t.Fatal("the completed tool output was not safely abbreviated")
		}
	})
}
