package sidebar

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
)

func TestSidebarEmptyStatesBehaviorAndHygiene(t *testing.T) {
	i18n.ApplyLocale("en")
	t.Cleanup(func() { i18n.ApplyLocale("en") })

	t.Run("playlist empty state exposes Add File and Add URL and clears filter on no matches", func(t *testing.T) {
		cfg := openTestConfig(t)
		core := player.NewCore(1, player.CoreDeps{})
		var addFileClicks, addURLClicks int
		ctrl := New(core, cfg, nil, beeui.AppActions{
			OpenFileDialog: func(bool) { addFileClicks++ },
			OpenURLWindow:  func(bool) { addURLClicks++ },
		})
		t.Cleanup(ctrl.Close)
		ctrl.Show(beeui.SidebarPlaylist)

		tt := ui.NewTester(ctrl.RenderTrailing, 420, 640)
		t.Cleanup(tt.Close)
		tt.Frame()

		if !tt.HasText("Playlist is empty") {
			t.Fatalf("expected empty playlist title, texts=%v", tt.Texts())
		}
		if _, found := tt.Find("Filter Playlist"); found {
			t.Fatal("expected search bar hidden when playlist has zero items")
		}
		if err := tt.Click("Add File"); err != nil {
			t.Fatalf("click Add File: %v", err)
		}
		if err := tt.Click("Add URL"); err != nil {
			t.Fatalf("click Add URL: %v", err)
		}
		if addFileClicks != 1 || addURLClicks != 1 {
			t.Fatalf("expected addFile=1 addURL=1, got %d %d", addFileClicks, addURLClicks)
		}

		// Populate items and filter to zero matches -> shows search-empty state + Reset Playlist Search CTA.
		core.Info.Update(func(sn *player.Snapshot) {
			sn.Playlist = []model.PlaylistItem{
				{Filename: "/movies/alpha.mp4", Title: "Alpha Episode"},
			}
		})
		tt.Frame()
		if !tt.HasText("Alpha Episode") {
			t.Fatalf("expected populated playlist row, texts=%v", tt.Texts())
		}
		if err := tt.Click("Filter Playlist"); err != nil {
			t.Fatalf("focus filter input: %v", err)
		}
		tt.Type("zzzz-no-match")
		tt.Frame()
		if !tt.HasText("No matching items") {
			t.Fatalf("expected no-matches empty state, texts=%v", tt.Texts())
		}
		if err := tt.Click("Reset Playlist Search"); err != nil {
			t.Fatalf("click Reset Playlist Search: %v", err)
		}
		tt.Frame()
		if !tt.HasText("Alpha Episode") {
			t.Fatalf("expected playlist restored after clearing search, texts=%v", tt.Texts())
		}

		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("untracked signal reads: %v", u)
		}
		if ow := tt.OwnedWrites(); len(ow) > 0 {
			t.Errorf("owned signal writes: %v", ow)
		}
	})

	t.Run("plugins empty state opens plugin settings page", func(t *testing.T) {
		cfg := openTestConfig(t)
		core := player.NewCore(1, player.CoreDeps{})
		var openedPage string
		ctrl := New(core, cfg, nil, beeui.AppActions{
			OpenSettingsWindow: func(pageID string) { openedPage = pageID },
		})
		t.Cleanup(ctrl.Close)
		ctrl.Show(beeui.SidebarPlugins)

		tt := ui.NewTester(ctrl.RenderTrailing, 420, 640)
		t.Cleanup(tt.Close)
		tt.Frame()

		if !tt.HasText("No plugin sidebar tabs active") {
			t.Fatalf("expected plugins empty title, texts=%v", tt.Texts())
		}
		if err := tt.Click("Manage Plugins…"); err != nil {
			t.Fatalf("click Manage Plugins…: %v", err)
		}
		if openedPage != "plugin" {
			t.Fatalf("expected OpenSettingsWindow(\"plugin\"), got %q", openedPage)
		}
		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("untracked signal reads: %v", u)
		}
		if ow := tt.OwnedWrites(); len(ow) > 0 {
			t.Errorf("owned signal writes: %v", ow)
		}
	})

	t.Run("agent empty states render cleanly across overview, zero-config, skills, chat, and history", func(t *testing.T) {
		cfg := openTestConfig(t)
		core := player.NewCore(1, player.CoreDeps{})
		core.Info.Update(func(sn *player.Snapshot) {
			sn.State = model.StatePlaying
			sn.CurrentURL = "/movies/demo.mp4"
			sn.Title = "Demo"
		})
		var openedPage string
		ctrl := New(core, cfg, nil, beeui.AppActions{
			OpenSettingsWindow: func(pageID string) { openedPage = pageID },
		})
		t.Cleanup(ctrl.Close)
		ctrl.SetAgentService(newTestAgentService(t, false))
		ctrl.OpenAgentOverview()

		tt := ui.NewTester(ctrl.RenderTrailing, 420, 680)
		t.Cleanup(tt.Close)
		tt.Frame()

		if !tt.HasText("Configure AI Provider or Local CLI") {
			t.Fatalf("expected zero-config title, texts=%v", tt.Texts())
		}
		if err := tt.Click("Manage AI Settings…"); err != nil {
			t.Fatalf("click Manage AI Settings…: %v", err)
		}
		if openedPage != "ai" {
			t.Fatalf("expected OpenSettingsWindow(\"ai\"), got %q", openedPage)
		}

		// Configured service: Overview, Skill, New Chat, and History empty states.
		ctrl2 := New(core, cfg, nil, beeui.AppActions{})
		t.Cleanup(ctrl2.Close)
		ctrl2.SetAgentService(newTestAgentService(t, true))
		ctrl2.OpenAgentOverview()

		tt2 := ui.NewTester(ctrl2.RenderTrailing, 420, 680)
		t.Cleanup(tt2.Close)
		tt2.Frame()
		if !tt2.HasText("Video Overview") {
			t.Fatalf("expected overview empty state, texts=%v", tt2.Texts())
		}

		ctrl2.OpenAgentSkill("create-mindmap")
		tt2.Frame()
		if !tt2.HasText("Run Mind Map") {
			t.Fatalf("expected skill empty CTA, texts=%v", tt2.Texts())
		}

		if err := tt2.Click("New chat"); err != nil {
			t.Fatalf("click New chat: %v", err)
		}
		tt2.Frame()
		if !tt2.HasText("Ask anything about this video") {
			t.Fatalf("expected chat empty state, texts=%v", tt2.Texts())
		}

		ctrl2.agentShell.mu.Lock()
		ctrl2.agentShell.allThreads = nil
		ctrl2.agentShell.mu.Unlock()
		ctrl2.agentShell.historyRev.Update(func(v uint64) uint64 { return v + 1 })
		ctrl2.agentShell.historyOpen.Set(true)
		tt2.Frame()
		if !tt2.HasText("No conversations yet") {
			t.Fatalf("expected history empty state, texts=%v", tt2.Texts())
		}

		if u := tt2.Untracked(); len(u) > 0 {
			t.Errorf("untracked signal reads: %v", u)
		}
		if ow := tt2.OwnedWrites(); len(ow) > 0 {
			t.Errorf("owned signal writes: %v", ow)
		}
	})

	t.Run("review markers and subclips empty states render cleanly and clear filters", func(t *testing.T) {
		cfg := openTestConfig(t)
		core := player.NewCore(1, player.CoreDeps{})
		ctrl := New(core, cfg, nil, beeui.AppActions{})
		t.Cleanup(ctrl.Close)

		clipSig := ui.NewSignal(&store.Clip{ID: "c1", Path: "/clips/shot.mov", FPSNum: 24, FPSDen: 1})
		markersSig := ui.NewSignalFunc([]store.Marker(nil), nil)
		subclipsSig := ui.NewSignalFunc([]store.Subclip(nil), nil)
		ctrl.SetReviewMarkers(clipSig, markersSig, subclipsSig, uireview.MarkersPaneActions{})
		ctrl.ShowReviewMarkersTab()

		tt := ui.NewTester(ctrl.RenderTrailing, 420, 680)
		t.Cleanup(tt.Close)
		tt.Frame()

		if !tt.HasText("No markers yet") {
			t.Fatalf("expected markers empty title, texts=%v", tt.Texts())
		}

		// Add a VFX marker then filter to Audio -> filtered empty state with Clear Filters button.
		markersSig.Set([]store.Marker{
			{ID: "m1", ClipID: "c1", FrameNum: 24, TimeSec: 1.0, Category: "vfx", ColorLabel: "blue", Body: "Clean plate"},
		})
		tt.Frame()
		if err := tt.Click("Filter Category Audio"); err != nil {
			t.Fatalf("click Audio filter: %v", err)
		}
		tt.Frame()
		if !tt.HasText("No matching markers") {
			t.Fatalf("expected filtered markers empty state, texts=%v", tt.Texts())
		}
		if err := tt.Click("Clear Filters"); err != nil {
			t.Fatalf("click Clear Filters: %v", err)
		}
		tt.Frame()
		if !tt.HasText("Clean plate") {
			t.Fatalf("expected marker restored after Clear Filters, texts=%v", tt.Texts())
		}

		// Switch to Subclips tab -> empty subclips state.
		if err := tt.Click("Markers Tab Subclips"); err != nil {
			t.Fatalf("click Subclips tab: %v", err)
		}
		tt.Frame()
		if !tt.HasText("No subclips yet") {
			t.Fatalf("expected subclips empty title, texts=%v", tt.Texts())
		}

		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("untracked signal reads: %v", u)
		}
		if ow := tt.OwnedWrites(); len(ow) > 0 {
			t.Errorf("owned signal writes: %v", ow)
		}
	})
}

func TestSidebarEmptyStatesVisualGallery(t *testing.T) {
	outDir := os.Getenv("BEEPLAYER_EMPTY_GALLERY_DIR")
	if outDir == "" {
		t.Skip("set BEEPLAYER_EMPTY_GALLERY_DIR to export sidebar empty-state screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", outDir, err)
	}
	t.Cleanup(func() { i18n.ApplyLocale("en") })

	save := func(name string, tt *ui.Tester) {
		t.Helper()
		tt.SetLocale("zh-Hans")
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		img := tt.Image()
		if img == nil {
			t.Fatalf("nil image for %s", name)
		}
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
	}

	makeCtrl := func(withProvider bool) (*Controller, *player.Core) {
		cfg := openTestConfig(t)
		i18n.ApplyLocale("zh-Hans")
		_ = cfg.Set(config.KeyDisableAnimations, true)
		core := player.NewCore(1, player.CoreDeps{})
		core.Info.Update(func(sn *player.Snapshot) {
			sn.State = model.StatePlaying
			sn.CurrentURL = "/movies/demo.mp4"
			sn.Title = "Demo Video"
		})
		ctrl := New(core, cfg, nil, beeui.AppActions{
			LoadExternalSubDialog: func(*player.Core) {},
			OpenFileDialog:        func(bool) {},
			OpenURLWindow:         func(bool) {},
			OpenSettingsWindow:    func(string) {},
		})
		t.Cleanup(ctrl.Close)
		ctrl.SetBelowWindowHeader(true)
		ctrl.SetTrailingWidth(420)
		ctrl.SetAgentService(newTestAgentService(t, withProvider))
		return ctrl, core
	}

	// 1. Transcript — No Subtitles (reference)
	{
		ctrl, _ := makeCtrl(true)
		ctrl.Show(beeui.SidebarTranscript)
		tt := ui.NewTesterWith(ctrl.RenderTrailing, 420, 680, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		save("01_transcript_no_subtitles.png", tt)
	}

	// 2. Transcript — Bitmap Subtitles
	{
		ctrl, core := makeCtrl(true)
		core.Info.Update(func(sn *player.Snapshot) {
			sn.SID = 1
			sn.SubTracks = []model.Track{
				{ID: 1, Type: model.TrackSub, Title: "English PGS", Lang: "en", Codec: "hdmv_pgs_subtitle", Selected: true},
			}
		})
		ctrl.Show(beeui.SidebarTranscript)
		tt := ui.NewTesterWith(ctrl.RenderTrailing, 420, 680, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		save("02_transcript_bitmap.png", tt)
	}

	// 3. Playlist — Empty Queue
	{
		ctrl, _ := makeCtrl(true)
		ctrl.Show(beeui.SidebarPlaylist)
		tt := ui.NewTesterWith(ctrl.RenderTrailing, 420, 680, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		save("03_playlist_empty.png", tt)
	}

	// 4. Playlist — Filter No Matches
	{
		ctrl, core := makeCtrl(true)
		core.Info.Update(func(sn *player.Snapshot) {
			sn.Playlist = []model.PlaylistItem{
				{Filename: "/movies/alpha.mp4", Title: "Alpha Episode"},
			}
		})
		ctrl.Show(beeui.SidebarPlaylist)
		tt := ui.NewTesterWith(ctrl.RenderTrailing, 420, 680, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		if err := tt.Click(i18n.T("sidebar.filterPlaylistLabel")); err != nil {
			t.Fatalf("click filter playlist: %v", err)
		}
		tt.Type("xyz")
		save("04_playlist_no_matches.png", tt)
	}

	// 5. Agent — Overview Empty
	{
		ctrl, _ := makeCtrl(true)
		ctrl.OpenAgentOverview()
		tt := ui.NewTesterWith(ctrl.RenderTrailing, 420, 680, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		save("05_agent_overview_empty.png", tt)
	}

	// 6. Agent — Zero Config
	{
		ctrl, _ := makeCtrl(false)
		ctrl.OpenAgentOverview()
		tt := ui.NewTesterWith(ctrl.RenderTrailing, 420, 680, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		save("06_agent_zero_config.png", tt)
	}

	// 7. Agent — Skill Mind Map
	{
		ctrl, _ := makeCtrl(true)
		ctrl.OpenAgentSkill("create-mindmap")
		tt := ui.NewTesterWith(ctrl.RenderTrailing, 420, 680, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		save("07_agent_skill_mindmap.png", tt)
	}

	// 8. Agent — Skill FAQ
	{
		ctrl, _ := makeCtrl(true)
		ctrl.OpenAgentSkill("generate-faq")
		tt := ui.NewTesterWith(ctrl.RenderTrailing, 420, 680, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		save("08_agent_skill_faq.png", tt)
	}

	// 9. Agent — Skill Translate
	{
		ctrl, _ := makeCtrl(true)
		ctrl.OpenAgentSkill("translate")
		tt := ui.NewTesterWith(ctrl.RenderTrailing, 420, 680, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		save("09_agent_skill_translate.png", tt)
	}

	// 10. Agent — Chat Empty
	{
		ctrl, _ := makeCtrl(true)
		ctrl.OpenAgentOverview()
		tt := ui.NewTesterWith(ctrl.RenderTrailing, 420, 680, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		tt.Frame()
		if err := tt.Click(i18n.T("sidebar.agent.newChat")); err != nil {
			t.Fatalf("click new chat: %v", err)
		}
		save("10_agent_chat_empty.png", tt)
	}

	// 11. Agent — History Empty
	{
		ctrl, _ := makeCtrl(true)
		ctrl.OpenAgentOverview()
		ctrl.agentShell.historyOpen.Set(true)
		tt := ui.NewTesterWith(ctrl.RenderTrailing, 420, 680, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		save("11_agent_history_empty.png", tt)
	}

	// 12. Plugins — Empty
	{
		ctrl, _ := makeCtrl(true)
		ctrl.Show(beeui.SidebarPlugins)
		tt := ui.NewTesterWith(ctrl.RenderTrailing, 420, 680, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		save("12_plugins_empty.png", tt)
	}

	// 13, 14, 17. Review Markers — Empty, Filtered Empty, & Subclips Empty
	{
		ctrl, _ := makeCtrl(true)
		clipSig := ui.NewSignal(&store.Clip{ID: "c1", Path: "/clips/shot.mov", FPSNum: 24, FPSDen: 1})
		markersSig := ui.NewSignalFunc([]store.Marker(nil), nil)
		subclipsSig := ui.NewSignalFunc([]store.Subclip(nil), nil)
		ctrl.SetReviewMarkers(clipSig, markersSig, subclipsSig, uireview.MarkersPaneActions{})
		ctrl.ShowReviewMarkersTab()
		tt := ui.NewTesterWith(ctrl.RenderTrailing, 420, 680, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		save("13_review_markers_empty.png", tt)

		markersSig.Set([]store.Marker{
			{ID: "m1", ClipID: "c1", FrameNum: 24, TimeSec: 1.0, Category: "vfx", ColorLabel: "blue", Body: "Clean plate"},
		})
		tt.Frame()
		_ = tt.Click("Filter Category Audio")
		save("17_review_markers_no_matches.png", tt)

		_ = tt.Click("Markers Tab Subclips")
		save("14_review_subclips_empty.png", tt)
	}

	// 15. Compact MiniPlayer Empty Playlist
	{
		cfg := openTestConfig(t)
		i18n.ApplyLocale("zh-Hans")
		snapSig := ui.NewSignalFunc(player.Snapshot{}, nil)
		tt := ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#0A0A0B"))).Children(func() {
				RenderPlaylistPanel(nil, cfg, beeui.AppActions{
					OpenFileDialog: func(bool) {},
					OpenURLWindow:  func(bool) {},
				}, snapSig, true)
			})
		}, 320, 290, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		save("15_playlist_compact_empty.png", tt)
	}

	// 16. Agent — Default Skill (Bullet Points)
	{
		ctrl, _ := makeCtrl(true)
		ctrl.OpenAgentSkill("bullet-points")
		tt := ui.NewTesterWith(ctrl.RenderTrailing, 420, 680, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		save("16_agent_skill_default.png", tt)
	}
}
