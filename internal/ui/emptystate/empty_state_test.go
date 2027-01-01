package emptystate

import (
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestFillHeightCentersBelowScrollContent(t *testing.T) {
	tt := ui.NewTester(func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(Viewport(s.Of(), func() {
			ui.Box().Style(s.Height(60))
			Render(Config{Label: "Empty", Title: "Nothing here", FillHeight: true})
		}))
	}, 360, 600)
	t.Cleanup(tt.Close)
	empty, ok := tt.Find("Empty")
	if !ok || math.Abs(float64(empty.Y-60)) > 1 || math.Abs(float64(empty.H-540)) > 1 {
		t.Fatalf("empty state should fill the viewport below controls, got %+v", empty)
	}
}

func TestActionsWrapAndStayClickable(t *testing.T) {
	clicked := false
	tt := ui.NewTester(func() {
		Render(Config{
			Title: "No matching media",
			Actions: []Action{
				{Label: "Search all media", Primary: true},
				{Label: "Reset filters", OnClick: func() { clicked = true }},
				{Label: "Clear search"},
			},
		})
	}, 240, 400)
	t.Cleanup(tt.Close)

	first, ok := tt.Find("Search all media")
	if !ok {
		t.Fatal("primary action is missing")
	}
	last, ok := tt.Find("Clear search")
	if !ok || last.Y <= first.Y || last.X < 0 || last.X+last.W > 240 {
		t.Fatalf("actions should wrap inside the viewport, first=%+v, last=%+v", first, last)
	}
	if err := tt.Click("Reset filters"); err != nil {
		t.Fatal(err)
	}
	if !clicked {
		t.Fatal("wrapped action did not receive the click")
	}
}
