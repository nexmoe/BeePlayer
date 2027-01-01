package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Surface: online details, real JS provider, signed HTTP routes and the native menu's probe interface.
func TestCatalogVersionSizes(t *testing.T) {
	entered, stopped := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("sig") != "temporary" || r.Header.Get("Authorization") != "Bearer test" {
			http.Error(w, "unauthorized", http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/movie/HD.m3u8", "/episode2/HD.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:AVERAGE-BANDWIDTH=800000,RESOLUTION=1920x1080\nvideo.m3u8?sig=temporary\n")
		case "/movie/video.m3u8", "/episode2/video.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXTINF:10,\n1.ts?sig=temporary\n#EXT-X-ENDLIST\n")
		case "/movie/SD.mp4", "/episode2/SD.mp4":
			w.Header().Set("Content-Length", "600000")
			if r.Method == http.MethodGet {
				w.Header().Set("Content-Type", "video/mp4")
				fmt.Fprint(w, strings.Repeat("x", 600000))
			}
		case "/movie/1.ts", "/episode2/1.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			fmt.Fprint(w, strings.Repeat("x", 128<<10))
		case "/episode2/Slow.m3u8":
			close(entered)
			<-r.Context().Done()
			close(stopped)
		default:
			t.Errorf("unexpected route for current selection: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	dir := t.TempDir()
	const id = "org.example.catalog-sizes"
	installV2(t, dir, id, true, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"127.0.0.1"}}, fmt.Sprintf(`
	const card = id => ({id, title:id, mediaKind:id})
	const entry = (path,n) => ({path, name:path, season:1, episode:n, sources:["HD","SD","Slow"]})
	beeplayer.vfs.registerProvider({
		id:"films", name:"Films", multiInstance:true, scan:false, scrape:false,
		library:{catalog:{version:1,categories:["movies","series"]},playbackSourceFilter:"route",filters:[{id:"route",label:"Route"}]},
		queryCatalog:()=>({items:[card("movie"),card("series")]}),
		getCatalogDetail:r=>({card:card(r.id),episodes:r.id==="movie"?[entry("movie",1)]:[entry("episode1",1),entry("episode2",2)]}),
		list:()=>[], stat:path=>({path}), resolveStream:(path,c)=>{
			const route=c.playbackSource||"HD"
			return {direct:true,sourceLabel:route,url:%q+"/"+path+"/"+route+(route==="SD"?".mp4":".m3u8")+"?sig=temporary",headers:{Authorization:"Bearer test"}}
		}
	})`, server.URL))
	a := v2App(t, dir, id)
	lib := welcomeLibrary{welcomeBridge{app: a}}
	src, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, Name: "Films", PluginID: id})
	checkPluginE2E(t, err)
	page, err := lib.CatalogPage(t.Context(), src.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	if len(page.Items) != 2 {
		t.Fatalf("expected two catalog titles, got %d", len(page.Items))
	}
	for _, card := range page.Items {
		t.Run("user compares automatic and pinned routes on a "+string(card.Kind), func(t *testing.T) {
			// Given a movie or the second episode, without a library scan.
			d, err := lib.CatalogDetail(t.Context(), card.ID, "", "", false)
			checkPluginE2E(t, err)
			detail := d.Detail
			versions, play, path := detail.Versions, detail.PlayURL, detail.RemotePath
			if card.Kind == welcome.MediaSeries {
				ep := detail.Seasons[0].Episodes[1]
				versions, play, path = ep.Versions, ep.PlayURL, ep.RemotePath
			}
			// When opening the selector, a stale route must not reach the network.
			auto := welcome.MediaVersion{ID: "automatic", PlayURL: play, Path: path, SourceID: src.ID, SourceKind: welcome.SourcePlugin}
			preview := make(chan string, 1)
			lib.PreviewSmartSource(t.Context(), auto, func(label string) { preview <- label })
			select {
			case label := <-preview:
				if label != "HD" {
					t.Fatalf("smart preview chose %q, want HD", label)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("smart preview did not finish")
			}
			stale := auto
			stale.ID, stale.PlayURL = "stale", play+"&route=Retired"
			pending := []welcome.MediaVersion{auto, versions[0], versions[1], stale}
			type result struct {
				id      string
				size    vfs.StreamSize
				network vfs.StreamNetworkSample
			}
			results := make(chan result, len(pending))
			lib.ProbeVersionDetails(t.Context(), pending, func(id string, size vfs.StreamSize, network vfs.StreamNetworkSample) {
				results <- result{id, size, network}
			})
			// Then each valid route has its own size and no playback is recorded.
			got := make(map[string]vfs.StreamSize)
			measured := make(map[string]vfs.StreamNetworkSample)
			for range pending {
				select {
				case r := <-results:
					got[r.id] = r.size
					measured[r.id] = r.network
				case <-time.After(3 * time.Second):
					t.Fatal("route comparison did not finish")
				}
			}
			hd := vfs.StreamSize{Bytes: 1_000_000, Estimated: true, Resolution: "1080p"}
			if len(got) != 4 || got[auto.ID] != hd || got[versions[0].ID] != hd ||
				got[versions[1].ID] != (vfs.StreamSize{Bytes: 600_000}) || got[stale.ID] != (vfs.StreamSize{}) {
				t.Fatalf("wrong route sizes: %+v", got)
			}
			for _, version := range versions[:2] {
				sample := measured[version.ID]
				if sample.TTFBMillis <= 0 || sample.BytesPerSecond <= 0 {
					t.Fatalf("missing network measurements for %s: %+v", version.Label, sample)
				}
			}
			if measured[auto.ID] != measured[versions[0].ID] || measured[stale.ID] != (vfs.StreamNetworkSample{}) {
				t.Fatalf("network measurements did not share the same route or accepted a stale route: %+v", measured)
			}
			records, err := a.LibraryDB.PersonalCatalog(t.Context())
			checkPluginE2E(t, err)
			if len(records.Plays) != 0 || len(a.Players.ListPlayerLabels()) != 0 {
				t.Fatal("probing started playback")
			}
		})
	}
	t.Run("user leaves details while a route is loading", func(t *testing.T) {
		// Given a slow media server.
		d, err := lib.CatalogDetail(t.Context(), page.Items[1].ID, "", "", false)
		checkPluginE2E(t, err)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		// When closing the view after the request starts.
		routes := d.Detail.Seasons[0].Episodes[1].Versions
		// Two options share a slow origin. The unrelated fast one must still finish.
		duplicate := routes[2]
		duplicate.ID = "another option"
		fast := make(chan int64, 1)
		lib.ProbeVersionSizes(ctx, []welcome.MediaVersion{routes[2], duplicate, routes[1]}, func(id string, size vfs.StreamSize) {
			if id == routes[1].ID {
				fast <- size.Bytes
			}
		})
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("slow route did not start")
		}
		select {
		case n := <-fast:
			if n != 600000 {
				t.Fatalf("wrong size on independent route: %d", n)
			}
		case <-time.After(time.Second):
			t.Fatal("duplicate slow route blocked another source")
		}
		cancel()
		// Then the transfer stops without waiting for the network deadline.
		select {
		case <-stopped:
		case <-time.After(time.Second):
			t.Fatal("media transfer remained active after closing details")
		}
	})
}
