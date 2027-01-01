package pluginui

import (
	"fmt"
	"math"
	"testing"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func TestStageTimelineSegmentsMarkersAndHUD(t *testing.T) {
	stage := NewStageState()

	stage.SetTimelineSegments("io.test.sb", "sponsorblock", []TimelineSegment{
		{ID: "intro", StartSec: 30, EndSec: 120, Color: "#00D400", Label: "Skip Intro", Category: "intro", SkipPrompt: true},
		{ID: "sponsor", StartSec: 300, EndSec: 360, Color: "#8B5CF6", Label: "Sponsor", Category: "sponsor", AutoSkip: true},
	})
	stage.SetTimelineMarkers("io.test.sb", "bookmarks", []TimelineMarker{
		{ID: "m1", TimeSec: 180, Color: "#5393FF", Tooltip: "Boss Fight"},
	})

	hits := stage.SegmentsAt(45)
	if len(hits) != 1 || hits[0].ID != "intro" {
		t.Fatalf("SegmentsAt(45) = %+v, want [intro]", hits)
	}
	skipSeg, ok := stage.ActiveSkipSegment(45)
	if !ok || skipSeg.ID != "intro" {
		t.Fatalf("ActiveSkipSegment(45) = %+v ok=%v, want intro", skipSeg, ok)
	}
	if _, ok := stage.ActiveSkipSegment(200); ok {
		t.Fatal("expected no active skip segment at 200s")
	}

	mk, ok := stage.MarkerNear(181.5, 2.0)
	if !ok || mk.ID != "m1" {
		t.Fatalf("MarkerNear(181.5, 2.0) = %+v ok=%v, want m1", mk, ok)
	}
	if _, ok := stage.MarkerNear(190, 2.0); ok {
		t.Fatal("expected no marker near 190s")
	}

	// Render timeline segments & markers via real MyGo ui.RenderDraw painter.
	var segCount, mkCount int
	img := ui.RenderDraw(400, 24, 1, func(p *ui.Painter, r ui.Rect) {
		track := ui.Rect{X: 10, Y: 10, W: 380, H: 4}
		segCount = stage.DrawTimelineSegments(p, track, 600)
		mkCount = stage.DrawTimelineMarkers(p, track, 600)
	})
	if img == nil || segCount != 2 || mkCount != 1 {
		t.Fatalf("RenderDraw timeline failed: segCount=%d mkCount=%d", segCount, mkCount)
	}

	// Test SkipPrompt capsule + 4-corner HUD rendering with ui.NewTester.
	stage.SetHUD(HUDTopRight, "io.test.sb", "stats", &SDUINode{
		Type:  "badge",
		Key:   "hud-badge",
		Props: map[string]any{"text": "60 FPS", "tone": "brand"},
	})
	skipped := false
	dismissed := false
	tt := ui.NewTester(func() {
		ui.Themed(studio.DarkUITheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			RenderStageHUD(stage, RenderContext{VisualStyle: SurfaceStyleCinema})
			ui.Box().Style(s.Position(s.Absolute), s.Right(16), s.Bottom(24)).Children(func() {
				RenderSkipPrompt(skipSeg, func() { skipped = true }, func() { dismissed = true })
			})
		})
	}, 800, 450)
	defer tt.Close()
	tt.Frame()

	if _, ok := tt.Find("Stage HUD top-right"); !ok {
		t.Fatal("Stage HUD top-right not rendered")
	}
	if _, ok := tt.Find("Skip Intro"); !ok {
		t.Fatal("Skip Intro button not found")
	}
	tt.Click("Skip Intro")
	if _, ok := tt.Find("Dismiss Skip Prompt"); !ok {
		t.Fatal("Dismiss Skip Prompt button not found")
	}
	tt.Click("Dismiss Skip Prompt")
	if !skipped || !dismissed {
		t.Fatalf("SkipPrompt callbacks did not fire: skipped=%v dismissed=%v", skipped, dismissed)
	}

	// UnregisterPlugin clears everything.
	stage.UnregisterPlugin("io.test.sb")
	if len(stage.AllSegments()) != 0 || len(stage.HUDItems(HUDTopRight)) != 0 {
		t.Fatal("expected StageState.UnregisterPlugin to clear segments and HUD items")
	}
}

func TestDanmakuEngineLaneAllocationPauseSpeedAndFilter(t *testing.T) {
	eng := NewDanmakuEngine()
	eng.SetConfig(DanmakuConfig{
		Visible:         true,
		Opacity:         0.9,
		FontSize:        22,
		Speed:           1.0,
		AreaRatio:       0.7,
		BlockedKeywords: []string{"spoiler"},
	})

	// Load overlapping scroll, top, and bottom comments plus a blocked keyword comment.
	eng.LoadTrack("io.test.dm", []DanmakuComment{
		{ID: "s1", TimeSec: 10.0, Text: "First scrolling comment", Mode: DanmakuScroll},
		{ID: "s2", TimeSec: 10.1, Text: "Second scrolling comment", Mode: DanmakuScroll},
		{ID: "s3", TimeSec: 10.2, Text: "Third scrolling comment", Mode: DanmakuScroll},
		{ID: "t1", TimeSec: 10.0, Text: "Top 1", Mode: DanmakuTop},
		{ID: "t2", TimeSec: 10.5, Text: "Top 2", Mode: DanmakuTop},
		{ID: "b1", TimeSec: 10.0, Text: "Bottom 1", Mode: DanmakuBottom},
		{ID: "b2", TimeSec: 10.5, Text: "Bottom 2", Mode: DanmakuBottom},
		{ID: "blk", TimeSec: 10.0, Text: "Huge SPOILER alert!", Mode: DanmakuScroll},
	})
	eng.Push("io.test.dm", []DanmakuComment{
		{ID: "live1", TimeSec: 10.8, Text: "Live WS comment!", Mode: DanmakuScroll},
	})

	items := eng.Frame(11.0, 1280, 720)
	if len(items) != 8 {
		t.Fatalf("expected 8 active non-blocked comments, got %d", len(items))
	}
	for _, it := range items {
		if it.Comment.ID == "blk" {
			t.Fatal("blocked keyword comment should have been filtered out")
		}
	}

	// Assert zero bounding-box overlap among comments of the same mode!
	for i := 0; i < len(items); i++ {
		for j := i + 1; j < len(items); j++ {
			a, b := items[i], items[j]
			if a.Comment.Mode != b.Comment.Mode {
				continue
			}
			overlapX := a.X < b.X+b.Width && b.X < a.X+a.Width
			overlapY := a.Y < b.Y+b.Height && b.Y < a.Y+a.Height
			if overlapX && overlapY {
				t.Errorf("overlapping same-mode danmaku %s and %s: (%v,%v,%v,%v) vs (%v,%v,%v,%v)",
					a.Comment.ID, b.Comment.ID, a.X, a.Y, a.Width, a.Height, b.X, b.Y, b.Width, b.Height)
			}
		}
	}

	// Pause freezes positions even as player clock advances.
	eng.SetPaused(true, 11.0)
	frozen1 := eng.Frame(11.0, 1280, 720)
	frozen2 := eng.Frame(14.0, 1280, 720)
	if len(frozen1) != len(frozen2) || math.Abs(float64(frozen1[0].X-frozen2[0].X)) > 0.01 {
		t.Fatalf("paused danmaku moved between frames: %v vs %v", frozen1[0].X, frozen2[0].X)
	}

	// Playback speed 2.0x moves scrolling comments farther left at same age.
	findByID := func(list []PositionedDanmaku, id string) (PositionedDanmaku, bool) {
		for _, it := range list {
			if it.Comment.ID == id {
				return it, true
			}
		}
		return PositionedDanmaku{}, false
	}
	eng.SetPaused(false, 0)
	eng.SetPlaybackRate(1.0)
	normal, okN := findByID(eng.Frame(12.0, 1280, 720), "s1")
	eng.SetPlaybackRate(2.0)
	fast, okF := findByID(eng.Frame(12.0, 1280, 720), "s1")
	if !okN || !okF || fast.X >= normal.X {
		t.Fatalf("expected 2x speed scrolling danmaku s1 to advance farther left: normal=%+v fast=%+v", normal, fast)
	}

	// Draw via real MyGo GPU Painter.
	var rendered int
	img := ui.RenderDraw(640, 360, 1, func(p *ui.Painter, r ui.Rect) {
		rendered = eng.RenderDanmakuOverlay(p, r, 11.0)
	})
	if img == nil || rendered == 0 {
		t.Fatalf("RenderDanmakuOverlay failed: rendered=%d", rendered)
	}
}

func makeDenseDanmakuTrack(commentsPerMin int, minutes int) []DanmakuComment {
	total := commentsPerMin * minutes
	out := make([]DanmakuComment, total)
	step := 60.0 / float64(commentsPerMin)
	for i := range total {
		mode := DanmakuScroll
		if i%25 == 0 {
			mode = DanmakuTop
		} else if i%31 == 0 {
			mode = DanmakuBottom
		}
		out[i] = DanmakuComment{
			ID:      fmt.Sprintf("dm-%d", i),
			TimeSec: float64(i) * step,
			Text:    fmt.Sprintf("弹幕测试消息 #%d 666666", i%64),
			Color:   "#FFFFFF",
			Mode:    mode,
		}
	}
	return out
}

func BenchmarkStageDanmakuFrame1000PerMin(b *testing.B) {
	eng := NewDanmakuEngine()
	eng.LoadTrack("bench.dm", makeDenseDanmakuTrack(1200, 3))
	b.ResetTimer()
	for i := range b.N {
		tSec := 30.0 + float64(i%1200)*0.016
		_ = eng.Frame(tSec, 1920, 1080)
	}
}

func BenchmarkStageDanmakuRenderOverlay(b *testing.B) {
	eng := NewDanmakuEngine()
	eng.LoadTrack("bench.dm", makeDenseDanmakuTrack(1200, 2))
	// Warm layout cache for steady-state playback frame benchmark.
	_ = ui.RenderDraw(1280, 720, 1, func(p *ui.Painter, r ui.Rect) {
		eng.RenderDanmakuOverlay(p, r, 35.0)
	})
	b.ResetTimer()
	for i := range b.N {
		tSec := 35.0 + float64(i%60)*0.016
		_ = ui.RenderDraw(1280, 720, 1, func(p *ui.Painter, r ui.Rect) {
			eng.RenderDanmakuOverlay(p, r, tSec)
		})
	}
}

func TestThemeManagerOverrideContrastAndRollback(t *testing.T) {
	tm := NewThemeManager()

	// Reject unknown semantic token or malformed hex color.
	if _, err := tm.PatchTokens("p1", map[string]string{"unknownToken": "#112233"}); err == nil {
		t.Fatal("expected error for unknown semantic token")
	}
	if _, err := tm.PatchTokens("p1", map[string]string{"brand": "not-a-color"}); err == nil {
		t.Fatal("expected error for invalid hex color")
	}

	// Register a theme with intentionally low contrast to verify WCAG AA warning.
	warnings, err := tm.RegisterTheme(ThemePreset{
		ID:       "low-contrast",
		PluginID: "io.test.theme",
		Label:    "Low Contrast",
		Base:     "dark",
		Tokens: map[string]string{
			"canvas":      "#222222",
			"textPrimary": "#333333",
			"brand":       "#EC4899",
		},
	})
	if err != nil {
		t.Fatalf("RegisterTheme failed: %v", err)
	}
	if len(warnings) == 0 {
		t.Fatal("expected WCAG AA contrast warning for #333333 on #222222")
	}

	if err := tm.SelectTheme("low-contrast"); err != nil {
		t.Fatalf("SelectTheme failed: %v", err)
	}
	sc := tm.ResolveStudioColors(config.ThemeDark, true)
	pal := tm.ResolveCinemaPalette(config.ThemeDark, true)
	if ColorToCSS(sc.Brand) != "#ec4899" || ColorToCSS(pal.Accent) != "#ec4899" {
		t.Fatalf("theme override did not apply to Studio/Cinema palettes: studio=%s cinema=%s",
			ColorToCSS(sc.Brand), ColorToCSS(pal.Accent))
	}

	// UnregisterPlugin instantly rolls back active theme & patches.
	tm.UnregisterPlugin("io.test.theme")
	if tm.ActiveThemeID() != "" || len(tm.Presets()) != 0 {
		t.Fatalf("expected instant theme rollback on UnregisterPlugin, active=%q presets=%d",
			tm.ActiveThemeID(), len(tm.Presets()))
	}
	restored := tm.ResolveStudioColors(config.ThemeDark, true)
	if restored.Brand != studio.DarkColors.Brand {
		t.Fatalf("expected restored BrandBlue %v, got %v", studio.DarkColors.Brand, restored.Brand)
	}
}

type mockWindowHandle struct {
	focused   int
	shown     int
	closed    bool
	bounds    WindowBounds
	lastTitle string
}

func (m *mockWindowHandle) Focus()                { m.focused++ }
func (m *mockWindowHandle) Show()                 { m.shown++ }
func (m *mockWindowHandle) Hide()                 {}
func (m *mockWindowHandle) SetTitle(t string)     { m.lastTitle = t }
func (m *mockWindowHandle) SetBounds(b WindowBounds) { m.bounds = b }
func (m *mockWindowHandle) Close()                { m.closed = true }
func (m *mockWindowHandle) IsDestroyed() bool     { return m.closed }
func (m *mockWindowHandle) Window() *mygo.Window  { return nil }

func TestWindowManagerLifecycleSingletonPopoverAndCleanup(t *testing.T) {
	handles := map[string]*mockWindowHandle{}
	wm := NewWindowManager(func(spec PluginWindowSpec) (NativeWindowHandle, error) {
		h := &mockWindowHandle{}
		handles[spec.ID] = h
		return h, nil
	})

	// Create normal window with SingletonKey and MinWidth/MinHeight.
	w1, err := wm.CreateWindow(PluginWindowSpec{
		PluginID:     "io.test.win",
		Title:        "Danmaku Console",
		Style:        WindowStyleUtility,
		ContentMode:  WindowContentSDUI,
		Width:        420,
		Height:       300,
		MinWidth:     320,
		MinHeight:    240,
		AlwaysOnTop:  true,
		SingletonKey: "console",
		StateKey:     "plugin.console",
	})
	if err != nil {
		t.Fatalf("CreateWindow failed: %v", err)
	}

	// Creating with the same SingletonKey returns and focuses existing window instead of duplicating.
	w1Dup, err := wm.CreateWindow(PluginWindowSpec{
		PluginID:     "io.test.win",
		Title:        "Danmaku Console",
		SingletonKey: "console",
	})
	if err != nil || w1Dup.Spec.ID != w1.Spec.ID || w1Dup.FocusCount != 2 {
		t.Fatalf("SingletonKey deduplication failed: got %+v err=%v", w1Dup, err)
	}

	// Resize respects MinWidth/MinHeight.
	if err := wm.ResizeWindow(w1.Spec.ID, 100, 100); err != nil {
		t.Fatalf("ResizeWindow failed: %v", err)
	}
	if w1.Bounds.Width != 320 || w1.Bounds.Height != 240 {
		t.Fatalf("ResizeWindow did not clamp to min size: %+v", w1.Bounds)
	}

	// Create modal/sheet window and anchored popover.
	w2, err := wm.CreateWindow(PluginWindowSpec{
		PluginID: "io.test.win",
		Title:    "Auth Sheet",
		Style:    WindowStyleSheet,
	})
	if err != nil {
		t.Fatalf("CreateWindow(sheet) failed: %v", err)
	}
	pop, err := wm.OpenPopover(PopoverSpec{
		PluginID: "io.test.win",
		AnchorID: AnchorMainOSCSettings,
		Width:    280,
		Height:   220,
	})
	if err != nil || !pop.Open {
		t.Fatalf("OpenPopover failed: %+v err=%v", pop, err)
	}
	if len(wm.WindowsByPlugin("io.test.win")) != 2 || len(wm.ActivePopovers()) != 1 {
		t.Fatalf("unexpected counts: windows=%d popovers=%d", len(wm.WindowsByPlugin("io.test.win")), len(wm.ActivePopovers()))
	}

	// UnregisterPlugin closes all windows & popovers owned by plugin.
	wm.UnregisterPlugin("io.test.win")
	if len(wm.Windows()) != 0 || len(wm.ActivePopovers()) != 0 {
		t.Fatalf("expected 0 windows/popovers after UnregisterPlugin, got w=%d p=%d", len(wm.Windows()), len(wm.ActivePopovers()))
	}
	if !handles[w1.Spec.ID].closed || !handles[w2.Spec.ID].closed {
		t.Fatal("expected native window handles to be closed on UnregisterPlugin")
	}
}

// Measures the CPU render target and MyGo setup cost without overlay commands.
func BenchmarkStageRenderDrawEmpty(b *testing.B) {
	for b.Loop() {
		_ = ui.RenderDraw(1280, 720, 1, func(*ui.Painter, ui.Rect) {})
	}
}

// Time only the painter callback, excluding engine setup and CPU rasterization.
func BenchmarkStageOverlayCallback(b *testing.B) {
	eng := NewDanmakuEngine()
	eng.LoadTrack("bench.dm", makeDenseDanmakuTrack(1200, 2))
	_ = ui.RenderDraw(1280, 720, 1, func(p *ui.Painter, r ui.Rect) {
		eng.RenderDanmakuOverlay(p, r, 35)
	})
	b.ResetTimer()
	b.StopTimer()
	for i := range b.N {
		tSec := 35.0 + float64(i%60)*0.016
		_ = ui.RenderDraw(1280, 720, 1, func(p *ui.Painter, r ui.Rect) {
			b.StartTimer()
			eng.RenderDanmakuOverlay(p, r, tSec)
			b.StopTimer()
		})
	}
}

func BenchmarkStageDanmakuFrameInto(b *testing.B) {
	eng := NewDanmakuEngine()
	eng.LoadTrack("bench.dm", makeDenseDanmakuTrack(1200, 3))
	dst := make([]PositionedDanmaku, 0, 192)
	eng.FrameInto(30, 1920, 1080, dst)
	b.ResetTimer()
	for i := range b.N {
		dst = eng.FrameInto(30+float64(i%1200)*0.016, 1920, 1080, dst)
	}
}

// Exercise the same 60-frame sequence with a persistent MyGo scene and atlas.
func BenchmarkStageDanmakuPlayback(b *testing.B) {
	eng := NewDanmakuEngine()
	eng.LoadTrack("bench.dm", makeDenseDanmakuTrack(1200, 2))
	draws := 0
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
			eng.RenderDanmakuOverlay(p, r, 35+float64(draws%60)*0.016)
			draws++
			p.RepaintNext()
		})
	}, 1280, 720)
	defer tt.Close()
	for range 60 {
		tt.Frame()
	}
	before := draws
	b.ResetTimer()
	for range b.N {
		tt.Frame()
	}
	if draws-before != b.N {
		b.Fatalf("painted %d frames, want %d", draws-before, b.N)
	}
}

func TestDanmakuPreparedTrackConfigAndFrameOwnership(t *testing.T) {
	eng := NewDanmakuEngine()
	eng.LoadTrack("dm", []DanmakuComment{{ID: "1", Text: "Hello", Color: "#1248"}, {ID: "2", Text: "World", FontSize: 13}})
	original := eng.Frame(1, 640, 360)
	cfg := eng.Config()
	cfg.FontSize *= 2
	cfg.BlockedKeywords = []string{" wOrLD "}
	eng.SetConfig(cfg)
	cfg.BlockedKeywords[0] = "hello"
	dst := make([]PositionedDanmaku, 0, 2)
	got := eng.FrameInto(1, 640, 360, dst)
	if len(original) != 2 || len(got) != 1 || got[0].Comment.ID != "1" || got[0].Width != 2*original[0].Width {
		t.Fatalf("stale placement or changed snapshot: old=%+v new=%+v", original, got)
	}
	if allocs := testing.AllocsPerRun(100, func() { dst = eng.FrameInto(1, 640, 360, dst) }); allocs != 0 {
		t.Errorf("FrameInto allocated %v times with sufficient capacity", allocs)
	}
	cfg.BlockedKeywords = nil
	eng.SetConfig(cfg)
	got = eng.FrameInto(1, 640, 360, dst)
	if len(got) != 2 || got[1].Width != original[1].Width || got[0].Comment != original[0].Comment {
		t.Fatalf("per-comment overrides changed: %+v", got)
	}
}
