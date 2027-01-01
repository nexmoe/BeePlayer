// Surface: the shared approval dispatcher, native notification boundary, and
// the actual Home launcher and approval card in a headless MyGo window.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/player"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

type agentNotice struct {
	ctx  context.Context
	opts mygo.NotificationOptions
	open func()
}

func captureAgentNotifications(a *Application) <-chan agentNotice {
	notices := make(chan agentNotice, 8)
	a.notifyAgent = func(ctx context.Context, opts mygo.NotificationOptions, open func()) {
		notices <- agentNotice{ctx, opts, open}
		<-ctx.Done() // The OS may still be waiting for notification permission.
	}
	return notices
}

func nextAgentNotice(t *testing.T, notices <-chan agentNotice) agentNotice {
	t.Helper()
	select {
	case n := <-notices:
		return n
	case <-time.After(5 * time.Second):
		t.Fatal("missing approval notification")
		return agentNotice{}
	}
}

func TestAgentApprovalNotifications(t *testing.T) {
	t.Run("user without system notifications can return to an embedded player from the bubble", func(t *testing.T) {
		// Given a minimized player and no system notification delivery.
		a := v2App(t, t.TempDir())
		a.notifyAgent = nil
		svc := configuredHomeAgent(t, a)
		core := a.Players.NewPlayerCore()
		core.Info.Update(func(p *player.Snapshot) { p.CurrentURL = "/movies/night.mp4" })
		session := a.session(core)
		t.Cleanup(session.Sidebar.Close)
		chat, err := svc.CreateThread(t.Context(), agent.MediaKeyForSnapshot(core.Info.Snapshot()), "Night")
		checkPluginE2E(t, err)
		tt := homeAgentView(t, a, 1280, 850)
		w := a.WelcomeWindow
		homeAgentClick(t, tt, "Dismiss greeting")
		w.OpenPlayer(&embeddedPlayerRouteHost{app: a, session: session})
		tt.Advance(time.Second)
		w.MinimizePlayer()
		tt.Advance(time.Second)

		// When a tool needs an explicit decision on that video.
		done := make(chan error, 1)
		go func() {
			_, err := svc.Approvals.Request(t.Context(), harness.ApprovalRequest{ID: "movie", ThreadID: chat.ID, ToolName: "create_clip"})
			done <- err
		}()
		waitForPlugin(t, "in-app reminder", func() bool {
			tt.Frame()
			_, ok := tt.Find("1 request needs approval")
			return ok
		})
		tt.Advance(time.Second)
		homeAgentClick(t, tt, "1 request needs approval")

		// Then the player and its original conversation are restored, still awaiting review.
		if !w.IsPlayerFullScreen() || !session.Sidebar.IsShowing(beeui.SidebarAgent) || session.Sidebar.Agent().ChatTitle() != chat.Title || svc.Approvals.PendingCount() != 1 {
			t.Fatalf("wrong player target: fullscreen=%v, title=%q", w.IsPlayerFullScreen(), session.Sidebar.Agent().ChatTitle())
		}
		checkPluginE2E(t, svc.ResolveApproval("movie", harness.ApprovalDecision{Action: harness.ApprovalDeny}))
		checkPluginE2E(t, <-done)
		w.MinimizePlayer()
		tt.Advance(time.Second)
		if _, ok := tt.Find("Agent Approval Badge"); ok {
			t.Fatal("player approval badge survived denial")
		}
	})

	t.Run("user reviews a destructive BeePlayer MCP request from a minimized conversation", func(t *testing.T) {
		// Given the real MCP transport and a model requesting a source deletion.
		a := v2App(t, t.TempDir())
		notices := captureAgentNotifications(a)
		startDesktopMCP(t, a)
		svc, err := a.EnsureAgent()
		checkPluginE2E(t, err)
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			switch calls.Add(1) {
			case 1:
				writeAgentResponse(w, 0, "ToolSearch", `{"query":"plugin_source_delete"}`, "")
			case 2:
				writeAgentModelStep(w, 1, "plugin_source_delete", `{"sourceId":"private-server"}`, "")
			default:
				writeAgentModelStep(w, 2, "", "", "Request finished")
			}
		}))
		t.Cleanup(server.Close)
		checkPluginE2E(t, svc.SaveProvider(t.Context(), harness.ProviderConfig{ID: "local", Kind: harness.ProviderBYOK, PresetID: "openai", Name: "Local", ModelID: "gpt-4.1", BaseURL: server.URL, Enabled: true}, "test-token"))
		tt := homeAgentView(t, a, 1280, 850)
		homeAgentClick(t, tt, "AI Assistant")
		checkPluginE2E(t, tt.Focus("Message Agent"))
		tt.Type("Remove private-server")
		tt.Frame()
		tt.KeyPress(0, ui.KeyEnter)
		tt.Frame()

		// When system authorization is still pending, the launcher already works.
		n := nextAgentNotice(t, notices)
		if n.opts.Title == "" || n.opts.Body == "" || strings.Contains(n.opts.Title+n.opts.Body+n.opts.Subtitle+n.opts.ID+n.opts.Group, "private-server") {
			t.Fatalf("unexpected lock screen contents: %+v", n.opts)
		}
		homeAgentClick(t, tt, "Minimize")
		if _, ok := tt.Find("Agent Approval Badge"); !ok || !tt.HasText("Needs approval") {
			t.Fatalf("missing approval badge: %v", tt.Texts())
		}
		if os.Getenv("BEEPLAYER_DUMP_AGENT_SNAPSHOTS") != "" {
			// Advance to the start of the next 2.2s cycle (Minimize already ran 700ms).
			tt.Advance(1500 * time.Millisecond)
			dumpAgentSnapshotIfRequested(t, tt, "approval_sheen_1")
			tt.Advance(450 * time.Millisecond)
			dumpAgentSnapshotIfRequested(t, tt, "approval_sheen_2")
			tt.Advance(350 * time.Millisecond)
			dumpAgentSnapshotIfRequested(t, tt, "approval_sheen_3")
		}
		homeAgentClick(t, tt, "1 request needs approval")
		tt.Advance(time.Second)
		if !tt.HasText("Deny") || !tt.HasText("Allow") || svc.Approvals.PendingCount() != 1 {
			t.Fatalf("expected an actionable card without granting permission: %v", tt.Texts())
		}
		dumpAgentSnapshotIfRequested(t, tt, "approval_card_dark")

		// Then a denial withdraws the reminder and invalidates a late click.
		homeAgentClick(t, tt, "Deny")
		waitForPluginSignal(t, "notification withdrawal", n.ctx.Done())
		waitForPlugin(t, "reply after denial", func() bool { tt.Frame(); return tt.HasText("Request finished") })
		homeAgentClick(t, tt, "Minimize")
		n.open()
		tt.Advance(time.Second)
		if _, ok := tt.Find("Agent Approval Badge"); ok || tt.HasText("Needs approval") {
			t.Fatal("denied request kept its badge")
		}
		if _, ok := tt.Find("Message Agent"); ok || len(notices) != 0 {
			t.Fatal("stale notification reopened the conversation or was delivered twice")
		}
	})

	t.Run("user can open the exact notified chat and the oldest outstanding request", func(t *testing.T) {
		// Given requests in two chats before a compact launcher is mounted.
		a := v2App(t, t.TempDir())
		notices := captureAgentNotifications(a)
		svc := configuredHomeAgent(t, a)
		first, msg := seedHomeConversation(t, svc)
		second, err := svc.CreateThread(t.Context(), "beeplayer:home", "Connect a NAS")
		checkPluginE2E(t, err)
		request := func(req harness.ApprovalRequest) (agentNotice, <-chan error) {
			done := make(chan error, 1)
			go func() {
				_, err := svc.Approvals.Request(t.Context(), req)
				done <- err
			}()
			return nextAgentNotice(t, notices), done
		}
		req := harness.ApprovalRequest{ID: "first", ThreadID: first.ID, ToolName: "example", GrantKey: "write"}
		n1, done1 := request(req)
		n2, done2 := request(harness.ApprovalRequest{ID: "second", ThreadID: second.ID, ToolName: "example"})
		tt := homeAgentView(t, a, 390, 760)
		if _, ok := tt.Find("2 requests need approval"); !ok {
			t.Fatalf("missing concurrent count: %v", tt.Texts())
		}
		tt.SetLocale("zh-Hans")
		tt.Advance(time.Second)
		if _, ok := tt.Find("2 项操作待审批"); !ok || !tt.HasText("需要审批") {
			t.Fatalf("missing localized alert: %v", tt.Texts())
		}
		tt.SetLocale("en")
		tt.Advance(time.Second)
		// When the newer notification is clicked it opens only its own chat.
		n2.open()
		tt.Advance(time.Second)
		if !tt.HasText(second.Title) || tt.HasText(msg.Text) || svc.Approvals.PendingCount() != 2 {
			t.Fatalf("wrong notification target: %v", tt.Texts())
		}
		homeAgentClick(t, tt, "Close")
		homeAgentClick(t, tt, "2 requests need approval")
		if !tt.HasText(msg.Text) {
			t.Fatalf("launcher did not open oldest request: %v", tt.Texts())
		}
		homeAgentClick(t, tt, "Close")

		// Then a remembered decision and cancellation clear their own reminders.
		checkPluginE2E(t, svc.ResolveApproval(req.ID, harness.ApprovalDecision{Action: harness.ApprovalAllow, Remember: true}))
		waitForPluginSignal(t, "first withdrawal", n1.ctx.Done())
		checkPluginE2E(t, <-done1)
		tt.Advance(time.Second)
		if _, ok := tt.Find("1 request needs approval"); !ok || n2.ctx.Err() != nil {
			t.Fatalf("wrong remaining count: %v", tt.Texts())
		}
		svc.Approvals.CancelThread(second.ID)
		waitForPluginSignal(t, "second withdrawal", n2.ctx.Done())
		if err := <-done2; !errors.Is(err, context.Canceled) {
			t.Fatalf("unexpected cancellation result: %v", err)
		}
		req.ID = "repeat"
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		decision, err := svc.Approvals.Request(ctx, req)
		checkPluginE2E(t, err)
		tt.Advance(time.Second)
		if _, ok := tt.Find("Agent Approval Badge"); ok || decision.Action != harness.ApprovalAllow || len(notices) != 0 {
			t.Fatalf("remembered grant or cancellation left a reminder: %v", tt.Texts())
		}
	})
}

func TestHomeAgentPermissionSwitch(t *testing.T) {
	// Given a Home conversation that requests two local inspections in one turn.
	a := v2App(t, t.TempDir())
	notices := captureAgentNotifications(a)
	startDesktopMCP(t, a)
	svc, err := a.EnsureAgent()
	checkPluginE2E(t, err)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct{ Tools []any }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			return
		}
		if len(request.Tools) == 0 {
			writeAgentResponse(w, 0, "", "", "Inspection")
			return
		}
		switch calls.Add(1) {
		case 1:
			writeAgentModelStep(w, 0, "source_list", `{}`, "")
		case 2:
			writeAgentModelStep(w, 1, "plugin_list", `{}`, "")
		default:
			writeAgentModelStep(w, 2, "", "", "Inspection complete")
		}
	}))
	t.Cleanup(server.Close)
	checkPluginE2E(t, svc.SaveProvider(t.Context(), harness.ProviderConfig{ID: "local", Kind: harness.ProviderBYOK, PresetID: "openai", Name: "Local", ModelID: "gpt-4.1", BaseURL: server.URL, Enabled: true}, "test-token"))
	tt := homeAgentView(t, a, 960, 720)
	homeAgentClick(t, tt, "AI Assistant")
	choose := func(mode string) {
		t.Helper()
		homeAgentClick(t, tt, "Agent Model Selector")
		homeAgentClick(t, tt, "Permission mode")
		homeAgentClick(t, tt, mode)
	}
	choose("Ask every time")
	checkPluginE2E(t, tt.Focus("Message Agent"))
	tt.Type("Inspect my sources and plugins")
	tt.Frame()
	tt.KeyPress(0, ui.KeyEnter)
	tt.Frame()
	// When switching to full access the pending request is re-evaluated immediately.
	notice := nextAgentNotice(t, notices)
	tt.Advance(time.Second)
	if !tt.HasText("Allow") || tt.HasText("Allow & Remember") {
		t.Fatalf("expected a one-time approval: %v", tt.Texts())
	}
	choose("Full access")
	if svc.Approvals.PendingCount() != 0 {
		t.Fatal("full access left an outstanding approval")
	}
	waitForPluginSignal(t, "notification withdrawal", notice.ctx.Done())
	// Then the second call runs without another card and the tool list folds away.
	waitForPlugin(t, "second tool", func() bool { tt.Frame(); return tt.HasText("Inspection complete") || svc.Approvals.PendingCount() > 0 })
	tt.Advance(time.Second)
	if len(notices) != 0 || svc.Approvals.PendingCount() != 0 || !tt.HasText("2 tools used") || tt.HasText("Allow") || calls.Load() != 3 {
		t.Fatalf("expected two folded calls and one decision: %v", tt.Texts())
	}
	choose("Auto mode")
}
