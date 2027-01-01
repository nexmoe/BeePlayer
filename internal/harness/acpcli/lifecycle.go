// Adapted from Alma acpsession/{g_compactguard,spawn,manager}.go (53ed35a2f).
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package acpcli

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
)

// ContextUsage belongs to one ACP session. It is not the cumulative cost
// of all requests made by the CLI while fulfilling a prompt.
type ContextUsage struct {
	Used    int
	Window  int
	Command string
	Known   bool
}

type sessionState struct {
	done         <-chan struct{}
	inPrompt     bool
	background   map[string]*BackgroundTask
	agy          *agySubagents
	parents      map[string]string
	mu           sync.Mutex
	usage        ContextUsage
	claude       bool
	guard        *TurnGuard
	results      *SideChannel
	onCompaction func(CompactionKind)
}

func (a *agent) usage() ContextUsage {
	a.state.mu.Lock()
	defer a.state.mu.Unlock()
	return a.state.usage
}

func (s *Session) Usage() ContextUsage { return s.agent.usage() }

// Only accept the main session's activity. Loading history and background
// tasks can emit usage updates for an old prompt or a child session.
func (a *agent) observe(n *jsjson.Object) *jsjson.Object {
	sid := n.GetString("sessionId")
	if live := a.model.SessionID(); live != "" && sid != "" && sid != live {
		return nil
	}
	raw, _ := n.Get("update")
	u, _ := raw.(*jsjson.Object)
	if u == nil {
		return n
	}
	state := &a.state
	switch u.GetString("sessionUpdate") {
	case "agent_message_chunk":
		content, _ := u.Get("content")
		block, _ := content.(*jsjson.Object)
		if block != nil && block.GetString("type") == "text" {
			status := CompactionStatusOf(map[string]any{"sessionUpdate": "agent_message_chunk", "content": block.ToMap()})
			if status != nil {
				state.mu.Lock()
				changed := state.onCompaction
				state.mu.Unlock()
				if changed != nil {
					changed(status.Kind)
				}
				if IsCompactionStatusOnly(status) {
					return nil
				}
				block.Set("text", "\n\n"+status.Text)
			}
		}
	case "available_commands_update":
		items, _ := u.Get("availableCommands")
		var commands []AvailableCommand
		if json.Unmarshal([]byte(jsjson.MarshalString(items)), &commands) == nil {
			state.mu.Lock()
			state.usage.Command = CompactCommand(state.claude, commands)
			state.mu.Unlock()
		}
	case "tool_call", "tool_call_update":
		if state.backgroundUpdate(u) {
			return nil
		}
		active, _, ok := a.model.InflightPrompt()
		if !ok || sid != "" && active != sid {
			return n
		}
		id, status := u.GetString("toolCallId"), u.GetString("status")
		if state.agy != nil {
			if state.agy.fold(plainJSON(n).(map[string]any)) {
				return nil
			}
			state.mu.Lock()
			parent := state.parents[id]
			state.mu.Unlock()
			if parent != "" {
				u.Set("parentToolCallId", parent)
			}
		}
		if (status == "" || status == "in_progress") && u.GetString("sessionUpdate") == "tool_call_update" && u.GetString("title") == "" {
			v := u.ToMap()
			if raw, ok := v["_meta"]; ok {
				v["_meta"] = plainJSON(raw)
			}
			if IsProgressTick(v) {
				// Preserve the parent even when the pulse is the first notification.
				a.model.RememberToolParent(u)
				return nil
			}
		}
		if status == "failed" {
			if text, ok := ToolErrorText(plainJSON(u)); ok {
				u.Set("rawOutput", []any{jsjson.Obj("type", "content", "content", jsjson.Obj("type", "text", "text", text))})
			}
		}
		// updates.go: a missing status is incremental, never terminal.
		if status == "completed" || status == "failed" {
			output, _ := u.Get("rawOutput")
			if output == nil {
				output, _ = u.Get("content")
			}
			state.results.Record(id, SideChannelResult{Output: output, IsError: status == "failed"})
		} else if u.GetString("sessionUpdate") == "tool_call" {
			state.results.Delete(id)
		}
	case "usage_update":
		active, _, ok := a.model.InflightPrompt()
		if !ok || sid != "" && active != sid {
			return n
		}
		update := u.ToMap()
		if used, ok := UsedOf(update); ok {
			state.mu.Lock()
			state.usage.Known, state.usage.Used = true, used
			if size, valid := ReportedWindowFromSessionUpdate(update, state.claude); valid {
				state.usage.Window = size
			}
			state.mu.Unlock()
		}
	}
	return n
}

func (a *agent) guarded(ctx context.Context, sid string, run func() (*jsjson.Object, error)) (*jsjson.Object, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.state.results.Clear()
	a.state.mu.Lock()
	a.state.inPrompt = true
	a.state.mu.Unlock()
	defer func() {
		a.state.mu.Lock()
		a.state.inPrompt = false
		for _, task := range a.state.background {
			task.detached = true
		}
		a.state.mu.Unlock()
	}()
	v, err := a.state.guard.Prompt(ctx, sid, func(id string) {
		if conn := a.model.Connection(); conn != nil {
			_ = conn.Cancel(jsjson.Obj("sessionId", id))
		}
	}, func() (any, error) {
		result, err := run()
		if agy := a.state.agy; agy != nil {
			agy.EndTurn(err == nil && ctx.Err() == nil && result.GetString("stopReason") == "end_turn")
			a.state.mu.Lock()
			clear(a.state.parents)
			a.state.mu.Unlock()
		}
		return result, err
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	reply, _ := v.(*jsjson.Object)
	return reply, err
}

// SettleTool fills a missing stream result from a terminal session/update.
// The per-prompt store is cleared before /compact, the next prompt and release.
func (s *Session) SettleTool(id, state string, output any) Settled {
	if side, ok := s.agent.state.results.Get(id); ok {
		return SettleUnfinishedToolPart(state, output, &side)
	}
	return SettleUnfinishedToolPart(state, output, nil)
}

func (a *agent) compactFirst(ctx context.Context, cmd string) error {
	if cmd != "/compact" && cmd != "/compress" {
		return errors.New("invalid ACP compaction command")
	}
	sid := a.model.SessionID()
	// Never forward the maintenance reply into the user's assistant stream.
	reply, err := a.guarded(ctx, sid, func() (*jsjson.Object, error) { return a.model.PromptText(sid, cmd) })
	if err != nil {
		return err
	}
	if reason := reply.GetString("stopReason"); reason != "" && reason != "end_turn" {
		return errors.New("ACP compaction did not finish")
	}
	return nil
}

func (u ContextUsage) due(opt TurnOptions) bool {
	window := opt.WindowOverride
	if window <= 0 {
		window = u.Window
	}
	if window <= 0 {
		window = opt.Window
	}
	return u.Known && window >= 1000 && window <= ImplausibleWindow && CompactDue(u.Used, window)
}

// WithSystem binds the prompt after history preparation, before session/new.
func WithSystem(ctx context.Context, system string) context.Context {
	opt, _ := ctx.Value(turnKey{}).(TurnOptions)
	opt.System = system
	return WithTurnOptions(ctx, opt)
}

func plainJSON(v any) any {
	var raw any
	if json.Unmarshal([]byte(jsjson.MarshalString(v)), &raw) != nil {
		return nil
	}
	return raw
}
func (s *Session) OnCompaction(fn func(CompactionKind)) {
	state := &s.agent.state
	state.mu.Lock()
	state.onCompaction = fn
	state.mu.Unlock()
}
