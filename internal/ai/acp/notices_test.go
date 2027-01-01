// Ported from github.com/yetone/alma/server-go/ai (MIT License).

package acp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
)

func promptTextsFromObj(t *testing.T, p *jsjson.Object) []string {
	t.Helper()
	arr, _ := mustGet(p, "prompt").([]any)
	var out []string
	for _, item := range arr {
		o, ok := item.(*jsjson.Object)
		if !ok {
			continue
		}
		if o.GetString("type") == "text" {
			out = append(out, o.GetString("text"))
		}
	}
	return out
}

func TestReusedSessionPrependsUnseenPendingNotices(t *testing.T) {
	a := newFakeAgent()
	m := NewModel("", "", Settings{Command: "fake", Spawn: a.spawn(t), PersistSession: true})
	defer m.ForceCleanup()

	ctx := context.Background()

	// Turn 1 (fresh session): full history already contains pn-init, so
	// SetPendingNotices must NOT duplicate it, and must mark pn-init delivered.
	m.SetPendingNotices([]PendingNotice{{ID: "t--pn-init", Text: "[Background update]\n\ninit notice"}})
	p1 := provider.Prompt{
		{Role: provider.RoleAssistant, Content: []provider.Part{{Type: provider.PartText, Text: "init notice"}}},
		{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "turn 1"}}},
	}
	res1, err := m.DoStream(ctx, provider.CallOptions{Prompt: p1})
	if err != nil {
		t.Fatal(err)
	}
	collect(t, res1)

	got1 := promptTextsFromObj(t, a.params(MethodSessionPrompt))
	if len(got1) != 2 || got1[0] != "Assistant: init notice" || got1[1] != "turn 1" {
		t.Fatalf("turn 1 fresh replay duplicated notice: %q", got1)
	}

	// Turn 2 (reused session): two pn-* notices arrived while idle.
	// pn-init (already seen) must be skipped; pn-1 and pn-2 must be prepended before "turn 2".
	m.SetPendingNotices([]PendingNotice{
		{ID: "t--pn-init", Text: "[Background update]\n\ninit notice"},
		{ID: "t--pn-1", Text: "[Background update]\n\nHerdr task A finished"},
		{ID: "t--pn-2", Text: "[Background update]\n\nHerdr task B finished"},
	})
	p2 := provider.Prompt{
		{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "turn 1"}}},
		{Role: provider.RoleAssistant, Content: []provider.Part{{Type: provider.PartText, Text: "dispatched"}}},
		{Role: provider.RoleAssistant, Content: []provider.Part{{Type: provider.PartText, Text: "Herdr task A finished"}}},
		{Role: provider.RoleAssistant, Content: []provider.Part{{Type: provider.PartText, Text: "Herdr task B finished"}}},
		{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "turn 2"}}},
	}
	res2, err := m.DoStream(ctx, provider.CallOptions{Prompt: p2})
	if err != nil {
		t.Fatal(err)
	}
	collect(t, res2)

	got2 := promptTextsFromObj(t, a.params(MethodSessionPrompt))
	want2 := []string{"[Background update]\n\nHerdr task A finished", "[Background update]\n\nHerdr task B finished", "turn 2"}
	if len(got2) != len(want2) || got2[0] != want2[0] || got2[1] != want2[1] || got2[2] != want2[2] {
		t.Fatalf("turn 2 reused prompt = %q, want %q", got2, want2)
	}

	// Turn 3 (reused session, same IDs re-queued): deduplicated, sends only "turn 3".
	m.SetPendingNotices([]PendingNotice{
		{ID: "t--pn-1", Text: "[Background update]\n\nHerdr task A finished"},
	})
	p3 := append(p2,
		provider.Message{Role: provider.RoleAssistant, Content: []provider.Part{{Type: provider.PartText, Text: "ack"}}},
		provider.Message{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "turn 3"}}},
	)
	res3, err := m.DoStream(ctx, provider.CallOptions{Prompt: p3})
	if err != nil {
		t.Fatal(err)
	}
	collect(t, res3)

	got3 := promptTextsFromObj(t, a.params(MethodSessionPrompt))
	if len(got3) != 1 || got3[0] != "turn 3" {
		t.Fatalf("turn 3 should not resend delivered notice: %q", got3)
	}
}

func TestResumedSessionPrependsPendingNotices(t *testing.T) {
	a := newFakeAgent()
	a.initResult = jsjson.Obj(
		"protocolVersion", 1,
		"agentCapabilities", jsjson.Obj("sessionCapabilities", jsjson.Obj("resume", jsjson.Obj())),
	)
	m := NewModel("", "", Settings{Command: "fake", Spawn: a.spawn(t), PersistSession: true, ResumeSessionID: "sess-old"})
	defer m.ForceCleanup()

	m.SetPendingNotices([]PendingNotice{
		{ID: "t--pn-reaped", Text: "[Background update]\n\nTask finished while reaped"},
	})
	p := provider.Prompt{
		{Role: provider.RoleUser, Content: []provider.Part{{Type: provider.PartText, Text: "check result"}}},
	}
	res, err := m.DoStream(context.Background(), provider.CallOptions{Prompt: p})
	if err != nil {
		t.Fatal(err)
	}
	collect(t, res)

	got := promptTextsFromObj(t, a.params(MethodSessionPrompt))
	if len(got) != 2 || got[0] != "[Background update]\n\nTask finished while reaped" || got[1] != "check result" {
		t.Fatalf("resumed session prompt = %q", got)
	}
}

func TestVendorStatusNotifications(t *testing.T) {
	var logged []string
	SetLogf(func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) })
	defer SetLogf(nil)
	var delivered []string
	m := NewModel("", "", Settings{})
	m.SetExtNotificationHandler(func(_ context.Context, method string, _ any) error {
		delivered = append(delivered, method)
		if method == "_broken" {
			return errors.New("malformed payload")
		}
		return MethodNotFound(method)
	})
	client := m.newClient()
	conn := &Connection{
		onReq: func(ctx context.Context, method string, params any) (any, error) {
			return client.ExtMethod(ctx, method, params)
		},
		onNote: func(ctx context.Context, method string, params any) error {
			return client.ExtNotification(ctx, method, params)
		},
	}
	quiet := []string{"_auth/status_update", "auth/status_update", "quota/status_update", "custom/status_update", "_another"}
	for _, method := range quiet {
		conn.process(jsjson.Obj("jsonrpc", "2.0", "method", method), 64)
	}
	if !slices.Equal(delivered, quiet) || len(logged) != 0 {
		t.Fatalf("notifications delivered = %q, logs = %q", delivered, logged)
	}
	conn.process(jsjson.Obj("jsonrpc", "2.0", "method", "unknown/notification"), 64)
	conn.process(jsjson.Obj("jsonrpc", "2.0", "method", "_broken"), 64)
	if len(logged) != 2 || !strings.Contains(logged[0], "-32601") || !strings.Contains(logged[1], "_broken") || strings.Contains(logged[1], "malformed payload") {
		t.Fatalf("unexpected notification logs: %q", logged)
	}
	if _, err := conn.callRequest("_auth/status_update", nil); err == nil || err.Code != -32601 {
		t.Fatalf("unknown extension request = %v", err)
	}
}
