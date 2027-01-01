// Adapted from Alma acpsession/updates.go. A Task launch is a tool
// acknowledgement. The child may send its real result after end_turn.
package acpcli

import "github.com/nexmoe/BeePlayer/internal/ai/jsjson"

type BackgroundTask struct {
	result    chan SideChannelResult
	owner     *sessionState
	id        string
	detached  bool
	delivered bool
	taskID    string
}

func (b *BackgroundTask) TaskID() string {
	b.owner.mu.Lock()
	defer b.owner.mu.Unlock()
	return b.taskID
}

func (b *BackgroundTask) Done() <-chan struct{}            { return b.owner.done }
func (b *BackgroundTask) Result() <-chan SideChannelResult { return b.result }
func (b *BackgroundTask) Close() {
	b.owner.mu.Lock()
	defer b.owner.mu.Unlock()
	if b.owner.background[b.id] == b {
		delete(b.owner.background, b.id)
		close(b.result)
	}
}
func (s *Session) Background(id string, launch bool) *BackgroundTask {
	st := &s.agent.state
	st.mu.Lock()
	defer st.mu.Unlock()
	if launch {
		st.launch(id)
	}
	return st.background[id]
}
func (s *sessionState) launch(id string) {
	if s.background == nil {
		s.background = map[string]*BackgroundTask{}
	}
	if s.background[id] == nil && id != "" && len(s.background) < maxSideChannelResults {
		s.background[id] = &BackgroundTask{result: make(chan SideChannelResult, 1), owner: s, id: id, detached: !s.inPrompt}
	}
}
func (s *sessionState) backgroundUpdate(u *jsjson.Object) bool {
	id := u.GetString("toolCallId")
	if id == "" {
		return false
	}
	status := u.GetString("status")
	meta, _ := u.Get("_meta")
	var async bool
	var key string
	if meta != nil {
		response := dig(plainJSON(meta), "claudeCode", "toolResponse")
		async = dig(response, "isAsync") == true || dig(response, "status") == "async_launched"
		if async {
			for _, field := range []string{"taskId", "task_id", "agentId", "agent_id"} {
				if key, _ = dig(response, field).(string); key != "" {
					break
				}
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.background[id]
	if b != nil && b.detached && u.GetString("sessionUpdate") == "tool_call" && (status == "" || status == "in_progress" || status == "pending") {
		delete(s.background, id)
		close(b.result)
		b = nil
	}
	if async && status != "failed" {
		if s.inPrompt {
			s.launch(id)
		}
		if task := s.background[id]; task != nil && key != "" {
			task.taskID = key
		}
		return b != nil && b.detached
	}
	if b == nil || status != "completed" && status != "failed" {
		return false
	}
	// During the prompt, the normal stream still owns this call.
	if !b.detached {
		delete(s.background, id)
		return false
	}
	// A fast result may arrive before the SDK has even handed the launch
	// to the turn. Leave it queued until the consumer releases this ID.
	if b.delivered {
		return true
	}
	b.delivered = true
	out, _ := u.Get("rawOutput")
	if out == nil {
		out, _ = u.Get("content")
	}
	if status == "failed" {
		out, _ = ToolErrorText(plainJSON(u))
	}
	b.result <- SideChannelResult{Output: out, IsError: status == "failed"}
	return true
}
