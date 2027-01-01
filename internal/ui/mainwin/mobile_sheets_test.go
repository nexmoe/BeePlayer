package mainwin

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
)

func setupMobileSheetTestPlayer(t *testing.T) (*MainWindow, *player.Core, *recordingMPVBackend) {
	t.Helper()
	mw, core, backend := newEmbeddedTestPlayer(t)
	_ = mw.cfg.Set(config.KeyEnableControlBarAutoHide, false)
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.Title = "Dune.Part.Two.2024.2160p.DV.mkv"
		s.CurrentURL = "file:///dune2.mkv"
		s.Position = 320
		s.Duration = 9960
		s.Speed = 1.0
		s.HWDec = "auto"
		s.FileLoop = false
		s.Playlist = []model.PlaylistItem{
			{Filename: "/dune1.mkv", Title: "Dune Part One"},
			{Filename: "/dune2.mkv", Title: "Dune Part Two", IsCurrent: true, IsPlaying: true},
		}
		s.CurrentPlaylistIndex = 1
		s.AudioTracks = []model.Track{
			{ID: 1, Type: model.TrackAudio, Title: "English Atmos", Lang: "en", Codec: "eac3", Selected: true},
			{ID: 2, Type: model.TrackAudio, Title: "Japanese DTS", Lang: "ja", Codec: "dts"},
		}
		s.AID = 1
		s.SubTracks = []model.Track{
			{ID: 1, Type: model.TrackSub, Title: "English", Lang: "en", Codec: "ass", Selected: true},
			{ID: 2, Type: model.TrackSub, Title: "Chinese Simplified", Lang: "zh", Codec: "srt"},
		}
		s.SID = 1
		s.SubVisible = true
		s.Chapters = []model.Chapter{
			{Index: 0, Title: "Opening", Time: 0},
			{Index: 1, Title: "Arrakis", Time: 300},
			{Index: 2, Title: "Finale", Time: 8400},
		}
		s.CurrentChapterIndex = 1
	})
	return mw, core, backend
}

func TestMobileSheetsPortraitAndLandscapeLayoutAndDismiss(t *testing.T) {
	cases := []struct {
		name      string
		w, h      float32
		insets    ui.Insets
		landscape bool
	}{
		{
			name:      "iphone17_portrait_402x874",
			w:         402,
			h:         874,
			insets:    ui.Insets{Top: 59, Bottom: 34},
			landscape: false,
		},
		{
			name:      "iphone17_landscape_874x402",
			w:         874,
			h:         402,
			insets:    ui.Insets{Left: 59, Right: 59, Bottom: 21},
			landscape: true,
		},
		{
			name:      "iphone_duo_unfolded_951x669",
			w:         951,
			h:         669,
			insets:    ui.Insets{Top: 24, Bottom: 21},
			landscape: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mw, _, backend := setupMobileSheetTestPlayer(t)
			loadExtSubCalled := 0
			searchOnlineCalled := 0
			prefsCalled := 0
			mw.actions.LoadExternalSubDialog = func(*player.Core) { loadExtSubCalled++ }
			mw.actions.ShowOnlineSubChooser = func(*player.Core) { searchOnlineCalled++ }
			mw.actions.OpenSettingsWindow = func(string) { prefsCalled++ }

			tt := ui.NewTester(mw.EmbeddedView(), tc.w, tc.h)
			defer tt.Close()
			tt.SetInsets(tc.insets.Top, tc.insets.Right, tc.insets.Bottom, tc.insets.Left)
			tt.Frame()
			tt.Frame()

			// 1. Open Quick Settings Drawer via bottom OSC Settings button.
			// Mobile now hosts the exact shared Quick Settings Popover component
			// inside a right-side floating Liquid Glass drawer in both portrait & landscape.
			if err := tt.Click("Quick Settings"); err != nil {
				t.Fatalf("click Quick Settings: %v", err)
			}
			tt.Advance(450 * time.Millisecond)
			tt.Frame()

			sheetRect, okSheet := tt.Find("Mobile Sheet Surface")
			if !okSheet {
				t.Fatal("expected Mobile Sheet Surface rendered")
			}
			if _, okQS := tt.Find("Quick Settings Popover"); !okQS {
				t.Fatal("expected shared Quick Settings Popover component hosted inside mobile right drawer")
			}
			assertRectWithinViewport(t, tc.name, "Mobile Sheet Surface", sheetRect, tc.w, tc.h)

			if tc.landscape {
				wantMaxW := min(float32(360), tc.w*0.46) + 1.0
				if sheetRect.W > wantMaxW {
					t.Fatalf("landscape drawer width %.1f exceeds %.1f", sheetRect.W, wantMaxW)
				}
				if sheetRect.X < tc.w*0.45 {
					t.Fatalf("landscape drawer X=%.1f does not leave left half of video visible (stageW=%.0f)", sheetRect.X, tc.w)
				}
			} else {
				wantMaxW := min(mobileSheetPortraitMaxW, tc.w-24) + 1.0
				if sheetRect.W > wantMaxW {
					t.Fatalf("portrait right drawer width %.1f exceeds %.1f", sheetRect.W, wantMaxW)
				}
				if rightGap := tc.w - (sheetRect.X + sheetRect.W); rightGap < 11.0 || rightGap > 36.0 {
					t.Fatalf("portrait right drawer right gap = %.1f, want right-anchored floating margin", rightGap)
				}
			}

			// Verify touch-friendly >= 44 DIP rows & Video Fill panscan toggle inside shared Quick Settings.
			fillRow, okFill := tt.Find("Video Fill")
			if !okFill || fillRow.H < 44 {
				t.Fatalf("Video Fill row = %+v (ok=%v), want height >= 44", fillRow, okFill)
			}
			if err := tt.Click("Video Fill"); err != nil {
				t.Fatalf("click Video Fill: %v", err)
			}
			tt.Frame()
			if !mw.IsVideoFillEnabled() {
				t.Fatal("expected Video Fill enabled after tap")
			}
			if v, ok := backend.prop("panscan"); !ok || v != 1.0 {
				t.Fatalf("expected mpv panscan=1.0 after Video Fill tap, got %v (ok=%v)", v, ok)
			}

			// Drill into Primary Subtitle subpage inside shared Quick Settings, verify Back & track selection.
			if err := tt.Click("Primary Subtitle"); err != nil {
				t.Fatalf("click Primary Subtitle: %v", err)
			}
			tt.Advance(250 * time.Millisecond)
			tt.Frame()
			if mw.settingsPopoverPage.Peek() != components.QuickSettingsPagePrimarySub {
				t.Fatalf("expected QuickSettingsPagePrimarySub, got %v", mw.settingsPopoverPage.Peek())
			}
			subRow, okSub := tt.Find("Chinese Simplified")
			if !okSub || subRow.H < 44 {
				t.Fatalf("Chinese Simplified row = %+v (ok=%v), want height >= 44", subRow, okSub)
			}
			if err := tt.Click("Chinese Simplified"); err != nil {
				t.Fatalf("click Chinese Simplified: %v", err)
			}
			tt.Frame()
			if sid, ok := backend.prop("sid"); !ok || sid != "2" {
				t.Fatalf("expected sid=2 after selecting Chinese Simplified, got %v (ok=%v)", sid, ok)
			}
			if err := tt.Click(i18n.T("common.back")); err != nil {
				t.Fatalf("click Back in subtitle submenu: %v", err)
			}
			tt.Advance(250 * time.Millisecond)
			tt.Frame()
			if mw.settingsPopoverPage.Peek() != components.QuickSettingsPageRoot {
				t.Fatalf("expected QuickSettingsPageRoot after Back, got %v", mw.settingsPopoverPage.Peek())
			}

			// Tap dimming backdrop to dismiss Quick Settings drawer cleanly.
			backdropRect, okBD := tt.Find("Mobile Sheet Backdrop")
			if !okBD {
				t.Fatal("expected Mobile Sheet Backdrop")
			}
			dismissPt := ui.Point{X: backdropRect.X + 10, Y: backdropRect.Y + 10}
			tt.ClickAt(dismissPt)
			tt.Advance(500 * time.Millisecond)
			tt.Frame()
			if mw.settingsPopoverOpen.Peek() {
				t.Fatal("expected tapping Mobile Sheet Backdrop to dismiss Quick Settings drawer")
			}
			if _, stillOpen := tt.Find("Mobile Sheet Surface"); stillOpen {
				t.Fatal("expected Mobile Sheet Surface unmounted after exit spring completes")
			}

			// 2. Open Speed Drawer via bottom OSC Playback Speed button -> hosts shared Speed Menu.
			if err := tt.Click("Playback Speed"); err != nil {
				t.Fatalf("click Playback Speed: %v", err)
			}
			tt.Advance(450 * time.Millisecond)
			tt.Frame()
			if _, okSp := tt.Find("Speed Menu"); !okSp {
				t.Fatal("expected shared Speed Menu component hosted inside mobile right drawer")
			}
			presetInfo, okPreset := tt.AccessByRole(ui.RoleButton, "1.5x")
			if !okPreset || presetInfo.Bounds.H < 40 {
				t.Fatalf("1.5x preset button = %+v (ok=%v), want height >= 40", presetInfo.Bounds, okPreset)
			}
			tt.ClickAt(ui.Point{
				X: presetInfo.Bounds.X + presetInfo.Bounds.W/2,
				Y: presetInfo.Bounds.Y + presetInfo.Bounds.H/2,
			})
			tt.Frame()
			if v, ok := backend.prop("speed"); !ok || math.Abs(v.(float64)-1.5) > 0.01 {
				t.Fatalf("mpv speed after 1.5x tap = %v (ok=%v), want 1.50", v, ok)
			}
			if err := tt.Click(i18n.T("osc.speed.resetLabel")); err != nil {
				t.Fatalf("click speed reset readout: %v", err)
			}
			tt.Frame()
			if v, ok := backend.prop("speed"); !ok || math.Abs(v.(float64)-1.0) > 0.01 {
				t.Fatalf("mpv speed after reset = %v (ok=%v), want 1.00", v, ok)
			}

			// Dismiss Speed Drawer via backdrop tap.
			tt.ClickAt(ui.Point{X: 10, Y: 10})
			tt.Advance(500 * time.Millisecond)
			tt.Frame()
			if mw.speedPopoverOpen.Peek() {
				t.Fatal("expected Speed Drawer closed after tapping backdrop")
			}

			// 3. Open Chapters Drawer -> hosts shared Chapters Popover with >= 44 DIP touch rows.
			mw.toggleChaptersPopover()
			tt.Advance(450 * time.Millisecond)
			tt.Frame()
			if _, okChap := tt.Find("Chapters Popover"); !okChap {
				t.Fatal("expected shared Chapters Popover component hosted inside mobile right drawer")
			}
			chRow, okChRow := tt.Find("Finale")
			if !okChRow || chRow.H < 44 {
				t.Fatalf("chapter row Finale = %+v (ok=%v), want height >= 44", chRow, okChRow)
			}
			if err := tt.Click("Finale"); err != nil {
				t.Fatalf("click Finale chapter: %v", err)
			}
			tt.Advance(500 * time.Millisecond)
			tt.Frame()
			if mw.chaptersPopoverOpen.Peek() {
				t.Fatal("expected Chapters Drawer to auto-close after tapping a chapter")
			}

			_ = loadExtSubCalled
			_ = searchOnlineCalled
			_ = prefsCalled

			if u := tt.Untracked(); len(u) > 0 {
				t.Errorf("%s: untracked reads: %v", tc.name, u)
			}
			if ow := tt.OwnedWrites(); len(ow) > 0 {
				t.Errorf("%s: owned writes: %v", tc.name, ow)
			}
		})
	}
}

func TestMobileCenterTransportVisibilityAndActions(t *testing.T) {
	mw, core, backend := setupMobileSheetTestPlayer(t)
	tt := ui.NewTester(mw.EmbeddedView(), 402, 874)
	defer tt.Close()
	tt.SetInsets(59, 0, 34, 0)
	tt.Frame()
	tt.Frame()

	// 1. Visible on mobile when controls are visible, unlocked, and no sheet/HUD is open.
	playRect, okPlay := tt.Find("Center Play Pause")
	backRect, okBack := tt.Find("Seek Back 10s")
	fwdRect, okFwd := tt.Find("Seek Forward 10s")
	if !okPlay || !okBack || !okFwd {
		t.Fatalf("expected center transport controls rendered: play=%v back=%v fwd=%v", okPlay, okBack, okFwd)
	}
	if math.Abs(float64(playRect.W-64)) > 1 || math.Abs(float64(playRect.H-64)) > 1 {
		t.Fatalf("Center Play Pause = %+v, want 64x64", playRect)
	}
	if math.Abs(float64(backRect.W-48)) > 1 || math.Abs(float64(backRect.H-48)) > 1 ||
		math.Abs(float64(fwdRect.W-48)) > 1 || math.Abs(float64(fwdRect.H-48)) > 1 {
		t.Fatalf("skip buttons want 48x48, got back=%+v fwd=%+v", backRect, fwdRect)
	}

	// 2. Tap Center Play Pause toggles playback state; ±10s emits seek commands.
	if err := tt.Click("Center Play Pause"); err != nil {
		t.Fatalf("click Center Play Pause: %v", err)
	}
	tt.Frame()
	if core.Info.Snapshot().State != model.StatePaused {
		t.Fatalf("expected StatePaused after tapping Center Play Pause, got %v", core.Info.Snapshot().State)
	}
	if err := tt.Click("Seek Back 10s"); err != nil {
		t.Fatalf("click Seek Back 10s: %v", err)
	}
	if err := tt.Click("Seek Forward 10s"); err != nil {
		t.Fatalf("click Seek Forward 10s: %v", err)
	}
	seeks := backend.waitSeekCount(t, 2)
	if len(seeks) != 2 || !strings.HasPrefix(seeks[0][1], "-10") || !strings.HasPrefix(seeks[1][1], "10") {
		t.Fatalf("expected -10 and +10 seeks from center transport, got %v", seeks)
	}

	// 3. Opening a mobile sheet hides center transport; closing restores it.
	mw.settingsPopoverOpen.Set(true)
	tt.Frame()
	if _, ok := tt.Find("Center Play Pause"); ok {
		t.Fatal("expected Center Play Pause hidden while Quick Settings sheet is open")
	}
	mw.closeMobileSheets()
	tt.Frame()
	if _, ok := tt.Find("Center Play Pause"); !ok {
		t.Fatal("expected Center Play Pause restored after closing sheet")
	}

	// 4. Locking screen hides center transport; unlocking restores it.
	mw.SetTouchLocked(true)
	tt.Frame()
	if _, ok := tt.Find("Center Play Pause"); ok {
		t.Fatal("expected Center Play Pause hidden while Screen Lock is active")
	}
	mw.SetTouchLocked(false)
	tt.Frame()
	if _, ok := tt.Find("Center Play Pause"); !ok {
		t.Fatal("expected Center Play Pause restored after unlocking")
	}

	// 5. Desktop window NEVER renders mobile center transport controls.
	deskMW, _, deskCfg, _ := newTestMainWindow(t)
	_ = deskCfg.Set(config.KeyDisableAnimations, true)
	_ = deskCfg.Set(config.KeyEnableControlBarAutoHide, false)
	deskTT := ui.NewTester(deskMW.View, 1080, 680)
	defer deskTT.Close()
	deskTT.Frame()
	if _, ok := deskTT.Find("Center Play Pause"); ok {
		t.Fatal("did not expect mobile Center Play Pause on desktop")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestMobileOSCControlsAndTouchSliderAt402DIP(t *testing.T) {
	mw, core, _ := setupMobileSheetTestPlayer(t)
	core.Info.Update(func(s *player.Snapshot) {
		s.IsNetworkResource = true
		s.CurrentURL = "https://example.com/movie.m3u8"
		s.CacheSpeed = 2 * 1024 * 1024
	})
	tt := ui.NewTester(mw.EmbeddedView(), 402, 874)
	defer tt.Close()
	tt.SetInsets(59, 0, 34, 0)
	tt.Frame()
	tt.Frame()

	// 1. Desktop hover Volume button is hidden on mobile.
	if _, hasVol := tt.Find("Toggle Mute"); hasVol {
		t.Fatal("expected desktop hover Toggle Mute button hidden on mobile OSC")
	}

	// 2. Layout guarantees Speed down to 360 DIP with >= 44 DIP touch targets.
	for _, w := range []float32{360, 402, 466, 874} {
		lay := ComputeCinemaOSCLayoutForPlatform(w, false, true)
		if !lay.ShowSpeed {
			t.Fatalf("mobile width %.0f: expected ShowSpeed=true, got %+v", w, lay)
		}
		if lay.IconBtnSize+2*lay.HitSlop < 44 || lay.PlayBtnSize+2*lay.HitSlop < 44 {
			t.Fatalf("mobile width %.0f: touch targets < 44 DIP: %+v", w, lay)
		}
	}

	// 3. Network rate, Speed, Playlist, and Quick Settings fit inside the 402 DIP portrait bar.
	for _, label := range []string{i18n.T("osc.network.label"), "Playback Speed", "Playlist", "Quick Settings"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("expected %q button on 402 DIP mobile OSC bar", label)
		}
		assertRectWithinViewport(t, "mobile_402", label, r, 402, 874)
	}
	if _, hasSidebarToggle := tt.Find("Toggle Sidebar"); hasSidebarToggle {
		t.Fatal("expected desktop Toggle Sidebar button hidden on mobile OSC")
	}
	if _, found := tt.Find("Subtitles"); found {
		t.Fatal("expected subtitle controls inside Quick Settings")
	}

	// 4. PlaySlider uses comfortable 32 DIP mobile touch hit height.
	sliderRect, okSlider := tt.Find("Playback Position")
	if !okSlider {
		t.Fatal("expected Playback Position slider on mobile OSC")
	}
	if math.Abs(float64(sliderRect.H-32)) > 0.5 {
		t.Fatalf("mobile PlaySlider height = %.1f, want 32 DIP", sliderRect.H)
	}
	rate, _ := tt.Find(i18n.T("osc.network.label"))
	speed, _ := tt.Find(i18n.T("osc.playbackSpeed"))
	play, playOK := tt.Find(i18n.T("osc.playOrPause"))
	if !playOK || play.W < 36 || play.X+play.W > rate.X || rate.X+rate.W > speed.X || rate.Y < sliderRect.Y+sliderRect.H || !tt.HasText("2.00 MiB/s") {
		t.Fatalf("mobile network rate must fit between play and speed below the timeline: play=%+v rate=%+v speed=%+v timeline=%+v",
			play, rate, speed, sliderRect)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestMobileSidebarForcesOverlayModeWithoutDockedHeaderAndBackdropDismiss(t *testing.T) {
	postures := []struct {
		name      string
		w, h      float32
		insets    ui.Insets
		wantSideW float32
	}{
		{
			name:      "portrait_402x874",
			w:         402,
			h:         874,
			insets:    ui.Insets{Top: 59, Bottom: 34},
			wantSideW: min(float32(360), 402*0.84),
		},
		{
			name:      "landscape_874x402",
			w:         874,
			h:         402,
			insets:    ui.Insets{Left: 59, Right: 59, Bottom: 21},
			wantSideW: min(float32(360), 874*0.46),
		},
		{
			name:      "unfolded_951x669",
			w:         951,
			h:         669,
			insets:    ui.Insets{Top: 24, Bottom: 21},
			wantSideW: min(float32(360), 951*0.46),
		},
	}

	for _, tc := range postures {
		t.Run(tc.name, func(t *testing.T) {
			mw, _, cfg, ctrl := newRealSidebarTestMainWindow(t)
			_ = cfg.Set(config.KeyDisableAnimations, true)
			_ = cfg.Set(config.KeyEnableControlBarAutoHide, false)
			mw.SetEmbeddedHost(nil, nil, nil)

			tt := ui.NewTester(mw.EmbeddedView(), tc.w, tc.h)
			defer tt.Close()
			tt.SetInsets(tc.insets.Top, tc.insets.Right, tc.insets.Bottom, tc.insets.Left)
			tt.Frame()

			ctrl.Show(appuib.SidebarPlaylist)
			tt.Frame()
			tt.Advance(250 * time.Millisecond)

			// 1. Video Stage is NEVER squished and desktop docked header is NEVER activated (Y == 0, W == winW).
			stageRect, okStage := tt.Find("Video Stage")
			if !okStage {
				t.Fatal("Video Stage not found")
			}
			if math.Abs(float64(stageRect.W-tc.w)) > 1.0 || math.Abs(float64(stageRect.H-tc.h)) > 1.0 || math.Abs(float64(stageRect.Y)) > 0.5 {
				t.Fatalf("mobile sidebar must run in overlay without docked header: stage=%+v want [0,0,%.0f,%.0f]", stageRect, tc.w, tc.h)
			}

			// 2. Sidebar surface clamps smoothly to mobile portrait/landscape width formula.
			surfRect, okSurf := tt.Find("Trailing Sidebar Surface")
			if !okSurf {
				t.Fatal("Trailing Sidebar Surface not found")
			}
			assertRectWithinViewport(t, tc.name, "Trailing Sidebar Surface", surfRect, tc.w, tc.h)
			if math.Abs(float64(surfRect.W-tc.wantSideW)) > 1.5 {
				t.Fatalf("mobile overlay sidebar width = %.1f, want %.1f (formula=%v)",
					surfRect.W, tc.wantSideW, sidebar.ComputeMobileOverlaySidebarWidth(tc.w, tc.h))
			}

			// 3. Dimming backdrop renders behind open sidebar and tapping it closes the sidebar immediately.
			bdRect, okBD := tt.Find("Sidebar Overlay Backdrop")
			if !okBD {
				t.Fatal("expected Sidebar Overlay Backdrop behind mobile sidebar")
			}
			tt.ClickAt(ui.Point{X: bdRect.X + 16, Y: bdRect.Y + tc.h/2})
			tt.Frame()
			if ctrl.IsAnyShowing() {
				t.Fatal("expected tapping Sidebar Overlay Backdrop to close mobile sidebar immediately")
			}

			if u := tt.Untracked(); len(u) > 0 {
				t.Errorf("%s: untracked reads: %v", tc.name, u)
			}
			if ow := tt.OwnedWrites(); len(ow) > 0 {
				t.Errorf("%s: owned writes: %v", tc.name, ow)
			}
		})
	}
}

func TestTouchGestureDismissesSheetFirstAndLowerHorizontalThresholdAndCenterDoubleTap(t *testing.T) {
	mw, core, backend := setupMobileSheetTestPlayer(t)
	tt := ui.NewTester(mw.EmbeddedView(), 402, 874)
	defer tt.Close()
	tt.Frame()

	// 1. Tapping/dragging the stage while a mobile sheet is open closes the sheet FIRST
	// without pausing playback or activating seek scrub HUD.
	mw.settingsPopoverOpen.Set(true)
	tt.Frame()
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Clicks: 2, Window: ui.Point{X: 200, Y: 220}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 280, Y: 220}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Clicks: 2, Window: ui.Point{X: 280, Y: 220}})
	tt.Frame()
	if mw.settingsPopoverOpen.Peek() {
		t.Fatal("expected stage tap to close open mobile sheet first")
	}
	if mw.TouchHUD().Active {
		t.Fatal("expected no scrub HUD when dismissing open mobile sheet")
	}
	if core.Info.Snapshot().State != model.StatePlaying {
		t.Fatalf("expected playback untouched when dismissing sheet, got %v", core.Info.Snapshot().State)
	}
	if len(backend.seekCommands()) != 0 {
		t.Fatalf("expected zero seek commands when dismissing sheet, got %v", backend.seekCommands())
	}

	// 2. Lower 10 DIP horizontal drag threshold engages seek smoothly (even starting at X=22 outside 20 DIP edge zone).
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Window: ui.Point{X: 22, Y: 300}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, Window: ui.Point{X: 33, Y: 300}}) // +11 DIP >= 10 DIP
	if !mw.TouchHUD().Active || mw.TouchHUD().Kind != touchGestureSeek {
		t.Fatalf("expected 11 DIP drag from X=22 to engage seek HUD, got %+v", mw.TouchHUD())
	}
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerCancel, Button: 0, Window: ui.Point{X: 33, Y: 300}})

	// 3. Double-tap center toggles Play/Pause cleanly.
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Clicks: 2, Window: ui.Point{X: 201, Y: 400}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Clicks: 2, Window: ui.Point{X: 201, Y: 400}})
	if core.Info.Snapshot().State != model.StatePaused {
		t.Fatalf("expected center double-tap to pause playback, got %v", core.Info.Snapshot().State)
	}
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Clicks: 2, Window: ui.Point{X: 201, Y: 400}})
	mw.handleStagePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Clicks: 2, Window: ui.Point{X: 201, Y: 400}})
	if core.Info.Snapshot().State != model.StatePlaying {
		t.Fatalf("expected second center double-tap to resume playback, got %v", core.Info.Snapshot().State)
	}
}

func TestMobileTopBarIOSChromeFillFitQuickSettingsMinimizeAndSystemBars(t *testing.T) {
	mw, core, backend := setupMobileSheetTestPlayer(t)
	mw.goos = "ios"
	mw.actions.TogglePIP = func(*player.Core) {} // Even if an action is wired, iOS must report supportsMobilePIP == false.
	minimized := 0
	mw.SetEmbeddedHost(nil, nil, func() { minimized++ })

	if mw.supportsMobilePIP() {
		t.Fatal("expected supportsMobilePIP() == false on iOS")
	}

	// Verify Android still supports PiP when action/bridge is present.
	androidMW, _, _ := setupMobileSheetTestPlayer(t)
	androidMW.goos = "android"
	androidMW.actions.TogglePIP = func(*player.Core) {}
	if !androidMW.supportsMobilePIP() {
		t.Fatal("expected supportsMobilePIP() == true on Android when TogglePIP is available")
	}

	tt := ui.NewTester(mw.EmbeddedView(), 402, 874)
	defer tt.Close()
	tt.SetInsets(59, 0, 34, 0)
	tt.Frame()
	tt.Frame()

	// 1. iOS mobile top bar renders clean Back button only; Lock Screen is on the right edge,
	// and Full Screen is merged into bottom-right OSC (no Fill / Fit, Rotate Screen, PiP, or Minimize).
	backRect, okBack := tt.Find("Back")
	if !okBack {
		t.Fatal("expected mobile top bar Back button on iOS")
	}
	if backRect.W < 44 || backRect.H < 44 {
		t.Fatalf("mobile Back rect too small: %+v (want >= 44x44)", backRect)
	}
	assertRectWithinViewport(t, "ios_topbar", "Back", backRect, 402, 874)

	lockRect, okLock := tt.Find("Lock Screen")
	if !okLock {
		t.Fatal("expected right-center Lock Screen button on iOS")
	}
	if lockRect.W < 44 || lockRect.H < 44 {
		t.Fatalf("mobile Lock Screen rect too small: %+v (want >= 44x44)", lockRect)
	}
	assertRectWithinViewport(t, "ios_topbar", "Lock Screen", lockRect, 402, 874)

	if _, okFS := tt.Find("Full Screen"); !okFS {
		t.Fatal("expected bottom-right Full Screen button in mobile OSC on iOS")
	}
	for _, absent := range []string{"Fill / Fit", "Rotate Screen", "Picture in Picture", "Minimize Player"} {
		if _, found := tt.Find(absent); found {
			t.Fatalf("did not expect %q button on iOS mobile player", absent)
		}
	}

	// 2. Smart mobile Full Screen button adapts to video orientation:
	// 2a. Portrait video (1080x1920) toggles vertical full-bleed fill (panscan 0.0 <-> 1.0) without rotating.
	core.Info.Update(func(s *player.Snapshot) {
		s.VideoWidth = 1080
		s.VideoHeight = 1920
	})
	tt.Frame()
	if err := tt.Click("Full Screen"); err != nil {
		t.Fatalf("click Full Screen (portrait video): %v", err)
	}
	tt.Frame()
	if !mw.IsVideoFillEnabled() {
		t.Fatal("expected portrait video Full Screen to enable vertical Video Fill")
	}
	if mw.embeddedLandscapeSig.Peek() {
		t.Fatal("expected portrait video Full Screen NOT to rotate into landscape")
	}
	if v, ok := backend.prop("panscan"); !ok || v != 1.0 {
		t.Fatalf("expected mpv panscan=1.0, got %v (ok=%v)", v, ok)
	}
	if err := tt.Click("Full Screen"); err != nil {
		t.Fatalf("click Full Screen second time (portrait video): %v", err)
	}
	tt.Frame()
	if mw.IsVideoFillEnabled() {
		t.Fatal("expected Video Fill disabled after second Full Screen tap on portrait video")
	}
	if v, ok := backend.prop("panscan"); !ok || v != 0.0 {
		t.Fatalf("expected mpv panscan=0.0, got %v (ok=%v)", v, ok)
	}

	// 2b. Landscape video (1920x1080) toggles landscape rotation instead of vertical crop.
	core.Info.Update(func(s *player.Snapshot) {
		s.VideoWidth = 1920
		s.VideoHeight = 1080
	})
	tt.Frame()
	if err := tt.Click("Full Screen"); err != nil {
		t.Fatalf("click Full Screen (landscape video): %v", err)
	}
	tt.Frame()
	if !mw.embeddedLandscapeSig.Peek() {
		t.Fatal("expected landscape video Full Screen to rotate to landscape")
	}
	if mw.IsVideoFillEnabled() {
		t.Fatal("expected landscape video Full Screen NOT to toggle portrait crop fill")
	}
	if err := tt.Click("Full Screen"); err != nil {
		t.Fatalf("click Full Screen exit (landscape video): %v", err)
	}
	tt.Frame()
	if mw.embeddedLandscapeSig.Peek() {
		t.Fatal("expected second Full Screen tap on landscape video to exit landscape")
	}

	// 3. Mobile Quick Settings sheet must NOT expose a "Minimize to Mini Player" row.
	if err := tt.Click("Quick Settings"); err != nil {
		t.Fatalf("click Quick Settings: %v", err)
	}
	tt.Frame()
	if _, hasMinRow := tt.Find("Minimize to Mini Player"); hasMinRow {
		t.Fatal("did not expect deprecated Minimize to Mini Player row in mobile Quick Settings sheet")
	}
	mw.closeMobileSheets()
	tt.Frame()
	if minimized != 0 {
		t.Fatalf("expected minimize callback never invoked, got %d", minimized)
	}

	// 4. Verify true fullscreen system bars policy:
	// Landscape always hides system bars; portrait hides when controls hidden and shows light bars when visible.
	if !shouldHideMobileSystemBars(874, 402, true) || !shouldHideMobileSystemBars(874, 402, false) {
		t.Fatal("expected mobile landscape to ALWAYS hide system bars")
	}
	if shouldHideMobileSystemBars(402, 874, true) {
		t.Fatal("expected mobile portrait to show system bars while controls are visible")
	}
	if !shouldHideMobileSystemBars(402, 874, false) {
		t.Fatal("expected mobile portrait to hide system bars while controls are hidden")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestMobileSheetLayoutSymmetryAndChineseVideoFillLocalization(t *testing.T) {
	// 1. Portrait right-side floating drawer on iPhone Duo (669x951) ignores asymmetric
	// floating tab-bar safe.Right=88 artifact and keeps clean right margin & bounded height.
	port := ComputeMobileSheetLayout(669, 951, ui.Insets{Top: 24, Right: 88, Bottom: 34})
	if port.Landscape {
		t.Fatal("expected portrait layout for 669x951")
	}
	if port.MarginRight != 20 {
		t.Fatalf("portrait right drawer MarginRight = %.1f, want 20 (ignoring safe.Right=88 artifact)", port.MarginRight)
	}
	if port.Width != mobileSheetPortraitMaxW {
		t.Fatalf("portrait right drawer Width = %.1f, want %.1f", port.Width, mobileSheetPortraitMaxW)
	}

	// 2. Landscape floating right drawer uses uniform 20 DIP margins (never adding safe.Right=88)
	// on unfolded Duo, while clearing iPhone 17 Dynamic Island horizontal safeArea (59 DIP).
	land := ComputeMobileSheetLayout(951, 669, ui.Insets{Top: 24, Right: 88, Bottom: 21})
	if !land.Landscape {
		t.Fatal("expected landscape layout for 951x669")
	}
	if land.MarginTop != 20 || land.MarginRight != 20 || land.MarginBottom != 20 {
		t.Fatalf("landscape sheet margins = (T=%.1f R=%.1f B=%.1f), want (20, 20, 20)",
			land.MarginTop, land.MarginRight, land.MarginBottom)
	}
	land17 := ComputeMobileSheetLayout(874, 402, ui.Insets{Top: 0, Right: 59, Bottom: 21, Left: 59})
	if !land17.Landscape || land17.MarginRight != 59 {
		t.Fatalf("iPhone 17 landscape sheet should clear Dynamic Island right inset 59, got %+v", land17)
	}

	// 3. Rendered Portrait Quick Settings right drawer hosts shared Quick Settings Popover
	// with localized Chinese '画面填充' toggle row.
	mw, _, _ := setupMobileSheetTestPlayer(t)
	tt := ui.NewTester(mw.EmbeddedView(), 669, 951)
	defer tt.Close()
	tt.SetLocale(i18n.LangChineseSimplified)
	defer tt.SetLocale("")
	tt.SetInsets(24, 88, 34, 0)
	tt.Frame()
	tt.Frame()

	mw.settingsPopoverOpen.Set(true)
	tt.Advance(450 * time.Millisecond)
	tt.Frame()

	sheetRect, okSheet := tt.Find("Mobile Sheet Surface")
	if !okSheet {
		t.Fatal("expected Mobile Sheet Surface rendered in portrait")
	}
	if rightGap := 669 - (sheetRect.X + sheetRect.W); math.Abs(float64(rightGap-20)) > 1.5 {
		t.Fatalf("portrait right drawer rightGap = %.1f, want 20 (rect=%+v)", rightGap, sheetRect)
	}

	if _, okFill := tt.Find("画面填充"); !okFill {
		t.Fatalf("expected localized Chinese '画面填充' row inside shared Quick Settings, texts=%v", tt.Texts())
	}
	if err := tt.Click("画面填充"); err != nil {
		t.Fatalf("click 画面填充: %v", err)
	}
	tt.Frame()
	if !mw.IsVideoFillEnabled() {
		t.Fatal("expected Video Fill enabled after clicking 画面填充")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}
