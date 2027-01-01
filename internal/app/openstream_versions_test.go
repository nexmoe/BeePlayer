package app

import (
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// Exercise the actual detail selector, then resolve its choice through the
// same library file ID that the desktop receives from the window.
func testMovieSelector(t *testing.T, a *Application, det *welcome.MediaDetail, play bool) {
	t.Helper()
	w := a.newWelcomeWindow("test")
	tt := ui.NewTester(w.View(), 1360, 920)
	defer tt.Close()
	w.SelectNav(welcome.NavAllMedia)
	tt.Frame()
	w.OpenDetail(det.ID)
	tt.Frame()
	tt.Frame()
	var picked string
	var picks []string
	w.OnOpenURL = func(raw string) { picked = raw }
	for _, v := range det.Versions {
		checkPluginE2E(t, tt.Click(i18n.T("welcome.detail.version")))
		tt.Frame()
		checkPluginE2E(t, tt.Click(v.Label))
		tt.Frame()
		picked = ""
		checkPluginE2E(t, tt.Click(i18n.T("welcome.detail.play")))
		if picked != v.PlayURL {
			t.Fatalf("selection ignored for %s", v.Label)
		}
		t.Logf("selected %s / %s", det.Title, v.Label)
		picks = append(picks, picked)
		tt.Frame()
	}
	if !play {
		return
	}
	for i, v := range det.Versions {
		if i%2 == 0 {
			target, err := url.Parse(picks[i])
			checkPluginE2E(t, err)
			checkPluginE2E(t, a.playIndexedURL(t.Context(), target))
		} else {
			params, err := json.Marshal(ipc.DesktopParams{ItemID: det.ID, VersionID: v.ID})
			checkPluginE2E(t, err)
			_, err = a.desktopCall(t.Context(), ipc.DevRequest{Method: "library_play", Params: params})
			checkPluginE2E(t, err)
		}
		waitOpenStream(t, a, v.Label, 35*time.Second)
		s := a.Players.Active().Info.Snapshot()
		// Keep playing across segments, so a decoded first frame alone cannot pass.
		if !awaitPluginCondition(35*time.Second, func() bool {
			return a.Players.Active().Info.Snapshot().Position >= s.Position+8
		}) {
			t.Fatalf("%s stalled at %.2fs", v.Label, a.Players.Active().Info.Snapshot().Position)
		}
		t.Logf("%s advanced to %.2fs", v.Label, a.Players.Active().Info.Snapshot().Position)
		if !strings.Contains(s.DisplayTitle(true), det.Title) {
			t.Fatalf("wrong title after switching to %s", v.Label)
		}
	}
}

func TestOpenStreamMovieVersions(t *testing.T) {
	if os.Getenv("BEEPLAYER_TEST_CATALOG") != "1" {
		t.Skip("requires remote catalog")
	}
	a := openStreamApp(t)
	p := openStreamSource(t, a, "aggregate", "")
	waitSavedCatalog(t, a, p.ID())
	lib := welcomeLibrary{welcomeBridge{app: a}}
	for _, title := range []string{"Tears of Steel", "无名火之歃血同盟"} {
		t.Run(title, func(t *testing.T) {
			items := lib.Search(title)
			if len(items) == 0 && title != "Tears of Steel" {
				t.Skip("title rotated out of the remote feed")
			}
			if len(items) != 1 || items[0].Title != title {
				t.Fatalf("got %d search results for %s", len(items), title)
			}
			det, ok := lib.GetDetail(items[0].ID)
			if !ok || len(det.Versions) < 2 {
				t.Fatal("missing alternate versions")
			}
			testMovieSelector(t, a, det, os.Getenv("BEEPLAYER_TEST_REMOTE_PLAYBACK") == "1")
			if os.Getenv("BEEPLAYER_TEST_REMOTE_PLAYBACK") == "1" {
				waitForPlugin(t, "detail enrichment finished", func() bool {
					current, ok := lib.GetDetail(det.ID)
					return ok && current.ScrapeState != welcome.DetailScraping
				})
			}
			after, ok := lib.GetDetail(det.ID)
			if !ok || len(after.Versions) != len(det.Versions) {
				t.Fatal("lost versions after metadata refresh")
			}
			t.Logf("matched=%v, overview=%t, cast=%d, ratings=%d", len(after.ExternalIDs) > 0, after.Overview != "", len(after.Cast), len(after.Ratings))
		})
	}
}
