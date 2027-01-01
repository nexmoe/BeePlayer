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
