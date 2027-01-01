// Surface: BeePlayer, external MCP, native tools and a CLI sharing a conversation.
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
	"github.com/nexmoe/BeePlayer/internal/harness/mcp"
)

func TestThreadPermissionMode(t *testing.T) {
	// Given a running turn and a previously remembered grant for exports.
	s := openRunner(t, Config{})
	tr := newChunkTestTurn(t, s, ProviderACPCLI)
	id := tr.thread.ID
	s.active[id] = tr
	defer delete(s.active, id)
	check(t, s.Store.PutToolGrant(t.Context(), ToolGrant{ThreadID: id, GrantKey: "export", Action: ApprovalAllow}))
	var prompts []ApprovalRequest
	s.Approvals.OnPending = func(req ApprovalRequest) {
		prompts = append(prompts, req)
		check(t, s.ResolveApproval(req.ID, ApprovalDecision{Action: ApprovalDeny}))
	}
	native := Tool{ToolDef: ToolDef{Name: "export"}, RequiresApproval: AlwaysAsk("export", "Export?"),
		Execute: func(context.Context, ToolContext, json.RawMessage) (ToolOutput, error) {
			return ToolOutput{Text: "exported"}, nil
		}}
	// When the user changes modes, the next permission checks all use that choice.
	for i, tc := range []struct {
		mode                                string
		query, write, external, export, cli bool
	}{
		{"auto", true, false, false, true, false},
		{"bypass", true, true, true, true, true},
		{"ask", false, false, false, false, false},
		{"auto", true, false, false, false, false},
	} {
		check(t, s.SetThreadPermissionMode(t.Context(), id, tc.mode))
		verify := func(tool string, allowed, want bool, before int) {
			t.Helper()
			if allowed != want || (len(prompts) == before) != want {
				t.Fatalf("%s %s allowed=%t, prompts=%d", tc.mode, tool, allowed, len(prompts)-before)
			}
			if tc.mode == "ask" && prompts[before].GrantKey != "" {
				t.Fatalf("Ask exposed a persistent grant for %s", tool)
			}
		}
		for _, call := range []struct {
			server, tool string
			want         bool
		}{
			{BeePlayerMCPServerID, "source_list", tc.query},
			{BeePlayerMCPServerID, "plugin_install", tc.write},
			{"third_party", "source_list", tc.external},
		} {
			before := len(prompts)
			name := mcp.FormatToolName(call.server, call.tool)
			ctx := context.WithValue(tr.ctx, invocationKey{}, invocation{t: tr, id: "call", name: name})
			err := approveMCP(ctx, call.server, call.tool, nil)
			verify(name, err == nil, call.want, before)
		}
		before := len(prompts)
		out, err := tr.invoke(native, "export", map[string]any{})
		verify("export", err == nil && out.Text == "exported", tc.export, before)
		before = len(prompts)
		call := jsjson.Obj("toolCallId", fmt.Sprint(i), "title", "CLI command", "kind", "execute")
		reply, err := tr.permission(tr.ctx, jsjson.Obj("toolCall", call, "options", []any{
			jsjson.Obj("kind", "allow_always", "optionId", "always"),
			jsjson.Obj("kind", "allow_once", "optionId", "once"),
		}))
		check(t, err)
		verify("CLI", jsjson.MarshalString(reply) == `{"outcome":{"outcome":"selected","optionId":"once"}}`, tc.cli, before)
	}
	// Then switching to Ask revoked the remembered grant.
	grants, err := s.Store.ListToolGrants(t.Context(), id)
	check(t, err)
	if len(grants) != 0 {
		t.Fatalf("unexpected grants: %+v", grants)
	}
}

func TestPermissionModePersistence(t *testing.T) {
	// Given an existing v2 chat, with a model already chosen.
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.db")
	old := must(t, func() (*Store, error) { return OpenStore(ctx, path) })
	chat := freeChat(t, old, "Film")
	check(t, old.SetThreadModel(ctx, chat.ID, "p/m", ThinkingHigh))
	_, err := old.db.Execute(ctx, "ALTER TABLE agent_threads DROP COLUMN permission_mode")
	check(t, err)
	_, err = old.db.Execute(ctx, "PRAGMA user_version=2")
	check(t, err)
	check(t, old.Close())
	// When the store is upgraded, the selected mode becomes the default for new conversations.
	store := must(t, func() (*Store, error) { return OpenStore(ctx, path) })
	svc := &Service{Store: store, Runner: &Runner{}, Events: &EventBus{}}
	existing, err := store.GetThread(ctx, chat.ID)
	check(t, err)
	if existing.PermissionMode != PermissionModeAuto {
		t.Fatal(existing.PermissionMode)
	}
	overview, err := svc.EnsureSkillThread(ctx, "video", "overview")
	check(t, err)
	check(t, svc.SetThreadPermissionMode(ctx, chat.ID, " BYPASS "))
	if err := svc.SetThreadPermissionMode(ctx, chat.ID, "invalid"); !errors.Is(err, fs.ErrInvalid) {
		t.Fatal(err)
	}
	check(t, store.Close())
	// Then reopening the database restores the conversation and the default.
	store = storeForTest(t, path)
	got, err := store.GetThread(ctx, chat.ID)
	check(t, err)
	if got.PermissionMode != PermissionModeBypass || got.ModelRef != "p/m" || got.ThinkingLevel != ThinkingHigh {
		t.Fatal(got)
	}
	if next := freeChat(t, store, "Second"); next.PermissionMode != PermissionModeBypass {
		t.Fatalf("new chat mode = %q, want %q", next.PermissionMode, PermissionModeBypass)
	}
	for _, tc := range []struct{ media, want string }{
		{"video", PermissionModeAuto},
		{"other-video", PermissionModeBypass},
	} {
		th, err := store.GetOrCreateThread(ctx, tc.media, overview.PromptID)
		check(t, err)
		if th.PermissionMode != tc.want {
			t.Fatalf("overview mode for %q = %q, want %q", tc.media, th.PermissionMode, tc.want)
		}
	}
}
