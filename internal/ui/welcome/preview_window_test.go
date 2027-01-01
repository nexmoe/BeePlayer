package welcome

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestPreviewWindowGrip(t *testing.T) {
	for _, tc := range []struct {
		name  string
		left  bool
		x, dx float32
	}{
		{"user drags the preview in from the left edge", true, 1066, 80},
		{"user drags the preview in from the right edge", false, 14, -80},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a parked development window over the ordinary navigation UI.
			cfg, h, lib, srcs, dls := makeFullFixture(t)
			w := New(WelcomeDeps{Config: cfg, History: h, Library: lib, Sources: srcs, Downloads: dls})
			w.PrepareBackgroundPreview()
			w.previewLeft = tc.left
			tt := ui.NewTester(w.View(), DefaultWindowWidth, DefaultWindowHeight)
			defer tt.Close()
			tt.Advance(time.Second)
			// When the user pulls the exposed strip back onto the desktop.
			start := ui.Point{X: tc.x, Y: DefaultWindowHeight / 2}
			if !tt.DragRegionAt(start) || tt.DragRegionAt(ui.Point{X: tc.x - tc.dx, Y: start.Y}) {
				t.Fatalf("drag region should cover only the exposed %d points", platform.PreviewWindowEdge)
			}
			tt.Drag(start, ui.Point{X: tc.x + tc.dx, Y: start.Y})
			if tt.WindowDrags() != 1 {
				t.Fatalf("got %d window drags", tt.WindowDrags())
			}
			// Then the drag region gives the controls back after moving.
			w.previewEdge.Set(false)
			tt.Advance(time.Second)
			if tt.DragRegionAt(start) {
				t.Fatal("preview still captures clicks after the window moved")
			}
		})
	}
}
