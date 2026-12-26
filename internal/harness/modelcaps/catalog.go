// Adapted from Alma server-go/internal/modelcaps.
// Copyright (c) 2025-2026 yetone. MIT license, see LICENSE.alma.

// Package modelcaps provides an offline catalog of agent model capabilities.
package modelcaps

import (
	"regexp"
	"slices"
	"strings"

	harness "github.com/nexmoe/BeePlayer/internal/harness/shared"
)

// Capabilities describes a model's context, modalities, and reasoning controls.
type Capabilities = harness.ModelCapabilities

// Overrides applies user-specified capability fields, including false and zero.
type Overrides = harness.CapabilityOverrides

type level = harness.ThinkingLevel

const (
	off     = harness.ThinkingOff
	minimal = harness.ThinkingMinimal
	low     = harness.ThinkingLow
	medium  = harness.ThinkingMedium
	high    = harness.ThinkingHigh
	xhigh   = harness.ThinkingXHigh
	maximum = harness.ThinkingMax
)

var (
	standard   = []level{low, medium, high}
	extended   = []level{low, medium, high, xhigh}
	maxEffort  = []level{low, medium, high, xhigh, maximum}
	switchable = []level{off, high}
)

type rule struct {
	match *regexp.Regexp
	caps  Capabilities
}

func defaults(pattern string, context, output int, vision, tools bool, levels ...level) rule {
	return rule{
		match: regexp.MustCompile("^(?:" + pattern + ")(?:-|$)"),
		caps: Capabilities{
			ContextWindow: context, MaxOutputTokens: output, Vision: vision, Tools: tools,
			Reasoning: len(levels) != 0, ThinkingLevels: levels,
		},
	}
}

// Specific variants precede family rules. For local deployments or models with
// unpublished output caps, zero leaves the limit to the runner or user.
var catalog = []rule{
	// https://developers.openai.com/api/docs/models
	defaults(`gpt-6(?:\.[0-9]+)?-(?:luna|terra)`, 1_050_000, 128_000, true, true, off, low, medium, high, xhigh, maximum),
	defaults(`gpt-6(?:\.[0-9]+)?`, 1_050_000, 128_000, true, true, maxEffort...),
	defaults(`gpt-5(?:\.[123])?-chat`, 128_000, 16_384, true, true),
	defaults(`gpt-5\.[45]-pro`, 1_050_000, 128_000, true, true, medium, high, xhigh),
	defaults(`gpt-5\.[456]-(?:mini|nano)`, 400_000, 128_000, true, true, off, low, medium, high, xhigh),
	defaults(`gpt-5\.6`, 1_050_000, 128_000, true, true, off, low, medium, high, xhigh, maximum),
	defaults(`gpt-5\.[45]`, 1_050_000, 128_000, true, true, off, low, medium, high, xhigh),
	defaults(`gpt-5\.2-pro`, 400_000, 128_000, true, true, medium, high, xhigh),
	defaults(`gpt-5(?:\.[123])?-codex(?:-max)?`, 400_000, 128_000, true, true, extended...),
	defaults(`gpt-5-pro`, 400_000, 128_000, true, true, high),
	defaults(`gpt-5\.[23]`, 400_000, 128_000, true, true, off, low, medium, high, xhigh),
	defaults(`gpt-5\.1`, 400_000, 128_000, true, true, off, low, medium, high),
	defaults(`gpt-5(?:\.[0-9]+)?`, 400_000, 128_000, true, true, minimal, low, medium, high),
	defaults(`codex-mini`, 200_000, 100_000, true, true, standard...),
	defaults(`codex`, 400_000, 128_000, true, true, extended...),
	defaults(`chatgpt-4o`, 128_000, 16_384, true, false),
	defaults(`gpt-4o-2024-05-13`, 128_000, 4_096, true, true),
	defaults(`gpt-4o`, 128_000, 16_384, true, true),
	defaults(`gpt-4\.1`, 1_047_576, 32_768, true, true),
	defaults(`o3-mini`, 200_000, 100_000, false, true, standard...),
	defaults(`o3-pro`, 200_000, 100_000, true, true, high),
	defaults(`(?:o3|o4)-mini-deep-research|o3-deep-research`, 200_000, 100_000, true, false, high),
	defaults(`o[34]`, 200_000, 100_000, true, true, standard...),

	// https://platform.claude.com/docs/en/models/overview
	defaults(`claude-opus-4-[78]`, 1_000_000, 128_000, true, true, maxEffort...),
	defaults(`claude-opus-4-6`, 1_000_000, 128_000, true, true, off, low, medium, high, maximum),
	defaults(`claude-sonnet-4-6`, 1_000_000, 128_000, true, true, off, low, medium, high, maximum),
	defaults(`claude-opus-4-5`, 200_000, 64_000, true, true, off, low, medium, high),
	defaults(`claude-opus-4`, 200_000, 32_000, true, true, off, low, medium, high),
	defaults(`claude-(?:sonnet|haiku)-4`, 200_000, 64_000, true, true, off, low, medium, high),
	defaults(`claude-3-7-sonnet`, 200_000, 64_000, true, true, off, low, medium, high),
	defaults(`claude-3-5-(?:sonnet|haiku)`, 200_000, 8_192, true, true),
	defaults(`claude-3`, 200_000, 4_096, true, true),
	defaults(`claude-(?:opus|sonnet|haiku|fable)-5`, 1_000_000, 128_000, true, true, maxEffort...),

	// https://aistudio.google.com/docs/models
	defaults(`gemini-3\.1-pro`, 1_048_576, 65_536, true, true, standard...),
	defaults(`gemini-3(?:\.[0-9]+)?-pro`, 1_048_576, 65_536, true, true, low, high),
	defaults(`gemini-3(?:\.[0-9]+)?-flash(?:-lite)?`, 1_048_576, 65_536, true, true, minimal, low, medium, high),
	defaults(`gemini-3(?:\.[0-9]+)?`, 1_048_576, 65_536, true, true, low, high),
	defaults(`gemini-2\.5-pro`, 1_048_576, 65_536, true, true, standard...),
	defaults(`gemini-2\.5-(?:flash|flash-lite)`, 1_048_576, 65_536, true, true, off, low, medium, high),
	defaults(`gemini-2\.0-flash-thinking`, 1_048_576, 65_536, true, false, high),
	defaults(`gemini-2\.0`, 1_048_576, 8_192, true, true),

	// https://api-docs.deepseek.com/quick_start/pricing/
	defaults(`deepseek-(?:v4(?:\.[0-9]+)?-flash|flash)`, 1_048_576, 393_216, true, true, off, low, high, maximum),
	defaults(`deepseek-v4(?:\.[0-9]+)?-pro`, 1_048_576, 393_216, false, true, off, low, high, maximum),
	defaults(`deepseek-v3\.2-speciale`, 128_000, 0, false, false, high),
	defaults(`deepseek-v3\.[12]`, 128_000, 64_000, false, true, switchable...),
	defaults(`deepseek-reasoner`, 128_000, 64_000, false, true, high),
	defaults(`deepseek-r1-distill`, 32_768, 0, false, false, high),
	defaults(`deepseek-r1`, 128_000, 0, false, false, high),
	defaults(`deepseek-(?:chat|v3)`, 128_000, 8_192, false, true),

	// https://www.alibabacloud.com/help/en/model-studio/models
	// https://qwen.readthedocs.io/en/latest/getting_started/concepts.html
	defaults(`qwen-?3\.[56]`, 262_144, 0, true, true, switchable...),
	defaults(`qwen-?3-vl`, 262_144, 0, true, true, switchable...),
	defaults(`qwen-?3-coder`, 262_144, 0, false, true),
	defaults(`qwen-?3-.*instruct-2507`, 262_144, 0, false, true),
	defaults(`qwen-?3-.*thinking-2507`, 262_144, 0, false, true, high),
	defaults(`qwen-?3`, 32_768, 0, false, true, switchable...),
	defaults(`qwen-?2\.5-vl`, 32_768, 8_192, true, true),
	defaults(`qwen-?2\.5`, 32_768, 8_192, false, true),
	defaults(`qwen-(?:plus|turbo|flash)`, 1_000_000, 0, false, true, switchable...),
	defaults(`qwen-max`, 32_768, 0, false, true),
	defaults(`qwen-vl-(?:max|plus)`, 131_072, 0, true, true),
	defaults(`qwq`, 131_072, 0, false, true, high),

	// https://platform.kimi.ai/docs/models
	defaults(`kimi-k3(?:\.[0-9]+)?`, 1_048_576, 0, true, true, switchable...),
	defaults(`kimi-k2\.[5-9]`, 262_144, 0, true, true, switchable...),
	defaults(`kimi-k2-thinking`, 262_144, 0, false, true, high),
	defaults(`kimi-k2`, 262_144, 0, false, true),
	defaults(`moonshot-v1-128k-vision`, 131_072, 0, true, false),
	defaults(`moonshot-v1-32k-vision`, 32_768, 0, true, false),
	defaults(`moonshot-v1-8k-vision`, 8_192, 0, true, false),
	defaults(`moonshot-v1-128k`, 131_072, 0, false, true),
	defaults(`moonshot-v1-32k`, 32_768, 0, false, true),
	defaults(`moonshot-v1-8k`, 8_192, 0, false, true),
	defaults(`kimi-vl`, 128_000, 0, true, false),

	// https://docs.bigmodel.cn/cn/guide/models/text/glm-5
	defaults(`glm-(?:4\.[567]v|5(?:\.[0-9]+)?v)`, 128_000, 0, true, true, switchable...),
	defaults(`glm-(?:5(?:\.[0-9]+)?|4\.[67])`, 200_000, 128_000, false, true, switchable...),
	defaults(`glm-4\.5`, 128_000, 96_000, false, true, switchable...),
	defaults(`glm-4v`, 128_000, 0, true, false),
	defaults(`glm-4`, 128_000, 0, false, true),

	// https://www.llama.com/models/llama-4/
	defaults(`llama-?4-scout`, 10_485_760, 0, true, true),
	defaults(`llama-?4`, 1_048_576, 0, true, true),
	defaults(`llama-?3\.2-(?:11b|90b|vision)`, 128_000, 0, true, false),
	defaults(`llama-?3\.[123]`, 128_000, 0, false, true),
	defaults(`llama-?3`, 8_192, 0, false, false),

	// https://docs.mistral.ai/resources/known-limitations
	defaults(`mistral-large-4`, 256_000, 0, true, true, standard...),
	defaults(`mistral-small-(?:4|2603|latest)|mistral-medium-3[.-]5`, 256_000, 0, true, true, switchable...),
	defaults(`mistral-large-(?:3|2512)`, 256_000, 0, true, true),
	defaults(`magistral`, 128_000, 0, true, true, high),
	defaults(`pixtral|mistral-small-(?:3|250[136])|mistral-medium-3(?:\.[0-9]+)?`, 128_000, 0, true, true),
	defaults(`mistral-(?:large|small|medium)`, 128_000, 0, false, true),
	defaults(`devstral`, 256_000, 0, false, true),
	defaults(`codestral`, 256_000, 0, false, true),
	defaults(`mistral-nemo|ministral`, 128_000, 0, false, true),
}

var (
	effortSuffix    = regexp.MustCompile(`/(?:none|off|minimal|low|medium|high|xhigh|max|ultra|persistent)$`)
	separator       = regexp.MustCompile(`[\s_]+`)
	claudeFamily    = regexp.MustCompile(`^(claude)-(opus|sonnet|haiku|fable)-([345])\.([0-9]+)`)
	claudeOld       = regexp.MustCompile(`^claude-3\.([57])`)
	claudeReversed  = regexp.MustCompile(`^claude-4(?:[.-]([0-9]+))?-(opus|sonnet|haiku)`)
	bedrock         = regexp.MustCompile(`^(?:(?:us|eu|apac|global)\.)?(?:anthropic|meta|mistral|deepseek|qwen|moonshot|openai|zhipu)\.`)
	specialized     = regexp.MustCompile(`(?:^|-)(?:embed(?:ding)?|rerank(?:er)?|tts|asr|whisper|audio|realtime|transcribe|moderation|ocr|base|guard|live|robotics)(?:[-.]|$)`)
	imageGeneration = regexp.MustCompile(`^(?:gpt-image|chatgpt-image|dall-e|imagen|nano-banana)(?:-|$)|^gemini-.*(?:image|nano-banana)(?:-|$)`)
)

// NormalizeID accepts common ACP, Ollama, Bedrock, gateway and display IDs.
// The canonical ID is for lookup only. Send the original ID to the provider.
func NormalizeID(presetID, modelID string) string {
	id := strings.ToLower(strings.TrimSpace(modelID))
	id = effortSuffix.ReplaceAllString(id, "")
	id = strings.TrimSpace(strings.TrimSuffix(id, "[1m]"))
	if slash := strings.LastIndexByte(id, '/'); slash >= 0 {
		id = id[slash+1:]
	}
	id, _, _ = strings.Cut(id, ":")
	id = bedrock.ReplaceAllString(id, "")
	id = separator.ReplaceAllString(id, "-")
	if strings.HasPrefix(id, "gemini-claude-") {
		id = strings.TrimPrefix(id, "gemini-")
	}
	preset := strings.ToLower(strings.TrimSpace(presetID))
	switch {
	case (preset == "anthropic" || preset == "cli-claude") && startsWithAny(id, "opus-", "sonnet-", "haiku-", "fable-"):
		id = "claude-" + id
	case (preset == "google" || preset == "gemini" || preset == "cli-gemini") && startsWithAny(id, "2.", "3.", "3-"):
		id = "gemini-" + id
	case preset == "deepseek" && startsWithAny(id, "r1", "v3", "v4"):
		id = "deepseek-" + id
	case (preset == "moonshot" || preset == "kimi") && startsWithAny(id, "k2", "k3"):
		id = "kimi-" + id
	}
	id = claudeFamily.ReplaceAllString(id, "${1}-${2}-${3}-${4}")
	id = claudeOld.ReplaceAllString(id, "claude-3-${1}")
	if matched := claudeReversed.FindStringSubmatchIndex(id); matched != nil {
		version := ""
		if matched[2] >= 0 {
			version = "-" + id[matched[2]:matched[3]]
		}
		id = "claude-" + id[matched[4]:matched[5]] + "-4" + version + id[matched[1]:]
	}
	return id
}

func startsWithAny(value string, prefixes ...string) bool {
	return slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(value, prefix) })
}

// Lookup returns independent defaults for the specified model. Unknown IDs
// return zero capabilities so a user or provider catalog can supply limits.
func Lookup(presetID, modelID string) Capabilities {
	id := NormalizeID(presetID, modelID)
	if imageGeneration.MatchString(id) {
		return Capabilities{Vision: startsWithAny(id, "gemini-", "gpt-image", "chatgpt-image", "nano-banana")}
	}
	if specialized.MatchString(id) {
		return Capabilities{}
	}
	for _, entry := range catalog {
		if entry.match.MatchString(id) {
			caps := Merge(entry.caps, Overrides{})
			path := strings.ToLower(strings.TrimSpace(modelID))
			path = strings.TrimSpace(effortSuffix.ReplaceAllString(path, ""))
			if strings.HasPrefix(id, "claude-") && strings.HasSuffix(path, "[1m]") && caps.ContextWindow > 0 {
				caps.ContextWindow = 1_000_000
			}
			return caps
		}
	}
	return Capabilities{}
}

// Merge applies only explicitly set overrides and returns an independent value.
func Merge(base Capabilities, overrides Overrides) Capabilities {
	if overrides.ContextWindow != nil {
		base.ContextWindow = *overrides.ContextWindow
	}
	if overrides.MaxOutputTokens != nil {
		base.MaxOutputTokens = *overrides.MaxOutputTokens
	}
	if overrides.Vision != nil {
		base.Vision = *overrides.Vision
	}
	if overrides.Tools != nil {
		base.Tools = *overrides.Tools
	}
	if overrides.Reasoning != nil {
		base.Reasoning = *overrides.Reasoning
	}
	if overrides.ThinkingLevels != nil {
		base.ThinkingLevels = *overrides.ThinkingLevels
		if overrides.Reasoning == nil && len(base.ThinkingLevels) > 0 {
			base.Reasoning = true
		}
	}
	if base.Reasoning {
		base.ThinkingLevels = slices.Clone(base.ThinkingLevels)
	} else {
		base.ThinkingLevels = nil
	}
	return base
}
