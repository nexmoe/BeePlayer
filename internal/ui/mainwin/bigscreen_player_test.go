package mainwin

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
)

func enableBigScreenForTest(t *testing.T) {
	t.Helper()
	prev := platform.IsBigScreen()
	platform.SetBigScreenMode(true)
	t.Cleanup(func() {
		platform.SetBigScreenMode(prev)
	})
}

func TestBigScreenOSCMetricsAndReactiveWatch(t *testing.T) {
	desktop := ComputeCinemaOSCLayoutForBigScreen(1280, false)
	tv := ComputeCinemaOSCLayoutForBigScreen(1280, true)

	if !tv.IsBigScreen {
		t.Fatal("expected tv.IsBigScreen = true")
	}
	if tv.TimeFontSize != 21 || tv.SpeedFontSize != 21 || tv.ChapterFontSize != 19 {
		t.Fatalf("expected 10-foot OSC typography (time=21 speed=21 chapter=19), got time=%.1f speed=%.1f chapter=%.1f",
			tv.TimeFontSize, tv.SpeedFontSize, tv.ChapterFontSize)
	}
	if tv.PlayBtnSize != 66 || tv.IconBtnSize != 52 || tv.PlayBtnSize < desktop.PlayBtnSize*1.35 || tv.IconBtnSize < desktop.IconBtnSize*1.35 {
		t.Fatalf("expected 10-foot OSC buttons (play=66 icon=52), desktop=%v/%v tv=%v/%v", desktop.PlayBtnSize, desktop.IconBtnSize, tv.PlayBtnSize, tv.IconBtnSize)
	}
	if tv.ProgressIdleHeight != 6 || tv.ProgressFocusedHeight != 11 {
		t.Fatalf("expected progress bar 6px idle -> 11px focused, got idle=%.1f focused=%.1f",
			tv.ProgressIdleHeight, tv.ProgressFocusedHeight)
	}
	if tv.OverscanPadX < 48 || tv.OverscanPadY < 34 {
		t.Fatalf("expected 10-foot OSC padding >= (48, 34), got (%.1f, %.1f)", tv.OverscanPadX, tv.OverscanPadY)
	}
	ovX, ovY := ComputeTVOverscanPadding(1920, 1080)
	if ovX < 96 || ovY < 54 {
		t.Fatalf("expected 5%% overscan on 1920x1080 >= (96, 54), got (%.1f, %.1f)", ovX, ovY)
	}

	// Reactive WatchBigScreen updates MainWindow without recreating it.
	prev := platform.IsBigScreen()
	platform.SetBigScreenMode(false)
	t.Cleanup(func() { platform.SetBigScreenMode(prev) })

	mw, _, _ := newEmbeddedTestPlayer(t)
	tt := ui.NewTester(mw.View, 1280, 720)
	defer tt.Close()

	if mw.isBigScreenPeek() {
		t.Fatal("expected bigScreen off initially")
	}
	platform.SetBigScreenMode(true)
	tt.Frame()
	if !mw.isBigScreenPeek() {
		t.Fatal("expected MainWindow to reactively enable bigScreen via platform.WatchBigScreen")
	}
	if _, ok := tt.Find("TV Progress Bar"); !ok {
		t.Fatalf("expected 10-foot TV Progress Bar rendered in Big Screen mode, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("TV Input Glyph Legend"); !ok {
		t.Fatalf("expected TV Input Glyph Legend rendered in Big Screen mode")
	}
}

func TestBigScreenProgressiveSeekerTapAndShuttle(t *testing.T) {
	enableBigScreenForTest(t)
	mw, _, backend := newEmbeddedTestPlayer(t)
	tt := ui.NewTester(mw.View, 1280, 720)
	defer tt.Close()

	// Short double-tap ActionRight accumulates +20s preview and commits a single seek after debounce.
	for range 2 {
		if !mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionRight, Pressed: true, Device: gamepad.DeviceRemote}) {
			t.Fatal("expected ActionRight press handled")
		}
		if !mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionRight, Pressed: false, Device: gamepad.DeviceRemote}) {
			t.Fatal("expected ActionRight release handled")
		}
	}
	tt.Frame()
	prev, active := mw.ProgressiveSeekPreview()
	if !active || prev.DeltaSec != 20 {
		t.Fatalf("expected active +20s progressive preview, got active=%t preview=%+v", active, prev)
	}
	if len(backend.seekCommands()) != 0 {
		t.Fatalf("expected seek debounced before 300ms, got %v", backend.seekCommands())
	}

	// Wait past 300ms debounce for single coalesced seek commit.
	deadline := time.Now().Add(900 * time.Millisecond)
	for time.Now().Before(deadline) {
		tt.Frame()
		if len(backend.seekCommands()) > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	seeks := backend.seekCommands()
	if len(seeks) != 1 || !strings.HasPrefix(seeks[0][1], "20") {
		t.Fatalf("expected single coalesced +20s seek commit, got %v", seeks)
	}

	// LT/RT (ActionSeekBack / ActionSeekForward) also drive ProgressiveSeeker.
	mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionSeekBack, Pressed: true, Device: gamepad.DeviceXbox})
	mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionSeekBack, Pressed: false, Device: gamepad.DeviceXbox})
	tt.Frame()
	prev, active = mw.ProgressiveSeekPreview()
	if !active || prev.DeltaSec != -10 {
		t.Fatalf("expected -10s preview from ActionSeekBack, got active=%t preview=%+v", active, prev)
	}
}

func TestBigScreenMinimalAdjustmentBarAndBackToMenu(t *testing.T) {
	enableBigScreenForTest(t)
	mw, _, backend := newEmbeddedTestPlayer(t)
	tt := ui.NewTester(mw.View, 1280, 720)
	defer tt.Close()

	// Open from Quick Settings popover so Back returns cleanly to menu.
	mw.setExclusivePopover(mw.settingsPopoverOpen, true)
	mw.OpenMinimalAdjustmentBar(TVAdjustSubtitleDelay)
	tt.Frame()

	if mw.settingsPopoverOpen.Peek() {
		t.Fatal("expected popover collapsed when Minimal Adjustment Bar opens")
	}
	if kind, ok := mw.ActiveMinimalAdjustment(); !ok || kind != TVAdjustSubtitleDelay {
		t.Fatalf("expected TVAdjustSubtitleDelay active, got %v (%t)", kind, ok)
	}

	// Step left 3 times (-150ms).
	for range 3 {
		mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionLeft, Pressed: true, Device: gamepad.DeviceRemote})
	}
	tt.Frame()
	txt := mw.MinimalAdjustmentText()
	if !strings.Contains(txt, "Subtitle Delay") || !strings.Contains(txt, "-150ms") {
		t.Fatalf("unexpected minimal bar text: %q", txt)
	}
	if _, ok := tt.Find("Minimal Adjustment Bar"); !ok {
		t.Fatal("expected Minimal Adjustment Bar rendered")
	}
	if v, ok := backend.prop("sub-delay"); !ok || v.(float64) != -0.15 {
		t.Fatalf("expected sub-delay -0.15 on mpv, got %v (ok=%t)", v, ok)
	}

	// Step Video Zoom, Brightness, Contrast, Audio Delay, 10-Band EQ, and Crop cleanly.
	for _, kind := range []TVAdjustmentKind{
		TVAdjustAudioDelay, TVAdjustVideoZoom, TVAdjustBrightness, TVAdjustContrast, TVAdjustAudioEQ, TVAdjustCrop,
	} {
		mw.OpenMinimalAdjustmentBar(kind)
		if !mw.StepMinimalAdjustment(+1) {
			t.Fatalf("StepMinimalAdjustment failed for kind %d", kind)
		}
		if mw.MinimalAdjustmentText() == "" {
			t.Fatalf("expected formatted text for kind %d", kind)
		}
	}

	// Re-open from menu and verify ActionBack returns cleanly to menu.
	mw.CloseMinimalAdjustmentBar(false)
	mw.setExclusivePopover(mw.settingsPopoverOpen, true)
	mw.OpenMinimalAdjustmentBar(TVAdjustSubtitleDelay)
	mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionBack, Pressed: true, Device: gamepad.DeviceRemote})
	tt.Frame()
	if _, active := mw.ActiveMinimalAdjustment(); active {
		t.Fatal("expected minimal bar closed on ActionBack")
	}
	if !mw.settingsPopoverOpen.Peek() {
		t.Fatal("expected Back from minimal bar to return cleanly to Quick Settings menu")
	}
}

func TestBigScreenLongPressConfirmTemp2xSpeed(t *testing.T) {
	enableBigScreenForTest(t)
	mw, _, backend := newEmbeddedTestPlayer(t)
	tt := ui.NewTester(mw.View, 1280, 720)
	defer tt.Close()

	// Hide OSC during playback.
	mw.FadeOutControls()
	tt.Frame()

	// Hold Confirm/OK (LongPress: true, Pressed: true) -> engages temporary 2x speed.
	if !mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionConfirm, Pressed: true, LongPress: true, Device: gamepad.DeviceRemote}) {
		t.Fatal("expected long-press Confirm handled")
	}
	tt.Frame()
	if !mw.IsTempSpeed2xActive() {
		t.Fatal("expected temporary 2x speed active")
	}
	if !tt.HasText("2x >>") {
		t.Fatalf("expected top 2x >> capsule rendered, texts=%v", tt.Texts())
	}
	if sp, ok := backend.prop("speed"); !ok || sp.(float64) != 2.0 {
		t.Fatalf("expected speed=2.0 on mpv, got %v (ok=%t)", sp, ok)
	}

	// Release restores prior playback speed (1.0x) automatically.
	if !mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionConfirm, Pressed: false, LongPress: true, Device: gamepad.DeviceRemote}) {
		t.Fatal("expected long-press Confirm release handled")
	}
	tt.Frame()
	if mw.IsTempSpeed2xActive() {
		t.Fatal("expected temporary 2x speed deactivated after release")
	}
	if sp, ok := backend.prop("speed"); !ok || sp.(float64) != 1.0 {
		t.Fatalf("expected speed restored to 1.0 on mpv, got %v (ok=%t)", sp, ok)
	}
}

func TestBigScreenSkipSegmentAndNextEpisodeCountdown(t *testing.T) {
	enableBigScreenForTest(t)
	mw, core, backend := newEmbeddedTestPlayer(t)
	tt := ui.NewTester(mw.View, 1280, 720)
	defer tt.Close()

	// 1. Skip Segment: when visible, short Confirm/OK triggers instant skip.
	core.Info.Update(func(s *player.Snapshot) {
		s.ActiveSegment = &model.MediaSegment{Kind: model.SegmentIntro, Start: 10, End: 95}
	})
	tt.Frame()
	if _, ok := tt.Find("Skip Segment Pill"); !ok {
		t.Fatal("expected Skip Segment Pill visible")
	}
	mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionConfirm, Pressed: true, Device: gamepad.DeviceRemote})
	if len(backend.waitSeekCount(t, 1)) == 0 {
		t.Fatal("expected Confirm/OK to trigger instant SkipActiveSegment seek")
	}

	// Clear segment and enter final 30s with next playlist item.
	core.Info.Update(func(s *player.Snapshot) {
		s.ActiveSegment = nil
		s.Duration = 1200
		s.Position = 1172 // 28s remaining
		s.CurrentPlaylistIndex = 0
		s.Playlist = []model.PlaylistItem{
			{Title: "Episode 1", Filename: "ep1.mkv", IsCurrent: true, IsPlaying: true},
			{Title: "Episode 2", Filename: "ep2.mkv"},
		}
	})
	tt.Frame()
	if !mw.IsNextEpisodeCountdownVisible() {
		t.Fatal("expected Next Episode countdown pill visible in final 30s")
	}
	gotTxt := mw.NextEpisodeCountdownText()
	if !strings.Contains(gotTxt, "Next Episode in 28s") || !strings.Contains(gotTxt, "OK to Play Now") {
		t.Fatalf("unexpected Next Episode countdown text: %q", gotTxt)
	}
	if _, ok := tt.Find("Next Episode Countdown Pill"); !ok {
		t.Fatalf("expected Next Episode Countdown Pill in UI, texts=%v", tt.Texts())
	}

	// Pressing Back dismisses Next Episode countdown without triggering BackGuard exit.
	mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionBack, Pressed: true, Device: gamepad.DeviceRemote})
	tt.Frame()
	if mw.IsNextEpisodeCountdownVisible() {
		t.Fatal("expected Back to dismiss Next Episode countdown")
	}
	if mw.BackGuardToast() != "" {
		t.Fatalf("expected dismissing Next Episode not to trigger BackGuard toast, got %q", mw.BackGuardToast())
	}

	// New episode restores Next Episode eligibility; Confirm plays next episode.
	core.Info.Update(func(s *player.Snapshot) {
		s.CurrentURL = "file:///ep02.mkv"
		s.PlaybackGeneration++
	})
	tt.Frame()
	if !mw.IsNextEpisodeCountdownVisible() {
		t.Fatal("expected Next Episode countdown visible on new episode")
	}
	mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionConfirm, Pressed: true, Device: gamepad.DeviceRemote})
	if !backend.hasCommand("playlist-next") {
		t.Fatal("expected Confirm on Next Episode countdown to invoke playlist-next")
	}
}

func TestBigScreenBackGuardDoublePressExits(t *testing.T) {
	enableBigScreenForTest(t)
	mw, _, _ := newEmbeddedTestPlayer(t)
	closedCount := 0
	mw.SetEmbeddedHost(nil, func() { closedCount++ }, nil)
	tt := ui.NewTester(mw.View, 1280, 720)
	defer tt.Close()

	// Back first hides the controls, without arming the exit guard.
	mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionBack, Pressed: true, Device: gamepad.DeviceRemote})
	tt.Frame()
	if closedCount != 0 || mw.BackGuardToast() != "" || !tt.Focused("BeePlayer Main Window") {
		t.Fatal("hiding playback controls triggered exit")
	}
	// First Back during unobstructed playback shows the exit prompt.
	mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionBack, Pressed: true, Device: gamepad.DeviceRemote})
	tt.Frame()
	if closedCount != 0 {
		t.Fatalf("expected first Back not to exit playback, closedCount=%d", closedCount)
	}
	if mw.BackGuardToast() != i18n.T("tv.backAgain") {
		t.Fatalf("expected BackGuard toast %q, got %q", i18n.T("tv.backAgain"), mw.BackGuardToast())
	}
	if !tt.HasText(i18n.T("tv.backAgain")) {
		t.Fatalf("expected BackGuard toast visible in UI, texts=%v", tt.Texts())
	}

	// Second Back within 1.5s exits playback cleanly.
	mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionBack, Pressed: true, Device: gamepad.DeviceRemote})
	if closedCount != 1 {
		t.Fatalf("expected second Back within 1.5s to close playback, closedCount=%d", closedCount)
	}
}

func TestBigScreenHDRDimmingOLEDDimmerAndFullGamepadDispatch(t *testing.T) {
	enableBigScreenForTest(t)
	mw, core, backend := newEmbeddedTestPlayer(t)
	tt := ui.NewTester(mw.View, 1280, 720)
	defer tt.Close()

	// 1. HDR UI/OSD peak dimming synced with sub-hdr-peak.
	sdrDim := ComputeHDRDimFactor(player.Snapshot{HDRFormat: "SDR"}, true, 203)
	if sdrDim != 1.0 {
		t.Fatalf("expected SDR dim factor 1.0, got %.2f", sdrDim)
	}
	hdrLow := ComputeHDRDimFactor(player.Snapshot{HDRFormat: "HDR10"}, true, 100)
	hdrHigh := ComputeHDRDimFactor(player.Snapshot{HDRFormat: "HDR10"}, true, 300)
	if hdrLow >= 1.0 || hdrHigh >= 1.0 || hdrLow >= hdrHigh {
		t.Fatalf("expected HDR dim factor < 1.0 and proportional to sub-hdr-peak: low=%.2f high=%.2f", hdrLow, hdrHigh)
	}
	_ = mw.cfg.Set(config.KeySubHdrPeak, 150.0)
	core.Info.Update(func(s *player.Snapshot) { s.HDRFormat = "HDR10" })
	tt.Frame()
	if got := mw.hdrSurfaceDimFactor(); got >= 0.9 {
		t.Fatalf("expected dimmed HDR surface factor, got %.2f", got)
	}

	// 2. OLED burn-in dimmer activates after prolonged pause and wakes immediately on input.
	core.Info.Update(func(s *player.Snapshot) { s.State = model.StatePaused })
	tt.Frame()
	if !mw.EvaluateOLEDDimmer(time.Now().Add(tvDefaultOLEDDimmer + time.Second)) {
		t.Fatal("expected OLED burn-in dimmer active after prolonged pause")
	}
	tt.Frame()
	if _, ok := tt.Find("OLED Burn-in Dimmer"); !ok {
		t.Fatal("expected OLED Burn-in Dimmer overlay rendered")
	}
	// Any gamepad press wakes OLED dimmer.
	mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionPlayPause, Pressed: true, Device: gamepad.DeviceXbox})
	tt.Frame()
	if mw.IsOLEDDimmerActive() {
		t.Fatal("expected gamepad input to wake OLED burn-in dimmer")
	}

	// 3. Adaptive input glyph hints & full gamepad dispatch API.
	mw.SetInputDevice(gamepad.DevicePlayStation)
	tt.Frame()
	if mw.InputDevice() != gamepad.DevicePlayStation {
		t.Fatalf("expected DevicePlayStation, got %v", mw.InputDevice())
	}
	for _, symbol := range []string{"×", "○", "□", "△"} {
		if _, ok := tt.Find("Glyph Button " + symbol); !ok {
			t.Fatalf("missing PlayStation glyph %s in legend, texts=%v", symbol, tt.Texts())
		}
	}

	// ActionPrevTab / ActionNextTab -> playlist prev/next.
	mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionPrevTab, Pressed: true, Device: gamepad.DeviceXbox})
	mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionNextTab, Pressed: true, Device: gamepad.DeviceXbox})
	if !backend.hasCommand("playlist-prev") || !backend.hasCommand("playlist-next") {
		t.Fatal("expected LB/RB to invoke playlist-prev and playlist-next")
	}

	// ActionSubtitle (X) -> opens subtitle picker.
	mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionSubtitle, Pressed: true, Device: gamepad.DeviceXbox})
	if !mw.settingsPopoverOpen.Peek() {
		t.Fatal("expected ActionSubtitle to open subtitle picker popover")
	}
	// ActionAudio (Y) -> opens audio track picker.
	mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionAudio, Pressed: true, Device: gamepad.DeviceXbox})
	if !mw.settingsPopoverOpen.Peek() {
		t.Fatal("expected ActionAudio to open audio track picker popover")
	}
	// ActionMenu (Start) -> closes open popover / toggles OSC.
	mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionMenu, Pressed: true, Device: gamepad.DeviceXbox})
	if mw.settingsPopoverOpen.Peek() {
		t.Fatal("expected ActionMenu to close active popover")
	}
	mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionMenu, Pressed: true, Device: gamepad.DeviceXbox})
	if mw.controlsVisible.Peek() {
		t.Fatal("expected ActionMenu to hide OSC when visible")
	}
	mw.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionMenu, Pressed: true, Device: gamepad.DeviceXbox})
	if !mw.controlsVisible.Peek() {
		t.Fatal("expected ActionMenu to reveal OSC when hidden")
	}
}

func TestTVPlaybackLayers(t *testing.T) {
	t.Run("user returns from subtitles through the controls to clean playback", func(t *testing.T) {
		// Given a playing video with the subtitle picker open.
		enableBigScreenForTest(t)
		mw, _, _, _ := newRealSidebarTestMainWindow(t)
		tt := ui.NewTester(mw.View, 1280, 720)
		defer tt.Close()
		press := func(action gamepad.Action) {
			mw.HandleGamepadAction(gamepad.Event{Action: action, Device: gamepad.DeviceXbox, Pressed: true})
			tt.Frame()
		}
		press(gamepad.ActionDown)
		press(gamepad.ActionSubtitle)
		if !tt.Focused(i18n.T("common.off")) {
			t.Fatal("subtitle shortcut did not open the picker")
		}
		// When returning first from the picker and then from the controls.
		press(gamepad.ActionBack)
		if _, ok := tt.Find("Quick Settings Popover"); ok || !tt.Focused(i18n.T("osc.playOrPause")) || tt.Focused("BeePlayer Main Window") {
			t.Fatal("first Back should leave controls open")
		}
		press(gamepad.ActionBack)
		// Then playback has no overlay, and Down can bring controls back.
		if !tt.Focused("BeePlayer Main Window") || mw.BackGuardToast() != "" {
			t.Fatal("second Back should hide controls before the exit guard")
		}
		press(gamepad.ActionDown)
		if !tt.Focused(i18n.T("osc.playOrPause")) || tt.Focused("BeePlayer Main Window") {
			t.Fatal("Down did not bring back the controls")
		}
	})
}
