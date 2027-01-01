package acpcli

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
)

func TestDetachedTaskNotifications(t *testing.T) {
	st := sessionState{inPrompt: true}
	update := func() *jsjson.Object {
		return jsjson.Obj("sessionUpdate", "tool_call_update", "toolCallId", "job", "status", "completed", "rawOutput", "ready")
	}
	launch := update()
	launch.Set("_meta", jsjson.Obj("claudeCode", jsjson.Obj("toolResponse", jsjson.Obj("isAsync", true))))
	if st.backgroundUpdate(launch) {
		t.Fatal("swallowed first launch")
	}
	task := st.background["job"]
	st.inPrompt = false
	task.detached = true
	if !st.backgroundUpdate(launch) || len(task.Result()) != 0 {
		t.Fatal("duplicate launch settled the task")
	}
	if !st.backgroundUpdate(update()) || !st.backgroundUpdate(update()) {
		t.Fatal("result escaped to another prompt")
	}
	if len(task.Result()) != 1 || (<-task.Result()).Output != "ready" {
		t.Fatal("missing result")
	}
	task.Close()
	if len(st.background) != 0 {
		t.Fatal("task retained")
	}
}
