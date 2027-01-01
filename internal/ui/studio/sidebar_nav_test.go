package studio

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSidebarNavListHighlightsTravelBetweenGroups(t *testing.T) {
	active := ui.NewSignal("General")
	tt := ui.NewTester(func() {
		colors := func() Colors { return LightColors }
		SidebarContainer(nil, colors, SidebarOptions{}, func() {
			SidebarNavList([]NavListEntry{
				{Group: "App", Row: NavRowOptions{
					Title: "General", Selected: func() bool { return active.Get() == "General" },
				}},
				{Group: "Playback", Row: NavRowOptions{
					Title: "Video", Selected: func() bool { return active.Get() == "Video" },
					OnClick: func() { active.Set("Video") },
				}},
			}, colors)
		})
	}, 520, 360)
	t.Cleanup(tt.Close)
	tt.Advance(250 * time.Millisecond)

	find := func(label string) ui.Rect {
		t.Helper()
		box, ok := tt.Find(label)
		if !ok {
			t.Fatalf("element %q is missing", label)
		}
		return box
	}
	general, video := find("General"), find("Video")
	assertMatches := func(label string, want ui.Rect) {
		t.Helper()
		got := find(label)
		assertNear(t, label+" X", got.X, want.X, 0.5)
		assertNear(t, label+" Y", got.Y, want.Y, 0.5)
		assertNear(t, label+" width", got.W, want.W, 0.5)
		assertNear(t, label+" height", got.H, want.H, 0.5)
	}
	assertTraveling := func(label string) {
		t.Helper()
		if y := find(label).Y; y <= general.Y || y >= video.Y {
			t.Fatalf("%s Y = %.1f, want between %.1f and %.1f", label, y, general.Y, video.Y)
		}
	}

	const selected = "Settings Sidebar Selected Highlight"
	const hover = "Settings Sidebar Hover Highlight"
	assertMatches(selected, general)
	tt.MoveTo(general.Center())
	tt.Advance(100 * time.Millisecond)
	assertMatches(hover, general)
	tt.MoveTo(video.Center())
	tt.Advance(16 * time.Millisecond)
	assertTraveling(hover)
	tt.Advance(100 * time.Millisecond)
	assertMatches(hover, video)

	if err := tt.Click("Video"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(16 * time.Millisecond)
	assertTraveling(selected)
	tt.Advance(200 * time.Millisecond)
	assertMatches(selected, video)

	tt.MoveTo(ui.Point{X: 400, Y: 100})
	tt.Advance(100 * time.Millisecond)
	if _, ok := tt.Find(hover); ok {
		t.Fatal("hover highlight remained after leaving the list")
	}
}
