// Adapted from Alma composer_state.go and turns/{native_toolsearch,runner}.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package harness

import (
	"context"
	"encoding/json"
	"io/fs"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
	"github.com/nexmoe/BeePlayer/internal/harness/mcp"
	"github.com/nexmoe/BeePlayer/internal/harness/shared"
)

var cmpSkillToken = regexp.MustCompile(`<([^>\n]+)>`)
var cmpHiddenCtx = regexp.MustCompile(`(?s)<appshot\b[^>]*>.*?</appshot>|<picked-element\b[^>]*>.*?</picked-element>`)
var explicitSkill = regexp.MustCompile(`(?:^|[[:space:]])\$([[:alnum:]_.-]+)`)

func (t *turn) addAttachments(ctx context.Context, user *Message) error {
	for _, file := range t.req.Files {
		path := filepath.Clean(file.Path)
		if !filepath.IsAbs(path) || t.clean(path) != path {
			return fs.ErrInvalid
		}
		stat, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !stat.Mode().IsRegular() {
			return fs.ErrInvalid
		}
		mt := mime.TypeByExtension(filepath.Ext(path))
		if mt == "" {
			mt = "application/octet-stream"
		}
		user.Parts = append(user.Parts, Part{Type: PartFile, Text: filepath.Base(path), MediaType: mt, FilePath: path})
	}
	selected, err := t.s.SelectedSkills(ctx, user.Text)
	if err == nil && len(selected) > 0 {
		user.Parts[0].SlashSelectedSkills = selected
	}
	return err
}

// SelectedSkills resolves both BeePlayer's $name and Alma's <name> tokens.
func (s *Service) SelectedSkills(ctx context.Context, raw string) ([]shared.SelectedSkill, error) {
	var selected []shared.SelectedSkill
	text := cmpHiddenCtx.ReplaceAllString(raw, "")
	tokens := append(explicitSkill.FindAllStringSubmatch(text, -1), cmpSkillToken.FindAllStringSubmatch(text, -1)...)
	if len(tokens) == 0 {
		return nil, nil
	}
	prefs, err := s.ListSkillPrefs(ctx)
	if err != nil {
		return nil, err
	}
	skip := map[string]bool{}
	for _, p := range prefs {
		skip[p.SkillName] = !p.Enabled
	}
	skills := s.ListSkills()
	for _, token := range tokens {
		token[1] = strings.TrimSpace(token[1])
		for _, sk := range skills {
			if sk.Error != "" || skip[sk.Name] || !strings.EqualFold(token[1], sk.Name) && token[1] != sk.ID {
				continue
			}
			selected = append(selected, shared.SelectedSkill{Name: sk.Name, ID: sk.ID})
			skip[sk.Name] = true
			break
		}
	}
	return selected, nil
}

// Keep the registry intact for execution and permission checks. Only widen
// the schemas sent to the model after discovery, scoped to this turn.
func (t *turn) deferTools() {
	active := map[string]bool{"ToolSearch": true}
	var deferred []Tool
	var hasExplicitlyDeferred bool
	guide := beePlayerToolGuide(t.tools)
	for _, tool := range t.tools {
		if tool.Name == "ToolSearch" || tool.Name == "CallMCPTool" {
			return
		}
		server, name, remote := mcp.ParseToolName(tool.Name)
		eagerMCP := server == BeePlayerMCPServerID && (strings.Contains(guide, tool.Name+":") || name == "beeplayer_status")
		if tool.DeferLoading || remote && !eagerMCP {
			hasExplicitlyDeferred = hasExplicitlyDeferred || tool.DeferLoading
			deferred = append(deferred, tool)
		} else {
			active[tool.Name] = true
		}
	}
	if len(deferred) < 4 && !hasExplicitlyDeferred {
		return
	}
	t.activeTools = active
	if t.cfg.Kind == ProviderACPCLI {
		active["CallMCPTool"] = true
		// ACP clients cache server/tool lists. Send discovered schemas through
		// ToolSearch and resolve the real name before running the normal checks.
		t.tools = append(t.tools, Tool{ToolDef: ToolDef{Name: "CallMCPTool", Description: "Call a tool discovered by ToolSearch in this turn. Use the exact returned name and an arguments object matching its schema.", Parameters: json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"},"arguments":{"type":"object"}},"required":["name","arguments"]}`)}})
	}
	t.tools = append(t.tools, t.toolSearch(deferred))
}

func (t *turn) prepareRequest(o *ai.StreamTextOptions, progress *streamProgress) {
	prev := o.PrepareStep
	o.PrepareStep = func(step ai.PrepareStepOptions) (*ai.PrepareStepResult, error) {
		out := &ai.PrepareStepResult{}
		if t.activeTools != nil {
			t.mu.Lock()
			if n := len(step.Steps); n > 0 {
				catalog := make(map[string]bool, len(t.tools))
				for _, tool := range t.tools {
					catalog[tool.Name] = true
				}
				loaded := deferredToolsCalled(step.Steps[n-1].ToolCalls(), catalog, func(name string) bool { return t.activeTools[name] })
				for _, d := range loaded {
					t.activeTools[d.name] = true
				}
				if messages, ok := noteDeferredToolsLoaded(step.Messages, loaded); ok {
					step.Messages = messages
				}
			}
			for _, tool := range t.tools {
				if t.activeTools[tool.Name] {
					out.ActiveTools = append(out.ActiveTools, tool.Name)
				}
			}
			t.mu.Unlock()
		}
		if progress.steps > 0 {
			var err error
			step.Messages, err = t.compactStep(step.Messages, out.ActiveTools, progress)
			if err != nil {
				return nil, err
			}
			if t.cfg.Kind != ProviderACPCLI {
				out.Model = t.recoverStep(step.Model)
			}
		}
		if prev != nil {
			ps, err := prev(step)
			if err != nil {
				return nil, err
			}
			if ps != nil {
				if ps.Messages == nil {
					ps.Messages = step.Messages
				}
				ps.ActiveTools = out.ActiveTools
				if ps.Model == nil {
					ps.Model = out.Model
				}
				out = ps
			}
		}
		if out.Messages == nil {
			out.Messages = step.Messages
		}
		progress.request = out.Messages
		if progress.steps == 0 {
			progress.prefixLen = len(out.Messages)
		}
		return out, nil
	}
}

// deferredCall is a call to a catalog tool this turn left out, by call id.
type deferredCall struct{ id, name string }

// deferredToolsCalled is activeToolSet.ts deferredToolsCalled: the last
// step's invalid calls (the SDK's NoSuchToolError) to tools of the catalog
// that are not active. Such a call is as good as a ToolSearch for that tool.
func deferredToolsCalled(calls []ai.StreamPart, catalog map[string]bool, active func(string) bool) []deferredCall {
	var out []deferredCall
	for _, call := range calls {
		if !call.Invalid || call.ToolCallID == "" {
			continue
		}
		name := call.ToolName
		switch e := call.Error.(type) {
		case *ai.NoSuchToolError:
			name = e.ToolName
		case *ai.InvalidToolInputError:
			name = e.ToolName
		}
		if !catalog[name] || active(name) {
			continue
		}
		replaced := false
		for i := range out { // a Map: a repeated id keeps its first place
			if out[i].id == call.ToolCallID {
				out[i].name, replaced = name, true
			}
		}
		if !replaced {
			out = append(out, deferredCall{call.ToolCallID, name})
		}
	}
	return out
}

// noteDeferredToolsLoaded is activeToolSet.ts noteDeferredToolsLoaded: the
// tool-error results of those calls, reworded so the model calls the tool
// again rather than reading "unavailable" as final.
func noteDeferredToolsLoaded(msgs []ai.ModelMessage, loaded []deferredCall) ([]ai.ModelMessage, bool) {
	if len(loaded) == 0 {
		return msgs, false
	}
	nameOf := func(id string) string {
		for _, l := range loaded {
			if l.id == id {
				return l.name
			}
		}
		return ""
	}
	var out []ai.ModelMessage
	for i, m := range msgs {
		if m.Role != "tool" || !m.HasParts() {
			continue
		}
		var parts []ai.ModelPart
		for j, part := range m.Parts {
			name := ""
			if part.ToolCallID != "" {
				name = nameOf(part.ToolCallID)
			}
			if part.Type != "tool-result" || name == "" {
				continue
			}
			if parts == nil {
				parts = append([]ai.ModelPart{}, m.Parts...)
			}
			parts[j].Output = &provider.ToolResultOutput{Type: "error-text", Value: "Tool '" + name + "' was not loaded yet; it is loaded now. Call it again with the same input."}
		}
		if parts == nil {
			continue
		}
		if out == nil {
			out = append([]ai.ModelMessage{}, msgs...)
		}
		m.Parts = parts
		out[i] = m
	}
	if out == nil {
		return msgs, false
	}
	return out, true
}
