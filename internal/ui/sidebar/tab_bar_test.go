package sidebar

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/internal/sidebartest"
)

func TestSidebarTextTabs(t *testing.T) {
	t.Run("core tabs display localized text", func(t *testing.T) {
		cfg := openTestConfig(t)
		core := sidebartest.NewPlayer("/movies/text-tabs-zh.mp4")
		svc := sidebartest.NewService(t, true)
		mediaKey := agent.MediaKeyForURL("/movies/text-tabs-zh.mp4")
		_, err := svc.CreateThread(context.Background(), mediaKey, "画面调色笔记")
		if err != nil {
			t.Fatalf("CreateThread: %v", err)
		}

		ctrl := New(core, cfg, nil, beeui.AppActions{})
		t.Cleanup(ctrl.Close)
		ctrl.SetAgentService(svc)
		ctrl.Show(beeui.SidebarTranscript)

		tt := ui.NewTester(sidebartest.View(ctrl.RenderTrailing), 1100, 640)
		t.Cleanup(tt.Close)
		tt.SetLocale("zh-Hans")
		tt.Advance(260 * time.Millisecond)

		txRect, okTx := tt.Find(i18n.In("zh-Hans", "sidebar.transcript"))
		ovRect, okOv := tt.Find(i18n.In("zh-Hans", "sidebar.agent.overview"))
		plRect, okPl := tt.Find(i18n.In("zh-Hans", "sidebar.playlist"))
		if !okTx || !okOv || !okPl {
			t.Fatalf("missing localized core tabs: tx=%v ov=%v pl=%v", okTx, okOv, okPl)
		}
		if !(txRect.X < ovRect.X && ovRect.X < plRect.X) {
			t.Fatalf("unexpected zh-Hans core tab order: tx=%.1f ov=%.1f pl=%.1f", txRect.X, ovRect.X, plRect.X)
		}
		if plRect.W <= txRect.W || plRect.W <= ovRect.W {
			t.Fatalf("expected widths to fit localized tab labels: tx=%.1f ov=%.1f pl=%.1f", txRect.W, ovRect.W, plRect.W)
		}

		if dumpDir := os.Getenv("BEEPLAYER_DUMP_SIDEBAR_TABBAR_DIR"); dumpDir != "" {
			_ = os.MkdirAll(dumpDir, 0o755)
			f, err := os.Create(filepath.Join(dumpDir, "05_zh_agent_transcript.png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, tt.Image()); err != nil {
				t.Fatal(err)
			}
		}
	})

	t.Run("Transcript, Playlist and Plugins display as text with Agent disabled", func(t *testing.T) {
		cfg := openTestConfig(t)
		core := newTestCore()

		plugDir := t.TempDir()
		bundleDir := filepath.Join(plugDir, "demo.beeplugin")
		if err := os.MkdirAll(bundleDir, 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := `{"beeplayerApiVersion":1,"name":"Demo Panel","identifier":"com.bee.demo","version":"1.0.0","author":{"name":"Bee"},"entry":"index.js","sidebarTab":{"name":"Demo Tab"}}`
		if err := os.WriteFile(filepath.Join(bundleDir, "Info.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bundleDir, "index.js"), []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
		pm, err := plugin.NewManager(plugDir, plugin.InstanceOptions{})
		if err != nil {
			t.Fatalf("plugin.NewManager: %v", err)
		}
		t.Cleanup(func() { _ = pm.Close() })
		if err := pm.PrepareInstalled("com.bee.demo"); err != nil {
			t.Fatalf("plugin.Enable: %v", err)
		}

		ctrl := New(core, cfg, pm, beeui.AppActions{})
		t.Cleanup(ctrl.Close)
		ctrl.Show(beeui.SidebarTranscript)

		tt := ui.NewTester(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
				ui.Box().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
				ctrl.RenderTrailing()
			})
		}, 1100, 640)
		t.Cleanup(tt.Close)
		tt.Advance(260 * time.Millisecond)

		txRect, okTx := tt.Find("Transcript")
		plRect, okPl := tt.Find("Playlist")
		plugRect, okPlug := tt.Find("Plugins")
		if !okTx || !okPl || !okPlug {
			t.Fatalf("expected Transcript, Playlist, Plugins tabs: tx=%v pl=%v plug=%v", okTx, okPl, okPlug)
		}
		if _, foundOv := tt.Find("Overview"); foundOv {
			t.Fatal("did not expect Overview tab when Agent is disabled")
		}
		if !(txRect.X < plRect.X && plRect.X < plugRect.X) {
			t.Fatalf("unexpected non-agent tab order: tx=%.1f pl=%.1f plug=%.1f", txRect.X, plRect.X, plugRect.X)
		}
		if txRect.W <= plRect.W || txRect.W <= plugRect.W {
			t.Fatalf("expected widths to fit tab labels: tx=%.1f pl=%.1f plug=%.1f", txRect.W, plRect.W, plugRect.W)
		}

		if dumpDir := os.Getenv("BEEPLAYER_DUMP_SIDEBAR_TABBAR_DIR"); dumpDir != "" {
			_ = os.MkdirAll(dumpDir, 0o755)
			f, err := os.Create(filepath.Join(dumpDir, "06_en_no_agent_with_plugins.png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, tt.Image()); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestSidebarAgentSkillNavigation(t *testing.T) {
	t.Run("user opens an unpinned skill from the menu and returns to it from the tab bar", func(t *testing.T) {
		// Given the playlist is open and Bullet Points is enabled but unpinned.
		svc := sidebartest.NewService(t, true)
		if err := svc.SetSkillPref(t.Context(), harness.SkillPref{SkillName: "bullet-points", Enabled: true}); err != nil {
			t.Fatal(err)
		}
		ctrl := New(sidebartest.NewPlayer("/movies/skills.mp4"), openTestConfig(t), nil, beeui.AppActions{})
		t.Cleanup(ctrl.Close)
		ctrl.SetAgentService(svc)
		ctrl.Show(beeui.SidebarPlaylist)
		tt := ui.NewTester(sidebartest.View(ctrl.RenderTrailing), 1100, 680)
		t.Cleanup(tt.Close)
		tt.Frame()
		if _, ok := tt.Find("Bullet Points"); ok {
			t.Fatal("unpinned skill already visible in tab bar")
		}
		click := func(label string) {
			t.Helper()
			if err := tt.Click(label); err != nil {
				t.Fatalf("click %q: %v", label, err)
			}
			tt.Frame()
		}

		// When the user picks the skill from the menu.
		click("Skills & tabs")
		click("Bullet Points")

		// Then the menu closes and the skill can be reopened directly after switching tabs.
		if ctrl.HasActiveOverlay() || !tt.HasText("Run Bullet Points") {
			t.Fatalf("expected Bullet Points with the switcher closed, got %v", tt.Texts())
		}
		click("Playlist")
		if !ctrl.IsShowing(beeui.SidebarPlaylist) {
			t.Fatal("could not return to playlist")
		}
		tt.Advance(260 * time.Millisecond)
		strip, ok := tt.Find("Sidebar Tab Scroll")
		if !ok {
			t.Fatal("expected the scrollable tab strip")
		}
		tt.Scroll(strip.Center(), 400, 0)
		click("Bullet Points")
		if !tt.HasText("Run Bullet Points") {
			t.Fatalf("expected skill to reopen, got %v", tt.Texts())
		}
	})
}

func TestSidebarAgentConversationTabs(t *testing.T) {
	t.Run("closing a conversation tab keeps its saved messages", func(t *testing.T) {
		// Given a conversation with a saved question for the current video.
		const video = "/movies/chat-history.mp4"
		svc := sidebartest.NewService(t, true)
		chat, err := svc.CreateThread(t.Context(), agent.MediaKeyForURL(video), "Lighting")
		if err != nil {
			t.Fatal(err)
		}
		msg := harness.Message{ID: "light", ThreadID: chat.ID, Role: "user", Text: "Where is the key light?", CreatedAt: time.Now()}
		if err := svc.Store.PutMessage(t.Context(), msg); err != nil {
			t.Fatal(err)
		}
		if err := svc.Store.SetLeafID(t.Context(), chat.ID, msg.ID); err != nil {
			t.Fatal(err)
		}
		ctrl := New(sidebartest.NewPlayer(video), openTestConfig(t), nil, beeui.AppActions{})
		t.Cleanup(ctrl.Close)
		ctrl.SetAgentService(svc)
		ctrl.SetTrailingWidth(640)
		ctrl.Show(beeui.SidebarAgent)
		for _, tab := range ctrl.Agent().Tabs(true) {
			if tab.Close != nil {
				t.Fatalf("saved history added %q to the docked tabs", tab.Label)
			}
		}
		ctrl.OpenAgentFreeChat(chat.ID)
		tt := ui.NewTester(sidebartest.View(ctrl.RenderTrailing), 1200, 680)
		t.Cleanup(tt.Close)
		tt.Frame()

		// When closing the active chat, the user lands back on the overview.
		if err := tt.Click("Close Lighting"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if _, open := tt.Find("Close Lighting"); open || !tt.HasText("Video Overview") {
			t.Fatalf("expected only the overview after closing the chat, got %v", tt.Texts())
		}

		// Reopening the thread restores its original question.
		ctrl.OpenAgentFreeChat(chat.ID)
		tt.Frame()
		if _, open := tt.Find("Close Lighting"); !open || ctrl.HasActiveOverlay() || !tt.HasText(msg.Text) {
			t.Fatalf("expected the original conversation, got %v", tt.Texts())
		}
	})
}
