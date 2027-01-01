package sidebar

import (
	"context"
	"image/png"
	"math"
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
)

func TestSidebarLeftmostIconCoreTabGroup(t *testing.T) {
	t.Run("agent enabled places Transcript, Overview, Playlist as icon-only leftmost group", func(t *testing.T) {
		cfg := openTestConfig(t)
		core := newAgentTestCore("/movies/icon-group.mp4")
		svc := newTestAgentService(t, true)
		mediaKey := agent.MediaKeyForURL("/movies/icon-group.mp4")

		chat, err := svc.CreateThread(context.Background(), mediaKey, "Color Notes")
		if err != nil {
			t.Fatalf("CreateThread: %v", err)
		}

		ctrl := New(core, cfg, nil, beeui.AppActions{})
		t.Cleanup(ctrl.Close)
		ctrl.SetAgentService(svc)
		ctrl.Show(beeui.SidebarTranscript)

		tt := ui.NewTester(renderSidebarHostView(ctrl), 1100, 640)
		t.Cleanup(tt.Close)
		tt.Advance(260 * time.Millisecond)

		txRect, okTx := tt.Find("Transcript")
		ovRect, okOv := tt.Find("Overview")
		plRect, okPl := tt.Find("Playlist")
		faqRect, okFAQ := tt.Find("FAQ")
		mmRect, okMM := tt.Find("Mind Map")
		if !okTx || !okOv || !okPl || !okFAQ || !okMM {
			t.Fatalf("missing expected tabs: tx=%v ov=%v pl=%v faq=%v mm=%v", okTx, okOv, okPl, okFAQ, okMM)
		}

		// Leftmost group order: Transcript -> Overview -> Playlist -> (divider) -> FAQ -> Mind Map -> Chat.
		if !(txRect.X < ovRect.X && ovRect.X < plRect.X && plRect.X < faqRect.X && faqRect.X < mmRect.X) {
			t.Fatalf("unexpected tab horizontal order: tx=%.1f ov=%.1f pl=%.1f faq=%.1f mm=%.1f",
				txRect.X, ovRect.X, plRect.X, faqRect.X, mmRect.X)
		}

		// Icon-only geometry: all three core tabs have compact fixed sidebarIconTabWidth.
		for name, r := range map[string]ui.Rect{
			"Transcript": txRect,
			"Overview":   ovRect,
			"Playlist":   plRect,
		} {
			if math.Abs(float64(r.W-sidebarIconTabWidth)) > 0.5 {
				t.Fatalf("expected icon-only tab %q width=%.1f, got %.1f (%+v)", name, sidebarIconTabWidth, r.W, r)
			}
		}

		// Core icon tabs sit flush together with zero gap, separated from FAQ by the vertical divider.
		if math.Abs(float64((txRect.X+txRect.W)-ovRect.X)) > 0.5 || math.Abs(float64((ovRect.X+ovRect.W)-plRect.X)) > 0.5 {
			t.Fatalf("expected core icon tabs flush in one group: tx=%+v ov=%+v pl=%+v", txRect, ovRect, plRect)
		}
		if gap := faqRect.X - (plRect.X + plRect.W); gap < 10 {
			t.Fatalf("expected vertical divider gap between Playlist icon and FAQ tab, got %.1f", gap)
		}

		// Overview status dot overlays cleanly inside the icon tab without changing tab width or shifting Playlist.
		ovThread, err := svc.EnsureSkillThread(context.Background(), mediaKey, "overview")
		if err != nil {
			t.Fatalf("EnsureSkillThread overview: %v", err)
		}
		ctrl.agentShell.applyThreadPatchOnUI(&harness.ThreadPatch{
			ThreadID: ovThread.ID,
			Seq:      1,
			Run:      &harness.Run{ID: "r1", ThreadID: ovThread.ID, Status: harness.RunRunning},
		})
		tt.Frame()

		dotRect, okDot := tt.Find("Tab status " + agentOverviewTabKey)
		if !okDot {
			t.Fatal("expected Overview status dot inside icon-only tab")
		}
		ovRectAfter, _ := tt.Find("Overview")
		plRectAfter, _ := tt.Find("Playlist")
		if math.Abs(float64(ovRectAfter.W-ovRect.W)) > 0.5 || math.Abs(float64(plRectAfter.X-plRect.X)) > 0.5 {
			t.Fatalf("status dot caused layout shift: ov %+v->%+v pl %+v->%+v", ovRect, ovRectAfter, plRect, plRectAfter)
		}
		if dotRect.X < ovRectAfter.X || dotRect.X+dotRect.W > ovRectAfter.X+ovRectAfter.W ||
			dotRect.Y < ovRectAfter.Y || dotRect.Y+dotRect.H > ovRectAfter.Y+ovRectAfter.H {
			t.Fatalf("status dot %+v falls outside Overview icon tab %+v", dotRect, ovRectAfter)
		}

		// Workspace dropdown lists Transcript, Overview, Playlist together in the top group before FAQ.
		if err := tt.Click("Skills & tabs"); err != nil {
			t.Fatalf("Click Skills & tabs: %v", err)
		}
		tt.Frame()
		menuRect, okMenu := tt.Find("Agent Skill Switcher Menu")
		if !okMenu {
			t.Fatal("expected Agent Skill Switcher Menu")
		}
		rowTx, okRTx := tt.Find("Transcript")
		rowOv, okROv := tt.Find("Overview")
		rowPl, okRPl := tt.Find("Playlist")
		rowFAQ, okRFAQ := tt.Find("FAQ")
		if !okRTx || !okROv || !okRPl || !okRFAQ {
			t.Fatalf("missing rows in switcher menu %+v: tx=%v ov=%v pl=%v faq=%v", menuRect, okRTx, okROv, okRPl, okRFAQ)
		}
		if !(rowTx.Y < rowOv.Y && rowOv.Y < rowPl.Y && rowPl.Y < rowFAQ.Y) {
			t.Fatalf("unexpected switcher menu row order: tx=%.1f ov=%.1f pl=%.1f faq=%.1f",
				rowTx.Y, rowOv.Y, rowPl.Y, rowFAQ.Y)
		}
		tt.ClickAt(ui.Point{X: 40, Y: 40})
		tt.Frame()

		// Switch to chat tab and verify the underline glides onto the chat tab and scrolls it into view.
		ctrl.OpenAgentFreeChat(chat.ID)
		tt.Frame()
		tt.Advance(260 * time.Millisecond)
		bar, okBar := tt.Find("Sidebar Tab Underline")
		track, okTrack := tt.Find("Sidebar Tab Track")
		chatRect, okChat := tt.Find("Color Notes")
		if !okBar || !okTrack || !okChat {
			t.Fatalf("missing underline/track/chat: bar=%v track=%v chat=%v", okBar, okTrack, okChat)
		}
		img := tt.Image()
		y := int(bar.Y + bar.H/2)
		minX, maxX := 1<<30, -1
		for x := int(bar.X); x < int(bar.X+bar.W); x++ {
			px := img.RGBAAt(x, y)
			if px.B > 180 && px.R < 130 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
			}
		}
		if maxX < 0 || math.Abs(float64(minX)-float64(chatRect.X)) > 2 {
			t.Fatalf("underline did not move to Color Notes! underline=[%d,%d] chat=%+v track=%+v bar=%+v",
				minX, maxX, chatRect, track, bar)
		}

		// Optional visual snapshot dump for manual inspection.
		if dumpDir := os.Getenv("BEEPLAYER_DUMP_SIDEBAR_TABBAR_DIR"); dumpDir != "" {
			_ = os.MkdirAll(dumpDir, 0o755)
			save := func(name string) {
				t.Helper()
				f, err := os.Create(filepath.Join(dumpDir, name))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err := png.Encode(f, tt.Image()); err != nil {
					t.Fatal(err)
				}
			}
			ctrl.Show(beeui.SidebarTranscript)
			tt.Frame()
			tt.Advance(260 * time.Millisecond)
			save("01_en_agent_transcript_with_dot.png")

			ctrl.OpenAgentOverview()
			tt.Frame()
			tt.Advance(260 * time.Millisecond)
			save("02_en_agent_overview.png")

			ctrl.Show(beeui.SidebarPlaylist)
			tt.Frame()
			tt.Advance(260 * time.Millisecond)
			save("03_en_agent_playlist.png")

			ctrl.OpenAgentFreeChat(chat.ID)
			tt.Frame()
			tt.Advance(260 * time.Millisecond)
			save("04_en_agent_chat.png")
		}
	})

	t.Run("zh-Hans agent tab bar visual check", func(t *testing.T) {
		origLocale := i18n.Locale()
		i18n.ApplyLocale("zh-Hans")
		t.Cleanup(func() { i18n.ApplyLocale(origLocale) })

		cfg := openTestConfig(t)
		core := newAgentTestCore("/movies/icon-group-zh.mp4")
		svc := newTestAgentService(t, true)
		mediaKey := agent.MediaKeyForURL("/movies/icon-group-zh.mp4")
		_, err := svc.CreateThread(context.Background(), mediaKey, "画面调色笔记")
		if err != nil {
			t.Fatalf("CreateThread: %v", err)
		}

		ctrl := New(core, cfg, nil, beeui.AppActions{})
		t.Cleanup(ctrl.Close)
		ctrl.SetAgentService(svc)
		ctrl.Show(beeui.SidebarTranscript)

		tt := ui.NewTester(renderSidebarHostView(ctrl), 1100, 640)
		t.Cleanup(tt.Close)
		tt.Advance(260 * time.Millisecond)

		txRect, okTx := tt.Find(i18n.T("sidebar.transcript"))
		ovRect, okOv := tt.Find(i18n.T("sidebar.agent.overview"))
		plRect, okPl := tt.Find(i18n.T("sidebar.playlist"))
		if !okTx || !okOv || !okPl {
			t.Fatalf("missing localized core icon tabs: tx=%v ov=%v pl=%v", okTx, okOv, okPl)
		}
		if !(txRect.X < ovRect.X && ovRect.X < plRect.X) {
			t.Fatalf("unexpected zh-Hans core icon tab order: tx=%.1f ov=%.1f pl=%.1f", txRect.X, ovRect.X, plRect.X)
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

	t.Run("agent disabled places Transcript and Playlist as icon-only leftmost group before Plugins", func(t *testing.T) {
		cfg := openTestConfig(t)
		core := newTestCore()

		plugDir := t.TempDir()
		bundleDir := filepath.Join(plugDir, "demo.iinaplugin")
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
		if err := pm.Enable("com.bee.demo"); err != nil {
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
		if math.Abs(float64(txRect.W-sidebarIconTabWidth)) > 0.5 || math.Abs(float64(plRect.W-sidebarIconTabWidth)) > 0.5 {
			t.Fatalf("expected icon-only Transcript & Playlist widths %.1f, got tx=%.1f pl=%.1f",
				sidebarIconTabWidth, txRect.W, plRect.W)
		}
		if plugRect.W <= sidebarIconTabWidth {
			t.Fatalf("expected Plugins tab to retain its text label (width > %.1f), got %.1f", sidebarIconTabWidth, plugRect.W)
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
