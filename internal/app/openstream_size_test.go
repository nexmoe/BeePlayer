package app

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// Surface: actual OpenStream routes and native version selector.
func TestOpenStreamVersionSizes(t *testing.T) {
	titles := os.Getenv("BEEPLAYER_TEST_SIZE_TITLE")
	if titles == "" {
		t.Skip("set BEEPLAYER_TEST_SIZE_TITLE to multi-site HLS movie titles in the current catalog")
	}
	a := openStreamApp(t)
	p := openStreamSource(t, a, "aggregate", "")
	waitSavedCatalog(t, a, p.ID())
	lib := welcomeLibrary{welcomeBridge{app: a}}
	for title := range strings.SplitSeq(titles, ",") {
		t.Run("user compares size estimates on a remote multi-site title "+title, func(t *testing.T) {
			// Given one catalog movie from the plugin, without local media bytes.
			var itemID string
			for _, hit := range lib.Search(title) {
				if hit.Title == title {
					itemID = hit.ID
					break
				}
			}
			det, ok := lib.GetDetail(itemID)
			if !ok || len(det.Versions) < 3 {
				t.Fatalf("expected automatic and pinned routes for %s", title)
			}
			checkPluginE2E(t, lib.SetScrapeLocked(itemID, true))
			// When opening the native menu.
			w := a.newWelcomeWindow("test")
			tt := ui.NewTester(w.View(), 1260, 790)
			defer tt.Close()
			tt.SetLocale("zh-Hans")
			w.SelectNav(welcome.NavAllMedia)
			tt.Frame()
			w.OpenDetail(itemID)
			tt.Frame()
			tt.Frame()
			checkPluginE2E(t, tt.Click(i18n.In("zh-Hans", "welcome.detail.version")))
			// Then at least two pinned sites are comparable without playback.
			// Real feeds also include expired routes (403/404), shown as unknown.
			var sizes []string
			ready := awaitPluginCondition(22*time.Second, func() bool {
				tt.Frame()
				sizes = nil
				inMenu := false
				for _, s := range tt.Texts() {
					if s == i18n.In("zh-Hans", "welcome.detail.version")+" Menu" {
						inMenu = true
					}
					if inMenu && (strings.HasPrefix(s, "≈") || s == "—") {
						sizes = append(sizes, s)
					}
				}
				return len(sizes) == len(det.Versions)
			})
			t.Logf("%s got sizes %v", title, sizes)
			if out := os.Getenv("BEEPLAYER_TEST_SIZE_CAPTURE"); out != "" {
				for range 24 {
					tt.Frame()
				}
				f, err := os.Create(out + "-" + filepath.Base(title) + ".png")
				checkPluginE2E(t, err)
				checkPluginE2E(t, png.Encode(f, tt.Image()))
				checkPluginE2E(t, f.Close())
			}
			estimated := 0
			for _, size := range sizes {
				if strings.HasPrefix(size, "≈") {
					estimated++
				}
			}
			if !ready || estimated < 3 || sizes[0] == "—" {
				t.Fatalf("missing estimated sizes for %d routes: %v", len(det.Versions), tt.Texts())
			}
		})
	}
}
