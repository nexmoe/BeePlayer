// Adapted from Alma server-go/internal/acpsession/replaybudget.go (53ed35a2f).
// Copyright (c) 2025-2026 yetone. MIT license, see ../modelcaps/LICENSE.alma.
package acpcli

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
	"github.com/nexmoe/BeePlayer/internal/harness/compaction"
)

const (
	replayDefaultWindow = 200_000
	replayPartCharCap   = 8_000
	replayAgyBytes      = 160_000
	replayAgyMinHistory = 16_000
	// Codex validates the flattened prompt separately from its token window.
	replayCodexChars = 1_048_576
)

// ReplayResult describes the outgoing copy only. The original messages
// remain available for the UI, read_history and future checkpoints.
type ReplayResult struct {
	Messages        []ai.ModelMessage
	Changed         bool
	EstimatedTokens int
}

// PrepareReplay reserves three quarters of the model's window for the
// new ACP session's tools and answer. Older parts are clipped first, then
// whole turns are dropped from the front. The recent user input, system
// instructions, and saved conversation are kept intact.
func PrepareReplay(messages []ai.ModelMessage, window int, cliID, command string) ReplayResult {
	unchanged := ReplayResult{Messages: messages}
	if window <= 0 {
		window = replayDefaultWindow
	}
	lastUser := -1
	for i, m := range slices.Backward(messages) {
		if m.Role == "user" {
			lastUser = i
			break
		}
	}
	if lastUser < 0 {
		return unchanged
	}
	firstHistory := 0
	budget := replaySize{tokens: window / 4, units: math.MaxInt}
	// Antigravity counts bytes, Codex counts characters. Both limits
	// include leading system instructions, including any checkpoint.
	length := func(s string) int { return len(s) }
	if cliID == "cli-codex" {
		budget.units = replayCodexChars
		length = utf8.RuneCountInString
	}
	systemBytes := 0
	for firstHistory < lastUser && messages[firstHistory].Role == "system" {
		systemBytes += len(messages[firstHistory].Content)
		firstHistory++
	}
	if cliID == "cli-agy" || isAgyAdapter(command) {
		budget.units = systemBytes + max(replayAgyMinHistory, replayAgyBytes-systemBytes)
	}
	measure := func(m ai.ModelMessage) replaySize { return measureReplay(m, length) }
	sizes := make([]replaySize, len(messages))
	total := replaySize{}
	for i, m := range messages {
		sizes[i] = measure(m)
		total = total.add(sizes[i])
	}
	if total.fits(budget) {
		return unchanged
	}
	clipped := slices.Clone(messages)
	didClip := false
	for i := firstHistory; i < len(messages); i++ {
		if i == lastUser {
			continue
		}
		if message, changed := clipReplayMessage(messages[i]); changed {
			didClip = true
			clipped[i] = message
			total = total.sub(sizes[i])
			sizes[i] = measure(message)
			total = total.add(sizes[i])
		}
	}
	if total.fits(budget) {
		return ReplayResult{Messages: clipped, Changed: true, EstimatedTokens: total.tokens}
	}

	kept, start := replaySize{}, lastUser
	for i, size := range sizes {
		if i < firstHistory || i >= lastUser {
			kept = kept.add(size)
		}
	}
	// Reserve enough space for the longest possible omission notice up front.
	kept = kept.add(measure(replayOmission(len(messages))))
	estimated := kept.tokens
	for i := lastUser - 1; i >= firstHistory; i-- {
		kept = kept.add(sizes[i])
		if !kept.fits(budget) {
			break
		}
		if clipped[i].Role == "user" {
			start = i
			estimated = kept.tokens
		}
	}
	if start == firstHistory {
		if !didClip {
			return unchanged
		}
		return ReplayResult{Messages: clipped, Changed: true, EstimatedTokens: total.tokens}
	}
	out := slices.Concat(clipped[:firstHistory], []ai.ModelMessage{replayOmission(start - firstHistory)}, clipped[start:])
	return ReplayResult{Messages: out, Changed: true, EstimatedTokens: estimated}
}

func isAgyAdapter(command string) bool {
	parts := strings.FieldsFunc(command, func(r rune) bool { return r == '/' || r == '\\' })
	if len(parts) == 0 {
		return false
	}
	base := strings.ToLower(parts[len(parts)-1])
	for _, ext := range []string{".exe", ".cmd", ".bat", ".ps1"} {
		base = strings.TrimSuffix(base, ext)
	}
	return base == "agy" || base == "agy-acp"
}

type replaySize struct{ tokens, units int }

func (r replaySize) fits(budget replaySize) bool {
	return r.tokens <= budget.tokens && r.units <= budget.units
}
func (r replaySize) add(s replaySize) replaySize {
	return replaySize{r.tokens + s.tokens, r.units + s.units}
}
func (r replaySize) sub(s replaySize) replaySize {
	return replaySize{r.tokens - s.tokens, r.units - s.units}
}

func measureReplay(m ai.ModelMessage, length func(string) int) replaySize {
	if !m.HasParts() {
		return replaySize{compaction.EstimateTokens(m.Content) + 4, length(m.Content) + 16}
	}
	n := 16
	for _, part := range m.Parts {
		switch part.Type {
		case "text", "reasoning":
			n += length(part.Text)
		case "tool-call":
			n += length(part.ToolName) + length(jsjson.MarshalString(part.Input)) + 16
		case "tool-result":
			n += length(jsjson.MarshalString(part.Output))
		case "file", "image":
			// ACP sends attachments as separate blocks, outside flattened text.
		default:
			n += length(jsjson.MarshalString(part))
		}
	}
	return replaySize{compaction.EstimateTokens(jsjson.MarshalString(m.Parts)) + 4, n}
}

func replayOmission(count int) ai.ModelMessage {
	return ai.UserMessage("[The " + strconv.Itoa(count) + " earliest messages of this conversation were left out to fit the context window.]")
}

func clipReplayMessage(m ai.ModelMessage) (ai.ModelMessage, bool) {
	if !m.HasParts() {
		clipped := clipReplayText(m.Content)
		changed := clipped != m.Content
		m.Content = clipped
		return m, changed
	}
	var parts []ai.ModelPart
	for i, part := range m.Parts {
		next, changed := clipReplayPart(part, m.Role)
		if changed {
			if parts == nil {
				parts = slices.Clone(m.Parts)
			}
			parts[i] = next
		}
	}
	if parts == nil {
		return m, false
	}
	m.Parts = parts
	return m, true
}

func clipReplayPart(part ai.ModelPart, role string) (ai.ModelPart, bool) {
	switch part.Type {
	case "text", "reasoning":
		clipped := clipReplayText(part.Text)
		changed := clipped != part.Text
		part.Text = clipped
		return part, changed
	case "tool-call":
		input := jsjson.MarshalString(part.Input)
		if clipped := clipReplayText(input); clipped != input {
			part.Input = map[string]any{"truncated": clipped}
			return part, true
		}
	case "tool-result":
		output := jsjson.MarshalString(part.Output)
		if clipped := clipReplayText(output); clipped != output {
			part.Output = &provider.ToolResultOutput{Type: "text", Value: clipped}
			return part, true
		}
	case "file", "image":
		if role != "tool" {
			mediaType := part.MediaType
			if mediaType == "" {
				mediaType = "file"
			}
			return ai.TextPart("[" + mediaType + " attachment left out of this replay]"), true
		}
	}
	return part, false
}

// Reuse Alma's 70/30 head-and-tail split and its UTF-16 budgeting, with
// clipping boundaries between Unicode characters.
func clipReplayText(text string) string {
	if len(text) <= replayPartCharCap {
		return text
	}
	units := utf16.Encode([]rune(text))
	if len(units) <= replayPartCharCap {
		return text
	}
	head := replayPartCharCap * 7 / 10
	tail := len(units) - (replayPartCharCap - head)
	if utf16.IsSurrogate(rune(units[head-1])) && units[head-1] <= 0xdbff {
		head--
	}
	if units[tail] >= 0xdc00 && units[tail] <= 0xdfff {
		tail++
	}
	return string(utf16.Decode(units[:head])) + "\n…[" + strconv.Itoa(tail-head) + " characters left out]…\n" + string(utf16.Decode(units[tail:]))
}
