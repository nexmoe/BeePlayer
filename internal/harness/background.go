// Adapted from Alma acpsession/updates.go and desktop-native/internal/app/tk_task.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
)

// BackgroundLaunchGrace matches Alma's tkAsyncLaunchGrace. It applies to
// unconfirmed launches, never to the lifetime of the task.
const BackgroundLaunchGrace = 2 * time.Minute

// The main prompt can finish while a Task is still running. Keep the
// transcript reader's offset, without retaining the turn's prompt or tools.
func (t *turn) followBackgroundTasks() {
	s := t.s
	for id, task := range t.backgroundTasks {
		if s.closed || t.run.Status != RunCompleted {
			task.Close()
			continue
		}
		mid := t.msg.ID
		reader := t.subagents[id]
		secrets := t.secrets
		s.wg.Go(func() {
			defer task.Close()
			// Only the initial transcript lookup has a grace period. A quiet
			// task can still deliver its real result later in this session.
			start := time.Now()
			var offset int64
			var poll <-chan time.Time
			if reader != nil {
				tick := time.NewTicker(700 * time.Millisecond)
				defer tick.Stop()
				poll = tick.C
			}
			for {
				var terminal *acpcli.SideChannelResult
				select {
				case <-s.background.Done():
					return
				case <-task.Done():
					return
				case result, ok := <-task.Result():
					if !ok {
						return
					}
					terminal = &result
				case <-poll:
					if !reader.Located() && time.Since(start) > BackgroundLaunchGrace {
						poll = nil
						continue
					}
				}
				var more []Part
				if reader != nil {
					for _, block := range reader.Read(0) {
						more = append(more, Part{Type: PartKind(block.Type), Text: RedactSecrets(block.Text, secrets), State: "done", ParentToolCallID: id})
					}
					if terminal == nil && reader.FinishedSince(&offset) {
						terminal = &acpcli.SideChannelResult{Output: "completed"}
					}
				}
				if terminal != nil {
					data, err := json.Marshal(terminal.Output)
					if err != nil {
						return
					}
					var clean any
					if decodeJSON(RedactSecrets(string(data), secrets), &clean) != nil {
						return
					}
					terminal.Output = scrubImagePayload(clean)
				}
				if terminal == nil && len(more) == 0 {
					continue
				}
				if !s.updateTask(s.background, mid, id, more, terminal) || terminal != nil {
					return
				}
			}
		})
	}
}

// A late result may belong to a different branch or an earlier run. Update
// exactly that row, never its active path or the current run.
func (s *Service) updateTask(ctx context.Context, mid, id string, more []Part, terminal *acpcli.SideChannelResult) bool {
	patch := &ThreadPatch{Background: true}
	err := s.Store.db.TransactionFunc(ctx, func(tx *sqlite.Tx) error {
		m, err := one(messages.decode(tx.Query(messages.selectSQL("WHERE id=?"), mid)))
		if err != nil {
			return err
		}
		r, err := one(runs.decode(tx.Query(runs.selectSQL("WHERE id=?"), m.RunID)))
		if err != nil {
			return err
		}
		if r.MessageID != mid || r.ThreadID != m.ThreadID || r.Status == RunRunning {
			return errors.New("task owner changed")
		}
		found := false
		for i := range r.Tools {
			tool := &r.Tools[i]
			if tool.ID != id || tool.Status != ToolBackground {
				continue
			}
			found = true
			if terminal == nil {
				break
			}
			tool.Status = ToolCompleted
			if terminal.IsError {
				tool.Status = ToolError
				tool.ErrorText = chunkError(terminal.Output).Error()
			}
			for j := range m.Parts {
				pt := &m.Parts[j]
				if pt.ToolCallID != id {
					continue
				}
				switch pt.Type {
				case PartToolCall:
					pt.State = string(tool.Status)
				case PartToolResult:
					pt.Output = terminal.Output
					pt.State = "output-available"
					if terminal.IsError {
						pt.State = "output-error"
					}
				default:
					continue
				}
				pt.IsError = terminal.IsError
				pt.ErrorText = tool.ErrorText
			}
			break
		}
		if !found {
			return errors.New("task already settled")
		}
		m.Parts = append(m.Parts, more...)
		if err := putMessage(tx, m, m.Parts); err != nil {
			return err
		}
		if terminal != nil {
			if err := putRun(tx, r); err != nil {
				return err
			}
		}
		rows, err := tx.Query("UPDATE agent_threads SET seq=seq+1 WHERE id=? RETURNING seq", m.ThreadID)
		if err != nil {
			return err
		}
		if len(rows.Values) != 1 {
			return errors.New("missing task thread")
		}
		patch.Seq = rows.Values[0][0].(int64)
		patch.ThreadID = m.ThreadID
		patch.Messages = []Message{m}
		patch.Run = &r
		return nil
	})
	if err != nil {
		return false
	}
	s.Events.publish(Event{Type: "thread.patch", ThreadID: patch.ThreadID, RunID: patch.Run.ID, Patch: patch})
	return true
}

func taskID(v any) string {
	obj, _ := v.(map[string]any)
	for _, k := range []string{"task_id", "taskId", "agentId", "agent_id"} {
		if id, ok := obj[k].(string); ok && id != "" {
			return id
		}
	}
	return ""
}

// Some Claude adapters report completion through TaskOutput in a later turn.
func (t *turn) taskOutput(p Part) {
	if t.cfg.Kind != ProviderACPCLI || !strings.EqualFold(p.ToolName, "TaskOutput") {
		return
	}
	key := taskID(p.Input)
	if key == "" {
		key = taskID(p.Output)
	}
	out, _ := p.Output.(map[string]any)
	if nested, ok := out["task"].(map[string]any); ok {
		out = nested
	}
	status, _ := out["status"].(string)
	if key == "" {
		key = taskID(out)
	}
	if key == "" || !tkTerminalTaskStatus(status) {
		return
	}
	result := &acpcli.SideChannelResult{Output: p.Output, IsError: status != "completed"}
	path := append(SelectedBranchMessages(&t.thread), t.msg)
	for i := len(path) - 1; i >= 0; i-- {
		m := path[i]
		for _, part := range m.Parts {
			if part.Type != PartToolResult || part.State != string(ToolBackground) || (part.BackgroundTaskID != key && taskID(part.Output) != key && part.ToolCallID != key) {
				continue
			}
			if m.ID != t.msg.ID {
				if t.s.updateTask(t.ctx, m.ID, part.ToolCallID, nil, result) && t.session != nil {
					if task := t.session.Background(part.ToolCallID, false); task != nil && task.TaskID() == key {
						task.Close()
					}
				}
				return
			}
			if task := t.backgroundTasks[part.ToolCallID]; task != nil {
				task.Close()
				delete(t.backgroundTasks, part.ToolCallID)
			}
			var err error
			if result.IsError {
				err = chunkError(p.Output)
			}
			t.result(part.ToolCallID, part.ToolName, ToolOutput{JSON: p.Output}, err)
			return
		}
	}
}
