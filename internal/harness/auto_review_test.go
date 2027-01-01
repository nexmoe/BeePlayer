package harness

import (
	"context"
	"errors"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
	"github.com/nexmoe/BeePlayer/internal/harness/mcp"
)

func TestAutoReviewMCP(t *testing.T) {
	t.Run("user can inspect BeePlayer but still reviews changes and third party calls", func(t *testing.T) {
		// Given a turn whose manual requests are denied.
		s := openRunner(t, Config{})
		turn := newChunkTestTurn(t, s, ProviderBYOK)
		var prompts int
		s.Approvals.OnPending = func(req ApprovalRequest) {
			prompts++
			check(t, s.ResolveApproval(req.ID, ApprovalDecision{Action: ApprovalDeny}))
		}
		// When the assistant invokes a tool, the server and exact tool must match.
		for _, tc := range []struct {
			server, tool string
			auto         bool
		}{
			{BeePlayerMCPServerID, "plugin_list", true},
			{BeePlayerMCPServerID, "plugin_store_list", true},
			{BeePlayerMCPServerID, "source_list", true},
			{BeePlayerMCPServerID, "library_search", true},
			{BeePlayerMCPServerID, "settings_list", true},
			{BeePlayerMCPServerID, "player_list", true},
			{BeePlayerMCPServerID, "plugin_install", false},
			{BeePlayerMCPServerID, "plugin_source_delete", false},
			{BeePlayerMCPServerID, "settings_set", false},
			{BeePlayerMCPServerID, "settings_secret_set", false},
			{BeePlayerMCPServerID, "plugin_eval", false},
			{BeePlayerMCPServerID, "plugin_tool_call", false},
			{BeePlayerMCPServerID, "source_list_and_delete", false},
			{"third_party", "plugin_list", false},
		} {
			name := mcp.FormatToolName(tc.server, tc.tool)
			before := prompts
			ctx := context.WithValue(turn.ctx, invocationKey{}, invocation{t: turn, id: "call", name: name})
			err := approveMCP(ctx, tc.server, tc.tool, nil)
			if tc.auto {
				if err != nil || prompts != before {
					t.Errorf("%s: unexpected prompt or error: %v", name, err)
				}
			} else if !errors.Is(err, ErrDenied) || prompts != before+1 {
				t.Errorf("%s: missing manual decision: %v", name, err)
			}
		}
		// Then automatic review neither grants future permissions nor authorizes standalone calls.
		if len(s.Approvals.Pending("")) != 0 {
			t.Fatal("approval left pending")
		}
		if err := approveMCP(turn.ctx, BeePlayerMCPServerID, "source_list", nil); !errors.Is(err, ErrDenied) {
			t.Fatal("call outside a turn was allowed")
		}
	})
}

func TestAutoReviewACP(t *testing.T) {
	t.Run("user runs a trusted query via an ACP peer without a second permission card", func(t *testing.T) {
		// Given an active player with both native and MCP tools.
		s := openRunner(t, Config{})
		turn := newChunkTestTurn(t, s, ProviderACPCLI)
		read := mcp.FormatToolName(BeePlayerMCPServerID, "source_list")
		write := mcp.FormatToolName(BeePlayerMCPServerID, "plugin_source_delete")
		turn.tools = []Tool{
			{ToolDef: ToolDef{Name: read}},
			{ToolDef: ToolDef{Name: write}},
			{ToolDef: ToolDef{Name: "read_transcript"}},
			{ToolDef: ToolDef{Name: "create_clip"}, RequiresApproval: AlwaysAsk("create_clip", "Export?")},
			{ToolDef: ToolDef{Name: mcp.FormatToolName("third_party", "source_list")}},
		}
		var prompts int
		s.Approvals.OnPending = func(req ApprovalRequest) {
			prompts++
			check(t, s.ResolveApproval(req.ID, ApprovalDecision{Action: ApprovalDeny}))
		}
		// When the peer asks for a single-use permission, review the registered tool, not the display title.
		for _, tc := range []struct {
			id, server, tool, kind string
			auto                   bool
		}{
			{"trusted", "beeplayer", read, "read", true},
			{"native", "beeplayer", "read_transcript", "read", true},
			{"clip", "beeplayer", "create_clip", "other", false},
			{"external", "beeplayer", mcp.FormatToolName("third_party", "source_list"), "read", false},
			{"write", "beeplayer", write, "other", false},
			{"foreign", "other", read, "read", false},
			{"missing", "beeplayer", mcp.FormatToolName(BeePlayerMCPServerID, "plugin_list"), "read", false},
			{"shell", "beeplayer", read, "execute", false},
			{"title-only", "", "", "other", false},
		} {
			before := prompts
			input := jsjson.Obj("server", tc.server, "tool", tc.tool)
			call := jsjson.Obj("toolCallId", tc.id, "title", "beeplayer: "+read, "kind", tc.kind, "rawInput", input)
			reply, err := turn.permission(turn.ctx, jsjson.Obj("toolCall", call, "options", []any{
				jsjson.Obj("kind", "allow_always", "optionId", "always"),
				jsjson.Obj("kind", "allow_once", "optionId", "once"),
			}))
			check(t, err)
			want := `{"outcome":{"outcome":"cancelled"}}`
			if tc.auto {
				want = `{"outcome":{"outcome":"selected","optionId":"once"}}`
			}
			if got := jsjson.MarshalString(reply); got != want || (prompts == before) != tc.auto {
				t.Errorf("%s: %s, prompts %d", tc.id, got, prompts-before)
			}
		}
		// Then the proxy remains the sole source of timeline events for the approved tool.
		if turn.callPart("trusted") != nil {
			t.Fatal("duplicate proxy card")
		}
	})
}
