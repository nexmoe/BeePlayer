package app

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// surface: iPhone movie detail, real VFS plugin, download worker and SQLite
func TestUnifiedDetailDownload(t *testing.T) {
	t.Run("user can download an online movie from its detail menu and see the saved copy", func(t *testing.T) {
		// Given a catalog with a file accessible through HTTP Range, with no indexed files.
		data := pluginE2EWave()
		var unavailable atomic.Bool
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if unavailable.Load() {
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprint(w, "<html>expired</html>")
				return
			}
			w.Header().Set("Content-Type", "audio/wav")
			http.ServeContent(w, r, "film.wav", time.Time{}, bytes.NewReader(data))
		}))
		defer server.Close()
		dir := t.TempDir()
		const plugin = "org.example.menu"
		installV2(t, dir, plugin, true, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"127.0.0.1"}}, fmt.Sprintf(`
 const film={id:"night",mediaKind:"movie",title:"Night Train",year:2016};
 beeplayer.vfs.registerProvider({id:"shelf",name:"Shelf",multiInstance:true,scan:false,scrape:false,
 library:{catalog:{version:1,categories:["movies"]}},
 list:()=>[],stat:path=>({path}),resolveStream:()=>({direct:true,url:%q+"/film.wav"}),
 queryCatalog:()=>({items:[film]}),getCatalogDetail:()=>({card:film,episodes:[{path:"night/main",name:"Night Train"}]})});`, server.URL))
		a := v2App(t, dir, plugin)
		disableV2BuiltinMetadata(t, a)
		checkPluginE2E(t, a.Config.Set(config.KeyDownloadDir, t.TempDir()))
		ctx := t.Context()
		src, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, Name: "Shelf", PluginID: plugin})
		checkPluginE2E(t, err)
		b := welcomeLibrary{welcomeBridge{app: a}}
		page, err := b.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{}, false)
		checkPluginE2E(t, err)
		id := page.Items[0].ID
		_, err = b.CatalogDetail(ctx, id, "", "", false)
		checkPluginE2E(t, err)
		w := a.newWelcomeWindow("test")
		tt := ui.NewTester(w.View(), 402, 874)
		defer tt.Close()
		defer w.Close()
		tt.Frame()
		w.OpenDetail(id)
		tt.Frame()
		tt.Advance(500 * time.Millisecond)
		// When the route turns into an expired sign-in page between probe and selection.
		checkPluginE2E(t, tt.Click(i18n.T("welcome.detail.moreActions")))
		waitForPlugin(t, "initial download action", func() bool { tt.Frame(); return tt.HasExactText(i18n.T("welcome.detail.download")) })
		unavailable.Store(true)
		checkPluginE2E(t, tt.Click(i18n.T("welcome.detail.download")))
		waitForPlugin(t, "expired file feedback", func() bool { tt.Frame(); return tt.HasText(i18n.T("welcome.detail.noDownload")) })
		if tasks := (welcomeDownloads{b.welcomeBridge}).ListTasks(); len(tasks) != 0 {
			t.Fatal("an HTML page was queued as a movie")
		}
		// A new probe must disable the unavailable route even before selection.
		tt.Advance(5 * time.Second)
		checkPluginE2E(t, tt.Click(i18n.T("welcome.detail.moreActions")))
		waitForPlugin(t, "disabled download", func() bool { tt.Frame(); return tt.HasExactText(i18n.T("welcome.detail.noDownload")) })
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		unavailable.Store(false)
		// When the user opens More again and chooses the working download action.
		checkPluginE2E(t, tt.Click(i18n.T("welcome.detail.moreActions")))
		waitForPlugin(t, "downloadable file in the movie menu", func() bool { tt.Frame(); return tt.HasExactText(i18n.T("welcome.detail.download")) })
		checkPluginE2E(t, tt.Click(i18n.T("welcome.detail.download")))
		// Then the finished file is visible on the same detail and has the right identity.
		defer func() {
			if t.Failed() {
				rows, _ := a.LibraryDB.ListDownloads(ctx)
				for _, row := range rows {
					t.Log("task", row.State, row.Error, row.RemotePath, row.DoneBytes)
				}

				if d, ok := b.GetDetail(id); ok {
					t.Log("readback", d.IsOffline, d.IsDownloading, d.OfflineTaskID, d.RemotePath)
				}
			}
		}()
		waitForPlugin(t, "offline movie badge", func() bool { tt.Frame(); _, visible := tt.Find("Detail Offline Badge"); return visible })
		det, ok := b.GetDetail(id)
		if !ok || !det.IsOffline || det.OfflineTaskID == "" || det.IsDownloading {
			t.Fatalf("downloaded copy not attached to movie: %+v", det)
		}
		// Removing this copy should also clear the open detail's badge.
		checkPluginE2E(t, tt.Click(i18n.T("welcome.detail.moreActions")))
		waitForPlugin(t, "remove the saved movie", func() bool { tt.Frame(); return tt.HasExactText(i18n.T("welcome.detail.removeOffline")) })
		checkPluginE2E(t, tt.Click(i18n.T("welcome.detail.removeOffline")))
		waitForPlugin(t, "badge cleared after removal", func() bool {
			tt.Frame()
			_, visible := tt.Find("Detail Offline Badge")
			return !visible && len((welcomeDownloads{b.welcomeBridge}).ListTasks()) == 0
		})
	})
}
