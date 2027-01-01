// Surface: Agent conversation history via the desktop sidebar and SQLite.
package agentpane_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/internal/sidebartest"
)

func TestAgentAlmaHistory(t *testing.T) {
	t.Run("user opens a long chat at its tail and scrolls back to the beginning", func(t *testing.T) {
		// Given a long saved conversation.
		cfg := sidebartest.OpenConfig(t)
		core := sidebartest.NewPlayer("/movies/archive.mp4")
		svc := sidebartest.NewService(t, true)
		ctrl := sidebar.New(core, cfg, nil, beeui.AppActions{})
		t.Cleanup(ctrl.Close)
		ctrl.SetAgentService(svc)
		ctx := t.Context()
		th, err := svc.CreateThread(ctx, agent.MediaKeyForURL("/movies/archive.mp4"), "Archive")
		if err != nil {
			t.Fatal(err)
		}
		parent := ""
		for n := 1; n <= 180; n++ {
			id := fmt.Sprintf("turn-%03d", n)
			role := "user"
			if n%2 == 0 {
				role = "assistant"
			}
			if err := svc.Store.PutMessage(ctx, harness.Message{ID: id, ThreadID: th.ID, ParentID: parent, Role: role, Text: id, CreatedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			parent = id
		}
		if err := svc.Store.SetLeafID(ctx, th.ID, parent); err != nil {
			t.Fatal(err)
		}
		// When reopening the conversation.
		ctrl.OpenAgentFreeChat(th.ID)
		tt := ui.NewTester(sidebartest.View(ctrl.RenderTrailing), 960, 560)
		t.Cleanup(tt.Close)
		tt.Advance(400 * time.Millisecond)
		// Then the latest reply is mounted, earlier pages are deferred and can be reached by scrolling.
		if !tt.HasText("turn-180") || tt.HasText("turn-001") {
			t.Errorf("expected just the tail, first=%v last=%v", tt.HasText("turn-001"), tt.HasText("turn-180"))
		}
		box, ok := tt.Find("Agent Messages Scroll")
		if !ok {
			t.Fatal("missing chat")
		}
		tt.SendScroll(ui.Point{X: box.X + box.W/2, Y: box.Y + box.H/2}, ui.ScrollEvent{DY: -100000, Precise: true})
		tt.Advance(500 * time.Millisecond)
		if !tt.HasText("turn-001") || tt.HasText("turn-180") {
			t.Errorf("expected just the beginning, first=%v last=%v", tt.HasText("turn-001"), tt.HasText("turn-180"))
		}
	})
}
