package platform

import (
	"testing"

	"github.com/egoist/mygo"
)

func TestPreviewWindowPosition(t *testing.T) {
	laptop := mygo.Display{Bounds: mygo.Rectangle{Width: 1920, Height: 1080}}
	docked := laptop
	docked.WorkArea = mygo.Rectangle{Y: 30, Width: 1838, Height: 1050}
	external := mygo.Display{Bounds: mygo.Rectangle{X: -1280, Y: -100, Width: 1280, Height: 720}}
	for _, tc := range []struct {
		name     string
		displays []mygo.Display
		want     mygo.Point
		left     bool
	}{
		{"user sees a strip on the outside of the rightmost display", []mygo.Display{laptop, external}, mygo.Point{X: 1892, Y: 180}, false},
		{"user can drag from the left when the Dock occupies the right edge", []mygo.Display{docked}, mygo.Point{X: -1052, Y: 195}, true},
		{"user sees no spill onto an adjacent screen", []mygo.Display{external, {}, docked}, mygo.Point{X: -2332, Y: -100}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given the current screen layout and the development window size.
			d, left := PreviewScreen(tc.displays)
			// When the window first appears without taking focus.
			pos := PreviewWindowPosition(d, left, 1080, 720)
			// Then exactly 28 points remain on the available side.
			if pos != tc.want || left != tc.left {
				t.Fatalf("got %v left=%v, want %v left=%v", pos, left, tc.want, tc.left)
			}
		})
	}
}
