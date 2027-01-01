package app

import (
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// Surface: native detail, SQLite, the artwork directory and an HTTP image server.
func TestArtworkAcrossRestart(t *testing.T) {
	t.Run("user sees saved episode stills, cast portraits and title art while other pictures stall after restart", func(t *testing.T) {
		// Given a series with a cached title, cover, background, portrait and fourth episode.
		dir, images := t.TempDir(), t.TempDir()
		for name, fill := range map[string]color.RGBA{
			"cover.png": {210, 10, 10, 255}, "wide.png": {220, 30, 20, 255},
			"lead.png": {10, 20, 240, 255}, "4.png": {10, 230, 20, 255}, "title.png": {230, 10, 210, 255},
		} {
			img := image.NewRGBA(image.Rect(0, 0, 320, 180))
			if name == "wide.png" {
				img = image.NewRGBA(image.Rect(0, 0, 1280, 720))
			}
			draw.Draw(img, img.Bounds(), image.NewUniform(fill), image.Point{}, draw.Src)
			f, err := os.Create(filepath.Join(images, name))
			checkPluginE2E(t, err)
			checkPluginE2E(t, png.Encode(f, img))
			checkPluginE2E(t, f.Close())
		}
		var offline atomic.Bool
		release := make(chan struct{})
		files := http.FileServer(http.Dir(images))
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if offline.Load() {
				select {
				case <-release:
				case <-r.Context().Done():
				}
				return
			}
			files.ServeHTTP(w, r)
		}))
		defer server.Close()
		defer close(release)
		a := newV2App(t, dir)
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.ensureMediaPlatform())
		meta := library.MediaMetadata{LogoURL: server.URL + "/title.png", TMDBLogoChecked: true,
			CastMembers: []library.CastMember{{Name: "Lead", Role: "cast", ProfileURL: server.URL + "/lead.png"}}}
		item := library.MediaItem{ID: "series", Kind: "series", Title: "City", PosterKey: server.URL + "/cover.png",
			BackdropKey: server.URL + "/wide.png", MetadataJSON: library.EncodeMediaMetadata(meta)}
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(t.Context(), item))
		for n := 1; n <= 7; n++ {
			checkPluginE2E(t, a.LibraryDB.PutEpisode(t.Context(), library.Episode{ID: fmt.Sprint(n), SeriesID: item.ID,
				SeasonNum: 1, EpisodeNum: n, StillKey: fmt.Sprintf("%s/%d.png", server.URL, n)}))
		}
		for ref, level := range map[string]library.ArtworkLevel{
			item.PosterKey: library.ArtworkCard, item.BackdropKey: library.ArtworkCard, meta.LogoURL: library.ArtworkOriginal,
			server.URL + "/4.png": library.ArtworkCard, server.URL + "/lead.png": library.ArtworkCard,
		} {
			_, err := a.Library.Artwork.Get(t.Context(), ref, level)
			checkPluginE2E(t, err)
		}
		checkPluginE2E(t, a.Shutdown())
		// Simulate the disk quota evicting the original while the card survives.
		name := fmt.Sprintf("%x", sha256.Sum256([]byte(item.BackdropKey)))
		checkPluginE2E(t, os.Remove(filepath.Join(dir, "artwork", "original", name)))

		// When the user reopens the detail and the other stills cannot finish downloading.
		offline.Store(true)
		reopened := newV2App(t, dir)
		disableV2BuiltinMetadata(t, reopened)
		checkPluginE2E(t, reopened.ensureMediaPlatform())
		w := reopened.newWelcomeWindow("test")
		defer w.Close()
		view := ui.NewTester(w.View(), 1950, 1100)
		defer view.Close()
		w.SelectNav(welcome.NavAllMedia)
		view.Frame()
		w.OpenDetail(item.ID)

		// Then the saved green still, blue portrait and title image render before the network returns.
		var still, portrait color.RGBA
		var logo, backdrop bool
		if !awaitPluginCondition(3*time.Second, func() bool {
			view.Advance(50 * time.Millisecond)
			ep, foundEpisode := view.Find("Episode Thumb S01E04")
			actor, foundActor := view.Find("Cast Member Lead")
			_, logo = view.AccessByRole(ui.RoleImage, item.Title)
			_, backdrop = view.Find("Welcome Crisp Backdrop")
			if !foundEpisode || !foundActor {
				return false
			}
			screen := view.Image()
			still = screen.RGBAAt(int(ep.X+ep.W/3), int(ep.Y+ep.H/3))
			portrait = screen.RGBAAt(int(actor.X+actor.W/2), int(actor.Y+40))
			return still.G > 180 && still.R < 50 && portrait.B > 180 && portrait.R < 50 && logo && backdrop
		}) {
			t.Fatalf("saved images missing on restart: still=%v portrait=%v title=%t backdrop=%t", still, portrait, logo, backdrop)
		}
	})
}

func TestArtworkLoadingFeedback(t *testing.T) {
	t.Run("user sees progress only for pending artwork and keeps readable titles when images fail", func(t *testing.T) {
		// Given scraped artwork URLs and a second actor without a portrait.
		release := make(chan struct{})
		finish := sync.OnceFunc(func() { close(release) })
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
				http.NotFound(w, r)
			case <-r.Context().Done():
			}
		}))
		defer server.Close()
		defer finish()
		a := newV2App(t, t.TempDir())
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.ensureMediaPlatform())
		meta := library.MediaMetadata{LogoURL: server.URL + "/logo", TMDBLogoChecked: true,
			CastMembers: []library.CastMember{{Name: "Lead", ProfileURL: server.URL + "/lead"}, {Name: "Guest"}}}
		item := library.MediaItem{ID: "series", Kind: "series", Title: "City", PosterKey: server.URL + "/poster",
			BackdropKey: server.URL + "/wide", MetadataJSON: library.EncodeMediaMetadata(meta)}
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(t.Context(), item))
		checkPluginE2E(t, a.LibraryDB.PutEpisode(t.Context(), library.Episode{ID: "pilot", SeriesID: item.ID,
			SeasonNum: 1, EpisodeNum: 1, StillKey: server.URL + "/still"}))
		checkPluginE2E(t, a.LibraryDB.PutSource(t.Context(), library.Source{ID: "local", Kind: "local", Name: "Shows", Endpoint: t.TempDir()}))
		checkPluginE2E(t, a.LibraryDB.PutMediaFile(t.Context(), library.MediaFile{ID: "ep1", EpisodeID: "pilot", SourceID: "local", Path: "pilot.mkv", Size: 200}))
		checkPluginE2E(t, a.LibraryDB.PutWatchProgress(t.Context(), library.WatchProgress{MediaKey: "ep1", PositionSec: 260, DurationSec: 3000, LastPlayedAt: time.Now()}))

		// When the user opens the series while the image server is stalled.
		w := a.newWelcomeWindow("test")
		defer w.Close()
		view := ui.NewTester(w.View(), 1280, 1100)
		defer view.Close()
		w.SelectNav(welcome.NavHome)
		waitForPlugin(t, "continue watching", func() bool {
			view.Frame()
			_, ok := view.Find("Continue Thumb " + item.Title)
			return ok
		})
		card, found := view.AccessByRole(ui.RoleButton, "Continue "+item.Title)
		if !found || !card.Busy {
			t.Error("continue watching does not indicate the pending cover")
		}
		w.OpenDetail(item.ID)
		waitForPlugin(t, "series credits", func() bool {
			view.Advance(100 * time.Millisecond)
			_, ok := view.Find("Cast Member Guest")
			return ok
		})
		view.Advance(time.Second)
		progressIn := func(label string) int {
			count := 0
			box, ok := view.Find(label)
			if !ok {
				t.Fatalf("missing %s", label)
			}
			for _, info := range view.AccessAll() {
				if info.Offscreen || info.Role != ui.RoleProgress || info.Name != i18n.T("player.loading") {
					continue
				}
				x, y := info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2
				if x >= box.X && x < box.X+box.W && y >= box.Y && y < box.Y+box.H {
					count++
				}
			}
			return count
		}
		// Then only requested images show progress, including the hero, and failures stop it.
		for label, want := range map[string]int{"Detail Hero Stage": 2, "Cast Member Lead": 1, "Cast Member Guest": 0} {
			if n := progressIn(label); n != want {
				t.Errorf("loading indicators in %s = %d, want %d", label, n, want)
			}
		}
		episodeLoading := func() bool {
			for _, info := range view.AccessAll() {
				if info.Role == ui.RoleButton && strings.HasPrefix(info.Name, "S01E01 ") {
					return info.Busy
				}
			}
			t.Fatal("missing episode button")
			return false
		}
		if !episodeLoading() || !view.HasText(item.Title) {
			t.Fatal("missing episode progress or readable title")
		}
		finish()
		waitForPlugin(t, "failed artwork to settle", func() bool {
			view.Advance(50 * time.Millisecond)
			_, loading := view.Find(i18n.T("player.loading"))
			return !loading && !episodeLoading() && view.HasText(item.Title) && view.HasText("L")
		})
	})
}
