// Surface: native detail view, SQLite library and artwork loading.
package app

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/apptest"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func TestDetailMedia(t *testing.T) {
	t.Run("user enlarges the selected still, browses the gallery and returns to the series", func(t *testing.T) {
		// Given two distinct episode stills and one unavailable image in the same season.
		dir := t.TempDir()
		for i, fill := range []color.RGBA{{230, 12, 12, 255}, {8, 230, 12, 255}} {
			img := image.NewRGBA(image.Rect(0, 0, 960, 540))
			draw.Draw(img, img.Bounds(), image.NewUniform(fill), image.Point{}, draw.Src)
			file, err := os.Create(filepath.Join(dir, fmt.Sprintf("%d.png", i)))
			checkPluginE2E(t, err)
			checkPluginE2E(t, png.Encode(file, img))
			checkPluginE2E(t, file.Close())
		}
		server := httptest.NewServer(http.FileServer(http.Dir(dir)))
		defer server.Close()
		a := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.ensureMediaPlatform())
		ctx := t.Context()
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, library.MediaItem{ID: "city", Kind: "series", Title: "City Lights"}))
		for i := range 3 {
			checkPluginE2E(t, a.LibraryDB.PutEpisode(ctx, library.Episode{ID: fmt.Sprint(i), SeriesID: "city", SeasonNum: 1, EpisodeNum: i + 1, StillKey: fmt.Sprintf("%s/%d.png", server.URL, i)}))
		}
		w := a.newWelcomeWindow("test")
		defer w.Close()
		view := ui.NewTester(w.View(), 1320, 1280)
		defer view.Close()
		w.SelectNav(welcome.NavSources)
		w.OpenDetail("city")
		view.Advance(time.Second)
		// When opening the second thumbnail, then using the keyboard to browse.
		checkPluginE2E(t, view.Click("Still 2"))
		checkImage := func(position string, green bool) {
			t.Helper()
			waitForPlugin(t, "large still "+position, func() bool {
				view.Advance(50 * time.Millisecond)
				if !view.HasExactText(position) {
					return false
				}
				img := view.Image()
				for _, x := range []int{320, 980} {
					c := img.RGBAAt(x, 640)
					if green && (c.G < 180 || c.R > 50) || !green && (c.R < 180 || c.G > 50) {
						return false
					}
				}
				return true
			})
		}
		// Then the correct image fills the preview, including after a failed load, and Escape closes just the gallery.
		checkImage("2 / 3", true)
		view.Key(0, ui.KeyLeft)
		checkImage("1 / 3", false)
		view.Key(0, ui.KeyLeft)
		waitForPlugin(t, "missing image message", func() bool {
			view.Frame()
			return view.HasExactText("3 / 3") && view.HasText(i18n.T("osc.preview.unavailable"))
		})
		view.Key(0, ui.KeyRight)
		checkImage("1 / 3", false)
		view.Key(0, ui.KeyEscape)
		view.Advance(time.Second)
		if view.HasExactText("1 / 3") || !view.HasText("City Lights") || w.HasModalOverlay() {
			t.Fatal("closing the preview should leave the original detail open")
		}
	})

	t.Run("user opens a similar movie and returns to the original detail", func(t *testing.T) {
		// Given a library with another edition, two relevant films and an unrelated title.
		a := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.ensureMediaPlatform())
		ctx := t.Context()
		checkPluginE2E(t, a.LibraryDB.PutSource(ctx, library.Source{ID: "films", Kind: "local", Name: "Films", Endpoint: t.TempDir()}))
		for _, film := range []struct {
			id, title, tmdb string
			genres          []string
		}{
			{"city", "City Lights", "1", []string{"Drama", "Mystery"}},
			{"cut", "City Director Cut", "1", []string{"Drama", "Mystery"}},
			{"beach", "Sunny Beach", "2", []string{"Comedy"}},
			{"ocean", "Blue Ocean", "3", []string{"Drama"}},
			{"river", "Dark River", "4", []string{"Drama", "Mystery"}},
		} {
			checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, library.MediaItem{
				ID: film.id, Kind: "movie", Title: film.title, Overview: "Story of " + film.title, Year: 2024,
				ExternalIDsJSON: fmt.Sprintf(`{"tmdb":%q}`, film.tmdb), MetadataJSON: library.EncodeMediaMetadata(library.MediaMetadata{Genres: film.genres}),
			}))
			checkPluginE2E(t, a.LibraryDB.PutMediaFile(ctx, library.MediaFile{ID: "file-" + film.id, ItemID: film.id, SourceID: "films", Path: film.id + ".mkv", Size: 1024}))
		}
		w := a.newWelcomeWindow("test")
		defer w.Close()
		view := ui.NewTester(w.View(), 1320, 1200)
		defer view.Close()
		w.SelectNav(welcome.NavSources)
		w.OpenDetail("city")
		view.Advance(time.Second)
		// When browsing recommendations, the closest match should be first.
		first, ok1 := view.Find("Dark River")
		second, ok2 := view.Find("Blue Ocean")
		if !ok1 || !ok2 || first.X >= second.X || view.HasText("Sunny Beach") || view.HasText("City Director Cut") {
			t.Fatalf("unexpected recommendations: %v", view.Texts())
		}
		checkPluginE2E(t, view.Click("Dark River"))
		view.Advance(time.Second)
		// Then opening a recommendation shows its full detail and Back retraces the journey.
		if !view.HasText("Story of Dark River") {
			t.Fatalf("wrong movie: %v", view.Texts())
		}
		view.Key(0, ui.KeyEscape)
		view.Advance(time.Second)
		if !view.HasText("Story of City Lights") {
			t.Fatalf("did not return to the original movie: %v", view.Texts())
		}
		view.Key(0, ui.KeyEscape)
		view.Advance(time.Second)
		if _, ok := view.Find("Media Detail View"); ok {
			t.Fatal("expected the source browser after the second Back")
		}
	})

	t.Run("user discovers another video by the same creator without genre metadata", func(t *testing.T) {
		// Given three local videos, two of which have the same creator.
		a := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.ensureMediaPlatform())
		ctx := t.Context()
		checkPluginE2E(t, a.LibraryDB.PutSource(ctx, library.Source{ID: "clips", Kind: "local", Name: "Clips", Endpoint: t.TempDir()}))
		for _, clip := range []library.MediaItem{
			{ID: "day", Kind: "video", Title: "Day walk", Creator: "Sky", Overview: "A walk in daylight"},
			{ID: "night", Kind: "video", Title: "Night walk", Creator: "Sky", Overview: "A walk after dark"},
			{ID: "sea", Kind: "video", Title: "Seashore", Creator: "Alex"},
		} {
			checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, clip))
			checkPluginE2E(t, a.LibraryDB.PutMediaFile(ctx, library.MediaFile{ID: "file-" + clip.ID, ItemID: clip.ID, SourceID: "clips", Path: clip.ID + ".mp4", Size: 1024}))
		}
		w := a.newWelcomeWindow("test")
		defer w.Close()
		view := ui.NewTester(w.View(), 390, 1200)
		defer view.Close()
		w.SelectNav(welcome.NavSources)
		w.OpenDetail("day")
		view.Advance(time.Second)
		// When following the creator's recommendation from a narrow screen.
		if view.HasText("Seashore") {
			t.Fatal("unrelated creator suggested")
		}
		checkPluginE2E(t, view.Click("Night walk"))
		view.Advance(time.Second)
		// Then the wide video card leads to the right detail and Back returns to the original.
		if !view.HasText("A walk after dark") || !w.NavigateBack() {
			t.Fatal("could not navigate to the second video and back")
		}
		view.Advance(time.Second)
		if !view.HasText("A walk in daylight") {
			t.Fatal("did not return to the original video")
		}
	})
}

// MyGo's test desktop owns the process-wide Shell.OpenExternal handler.
func TestDetailReviewsDesktop(t *testing.T) {
	if os.Getenv(storageDesktopTest) != "1" {
		exe, err := os.Executable()
		checkPluginE2E(t, err)
		ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestDetailReviewsDesktop$", "-test.v")
		home := t.TempDir()
		cmd.Env = append(os.Environ(), storageDesktopTest+"=1", "APPDATA="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME="+home)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("desktop: %v\n%s", err, out)
		}
		return
	}
	t.Run("user reads short comments and film reviews and follows a review to its source", func(t *testing.T) {
		// Given a matched movie with public comments, a review excerpt and a duplicate entry.
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v2/movie/7/interests":
				fmt.Fprint(w, `{"interests":[{"id":"31","user":{"name":"Rui"},"comment":"Light on the water","rating":{"value":4,"max":5},"create_time":"2025-05-21 12:30:00"},{"id":"32","comment":"  "}]}`)
			case "/api/v2/movie/7/reviews":
				fmt.Fprint(w, `{"reviews":[{"id":"88","user":{"name":"Sam"},"title":"A journey home","abstract":"A city in the rain","url":"https://example.org/other"},{"id":"88","title":"Duplicate","abstract":"Repeated entry"}]}`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()
		a := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.ensureMediaPlatform())
		p, err := library.NewDouban(library.DoubanOptions{BaseURL: server.URL, MinInterval: time.Millisecond})
		checkPluginE2E(t, err)
		checkPluginE2E(t, a.Library.Scrapers.RegisterProvider(p))
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(t.Context(), library.MediaItem{ID: "movie", Kind: "movie", Title: "City Lights", ScrapeLocked: true, ExternalIDsJSON: `{"douban":"7"}`}))
		w := a.newWelcomeWindow("test")
		defer w.Close()
		view := ui.NewTester(w.View(), 1320, 1360)
		defer view.Close()
		w.SelectNav(welcome.NavSources)
		w.OpenDetail("movie")
		// When reading both review sections and opening the longer review.
		waitForPlugin(t, "comments and reviews", func() bool {
			view.Advance(100 * time.Millisecond)
			return view.HasText("Light on the water") && view.HasText("A journey home")
		})
		if writes := view.OwnedWrites(); len(writes) != 0 {
			t.Fatalf("review rendering mutated the page: %v", writes)
		}
		if !view.HasText("Rui") || !view.HasText("4/5") || !view.HasText("2025-05-21") || view.HasText("Repeated entry") {
			t.Fatalf("incorrect comment attribution or duplicate review: %v", view.Texts())
		}
		checkPluginE2E(t, view.Click("A journey home"))
		view.Advance(time.Second)
		// Then the reader shows the author and excerpt, links to the verified review ID and closes back to the film.
		if !w.HasModalOverlay() || !view.HasText("A city in the rain") || !view.HasText("Sam") {
			t.Fatal("review reader did not open")
		}
		checkPluginE2E(t, view.Click(i18n.T("welcome.detail.readOriginal")))
		waitForPlugin(t, "review URL", func() bool {
			return slices.Equal(apptest.OpenedURLs(), []string{"https://movie.douban.com/review/88/"})
		})
		view.Key(0, ui.KeyEscape)
		view.Advance(time.Second)
		if w.HasModalOverlay() || !view.HasText("City Lights") {
			t.Fatal("close should return to the film")
		}
	})
}

func TestDetailReviewRecovery(t *testing.T) {
	t.Run("user retries a failed review request without losing access to the film", func(t *testing.T) {
		// Given a series with TMDB reviews temporarily unavailable.
		var offline atomic.Bool
		offline.Store(true)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/tv/8/reviews" {
				http.NotFound(w, r)
				return
			}
			if offline.Load() {
				http.Error(w, "temporary outage", http.StatusServiceUnavailable)
				return
			}
			fmt.Fprint(w, `{"id":8,"results":[{"id":"650ce366bc9edc00ad5b2269","author":"Robin","author_details":{"rating":8},"created_at":"2024-03-11T18:00:00Z","content":"A new beginning."}]}`)
		}))
		defer server.Close()
		a := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.ensureMediaPlatform())
		p, err := library.NewTMDB(library.TMDBOptions{BaseURL: server.URL, APIKey: "test"})
		checkPluginE2E(t, err)
		checkPluginE2E(t, a.Library.Scrapers.RegisterProvider(p))
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(t.Context(), library.MediaItem{ID: "tv", Kind: "series", Title: "North", ScrapeLocked: true, ExternalIDsJSON: `{"tmdb":"8"}`}))
		w := a.newWelcomeWindow("test")
		defer w.Close()
		view := ui.NewTester(w.View(), 390, 980)
		defer view.Close()
		w.SelectNav(welcome.NavSources)
		w.OpenDetail("tv")
		waitForPlugin(t, "retry on review failure", func() bool {
			view.Advance(100 * time.Millisecond)
			return view.HasText("North") && view.HasText(i18n.T("welcome.detail.reviewFailed"))
		})
		// When the service recovers and the user retries.
		offline.Store(false)
		checkPluginE2E(t, view.Click(i18n.T("common.retry")))
		// Then the narrow view shows the review and clears the error.
		waitForPlugin(t, "recovered review", func() bool {
			view.Frame()
			return view.HasText("A new beginning.") && view.HasText("Robin") && view.HasText("8/10") && !view.HasText(i18n.T("welcome.detail.reviewFailed"))
		})
	})
}

func TestDetailMovieStills(t *testing.T) {
	t.Run("user browses saved movie stills and never sees them after correcting the match", func(t *testing.T) {
		// Given multiple photos in a TMDB result, including duplicates and malformed image paths.
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/movie/7":
				fmt.Fprint(w, `{"id":7,"title":"City Lights","images":{"backdrops":[{"file_path":"/street.png"},{"file_path":"/street.png"},{"file_path":"/../bad.png"},{"file_path":"/sky.png"}]}}`)
			case "/movie/8":
				fmt.Fprint(w, `{"id":8,"title":"Valley","images":{"backdrops":[{"file_path":"/forest.png"}]}}`)
			case "/original/sky.png", "/original/street.png", "/original/forest.png":
				w.Header().Set("Content-Type", "image/png")
				_ = png.Encode(w, testTitleLogo())
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()
		a := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.ensureMediaPlatform())
		p, err := library.NewTMDB(library.TMDBOptions{BaseURL: server.URL, ImageBaseURL: server.URL, APIKey: "test"})
		checkPluginE2E(t, err)
		checkPluginE2E(t, a.Library.Scrapers.RegisterProvider(p))
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(t.Context(), library.MediaItem{ID: "film", Kind: "movie", Title: "City Lights"}))
		b := welcomeLibrary{welcomeBridge{app: a}}
		checkPluginE2E(t, b.ApplyRematch(t.Context(), "film", "tmdb", "7", true))
		// When the movie is opened after saving the match.
		w := a.newWelcomeWindow("test")
		defer w.Close()
		view := ui.NewTester(w.View(), 1280, 1060)
		defer view.Close()
		w.SelectNav(welcome.NavSources)
		w.OpenDetail("film")
		view.Advance(time.Second)
		// Then the gallery has exactly the two real photos and the second can be enlarged.
		checkPluginE2E(t, view.Click("Still 2"))
		view.Frame()
		if !view.HasExactText("2 / 2") {
			t.Fatal("expected two unique stills")
		}
		checkPluginE2E(t, view.Click(i18n.T("common.close")))
		view.Frame()
		w.PopDetail()
		view.Advance(time.Second)
		// When matching a different film the previous gallery must be replaced.
		checkPluginE2E(t, b.ApplyRematch(t.Context(), "film", "tmdb", "8", true))
		w.OpenDetail("film")
		view.Advance(time.Second)
		// Then a single photo opens without any paging controls.
		if _, ok := view.Find("Still 2"); ok || !view.HasText("Valley") {
			t.Fatalf("old movie stills survived correction: %v", view.Texts())
		}
		checkPluginE2E(t, view.Click("Still 1"))
		view.Frame()
		if _, ok := view.Find(i18n.T("welcome.detail.nextStill")); ok || !w.HasModalOverlay() {
			t.Fatal("expected a single large still")
		}
	})
}

func TestDetailSeasonComments(t *testing.T) {
	t.Run("user switches seasons without carrying over comments or episode images", func(t *testing.T) {
		// Given distinct Douban IDs for two seasons. Only the first has a still.
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v2/tv/101/interests":
				fmt.Fprint(w, `{"interests":[{"id":"1","comment":"The first winter","user":{"name":"Leaf"}}]}`)
			case "/api/v2/tv/102/interests":
				fmt.Fprint(w, `{"interests":[{"id":"2","comment":"The final summer","user":{"name":"Rain"},"is_spoiler":true}]}`)
			case "/api/v2/tv/101/reviews", "/api/v2/tv/102/reviews":
				fmt.Fprint(w, `{"reviews":[]}`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()
		a := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.ensureMediaPlatform())
		p, err := library.NewDouban(library.DoubanOptions{BaseURL: server.URL, MinInterval: time.Millisecond})
		checkPluginE2E(t, err)
		checkPluginE2E(t, a.Library.Scrapers.RegisterProvider(p))
		meta := library.MediaMetadata{Seasons: map[int]library.SeasonMetadata{1: {ExternalIDs: map[string]string{"douban": "101"}}, 2: {ExternalIDs: map[string]string{"douban": "102"}}}}
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(t.Context(), library.MediaItem{ID: "tv", Kind: "series", Title: "Seasons", ScrapeLocked: true, MetadataJSON: library.EncodeMediaMetadata(meta)}))
		for i, key := range []string{server.URL + "/still.png", ""} {
			checkPluginE2E(t, a.LibraryDB.PutEpisode(t.Context(), library.Episode{ID: fmt.Sprint(i), SeriesID: "tv", SeasonNum: i + 1, EpisodeNum: 1, StillKey: key}))
		}
		w := a.newWelcomeWindow("test")
		defer w.Close()
		view := ui.NewTester(w.View(), 1280, 1400)
		defer view.Close()
		w.SelectNav(welcome.NavSources)
		w.OpenDetail("tv")
		waitForPlugin(t, "first season comments", func() bool { view.Advance(100 * time.Millisecond); return view.HasText("The first winter") })
		// When switching to the second season, only its spoiler warning should be visible.
		checkPluginE2E(t, view.Click(i18n.Tf("welcome.detail.seasonNum", map[string]any{"num": 2})))
		waitForPlugin(t, "second season author", func() bool { view.Advance(100 * time.Millisecond); return view.HasText("Rain") })
		// Then there are no first-season comments or images, and opening the spoiler reveals its text.
		if _, exists := view.Find("Still 1"); exists || view.HasText("The first winter") || view.HasText("The final summer") || !view.HasText(i18n.T("welcome.detail.reviewSpoiler")) {
			t.Fatalf("stale gallery or unhidden spoiler: %v", view.Texts())
		}
		checkPluginE2E(t, view.Click("Rain"))
		view.Advance(time.Second)
		if !view.HasText("The final summer") {
			t.Fatal("spoiler did not open")
		}
		if !w.NavigateBack() {
			t.Fatal("Back did not dismiss the comment")
		}
		view.Advance(time.Second)
		if !view.HasText("Rain") || view.HasText("The final summer") {
			t.Fatal("did not return to the same season")
		}
	})
}
