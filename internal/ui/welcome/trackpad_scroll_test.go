package welcome

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestTrackpadScrollOverWelcomeShelves(t *testing.T) {
	t.Run("home", func(t *testing.T) {
		cfg, hist, lib, srcs, dls := makeFullFixture(t)
		for i := range 12 {
			lib.cards = append(lib.cards, MediaCard{
				ID: fmt.Sprintf("scroll-%d", i), Title: fmt.Sprintf("Movie %d", i),
				Kind: MediaMovie, AddedAt: time.Now().Add(-time.Duration(i) * time.Hour),
			})
		}
		w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls})
		tt := ui.NewTester(w.View(), 1200, 900)
		defer tt.Close()
		defer w.Close()
		tt.Frame()
		checkTrackpadShelf(t, tt, "Recently Added Row", w.scrollFor("shelf:home:recently-added"), w.scrollFor(NavHome))
	})
	t.Run("detail", func(t *testing.T) {
		w, _, id := makeDetailPerfWindow(t, false, 24, 20, 20)
		tt := ui.NewTester(w.View(), 1200, 900)
		defer tt.Close()
		defer w.Close()
		tt.Frame()
		w.OpenDetail(id)
		tt.Frame()
		tt.Advance(500 * time.Millisecond)
		checkTrackpadShelf(t, tt, "Detail Episodes Row", w.scrollFor("shelf:detail:episodes:"+id+":s1"), w.scrollFor("detail"))
	})
}

func checkTrackpadShelf(t *testing.T, tt *ui.Tester, label string, shelf, page *ui.ScrollState) {
	t.Helper()
	rect := findUnclipped(t, tt, label)
	page.ScrollTo(0, rect.Y-250)
	tt.Frame()
	if shelf.MaxX() < 100 || page.Y() < 30 || page.MaxY()-page.Y() < 100 {
		t.Fatalf("shelf needs scroll room in both axes: shelf max X %v, page Y %v of %v", shelf.MaxX(), page.Y(), page.MaxY())
	}
	pointer := func() ui.Point { return findUnclipped(t, tt, label).Center() }
	send := func(phase ui.ScrollPhase, dx, dy float32, momentum bool) {
		tt.SendScroll(pointer(), ui.ScrollEvent{Precise: true, Phase: phase, DX: dx, DY: dy, Momentum: momentum})
	}
	startY := page.Y()
	send(ui.ScrollBegan, 0, 0, false)
	send(ui.ScrollMoved, 1, 0, false)
	send(ui.ScrollMoved, 2, 30, false)
	send(ui.ScrollMoved, 8, 2, false)
	send(ui.ScrollEnded, 0, 0, false)
	send(ui.ScrollNoPhase, 6, 1, true)
	if shelf.X() != 0 || page.Y() != startY+33 {
		t.Fatalf("vertical swipe and momentum moved shelf to X=%v and page to Y=%v, want X=0 and Y=%v", shelf.X(), page.Y(), startY+33)
	}

	startY = page.Y()
	send(ui.ScrollBegan, 0, 0, false)
	send(ui.ScrollMoved, 40, 3, false)
	send(ui.ScrollMoved, 2, 8, false)
	send(ui.ScrollEnded, 0, 0, false)
	send(ui.ScrollNoPhase, 1, 6, true)
	if shelf.X() != 43 || page.Y() != startY {
		t.Fatalf("horizontal swipe and momentum moved shelf to X=%v and page to Y=%v, want X=43 and Y=%v", shelf.X(), page.Y(), startY)
	}

	send(ui.ScrollBegan, 0, 0, false)
	send(ui.ScrollMoved, -3, -30, false)
	send(ui.ScrollEnded, 0, 0, false)
	if shelf.X() != 43 || page.Y() != startY-30 {
		t.Fatalf("upward swipe moved shelf to X=%v and page to Y=%v, want X=43 and Y=%v", shelf.X(), page.Y(), startY-30)
	}

	startY = page.Y()
	tt.SendScroll(pointer(), ui.ScrollEvent{DY: 12})
	tt.SendScroll(pointer(), ui.ScrollEvent{DX: 3, DY: 18})
	tt.SendScroll(pointer(), ui.ScrollEvent{DX: 6})
	tt.Advance(200 * time.Millisecond)
	if shelf.X() != 43 || page.Y() != startY+30 {
		t.Fatalf("mouse wheel with sideways noise moved shelf to X=%v and page to Y=%v, want X=43 and Y=%v", shelf.X(), page.Y(), startY+30)
	}

	startY = page.Y()
	tt.SendScroll(pointer(), ui.ScrollEvent{DX: 1})
	tt.Advance(200 * time.Millisecond)
	if shelf.X() != 43 || page.Y() != startY {
		t.Fatalf("tiny sideways wheel input moved shelf to X=%v and page to Y=%v", shelf.X(), page.Y())
	}

	tt.SendScroll(pointer(), ui.ScrollEvent{DX: -12, DY: -2})
	tt.Advance(200 * time.Millisecond)
	if shelf.X() != 31 || page.Y() != startY {
		t.Fatalf("sideways mouse wheel moved shelf to X=%v and page to Y=%v, want X=31 and Y=%v", shelf.X(), page.Y(), startY)
	}

	tt.SendScroll(pointer(), ui.ScrollEvent{DY: 12, Mods: ui.Shift})
	tt.Advance(200 * time.Millisecond)
	if shelf.X() != 43 || page.Y() != startY {
		t.Fatalf("Shift+wheel moved shelf to X=%v and page to Y=%v, want X=43 and Y=%v", shelf.X(), page.Y(), startY)
	}
}
