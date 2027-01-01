package app

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Surface: OpenStream, native detail view, SQLite and live metadata providers.
func TestOpenStreamEpisodeArtwork(t *testing.T) {
	if os.Getenv("BEEPLAYER_TEST_CATALOG") != "1" {
		t.Skip("requires remote metadata providers")
	}
	t.Run("user opens an already matched anime and sees progress and separate episode images across broadcast years", func(t *testing.T) {
		// Given a single-season subscription that already has Bangumi descriptions but no stills.
		a := openStreamApp(t)
		ctx := t.Context()
		checkPluginE2E(t, a.ensureMediaPlatform())
		var provider string
		for key, schema := range a.libraryProviders() {
			if strings.HasPrefix(key, openStreamID+"/") && schema.ScrapeOnOpen {
				provider = key
			}
		}
		if provider == "" {
			t.Fatal("OpenStream source unavailable")
		}
		meta := library.MediaMetadata{PluginLibrary: &vfs.PluginClassification{Provider: provider, Name: "OpenStream"}}
		item := library.MediaItem{ID: "conan", Kind: "series", Title: "名侦探柯南", LocalTitle: true, Year: 1996, ExternalIDsJSON: `{"bangumi":"899","douban":"1463371"}`, MetadataJSON: library.EncodeMediaMetadata(meta)}
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, item))
		for n, date := range map[int]string{1: "1996-01-08", 2: "1996-01-15", 43: "1997-01-13", 1100: ""} {
			checkPluginE2E(t, a.LibraryDB.PutEpisode(ctx, library.Episode{ID: fmt.Sprint(n), SeriesID: item.ID, SeasonNum: 1, EpisodeNum: n, Title: fmt.Sprintf("第%02d集", n), AirDate: date}))
		}
		// When the user opens the series again.
		w := a.newWelcomeWindow("test")
		tt := ui.NewTester(w.View(), 1360, 920)
		defer tt.Close()
		w.SelectNav(welcome.NavAllMedia)
		tt.Frame()
		w.OpenDetail(item.ID)
		tt.Frame()
		tt.Frame()
		// Then the ongoing search is visible and the library receives four different stills.
		if !tt.HasText(i18n.T("welcome.detail.scraping")) {
			t.Fatal("no visible metadata progress")
		}
		lib := welcomeLibrary{welcomeBridge{app: a}}
		want := i18n.Tf("welcome.detail.episodeArtwork", map[string]any{"found": 4, "total": 4})
		if !awaitPluginCondition(80*time.Second, func() bool {
			tt.Frame()
			return tt.HasText(want) && !tt.HasText(i18n.T("welcome.detail.scraping"))
		}) {
			t.Fatal("missing final episode artwork count")
		}
		det, ok := lib.GetDetail(item.ID)
		if !ok || len(det.Seasons) != 1 || len(det.Seasons[0].Episodes) != 4 {
			t.Fatal("enrichment changed the subscription's numbering")
		}
		seen := map[string]bool{}
		for _, ep := range det.Seasons[0].Episodes {
			if ep.StillKey == "" || seen[ep.StillKey] {
				t.Fatalf("missing or repeated still for episode %d", ep.EpisodeNum)
			}
			seen[ep.StillKey] = true
			bmp, ok := a.loadWelcomeArtwork(ctx, ep.StillKey)
			if !ok || bmp == nil {
				t.Fatalf("cannot decode episode %d", ep.EpisodeNum)
			}
			width, height := bmp.Size()
			t.Logf("episode %d aired %s, decoded %d x %d", ep.EpisodeNum, ep.AirDate, width, height)
		}
	})
}
