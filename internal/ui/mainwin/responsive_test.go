package mainwin

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
)

func assertRectWithinViewport(t *testing.T, tag, label string, r ui.Rect, vpW, vpH float32) {
	t.Helper()
	if r.W <= 0 || r.H <= 0 {
		t.Fatalf("%s: %q has degenerate rect %+v", tag, label, r)
	}
	if r.X < -0.5 || r.X+r.W > vpW+0.5 {
		t.Fatalf("%s: %q overflows horizontal viewport [0, %.0f]: rect=%+v", tag, label, vpW, r)
	}
	if vpH > 0 && (r.Y < -0.5 || r.Y+r.H > vpH+0.5) {
		t.Fatalf("%s: %q overflows vertical viewport [0, %.0f]: rect=%+v", tag, label, vpH, r)
	}
}

func TestMainWindowResponsiveNarrowAndDesktopOSCAndPopovers(t *testing.T) {
	sizes := []struct {
		name     string
		w, h     float32
		wantMode CinemaOSCMode
	}{
		{"min_320", 320, 568, CinemaOSCModeUltraNarrow},
		{"phone_360", 360, 640, CinemaOSCModeNarrow},
		{"phone_390", 390, 844, CinemaOSCModeNarrow},
		{"desktop_1080", 1080, 680, CinemaOSCModeWide},
	}

	for _, tc := range sizes {
		t.Run(tc.name, func(t *testing.T) {
			mw, core, cfg, _ := newTestMainWindow(t)
			_ = cfg.Set(config.KeyDisableAnimations, true)
			_ = cfg.Set(config.KeyEnableControlBarAutoHide, false)
			mw.goos = "darwin"
			mw.SetOnTop(true)

			core.Info.Update(func(snap *player.Snapshot) {
				snap.State = model.StatePlaying
				snap.Title = "Very.Long.Mobile.Responsive.Player.Test.Movie.2026.2160p.HDR10.mkv"
				snap.MediaTitle = snap.Title
				snap.CurrentURL = "https://cdn.example.com/stream/movie.m3u8"
				snap.IsNetworkResource = true
				snap.CacheSpeed = 4_850_000
				snap.CacheUsed = 18 * 1024 * 1024
				snap.DemuxCacheDuration = 22.5
				snap.Duration = 4200
				snap.Position = 1234
				snap.Speed = 1.25
				snap.Volume = 75
				snap.Playlist = []model.PlaylistItem{
					{Filename: "/movies/ep01.mkv", Title: "Episode 1", IsCurrent: true, IsPlaying: true},
					{Filename: "/movies/ep02.mkv", Title: "Episode 2"},
				}
				snap.CurrentPlaylistIndex = 0
				snap.Chapters = []model.Chapter{
					{Index: 0, Title: "Opening Sequence With A Very Long Chapter Name", Time: 0},
					{Index: 1, Title: "Main Story", Time: 300},
					{Index: 2, Title: "Ending Credits", Time: 3900},
				}
				snap.CurrentChapterIndex = 1
				snap.SubTracks = []model.Track{
					{ID: 1, Type: model.TrackSub, Title: "English (Forced & Commentary)", Lang: "en"},
				}
				snap.SID = 1
				snap.SubVisible = true
				snap.AudioTracks = []model.Track{
					{ID: 1, Type: model.TrackAudio, Title: "Japanese 5.1 FLAC", Lang: "ja"},
				}
				snap.AID = 1
			})

			tt := ui.NewTester(mw.View, tc.w, tc.h)
			t.Cleanup(tt.Close)
			tt.SetTitleBar(ui.TitleBar{Height: 38, Left: 78})
			tt.SetInsets(0, 0, 0, 0)
			tt.Frame()
			tt.Frame()

			if got := ComputeCinemaOSCLayout(tc.w).Mode; got != tc.wantMode {
				t.Fatalf("ComputeCinemaOSCLayout(%.0f).Mode = %v, want %v", tc.w, got, tc.wantMode)
			}

			// 1. Titlebar title & trailing controls must never overlap or overflow.
			titleRect, okTitle := tt.Find("Window Title")
			pinRect, okPin := tt.Find("Float on Top")
			shotRect, okShot := tt.Find("Screenshot")
			pipRect, okPIP := tt.Find("Picture in Picture")
			if !okTitle || !okPin || !okShot || !okPIP {
				t.Fatalf("missing titlebar elements: title=%v pin=%v shot=%v pip=%v", okTitle, okPin, okShot, okPIP)
			}
			assertRectWithinViewport(t, tc.name, "Window Title", titleRect, tc.w, tc.h)
			assertRectWithinViewport(t, tc.name, "Float on Top", pinRect, tc.w, tc.h)
			assertRectWithinViewport(t, tc.name, "Screenshot", shotRect, tc.w, tc.h)
			assertRectWithinViewport(t, tc.name, "Picture in Picture", pipRect, tc.w, tc.h)
			if titleRect.X+titleRect.W > pinRect.X+0.5 {
				t.Fatalf("%s: title overlaps pin button: title=%+v pin=%+v", tc.name, titleRect, pinRect)
			}

			// 2. The timeline spans the controls, with network speed in the row below.
			sliderRect, okSlider := tt.Find("Playback Position")
			netRect, okNet := tt.Find("Network Info")
			rowRect, okRow := tt.Find("Bottom Controls Row")
			if !okSlider || !okNet || !okRow {
				t.Fatalf("%s: missing player controls: slider=%v net=%v row=%v", tc.name, okSlider, okNet, okRow)
			}
			assertRectWithinViewport(t, tc.name, "Playback Position", sliderRect, tc.w, tc.h)
			assertRectWithinViewport(t, tc.name, "Network Info", netRect, tc.w, tc.h)
			if sliderRect.X != rowRect.X || sliderRect.W != rowRect.W {
				t.Fatalf("%s: PlaySlider should span the controls: slider=%+v row=%+v", tc.name, sliderRect, rowRect)
			}
			if netRect.Y < rowRect.Y || netRect.Y+netRect.H > rowRect.Y+rowRect.H {
				t.Fatalf("%s: Network Info should be in the controls row: net=%+v row=%+v", tc.name, netRect, rowRect)
			}

			// 3. All popovers clamp cleanly inside viewportWidth - 16 and [0, w].
			maxAllowedPopW := tc.w - 2*cinemaPopoverEdgeMargin + 0.5

			// Quick Settings Popover
			if err := tt.Click("Quick Settings"); err != nil {
				t.Fatalf("%s: click Quick Settings: %v", tc.name, err)
			}
			tt.Frame()
			qsRect, okQS := tt.Find("Quick Settings Popover")
			if !okQS {
				t.Fatalf("%s: Quick Settings Popover not found", tc.name)
			}
			assertRectWithinViewport(t, tc.name, "Quick Settings Popover", qsRect, tc.w, tc.h)
			if qsRect.W > maxAllowedPopW {
				t.Fatalf("%s: Quick Settings Popover width %.1f exceeds %.1f", tc.name, qsRect.W, maxAllowedPopW)
			}
			mw.closeOSCPopovers()
			tt.Frame()

			// Chapters Popover (anchored on chapter pill on desktop, or fallback time display on narrow)
			mw.chaptersPopoverOpen.Set(true)
			tt.Frame()
			chapRect, okChap := tt.Find("Chapters Popover")
			if !okChap {
				t.Fatalf("%s: Chapters Popover not found", tc.name)
			}
			assertRectWithinViewport(t, tc.name, "Chapters Popover", chapRect, tc.w, tc.h)
			if chapRect.W > maxAllowedPopW {
				t.Fatalf("%s: Chapters Popover width %.1f exceeds %.1f", tc.name, chapRect.W, maxAllowedPopW)
			}
			mw.closeOSCPopovers()
			tt.Frame()

			// Network Popover
			if err := tt.Click("Network Info"); err != nil {
				t.Fatalf("%s: click Network Info: %v", tc.name, err)
			}
			tt.Frame()
			netPopRect, okNetPop := tt.Find("Network Info Popover")
			if !okNetPop {
				t.Fatalf("%s: Network Info Popover not found", tc.name)
			}
			assertRectWithinViewport(t, tc.name, "Network Info Popover", netPopRect, tc.w, tc.h)
			if netPopRect.W > maxAllowedPopW {
				t.Fatalf("%s: Network Info Popover width %.1f exceeds %.1f", tc.name, netPopRect.W, maxAllowedPopW)
			}
			mw.closeOSCPopovers()
			tt.Frame()

			// Volume Popover
			mw.volumePopoverOpen.Set(true)
			tt.Frame()
			volRect, okVol := tt.Find("Volume Popover")
			if !okVol {
				t.Fatalf("%s: Volume Popover not found", tc.name)
			}
			assertRectWithinViewport(t, tc.name, "Volume Popover", volRect, tc.w, tc.h)
			if volRect.W > maxAllowedPopW {
				t.Fatalf("%s: Volume Popover width %.1f exceeds %.1f", tc.name, volRect.W, maxAllowedPopW)
			}
			mw.closeOSCPopovers()
			tt.Frame()

			// Speed Popover (via Speed button on wide desktop, and standalone clamped component check on narrow)
			if tc.wantMode == CinemaOSCModeWide {
				if err := tt.Click("Playback Speed"); err != nil {
					t.Fatalf("%s: click Playback Speed: %v", tc.name, err)
				}
				tt.Frame()
				spRect, okSp := tt.Find("Speed Menu")
				if !okSp {
					t.Fatalf("%s: Speed Menu not found", tc.name)
				}
				assertRectWithinViewport(t, tc.name, "Speed Menu", spRect, tc.w, tc.h)
				if math.Abs(float64(spRect.W-cinemaSpeedPopoverDefaultW)) > 1.0 {
					t.Fatalf("%s: desktop Speed Menu width = %.1f, want %.1f", tc.name, spRect.W, cinemaSpeedPopoverDefaultW)
				}
				mw.closeOSCPopovers()
				tt.Frame()
			}

			// 4. ThumbnailPeek clamps inside viewport even when hovering extreme left/right timeline edges.
			for _, anchorX := range []float32{8, tc.w - 8} {
				mw.peekStateSig.Set(components.ThumbnailPeekState{
					Visible:      true,
					TimeSec:      612,
					AnchorX:      anchorX,
					AnchorY:      sliderRect.Y,
					ChapterTitle: "An Extraordinarily Long Chapter Title For Narrow Hover Preview Clamping",
				})
				tt.Frame()
				peekRect, okPeek := tt.Find("Thumbnail Peek Stack")
				if !okPeek {
					t.Fatalf("%s: Thumbnail Peek Stack not found at anchorX=%.0f", tc.name, anchorX)
				}
				assertRectWithinViewport(t, tc.name, "Thumbnail Peek Stack", peekRect, tc.w, tc.h)
			}
			mw.clearThumbnailPeek()
			tt.Frame()

			if u := tt.Untracked(); len(u) > 0 {
				t.Errorf("%s: untracked reads: %v", tc.name, u)
			}
			if ow := tt.OwnedWrites(); len(ow) > 0 {
				t.Errorf("%s: owned writes: %v", tc.name, ow)
			}
		})
	}

	// Verify SpeedPopoverContent itself clamps cleanly at narrow phone widths (320 / 360 / 390 DIP).
	for _, vpW := range []float32{320, 360, 390} {
		t.Run("speed_popover_clamped", func(t *testing.T) {
			tt := ui.NewTester(func() {
				panel := ui.Box()
				components.SpeedPopoverContent(panel, components.SpeedPopoverProps{
					Speed:    func() float64 { return 1.5 },
					MaxWidth: func() float32 { return clampCinemaPopoverWidth(cinemaSpeedPopoverDefaultW, vpW) },
				})
			}, vpW, 420)
			t.Cleanup(tt.Close)
			tt.Frame()

			spRect, ok := tt.Find("Speed Menu")
			if !ok {
				t.Fatalf("vpW=%.0f: Speed Menu not found", vpW)
			}
			if spRect.W > vpW-16+0.5 {
				t.Fatalf("vpW=%.0f: Speed Menu width %.1f exceeds %.1f", vpW, spRect.W, vpW-16)
			}
		})
	}
}

func TestMainWindowResponsiveOverlaysSkipCropHDRAndOSD(t *testing.T) {
	sizes := []struct {
		name string
		w, h float32
	}{
		{"phone_360", 360, 640},
		{"phone_390", 390, 844},
		{"desktop_1080", 1080, 680},
	}

	for _, tc := range sizes {
		t.Run(tc.name, func(t *testing.T) {
			mw, core, cfg, _ := newTestMainWindow(t)
			_ = cfg.Set(config.KeyDisableAnimations, true)
			_ = cfg.Set(config.KeyShowHdrBadge, true)
			_ = cfg.Set(config.KeyEnableOSD, true)

			core.Info.Update(func(snap *player.Snapshot) {
				snap.State = model.StatePlaying
				snap.VideoWidth = 1920
				snap.VideoHeight = 1080
				snap.Duration = 1800
				snap.Position = 45
				snap.DoviProfile = 7
				snap.DoviEL = "FEL"
				snap.ActiveSegment = &model.MediaSegment{
					Kind:  model.SegmentKind("custom"),
					Label: "Skip Very Long Custom Opening Sequence Segment Title",
					Start: 0,
					End:   90,
				}
			})

			tt := ui.NewTester(mw.View, tc.w, tc.h)
			t.Cleanup(tt.Close)
			tt.Frame()

			// 1. SkipSegmentPill stays strictly inside viewport even with a very long label.
			skipRect, okSkip := tt.Find("Skip Segment Pill")
			if !okSkip {
				t.Fatalf("%s: Skip Segment Pill not found", tc.name)
			}
			assertRectWithinViewport(t, tc.name, "Skip Segment Pill", skipRect, tc.w, tc.h)

			// 2. HDR Badge stays inside viewport.
			mw.showHDRBadge("DV P7 FEL")
			tt.Frame()
			hdrRect, okHDR := tt.Find("HDR Format Badge")
			if !okHDR {
				t.Fatalf("%s: HDR Format Badge not found", tc.name)
			}
			assertRectWithinViewport(t, tc.name, "HDR Format Badge", hdrRect, tc.w, tc.h)

			// 3. Long OSD toast with progress bar stays inside viewport.
			mw.ShowOSD(model.OSDMessage{
				Type:        model.OSDCustom,
				Text:        "A Very Long Playback Status Message That Must Clamp Cleanly Inside Narrow Viewports",
				Detail:      "Detailed subtitle track and codec metadata information",
				HasProgress: true,
				Progress:    0.65,
				Duration:    -1,
			})
			tt.Frame()
			osdRect, okOSD := tt.Find("OSD Toast")
			if !okOSD {
				t.Fatalf("%s: OSD Toast not found", tc.name)
			}
			assertRectWithinViewport(t, tc.name, "OSD Toast", osdRect, tc.w, tc.h)
			mw.HideOSD()
			tt.Frame()

			// 4. Interactive Crop toolbar wraps cleanly on narrow widths (< 640) and stays 60px single-row on desktop.
			mw.EnterInteractiveCrop()
			tt.Frame()
			cropBar, okCrop := tt.Find("Interactive Crop Controls")
			if !okCrop {
				t.Fatalf("%s: Interactive Crop Controls not found", tc.name)
			}
			assertRectWithinViewport(t, tc.name, "Interactive Crop Controls", cropBar, tc.w, tc.h)
			if tc.w >= 640 && math.Abs(float64(cropBar.H-60)) > 1.0 {
				t.Fatalf("%s: desktop crop bar height = %.1f, want 60", tc.name, cropBar.H)
			}
			for _, label := range []string{"Crop 4:3", "Crop 16:9", "Crop 16:10", "Crop 2.35:1", "Crop Free", "Cancel Crop", "Apply Crop"} {
				btnRect, ok := tt.Find(label)
				if !ok {
					t.Fatalf("%s: crop button %q not found", tc.name, label)
				}
				assertRectWithinViewport(t, tc.name, label, btnRect, tc.w, tc.h)
			}
			if err := tt.Click("Crop 16:9"); err != nil {
				t.Fatalf("%s: click Crop 16:9: %v", tc.name, err)
			}
			tt.Frame()
			if err := tt.Click("Cancel Crop"); err != nil {
				t.Fatalf("%s: click Cancel Crop: %v", tc.name, err)
			}
			tt.Frame()

			if u := tt.Untracked(); len(u) > 0 {
				t.Errorf("%s: untracked reads: %v", tc.name, u)
			}
			if ow := tt.OwnedWrites(); len(ow) > 0 {
				t.Errorf("%s: owned writes: %v", tc.name, ow)
			}
		})
	}
}

func TestMainWindowResponsiveSidebarOverlayAtPhoneWidths(t *testing.T) {
	mw, _, cfg, ctrl := newRealSidebarTestMainWindow(t)
	_ = cfg.Set(config.KeyDisableAnimations, true)
	_ = cfg.Set(config.KeyLockViewportToVideoSize, false)

	// Start at phone size 360×640 (no native hostWin widening -> overlay drawer mode).
	tt := ui.NewTester(mw.View, 360, 640)
	t.Cleanup(tt.Close)
	tt.Frame()

	ctrl.Show(appuib.SidebarPlaylist)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)

	stage360, okStage := tt.Find("Video Stage")
	surf360, okSurf := tt.Find("Trailing Sidebar Surface")
	closeBtn, okClose := tt.Find("Close Sidebar")
	if !okStage || !okSurf || !okClose {
		t.Fatalf("360px overlay missing elements: stage=%v surf=%v close=%v", okStage, okSurf, okClose)
	}
	// Video Stage must NOT be squeezed to zero; overlay drawer clamps cleanly to viewport width (360).
	if math.Abs(float64(stage360.W-360)) > 1.0 {
		t.Fatalf("360px overlay Video Stage width = %.1f, want 360", stage360.W)
	}
	assertRectWithinViewport(t, "phone_360", "Trailing Sidebar Surface", surf360, 360, 640)
	if math.Abs(float64(surf360.W-360)) > 1.0 {
		t.Fatalf("360px overlay sidebar width = %.1f, want 360", surf360.W)
	}
	assertRectWithinViewport(t, "phone_360", "Close Sidebar", closeBtn, 360, 640)

	// Resize to 390×844 -> overlay drawer updates smoothly to 390px without overflow.
	tt.Resize(390, 844)
	tt.Frame()
	surf390, okSurf390 := tt.Find("Trailing Sidebar Surface")
	if !okSurf390 || math.Abs(float64(surf390.W-390)) > 1.0 {
		t.Fatalf("390px overlay sidebar = %+v (ok=%v), want W=390", surf390, okSurf390)
	}
	assertRectWithinViewport(t, "phone_390", "Trailing Sidebar Surface", surf390, 390, 844)

	// Clicking the overlay Close button dismisses the sidebar cleanly.
	if err := tt.Click("Close Sidebar"); err != nil {
		t.Fatalf("click Close Sidebar: %v", err)
	}
	tt.Frame()
	if ctrl.IsAnyShowing() {
		t.Fatal("expected Close Sidebar button to hide overlay sidebar")
	}

	// Re-open and resize to desktop 1080×680 -> restores side-by-side docked layout (420px sidebar + 660px stage).
	ctrl.Show(appuib.SidebarTranscript)
	tt.Resize(1080, 680)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)

	stageDesk, okStageDesk := tt.Find("Video Stage")
	surfDesk, okSurfDesk := tt.Find("Trailing Sidebar Surface")
	if !okStageDesk || !okSurfDesk {
		t.Fatalf("desktop layout missing elements: stage=%v surf=%v", okStageDesk, okSurfDesk)
	}
	if math.Abs(float64(surfDesk.W-sidebar.SidebarMinWidth)) > 1.0 {
		t.Fatalf("desktop sidebar width = %.1f, want %.0f", surfDesk.W, sidebar.SidebarMinWidth)
	}
	if math.Abs(float64(stageDesk.W-(1080-sidebar.SidebarMinWidth))) > 1.0 {
		t.Fatalf("desktop Video Stage width = %.1f, want %.0f", stageDesk.W, 1080-sidebar.SidebarMinWidth)
	}
	if _, hasOverlayClose := tt.Find("Close Sidebar"); hasOverlayClose {
		t.Fatal("did not expect mobile overlay Close Sidebar button on 1080px desktop")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestTitlebarSafeAreaLayoutComputation(t *testing.T) {
	safe := ui.Insets{Top: 44, Left: 12, Right: 16, Bottom: 34}
	lay := ComputeTitlebarLayoutWithSafeArea(ui.TitleBar{Height: 38, Left: 0, Right: 0}, safe, false, "darwin")
	if lay.TopOffset != 44 {
		t.Fatalf("TopOffset = %.1f, want 44", lay.TopOffset)
	}
	if lay.PadLeft != 12+titlebarEdgePad {
		t.Fatalf("PadLeft = %.1f, want %.1f", lay.PadLeft, 12+titlebarEdgePad)
	}
	if lay.PadRight != 16+titlebarEdgePad {
		t.Fatalf("PadRight = %.1f, want %.1f", lay.PadRight, 16+titlebarEdgePad)
	}

	// Desktop zero-safe-area layout remains 100% identical to ComputeTitlebarLayout.
	desk := ComputeTitlebarLayout(ui.TitleBar{Height: 38, Left: 78}, false, "darwin")
	deskSafe := ComputeTitlebarLayoutWithSafeArea(ui.TitleBar{Height: 38, Left: 78}, ui.Insets{}, false, "darwin")
	if desk != deskSafe {
		t.Fatalf("desktop layout mismatch: %+v vs %+v", desk, deskSafe)
	}

	// Verify SafeArea does not break rendering inside a narrow Tester.
	mw, _, cfg, _ := newTestMainWindow(t)
	_ = cfg.Set(config.KeyDisableAnimations, true)
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(mw.View)
	}, 360, 640)
	t.Cleanup(tt.Close)
	tt.SetInsets(24, 8, 20, 8)
	tt.Frame()
	if tb, ok := tt.Find("Window Titlebar"); !ok || tb.H < 36+24-0.5 {
		t.Fatalf("expected titlebar height >= 60 with Top SafeArea=24, got %+v ok=%v", tb, ok)
	}
}
