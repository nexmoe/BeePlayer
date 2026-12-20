package platform

import "testing"

func TestAspectResizeRoundingDeadband(t *testing.T) {
	t.Run("user can resize without fighting two pixels of compositor rounding", func(t *testing.T) {
		// Given a 16:9 window with a previous on-ratio frame.
		var drag aspectResize
		drag.reset(800, 450)
		// When the desktop rounds the height by two pixels.
		w, h, correct := drag.adjust(816, 461, 320, 200, 16.0/9)
		// Then the measured frame is accepted without a corrective write.
		if correct || w != 816 || h != 461 {
			t.Fatalf("resize = %dx%d, correction=%v, want the original 816x461", w, h, correct)
		}
	})
}

func TestComputeAspectLockedSize(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		nextW, nextH, minW, minH int
		ratio                    float64
		wantW, wantH             int
	}{
		{"user drags a horizontal edge", 960, 450, 320, 200, 16.0 / 9, 960, 540},
		{"user drags a vertical edge", 800, 540, 320, 200, 16.0 / 9, 960, 540},
		{"user drags a corner mostly horizontally", 960, 480, 320, 200, 16.0 / 9, 960, 540},
		{"user drags a corner mostly vertically", 830, 540, 320, 200, 16.0 / 9, 960, 540},
		{"user shrinks a wide video to its minimum height", 310, 450, 320, 200, 16.0 / 9, 356, 200},
		{"user shrinks a tall video to its minimum width", 800, 180, 320, 200, 9.0 / 16, 320, 569},
		{"user resizes an unlocked window", 640, 620, 320, 200, 0, 640, 620},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given an 800 by 450 window with the specified aspect and minimum size.
			// When the user drags to the proposed width and height.
			w, h := ComputeAspectLockedSize(800, 450, tc.nextW, tc.nextH, tc.minW, tc.minH, tc.ratio)
			// Then the new size follows the dominant drag axis and preserves the video shape.
			if w != tc.wantW || h != tc.wantH {
				t.Fatalf("size = %dx%d, want %dx%d", w, h, tc.wantW, tc.wantH)
			}
		})
	}
}

func TestAspectResizeFeedback(t *testing.T) {
	t.Run("user can continue dragging after a corrective resize", func(t *testing.T) {
		// Given a window where the desktop reports resize events after changing size.
		var drag aspectResize
		drag.reset(800, 450)
		// When the user drags horizontally and the correction produces nested and delayed events.
		w, h, correct := drag.adjust(960, 450, 320, 200, 16.0/9)
		if !correct || w != 960 || h != 540 {
			t.Fatalf("correction = %dx%d, applied=%v", w, h, correct)
		}
		if _, _, again := drag.adjust(w, h, 320, 200, 16.0/9); again {
			t.Fatal("the synchronous resize event triggered a second correction")
		}
		drag.applying = false
		if _, _, again := drag.adjust(w, h, 320, 200, 16.0/9); again {
			t.Fatal("the delayed resize event triggered a second correction")
		}
		// Then another drag can drive the height and correct the width.
		w, h, correct = drag.adjust(w, 600, 320, 200, 16.0/9)
		if !correct || w != 1067 || h != 600 {
			t.Fatalf("next correction = %dx%d, applied=%v", w, h, correct)
		}
	})
}
