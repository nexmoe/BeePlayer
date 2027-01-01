package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// Surface: real JS source, library scan, native movie menu and file information.
func TestMovieSourceSizes(t *testing.T) {
	t.Run("user compares HLS and direct sizes then chooses a route without losing its own size", func(t *testing.T) {
		// Given one catalog file, an automatic route, two sites and a failed route.
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/auto.m3u8":
				fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=2097152,AVERAGE-BANDWIDTH=1048576\nvod.m3u8\n")
			case "/vod.m3u8":
				fmt.Fprint(w, "#EXTM3U\n#EXTINF:8,\n1.ts\n#EXTINF:8,\n2.ts\n#EXT-X-ENDLIST\n")
			case "/A.m3u8":
				fmt.Fprint(w, "#EXTM3U\n#EXTINF:10,\n1.ts\n#EXTINF:10,\n2.ts\n#EXTINF:10,\n3.ts\n#EXTINF:10,\n4.ts\n#EXT-X-ENDLIST\n")
			case "/1.ts", "/2.ts", "/3.ts", "/4.ts", "/B.mp4":
				size := 1 << 20
				if r.URL.Path == "/B.mp4" {
					size = 5 << 20
				}
				http.ServeContent(w, r, r.URL.Path, time.Time{}, strings.NewReader(strings.Repeat("x", size)))
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()
		const id = "org.example.sizes"
		script := fmt.Sprintf(`beeplayer.vfs.registerProvider({
			id:"sizes",name:"Films",multiInstance:true,scan:false,scrape:false,
			library:{groupMoviesByTitleYear:true,playbackSourceFilter:"site",filters:[{id:"site",label:"Site"}]},
			list:()=>[{path:"film",name:"City",mediaKind:"movie",filters:{site:["A","B","C"]}}],
			stat:path=>({path}),resolveStream:(path,ctx)=>{
				const route = ctx.playbackSource || "auto";
				return {direct:true,url:%q+"/"+route+(route==="B"?".mp4":".m3u8")}
			}
		})`, server.URL)
		dir := t.TempDir()
		installV2(t, dir, id, true, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"127.0.0.1"}}, script)
		a := v2App(t, dir, id)
		src, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, Name: "Movies", PluginID: id})
		checkPluginE2E(t, err)
		_, err = a.ScanSource(t.Context(), src.ID)
		checkPluginE2E(t, err)
		lib := welcomeLibrary{welcomeBridge{app: a}}
		cards := lib.ListMedia(welcome.MediaMovie, false)
		if len(cards) != 1 {
			t.Fatalf("expected one movie, got %d", len(cards))
		}
		w := a.newWelcomeWindow("test")
		tt := ui.NewTester(w.View(), 1360, 920)
		defer tt.Close()
		w.SelectNav(welcome.NavAllMedia)
		tt.Frame()
		w.OpenDetail(cards[0].ID)
		tt.Frame()
		tt.Frame()
		// When opening the selector, the three sizes appear independently of the unavailable site.
		checkPluginE2E(t, tt.Click(i18n.T("welcome.detail.version")))
		if !awaitPluginCondition(3*time.Second, func() bool {
			tt.Frame()
			return tt.HasExactText("≈2.0 MiB") && tt.HasExactText("≈4.0 MiB") && tt.HasExactText("5.0 MiB") && tt.HasExactText(i18n.T("playbackSource.unavailable"))
		}) {
			t.Fatalf("source sizes missing: %v", tt.Texts())
		}
		// Then the file details follow the selection, including an unknown size.
		for _, pair := range [][2]string{{"A", "≈4.0 MiB"}, {"B", "5.0 MiB"}, {"C", ""}} {
			checkPluginE2E(t, tt.Click(pair[0]))
			tt.Frame()
			tt.Frame()
			if pair[1] != "" && !tt.HasText(pair[1]) || pair[1] == "" && tt.HasText("MiB") {
				t.Fatalf("incorrect size for %s: %v", pair[0], tt.Texts())
			}
			checkPluginE2E(t, tt.Click(i18n.T("welcome.detail.version")))
			tt.Frame()
		}
		// A background scan can remove the selected route while details are open.
		// The trigger and footer must both return to the automatic route.
		checkPluginE2E(t, tt.Click("A"))
		tt.Frame()
		item, err := a.LibraryDB.GetMediaItem(t.Context(), cards[0].ID)
		checkPluginE2E(t, err)
		meta := library.DecodeMediaMetadata(item.MetadataJSON)
		for i, f := range meta.PluginLibrary.Filters {
			if f.ID == "site" {
				meta.PluginLibrary.Filters[i].Values = []string{"B", "C"}
			}
		}
		item.MetadataJSON = library.EncodeMediaMetadata(meta)
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(t.Context(), item))
		w.Refresh()
		tt.Frame()
		tt.Frame()
		if !tt.HasExactText(i18n.T("playbackSource.smart")) || !tt.HasText("≈2.0 MiB") || tt.HasText("file:") {
			t.Fatalf("selection after catalog refresh: %v", tt.Texts())
		}
		var played string
		w.OnOpenURL = func(raw string) { played = raw }
		checkPluginE2E(t, tt.Click(i18n.T("welcome.detail.play")))
		detail, ok := lib.GetDetail(cards[0].ID)
		if !ok || played == "" || played != detail.PlayURL {
			t.Fatalf("removed route did not return to automatic playback: %q", played)
		}
	})
}
