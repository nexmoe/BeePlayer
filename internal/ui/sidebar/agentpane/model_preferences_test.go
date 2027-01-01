// Surface: player sidebar, model picker and multiple conversation scopes.
package agentpane_test

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/internal/sidebartest"
)

func TestAgentModelPreferences(t *testing.T) {
	t.Run("user opens an older chat and then starts a new one in another player", func(t *testing.T) {
		// Given an old chat with model-default effort and a second provider.
		cfg := sidebartest.OpenConfig(t)
		svc := sidebartest.NewService(t, true)
		ctx := t.Context()
		provider := harness.ProviderConfig{ID: "second", Kind: harness.ProviderBYOK, PresetID: "openai", Name: "Second", ModelID: "gpt-5", Enabled: true}
		if err := svc.SaveProvider(ctx, provider, "test-token"); err != nil {
			t.Fatal(err)
		}
		old, err := svc.CreateThread(ctx, agent.MediaKeyForURL("/movies/one.mp4"), "Old")
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.Store.SetThreadModel(ctx, old.ID, "test-openai/gpt-4.1", ""); err != nil {
			t.Fatal(err)
		}
		open := func(path string) *sidebar.Controller {
			ctrl := sidebar.New(sidebartest.NewPlayer(path), cfg, nil, beeui.AppActions{})
			t.Cleanup(ctrl.Close)
			ctrl.SetAgentService(svc)
			ctrl.NewAgentFreeChat()
			return ctrl
		}
		check := func(ctrl *sidebar.Controller, ref string, effort harness.ThinkingLevel) {
			t.Helper()
			if got, level := ctrl.Agent().ModelRef(), ctrl.Agent().Thinking(); got != ref || level != effort {
				t.Fatalf("got %q %q, want %q %q", got, level, ref, effort)
			}
		}
		first := open("/movies/one.mp4")
		tt := ui.NewTester(sidebartest.View(first.RenderTrailing), 960, 720)
		t.Cleanup(tt.Close)
		tt.SetLocale("en")
		t.Cleanup(func() { tt.SetLocale("") })
		tt.Advance(time.Second)
		// When choosing a model and effort and then visiting the old chat.
		for _, label := range []string{"Agent Model Selector", "Model", "gpt-5", "Agent Model Selector", "Reasoning effort", "Reasoning High"} {
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Advance(400 * time.Millisecond)
		}
		check(first, "second/gpt-5", harness.ThinkingHigh)
		first.OpenAgentFreeChat(old.ID)
		check(first, "test-openai/gpt-4.1", "")
		// Then the old thread's settings don't overwrite the last explicit choice.
		check(open("/movies/two.mp4"), "second/gpt-5", harness.ThinkingHigh)
		provider.Enabled = false
		if err := svc.SaveProvider(ctx, provider, ""); err != nil {
			t.Fatal(err)
		}
		check(open("/movies/three.mp4"), "test-openai/gpt-4.1", "")
	})
}

func TestAgentPermissionMenu(t *testing.T) {
	// Given a real player composer with its model already selected.
	svc := sidebartest.NewService(t, true)
	ctrl := sidebar.New(sidebartest.NewPlayer("/movies/permissions.mp4"), sidebartest.OpenConfig(t), nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.SetAgentService(svc)
	ctrl.NewAgentFreeChat()
	chat, model := ctrl.Agent().ThreadID(), ctrl.Agent().ModelRef()
	tt := ui.NewTester(sidebartest.View(ctrl.RenderTrailing), 960, 720)
	t.Cleanup(func() { tt.SetLocale(""); tt.Close() })
	tt.SetLocale("en")
	tt.Advance(time.Second)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%s: %v, %v", label, err, tt.Texts())
		}
		tt.Advance(400 * time.Millisecond)
	}
	choose := func(from, to, mode string) {
		t.Helper()
		click("Agent Model Selector")
		if !tt.HasText(from) {
			t.Fatalf("expected %s, got %v", from, tt.Texts())
		}
		click("Permission mode")
		for _, label := range []string{"Ask every time", "Auto mode", "Full access"} {
			if _, ok := tt.Find(label); !ok {
				t.Fatalf("missing option %s: %v", label, tt.Texts())
			}
		}
		click(to)
		th, err := svc.GetThread(t.Context(), ctrl.Agent().ThreadID())
		if err != nil || th.PermissionMode != mode || ctrl.Agent().ModelRef() != model || ctrl.HasActiveOverlay() {
			t.Fatalf("mode %q after selecting %q, model %q, err %v", th.PermissionMode, to, ctrl.Agent().ModelRef(), err)
		}
	}
	// A new conversation starts with the most recent explicit selection.
	choose("Auto mode", "Full access", harness.PermissionModeBypass)
	ctrl.NewAgentFreeChat()
	tt.Advance(time.Second)
	choose("Full access", "Ask every time", harness.PermissionModeAsk)
	// Opening an older conversation shows its own mode and keeps the new-chat default.
	ctrl.OpenAgentFreeChat(chat)
	tt.Advance(time.Second)
	click("Agent Model Selector")
	if !tt.HasText("Full access") {
		t.Fatalf("expected the first chat's mode, got %v", tt.Texts())
	}
	ctrl.NewAgentFreeChat()
	tt.Advance(time.Second)
	choose("Ask every time", "Auto mode", harness.PermissionModeAuto)
	ctrl.NewAgentFreeChat()
	th, err := svc.GetThread(t.Context(), ctrl.Agent().ThreadID())
	if err != nil || th.PermissionMode != harness.PermissionModeAuto {
		t.Fatalf("new chat mode = %q, err %v", th.PermissionMode, err)
	}
}
