// Surface: TV Home with a horizontal strip of six full charts.
package welcome

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestTVHomeMultiChart(t *testing.T) {
	const (
		up      = gamepad.ActionUp
		down    = gamepad.ActionDown
		left    = gamepad.ActionLeft
		right   = gamepad.ActionRight
		posters = "poster:home:recent:"
	)
	for _, screen := range []struct {
		name          string
		device        gamepad.InputDeviceKind
		visible       int
		width, height float32
	}{
		{"keyboard", gamepad.DeviceKeyboard, 4, 2880, 1080},
		{"remote", gamepad.DeviceRemote, 4, 2880, 1080},
		{"Switch", gamepad.DeviceSwitch, 2, 1280, 720},
		{"remote", gamepad.DeviceRemote, 2, 3840, 2160},
	} {
		for _, count := range []int{1, 12} {
			name := fmt.Sprintf("user returns to the same chart from a %d-poster row at %.0fx%.0f with %s", count, screen.width, screen.height, screen.name)
			t.Run(name, func(t *testing.T) {
				// Given a row of six charts, with five entries each and at least one hidden column.
				w, tt := newTVChartStrip(t, count, screen.width, screen.height)
				chart := func(n, rank int) string { return fmt.Sprintf("ranking:@catalog/A:chart%d:%d", n, rank) }
				press := func(a gamepad.Action) string {
					t.Helper()
					if screen.device == gamepad.DeviceKeyboard {
						tt.Key(0, tvDetailKeys[a])
					} else if !w.HandleGamepadAction(gamepad.Event{Device: screen.device, Action: a, Pressed: true}) {
						t.Fatalf("unhandled action %v", a)
					}
					// Rapid remote presses can arrive before the focus animation settles.
					delay := 400 * time.Millisecond
					if screen.device == gamepad.DeviceRemote {
						delay = 80 * time.Millisecond
					}
					tt.Advance(delay)
					key := w.tvFocused(w.tvScope()).key
					checkTVHomeFocus(t, w, tt, key)
					return key
				}
				move := func(a gamepad.Action, want string) {
					t.Helper()
					if got := press(a); got != want {
						t.Fatalf("after %v want %s got %s", a, want, got)
					}
				}
				// When descending to the left poster and returning to the last chart entry.
				checkTVHomeFocus(t, w, tt, "continue:c-1")
				move(down, chart(1, 0))
				for i := 1; i <= 6; i++ {
					r, ok := tt.Find(fmt.Sprintf("Home Ranking @catalog/A:chart%d", i))
					if !ok || i == 6 && r.X < screen.width {
						t.Fatalf("last chart was not hidden before scrolling: %v", r)
					}
					full := r.X >= 0 && r.X+r.W <= screen.width
					partial := r.X < screen.width && r.X+r.W > screen.width
					if i <= screen.visible && !full || i == screen.visible+1 && !partial {
						t.Fatalf("expected %d full charts and a partial next chart, got chart %d = %v", screen.visible, i, r)
					}
				}
				for i := 1; i <= 5; i++ {
					move(down, chart(1, i))
				}
				leftPoster := func() {
					t.Helper()
					if got := press(down); got == posters+"film1" {
						move(left, posters+"m-dune")
					} else if got != posters+"m-dune" {
						t.Fatalf("expected left poster, got %s", got)
					}
				}
				leftPoster()
				move(up, chart(1, 5))
				// Moving horizontally on the poster row changes the chart to return to.
				column := 1
				if count > 1 {
					leftPoster()
					for i := 1; i < count; i++ {
						move(right, posters+fmt.Sprintf("film%d", i))
					}
					column = screen.visible
					move(up, chart(column, 5))
				}
				for i := column + 1; i <= 6; i++ {
					move(right, chart(i, 5))
				}
				for i := 4; i >= 0; i-- {
					move(up, chart(6, i))
				}
				for i := 1; i <= 5; i++ {
					move(down, chart(6, i))
				}
				// Then reversing direction without moving sideways preserves the exact row and column.
				got := press(down)
				if !strings.HasPrefix(got, posters) {
					t.Fatalf("expected a poster, got %q", got)
				}
				move(up, chart(6, 5))
				for i := 4; i >= 0; i-- {
					move(up, chart(6, i))
				}
				// Returning from the only Continue Watching card preserves the chart column.
				move(up, "continue:c-1")
				move(down, chart(6, 0))
				move(left, chart(5, 0))
				move(up, "continue:c-1")
				move(down, chart(5, 0))
				for i := 1; i <= 5; i++ {
					move(down, chart(5, i))
				}
				if count == 1 {
					move(down, posters+"m-dune")
					move(up, chart(5, 5))
				}
				tt.Advance(time.Second)
				checkTVHomeFocus(t, w, tt, chart(5, 5))
				assertReactiveClean(t, tt)
			})
		}
	}
}

func newTVChartStrip(t *testing.T, posterCount int, width, height float32) (*WelcomeWindow, *ui.Tester) {
	t.Helper()
	resetBigScreenPlatform(t)
	platform.SetBigScreenMode(true)
	cfg, _, lib, _, _ := makeFullFixture(t)
	lib.cards = lib.cards[:1]
	for i := 1; i < posterCount; i++ {
		lib.cards = append(lib.cards, MediaCard{ID: fmt.Sprintf("film%d", i), Title: fmt.Sprintf("Film %d", i), Kind: MediaMovie})
	}
	src := rankingSource("A")
	const slot = pluginui.SlotWelcomeHomeSections
	// Keep the two catalog categories of the fixture in the strip so the
	// library does not request duplicate shelves below the posters.
	row := src.Schema.Layout.Slots[slot][0]
	var charts []vfs.LibraryMutation
	for i := 1; i <= 6; i++ {
		row.ID = fmt.Sprintf("chart%d", i)
		row.Label = fmt.Sprintf("Chart %d", i)
		row.Category = "category:" + row.ID
		if i <= 2 {
			row.Category = src.Schema.Layout.Slots[slot][i-1].Category
		}
		row.Placement.Priority = i
		charts = append(charts, row)
	}
	src.Schema.Layout.Slots[slot] = charts
	f := &fixtureCatalog{stubLibrary: lib, sources: []CatalogSource{src}, requests: make(chan catalogCall, 16)}
	w := New(WelcomeDeps{Config: cfg, Library: f})
	t.Cleanup(w.Close)
	tt := ui.NewTester(w.View(), width, height)
	t.Cleanup(tt.Close)
	tt.Advance(time.Second)
	for range 6 {
		c := nextCatalogCall(t, f.requests)
		var page CatalogPage
		for i := 1; i <= 5; i++ {
			name := fmt.Sprintf("%s #%d", c.req.Category, i)
			page.Items = append(page.Items, MediaCard{ID: "catalog:" + name, SourceID: "A", Title: name})
		}
		c.reply <- page
	}
	waitUntilWelcome(t, tt, func() bool {
		for _, chart := range charts {
			if !tt.HasText(fmt.Sprintf("%s #5", chart.Category)) {
				return false
			}
		}
		return true
	}, "six complete rankings")
	tt.Advance(time.Second)
	return w, tt
}
