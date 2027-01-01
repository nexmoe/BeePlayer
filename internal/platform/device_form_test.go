package platform

import "testing"

func TestSingleWindowOverride(t *testing.T) {
	restore := SetSingleWindowOverride(1)
	defer restore()
	if !IsSingleWindow() {
		t.Fatal("expected IsSingleWindow() == true when overridden to 1")
	}
	restore2 := SetSingleWindowOverride(2)
	defer restore2()
	if IsSingleWindow() {
		t.Fatal("expected IsSingleWindow() == false when overridden to 2")
	}
}

func TestClassifyPostureIPhoneDuoAndStandard(t *testing.T) {
	// iPhone Duo folded cover display: 1398x2034 @3x = 466x678 DIP.
	if got := ClassifyPosture(466, 678); got != PostureFoldableCover {
		t.Fatalf("ClassifyPosture(466, 678) = %v, want PostureFoldableCover", got)
	}
	if !IsShortViewport(678) {
		t.Fatal("expected iPhone Duo cover height 678 DIP to be classified as short viewport")
	}

	// iPhone Duo unfolded portrait inner display: 2007x2853 @3x = 669x951 DIP.
	if got := ClassifyPosture(669, 951); got != PostureFoldableUnfoldedTal {
		t.Fatalf("ClassifyPosture(669, 951) = %v, want PostureFoldableUnfoldedTal", got)
	}
	if IsShortViewport(951) {
		t.Fatal("expected 951 DIP height not to be short viewport")
	}

	// iPhone 17 standard portrait: 1206x2622 @3x = 402x874 DIP.
	if IsShortViewport(874) {
		t.Fatal("expected iPhone 17 height 874 DIP not to be short viewport")
	}

	// Desktop 1080x720 stays desktop and non-short.
	if got := ClassifyPosture(1080, 720); got != PostureDesktop {
		t.Fatalf("ClassifyPosture(1080, 720) = %v, want PostureDesktop", got)
	}
	if IsShortViewport(720) {
		t.Fatal("expected desktop 720 DIP height not to be short viewport")
	}
}

func TestViewportForms(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mobile  bool
		w, h    float32
		form    FormFactor
		posture ViewportPosture
	}{
		{"desktop", false, 1920, 1080, FormDesktop, PostureDesktop},
		{"narrow desktop", false, 402, 874, FormDesktop, PostureDesktop},
		{"phone before layout", true, 0, 0, FormPhone, PosturePhoneStandard},
		{"phone portrait", true, 402, 874, FormPhone, PosturePhoneStandard},
		{"phone landscape", true, 874, 402, FormPhone, PosturePhoneLandscape},
		{"folded cover", true, 466, 678, FormPhone, PostureFoldableCover},
		{"unfolded wide", true, 951, 669, FormTablet, PostureFoldableUnfolded},
		{"unfolded tall", true, 669, 951, FormTablet, PostureFoldableUnfoldedTal},
		{"tablet", true, 768, 1024, FormTablet, PostureTablet},
		{"tablet landscape", true, 1280, 800, FormTablet, PostureTablet},
	} {
		t.Run("user opens "+tc.name, func(t *testing.T) {
			// Given the device and viewport above, when the window lays out,
			// then its size class and posture should agree across rotations.
			if got := deviceForm(tc.w, tc.h, tc.mobile); got != tc.form {
				t.Errorf("form %v, want %v", got, tc.form)
			}
			if got := classifyPosture(tc.w, tc.h, tc.mobile); got != tc.posture {
				t.Errorf("posture %v, want %v", got, tc.posture)
			}
		})
	}
}

func TestBigScreen(t *testing.T) {
	t.Run("user switches modes while a TV is detected", func(t *testing.T) {
		// Given automatic window policy and a subscriber that reads the new mode.
		defer SetSingleWindowOverride(0)()
		defer SetTVDeviceDetected(false)
		defer SetBigScreenMode(false)
		var changes []bool
		off := WatchBigScreen(func() { changes = append(changes, IsBigScreen()) })
		defer off()
		// When a TV is detected and the user enables Big Screen twice.
		SetTVDeviceDetected(true)
		if IsBigScreen() || !IsTVOrBigScreen() || DeviceForm(0, 0) != FormTV || !IsSingleWindow() {
			t.Fatal("TV detection should work independently")
		}
		SetBigScreenMode(true)
		SetBigScreenMode(true)
		SetTVDeviceDetected(false)
		// Then Big Screen survives disconnect, and explicit window overrides win.
		if !IsBigScreen() || !IsTVOrBigScreen() || DeviceForm(402, 874) != FormTV || !IsSingleWindow() {
			t.Fatal("Big Screen must take precedence")
		}
		restore := SetSingleWindowOverride(2)
		if IsSingleWindow() || DeviceForm(0, 0) != FormTV {
			t.Error("multi-window override changed form or failed")
		}
		restore()
		SetBigScreenMode(false)
		if IsTVOrBigScreen() || IsSingleWindow() != IsMobile() || DeviceForm(1920, 1080) == FormTV {
			t.Fatal("automatic mode not restored")
		}
		off()
		off()
		SetBigScreenMode(true)
		if len(changes) != 2 || !changes[0] || changes[1] {
			t.Fatalf("toggle observations %v", changes)
		}
	})
	t.Run("user can unsubscribe while handling a change", func(t *testing.T) {
		defer SetBigScreenMode(false)
		var off func()
		var saw bool
		off = WatchBigScreen(func() { off(); saw = IsBigScreen() })
		SetBigScreenMode(true)
		SetBigScreenMode(false)
		if !saw {
			t.Error("subscriber missed the enable transition or observed later changes")
		}
		WatchBigScreen(nil)()
	})
}
