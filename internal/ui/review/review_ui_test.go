package review

import (
	"context"
	"image"
	"math"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	corereview "github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/color"
	"github.com/nexmoe/BeePlayer/internal/review/compare"
	"github.com/nexmoe/BeePlayer/internal/review/export"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	"github.com/nexmoe/BeePlayer/internal/review/timecode"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func assertNearFloat(t *testing.T, label string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %.4f, want %.4f (±%.4f)", label, got, want, tol)
	}
}

func assertReactiveHygiene(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked reads:\n%s", strings.Join(u, "\n"))
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes:\n%s", strings.Join(ow, "\n"))
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("unexpected static effects:\n%s", strings.Join(se, "\n"))
	}
}

// 1. Guides: ComputeAspectRect math for all aspect ratios including 9:16 vertical crop + headless render.
func TestComputeAspectRectAllPresets(t *testing.T) {
	const vpW, vpH = 1920.0, 1080.0
	const video169 = 16.0 / 9.0

	// No guide returns full 16:9 fitted video rect
	full := ComputeAspectRect(vpW, vpH, video169, 0)
	assertNearFloat(t, "full.X", float64(full.X), 0, 0.5)
	assertNearFloat(t, "full.Y", float64(full.Y), 0, 0.5)
	assertNearFloat(t, "full.W", float64(full.W), 1920, 0.5)
	assertNearFloat(t, "full.H", float64(full.H), 1080, 0.5)

	// 2.39:1 letterbox inside 16:9
	scope := ComputeAspectRect(vpW, vpH, video169, GuideAspect239.Ratio())
	wantScopeH := 1920.0 / 2.39
	assertNearFloat(t, "2.39.W", float64(scope.W), 1920, 0.5)
	assertNearFloat(t, "2.39.H", float64(scope.H), wantScopeH, 0.5)
	assertNearFloat(t, "2.39.Y", float64(scope.Y), (1080-wantScopeH)/2, 0.5)

	// 2.00:1 Univisium letterbox
	uni := ComputeAspectRect(vpW, vpH, video169, GuideAspect200.Ratio())
	assertNearFloat(t, "2.00.W", float64(uni.W), 1920, 0.5)
	assertNearFloat(t, "2.00.H", float64(uni.H), 960, 0.5)
	assertNearFloat(t, "2.00.Y", float64(uni.Y), 60, 0.5)

	// 1.85:1 flat theatrical letterbox
	flat := ComputeAspectRect(vpW, vpH, video169, GuideAspect185.Ratio())
	assertNearFloat(t, "1.85.W", float64(flat.W), 1920, 0.5)
	assertNearFloat(t, "1.85.H", float64(flat.H), 1920.0/1.85, 0.5)

	// 4:3 pillarbox inside 16:9
	r43 := ComputeAspectRect(vpW, vpH, video169, GuideAspect43.Ratio())
	assertNearFloat(t, "4:3.H", float64(r43.H), 1080, 0.5)
	assertNearFloat(t, "4:3.W", float64(r43.W), 1440, 0.5)
	assertNearFloat(t, "4:3.X", float64(r43.X), 240, 0.5)

	// 1:1 square crop inside 16:9
	sq := ComputeAspectRect(vpW, vpH, video169, GuideAspect11.Ratio())
	assertNearFloat(t, "1:1.W", float64(sq.W), 1080, 0.5)
	assertNearFloat(t, "1:1.H", float64(sq.H), 1080, 0.5)
	assertNearFloat(t, "1:1.X", float64(sq.X), 420, 0.5)

	// 9:16 vertical social crop inside 16:9 landscape frame
	vert := ComputeAspectRect(vpW, vpH, video169, GuideAspect916.Ratio())
	wantVertW := 1080.0 * (9.0 / 16.0) // 607.5
	assertNearFloat(t, "9:16.H", float64(vert.H), 1080, 0.5)
	assertNearFloat(t, "9:16.W", float64(vert.W), wantVertW, 0.5)
	assertNearFloat(t, "9:16.X", float64(vert.X), (1920-wantVertW)/2, 0.5)

	// Letterboxed viewport (taller viewport 1000x1000 holding 16:9 video with 9:16 crop)
	tall := ComputeAspectRect(1000, 1000, video169, GuideAspect916.Ratio())
	vidH := 1000.0 / video169 // 562.5
	wantW := vidH * (9.0 / 16.0)
	assertNearFloat(t, "tall.H", float64(tall.H), vidH, 0.5)
	assertNearFloat(t, "tall.W", float64(tall.W), wantW, 0.5)
	assertNearFloat(t, "tall.Y", float64(tall.Y), (1000-vidH)/2, 0.5)

	// Zero/invalid viewport returns empty rect
	if empty := ComputeAspectRect(0, 100, video169, 2.39); empty != (ui.Rect{}) {
		t.Errorf("expected empty rect for zero width, got %+v", empty)
	}
}

func TestGuidesOverlayHeadlessRender(t *testing.T) {
	cfg := ui.NewSignal(GuideConfig{
		Aspect:     GuideAspect916,
		DimOpacity: 0.75,
		ActionSafe: true,
		TitleSafe:  true,
		Thirds:     true,
		Crosshair:  true,
	})
	aspect := ui.NewSignal(16.0 / 9.0)

	tt := ui.NewTester(func() {
		ui.Themed(ReviewDarkTheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			RenderGuidesOverlay(cfg, aspect)
		})
	}, 960, 540)
	t.Cleanup(tt.Close)
	tt.Frame()

	if _, ok := tt.Find("Studio Framing Guides"); !ok {
		t.Fatal("Studio Framing Guides overlay not found")
	}
	assertReactiveHygiene(t, tt)
}

// 2. Drawing normalization, store.VectorDrawing JSON round-trip, undo/redo, and headless draw overlay.
func TestDrawStateJSONRoundTripAndUndoRedo(t *testing.T) {
	vr := ui.Rect{X: 100, Y: 50, W: 800, H: 450}
	pt := NormalizePoint(500, 275, vr)
	assertNearFloat(t, "norm.X", pt.X, 0.5, 1e-4)
	assertNearFloat(t, "norm.Y", pt.Y, 0.5, 1e-4)
	back := DenormalizePoint(pt, vr)
	assertNearFloat(t, "denorm.X", float64(back.X), 500, 0.5)
	assertNearFloat(t, "denorm.Y", float64(back.Y), 275, 0.5)

	// Clamping outside bounds
	clamped := NormalizePoint(-50, 9999, vr)
	assertNearFloat(t, "clamp.X", clamped.X, 0, 1e-4)
	assertNearFloat(t, "clamp.Y", clamped.Y, 1, 1e-4)

	// Arrowhead geometry check
	head := ArrowheadPoints(store.Point{X: 0.2, Y: 0.5}, store.Point{X: 0.6, Y: 0.5}, 0.004)
	assertNearFloat(t, "head.tip.X", head[0].X, 0.6, 1e-6)
	if head[1].X >= head[0].X || head[2].X >= head[0].X {
		t.Errorf("arrowhead wings should trail behind tip: %+v", head)
	}

	ds := NewDrawState()
	d1 := store.VectorDrawing{
		Shape:       store.ShapeArrow,
		Points:      []store.Point{{X: 0.1, Y: 0.2}, {X: 0.5, Y: 0.6}},
		Color:       "#FF3B30",
		StrokeWidth: 0.004,
	}
	d2 := store.VectorDrawing{
		Shape:       store.ShapePen,
		Points:      []store.Point{{X: 0.2, Y: 0.2}, {X: 0.3, Y: 0.25}, {X: 0.4, Y: 0.3}},
		Color:       "#FFCC00",
		StrokeWidth: 0.005,
	}
	ds.Commit(d1)
	ds.Commit(d2)
	if len(ds.Drawings) != 2 {
		t.Fatalf("expected 2 drawings, got %d", len(ds.Drawings))
	}

	// Undo & Redo
	if !ds.Undo() || len(ds.Drawings) != 1 {
		t.Fatalf("undo failed: len=%d", len(ds.Drawings))
	}
	if !ds.Redo() || len(ds.Drawings) != 2 {
		t.Fatalf("redo failed: len=%d", len(ds.Drawings))
	}

	// JSON round-trip validated by store.Marker.Drawings()
	raw, err := ds.ToJSON()
	if err != nil {
		t.Fatalf("ToJSON error: %v", err)
	}
	marker := store.Marker{DrawingJSON: raw}
	parsed, err := marker.Drawings()
	if err != nil {
		t.Fatalf("store.Marker.Drawings validation failed: %v", err)
	}
	if len(parsed) != 2 || parsed[0].Shape != store.ShapeArrow || parsed[1].Shape != store.ShapePen {
		t.Fatalf("unexpected round-tripped drawings: %+v", parsed)
	}

	// LoadJSON into a fresh DrawState
	ds2 := NewDrawState()
	if err := ds2.LoadJSON(raw); err != nil {
		t.Fatalf("LoadJSON failed: %v", err)
	}
	if len(ds2.Drawings) != 2 {
		t.Fatalf("LoadJSON count = %d, want 2", len(ds2.Drawings))
	}

	// Clear is undoable
	ds2.Clear()
	if len(ds2.Drawings) != 0 {
		t.Fatal("Clear did not empty drawings")
	}
	if !ds2.Undo() || len(ds2.Drawings) != 2 {
		t.Fatal("Undo after Clear should restore drawings")
	}
}

func TestDrawOverlayHeadlessInteraction(t *testing.T) {
	ctrl := NewDrawController()
	ctrl.SetActive(true)
	ctrl.SetTool(DrawToolRect)
	aspect := ui.NewSignal(16.0 / 9.0)
	passive := ui.NewSignalFunc([]store.VectorDrawing{
		{Shape: store.ShapeEllipse, Points: []store.Point{{X: 0.2, Y: 0.2}, {X: 0.5, Y: 0.5}}, Color: "#06B6D4", StrokeWidth: 0.004},
	}, nil)
	doneCalled := false

	tt := ui.NewTester(func() {
		ui.Themed(ReviewDarkTheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			RenderPassiveDrawings(passive, aspect)
			RenderDrawOverlay(ctrl, aspect, func() { doneCalled = true })
		})
	}, 960, 540)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Drag on canvas to create a rectangle
	tt.Drag(ui.Point{X: 200, Y: 200}, ui.Point{X: 400, Y: 350})
	tt.Frame()

	if len(ctrl.State.Peek().Drawings) != 1 {
		t.Fatalf("expected 1 committed drawing after drag, got %d", len(ctrl.State.Peek().Drawings))
	}
	if ctrl.State.Peek().Drawings[0].Shape != store.ShapeRect {
		t.Errorf("shape = %q, want rect", ctrl.State.Peek().Drawings[0].Shape)
	}

	// Click Undo button in toolbar
	if err := tt.Click("Draw Undo"); err != nil {
		t.Fatalf("click Draw Undo: %v", err)
	}
	tt.Frame()
	if len(ctrl.State.Peek().Drawings) != 0 {
		t.Fatalf("expected 0 drawings after Undo, got %d", len(ctrl.State.Peek().Drawings))
	}

	// Click Redo
	if err := tt.Click("Draw Redo"); err != nil {
		t.Fatalf("click Draw Redo: %v", err)
	}
	tt.Frame()
	if len(ctrl.State.Peek().Drawings) != 1 {
		t.Fatalf("expected 1 drawing after Redo, got %d", len(ctrl.State.Peek().Drawings))
	}

	// Click Done
	if err := tt.Click("Draw Done"); err != nil {
		t.Fatalf("click Draw Done: %v", err)
	}
	tt.Frame()
	if !doneCalled || ctrl.State.Peek().Active {
		t.Fatalf("expected Draw Done callback & inactive state, done=%v active=%v", doneCalled, ctrl.State.Peek().Active)
	}
	assertReactiveHygiene(t, tt)
}

// 3. Audio meters dBFS height, color thresholds, and 8-channel Solo/Mute headless UI.
func TestAudioMeterMathAndHeadlessStrip(t *testing.T) {
	assertNearFloat(t, "-60dB", float64(MeterNormalizedHeight(-60)), 0.0, 1e-5)
	assertNearFloat(t, "-144dB", float64(MeterNormalizedHeight(-144)), 0.0, 1e-5)
	assertNearFloat(t, "-30dB", float64(MeterNormalizedHeight(-30)), 0.5, 1e-5)
	assertNearFloat(t, "0dB", float64(MeterNormalizedHeight(0)), 1.0, 1e-5)
	assertNearFloat(t, "+3dB", float64(MeterNormalizedHeight(3)), 1.0, 1e-5)

	if MeterSegmentColor(-24) != DarkHUD.AccentGreen {
		t.Error("-24 dBFS should be green")
	}
	if MeterSegmentColor(-10) != DarkHUD.AccentAmber {
		t.Error("-10 dBFS should be amber")
	}
	if MeterSegmentColor(-3) != DarkHUD.AccentOrange {
		t.Error("-3 dBFS should be orange")
	}
	if MeterSegmentColor(0) != DarkHUD.AccentRed {
		t.Error("0 dBFS should be red clip")
	}
	if FormatLUFS(mpv.AudioMeterFloor) != "-inf" {
		t.Errorf("FormatLUFS(floor) = %q, want -inf", FormatLUFS(mpv.AudioMeterFloor))
	}
	if FormatLUFS(-14.2) != "-14.2" {
		t.Errorf("FormatLUFS(-14.2) = %q, want -14.2", FormatLUFS(-14.2))
	}

	frame := ui.NewSignalFunc(mpv.AudioMeterFrame{
		MomentaryLUFS:  -13.8,
		IntegratedLUFS: -14.0,
		Channels: []mpv.AudioMeterChannel{
			{Label: "L", PeakDBFS: -8.0, RMSDBFS: -16.0, AboveMinus12: true},
			{Label: "R", PeakDBFS: -4.0, RMSDBFS: -14.0, AboveMinus12: true, AboveMinus6: true},
			{Label: "C", PeakDBFS: 0.2, RMSDBFS: -6.0, AboveMinus12: true, AboveMinus6: true, Clip: true},
			{Label: "LFE", PeakDBFS: -24.0, RMSDBFS: -32.0},
			{Label: "Ls", PeakDBFS: -18.0, RMSDBFS: -28.0},
			{Label: "Rs", PeakDBFS: -18.0, RMSDBFS: -28.0},
			{Label: "Ch7", PeakDBFS: -40.0, RMSDBFS: -50.0},
			{Label: "Ch8", PeakDBFS: -42.0, RMSDBFS: -52.0},
		},
	}, nil)
	solo := ui.NewSignal[uint32](0)
	mute := ui.NewSignal[uint32](0)

	tt := ui.NewTester(func() {
		ui.Themed(ReviewDarkTheme).Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			RenderAudioMetersPanel(frame, solo, mute, HUDActions{
				OnToggleChannelSolo: func(idx int) { solo.Set(solo.Peek() ^ (uint32(1) << uint(idx))) },
				OnToggleChannelMute: func(idx int) { mute.Set(mute.Peek() ^ (uint32(1) << uint(idx))) },
			})
		})
	}, 420, 320)
	t.Cleanup(tt.Close)
	tt.Frame()

	if !tt.HasText("-13.8") || !tt.HasText("-14.0") {
		t.Fatal("LUFS readouts missing")
	}
	if err := tt.Click("Audio Solo C"); err != nil {
		t.Fatalf("click Audio Solo C: %v", err)
	}
	if err := tt.Click("Audio Mute Ch8"); err != nil {
		t.Fatalf("click Audio Mute Ch8: %v", err)
	}
	tt.Frame()

	if solo.Peek() != (1 << 2) {
		t.Errorf("solo mask = %b, want bit 2 set", solo.Peek())
	}
	if mute.Peek() != (1 << 7) {
		t.Errorf("mute mask = %b, want bit 7 set", mute.Peek())
	}
	assertReactiveHygiene(t, tt)
}

// 4. Wipe split drag clamping & A/B Compare overlay toolbar interactions.
func TestWipeOverlayDragAndToolbar(t *testing.T) {
	assertNearFloat(t, "clamp(-0.5)", ClampSplitPos(-0.5), 0, 1e-6)
	assertNearFloat(t, "clamp(1.8)", ClampSplitPos(1.8), 1, 1e-6)
	assertNearFloat(t, "clamp(NaN)", ClampSplitPos(math.NaN()), 0.5, 1e-6)
	assertNearFloat(t, "vert split", SplitPosFromPointer(250, 100, 1000, 500, compare.Vertical), 0.25, 1e-6)
	assertNearFloat(t, "horiz split", SplitPosFromPointer(250, 300, 1000, 500, compare.Horizontal), 0.60, 1e-6)

	sess := compare.NewSession()
	sess.Alignment = compare.AlignTimecode
	state := ui.NewSignalFunc(HUDState{
		CompareActive:  true,
		CompareSession: sess,
		CompareNameA:   "A001_C001_v1.mov",
		CompareNameB:   "A001_C001_v2.mov",
	}, nil)
	closed := false

	tt := ui.NewTester(func() {
		ui.Themed(ReviewDarkTheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			RenderWipeOverlay(state, HUDActions{
				OnUpdateCompare: func(next compare.Session) {
					st := state.Peek()
					st.CompareSession = next
					state.Set(st)
				},
				OnCloseCompare: func() { closed = true },
			})
		})
	}, 1000, 600)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Drag wipe divider to x=750 on 1000px stage -> SplitPos ≈ 0.75
	tt.Drag(ui.Point{X: 500, Y: 260}, ui.Point{X: 750, Y: 260})
	tt.Frame()
	assertNearFloat(t, "dragged SplitPos", state.Peek().CompareSession.SplitPos, 0.75, 0.02)

	// Nudge B-frame offset +1f twice
	if err := tt.Click("Compare Offset +1f"); err != nil {
		t.Fatalf("click +1f: %v", err)
	}
	if err := tt.Click("Compare Offset +1f"); err != nil {
		t.Fatalf("click +1f #2: %v", err)
	}
	tt.Frame()
	if state.Peek().CompareSession.FrameOffset != 2 {
		t.Errorf("FrameOffset = %d, want 2", state.Peek().CompareSession.FrameOffset)
	}

	// Switch to Difference mode & select 16x Diff Gain
	if err := tt.Click("Compare Mode Diff"); err != nil {
		t.Fatalf("click Diff mode: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Diff Gain 16x"); err != nil {
		t.Fatalf("click Diff Gain 16x: %v", err)
	}
	tt.Frame()
	if state.Peek().CompareSession.Mode != compare.ModeDifference || state.Peek().CompareSession.DiffGain != 16 {
		t.Fatalf("unexpected diff state: %+v", state.Peek().CompareSession)
	}

	// Flip orientation
	if err := tt.Click("Compare Flip Orientation"); err != nil {
		t.Fatalf("click Flip Orientation: %v", err)
	}
	tt.Frame()
	if state.Peek().CompareSession.Orientation != compare.Horizontal {
		t.Errorf("Orientation = %q, want horizontal", state.Peek().CompareSession.Orientation)
	}

	// Close Compare
	if err := tt.Click("Close Compare"); err != nil {
		t.Fatalf("click Close Compare: %v", err)
	}
	tt.Frame()
	if !closed {
		t.Error("expected Close Compare callback")
	}
	assertReactiveHygiene(t, tt)
}

// 5. Studio HUD top & bottom bars, popovers (Color, Guides, Timecode Jump, LUT, Zoom), and Loupe HUD.
func TestStudioHUDAndPopovers(t *testing.T) {
	rate := timecode.Rate{Num: 24000, Den: 1001}
	state := ui.NewSignalFunc(HUDState{
		WorkspaceMode: corereview.ModeStudio,
		Timecode:      "01:14:25:12",
		ElapsedSec:    125.5,
		FrameNum:      3009,
		Rate:          rate,
		DisplayMode:   TCDisplaySource,
		ShuttleSpeed:  2.0,
		Playing:       true,
		VideoWidth:    3840,
		VideoHeight:   2160,
		CodecLabel:    "ProRes 422 HQ",
		FPSLabel:      "23.976",
		ColorPreset:   color.PresetRec709Gamma24,
		RangeOverride: color.RangeAuto,
		SourceColor: color.ColorInfo{
			BitDepth:          10,
			ChromaSubsampling: "4:2:2",
			Primaries:         "BT.2020",
			DetectedLog:       lut.SLog3,
			IsLog:             true,
		},
		LUTStrength: 1.0,
		ChannelSolo: compare.RGB,
		LUTLibrary: []lut.Entry{
			{Path: "/luts/Sony_SLog3_Rec709.cube", Name: "Sony_SLog3_Rec709.cube", Favorite: true},
			{Path: "/luts/Kodak_2383_D65.cube", Name: "Kodak_2383_D65.cube"},
		},
		LoupeActive: true,
		Loupe: LoupeSample{
			Visible:     true,
			NormX:       0.5,
			NormY:       0.5,
			R8:          180, G8: 160, B8: 140,
			R10:         720, G10: 640, B10: 560,
			RF:          0.706, GF: 0.627, BF: 0.549,
			Nits:        420.5,
			IsHDR:       true,
			ChannelMode: compare.RGB,
		},
	}, nil)
	ctrl := NewStudioHUDController()

	var switchedMode corereview.WorkspaceMode
	var jumped timecode.Jump
	var stepped int
	var selectedTechLUT string
	var selectedPreset color.Preset
	var selectedChannel compare.Channel
	var bypassToggled bool
	var zoomSet float64

	actions := HUDActions{
		OnSwitchMode: func(m corereview.WorkspaceMode) { switchedMode = m },
		OnCycleTimecodeDisplay: func() {
			st := state.Peek()
			st.DisplayMode = st.DisplayMode.Next()
			state.Set(st)
		},
		OnJumpTimecode:      func(j timecode.Jump) { jumped = j },
		OnStepFrame:         func(d int) { stepped += d },
		OnSelectColorPreset: func(p color.Preset) { selectedPreset = p },
		OnSelectTechLUT:     func(p string) { selectedTechLUT = p },
		OnToggleLUTBypass:   func() { bypassToggled = true },
		OnSetChannelSolo:    func(ch compare.Channel) { selectedChannel = ch },
		OnSetZoom:           func(z float64) { zoomSet = z },
		OnUpdateGuides: func(g GuideConfig) {
			st := state.Peek()
			st.Guides = g
			state.Set(st)
		},
	}

	loupeReader := ui.NewMemo(func() LoupeSample { return state.Get().Loupe })

	tt := ui.NewTester(func() {
		ui.Themed(ReviewDarkTheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			RenderStudioHUD(ctrl, state, actions)
			RenderLoupeHUD(loupeReader)
		})
	}, 1280, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Check technical spec & timecode & Loupe HDR readout rendered
	if !tt.HasText("01:14:25:12") {
		t.Fatal("expected SMPTE timecode 01:14:25:12")
	}
	if !tt.HasText("420.5 nits") {
		t.Fatal("expected Loupe HDR nits readout")
	}

	// Cycle timecode display mode Source -> Elapsed -> Frames
	if err := tt.Click("Studio Timecode Pill"); err != nil {
		t.Fatalf("click Timecode Pill: %v", err)
	}
	tt.Frame()
	if state.Peek().DisplayMode != TCDisplayElapsed {
		t.Errorf("DisplayMode = %v, want TCDisplayElapsed", state.Peek().DisplayMode)
	}

	// Open Timecode Jump popover and jump +10 frames
	if err := tt.Click("Studio Timecode Jump Button"); err != nil {
		t.Fatalf("click TC Jump button: %v", err)
	}
	tt.Frame()
	ctrl.TCJumpInput.Set("+10")
	tt.Frame()
	if !tt.HasText("Step +10 frames") {
		t.Fatal("expected live timecode jump validation preview")
	}
	if err := tt.Click("Timecode Jump Go"); err != nil {
		t.Fatalf("click TC Jump Go: %v", err)
	}
	tt.Frame()
	if !jumped.Relative || jumped.Offset != 10 {
		t.Errorf("jumped = %+v, want relative +10", jumped)
	}

	// Open Color Preset popover & pick QuickTime 1.96
	if err := tt.Click("Studio Color Preset Button"); err != nil {
		t.Fatalf("click Color Preset button: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Color Preset QT 1.96"); err != nil {
		t.Fatalf("click QT 1.96 preset: %v", err)
	}
	tt.Frame()
	if selectedPreset != color.PresetAppleQuickTime196 {
		t.Errorf("selectedPreset = %q, want %q", selectedPreset, color.PresetAppleQuickTime196)
	}

	// Open Guides popover & select 9:16
	if err := tt.Click("Toggle Guides"); err != nil {
		t.Fatalf("click Guides button: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Guide Aspect 9:16"); err != nil {
		t.Fatalf("click Guide Aspect 9:16: %v", err)
	}
	tt.Frame()
	if state.Peek().Guides.Aspect != GuideAspect916 {
		t.Errorf("Guides.Aspect = %q, want 9:16", state.Peek().Guides.Aspect)
	}

	// Open LUT popover, select LUT and Channel Solo Luma
	if err := tt.Click("Studio LUT Pill"); err != nil {
		t.Fatalf("click LUT pill: %v", err)
	}
	tt.Frame()
	if err := tt.Click("LUT Select Sony_SLog3_Rec709.cube"); err != nil {
		t.Fatalf("click LUT item: %v", err)
	}
	if err := tt.Click("Channel Solo Luma"); err != nil {
		t.Fatalf("click Channel Solo Luma: %v", err)
	}
	tt.Frame()
	if selectedTechLUT != "/luts/Sony_SLog3_Rec709.cube" {
		t.Errorf("selectedTechLUT = %q", selectedTechLUT)
	}
	if selectedChannel != compare.Luma {
		t.Errorf("selectedChannel = %q, want Luma", selectedChannel)
	}

	// Bypass toggle & Step Next Frame & Zoom 200% & Switch back to Cinema
	ctrl.ClosePopovers()
	tt.Frame()
	_ = tt.Click("Toggle LUT Bypass")
	_ = tt.Click("Step Next Frame")
	_ = tt.Click("Studio Zoom Pill")
	tt.Frame()
	_ = tt.Click("Zoom Preset 200%")
	tt.Frame()
	_ = tt.Click("Studio Mode Badge")
	tt.Frame()

	if !bypassToggled || stepped != 1 || zoomSet != 2.0 || switchedMode != corereview.ModeCinema {
		t.Errorf("actions mismatch: bypass=%v stepped=%d zoom=%v mode=%q",
			bypassToggled, stepped, zoomSet, switchedMode)
	}
	assertReactiveHygiene(t, tt)
}

// 6. Scopes Panel & standalone ScopesWindow headless tests.
func TestScopesPanelAndWindow(t *testing.T) {
	modes := ToggleScopeMode([]extman.HDRScopeMode{extman.HDRScopeWaveform}, extman.HDRScopeVectorscope)
	if len(modes) != 2 || modes[1] != extman.HDRScopeVectorscope {
		t.Fatalf("unexpected composite modes: %v", modes)
	}
	// Removing last remaining mode should keep at least one
	single := ToggleScopeMode([]extman.HDRScopeMode{extman.HDRScopeWaveform}, extman.HDRScopeWaveform)
	if len(single) != 1 {
		t.Fatalf("expected at least 1 scope remaining, got %v", single)
	}

	state := ui.NewSignalFunc(HUDState{
		ScopesActive: true,
		ScopesOptions: extman.HDRScopesOptions{
			Mode:            extman.HDRScopeWaveform,
			FalseColorScale: extman.FalseColorNits,
			Tap:             extman.ScopeTapPostLUT,
			Layout:          extman.ScopeLayoutCornerHUD,
		},
		ScopesModes: []extman.HDRScopeMode{extman.HDRScopeWaveform},
	}, nil)
	popOutCalled := false
	win := NewScopesWindow(state, HUDActions{
		OnUpdateScopes: func(opts extman.HDRScopesOptions, ms []extman.HDRScopeMode) {
			st := state.Peek()
			st.ScopesOptions = opts
			st.ScopesModes = ms
			state.Set(st)
		},
		OnPopOutScopes: func() { popOutCalled = true },
	})

	tt := ui.NewTester(win.RenderView, 340, 440)
	t.Cleanup(tt.Close)
	tt.Frame()

	if err := tt.Click("Scope Mode Vectorscope (I-Line)"); err != nil {
		t.Fatalf("click Vectorscope: %v", err)
	}
	if err := tt.Click("Scope Scale IRE"); err != nil {
		t.Fatalf("click IRE: %v", err)
	}
	if err := tt.Click("Scope Tap Pre-LUT"); err != nil {
		t.Fatalf("click Pre-LUT: %v", err)
	}
	if err := tt.Click("Scope Layout Full Canvas"); err != nil {
		t.Fatalf("click Full Canvas: %v", err)
	}
	if err := tt.Click("Scopes Pop Out"); err != nil {
		t.Fatalf("click Pop Out: %v", err)
	}
	tt.Frame()

	st := state.Peek()
	if len(st.ScopesModes) != 2 || st.ScopesOptions.FalseColorScale != extman.FalseColorIRE ||
		st.ScopesOptions.Tap != extman.ScopeTapPreLUT || st.ScopesOptions.Layout != extman.ScopeLayoutFullCanvas ||
		!popOutCalled {
		t.Fatalf("unexpected scopes state: modes=%v opts=%+v popOut=%v", st.ScopesModes, st.ScopesOptions, popOutCalled)
	}
	assertReactiveHygiene(t, tt)
}

// 7. Markers Pane filtering, quick-add with drawing attachment, seek, resolve, and NLE export callbacks.
func TestMarkersPaneHeadless(t *testing.T) {
	hud := ui.NewSignalFunc(HUDState{
		Timecode:   "01:00:05:00",
		ElapsedSec: 5.0,
		FrameNum:   120,
		Rate:       timecode.Rate{Num: 24, Den: 1},
	}, nil)
	markers := ui.NewSignalFunc([]store.Marker{
		{ID: "m1", FrameNum: 24, TimeSec: 1.0, ColorLabel: "red", Category: "vfx", Body: "Remove boom mic", DrawingJSON: `[{"shape":"arrow","points":[{"x":0.1,"y":0.1},{"x":0.5,"y":0.5}],"color":"#FF3B30","stroke_width":0.004}]`},
		{ID: "m2", FrameNum: 72, TimeSec: 3.0, ColorLabel: "green", Category: "color", Body: "Match skin tones", Resolved: true},
	}, nil)
	subclips := ui.NewSignalFunc([]store.Subclip{
		{ID: "s1", Name: "Take 3 Hero", InFrame: 48, OutFrame: 168, InSec: 2.0, OutSec: 7.0, ColorLabel: "blue"},
	}, nil)
	paneState := NewMarkersPaneState()

	var seekFrame int64 = -1
	var created store.Marker
	var exported ExportFormat
	var resolvedID string

	tt := ui.NewTester(func() {
		ui.Themed(ReviewDarkTheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			RenderMarkersPane(paneState, hud, markers, subclips, func() string {
				return `[{"shape":"rect","points":[{"x":0.2,"y":0.2},{"x":0.4,"y":0.4}],"color":"#FFCC00","stroke_width":0.004}]`
			}, MarkersPaneActions{
				OnSeekToFrame: func(frame int64, _ float64) { seekFrame = frame },
				OnCreateMarker: func(m store.Marker) {
					created = m
					m.ID = "m3"
					markers.Set(append(markers.Peek(), m))
				},
				OnToggleResolved: func(id string, res bool) { resolvedID = id },
				OnExport:         func(f ExportFormat) { exported = f },
			})
		})
	}, 420, 680)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Filter hide resolved -> m2 hidden, m1 visible
	if err := tt.Click("Toggle Hide Resolved"); err != nil {
		t.Fatalf("click Hide Resolved: %v", err)
	}
	tt.Frame()
	if tt.HasText("Match skin tones") {
		t.Fatal("resolved marker should be hidden when Hide Resolved is active")
	}

	// Click marker m1 to seek
	if err := tt.Click("Seek Marker m1"); err != nil {
		t.Fatalf("click Seek Marker m1: %v", err)
	}
	if seekFrame != 24 {
		t.Errorf("seekFrame = %d, want 24", seekFrame)
	}

	// Toggle resolve on m1
	if err := tt.Click("Resolve Marker m1"); err != nil {
		t.Fatalf("click Resolve Marker m1: %v", err)
	}
	if resolvedID != "m1" {
		t.Errorf("resolvedID = %q, want m1", resolvedID)
	}

	// Quick-add marker with attached drawing
	paneState.NewBody.Set("Check highlight rolloff")
	if err := tt.Click("Attach Current Drawing"); err != nil {
		t.Fatalf("click Attach Current Drawing: %v", err)
	}
	if err := tt.Click("Add Marker Submit"); err != nil {
		t.Fatalf("click Add Marker Submit: %v", err)
	}
	tt.Frame()
	if created.Body != "Check highlight rolloff" || created.DrawingJSON == "" || created.FrameNum != 120 {
		t.Fatalf("unexpected created marker: %+v", created)
	}

	// Switch to Subclips tab & click seek
	if err := tt.Click("Markers Tab Subclips"); err != nil {
		t.Fatalf("click Subclips tab: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Take 3 Hero") {
		t.Fatal("expected subclip row")
	}
	if err := tt.Click("Seek Subclip s1"); err != nil {
		t.Fatalf("click Seek Subclip s1: %v", err)
	}
	if seekFrame != 48 {
		t.Errorf("subclip seekFrame = %d, want 48", seekFrame)
	}

	// Export to NLE dropdown -> FCPXML 1.10
	if err := tt.Click("Markers Export NLE Button"); err != nil {
		t.Fatalf("click Export NLE: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Export Format FCPXML 1.10"); err != nil {
		t.Fatalf("click FCPXML 1.10: %v", err)
	}
	tt.Frame()
	if exported != ExportFCPXML {
		t.Errorf("exported = %q, want %q", exported, ExportFCPXML)
	}
	assertReactiveHygiene(t, tt)
}

// 8. Cull Workspace keyboard shortcuts, filtering, spec chips, and Dark/Light Kubai Studio rendering.
type stubCullHost struct {
	sources  []CullSourceItem
	entries  []CullEntry
	luts     []lut.Entry
	updated  []store.ClipChanges
	opened   []store.Clip
	exported ExportFormat
	bundle   export.ExportBundle
}

func (h *stubCullHost) ListSources(context.Context) ([]CullSourceItem, error) {
	return h.sources, nil
}
func (h *stubCullHost) ListDirectory(_ context.Context, _, _ string) ([]CullEntry, error) {
	return h.entries, nil
}
func (h *stubCullHost) UpdateClips(_ context.Context, _ []string, ch store.ClipChanges) error {
	h.updated = append(h.updated, ch)
	return nil
}
func (h *stubCullHost) OpenInStudio(c store.Clip) { h.opened = append(h.opened, c) }
func (h *stubCullHost) ListLUTs() []lut.Entry     { return h.luts }
func (h *stubCullHost) ExportBundle(_ context.Context, f ExportFormat, b export.ExportBundle) error {
	h.exported = f
	h.bundle = b
	return nil
}

func TestCullWorkspaceKeysFilteringAndThemes(t *testing.T) {
	// Verify StudioThemeBridge supports both Light and Dark Studio modes
	lightBridge := ResolveStudioBridge(config.ThemeLight, true)
	darkBridge := ResolveStudioBridge(config.ThemeDark, false)
	if lightBridge.Studio.Dark || !darkBridge.Studio.Dark {
		t.Fatal("StudioThemeBridge light/dark resolution failed")
	}

	clipA := store.Clip{
		ID: "c1", SourceID: "sd1", Path: "/A001/A001_C001.MOV",
		ReelName: "A001", StartTC: "01:00:00:00", FPSNum: 50, FPSDen: 1,
		Rating: 4, ColorLabel: "green",
		TechMeta: store.TechMeta{
			Codec: "ProRes 422 HQ", Width: 3840, Height: 2160, BitDepth: 10,
			ChromaSubsampling: "4:2:2", ColorTransfer: "S-Log3", AudioChannels: 4, DurationSec: 12.0,
		},
	}
	clipB := store.Clip{
		ID: "c2", SourceID: "sd1", Path: "/A001/A001_C002.MOV",
		ReelName: "A001", StartTC: "01:05:10:00", FPSNum: 24, FPSDen: 1,
		Rating: 2, Rejected: true,
		TechMeta: store.TechMeta{
			Codec: "XAVC-I", Width: 1920, Height: 1080, BitDepth: 10,
			ChromaSubsampling: "4:2:2", ColorTransfer: "C-Log3", AudioChannels: 2, DurationSec: 8.0,
		},
	}

	specs := FormatClipSpecChips(clipA)
	joined := strings.Join(specs, " | ")
	for _, want := range []string{"4K 50p", "10-bit 4:2:2", "S-Log3", "4ch"} {
		if !strings.Contains(joined, want) {
			t.Errorf("spec chips %q missing %q", joined, want)
		}
	}

	host := &stubCullHost{
		sources: []CullSourceItem{
			{ID: "sd1", Name: "FX6 Card A", Kind: vfs.SourceLocal, RootPath: "/A001", Badge: "SD"},
			{ID: "r2", Name: "Studio R2", Kind: vfs.SourceS3, RootPath: "/dailies", Badge: "R2"},
		},
		entries: []CullEntry{
			{Entry: vfs.Entry{Name: "A001_C001.MOV", Path: "/A001/A001_C001.MOV"}, Clip: clipA, SubclipCount: 2, MarkerCount: 3},
			{Entry: vfs.Entry{Name: "A001_C002.MOV", Path: "/A001/A001_C002.MOV"}, Clip: clipB},
		},
		luts: []lut.Entry{
			{Path: "/luts/Sony_SLog3_Rec709.cube", Name: "Sony_SLog3_Rec709.cube"},
		},
	}

	st := NewCullWorkspaceState()
	st.Sources.Set(host.sources)
	st.ActiveSourceID.Set("sd1")
	st.CurrentDir.Set("/A001")
	st.Entries.Set(host.entries)
	st.FocusedClipID.Set("c1")
	st.SelectedClipIDs.Set([]string{"c1"})

	// Test keyboard shortcuts via HandleCullKey:
	// 5 -> rate 5 stars
	if !HandleCullKey(ui.KeyEvent{Key: ui.Key5}, st, host) {
		t.Fatal("Key5 should be handled")
	}
	if st.Entries.Peek()[0].Clip.Rating != 5 {
		t.Errorf("rating = %d, want 5", st.Entries.Peek()[0].Clip.Rating)
	}
	// 0 -> clear rating
	if !HandleCullKey(ui.KeyEvent{Key: ui.Key0}, st, host) {
		t.Fatal("Key0 should be handled")
	}
	if st.Entries.Peek()[0].Clip.Rating != 0 {
		t.Errorf("rating after Key0 = %d, want 0", st.Entries.Peek()[0].Clip.Rating)
	}
	// Shift+1 -> red color label
	if !HandleCullKey(ui.KeyEvent{Key: ui.Key1, Mods: ui.Shift}, st, host) {
		t.Fatal("Shift+1 should be handled")
	}
	if st.Entries.Peek()[0].Clip.ColorLabel != "red" {
		t.Errorf("ColorLabel = %q, want red", st.Entries.Peek()[0].Clip.ColorLabel)
	}
	// X -> toggle reject on, then off
	if !HandleCullKey(ui.KeyEvent{Key: ui.KeyX}, st, host) || !st.Entries.Peek()[0].Clip.Rejected {
		t.Fatal("KeyX should mark rejected")
	}
	if !HandleCullKey(ui.KeyEvent{Key: ui.KeyX}, st, host) || st.Entries.Peek()[0].Clip.Rejected {
		t.Fatal("second KeyX should clear rejected")
	}
	// Enter -> open in Studio
	if !HandleCullKey(ui.KeyEvent{Key: ui.KeyEnter}, st, host) || len(host.opened) != 1 || host.opened[0].ID != "c1" {
		t.Fatalf("KeyEnter should open c1 in Studio, opened=%+v", host.opened)
	}

	// Headless UI render in Light & Dark modes + filter & batch export
	isDark := ui.NewSignal(true)
	colorsFn := func() studio.Colors {
		if isDark.Get() {
			return studio.DarkColors
		}
		return studio.LightColors
	}

	tt := ui.NewTester(func() {
		ui.Themed(studio.DarkUITheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			RenderCullWorkspace(st, host, colorsFn)
		})
	}, 1100, 700)
	t.Cleanup(tt.Close)
	tt.Frame()

	// By default Hide Rejected hides c2, shows c1
	if !tt.HasText("A001_C001.MOV") || tt.HasText("A001_C002.MOV") {
		t.Fatal("default Hide Rejected should show c1 and hide c2")
	}

	// Switch to Show All -> both visible
	if err := tt.Click("Cull Rejected Show All"); err != nil {
		t.Fatalf("click Show All: %v", err)
	}
	tt.Frame()
	if !tt.HasText("A001_C002.MOV") {
		t.Fatal("Show All should reveal rejected clip c2")
	}

	// Switch to Filmstrip view & Light theme
	if err := tt.Click("Cull View Filmstrip"); err != nil {
		t.Fatalf("click Filmstrip: %v", err)
	}
	isDark.Set(false)
	tt.Frame()
	if st.Density.Peek() != CullViewFilmstrip {
		t.Errorf("Density = %q, want filmstrip", st.Density.Peek())
	}

	// Batch Assign LUT -> Sony_SLog3_Rec709.cube
	if err := tt.Click("Batch Assign LUT"); err != nil {
		t.Fatalf("click Batch Assign LUT: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Batch LUT Sony_SLog3_Rec709.cube"); err != nil {
		t.Fatalf("click Batch LUT item: %v", err)
	}
	tt.Frame()
	if st.Entries.Peek()[0].Clip.AssignedLUT != "/luts/Sony_SLog3_Rec709.cube" {
		t.Errorf("AssignedLUT = %q, want Sony_SLog3_Rec709.cube", st.Entries.Peek()[0].Clip.AssignedLUT)
	}

	// Batch Export NLE -> Premiere XMEML
	if err := tt.Click("Batch Export NLE"); err != nil {
		t.Fatalf("click Batch Export NLE: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Export Format Premiere XMEML"); err != nil {
		t.Fatalf("click Premiere XMEML: %v", err)
	}
	tt.Frame()
	if host.exported != ExportPremiereXML || len(host.bundle.Clips) == 0 {
		t.Fatalf("expected Premiere XMEML export with clips, got format=%q clips=%d", host.exported, len(host.bundle.Clips))
	}
	assertReactiveHygiene(t, tt)
}

func TestZoomPanOverlayHeadlessDragAndReset(t *testing.T) {
	state := ui.NewSignalFunc(HUDState{
		ZoomLevel: 2.0,
		PanX:      0,
		PanY:      0,
	}, nil)
	resetCalled := false

	tt := ui.NewTester(func() {
		ui.Themed(ReviewDarkTheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			RenderZoomPanOverlay(state, HUDActions{
				OnSetPan: func(px, py float64) {
					st := state.Peek()
					st.PanX, st.PanY = px, py
					state.Set(st)
				},
				OnSetZoom: func(z float64) {
					st := state.Peek()
					st.ZoomLevel = z
					state.Set(st)
				},
				OnResetZoom: func() {
					resetCalled = true
					st := state.Peek()
					st.ZoomLevel, st.PanX, st.PanY = 0, 0, 0
					state.Set(st)
				},
			})
		})
	}, 1000, 500)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Drag to pan (+200px X, +100px Y -> +0.2, +0.2)
	tt.Drag(ui.Point{X: 300, Y: 200}, ui.Point{X: 500, Y: 300})
	tt.Frame()
	assertNearFloat(t, "PanX", state.Peek().PanX, 0.2, 0.02)
	assertNearFloat(t, "PanY", state.Peek().PanY, 0.2, 0.02)

	// Switch to 400%, then Reset
	if err := tt.Click("Zoom 400%"); err != nil {
		t.Fatalf("click Zoom 400%%: %v", err)
	}
	tt.Frame()
	assertNearFloat(t, "ZoomLevel", state.Peek().ZoomLevel, 4.0, 0.01)

	if err := tt.Click("Reset Zoom"); err != nil {
		t.Fatalf("click Reset Zoom: %v", err)
	}
	tt.Frame()
	if !resetCalled || state.Peek().ZoomLevel != 0 {
		t.Fatalf("expected Reset Zoom, resetCalled=%v zoom=%v", resetCalled, state.Peek().ZoomLevel)
	}
	assertReactiveHygiene(t, tt)
}

// 9. Vector icon registry: every bespoke SVG & Kubai Line icon must parse cleanly with zero panics.
func TestAllReviewIconsParseWithoutPanic(t *testing.T) {
	names := AllReviewIconNames()
	if len(names) < 35 {
		t.Fatalf("expected at least 35 registered review icons, got %d", len(names))
	}
	for _, name := range names {
		svg := ReviewIcon(name)
		if svg == nil {
			t.Errorf("ReviewIcon(%q) returned nil", name)
		}
	}
}

// 10. Precision timeline scrubber math, pointer drag/click seeking, In/Out bracket,
// Marker pins, and Color Signal Chain pill rendering.
func TestPrecisionTimelineScrubberAndColorSignalChain(t *testing.T) {
	assertNearFloat(t, "frac(-10)", ComputeScrubberFraction(-10, 400), 0.0, 1e-6)
	assertNearFloat(t, "frac(0)", ComputeScrubberFraction(0, 400), 0.0, 1e-6)
	assertNearFloat(t, "frac(100)", ComputeScrubberFraction(100, 400), 0.25, 1e-6)
	assertNearFloat(t, "frac(400)", ComputeScrubberFraction(400, 400), 1.0, 1e-6)
	assertNearFloat(t, "frac(500)", ComputeScrubberFraction(500, 400), 1.0, 1e-6)
	assertNearFloat(t, "frac(zeroW)", ComputeScrubberFraction(50, 0), 0.0, 1e-6)
	assertNearFloat(t, "frac(NaN)", ComputeScrubberFraction(float32(math.NaN()), 400), 0.0, 1e-6)

	state := ui.NewSignalFunc(HUDState{
		WorkspaceMode: corereview.ModeStudio,
		ClipTitle:     "A004_C012_PRO.mov",
		ClipCodec:     "ProRes 422 HQ",
		ClipWidth:     1920,
		ClipHeight:    1080,
		Timecode:      "01:14:25:12",
		ElapsedSec:    30.0,
		DurationSec:   100.0,
		FrameNum:      720,
		Rate:          timecode.Rate{Num: 24, Den: 1},
		HasIn:         true,
		HasOut:        true,
		InFrame:       240,
		OutFrame:      1440,
		InSec:         10.0,
		OutSec:        60.0,
		SourceColor: color.ColorInfo{
			BitDepth:          10,
			ChromaSubsampling: "4:2:2",
			DetectedLog:       lut.SLog3,
			IsLog:             true,
		},
		TechLUTName: "SLog3_to_Rec709.cube",
		ColorPreset: color.PresetRec709Gamma24,
		MarkerCount: 2,
		TimelineMarkers: []TimelineMarkerTick{
			{ID: "m1", FrameNum: 480, TimeSec: 20.0, ColorLabel: "red", Category: "vfx", Body: "Boom mic"},
			{ID: "m2", FrameNum: 1200, TimeSec: 50.0, ColorLabel: "green", Category: "color", Body: "Match skin"},
		},
	}, nil)

	var seekCalls []float64
	ctrl := NewStudioHUDController()
	actions := HUDActions{
		OnSeekSeconds: func(sec float64) {
			seekCalls = append(seekCalls, sec)
			st := state.Peek()
			st.ElapsedSec = sec
			state.Set(st)
		},
		OnToggleLUTBypass: func() {
			st := state.Peek()
			st.LUTBypass = !st.LUTBypass
			state.Set(st)
		},
	}

	tt := ui.NewTester(func() {
		ui.Themed(ReviewDarkTheme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			RenderStudioHUD(ctrl, state, actions)
		})
	}, 1280, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Verify top instrument bar elements & Color Signal Chain pill
	for _, want := range []string{
		"Studio Color Signal Chain",
		"Color Chain Source",
		"Studio LUT Pill",
		"Toggle LUT Bypass",
		"Studio Color Preset Button",
		"Studio Timeline Scrubber",
	} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("missing expected Studio HUD element %q", want)
		}
	}
	if !tt.HasText("A004_C012_PRO.mov") || !tt.HasText("S-Log3") || !tt.HasText("SLog3_to_Rec709.cube") {
		t.Fatal("expected clip title, S-Log3 source space, and active LUT name in top instrument bar")
	}

	// Toggle LUT Bypass inside signal chain -> switches LUT segment to BYPASS
	if err := tt.Click("Toggle LUT Bypass"); err != nil {
		t.Fatalf("click Toggle LUT Bypass: %v", err)
	}
	tt.Frame()
	if !state.Peek().LUTBypass || !tt.HasText("BYPASS") {
		t.Fatal("expected LUT bypass indicator in Color Signal Chain pill")
	}

	// Drag across the precision timeline scrubber (1280px wide, 14px left/right padding -> innerW = 1252)
	scrubber, ok := tt.Find("Studio Timeline Scrubber")
	if !ok {
		t.Fatal("Studio Timeline Scrubber not found")
	}
	midY := scrubber.Y + scrubber.H/2
	// Click at 50% of inner track (x = 14 + 626 = 640) and drag to 75% (x = 14 + 939 = 953)
	tt.Drag(ui.Point{X: 640, Y: midY}, ui.Point{X: 953, Y: midY})
	tt.Frame()
	if len(seekCalls) < 2 {
		t.Fatalf("expected seek callbacks during scrubber drag, got %v", seekCalls)
	}
	assertNearFloat(t, "initial press seek", seekCalls[0], 50.0, 1.5)
	assertNearFloat(t, "final drag seek", seekCalls[len(seekCalls)-1], 75.0, 1.5)
	assertReactiveHygiene(t, tt)
}

type stubNotifyingCullHost struct {
	stubCullHost
	listeners  []func(sourceID, dir string)
	unsubCount int
}

func (h *stubNotifyingCullHost) SubscribeChanges(fn func(sourceID, dir string)) func() {
	idx := len(h.listeners)
	h.listeners = append(h.listeners, fn)
	return func() {
		h.unsubCount++
		h.listeners[idx] = nil
	}
}

func (h *stubNotifyingCullHost) notify(sourceID, dir string) {
	for _, fn := range h.listeners {
		if fn != nil {
			fn(sourceID, dir)
		}
	}
}

// 11. 3-Pane Dark-Room Culling Workbench: Sources rail, Smart Bins, Folders strip,
// Responsive Grid, Technical Inspector Drawer, and live CullChangeNotifier refresh.
func TestCullWorkbench3PaneSmartBinsInspectorAndLiveRefresh(t *testing.T) {
	clipHero := store.Clip{
		ID: "hero-1", SourceID: "sd1", Path: "/A001/A001_C001.MOV",
		FileSize: 512 * 1024 * 1024, ReelName: "A001", StartTC: "01:00:00:00",
		FPSNum: 50, FPSDen: 1, Rating: 4, ColorLabel: "green", Notes: "Hero take",
		TechMeta: store.TechMeta{
			Codec: "ProRes 422 HQ", Width: 3840, Height: 2160, BitDepth: 10,
			ChromaSubsampling: "4:2:2", ColorPrimaries: "BT.2020", ColorTransfer: "S-Log3",
			ColorRange: "Full", CameraVendor: "Sony", CameraModel: "FX6",
			AudioChannels: 4, AudioLayout: "quad", DurationSec: 12.0,
		},
	}
	clipRej := store.Clip{
		ID: "rej-2", SourceID: "sd1", Path: "/A001/A001_C002.MOV",
		ReelName: "A001", StartTC: "01:02:00:00", FPSNum: 24, FPSDen: 1,
		Rating: 1, Rejected: true,
		TechMeta: store.TechMeta{Codec: "XAVC-I", Width: 1920, Height: 1080},
	}

	host := &stubNotifyingCullHost{
		stubCullHost: stubCullHost{
			sources: []CullSourceItem{
				{ID: "sd1", Name: "FX6 Card A", Kind: vfs.SourceLocal, RootPath: "/A001", Badge: "SD"},
				{ID: "r2", Name: "Dailies R2", Kind: vfs.SourceS3, RootPath: "/", Badge: "R2"},
			},
			entries: []CullEntry{
				{Entry: vfs.Entry{Name: "B_CAM", Path: "/A001/B_CAM", IsDir: true}},
				{Entry: vfs.Entry{Name: "A001_C001.MOV", Path: "/A001/A001_C001.MOV", Size: 512 * 1024 * 1024}, Clip: clipHero, SubclipCount: 1, MarkerCount: 2},
				{Entry: vfs.Entry{Name: "A001_C002.MOV", Path: "/A001/A001_C002.MOV"}, Clip: clipRej},
			},
			luts: []lut.Entry{{Path: "/luts/Sony.cube", Name: "Sony.cube"}},
		},
	}

	st := NewCullWorkspaceState()
	st.Sources.Set(host.sources)
	st.ActiveSourceID.Set("sd1")
	st.CurrentDir.Set("/A001")
	st.Entries.Set(host.entries)
	st.selectClip("hero-1")

	backClicked := false
	mounted := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Show(mounted.Get, func() {
			RenderCullWorkspaceWithChrome(st, host, CullWorkspaceChrome{
				OnBackToCinema: func() { backClicked = true },
				BackLabel:      "Back",
			})
		})
	}, 1360, 820)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Verify 3-pane layout + folders strip + technical inspector metadata
	for _, want := range []string{
		"Studio Workbench Header",
		"Switch to Cinema Mode",
		"Cull Sources Sidebar",
		"Cull Folders Strip",
		"Cull Folder B_CAM",
		"Cull Clips Container",
		"Cull Technical Inspector",
		"Inspector Tech Metadata",
		"Inspector Notes Input",
	} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("missing 3-pane workbench element %q", want)
		}
	}
	if !tt.HasText("Sony FX6") || !tt.HasText("512.0 MB") {
		t.Fatal("expected structured camera & file size metadata in Technical Inspector")
	}

	// Smart Bin: Rejected shows only rej-2; Has Markers shows hero-1; All resets
	if err := tt.Click("Smart Bin Rejected"); err != nil {
		t.Fatalf("click Smart Bin Rejected: %v", err)
	}
	tt.Frame()
	if !tt.HasText("A001_C002.MOV") {
		t.Fatal("Smart Bin Rejected should show rejected clip")
	}
	if err := tt.Click("Smart Bin Markers"); err != nil {
		t.Fatalf("click Smart Bin Markers: %v", err)
	}
	tt.Frame()
	if !tt.HasText("A001_C001.MOV") || tt.HasText("A001_C002.MOV") {
		t.Fatal("Smart Bin Markers should show only clips with markers")
	}
	if err := tt.Click("Smart Bin All"); err != nil {
		t.Fatalf("click Smart Bin All: %v", err)
	}
	tt.Frame()

	// Save clip notes from Inspector
	st.InspectorNotes.Set("Approved for color")
	if err := tt.Click("Inspector Save Notes"); err != nil {
		t.Fatalf("click Inspector Save Notes: %v", err)
	}
	tt.Frame()
	if len(host.updated) == 0 || host.updated[len(host.updated)-1].Notes == nil || *host.updated[len(host.updated)-1].Notes != "Approved for color" {
		t.Fatalf("expected Notes update via Inspector, got %+v", host.updated)
	}

	// Live async refresh via CullChangeNotifier delivers a decoded 16:9 thumbnail
	bmp := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 16, 9)))
	host.entries[1].Thumbnail = bmp
	host.notify("sd1", "/A001")
	tt.Frame()
	if st.Entries.Peek()[1].Thumbnail != bmp {
		t.Fatal("expected CullChangeNotifier to refresh entries with decoded thumbnail")
	}

	// Toggle Inspector Drawer off and back on
	if err := tt.Click("Toggle Cull Inspector"); err != nil {
		t.Fatalf("click Toggle Cull Inspector: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Cull Technical Inspector"); ok {
		t.Fatal("Inspector Drawer should hide when toggled off")
	}

	// Back button callback
	if err := tt.Click("Switch to Cinema Mode"); err != nil {
		t.Fatalf("click Switch to Cinema Mode: %v", err)
	}
	if !backClicked {
		t.Fatal("expected OnBackToCinema callback")
	}

	// Unmounting workbench cleans up CullChangeNotifier subscription
	mounted.Set(false)
	tt.Frame()
	if host.unsubCount != 1 {
		t.Fatalf("expected CullChangeNotifier unsubscribe on cleanup, got %d", host.unsubCount)
	}
	assertReactiveHygiene(t, tt)
}
