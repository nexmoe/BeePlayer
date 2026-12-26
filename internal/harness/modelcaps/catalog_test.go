package modelcaps

import (
	"slices"
	"testing"

	harness "github.com/nexmoe/BeePlayer/internal/harness/shared"
)

func TestLookupCatalog(t *testing.T) {
	for _, tc := range []struct {
		preset, model            string
		context, output          int
		vision, tools, reasoning bool
	}{
		{"openai", "gpt-4o-2024-05-13", 128_000, 4_096, true, true, false},
		{"azure", "GPT-4.1_MINI_2025-04-14", 1_047_576, 32_768, true, true, false},
		{"openai", "gpt-5-mini", 400_000, 128_000, true, true, true},
		{"openai", "gpt-5.5", 1_050_000, 128_000, true, true, true},
		{"openai", "gpt-6.3-astra-2026-12-01", 1_050_000, 128_000, true, true, true},
		{"openai", "o3-mini-2025-01-31", 200_000, 100_000, false, true, true},
		{"openai", "o4-mini", 200_000, 100_000, true, true, true},
		{"openai", "o4-mini-deep-research", 200_000, 100_000, true, false, true},
		{"cli-codex", "openai/gpt-5.3-codex/xhigh", 400_000, 128_000, true, true, true},
		{"cli-codex", "codex-mini-latest", 200_000, 100_000, true, true, true},
		{"anthropic", "claude-3.5-sonnet", 200_000, 8_192, true, true, false},
		{"openrouter", "anthropic/claude-3.7-sonnet:thinking", 200_000, 64_000, true, true, true},
		{"bedrock", "us.anthropic.claude-sonnet-4-5-20250929-v1:0", 200_000, 64_000, true, true, true},
		{"cli-claude", "Sonnet 4.5[1m]/high", 1_000_000, 64_000, true, true, true},
		{"google", "models/gemini-2.0-flash-001", 1_048_576, 8_192, true, true, false},
		{"google", "Gemini 2.5 Pro", 1_048_576, 65_536, true, true, true},
		{"google", "3.1 Pro Preview", 1_048_576, 65_536, true, true, true},
		{"google", "gemini-3-pro-image-preview", 0, 0, true, false, false},
		{"deepseek", "deepseek-chat", 128_000, 8_192, false, true, false},
		{"deepseek", "v4-pro", 1_048_576, 393_216, false, true, true},
		{"deepseek", "deepseek-flash", 1_048_576, 393_216, true, true, true},
		{"openrouter", "deepseek/deepseek-r1-0528", 128_000, 0, false, false, true},
		{"qwen", "qwen/qwen3-235b-a22b-instruct-2507", 262_144, 0, false, true, false},
		{"qwen", "qwen/qwen3.5-397b-a17b", 262_144, 0, true, true, true},
		{"qwen", "Qwen2.5_VL_32B_Instruct", 32_768, 8_192, true, true, false},
		{"moonshot", "Kimi-K2.5", 262_144, 0, true, true, true},
		{"moonshot", "moonshot-v1-32k", 32_768, 0, false, true, false},
		{"zhipu", "z-ai/glm-5", 200_000, 128_000, false, true, true},
		{"zhipu", "glm-4.5v", 128_000, 0, true, true, true},
		{"ollama", "llama3.3:70b", 128_000, 0, false, true, false},
		{"openrouter", "meta-llama/llama-4-scout", 10_485_760, 0, true, true, false},
		{"mistral", "mistral-small-2506", 128_000, 0, true, true, false},
		{"mistral", "mistral-large-2512", 256_000, 0, true, true, false},
		{"mistral", "mistral-small-latest", 256_000, 0, true, true, true},
		{"openai", "gpt-4o-mini-audio-preview", 0, 0, false, false, false},
		{"google", "gemini-embedding-001", 0, 0, false, false, false},
		{"openai", "custom-vision-embed", 0, 0, false, false, false},
	} {
		t.Run(tc.model, func(t *testing.T) {
			got := Lookup(tc.preset, tc.model)
			if got.ContextWindow != tc.context || got.MaxOutputTokens != tc.output || got.Vision != tc.vision ||
				got.Tools != tc.tools || got.Reasoning != tc.reasoning {
				t.Fatalf("Lookup(%q, %q) = %+v", tc.preset, tc.model, got)
			}
		})
	}
}

func TestThinkingLevelsAndOverrides(t *testing.T) {
	for _, tc := range []struct {
		id   string
		want []level
	}{
		{"gpt-5", []level{minimal, low, medium, high}},
		{"gpt-6-astra", maxEffort},
		{"gpt-6.1-terra", []level{off, low, medium, high, xhigh, maximum}},
		{"gemini-3.1-pro-preview", standard},
		{"gemini-3-pro", []level{low, high}},
	} {
		if got := Lookup("", tc.id).ThinkingLevels; !slices.Equal(got, tc.want) {
			t.Errorf("%s: got levels %v, want %v", tc.id, got, tc.want)
		}
	}
	base := Lookup("openai", "gpt-5.2")
	falsy, zero := false, 0
	got := Merge(base, Overrides{Vision: &falsy, Tools: &falsy, ContextWindow: &zero})
	if got.Vision || got.Tools || got.ContextWindow != 0 || got.MaxOutputTokens != base.MaxOutputTokens ||
		!slices.Equal(base.ThinkingLevels, got.ThinkingLevels) {
		t.Fatalf("override: base %+v, merged %+v", base, got)
	}
	got.ThinkingLevels[0] = harness.ThinkingMax
	if base.ThinkingLevels[0] != off || Lookup("", "gpt-5.2").ThinkingLevels[0] != off {
		t.Fatal("mutating merged levels changed catalog data")
	}
	disabled := Merge(base, Overrides{Reasoning: &falsy})
	if disabled.Reasoning || len(disabled.ThinkingLevels) != 0 {
		t.Fatalf("disabled reasoning: %+v", disabled)
	}
	customLevels := []level{off, maximum}
	custom := Merge(Lookup("", "unknown"), Overrides{ThinkingLevels: &customLevels})
	if !custom.Reasoning || !slices.Equal(custom.ThinkingLevels, customLevels) {
		t.Fatalf("custom model override: %+v", custom)
	}
	empty := []level{}
	if got := Merge(base, Overrides{ThinkingLevels: &empty}); !got.Reasoning || len(got.ThinkingLevels) != 0 {
		t.Fatalf("explicitly empty levels: %+v", got)
	}
}

func TestNormalizeID(t *testing.T) {
	for _, tc := range []struct{ preset, id, want string }{
		{"cli-claude", " Sonnet 4.5[1m]/MAX ", "claude-sonnet-4-5"},
		{"anthropic", "claude-4.1-opus-20250805", "claude-opus-4-1-20250805"},
		{"google", "gemini-claude-opus-4-5-thinking", "claude-opus-4-5-thinking"},
		{"bedrock", "global.anthropic.claude-opus-4-6-v1:0", "claude-opus-4-6-v1"},
		{"qwen", "org/Qwen3_32B:free", "qwen3-32b"},
	} {
		if got := NormalizeID(tc.preset, tc.id); got != tc.want {
			t.Errorf("NormalizeID(%q, %q) = %q, want %q", tc.preset, tc.id, got, tc.want)
		}
	}
}
