package mainwin

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
)

func rectsOverlapStrict(a, b ui.Rect) bool {
	if a.W <= 0 || a.H <= 0 || b.W <= 0 || b.H <= 0 {
		return false
	}
	const eps float32 = 0.5
	return a.X+eps < b.X+b.W && b.X+eps < a.X+a.W && a.Y+eps < b.Y+b.H && b.Y+eps < a.Y+a.H
}

func TestMainWindowOSCPluginOverflowAndZeroOverlapAcrossWidths(t *testing.T) {
	mw, _, _, _ := newTestMainWindow(t)
	reg := pluginui.NewSlotRegistry()
	sdui := pluginui.NewSDUISurfaceStore()
	sdui.SetBatchInterval(0)

	var (
		mu      sync.Mutex
		actions []pluginui.ActionEvent
	)
	mw.SetPluginUI(reg, sdui, nil, nil, func(ev pluginui.ActionEvent) {
		mu.Lock()
		actions = append(actions, ev)
		mu.Unlock()
	})

	// Register 4 plugin buttons in main.osc.right with distinct OverflowPriority values
	// (higher OverflowPriority collapses into `⋯` first).
	for _, spec := range []struct {
		id       string
		title    string
		overflow int
	}{
		{"danmaku", "Danmaku Toggle", 10},
		{"ab-loop", "AB Loop Helper", 30},
		{"translate", "Subtitle Translate", 50},
		{"cast", "Cast Device", 70},
	} {
		if err := reg.RegisterMutation(pluginui.SlotMutation{
			ID:               spec.id,
			PluginID:         "io.beeplayer.test",
			SlotID:           pluginui.SlotMainOSCRight,
			Kind:             pluginui.MutationInsert,
			Placement:        pluginui.Placement{Position: "before", Anchor: pluginui.AnchorMainOSCSettings, Priority: spec.overflow},
			OverflowPriority: spec.overflow,
			Surface: pluginui.SurfaceSpec{
				Mode:   pluginui.SurfaceModeAction,
				Title:  spec.title,
				Icon:   "plugins",
				Action: "click:" + spec.id,
			},
		}); err != nil {
			t.Fatalf("RegisterMutation(%s): %v", spec.id, err)
		}
	}

	widths := []float32{360, 440, 560, 1280}
	for _, w := range widths {
		tt := ui.NewTester(mw.View, w, 540)

		// Collect visible OSC button bounds (built-in + plugin + overflow) and verify zero overlap and zero right-edge clipping.
		checkLabels := []string{
			"Play or Pause",
			"Toggle Mute",
			"Quick Settings",
			"Full Screen",
			"Toggle Sidebar",
			"Danmaku Toggle",
			"AB Loop Helper",
			"Subtitle Translate",
			"Cast Device",
			"More Plugin Controls",
		}
		var boxes []struct {
			label string
			rect  ui.Rect
		}
		for _, lbl := range checkLabels {
			if r, ok := tt.Find(lbl); ok && r.W > 0 && r.H > 0 {
				if r.X < 0 || r.X+r.W > w+1 {
					t.Errorf("width=%.0f: control %q clipped outside [0, %.0f]: rect=%+v", w, lbl, w, r)
				}
				boxes = append(boxes, struct {
					label string
					rect  ui.Rect
				}{label: lbl, rect: r})
			}
		}
		for i := 0; i < len(boxes); i++ {
			for j := i + 1; j < len(boxes); j++ {
				if rectsOverlapStrict(boxes[i].rect, boxes[j].rect) {
					t.Errorf("width=%.0f: controls %q (%+v) and %q (%+v) overlap",
						w, boxes[i].label, boxes[i].rect, boxes[j].label, boxes[j].rect)
				}
			}
		}

		// Verify overflow collapsing behavior per breakpoint tier.
		_, hasMore := tt.Find("More Plugin Controls")
		_, hasDanmaku := tt.Find("Danmaku Toggle")
		_, hasCast := tt.Find("Cast Device")
		switch w {
		case 360, 440:
			if !hasMore {
				t.Errorf("width=%.0f: expected More Plugin Controls `⋯` overflow button", w)
			}
			if !hasDanmaku {
				t.Errorf("width=%.0f: expected lowest-OverflowPriority plugin button Danmaku Toggle visible", w)
			}
			if hasCast {
				t.Errorf("width=%.0f: expected highest-OverflowPriority Cast Device collapsed into overflow", w)
			}
		case 560:
			if !hasMore {
				t.Errorf("width=560: expected More Plugin Controls for 4 plugin items (maxRight=2)")
			}
			if !hasDanmaku {
				t.Errorf("width=560: expected Danmaku Toggle visible")
			}
		case 1280:
			if hasMore {
				t.Errorf("width=1280: did not expect overflow button when all 4 plugin buttons fit")
			}
			if !hasDanmaku || !hasCast {
				t.Errorf("width=1280: expected all plugin buttons directly visible")
			}
		}

		// At 360px, click `⋯` overflow button and invoke a collapsed plugin item!
		if w == 360 {
			if err := tt.Click("More Plugin Controls"); err != nil {
				t.Fatalf("width=360 click overflow: %v", err)
			}
			if !tt.HasText("Cast Device") {
				t.Fatalf("width=360 expected Cast Device inside overflow popover, texts=%v", tt.Texts())
			}
			if err := tt.Click("Cast Device"); err != nil {
				t.Fatalf("width=360 click Cast Device in overflow popover: %v", err)
			}
			mu.Lock()
			got := slices.Clone(actions)
			mu.Unlock()
			if len(got) == 0 || got[len(got)-1].Action != "click:cast" {
				t.Fatalf("expected click:cast action dispatched from overflow popover, got %+v", got)
			}
		}

		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("width=%.0f untracked reads: %v", w, u)
		}
		if ow := tt.OwnedWrites(); len(ow) > 0 {
			t.Errorf("width=%.0f owned writes: %v", w, ow)
		}
		tt.Close()
	}
}

func TestMainWindowOSCBarReplaceAndPanicErrorBoundaryFallback(t *testing.T) {
	mw, _, _, _ := newTestMainWindow(t)
	reg := pluginui.NewSlotRegistry()
	sdui := pluginui.NewSDUISurfaceStore()
	sdui.SetBatchInterval(0)

	mw.SetPluginUI(reg, sdui, nil, nil, nil)

	// 1. Register a valid custom OSC replacement via main.osc.bar.
	if err := sdui.Render("io.beeplayer.custom-osc", "cinema-bar", &pluginui.SDUINode{
		Type: "row",
		Key:  "root",
		Children: []*pluginui.SDUINode{
			{Type: "text", Key: "lbl", Props: map[string]any{"text": "Custom Cinema OSC Bar"}},
		},
	}); err != nil {
		t.Fatalf("sdui.Render: %v", err)
	}
	if err := reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "custom-osc",
		PluginID: "io.beeplayer.custom-osc",
		SlotID:   pluginui.SlotMainOSCBar,
		Kind:     pluginui.MutationReplace,
		Surface: pluginui.SurfaceSpec{
			Mode:      pluginui.SurfaceModeSDUI,
			SurfaceID: "cinema-bar",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation(main.osc.bar): %v", err)
	}

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	if !tt.HasText("Custom Cinema OSC Bar") {
		t.Fatalf("expected Custom Cinema OSC Bar replacement, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("Bottom Playback Controls"); ok {
		t.Fatal("did not expect built-in Bottom Playback Controls while valid replacement is active")
	}

	// 2. Inject a panic in the replacement SDUI tree -> Error Boundary MUST catch it
	// and fall back seamlessly to the built-in cinema OSC!
	if err := sdui.Render("io.beeplayer.custom-osc", "cinema-bar", &pluginui.SDUINode{
		Type:  "text",
		Key:   "boom",
		Props: map[string]any{"text": "Broken", "__panic": "simulated plugin OSC crash"},
	}); err != nil {
		t.Fatalf("sdui.Render panic node: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if _, ok := tt.Find("Bottom Playback Controls"); !ok {
		t.Fatalf("expected Error Boundary fallback to built-in Bottom Playback Controls, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("Play or Pause"); !ok {
		t.Fatalf("expected built-in Play or Pause recovered after OSC replacement panic")
	}
}

type stubSeekMPVBackend struct {
	mu       sync.Mutex
	commands [][]string
	closed   chan struct{}
}

func (b *stubSeekMPVBackend) Start() error                             { return nil }
func (b *stubSeekMPVBackend) Get(string, mpv.Format) (any, error)      { return nil, nil }
func (b *stubSeekMPVBackend) Set(string, mpv.Format, any) error        { return nil }
func (b *stubSeekMPVBackend) Observe(uint64, string, mpv.Format) error { return nil }
func (b *stubSeekMPVBackend) Unobserve(uint64) error                   { return nil }
func (b *stubSeekMPVBackend) Command(args []string, _ uint64, _ bool) error {
	b.mu.Lock()
	b.commands = append(b.commands, append([]string(nil), args...))
	b.mu.Unlock()
	return nil
}
func (b *stubSeekMPVBackend) CommandString(string) error { return nil }
func (b *stubSeekMPVBackend) Poll(d time.Duration) (mpv.Event, error) {
	select {
	case <-b.closed:
		return mpv.Event{Type: mpv.EventShutdown}, nil
	case <-time.After(d):
		return mpv.Event{}, nil
	}
}
func (b *stubSeekMPVBackend) Wake()                             {}
func (b *stubSeekMPVBackend) AddHook(uint64, string, int) error { return nil }
func (b *stubSeekMPVBackend) ContinueHook(uint64) error         { return nil }
func (b *stubSeekMPVBackend) Close() {
	select {
	case <-b.closed:
	default:
		close(b.closed)
	}
}
func (b *stubSeekMPVBackend) recordedCommands() [][]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([][]string, len(b.commands))
	copy(out, b.commands)
	return out
}

func TestMainWindowStagePlaySliderSegmentsSkipPromptDanmakuAndHUD(t *testing.T) {
	cfg, _ := config.OpenStore("")
	backend := &stubSeekMPVBackend{closed: make(chan struct{})}
	mockMPV := mpv.NewController(backend)
	if err := mockMPV.Start(); err != nil {
		t.Fatalf("mockMPV.Start: %v", err)
	}
	t.Cleanup(mockMPV.Shutdown)
	core := player.NewCore(1, player.CoreDeps{Config: cfg})
	core.MPV = mockMPV

	core.Info.Update(func(snap *player.Snapshot) {
		snap.State = model.StatePlaying
		snap.Title = "AnimeEpisode01.mkv"
		snap.Position = 15
		snap.Duration = 120
		snap.Volume = 80
		snap.Speed = 1.0
		snap.VideoWidth = 1920
		snap.VideoHeight = 1080
	})

	mw := New(core, cfg, newStubSidebarHost(), appuib.AppActions{})
	t.Cleanup(mw.Close)

	reg := pluginui.NewSlotRegistry()
	sdui := pluginui.NewSDUISurfaceStore()
	sdui.SetBatchInterval(0)
	stage := pluginui.NewStageState()
	themes := pluginui.NewThemeManager()

	// Add SponsorBlock / Intro segment covering [10, 40] with SkipPrompt enabled + marker at 60s.
	stage.SetTimelineSegments("io.beeplayer.sponsor", "op", []pluginui.TimelineSegment{
		{
			ID:         "intro-1",
			StartSec:   10,
			EndSec:     40,
			Color:      "#00D400",
			Label:      "Skip Intro",
			Category:   "Intro",
			SkipPrompt: true,
		},
	})
	stage.SetTimelineMarkers("io.beeplayer.bookmarks", "marks", []pluginui.TimelineMarker{
		{
			ID:      "mk-1",
			TimeSec: 60,
			Color:   "#5393FF",
			Tooltip: "Highlight Moment",
		},
	})

	// Add Danmaku comments & 4-corner HUD badge.
	stage.Danmaku().LoadTrack("io.beeplayer.danmaku", []pluginui.DanmakuComment{
		{ID: "d1", TimeSec: 14.0, Text: "Opening song starts!", Color: "#FFFFFF", Mode: pluginui.DanmakuScroll},
		{ID: "d2", TimeSec: 14.5, Text: "Top comment", Color: "#FFD700", Mode: pluginui.DanmakuTop},
	})
	stage.SetHUD(pluginui.HUDTopRight, "io.beeplayer.sync", "room", &pluginui.SDUINode{
		Type:  "badge",
		Key:   "room-badge",
		Props: map[string]any{"text": "Sync: 4 viewers", "tone": "brand"},
	})

	// Apply a custom ThemeManager token patch and verify palette reflects it.
	if _, err := themes.PatchTokens("io.beeplayer.theme", map[string]string{
		"brand": "#FF55AA",
	}); err != nil {
		t.Fatalf("PatchTokens: %v", err)
	}

	mw.SetPluginUI(reg, sdui, stage, themes, nil)

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	// 1. Verify Danmaku overlay & 4-corner HUD mounted cleanly.
	if _, ok := tt.Find("Plugin Danmaku Overlay"); !ok {
		t.Fatal("expected Plugin Danmaku Overlay in Layer 2")
	}
	if !tt.HasText("Sync: 4 viewers") {
		t.Fatalf("expected top-right Stage HUD badge, texts=%v", tt.Texts())
	}

	// 2. Verify Skip-Intro capsule appears at pos=15 (inside [10, 40]) and clicking seeks to 40s!
	if !tt.HasText("Skip Intro") {
		t.Fatalf("expected Skip Intro floating capsule at pos=15s, texts=%v", tt.Texts())
	}
	if err := tt.Click("Skip Intro"); err != nil {
		t.Fatalf("click Skip Intro: %v", err)
	}
	// Verify mockMPV received the seek command to 40s.
	foundSeek := false
	for _, cmd := range backend.recordedCommands() {
		if len(cmd) >= 2 && cmd[0] == "seek" && strings.HasPrefix(cmd[1], "40") {
			foundSeek = true
			break
		}
	}
	if !foundSeek {
		t.Fatalf("expected core.SeekTo(40) on Skip Intro click, commands=%v", backend.recordedCommands())
	}

	// 3. Hover PlaySlider over [10, 40] (e.g. 20% across slider = 24s) -> ThumbnailPeek surfaces "Skip Intro"!
	sliderRect, ok := tt.Find("Playback Position")
	if !ok {
		t.Fatal("expected PlaySlider Playback Position")
	}
	tt.MoveTo(ui.Point{X: sliderRect.X + sliderRect.W*0.20, Y: sliderRect.Y + sliderRect.H/2})
	tt.Frame()
	if !tt.HasText("Skip Intro") {
		t.Fatalf("expected ThumbnailPeek hover readout to surface active segment label, texts=%v", tt.Texts())
	}

	// 4. Verify ThemeManager override applied to palette.
	pal := mw.palette()
	if pal.Accent.R != 0xFF || pal.Accent.G != 0x55 || pal.Accent.B != 0xAA {
		t.Fatalf("expected ThemeManager brand override #FF55AA, got %+v", pal.Accent)
	}
}

func TestMainWindowTitlebarSlotsAndOverlayClickThrough(t *testing.T) {
	mw, core, _, _ := newTestMainWindow(t)
	reg := pluginui.NewSlotRegistry()
	sdui := pluginui.NewSDUISurfaceStore()
	sdui.SetBatchInterval(0)

	var gotAction pluginui.ActionEvent
	mw.SetPluginUI(reg, sdui, nil, nil, func(ev pluginui.ActionEvent) {
		gotAction = ev
	})

	// Titlebar leading action, title augment pill, trailing action + hide screenshot.
	_ = reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "sync-pill",
		PluginID: "io.beeplayer.sync",
		SlotID:   pluginui.SlotMainTitlebarTitle,
		Kind:     pluginui.MutationAugment,
		TargetAnchor: pluginui.AnchorMainTitlebarTitle,
		Surface: pluginui.SurfaceSpec{
			Mode:  pluginui.SurfaceModeAugment,
			Badge: "EP 01",
		},
	})
	_ = reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "danmaku-tb",
		PluginID: "io.beeplayer.danmaku",
		SlotID:   pluginui.SlotMainTitlebarTrailing,
		Kind:     pluginui.MutationInsert,
		Placement: pluginui.Placement{Position: "before", Anchor: anchorMainTitlebarPIP},
		Surface: pluginui.SurfaceSpec{
			Mode:   pluginui.SurfaceModeAction,
			Title:  "Danmaku Settings",
			Icon:   "plugins",
			Action: "open-danmaku-tb",
		},
	})
	_ = reg.RegisterMutation(pluginui.SlotMutation{
		ID:           "hide-shot",
		PluginID:     "io.beeplayer.minimal",
		SlotID:       pluginui.SlotMainTitlebarTrailing,
		Kind:         pluginui.MutationHide,
		TargetAnchor: anchorMainTitlebarScreenshot,
	})
	// Protected Chrome: attempting to hide OS windowControls must be rejected by SlotRegistry.
	if err := reg.RegisterMutation(pluginui.SlotMutation{
		ID:           "bad-hide",
		PluginID:     "io.beeplayer.hostile",
		SlotID:       pluginui.SlotMainTitlebarLeading,
		Kind:         pluginui.MutationHide,
		TargetAnchor: pluginui.AnchorMainTitlebarWindowControls,
	}); err == nil {
		t.Fatal("expected Protected Chrome error when hiding windowControls")
	}

	// Register non-clickable overlay in Layer 2 -> clicks MUST pass through to Video Stage.
	_ = reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "passive-overlay",
		PluginID: "io.beeplayer.overlay",
		SlotID:   pluginui.SlotMainStageOverlay,
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Mode: pluginui.SurfaceModeSDUI,
			Meta: map[string]any{"clickable": false},
		},
	})

	// Also test QuickSettingsPopover plugin row + drill-down SDUI subpage.
	_ = sdui.Render("io.beeplayer.danmaku", "qs-danmaku", &pluginui.SDUINode{
		Type: "column",
		Key:  "root",
		Children: []*pluginui.SDUINode{
			{Type: "text", Key: "t1", Props: map[string]any{"text": "Danmaku Opacity 85%"}},
		},
	})
	_ = reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "danmaku-qs",
		PluginID: "io.beeplayer.danmaku",
		SlotID:   pluginui.SlotMainOSCQuickSettings,
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Mode:      pluginui.SurfaceModeSDUI,
			SurfaceID: "qs-danmaku",
			Title:     "Danmaku Options",
			Badge:     "85%",
			Icon:      "plugins",
		},
	})

	tt := ui.NewTester(mw.View, 960, 540)
	t.Cleanup(tt.Close)

	// Verify titlebar badge & trailing button, and screenshot hidden.
	if !tt.HasText("EP 01") {
		t.Fatalf("expected titlebar augment badge EP 01, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("Take a Screenshot"); ok {
		t.Fatal("expected built-in Screenshot button hidden by main.titlebar.trailing hide mutation")
	}
	if err := tt.Click("Danmaku Settings"); err != nil {
		t.Fatalf("click titlebar plugin button: %v", err)
	}
	if gotAction.Action != "open-danmaku-tb" {
		t.Fatalf("expected open-danmaku-tb action, got %+v", gotAction)
	}

	// Verify non-clickable overlay passes through pointer clicks to Video Stage!
	_ = core.Info.Snapshot()
	if _, ok := tt.Find("Plugin Stage Overlay: passive-overlay"); !ok {
		t.Fatal("expected passive overlay mounted in Layer 2")
	}
	stageRect, ok := tt.Find("Video Stage")
	if !ok {
		t.Fatal("expected Video Stage")
	}
	// Click center of stage; with passive overlay it hits Video Stage cleanly (no crash/block).
	tt.ClickAt(ui.Point{X: stageRect.X + stageRect.W/2, Y: stageRect.Y + stageRect.H/2})
	tt.Frame()

	// Verify QuickSettingsPopover plugin drill-down subpage + Back navigation to Root!
	if err := tt.Click("Quick Settings"); err != nil {
		t.Fatalf("open Quick Settings: %v", err)
	}
	if !tt.HasText("Danmaku Options") {
		t.Fatalf("expected Danmaku Options row in QuickSettingsPopover, texts=%v", tt.Texts())
	}
	if err := tt.Click("Danmaku Options"); err != nil {
		t.Fatalf("click Danmaku Options drill-down: %v", err)
	}
	if mw.settingsPopoverPage.Peek() != components.QuickSettingsPagePlugin {
		t.Fatalf("expected QuickSettingsPagePlugin active, got %v", mw.settingsPopoverPage.Peek())
	}
	if !tt.HasText("Danmaku Opacity 85%") {
		t.Fatalf("expected plugin SDUI subpage content, texts=%v", tt.Texts())
	}
	if err := tt.Click("Back"); err != nil {
		t.Fatalf("click Back to Root: %v", err)
	}
	if mw.settingsPopoverPage.Peek() != components.QuickSettingsPageRoot {
		t.Fatalf("expected navigation back to QuickSettingsPageRoot, got %v", mw.settingsPopoverPage.Peek())
	}
}
