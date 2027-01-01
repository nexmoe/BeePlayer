package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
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
			hd := vfs.StreamSize{Bytes: 1_000_000, Estimated: true, Resolution: "1080p", DurationSeconds: 10}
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

// A catalog may advertise more sites than its automatic resolver returns.
// Exercise the JS provider, detail menu and the actual startup resolver together.
func TestCatalogSmartMenuAndStartup(t *testing.T) {
	t.Run("user waits for all measurements before pressing play", func(t *testing.T) { checkCatalogStartup(t, false) })
	t.Run("user presses play before the first measurement completes", func(t *testing.T) { checkCatalogStartup(t, true) })
}

func TestCatalogSnapshotImmediatePlayback(t *testing.T) {
	// The detail service can fail while the resolver still knows two sites.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "video.mp4", time.Time{}, bytes.NewReader(make([]byte, 128<<10)))
	}))
	defer server.Close()
	dir := t.TempDir()
	const id = "org.example.snapshot-start"
	installV2(t, dir, id, true, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"127.0.0.1"}}, fmt.Sprintf(`
	const card={id:"show",title:"Show",mediaKind:"series"}
	const site=name=>({direct:true,sourceLabel:name,sourceGroup:"967",url:%q+"/"+name+".mp4"})
	globalThis.details=0
	beeplayer.vfs.registerProvider({
		id:"shows",name:"Test catalog",scan:false,scrape:false,
		library:{catalog:{version:1,categories:["series"]},playbackSourceFilter:"site",filters:[{id:"site",label:"Site"}]},
		queryCatalog:()=>({items:[card]}),
		getCatalogDetail:()=>{
			details++
			if(details===2) throw Error("temporarily offline")
			return {card,episodes:[{path:"show/967",name:"967",season:1,episode:967,sources:["North","South"]}]}
		},
		list:()=>[],stat:path=>({path}),
		resolveStream:(path,c)=>c.playbackSource?site(c.playbackSource):
			{...site("North"),alternatives:c.playbackAlternatives?[site("South")]:[]}
	})`, server.URL))
	a := v2App(t, dir, id)
	disableV2BuiltinMetadata(t, a)
	ctx := t.Context()
	b := welcomeLibrary{welcomeBridge{app: a}}
	src, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: id, ProviderKey: "shows"})
	checkPluginE2E(t, err)
	page, err := b.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	card := page.Items[0]
	_, err = b.CatalogDetail(ctx, card.ID, "", "", false)
	checkPluginE2E(t, err)
	a.media.catalog.clear()
	b.RestoreCatalogHeader(card)
	d, ok := b.CachedCatalogDetail(ctx, card.ID, 0, "")
	if !ok {
		t.Fatal("expected a disk snapshot")
	}
	// When pressing play immediately, a failed site lookup must not
	// prevent the player from offering the two resolved sites.
	u, err := url.Parse(d.Detail.Seasons[0].Episodes[0].PlayURL)
	checkPluginE2E(t, err)
	start, err := a.catalogPlaybackContext(ctx, u)
	checkPluginE2E(t, err)
	session := start.Value(catalogSessionKey{}).(*catalogPlaybackSession)
	ep := start.Value(catalogPlaybackKey{}).(*library.CatalogPlayback).Episode
	media, err := session.resolve(ctx, a, ep, "")
	checkPluginE2E(t, err)
	defer media.Close()
	count, err := a.Plugins.GlobalInstance(id).Eval("details")
	checkPluginE2E(t, err)
	if len(ep.Sources) != 0 || !media.Routes.HasChoices() || count != int64(2) {
		t.Fatalf("missing resolver fallback: sites=%v menu=%t calls=%v", ep.Sources, media.Routes.HasChoices(), count)
	}
	assertSnapshotSiteSwitch(t, a, session, ep)
}

func TestCatalogHomeResumeRestoresSmartChoices(t *testing.T) {
	// Given a cached series whose cold resolver knows only one site, the
	// provider's detail has another site that is actually playable.
	var south atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/South.mp4" {
			http.NotFound(w, r)
			return
		}
		south.Add(1)
		http.ServeContent(w, r, "video.mp4", time.Time{}, bytes.NewReader(make([]byte, 128<<10)))
	}))
	defer server.Close()
	dir := t.TempDir()
	const id = "org.example.snapshot-start"
	installV2(t, dir, id, true, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"127.0.0.1"}}, fmt.Sprintf(`
	const card={id:"show",title:"Show",mediaKind:"series"}
	const site=name=>({direct:true,sourceLabel:name,sourceGroup:"967",url:%q+"/"+name+".mp4"})
	globalThis.details=0
	beeplayer.vfs.registerProvider({
		id:"shows",name:"Test catalog",scan:false,scrape:false,
		library:{catalog:{version:1,categories:["series"]},playbackSourceFilter:"site",filters:[{id:"site",label:"Site"}]},
		queryCatalog:()=>({items:[card]}),
		getCatalogDetail:()=>{
			details++
			return {card,episodes:[{path:"show/967",name:"967",season:1,episode:967,sources:["North","South"]}]}
		},
		list:()=>[],stat:path=>({path}),
		resolveStream:(path,c)=>site(c.playbackSource||"North")
	})`, server.URL))
	a := v2App(t, dir, id)
	disableV2BuiltinMetadata(t, a)
	ctx := t.Context()
	b := welcomeLibrary{welcomeBridge{app: a}}
	src, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, PluginID: id, ProviderKey: "shows"})
	checkPluginE2E(t, err)
	page, err := b.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	card := page.Items[0]
	_, err = b.CatalogDetail(ctx, card.ID, "", "", false)
	checkPluginE2E(t, err)
	view, ok := b.catalogView(card.ID)
	if !ok || len(view.episodes) != 1 {
		t.Fatal("missing episode")
	}
	episode := view.episodes[0]
	checkPluginE2E(t, a.LibraryDB.PutCatalogProgress(ctx, library.CatalogPlayback{Record: view.record, Episode: episode}, library.WatchProgress{
		MediaKey: library.MediaFileID(src.ID, episode.Path), PositionSec: 1049, DurationSec: 3128, LastPlayedAt: time.Now(),
	}))
	a.media.catalog.clear()
	// When opening Continue Watching directly, without opening the detail.
	items := b.ContinueWatching()
	if len(items) != 1 {
		t.Fatalf("got %d continue items", len(items))
	}
	u, err := url.Parse(items[0].URL)
	checkPluginE2E(t, err)
	start, err := a.catalogPlaybackContext(ctx, u)
	checkPluginE2E(t, err)
	session := start.Value(catalogSessionKey{}).(*catalogPlaybackSession)
	ep := start.Value(catalogPlaybackKey{}).(*library.CatalogPlayback).Episode
	media, err := a.buildTrackedMedia(start, library.MediaFile{SourceID: src.ID, Path: ep.Path})
	checkPluginE2E(t, err)
	defer media.Close()
	count, err := a.Plugins.GlobalInstance(id).Eval("details")
	checkPluginE2E(t, err)
	if len(ep.Sources) != 0 || !media.Routes.HasChoices() || count != int64(2) ||
		media.Resume != 1049 || south.Load() != 1 || media.Routes.Status().Label != "South" {
		t.Fatalf("sites=%v menu=%t detail calls=%v resume=%v probes=%v selection=%q", ep.Sources, media.Routes.HasChoices(), count, media.Resume, south.Load(), media.Routes.Status().Label)
	}
	assertSnapshotSiteSwitch(t, a, session, ep)
}

func assertSnapshotSiteSwitch(t *testing.T, a *Application, session *catalogPlaybackSession, ep vfs.CatalogEpisode) {
	t.Helper()
	if other, err := session.resolve(t.Context(), a, ep, "Retired"); err == nil {
		other.Close()
		t.Fatal("accepted an undeclared site")
	}
	pinned, err := session.resolve(t.Context(), a, ep, "South")
	checkPluginE2E(t, err)
	defer pinned.Close()
	if pinned.Routes.Status().Label != "South" || !pinned.SourcePinned || !pinned.Routes.HasChoices() {
		t.Fatal("manual switch lost the selected route or the source menu")
	}
}

func checkCatalogStartup(t *testing.T, immediate bool) {
	// Given six eligible origins and a manual-only language variant. In
	// the full comparison the sixth origin only resolves on its second try.
	var requests atomic.Int32
	var transfers [7]atomic.Int32
	blocked, release := make(chan struct{}, 2), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Range") == "" && r.Method == http.MethodGet {
			transfers[r.URL.Path[1]-'0'].Add(1)
		}
		if immediate {
			select {
			case <-release:
			default:
				blocked <- struct{}{}
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
		}
		w.Header().Set("Content-Type", "video/mp4")
		// Fast-start track header with a known vertical resolution.
		data := make([]byte, 256<<10)
		copy(data[4:], "ftyp")
		binary.BigEndian.PutUint32(data[16:], 92)
		copy(data[20:], "tkhd")
		height := uint16(608)
		switch r.URL.Path {
		case "/5.mp4":
			height = 720
		case "/6.mp4":
			height = 1080
		}
		binary.BigEndian.PutUint16(data[104:], height)
		http.ServeContent(w, r, "video.mp4", time.Time{}, bytes.NewReader(data))
	}))
	defer server.Close()
	defer unblock()
	dir := t.TempDir()
	const id = "org.example.smart-catalog"
	installV2(t, dir, id, true, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"127.0.0.1"}}, fmt.Sprintf(`
    const card={id:"film",title:"Film",mediaKind:"movie"}
    const sites=["红牛资源","B","C","D","E","懂片帝","Dub"]
    let first=true
    const route=i=>({direct:true,sourceGroup:"film",sourceLabel:sites[i],language:i===6?"ja":"en",url:%q+"/"+i+".mp4"})
    beeplayer.vfs.registerProvider({
        id:"films",name:"Films",multiInstance:true,scan:false,scrape:false,
        library:{catalog:{version:1,categories:["movies"]}, playbackSourceFilter:"site",filters:[{id:"site",label:"Site"}]},
        queryCatalog:()=>({items:[card]}),
        getCatalogDetail:()=>({card,episodes:[{name:"Film",path:"film",sources:sites}]}),
        list:()=>[],stat:path=>({path}),
        resolveStream:(path,c)=>{
            if (c.playbackSource==="懂片帝" && first && %t) {
                first=false
                throw Error("temporarily unavailable")
            }
            return c.playbackSource?route(sites.indexOf(c.playbackSource)):
                {...route(0),alternatives:c.playbackAlternatives?[1,2,3,4].map(route):[]}
        }
    })`, server.URL, !immediate))
	a := v2App(t, dir, id)
	ctx := t.Context()
	lib := welcomeLibrary{welcomeBridge{app: a}}
	src, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourcePlugin, Name: "Films", PluginID: id})
	checkPluginE2E(t, err)
	page, err := lib.CatalogPage(ctx, src.ID, vfs.CatalogQueryRequest{}, false)
	checkPluginE2E(t, err)
	d, err := lib.CatalogDetail(ctx, page.Items[0].ID, "", "", false)
	checkPluginE2E(t, err)
	det := d.Detail
	auto := welcome.MediaVersion{ID: "smart", Automatic: true, SourceKind: welcome.SourcePlugin, SourceID: src.ID, Path: det.RemotePath, PlayURL: det.PlayURL}
	versions := append([]welcome.MediaVersion{auto}, det.Versions...)
	if len(versions) != 8 {
		t.Fatalf("got %d choices", len(versions))
	}
	type result struct {
		id     string
		sample vfs.StreamNetworkSample
	}
	reports := make(chan result, len(versions))
	lib.ProbeVersionDetails(ctx, versions, func(id string, _ vfs.StreamSize, sample vfs.StreamNetworkSample) { reports <- result{id, sample} })
	// Press play during the first transfer. The in-flight sample
	// should finish exactly once and give way to the startup comparison.
	collect := func() {
		measurements := map[string]vfs.StreamNetworkSample{}
		for range versions {
			select {
			case r := <-reports:
				measurements[r.id] = r.sample
			case <-time.After(4 * time.Second):
				t.Fatal("menu comparison timed out")
			}
		}
		fast, dub := measurements[versions[6].ID], measurements[versions[7].ID]
		if fast.ManualOnly || fast.Height != 720 || !fast.Rank("").Fluent() || !dub.ManualOnly || dub.Height != 1080 {
			t.Fatalf("wrong eligibility: sixth site %+v, different language %+v", fast, dub)
		}
	}
	if immediate {
		select {
		case <-blocked:
			time.AfterFunc(50*time.Millisecond, unblock)
		case <-time.After(3 * time.Second):
			t.Fatal("detail did not start the comparison")
		}
	} else {
		collect()
	}
	before := requests.Load()
	u, err := url.Parse(auto.PlayURL)
	checkPluginE2E(t, err)
	play, err := a.catalogPlaybackContext(ctx, u)
	checkPluginE2E(t, err)
	provider, _, _ := a.activeCatalog(src.ID)
	stream, _, err := a.playbackStream(play, library.MediaFile{SourceID: src.ID, Path: auto.Path}, auto.Path, "", provider.(*vfs.PluginSource), 0)
	checkPluginE2E(t, err)
	// Then the player picks the same site and neither path repeats a transfer.
	if stream.SourceLabel != "懂片帝" || !immediate && requests.Load() != before {
		t.Fatalf("startup selected %q, issued %d media requests", stream.SourceLabel, requests.Load()-before)
	}
	if immediate {
		collect()
	}
	for i := range transfers {
		if got := transfers[i].Load(); got != 1 {
			t.Fatalf("site %d got %d media transfers, want one", i, got)
		}
	}
}
