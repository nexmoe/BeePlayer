package mainwin

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/compare"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
)

func TestMainWindowCinemaModeHasZeroStudioOverlaysAndShowsSuggestBanner(t *testing.T) {
	mw, _, _, _ := newTestMainWindow(t)

	hudSig := ui.NewSignalFunc(uireview.HUDState{
		WorkspaceMode:     review.ModeCinema,
		CompareActive:     true,
		AudioMeterEnabled: true,
		ScopesActive:      true,
		DrawActive:        true,
		LoupeActive:       true,
		ZoomLevel:         2.0,
		Guides:            uireview.GuideConfig{Aspect: uireview.GuideAspect916, DimOpacity: 0.5},
	}, nil)
	mw.SetReviewHUD(hudSig, uireview.HUDActions{})

	accepted := false
	dismissed := false
	mw.SetStudioSuggestBanner("ProRes / S-Log3", func() { accepted = true }, func() { dismissed = true })

	tt := ui.NewTester(mw.View, 1100, 680)
	defer tt.Close()
	tt.Frame()

	// Cinema mode must render zero Studio HUD or Studio overlay elements.
	for _, forbidden := range []string{
		"Studio Pro HUD",
		"Studio Top Bar",
		"Studio Bottom Bar",
		"Studio Overlays Layer",
		"Studio A/B Compare Overlay",
		"Studio Audio Meters",
		"Studio Scopes Panel",
		"Studio Pixel Loupe HUD",
	} {
		if _, found := tt.Find(forbidden); found {
			t.Errorf("Cinema mode must not mount Studio element %q", forbidden)
		}
	}

	// Non-blocking auto-suggest toast pill renders in Cinema mode.
	if _, ok := tt.Find("Studio Suggest Banner"); !ok {
		t.Fatalf("expected Studio Suggest Banner in Cinema mode")
	}

	// Click Accept button -> triggers onAccept and clears banner.
	if err := tt.Click("Switch to Studio"); err != nil {
		t.Fatalf("click Switch to Studio: %v", err)
	}
	tt.Frame()
	if !accepted || dismissed {
		t.Fatalf("expected accepted=true dismissed=false, got accepted=%v dismissed=%v", accepted, dismissed)
	}
	if _, ok := tt.Find("Studio Suggest Banner"); ok {
		t.Fatalf("expected Studio Suggest Banner to clear after accept")
	}

	// Re-show and dismiss.
	mw.SetStudioSuggestBanner("MXF", func() {}, func() { dismissed = true })
	tt.Frame()
	if err := tt.Click("Dismiss Studio Suggestion"); err != nil {
		t.Fatalf("click Dismiss Studio Suggestion: %v", err)
	}
	tt.Frame()
	if !dismissed {
		t.Fatalf("expected onDismiss callback to fire")
	}
	if _, ok := tt.Find("Studio Suggest Banner"); ok {
		t.Fatalf("expected Studio Suggest Banner to clear after dismiss")
	}
}

func TestMainWindowStudioModeMountsHUDAndOverlaysInZOrder(t *testing.T) {
	mw, _, _, _ := newTestMainWindow(t)

	hudSig := ui.NewSignalFunc(uireview.HUDState{
		WorkspaceMode:     review.ModeStudio,
		ClipName:          "A001_C004.mov",
		Timecode:          "01:02:03:04",
		VideoWidth:        1920,
		VideoHeight:       1080,
		Guides:            uireview.GuideConfig{Aspect: uireview.GuideAspect916, DimOpacity: 0.5, ActionSafe: true},
		CompareActive:     true,
		CompareSession:    compare.NewSession(),
		CompareNameA:      "v1.mov",
		CompareNameB:      "v2.mov",
		ZoomLevel:         2.0,
		LoupeActive:       true,
		AudioMeterEnabled: true,
		ScopesActive:      true,
		DrawActive:        true,
	}, nil)
	audioSig := ui.NewSignalFunc(mpv.AudioMeterFrame{
		MomentaryLUFS:  -14.2,
		IntegratedLUFS: -16.0,
		Channels: []mpv.AudioMeterChannel{
			{Label: "L", PeakDBFS: -12, RMSDBFS: -18},
			{Label: "R", PeakDBFS: -10, RMSDBFS: -16},
		},
	}, nil)
	loupeSig := ui.NewSignalFunc(uireview.LoupeSample{
		Visible: true, NormX: 0.5, NormY: 0.5, R8: 128, G8: 192, B8: 64,
	}, nil)
	dc := uireview.NewDrawController()
	dst := dc.State.Peek()
	dst.Commit(store.VectorDrawing{
		Shape:       store.ShapeArrow,
		Color:       "#FF3B30",
		StrokeWidth: 0.004,
		Points:      []store.Point{{X: 0.2, Y: 0.2}, {X: 0.7, Y: 0.6}},
	})
	dc.State.Set(dst)

	mw.SetReviewHUD(hudSig, uireview.HUDActions{})
	mw.SetAudioMeterReader(audioSig)
	mw.SetLoupeReader(loupeSig)
	mw.SetDrawController(dc)

	tt := ui.NewTester(mw.View, 1200, 720)
	defer tt.Close()
	tt.Frame()

	// Studio HUD replaces Cinema OSC.
	for _, want := range []string{
		"Studio Pro HUD",
		"Studio Top Bar",
		"Studio Bottom Bar",
		"Studio Overlays Layer",
		"Studio A/B Compare Overlay",
		"Studio Zoom Pan Layer",
		"Studio Pixel Loupe HUD",
		"Studio Audio Meters",
		"Studio Scopes Panel",
	} {
		if _, found := tt.Find(want); !found {
			t.Errorf("Studio mode missing expected element %q", want)
		}
	}

	// Verify draw overlay is active while DrawActive == true.
	if !dc.State.Peek().Active {
		t.Errorf("expected DrawController.Active to sync to true when HUDState.DrawActive=true")
	}

	// Verify Cinema OSC play slider is not mounted while in Studio mode.
	if _, found := tt.Find("Cinema Bottom Bar"); found {
		t.Errorf("Cinema Bottom Bar must not render in Studio mode")
	}

	// Switch back to Cinema -> Studio HUD and overlays unmount cleanly.
	st := hudSig.Peek()
	st.WorkspaceMode = review.ModeCinema
	hudSig.Set(st)
	tt.Frame()

	if _, found := tt.Find("Studio Pro HUD"); found {
		t.Errorf("Studio Pro HUD should unmount after switching back to Cinema mode")
	}
	if _, found := tt.Find("Studio Overlays Layer"); found {
		t.Errorf("Studio Overlays Layer should unmount after switching back to Cinema mode")
	}
}

func TestMainWindowStudioKeyboardShortcuts(t *testing.T) {
	mw, _, _, _ := newTestMainWindow(t)
	mw.goos = "darwin"

	hudSig := ui.NewSignalFunc(uireview.HUDState{
		WorkspaceMode:  review.ModeCinema,
		CompareActive:  true,
		CompareSession: compare.NewSession(),
	}, nil)

	var log []string
	var lastStep int
	var lastRate int
	var lastColor string
	var lastMarkerJSON string
	var lastCompare compare.Session

	actions := uireview.HUDActions{
		OnSwitchMode: func(mode review.WorkspaceMode) {
			log = append(log, "mode:"+string(mode))
			st := hudSig.Peek()
			st.WorkspaceMode = mode
			hudSig.Set(st)
		},
		OnShuttleReverse:  func() { log = append(log, "J") },
		OnShuttleStop:     func() { log = append(log, "K") },
		OnShuttleForward:  func() { log = append(log, "L") },
		OnToggleLUTBypass: func() { log = append(log, "LUT_BYPASS") },
		OnStepFrame:       func(d int) { lastStep = d; log = append(log, "STEP") },
		OnMarkIn:          func() { log = append(log, "IN") },
		OnMarkOut:         func() { log = append(log, "OUT") },
		OnSaveSubclip:     func() { log = append(log, "SUBCLIP") },
		OnToggleDraw:      func() { log = append(log, "DRAW") },
		OnUpdateCompare: func(s compare.Session) {
			lastCompare = s
			st := hudSig.Peek()
			st.CompareSession = s
			hudSig.Set(st)
			log = append(log, "COMPARE_TAB")
		},
	}

	dc := uireview.NewDrawController()
	dst := dc.State.Peek()
	dst.Commit(store.VectorDrawing{
		Shape:       store.ShapeRect,
		Color:       "#FFD60A",
		StrokeWidth: 0.005,
		Points:      []store.Point{{X: 0.1, Y: 0.1}, {X: 0.5, Y: 0.5}},
	})
	dc.State.Set(dst)

	mw.SetReviewHUD(hudSig, actions)
	mw.SetDrawController(dc)
	mw.SetOnQuickMarker(func(raw string) { lastMarkerJSON = raw; log = append(log, "MARKER") })
	mw.SetOnQuickRate(func(r int) { lastRate = r; log = append(log, "RATE") })
	mw.SetOnQuickColorLabel(func(lbl string) { lastColor = lbl; log = append(log, "COLOR") })
	mw.SetOnToggleReject(func() { log = append(log, "REJECT") })

	// In Cinema mode, Studio-only shortcuts (J/K/L, 1..5, X) must NOT trigger Studio handlers.
	if mw.handleReviewKeyEvent(ui.KeyEvent{Key: ui.KeyJ}) {
		t.Fatalf("J must not be intercepted by Studio in Cinema mode")
	}
	if mw.handleReviewKeyEvent(ui.KeyEvent{Key: ui.KeyX}) {
		t.Fatalf("X must not be intercepted by Studio in Cinema mode")
	}

	// Shift+Cmd+P toggles Cinema -> Studio on macOS.
	if !mw.handleReviewKeyEvent(ui.KeyEvent{Key: ui.KeyP, Mods: ui.Shift | ui.Super}) {
		t.Fatalf("expected Shift+Cmd+P to toggle into Studio mode")
	}
	if hudSig.Peek().WorkspaceMode != review.ModeStudio {
		t.Fatalf("expected ModeStudio, got %q", hudSig.Peek().WorkspaceMode)
	}

	// Verify all Studio shortcuts.
	send := func(ev ui.KeyEvent, name string) {
		t.Helper()
		if !mw.handleReviewKeyEvent(ev) {
			t.Fatalf("expected Studio shortcut %s to be handled", name)
		}
	}

	send(ui.KeyEvent{Key: ui.KeyJ}, "J")
	send(ui.KeyEvent{Key: ui.KeyK}, "K")
	send(ui.KeyEvent{Key: ui.KeyL}, "L")
	send(ui.KeyEvent{Key: ui.KeyL, Mods: ui.Shift}, "Shift+L")
	send(ui.KeyEvent{Key: ui.KeyL, Mods: ui.Alt}, "Alt+L")
	send(ui.KeyEvent{Key: ui.KeyComma}, ",")
	if lastStep != -1 {
		t.Fatalf("expected step -1, got %d", lastStep)
	}
	send(ui.KeyEvent{Key: ui.KeyPeriod}, ".")
	if lastStep != 1 {
		t.Fatalf("expected step +1, got %d", lastStep)
	}
	send(ui.KeyEvent{Key: ui.KeyG}, "G")
	if !mw.review.hudCtrl.TCJumpPopoverOpen.Peek() {
		t.Fatalf("expected G to open Timecode Jump popover")
	}
	// Escape closes open Studio popover.
	if !mw.handleReviewEscape() {
		t.Fatalf("expected Escape to close open Studio popover")
	}
	if mw.review.hudCtrl.TCJumpPopoverOpen.Peek() {
		t.Fatalf("expected Timecode Jump popover closed after Escape")
	}

	send(ui.KeyEvent{Key: ui.KeyI}, "I")
	send(ui.KeyEvent{Key: ui.KeyO}, "O")
	send(ui.KeyEvent{Key: ui.KeyA, Mods: ui.Shift}, "Shift+A")
	send(ui.KeyEvent{Key: ui.KeyM}, "M")
	if !strings.Contains(lastMarkerJSON, `"shape":"rect"`) {
		t.Fatalf("expected quick marker to include drawing JSON, got %q", lastMarkerJSON)
	}
	send(ui.KeyEvent{Key: ui.KeyD}, "D")
	send(ui.KeyEvent{Key: ui.KeyTab}, "Tab")
	if lastCompare.Mode != compare.ModeToggle || !lastCompare.ShowB {
		t.Fatalf("expected Tab to toggle A/B compare, got %+v", lastCompare)
	}

	send(ui.KeyEvent{Key: ui.Key4}, "4")
	if lastRate != 4 {
		t.Fatalf("expected rating 4, got %d", lastRate)
	}
	send(ui.KeyEvent{Key: ui.Key0}, "0")
	if lastRate != 0 {
		t.Fatalf("expected clear rating 0, got %d", lastRate)
	}
	send(ui.KeyEvent{Key: ui.KeyX}, "X")
	send(ui.KeyEvent{Key: ui.Key3, Mods: ui.Shift}, "Shift+3")
	if lastColor != "green" {
		t.Fatalf("expected Shift+3 -> green, got %q", lastColor)
	}

	// Windows/Linux: Shift+Ctrl+P toggles back to Cinema.
	mw.goos = "windows"
	if !mw.handleReviewKeyEvent(ui.KeyEvent{Key: ui.KeyP, Mods: ui.Shift | ui.Ctrl}) {
		t.Fatalf("expected Shift+Ctrl+P to toggle back to Cinema on Windows")
	}
	if hudSig.Peek().WorkspaceMode != review.ModeCinema {
		t.Fatalf("expected ModeCinema, got %q", hudSig.Peek().WorkspaceMode)
	}
}

func TestMainWindowReviewDragAndDropLUTAndCompareB(t *testing.T) {
	mw, _, _, _ := newTestMainWindow(t)

	hudSig := ui.NewSignalFunc(uireview.HUDState{WorkspaceMode: review.ModeStudio}, nil)
	mw.SetReviewHUD(hudSig, uireview.HUDActions{})

	var droppedLUTs []string
	var droppedCompareB []string
	mw.SetOnDropLUT(func(path string) { droppedLUTs = append(droppedLUTs, path) })
	mw.SetOnDropCompareB(func(path string) { droppedCompareB = append(droppedCompareB, path) })

	// Dropping .cube and .3dl files routes to onDropLUT, never opening as media.
	if HasMediaPath([]string{"/luts/Sony_SLog3.cube", "/luts/Canon.3DL"}) {
		t.Fatalf("LUT files must not be classified as media paths")
	}
	mw.HandleDroppedPathsWithMods([]string{"/luts/Sony_SLog3.cube", "/luts/Canon.3DL"}, false)
	if len(droppedLUTs) != 2 || droppedLUTs[0] != "/luts/Sony_SLog3.cube" || droppedLUTs[1] != "/luts/Canon.3DL" {
		t.Fatalf("unexpected droppedLUTs: %v", droppedLUTs)
	}
	if len(droppedCompareB) != 0 {
		t.Fatalf("expected no compareB calls for LUT drop, got %v", droppedCompareB)
	}

	// Holding Alt/Option while dropping a video file in Studio mode routes to onDropCompareB.
	mw.HandleDroppedPathsWithMods([]string{"/clips/A002_V2.mov"}, true)
	if len(droppedCompareB) != 1 || droppedCompareB[0] != "/clips/A002_V2.mov" {
		t.Fatalf("expected Alt+drop in Studio mode to invoke onDropCompareB, got %v", droppedCompareB)
	}

	// In Cinema mode, Alt+drop must NOT invoke onDropCompareB.
	hudSig.Set(uireview.HUDState{WorkspaceMode: review.ModeCinema})
	mw.HandleDroppedPathsWithMods([]string{"/clips/Cinema.mkv"}, true)
	if len(droppedCompareB) != 1 {
		t.Fatalf("Alt+drop in Cinema mode must not invoke onDropCompareB, got %v", droppedCompareB)
	}
}
