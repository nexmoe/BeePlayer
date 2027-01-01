package agentpane_test

import (
	"context"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/internal/sidebartest"
)

func tabLabelBounds(tt *ui.Tester, label string, tab ui.Rect) ui.Rect {
	const labelInset = 10
	right := tab.X + tab.W - labelInset
	if close, ok := tt.Find("Close " + label); ok {
		right = close.X - labelInset
	}
	tab.X += labelInset
	tab.W = right - tab.X
	return tab
}

func TestAgentTabStripAndSwitcher(t *testing.T) {
	t.Run("user sees Transcript, Overview and Playlist grouped at the left of the Agent tabs", func(t *testing.T) {
		cfg := sidebartest.OpenConfig(t)
		core := sidebartest.NewPlayer("/movies/text-tabs.mp4")
		svc := sidebartest.NewService(t, true)
		mediaKey := agent.MediaKeyForURL("/movies/text-tabs.mp4")

		chat, err := svc.CreateThread(context.Background(), mediaKey, "Color Notes")
		if err != nil {
			t.Fatalf("CreateThread: %v", err)
		}

		ctrl := sidebar.New(core, cfg, nil, beeui.AppActions{})
		t.Cleanup(ctrl.Close)
		ctrl.SetAgentService(svc)
		ctrl.Show(beeui.SidebarTranscript)

		tt := ui.NewTester(sidebartest.View(ctrl.RenderTrailing), 1100, 640)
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

		// Leftmost group order: Transcript -> Overview -> Playlist -> (divider) -> FAQ -> Mind Map.
		if !(txRect.X < ovRect.X && ovRect.X < plRect.X && plRect.X < faqRect.X && faqRect.X < mmRect.X) {
			t.Fatalf("unexpected tab horizontal order: tx=%.1f ov=%.1f pl=%.1f faq=%.1f mm=%.1f",
				txRect.X, ovRect.X, plRect.X, faqRect.X, mmRect.X)
		}

		if txRect.W <= plRect.W {
			t.Fatalf("expected widths to fit Transcript and Playlist labels: tx=%.1f pl=%.1f", txRect.W, plRect.W)
		}

		// Core tabs sit flush together, separated from FAQ by the vertical divider.
		if math.Abs(float64((txRect.X+txRect.W)-ovRect.X)) > 0.5 || math.Abs(float64((ovRect.X+ovRect.W)-plRect.X)) > 0.5 {
			t.Fatalf("expected core tabs flush in one group: tx=%+v ov=%+v pl=%+v", txRect, ovRect, plRect)
		}
		if gap := faqRect.X - (plRect.X + plRect.W); gap < 10 {
			t.Fatalf("expected vertical divider gap between Playlist and FAQ, got %.1f", gap)
		}

		// The Overview status stays inside the tab without changing its width or shifting Playlist.
		ovThread, err := svc.EnsureSkillThread(context.Background(), mediaKey, "overview")
		if err != nil {
			t.Fatalf("EnsureSkillThread overview: %v", err)
		}
		ctrl.Agent().ApplyPatch(&harness.ThreadPatch{
			ThreadID: ovThread.ID,
			Seq:      1,
			Run:      &harness.Run{ID: "r1", ThreadID: ovThread.ID, Status: harness.RunRunning},
		})
		tt.Frame()

		dotRect, okDot := tt.Find("Tab status agent:overview")
		if !okDot {
			t.Fatal("expected Overview status dot inside its text tab")
		}
		ovRectAfter, _ := tt.Find("Overview")
		plRectAfter, _ := tt.Find("Playlist")
		if math.Abs(float64(ovRectAfter.W-ovRect.W)) > 0.5 || math.Abs(float64(plRectAfter.X-plRect.X)) > 0.5 {
			t.Fatalf("status dot caused layout shift: ov %+v->%+v pl %+v->%+v", ovRect, ovRectAfter, plRect, plRectAfter)
		}
		if dotRect.X < ovRectAfter.X || dotRect.X+dotRect.W > ovRectAfter.X+ovRectAfter.W ||
			dotRect.Y < ovRectAfter.Y || dotRect.Y+dotRect.H > ovRectAfter.Y+ovRectAfter.H {
			t.Fatalf("status dot %+v falls outside Overview tab %+v", dotRect, ovRectAfter)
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

		// Selecting a chat on a narrow window scrolls its full tab into view.
		tt.Resize(360, 640)
		tt.Advance(260 * time.Millisecond)
		ctrl.OpenAgentFreeChat(chat.ID)
		tt.Frame()
		tt.Advance(500 * time.Millisecond)
		bar, okBar := tt.Find("Sidebar Tab Underline")
		track, okTrack := tt.Find("Sidebar Tab Track")
		chatRect, okChat := tt.Find("Color Notes")
		viewport, okViewport := tt.Find("Sidebar Tab Scroll")
		switcher, okSwitcher := tt.Find("Skills & tabs")
		if !okBar || !okTrack || !okChat || !okViewport || !okSwitcher {
			t.Fatalf("missing sidebar tab controls: bar=%v track=%v chat=%v viewport=%v switcher=%v", okBar, okTrack, okChat, okViewport, okSwitcher)
		}
		if chatRect.X < viewport.X || chatRect.X+chatRect.W > switcher.X {
			t.Fatalf("selected chat tab is clipped: chat=%+v viewport=%+v switcher=%+v", chatRect, viewport, switcher)
		}
		closeRect, okClose := tt.Find("Close Color Notes")
		if !okClose {
			t.Fatal("expected an independent close button for Color Notes")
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
		labelRect := tabLabelBounds(tt, "Color Notes", chatRect)
		if maxX < 0 || math.Abs(float64(minX)-float64(labelRect.X)) > 2 || math.Abs(float64(maxX+1)-float64(labelRect.X+labelRect.W)) > 2 {
			t.Fatalf("underline did not track Color Notes text separately from its close button: underline=[%d,%d] chat=%+v close=%+v track=%+v bar=%+v",
				minX, maxX, chatRect, closeRect, track, bar)
		}

		// Optional visual snapshot dump for manual inspection.
		if dumpDir := os.Getenv("BEEPLAYER_DUMP_SIDEBAR_TABBAR_DIR"); dumpDir != "" {
			tt.Resize(1100, 640)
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

}
