package mainwin

import (
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
)

func TestFullBleedEdgeToEdgeStageWithSafeAreaAndNoDoublePadding(t *testing.T) {
	// Test both standalone mobile/iOS insets AND embedded full-bleed mode.
	cases := []struct {
		name     string
		embedded bool
		w, h     float32
		top      float32
		right    float32
		bottom   float32
		left     float32
	}{
		{"standalone_iphone_portrait", false, 390, 844, 59, 0, 34, 0},
		{"embedded_iphone_portrait", true, 390, 844, 59, 0, 34, 0},
		{"embedded_iphone_landscape", true, 844, 390, 0, 59, 21, 59},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mw, core, _ := newEmbeddedTestPlayer(t)
			if !tc.embedded {
				mw.DetachEmbeddedHost()
				mw.goos = "ios"
			}
			_ = mw.cfg.Set(config.KeyEnableControlBarAutoHide, false)
			core.Info.Update(func(s *player.Snapshot) {
				s.State = model.StatePlaying
				s.Title = "Dune Part Two 2024 2160p HDR10.mkv"
				s.Duration = 9960
				s.Position = 1800
			})

			viewFn := mw.View
			if tc.embedded {
				viewFn = mw.EmbeddedView()
			}
			tt := ui.NewTester(viewFn, tc.w, tc.h)
			defer tt.Close()
			tt.SetInsets(tc.top, tc.right, tc.bottom, tc.left)
			tt.Frame()
			tt.Frame()

			// 1. Root theater canvas & Video Stage MUST bleed 100% edge-to-edge (zero top/bottom black bars).
			rootRect, okRoot := tt.Find("BeePlayer Main Window")
			stageRect, okStage := tt.Find("Video Stage")
			if !okRoot || !okStage {
				t.Fatalf("missing root/stage: root=%v stage=%v", okRoot, okStage)
			}
			if math.Abs(float64(rootRect.X)) > 0.5 || math.Abs(float64(rootRect.Y)) > 0.5 ||
				math.Abs(float64(rootRect.W-tc.w)) > 0.5 || math.Abs(float64(rootRect.H-tc.h)) > 0.5 {
				t.Fatalf("root did not bleed edge-to-edge: got %+v, want [0,0,%.0f,%.0f]", rootRect, tc.w, tc.h)
			}
			if math.Abs(float64(stageRect.X)) > 0.5 || math.Abs(float64(stageRect.Y)) > 0.5 ||
				math.Abs(float64(stageRect.W-tc.w)) > 0.5 || math.Abs(float64(stageRect.H-tc.h)) > 0.5 {
				t.Fatalf("video stage did not bleed edge-to-edge: got %+v, want [0,0,%.0f,%.0f]", stageRect, tc.w, tc.h)
			}

			// 2. Titlebar applies single SafeArea top inset (below Dynamic Island / status bar, not doubled).
			tbRect, okTB := tt.Find("Window Titlebar")
			if !okTB {
				t.Fatal("Window Titlebar not found")
			}
			if tbRect.H < 36+tc.top-0.5 {
				t.Fatalf("titlebar height %.1f did not clear SafeArea.Top=%.0f", tbRect.H, tc.top)
			}
			if tc.top > 0 && tbRect.H > 48+tc.top+12 {
				t.Fatalf("titlebar height %.1f looks double-padded for SafeArea.Top=%.0f", tbRect.H, tc.top)
			}

			// 3. Bottom OSC controls stay safely above Home Indicator (portrait) or use
			// symmetric 20 DIP fullscreen margins (landscape) without double-padding.
			oscRow, okRow := tt.Find("Bottom Controls Row")
			if !okRow {
				t.Fatal("Bottom Controls Row not found")
			}
			bottomClearance := tc.h - (oscRow.Y + oscRow.H)
			if tc.embedded {
				_, _, wantBottom, _ := ComputeMobilePlayerOuterInsets(tc.w, tc.h, ui.Insets{
					Top: tc.top, Right: tc.right, Bottom: tc.bottom, Left: tc.left,
				})
				if math.Abs(float64(bottomClearance-wantBottom)) > 1.0 {
					t.Fatalf("mobile bottom OSC clearance = %.1f, want %.1f", bottomClearance, wantBottom)
				}
			} else {
				if bottomClearance < tc.bottom+10 {
					t.Fatalf("bottom OSC clearance %.1f collides with SafeArea.Bottom=%.0f", bottomClearance, tc.bottom)
				}
				if tc.bottom > 0 && bottomClearance > tc.bottom+42 {
					t.Fatalf("bottom OSC clearance %.1f looks double-padded for SafeArea.Bottom=%.0f", bottomClearance, tc.bottom)
				}
			}

			if u := tt.Untracked(); len(u) > 0 {
				t.Errorf("untracked reads: %v", u)
			}
			if ow := tt.OwnedWrites(); len(ow) > 0 {
				t.Errorf("owned writes: %v", ow)
			}
		})
	}
}

func TestIPhoneDuoTabletopFlexDeckActivationHidesOSCAndControlsPlayback(t *testing.T) {
	mw, core, backend := newEmbeddedTestPlayer(t)
	_ = mw.cfg.Set(config.KeyEnableControlBarAutoHide, false)
	minimized := 0
	mw.SetEmbeddedHost(nil, nil, func() { minimized++ })

	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.Title = "Blade Runner 2049"
		s.Position = 600 // 10:00
		s.Duration = 9800
		s.Speed = 1.0
		s.SubTracks = []model.Track{{ID: 1, Type: model.TrackSub, Title: "English", Lang: "en"}}
		s.SID = 1
		s.SubVisible = true
		s.AudioTracks = []model.Track{{ID: 1, Type: model.TrackAudio, Title: "Atmos 7.1", Lang: "en"}}
		s.AID = 1
	})

	// Unfolded iPhone Duo landscape (951×669) with horizontal fold crease at Y=330, H=10.
	const winW, winH = float32(951), float32(669)
	tt := ui.NewTester(mw.EmbeddedView(), winW, winH)
	defer tt.Close()
	tt.SetInsets(0, 0, 21, 0)
	tt.Frame()

	// Before half-open fold division: normal bottom OSC is rendered, Flex Deck is NOT mounted.
	if _, ok := tt.Find("Bottom Playback Controls"); !ok {
		t.Fatal("expected Bottom Playback Controls before tabletop fold")
	}
	if _, ok := tt.Find("Tabletop Flex Deck"); ok {
		t.Fatal("did not expect Tabletop Flex Deck when unfolded flat")
	}

	// Activate iPhone Duo half-open tabletop posture via Reserved.Divisions.
	foldDiv := ui.Rect{X: 0, Y: 330, W: winW, H: 10}
	tt.SetReserved(ui.Reserved{
		Divisions: []ui.Rect{foldDiv},
	})
	tt.Frame()
	tt.Frame()

	// 1. Floating video-stage bottom OSC MUST be hidden so upper video half is 100% unobstructed.
	if _, ok := tt.Find("Bottom Playback Controls"); ok {
		t.Fatal("expected video-stage Bottom Playback Controls hidden when Tabletop Flex Deck is active")
	}

	// 2. Tabletop Flex Deck mounts strictly below the horizontal hinge crease (Y >= 340).
	deckRect, okDeck := tt.Find("Tabletop Flex Deck")
	if !okDeck {
		t.Fatal("expected Tabletop Flex Deck mounted in lower half")
	}
	if deckRect.Y < foldDiv.Y+foldDiv.H-0.5 {
		t.Fatalf("Tabletop Flex Deck Y=%.1f crosses horizontal fold crease bottom %.1f", deckRect.Y, foldDiv.Y+foldDiv.H)
	}
	if math.Abs(float64(deckRect.H-(winH-(foldDiv.Y+foldDiv.H)))) > 1.0 {
		t.Fatalf("Tabletop Flex Deck height=%.1f, want %.1f", deckRect.H, winH-(foldDiv.Y+foldDiv.H))
	}

	// 3. Verify title, tabular timestamp, 64×64 Play/Pause hero button, ±10s transport, and >= 44 DIP pills.
	if !tt.HasText("Blade Runner 2049") {
		t.Fatalf("expected media title in Flex Deck, texts=%v", tt.Texts())
	}
	playRect, okPlay := tt.Find("Flex Deck Play Pause")
	if !okPlay || math.Abs(float64(playRect.W-64)) > 1.0 || math.Abs(float64(playRect.H-64)) > 1.0 {
		t.Fatalf("expected 64x64 Flex Deck Play Pause button, got %+v ok=%v", playRect, okPlay)
	}
	backRect, okBack := tt.Find("Flex Deck Seek Back 10s")
	fwdRect, okFwd := tt.Find("Flex Deck Seek Forward 10s")
	if !okBack || !okFwd || backRect.W < 44 || backRect.H < 44 || fwdRect.W < 44 || fwdRect.H < 44 {
		t.Fatalf("expected >=44x44 ±10s transport buttons, back=%+v(%v) fwd=%+v(%v)", backRect, okBack, fwdRect, okFwd)
	}
	for _, label := range []string{"Flex Deck Speed", "Flex Deck Settings", "Flex Deck Audio", "Flex Deck Lock", "Flex Deck Minimize"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing Flex Deck quick action pill %q", label)
		}
		if r.W < 44 || r.H < 44 {
			t.Fatalf("Flex Deck pill %q touch target too small: %+v (want >= 44x44)", label, r)
		}
		assertRectWithinViewport(t, "flex_deck", label, r, winW, winH)
	}

	// 4. Exercise Flex Deck transport & seek controls.
	if err := tt.Click("Flex Deck Play Pause"); err != nil {
		t.Fatalf("click Flex Deck Play Pause: %v", err)
	}
	tt.Frame()
	if pausedVal, ok := backend.prop("pause"); !ok || pausedVal != true {
		t.Fatalf("expected Flex Deck Play Pause to pause playback, got pause=%v ok=%v", pausedVal, ok)
	}

	if err := tt.Click("Flex Deck Seek Back 10s"); err != nil {
		t.Fatalf("click Flex Deck Seek Back 10s: %v", err)
	}
	// Wait for the first action so rapid opposite seeks cannot coalesce.
	backend.waitSeekCount(t, 1)
	if err := tt.Click("Flex Deck Seek Forward 10s"); err != nil {
		t.Fatalf("click Flex Deck Seek Forward 10s: %v", err)
	}
	seeks := backend.waitSeekCount(t, 2)
	if len(seeks) != 2 || !strings.HasPrefix(seeks[0][1], "-10") || !strings.HasPrefix(seeks[1][1], "10") {
		t.Fatalf("expected -10 and +10 seeks from Flex Deck transport, got %v", seeks)
	}

	// 5. Speed and Quick Settings open in Flex Deck mode.
	if err := tt.Click("Flex Deck Speed"); err != nil {
		t.Fatalf("click Flex Deck Speed: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Speed Menu"); !ok {
		t.Fatal("expected Speed Menu popover from Flex Deck Speed pill")
	}

	if err := tt.Click("Flex Deck Settings"); err != nil {
		t.Fatalf("click Flex Deck Settings: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Quick Settings Popover"); !ok {
		t.Fatal("expected Quick Settings Popover from Flex Deck Settings pill")
	}
	if err := tt.Click("Primary Subtitle"); err != nil {
		t.Fatalf("click Primary Subtitle: %v", err)
	}
	if !tt.HasText("Load External Subtitle…") {
		t.Fatal("expected subtitle actions in Flex Deck Quick Settings")
	}

	// 6. Lock pill switches Flex Deck into locked state with Unlock button, and Minimize invokes callback.
	if err := tt.Click("Flex Deck Lock"); err != nil {
		t.Fatalf("click Flex Deck Lock: %v", err)
	}
	tt.Frame()
	if !mw.IsTouchLocked() {
		t.Fatal("expected Flex Deck Lock pill to engage Screen Lock")
	}
	t.Run("user can find Unlock after changing language while locked", func(t *testing.T) {
		// Given the player is locked in tabletop mode.
		defer tt.SetLocale("")
		for _, tc := range []struct{ locale, status, unlock string }{
			{"ja", "タッチ操作をロック中", "ロック解除"},
			{"ko", "터치 조작 잠김", "잠금 해제"},
		} {
			// When the language changes without reopening the player.
			tt.SetLocale(tc.locale)
			tt.Frame()
			// Then the status and recovery action follow the new language.
			if !tt.HasExactText(tc.status) || !tt.HasExactText(tc.unlock) {
				t.Errorf("%s: missing lock controls in %v", tc.locale, tt.Texts())
			}
		}
	})
	tt.Frame()
	if err := tt.Click("Flex Deck Unlock"); err != nil {
		t.Fatalf("click Flex Deck Unlock: %v", err)
	}
	tt.Frame()
	if mw.IsTouchLocked() {
		t.Fatal("expected Flex Deck Unlock to release Screen Lock")
	}

	if err := tt.Click("Flex Deck Minimize"); err != nil {
		t.Fatalf("click Flex Deck Minimize: %v", err)
	}
	if minimized != 1 {
		t.Fatalf("expected Flex Deck Minimize to call embedded minimize callback, got %d", minimized)
	}

	// 7. Flattening the fold restores normal video-stage Bottom Playback Controls.
	tt.SetReserved(ui.Reserved{})
	tt.Frame()
	if _, ok := tt.Find("Tabletop Flex Deck"); ok {
		t.Fatal("expected Tabletop Flex Deck unmounted after flattening fold")
	}
	if _, ok := tt.Find("Bottom Playback Controls"); !ok {
		t.Fatal("expected Bottom Playback Controls restored after flattening fold")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}

func TestIPhoneDuoPosturesFoldedCoverUnfoldedLandscapeAndCameraOcclusion(t *testing.T) {
	postures := []struct {
		name      string
		w, h      float32
		insets    ui.Insets
		occlusion ui.Rect
	}{
		{
			name:   "iphone_portrait_390",
			w:      390,
			h:      844,
			insets: ui.Insets{Top: 59, Bottom: 34},
		},
		{
			name:   "iphone_duo_folded_cover_466",
			w:      466,
			h:      678,
			insets: ui.Insets{Top: 54, Bottom: 24},
		},
		{
			name:   "iphone_17_landscape_874_dynamic_island",
			w:      874,
			h:      402,
			insets: ui.Insets{Top: 0, Right: 59, Bottom: 21, Left: 59},
		},
		{
			name:   "iphone_17_pro_max_landscape_956_dynamic_island",
			w:      956,
			h:      440,
			insets: ui.Insets{Top: 0, Right: 62, Bottom: 21, Left: 62},
		},
		{
			name:      "iphone_duo_unfolded_landscape_951_with_camera",
			w:         951,
			h:         669,
			insets:    ui.Insets{Top: 24, Bottom: 21},
			occlusion: ui.Rect{X: 880, Y: 12, W: 44, H: 44},
		},
	}

	for _, tc := range postures {
		t.Run(tc.name, func(t *testing.T) {
			mw, core, _ := newEmbeddedTestPlayer(t)
			_ = mw.cfg.Set(config.KeyEnableControlBarAutoHide, false)
			mw.actions.TogglePIP = func(*player.Core) {}

			core.Info.Update(func(s *player.Snapshot) {
				s.State = model.StatePlaying
				s.Title = "Interstellar.2014.IMAX.2160p.UHD.BluRay.mkv"
				s.Duration = 10140
				s.Position = 2400
				s.Speed = 1.0
				s.Playlist = []model.PlaylistItem{
					{Filename: "/a.mkv", Title: "Part 1", IsCurrent: true, IsPlaying: true},
					{Filename: "/b.mkv", Title: "Part 2"},
				}
				s.CurrentPlaylistIndex = 0
			})

			tt := ui.NewTester(mw.EmbeddedView(), tc.w, tc.h)
			defer tt.Close()
			tt.SetInsets(tc.insets.Top, tc.insets.Right, tc.insets.Bottom, tc.insets.Left)
			if tc.occlusion.W > 0 {
				tt.SetReserved(ui.Reserved{Occlusions: []ui.Rect{tc.occlusion}})
			}
			tt.Frame()
			tt.Frame()

			// 1. Mobile OSC touch target hit boxes must be >= 44 DIP (btnSize + 2*hitSlop >= 44).
			lay := ComputeCinemaOSCLayoutForPlatform(tc.w, false, true)
			if lay.IconBtnSize+2*lay.HitSlop < 44 {
				t.Fatalf("%s: mobile OSC icon hit target = %.1f, want >= 44", tc.name, lay.IconBtnSize+2*lay.HitSlop)
			}
			if lay.PlayBtnSize+2*lay.HitSlop < 44 {
				t.Fatalf("%s: mobile OSC play hit target = %.1f, want >= 44", tc.name, lay.PlayBtnSize+2*lay.HitSlop)
			}

			// 2. Titlebar mobile buttons must be >= 44×44 touch targets and align cleanly
			// to symmetric ComputeMobilePlayerOuterInsets (ignoring asymmetric right occlusions on mobile).
			// Expand + Rotate merged into bottom-right Full Screen, and Lock moved to right-center.
			for _, forbidden := range []string{"Minimize Player", "Fill / Fit", "Rotate Screen"} {
				if _, has := tt.Find(forbidden); has {
					t.Fatalf("%s: did not expect %q button in mobile player", tc.name, forbidden)
				}
			}
			wantTop, wantRight, wantBottom, wantLeft := ComputeMobilePlayerOuterInsets(tc.w, tc.h, tc.insets)
			if tc.insets.Left > 0 && tc.insets.Left < mobileTabBarArtifactMin && wantLeft < tc.insets.Left {
				t.Fatalf("%s: wantLeft=%.1f must clear hardware safeArea.Left=%.1f", tc.name, wantLeft, tc.insets.Left)
			}
			if tc.insets.Right > 0 && tc.insets.Right < mobileTabBarArtifactMin && wantRight < tc.insets.Right {
				t.Fatalf("%s: wantRight=%.1f must clear hardware safeArea.Right=%.1f", tc.name, wantRight, tc.insets.Right)
			}
			for _, label := range []string{"Back", "Picture in Picture"} {
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("%s: missing mobile titlebar button %q", tc.name, label)
				}
				if r.W < 44 || r.H < 44 {
					t.Fatalf("%s: mobile titlebar button %q rect too small: %+v (want >= 44x44)", tc.name, label, r)
				}
				assertRectWithinViewport(t, tc.name, label, r, tc.w, tc.h)
				if math.Abs(float64(r.Y-wantTop)) > 1.0 {
					t.Fatalf("%s: titlebar button %q Y=%.1f, want %.1f", tc.name, label, r.Y, wantTop)
				}
			}
			backRect, _ := tt.Find("Back")
			if math.Abs(float64(backRect.X-wantLeft)) > 1.0 {
				t.Fatalf("%s: Back left margin = %.1f, want %.1f", tc.name, backRect.X, wantLeft)
			}

			// Lock Screen sits vertically centered on the right edge, clearing wantRight.
			lockRect, okLock := tt.Find("Lock Screen")
			if !okLock {
				t.Fatalf("%s: missing right-center Lock Screen button", tc.name)
			}
			if lockRect.W < 44 || lockRect.H < 44 {
				t.Fatalf("%s: Lock Screen rect too small: %+v (want >= 44x44)", tc.name, lockRect)
			}
			assertRectWithinViewport(t, tc.name, "Lock Screen", lockRect, tc.w, tc.h)
			if rightGap := tc.w - (lockRect.X + lockRect.W); math.Abs(float64(rightGap-wantRight)) > 1.0 {
				t.Fatalf("%s: Lock Screen right margin = %.1f, want %.1f", tc.name, rightGap, wantRight)
			}
			lockMidY := lockRect.Y + lockRect.H/2
			if math.Abs(float64(lockMidY-tc.h/2)) > 4.0 {
				t.Fatalf("%s: Lock Screen vertical center = %.1f, want ~%.1f", tc.name, lockMidY, tc.h/2)
			}

			// Full Screen button sits in bottom-right OSC controls.
			fsRect, okFS := tt.Find("Full Screen")
			if !okFS {
				t.Fatalf("%s: missing bottom-right Full Screen button", tc.name)
			}
			assertRectWithinViewport(t, tc.name, "Full Screen", fsRect, tc.w, tc.h)

			// 3. Bottom OSC row stays strictly inside viewport with matching symmetric margins.
			oscRow, okRow := tt.Find("Bottom Controls Row")
			if !okRow {
				t.Fatalf("%s: missing Bottom Controls Row", tc.name)
			}
			assertRectWithinViewport(t, tc.name, "Bottom Controls Row", oscRow, tc.w, tc.h)
			if math.Abs(float64(oscRow.X-wantLeft)) > 1.0 {
				t.Fatalf("%s: OSC left margin = %.1f, want %.1f", tc.name, oscRow.X, wantLeft)
			}
			if rightGap := tc.w - (oscRow.X + oscRow.W); math.Abs(float64(rightGap-wantRight)) > 1.0 {
				t.Fatalf("%s: OSC right margin = %.1f, want %.1f", tc.name, rightGap, wantRight)
			}
			if bottomGap := tc.h - (oscRow.Y + oscRow.H); math.Abs(float64(bottomGap-wantBottom)) > 1.0 {
				t.Fatalf("%s: OSC bottom margin = %.1f, want %.1f", tc.name, bottomGap, wantBottom)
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
