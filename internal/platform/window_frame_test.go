package platform

import (
	"testing"

	"github.com/egoist/mygo"
)

func TestAppKitWindowFrame(t *testing.T) {
	for _, tc := range []struct {
		name   string
		bounds mygo.Rectangle
		want   appKitWindowFrame
	}{
		{"user opens the drawer on the primary display", mygo.Rectangle{X: 120, Y: 100, Width: 1100, Height: 450}, appKitWindowFrame{120, 430, 1100, 450}},
		{"user opens the drawer on a display above and left of primary", mygo.Rectangle{X: -1500, Y: -600, Width: 1100, Height: 450}, appKitWindowFrame{-1500, 1130, 1100, 450}},
		{"user opens the drawer on a display below primary", mygo.Rectangle{X: 400, Y: 1130, Width: 1100, Height: 450}, appKitWindowFrame{400, -600, 1100, 450}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a 980-point primary screen, when a top-left MyGo frame is
			// converted, then its size and edges agree in both coordinate spaces.
			const primaryHeight = 980
			frame := toAppKitWindowFrame(tc.bounds, primaryHeight)
			if frame != tc.want || primaryHeight-(frame.Y+frame.Height) != float64(tc.bounds.Y) {
				t.Fatalf("AppKit frame = %+v, want %+v with original top edge %d", frame, tc.want, tc.bounds.Y)
			}
		})
	}
}
