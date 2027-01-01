// Surface: Native assistant, Responses API, approvals and the desktop SQLite store.
package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
)

func TestPersonalMemory(t *testing.T) {
	t.Run("user updates a preference in a video and gets it in a new home chat after restarting", func(t *testing.T) {
		// Given a user correcting a durable preference in a video chat.
		dir := t.TempDir()
		s := agentFor(t, Config{DataDir: dir})
		ctx := t.Context()
		th, err := s.CreateThread(ctx, "video", "Movie")
		noError(t, err)
		script(t, s, []action{
			{"remember", `{"category":"viewing","key":"genre","content":"喜欢恐怖片"}`},
			{"remember", `{"category":"Viewing","key":"Genre","content":"喜欢硬科幻"}`},
			{"remember", `{"category":"viewing","key":"genre","content":"喜欢硬科幻"}`},
			{"recall", `{"query":"科幻片推荐"}`},
		}, nil)
		run := complete(t, s, SendRequest{ThreadID: th.ID, Text: "我以前喜欢恐怖片，现在改成喜欢硬科幻，记住了吗？", MediaContext: &videoFixture{}}, nil)
		// When the model saves, updates and reads the preference within this turn.
		msg, err := s.Store.GetMessage(ctx, run.MessageID)
		noError(t, err)
		var results []string
		for _, part := range msg.Parts {
			if part.Type == harness.PartToolResult {
				results = append(results, stringify(part.Output))
			}
		}
		if len(results) != 4 || !strings.Contains(results[0], "created") || !strings.Contains(results[1], "updated") || !strings.Contains(results[2], "unchanged") || !strings.Contains(results[3], "喜欢硬科幻") || strings.Contains(results[3], "喜欢恐怖片") {
			t.Fatalf("preference update not reflected in results %q", results)
		}
		noError(t, s.Close())
		// Then only the current preference reaches a fresh chat automatically.
		s = agentFor(t, Config{DataDir: dir})
		th, err = s.CreateThread(ctx, "beeplayer:home", "Recommendations")
		noError(t, err)
		script(t, s, nil, func(_ int, body string) {
			if !strings.Contains(body, "喜欢硬科幻") || strings.Contains(body, "喜欢恐怖片") {
				t.Error("missing or stale preference")
			}
		})
		run = complete(t, s, SendRequest{ThreadID: th.ID, Text: "晚上看什么？"}, nil)
		msg, err = s.Store.GetMessage(ctx, run.MessageID)
		noError(t, err)
		user, err := s.Store.GetMessage(ctx, msg.ParentID)
		noError(t, err)
		if user.Text != "晚上看什么？" || strings.Contains(stringify(user), "喜欢硬科幻") {
			t.Error("injected memory retained in user message")
		}
	})

	t.Run("user approves a search of other conversations and only visible messages are shared", func(t *testing.T) {
		// Given another chat with a superseded answer, a tool response and an attachment.
		s := agentFor(t, Config{})
		ctx := t.Context()
		old, err := s.CreateThread(ctx, "video", "Old chat")
		noError(t, err)
		for _, m := range []harness.Message{
			{ID: "1", Role: "user", Text: "片单", Parts: []harness.Part{{Type: harness.PartText, Text: "片单"}, {Type: harness.PartFile, FilePath: "/tmp/星际-private"}}},
			{ID: "2", ParentID: "1", Role: "assistant", Text: "星际隐藏分支"},
			{ID: "3", ParentID: "1", Role: "assistant", Text: "星际迷航", Thinking: "星际思考", Parts: []harness.Part{{Type: harness.PartToolResult, Output: "星际工具"}, {Type: harness.PartText, Text: "星际迷航"}}},
		} {
			m.ThreadID = old.ID
			noError(t, s.Store.PutMessage(ctx, m))
		}
		noError(t, s.Store.SetLeafID(ctx, old.ID, "3"))
		current, err := s.CreateThread(ctx, "beeplayer:home", "Look up")
		noError(t, err)
		script(t, s, []action{{"search_conversations", `{"query":"星际"}`}, {"search_history", `{"query":"星际"}`}}, nil)
		// When the user explicitly approves searching other conversations.
		approved := false
		run := complete(t, s, SendRequest{ThreadID: current.ID, Text: "查找其他会话中的星际电影"}, func(e harness.Event) {
			if e.Type == "approval.requested" {
				if e.Approval.ToolName != "search_conversations" || e.Approval.GrantKey != "" {
					t.Fatalf("unexpected approval %v", e.Approval)
				}
				approved = true
				noError(t, s.ResolveApproval(e.Approval.ID, harness.ApprovalDecision{Action: harness.ApprovalAllow}))
			}
		})
		// Then the cross-chat results and the current chat's search stay separate.
		msg, err := s.Store.GetMessage(ctx, run.MessageID)
		noError(t, err)
		results := map[string]string{}
		for _, part := range msg.Parts {
			if part.Type == harness.PartToolResult {
				results[part.ToolName] = stringify(part.Output)
			}
		}
		got := results["search_conversations"]
		if !approved || !strings.Contains(got, "星际迷航") || !strings.Contains(results["search_history"], "星际电影") || strings.Contains(results["search_history"], "星际迷航") {
			t.Fatalf("unexpected search results %v", results)
		}
		for _, excluded := range []string{"星际-private", "星际隐藏分支", "星际思考", "星际工具", "星际电影"} {
			if strings.Contains(got, excluded) {
				t.Fatalf("leaked %s", excluded)
			}
		}
	})
}

func TestPersonalMemoryPrivacy(t *testing.T) {
	t.Run("user switches memory off during approval and keeps saved entries private across a restart", func(t *testing.T) {
		// Given a saved preference and a request to save another one in Ask mode.
		ctx := t.Context()
		dir := t.TempDir()
		s := agentFor(t, Config{DataDir: dir})
		th, err := s.CreateThread(ctx, "beeplayer:home", "Preferences")
		noError(t, err)
		_, err = s.SaveMemory(ctx, harness.Memory{Category: "subtitle", Key: "languages", Content: "双语偏好51"})
		noError(t, err)
		noError(t, s.SetThreadPermissionMode(ctx, th.ID, harness.PermissionModeAsk))
		script(t, s, []action{{"remember", `{"category":"interaction","key":"language","content":"简体中文"}`}}, nil)
		// When the switch is turned off before an approval arrives.
		run := complete(t, s, SendRequest{ThreadID: th.ID, Text: "我习惯阅读简体中文"}, func(e harness.Event) {
			if e.Type == "approval.requested" {
				noError(t, s.SetMemoryEnabled(ctx, false))
				noError(t, s.ResolveApproval(e.Approval.ID, harness.ApprovalDecision{Action: harness.ApprovalAllow}))
			}
		})
		if len(run.Tools) != 1 || run.Tools[0].Status != harness.ToolDenied {
			t.Fatalf("unexpected result %+v", run.Tools)
		}
		noError(t, s.Close())
		// Then the next request sees neither saved preferences nor memory tools.
		s = agentFor(t, Config{DataDir: dir})
		script(t, s, nil, func(_ int, body string) {
			var request struct{ Tools []struct{ Name string } }
			if json.Unmarshal([]byte(body), &request) != nil {
				t.Error("invalid request")
			}
			for _, tool := range request.Tools {
				switch tool.Name {
				case "remember", "forget", "recall", "search_conversations":
					t.Errorf("disabled tool offered %q", tool.Name)
				}
			}
			if strings.Contains(body, "双语偏好51") {
				t.Error("preference still sent to provider")
			}
		})
		complete(t, s, SendRequest{ThreadID: th.ID, Text: "你好"}, nil)
		saved, err := s.ListMemories(ctx)
		noError(t, err)
		if len(saved) != 1 || saved[0].Content != "双语偏好51" {
			t.Fatalf("unexpected retained memories %+v", saved)
		}
	})
	t.Run("user can decline a cross-chat search and remove one exact memory by approving its deletion", func(t *testing.T) {
		// Given two saved preferences that can be distinguished by category and ID.
		ctx := t.Context()
		s := agentFor(t, Config{})
		th, err := s.CreateThread(ctx, "beeplayer:home", "Retract")
		noError(t, err)
		old, err := s.SaveMemory(ctx, harness.Memory{Category: "personal", Key: "project", Content: "极地光影课"})
		noError(t, err)
		keep, err := s.SaveMemory(ctx, harness.Memory{Category: "interaction", Key: "style", Content: "回答简洁"})
		noError(t, err)
		script(t, s, []action{
			{"recall", `{"category":"PERSONAL","limit":1}`},
			{"search_conversations", `{"query":"极地"}`},
			{"forget", stringify(object{"id": old.ID})},
		}, nil)
		// When the user denies the search and confirms forgetting only the project.
		run := complete(t, s, SendRequest{ThreadID: th.ID, Text: "找出我的项目名称并忘掉", Locale: "zh-Hans"}, func(e harness.Event) {
			if e.Type != "approval.requested" {
				return
			}
			d := harness.ApprovalDecision{Action: harness.ApprovalDeny}
			if e.Approval.ToolName == "search_conversations" && !strings.Contains(e.Approval.Reason, "当前模型") {
				t.Errorf("missing disclosure of where results go: %s", e.Approval.Reason)
			}
			if e.Approval.ToolName == "forget" {
				if !strings.Contains(e.Approval.Reason, "project") || strings.Contains(e.Approval.Reason, old.Content) {
					t.Errorf("the confirmation should identify the topic without copying the private fact into the reason: %s", e.Approval.Reason)
				}
				d.Action = harness.ApprovalAllow
			}
			noError(t, s.ResolveApproval(e.Approval.ID, d))
		})
		if len(run.Tools) != 3 || run.Tools[1].Status != harness.ToolDenied {
			t.Fatalf("approval missing: %+v", run.Tools)
		}
		msg, err := s.Store.GetMessage(ctx, run.MessageID)
		noError(t, err)
		var recalled, deleted string
		for _, p := range msg.Parts {
			if p.Type != harness.PartToolResult {
				continue
			}
			if p.ToolName == "recall" {
				recalled = stringify(p.Output)
			}
			if p.ToolName == "forget" {
				deleted = stringify(p.Output)
			}
		}
		if !strings.Contains(recalled, old.ID) || strings.Contains(recalled, keep.ID) || !strings.Contains(deleted, "deleted") {
			t.Fatal(recalled, deleted)
		}
		// Then the same chat no longer replays old search results or the deleted fact.
		saved, err := s.ListMemories(ctx)
		noError(t, err)
		if len(saved) != 1 || saved[0].ID != keep.ID {
			t.Fatal(saved)
		}
		var callID string
		for _, p := range msg.Parts {
			if p.Type == harness.PartToolResult && p.ToolName == "recall" {
				callID = p.ToolCallID
			}
		}
		script(t, s, []action{
			{"read_history", stringify(object{"messageId": msg.ID})},
			{"read_history", stringify(object{"messageId": msg.ID, "toolCallId": callID})},
		}, func(_ int, body string) {
			if strings.Contains(body, "极地光影课") || !strings.Contains(body, "回答简洁") {
				t.Error("removed or retained information replayed incorrectly")
			}
		})
		complete(t, s, SendRequest{ThreadID: th.ID, Text: "帮我回想项目名称"}, nil)
	})
	t.Run("user gets relevant Chinese facts even when standing preferences exceed the context allowance", func(t *testing.T) {
		// Given an older matching memory and unrelated private information.
		s := agentFor(t, Config{})
		ctx := t.Context()
		th, err := s.CreateThread(ctx, "beeplayer:home", "Recommendations")
		noError(t, err)
		for _, m := range []harness.Memory{
			{Category: "personal", Key: "field", Content: "天文观测课60"},
			{Category: "other", Key: "people", Content: "北极熊俱乐部"},
		} {
			_, err = s.SaveMemory(ctx, m)
			noError(t, err)
		}
		for i := 0; i < 25; i++ {
			_, err = s.SaveMemory(ctx, harness.Memory{Category: "recommendation", Key: fmt.Sprint("decade-", i), Content: "unrelated-era-" + strings.Repeat("档", 150)})
			noError(t, err)
		}
		// When the user asks about astronomy.
		script(t, s, nil, func(_ int, body string) {
			// Then the matching fact and only a bounded number of background preferences are sent.
			n := strings.Count(body, "unrelated-era-")
			if n == 0 || n > 6 || !strings.Contains(body, "天文观测课60") || strings.Contains(body, "北极熊俱乐部") {
				t.Errorf("unexpected facts or %d oversized preferences", n)
			}
		})
		complete(t, s, SendRequest{ThreadID: th.ID, Text: "帮我推荐天文纪录片"}, nil)
	})
}

func TestPersonalMemoryACP(t *testing.T) {
	t.Run("user changes the subtitle preference in another window and continues the CLI chat", func(t *testing.T) {
		// Given a persistent CLI conversation with a saved subtitle preference.
		dir := t.TempDir()
		exe, err := os.Executable()
		noError(t, err)
		s := agentFor(t, Config{DataDir: dir, CLIBinaryPath: exe, Host: acpcli.Host{Home: dir}})
		ctx := t.Context()
		noError(t, s.SaveProvider(ctx, harness.ProviderConfig{ID: "cli-gemini", Kind: harness.ProviderACPCLI, CLICommand: exe, Enabled: true}, ""))
		th, err := s.CreateThread(ctx, "beeplayer:home", "Subtitles")
		noError(t, err)
		m, err := s.SaveMemory(ctx, harness.Memory{Category: "subtitle", Key: "layout", Content: "dual-language subtitles"})
		noError(t, err)
		// When the user asks on a new session, a resumed session and after deletion.
		for _, want := range []string{"dual", "dual", "unknown"} {
			if want == "unknown" {
				noError(t, s.DeleteMemory(ctx, m.ID))
			}
			run := complete(t, s, SendRequest{ThreadID: th.ID, Text: "What subtitle layout do I prefer?"}, nil)
			msg, err := s.Store.GetMessage(ctx, run.MessageID)
			noError(t, err)
			// Then the CLI gets the current preference and no stale value after deletion.
			if msg.Text != want {
				t.Fatalf("got %q, want %q", msg.Text, want)
			}
		}
	})
}
