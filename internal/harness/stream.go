package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/acp"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
	"github.com/nexmoe/BeePlayer/internal/harness/mcp"
)

func (t *turn) safeValue(v any) any {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out any
	if decodeJSON(t.clean(string(b)), &out) != nil {
		return nil
	}
	return scrubImagePayload(out)
}
func (t *turn) callPart(id string) *Part {
	for i := len(t.msg.Parts) - 1; i >= 0; i-- {
		p := &t.msg.Parts[i]
		if p.Type == PartToolCall && p.ToolCallID == id {
			return p
		}
	}
	return nil
}
func (t *turn) toolStatus(id string, status ToolCallStatus, reason string) {
	for i := len(t.run.Tools) - 1; i >= 0; i-- {
		if t.run.Tools[i].ID == id {
			t.run.Tools[i].Status = status
			t.run.Tools[i].ErrorText = reason
			return
		}
	}
}
func unwrapToolCall(name string, input any) (string, any) {
	if name == acp.AgentDynamicToolName {
		var nested struct {
			ToolName string
			Args     any
		}
		if json.Unmarshal([]byte(jsonText(input)), &nested) == nil && nested.ToolName != "" {
			return nested.ToolName, nested.Args
		}
	}
	return name, input
}

func isBeePlayerProxyTool(name string, input any) bool {
	name = strings.ToLower(name)
	if strings.HasPrefix(name, "beeplayer:") || strings.HasPrefix(name, "mcp__beeplayer__") {
		return true
	}
	var args map[string]any
	return json.Unmarshal([]byte(jsonText(input)), &args) == nil && args["server"] == "beeplayer"
}

func (t *turn) call(id, name string, input any, meta provider.ProviderMetadata) {
	name, input = unwrapToolCall(name, input)
	t.recordCall(id, name, input, meta)
}

func (t *turn) recordCall(id, name string, input any, meta provider.ProviderMetadata) {
	name = t.clean(name)
	if t.callPart(id) != nil {
		return
	}
	now := time.Now().UTC()
	p := Part{Type: PartToolCall, ToolCallID: id, ToolName: name, State: "input-available", Input: t.safeValue(input), Timestamp: &now}
	if meta != nil {
		p.ProviderMetadata, _ = json.Marshal(t.safeValue(meta))
	}
	p.MCPServer, p.MCPTool, _ = mcp.ParseToolName(name)
	if name == "Skill" {
		if args, ok := p.Input.(map[string]any); ok {
			p.SkillName, _ = args["name"].(string)
		}
	}
	t.msg.Parts = append(t.msg.Parts, p)
	t.run.Tools = append(t.run.Tools, ToolCall{ID: id, Name: name, Status: ToolRunning})
	t.flush()
}
func (t *turn) result(id, name string, out ToolOutput, err error) {
	now := time.Now().UTC()
	p := Part{Type: PartToolResult, ToolCallID: id, ToolName: name, State: "output-available", Timestamp: &now, ArtifactIDs: out.ArtifactIDs}
	status := ToolCompleted
	if err != nil {
		status = ToolError
		p.ErrorText = t.clean(err.Error())
		p.State, p.IsError, p.Output = "output-error", true, p.ErrorText
		if errors.Is(err, ErrDenied) || strings.Contains(p.ErrorText, "denied by policy") {
			status = ToolDenied
		}
	} else {
		p.Output = t.safeValue(out.value())
	}
	if call := t.callPart(id); call != nil {
		p.ToolName, p.MCPServer, p.MCPTool, p.SkillName = call.ToolName, call.MCPServer, call.MCPTool, call.SkillName
		p.Input = call.Input
		call.State = string(status)
		call.ErrorText = p.ErrorText
	}
	t.toolStatus(id, status, p.ErrorText)
	t.msg.Parts = append(t.msg.Parts, p)
	for _, artifactID := range out.ArtifactIDs {
		if a, err := t.s.GetArtifact(t.ctx, artifactID); err == nil && a.ThreadID == t.thread.ID {
			file := artifactPart(a)
			file.ToolCallID = id
			t.msg.Parts = append(t.msg.Parts, file)
		}
	}
	t.flush()
}

func (t *turn) stopThinking() {
	if !t.thinkingSince.IsZero() {
		t.msg.ThinkingMs += max(1, time.Since(t.thinkingSince).Milliseconds())
		t.thinkingSince = time.Time{}
	}
}
func (t *turn) output() {
	if t.firstOutput.IsZero() {
		t.firstOutput = time.Now()
		t.run.Usage.TTFTMs = max(1, t.firstOutput.Sub(t.run.CreatedAt).Milliseconds())
	}
}

// Provider streams can interleave reasoning blocks, tool calls and text.
// Builders keep delta appends linear while prior snapshots remain immutable.
type textBlock struct {
	index   int
	text    strings.Builder
	warning transportWarningFilter
}

const transportWarning = "Warning: Falling back from WebSockets to HTTPS transport."

type transportWarningPhase uint8

const (
	matchWarningPrefix transportWarningPhase = iota
	skipWarningLine
	skipWarningBlankLine
	keepReplyText
)

type transportWarningFilter struct {
	phase   transportWarningPhase
	pending string
}

// Hold a possible prefix until it matches or diverges. Once matched, discard
// the rest of the warning line and its optional blank separator.
func (f *transportWarningFilter) text(delta string, end bool) string {
	delta, f.pending = f.pending+delta, ""
	switch f.phase {
	case matchWarningPrefix:
		if !strings.HasPrefix(delta, transportWarning) {
			if !end && strings.HasPrefix(transportWarning, delta) {
				f.pending = delta
				return ""
			}
			f.phase = keepReplyText
			return delta
		}
		f.phase = skipWarningLine
		fallthrough
	case skipWarningLine:
		var found bool
		if _, delta, found = strings.Cut(delta, "\n"); !found {
			return ""
		}
		f.phase = skipWarningBlankLine
		fallthrough
	case skipWarningBlankLine:
		if !end && (delta == "" || delta == "\r") {
			f.pending = delta
			return ""
		}
		// Consume just one separator, even when the reply starts with a newline.
		if rest, ok := strings.CutPrefix(delta, "\r\n"); ok {
			delta = rest
		} else {
			delta = strings.TrimPrefix(delta, "\n")
		}
		f.phase = keepReplyText
	}
	return delta
}

func (t *turn) appendDelta(block *textBlock, kind PartKind, text string) {
	if text == "" {
		return
	}
	t.output()
	block.text.WriteString(text)
	t.msg.Parts[block.index].Text = block.text.String()
	if kind == PartText {
		t.text.WriteString(text)
		t.msg.Text = t.text.String()
	} else {
		t.thinking.WriteString(text)
		t.msg.Thinking = t.thinking.String()
	}
}

// An ACP turn can finish without a text-end frame.
func (t *turn) finishACPText() {
	for _, block := range t.blocks {
		if block.warning.pending != "" {
			t.appendDelta(block, PartText, block.warning.text("", true))
		}
	}
}

func (t *turn) delta(c ai.StreamPart, kind PartKind) {
	if t.blocks == nil {
		t.blocks = make(map[string]*textBlock)
	}
	key := string(kind) + ":" + c.ID
	block := t.blocks[key]
	if block == nil || strings.HasSuffix(c.Type, "-start") {
		block = &textBlock{index: len(t.msg.Parts)}
		t.blocks[key] = block
		t.msg.Parts = append(t.msg.Parts, Part{Type: kind})
	}
	p := &t.msg.Parts[block.index]
	if c.ProviderMetadata != nil {
		// Metadata on the closing frame carries Anthropic signatures and
		// encrypted Responses reasoning, even if that frame has no text.
		p.ProviderMetadata, _ = json.Marshal(t.safeValue(c.ProviderMetadata))
	}
	end := strings.HasSuffix(c.Type, "-end")
	if kind == PartText && t.cfg.Kind == ProviderACPCLI {
		c.Text = block.warning.text(c.Text, end)
	}
	t.appendDelta(block, kind, c.Text)
	if end {
		delete(t.blocks, key)
	}
	t.schedule()
}
func count(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}
func chunkError(v any) error {
	if err, ok := v.(error); ok {
		return err
	}
	return fmt.Errorf("%v", v)
}
func (t *turn) chunk(c ai.StreamPart) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.touch()
	if c.ToolCallID != "" {
		c.ToolCallID = t.clean(c.ToolCallID)
	}
	switch c.Type {
	case "start-step":
		t.finishACPText()
		clear(t.blocks)
		t.msg.Parts = append(t.msg.Parts, Part{Type: PartStepStart})
		t.flush()
	case "reasoning-start", "reasoning-delta", "reasoning-end":
		if t.thinkingSince.IsZero() {
			t.thinkingSince = time.Now()
		}
		t.delta(c, PartReasoning)
		if c.Type == "reasoning-end" {
			t.stopThinking()
		}
	case "text-start", "text-delta", "text-end":
		t.stopThinking()
		t.delta(c, PartText)
	case "tool-call":
		name, input := unwrapToolCall(c.ToolName, c.Input)
		if t.cfg.Kind == ProviderACPCLI {
			if t.ignoredTools[c.ToolCallID] || isBeePlayerProxyTool(name, input) {
				if t.ignoredTools == nil {
					t.ignoredTools = make(map[string]bool)
				}
				t.ignoredTools[c.ToolCallID] = true
				return
			}
		}
		t.output()
		t.stopThinking()
		t.recordCall(c.ToolCallID, name, input, c.ProviderMetadata)
		if c.Invalid {
			t.result(c.ToolCallID, c.ToolName, ToolOutput{}, chunkError(c.Error))
		}
	case "tool-result", "tool-error":
		if c.Preliminary || t.ignoredTools[c.ToolCallID] {
			return
		}
		out, ok := c.Output.(ToolOutput)
		if !ok {
			out.JSON = c.Output
		}
		var err error
		if c.Type == "tool-error" {
			err = chunkError(c.Error)
		}
		t.result(c.ToolCallID, c.ToolName, out, err)
	case "file":
		if c.File != nil && isImageType(c.File.MediaType) {
			a, err := t.s.saveImage(t.ctx, t.thread.ID, t.msg.RunID, "generated", c.File.MediaType, c.File.Bytes(), 0)
			if err != nil {
				t.cancel(err)
				return
			}
			t.msg.Parts = append(t.msg.Parts, artifactPart(a))
			t.flush()
		}
	case "finish-step":
		if c.FinishReason == "error" && t.streamErr == nil {
			t.streamErr = errors.New("model reported an error")
		}
		if u := c.Usage; u != nil {
			t.run.Usage.InputTokens += count(u.InputTokens)
			t.run.Usage.OutputTokens += count(u.OutputTokens)
			t.run.Usage.CachedInputTokens += count(u.InputTokenDetails.CacheReadTokens)
			t.run.Usage.ReasoningTokens += count(u.OutputTokenDetails.ReasoningTokens)
		}
		t.flush()
	case "error":
		if t.streamErr == nil {
			t.streamErr = chunkError(c.Error)
		}
	}
}
