// Surface: TV library, native keyboard and six-key remote navigation.
package welcome

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func TestTVLibraryFilters(t *testing.T) {
	for _, width := range []float32{1280, 1920, 3840} {
		t.Run(fmt.Sprintf("user filters movies, returns to the filter button and clears the selection at %.0fp", width*9/16), func(t *testing.T) {
			// Given a library with two genres and several ratings, the poster wall is initially unobstructed.
			resetBigScreenPlatform(t)
			platform.SetBigScreenMode(true)
			tt := libraryFilterFixture(t, "en", width,
				MediaCard{ID: "a", Kind: MediaMovie, Title: "Sunrise", Genres: []string{"Drama"}, Rating: 9.5},
				MediaCard{ID: "b", Kind: MediaMovie, Title: "Sunset", Genres: []string{"Drama"}, Rating: 7.3},
				MediaCard{ID: "c", Kind: MediaMovie, Title: "Moonlight", Genres: []string{"Mystery"}, Rating: 9.1},
			)
			tt.Resize(width, width*9/16)
			tt.Frame()
			if _, ok := tt.Find("Library Filter Panel"); ok {
				t.Fatal("large filter area is open on entry")
			}
			if err := tt.Focus("Library Filter"); err != nil {
				t.Fatalf("cannot find filter action: %v, %v", err, tt.Texts())
			}
			tt.Key(0, ui.KeyEnter)
			if !tt.Focused("Genre All") {
				t.Fatalf("missing initial filter focus: %v", tt.Texts())
			}
			tt.Key(0, ui.KeyLeft)
			if !tt.Focused("Genre All") || !tt.HasExactText("Close filters") {
				t.Fatal("Left at the first option escaped the panel or the Back hint is wrong")
			}
			panel := findUnclipped(t, tt, "Library Filter Panel")
			grid := findUnclipped(t, tt, "Poster Wall Grid")
			if panel.Y+panel.H > grid.Y+1 {
				t.Fatalf("poster grid overlaps the filter panel: panel=%v grid=%v", panel, grid)
			}
			// When selecting a genre, moving to the next row and selecting a score.
			tt.Key(0, ui.KeyRight)
			tt.Key(0, ui.KeyEnter)
			if !tt.Focused("Drama") || !tt.Checked("Drama") || !tt.HasExactText("2 of 3 titles") || tt.HasExactText("Moonlight") {
				t.Fatalf("lost the selected genre or results: %v", tt.Texts())
			}
			toggle := findUnclipped(t, tt, "Library Filter")
			for _, name := range []string{"Reset Filter", "Sort Library"} {
				item := findUnclipped(t, tt, name)
				assertDIPNear(t, name+" vertical alignment", item.Y, toggle.Y, 1)
				assertDIPNear(t, name+" height", item.H, toggle.H, 1)
			}
			tt.Key(0, ui.KeyDown)
			if !tt.Focused("9+") || !tt.Checked("Drama") || tt.Checked("9+") {
				t.Fatalf("focus must be independent of selection: %v", tt.Texts())
			}
			tt.Key(0, ui.KeyEnter)
			if !tt.Focused("9+") || !tt.Checked("9+") || !tt.HasExactText("1 of 3 titles") || !tt.HasExactText("Sunrise") || tt.HasExactText("Sunset") {
				t.Fatalf("lost rating or combined results: %v", tt.Texts())
			}
			// Then Back collapses the rows with the results intact. Reset brings back all titles.
			tt.Key(0, ui.KeyEscape)
			if _, ok := tt.Find("Library Filter Panel"); ok || !tt.Focused("Library Filter") || !tt.HasExactText("1 of 3 titles") {
				t.Fatalf("Back jumped away from filters: %v", tt.Texts())
			}
			tt.Key(0, ui.KeyEnter)
			if !tt.Focused("Drama") || !tt.Checked("9+") {
				t.Fatalf("reopening must focus the current genre and retain rating: %v", tt.Texts())
			}
			tt.Key(0, ui.KeyEscape)
			tt.Key(0, ui.KeyRight)
			if !tt.Focused("Reset Filter") {
				t.Fatalf("missing reset: %v", tt.Texts())
			}
			tt.Key(0, ui.KeyEnter)
			if !tt.Focused("Library Filter") || !tt.HasExactText("Sunset") || !tt.HasExactText("Moonlight") {
				t.Fatalf("reset lost filter focus or results: %v", tt.Texts())
			}
			tt.Key(0, ui.KeyRight)
			if !tt.Focused("Sort Library") {
				t.Fatal("sort should follow the filter button after reset")
			}
			tt.Key(0, ui.KeyEnter)
			if tt.HasExactText("Navigation") || !tt.HasExactText("Back") {
				t.Fatal("the sort popup should have its own Back hint")
			}
			tt.Key(0, ui.KeyDown)
			tt.Key(0, ui.KeyEnter)
			if !tt.Focused("Sort Library") || !tt.HasExactText("Release Year") {
				t.Fatalf("sorting lost focus or did not apply: %v", tt.Texts())
			}
			assertReactiveClean(t, tt)
		})
	}
	t.Run("user can reach the end of a long genre list and keep the selection visible", func(t *testing.T) {
		// Given more choices than one row can show on a handheld.
		resetBigScreenPlatform(t)
		platform.SetBigScreenMode(true)
		var genres []string
		for i := 1; i <= 16; i++ {
			genres = append(genres, fmt.Sprintf("Collection %02d", i))
		}
		tt := libraryFilterFixture(t, "en", 1280, MediaCard{ID: "a", Kind: MediaMovie, Title: "Sunrise", Genres: genres, Rating: 9.5})
		tt.Resize(1280, 720)
		tt.Frame()
		// When moving beyond the first screen and applying the final choice.
		if err := tt.Focus("Library Filter"); err != nil {
			t.Fatal(err)
		}
		tt.Key(0, ui.KeyEnter)
		for _, genre := range genres {
			tt.Key(0, ui.KeyRight)
			if !tt.Focused(genre) {
				t.Fatalf("skipped %s", genre)
			}
		}
		tt.Key(0, ui.KeyEnter)
		// Then that choice remains visible after the results refresh.
		last := genres[len(genres)-1]
		if !tt.Focused(last) || !tt.Checked(last) {
			t.Fatal("lost the last filter after selection")
		}
		r := findButtonUnclipped(t, tt, last)
		assertWithinViewportX(t, last, r, 1280)
		row := findUnclipped(t, tt, "Library Filter Row genre")
		if r.X+r.W > row.X+row.W+1 || r.X < row.X {
			t.Fatalf("last chip clipped after selection: last=%v row=%v", r, row)
		}
		tt.Key(0, ui.KeyEscape)
		tt.Key(0, ui.KeyEnter)
		if !tt.Focused(last) || !tt.Checked(last) {
			t.Fatal("opening with a long selected genre lost focus")
		}
		assertReactiveClean(t, tt)
	})
}
