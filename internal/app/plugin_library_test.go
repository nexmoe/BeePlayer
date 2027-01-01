package app

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// Surface: JavaScript provider, scanner, artwork cache and native resource library.
func TestPluginLibrary(t *testing.T) {
	const id = "org.example.library"
	const script = `beeplayer.vfs.registerProvider({
      id:"catalog", name:"Catalog",multiInstance:true,scan:false,scrape:false,
      library:{categories:[{id:"live",label:"Channels"}],filters:[{id:"area",label:"Area"},{id:"topic",label:"Topic"},{id:"quality",label:"Quality"},{id:"language",label:"Language"},{id:"format",label:"Format"}]},
      list:()=>[
        {path:"north",name:"Daily Report",mediaKind:"video",live:true,categories:["live"],filters:{area:["North","Global"],topic:["News"],quality:["HD"],language:["EN"],format:["HLS"]}},
        {path:"south",name:"South Radio",mediaKind:"video",live:true,categories:["live"],filters:{area:["South","Global"],topic:["News"],quality:["HD"],language:["EN"],format:["HLS"]}},
        {path:"sd",name:"Local Radio",mediaKind:"video",live:true,categories:["live"],filters:{area:["North"],topic:["Talk"],quality:["SD"],language:["EN"],format:["HLS"]}},
        {path:"film",name:"Cinema",mediaKind:"movie",categories:["unknown"],filters:{bad:["Unexpected"]}}],
      stat:path=>({path}),resolveStream:()=>({url:"https://example.com/play"}),
      getMetadata:path=>path==="film"?{originalTitle:"Original",runtimeSec:123,genres:["Drama","Drama"],countries:["JP"],rating:8.3,
        directors:["Director"],cast:["Actor"],tagline:"Watch",status:"Released",resolution:"2160p",artworkUrl:"asset:artwork/film.png",
        backdropUrl:"https://example.com/back.jpg"}:path==="north"?{artworkUrl:"asset:artwork/escape.png",backdropUrl:"https://denied.example/back.jpg"}:null
    })`
	setup := func(t *testing.T) (*Application, string, string) {
		t.Helper()
		dir := t.TempDir()
		root := installV2(t, dir, id, true, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.com"}}, script)
		checkPluginE2E(t, os.MkdirAll(filepath.Join(root, "artwork"), 0700))
		file, err := os.Create(filepath.Join(root, "artwork", "film.png"))
		checkPluginE2E(t, err)
		checkPluginE2E(t, png.Encode(file, image.NewRGBA(image.Rect(0, 0, 16, 24))))
		checkPluginE2E(t, file.Close())
		outside := filepath.Join(t.TempDir(), "private.png")
		checkPluginE2E(t, os.WriteFile(outside, []byte("private"), 0600))
		checkPluginE2E(t, os.Symlink(outside, filepath.Join(root, "artwork", "escape.png")))
		a := v2App(t, dir, id)
		s, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, Name: "Catalog", PluginID: id})
		checkPluginE2E(t, err)
		_, err = a.ScanSource(t.Context(), s.ID)
		checkPluginE2E(t, err)
		return a, root, s.ID
	}
	t.Run("user sees a bundled poster and complete details without downloading the movie", func(t *testing.T) {
		// Given an indexed movie with its own poster and a blocked channel asset.
		a, _, _ := setup(t)
		lib := welcomeLibrary{welcomeBridge{app: a}}
		// When opening the movie and channel details.
		movies := lib.ListMedia(welcome.MediaMovie, false)
		if len(movies) != 1 {
			t.Fatal(movies)
		}
		film, ok := lib.GetDetail(movies[0].ID)
		// Then both images are distinct and rich metadata reaches the detail page.
		if !ok || film.Runtime != 123*time.Second || film.OriginalTitle != "Original" || film.Rating != 8.3 || film.Tagline != "Watch" ||
			film.Status != "Released" || !slices.Equal(film.Genres, []string{"Drama"}) || !slices.Equal(film.Countries, []string{"JP"}) ||
			!slices.Equal(film.Directors, []string{"Director"}) || !slices.Equal(film.Cast, []string{"Actor"}) || !slices.Contains(film.Tags, "4K") ||
			film.PosterKey == "" || film.BackdropKey != "https://example.com/back.jpg" {
			t.Fatalf("incomplete details: %+v", film)
		}
		_, err := a.Library.Artwork.Get(t.Context(), film.PosterKey, library.ArtworkCard)
		checkPluginE2E(t, err)
		for _, video := range lib.ListMedia(welcome.MediaVideo, false) {
			if video.PosterKey != "" || video.BackdropKey != "" {
				t.Fatalf("accepted unauthorized artwork: %v", video)
			}
		}
	})
	t.Run("user combines channel filters and sees updated categories after reload", func(t *testing.T) {
		// Given movie and live entries in a real library.
		a, root, source := setup(t)
		w := a.newWelcomeWindow("test")
		tt := ui.NewTester(w.View(), 1380, 880)
		defer tt.Close()
		w.SelectNav(welcome.NavAllMedia)
		tt.Frame()
		click := func(label string) { t.Helper(); checkPluginE2E(t, tt.Click(label)); tt.Frame() }
		// When choosing a plugin category and applying two different dimensions.
		click("Channels")
		if tt.HasText("Cinema") || !tt.HasText("Local Radio") {
			t.Fatal(tt.Texts())
		}
		// Technical facets (Quality / Language / Format) are excluded from the filter area.
		for _, hidden := range []string{"Quality", "Language", "Format"} {
			if tt.HasText(hidden) {
				t.Fatalf("did not expect technical facet %q in filter area, texts=%v", hidden, tt.Texts())
			}
		}
		click("North")
		click("News")
		// Then only the intersection remains, and a category change clears its filters.
		if !tt.HasText("Daily Report") || tt.HasText("South Radio") || tt.HasText("Local Radio") {
			t.Fatal(tt.Texts())
		}
		click("Talk")
		if !tt.HasText("Local Radio") || tt.HasText("Daily Report") {
			t.Fatal(tt.Texts())
		}
		click("South")
		if !tt.HasText("No titles match this filter") {
			t.Fatal(tt.Texts())
		}
		click("Reset Filter")
		if !tt.HasText("Daily Report") || !tt.HasText("South Radio") || !tt.HasText("Local Radio") {
			t.Fatal(tt.Texts())
		}
		click("Global")
		if !tt.HasText("Daily Report") || !tt.HasText("South Radio") || tt.HasText("Local Radio") {
			t.Fatal(tt.Texts())
		}
		click("All Media")
		if !tt.HasText("Cinema") || !tt.HasText("South Radio") || !tt.HasText("Local Radio") {
			t.Fatal(tt.Texts())
		}
		click("Channels")
		checkPluginE2E(t, os.WriteFile(filepath.Join(root, "main.js"), []byte(strings.ReplaceAll(script, "Channels", "Stations")), 0600))
		checkPluginE2E(t, a.Plugins.HotReload(id, plugin.ReloadSoft))
		_, err := a.ScanSource(t.Context(), source)
		checkPluginE2E(t, err)
		w.Refresh()
		tt.Frame()
		if !tt.HasText("Stations") || tt.HasText("Channels") || tt.HasText("Cinema") {
			t.Fatal(tt.Texts())
		}
		// When a catalog stops contributing a category, the user returns to All Media.
		checkPluginE2E(t, os.WriteFile(filepath.Join(root, "main.js"), []byte(strings.ReplaceAll(script, `categories:["live"]`, `categories:[]`)), 0600))
		checkPluginE2E(t, a.Plugins.HotReload(id, plugin.ReloadSoft))
		_, err = a.ScanSource(t.Context(), source)
		checkPluginE2E(t, err)
		w.Refresh()
		tt.Frame()
		if tt.HasText("Stations") || tt.HasText("Channels") || !tt.HasText("Cinema") {
			t.Fatal(tt.Texts())
		}
	})
}

// Surface: existing plugin source, SQLite index and native library after an upgrade.
func TestPluginLibraryUpgrade(t *testing.T) {
	t.Run("user rescans a legacy subscription and sees channels apart from videos in the provider's order", func(t *testing.T) {
		// Given an existing subscription whose old plugin did not supply categories.
		const id = "org.example.subscription"
		const initial = `beeplayer.vfs.registerProvider({
			id:"catalog", name:"Catalog", multiInstance:true, scan:false, scrape:false,
			list:()=>[{path:"a",name:"News Live",mediaKind:"video"},{path:"b",name:"Preview",mediaKind:"video"}],
			stat:path=>({path}),resolveStream:()=>({url:"https://example.com/play"})})`
		const updated = `beeplayer.vfs.registerProvider({
			id:"catalog", name:"Catalog", multiInstance:true, scan:false, scrape:false,
			library:{categories:[{id:"live",label:"Channels"},{id:"bonus",label:"Extras"},{id:"clips",label:"Clips"},{id:"picks",label:"Picks"}],
			         filters:[{id:"region",label:"Region"},{id:"topic",label:"Topic"}]},
			list:()=>[{path:"a",name:"News Live",mediaKind:"video",live:true,categories:["picks","live"],filters:{region:["North"],topic:["News"]}},
			          {path:"c",name:"Community Radio",mediaKind:"video",live:true},
			          {path:"b",name:"Preview",mediaKind:"video",categories:["clips"],filters:{topic:["News"]}}],
			stat:path=>({path}),resolveStream:()=>({url:"https://example.com/play"})})`
		dir := t.TempDir()
		root := installV2(t, dir, id, true, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.com"}}, initial)
		a := v2App(t, dir, id)
		src, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, Name: "Subscription", PluginID: id})
		checkPluginE2E(t, err)
		_, err = a.ScanSource(t.Context(), src.ID)
		checkPluginE2E(t, err)
		station, err := a.LibraryDB.FindMediaFile(t.Context(), src.ID, "a")
		checkPluginE2E(t, err)
		checkPluginE2E(t, a.LibraryDB.SetFavorite(t.Context(), station.ItemID, true))
		w := a.newWelcomeWindow("test")
		tt := ui.NewTester(w.View(), 1400, 900)
		defer tt.Close()
		w.SelectNav(welcome.NavAllMedia)
		tt.Frame()
		if !tt.HasText("News Live") || !tt.HasText("Preview") || tt.HasText("Channels") {
			t.Fatal(tt.Texts())
		}
		// When the plugin adds a live category and the user refreshes the same source.
		checkPluginE2E(t, os.WriteFile(filepath.Join(root, "main.js"), []byte(updated), 0600))
		checkPluginE2E(t, a.Plugins.HotReload(id, plugin.ReloadSoft))
		_, err = a.ScanSource(t.Context(), src.ID)
		checkPluginE2E(t, err)
		w.Refresh()
		tt.Frame()
		// Then the library honors declaration order, omits empty tabs and separates live TV.
		chTab, okCh := tt.Find("Channels")
		clipsTab, okClips := tt.Find("Clips")
		if !okCh || !okClips || chTab.X >= clipsTab.X {
			t.Errorf("expected Channels before Clips, got %v and %v", chTab, clipsTab)
		}
		regRow, okReg := tt.Find("Region")
		topicRow, okTopic := tt.Find("Topic")
		if !okReg || !okTopic || regRow.Y >= topicRow.Y {
			t.Errorf("expected Region row above Topic row, got %v and %v", regRow, topicRow)
		}
		if _, found := tt.Find("Section Title Channels"); !found || tt.HasText("Extras") || tt.HasText("Section Title Picks") {
			t.Errorf("wrong sections: %v", tt.Texts())
		}
		checkPluginE2E(t, tt.Click("Videos"))
		tt.Frame()
		if tt.HasText("News Live") || tt.HasText("Region") || !tt.HasText("Preview") || !tt.HasText("Community Radio") {
			t.Errorf("wrong video category: %v", tt.Texts())
		}
		for _, tab := range []string{"Channels", "Picks"} {
			checkPluginE2E(t, tt.Click(tab))
			tt.Frame()
			if !tt.HasText("News Live") || !tt.HasText("Region") || tt.HasText("Preview") || tt.HasText("Community Radio") {
				t.Errorf("wrong category %s: %v", tab, tt.Texts())
			}
		}
		// Favorites live under Me. Rescanning the provider must preserve the
		// saved channel without adding other items from its new categories.
		checkPluginE2E(t, tt.Click("Me"))
		tt.Frame()
		checkPluginE2E(t, tt.Click("Favorites"))
		tt.Frame()
		if !tt.HasText("Favorite Thumb News Live") || tt.HasText("Preview") || tt.HasText("Community Radio") {
			t.Errorf("wrong favorites after upgrade: %v", tt.Texts())
		}
	})
}

// Surface: two independent providers using identical IDs and display labels.
func TestPluginLibraryIsolation(t *testing.T) {
	t.Run("user can browse two catalogs with the same category without mixing their titles", func(t *testing.T) {
		// Given independent plugins using identical IDs including a native category ID.
		dir := t.TempDir()
		ids := []string{"org.example.east", "org.example.west"}
		for i, id := range ids {
			title := []string{"Eastern", "Western"}[i]
			script := strings.ReplaceAll(`beeplayer.vfs.registerProvider({
                id:"catalog",name:"DIRECTION",multiInstance:true,scan:false,scrape:false,
                library:{categories:[{id:"movies",label:"Channels"}],filters:[{id:"region",label:"Region"}]},
                list:()=>[{path:"file.mp4",mediaKind:"movie",name:"DIRECTION film",categories:["movies","unknown"],filters:{region:["Local"," Local ","","a\nb"],ignored:["Bad"]}}],
                stat:path=>({path}),resolveStream:()=>({url:"https://example.org/file.mp4"})})`, "DIRECTION", title)
			installV2(t, dir, id, false, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.org"}}, script)
		}
		a := v2App(t, dir, ids...)
		for _, id := range ids {
			s, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, Name: id, PluginID: id})
			checkPluginE2E(t, err)
			_, err = a.ScanSource(t.Context(), s.ID)
			checkPluginE2E(t, err)
		}
		// When viewing All Media and then opening the eastern category.
		w := a.newWelcomeWindow("test")
		tt := ui.NewTester(w.View(), 1450, 920)
		defer tt.Close()
		w.SelectNav(welcome.NavAllMedia)
		tt.Frame()
		if tt.HasText("a\nb") || tt.HasText("Bad") || tt.HasText(" Local ") {
			t.Fatal(tt.Texts())
		}
		checkPluginE2E(t, tt.Click("Region · Western Local"))
		tt.Frame()
		if tt.HasText("Eastern film") || !tt.HasText("Western film") {
			t.Fatal(tt.Texts())
		}
		checkPluginE2E(t, tt.Click("Channels · Eastern"))
		tt.Frame()
		// Then scope follows the plugin. The original Movies tab still shows both films.
		if !tt.HasText("Eastern film") || tt.HasText("Western film") {
			t.Fatal(tt.Texts())
		}
		checkPluginE2E(t, tt.Click("Movies"))
		tt.Frame()
		if !tt.HasText("Eastern film") || !tt.HasText("Western film") {
			t.Fatal(tt.Texts())
		}
	})
}

// The upgrade must also work while the original source is offline.
func TestPluginLibraryTabsFromExistingFilters(t *testing.T) {
	const id = "org.example.facet-tabs"
	const script = `beeplayer.vfs.registerProvider({
		id:"tv", name:"Catalog", multiInstance:true, scan:false, scrape:false,
		library:{categories:[{id:"vod",label:"Catalog"}],filters:[{id:"section",label:"Section"}]},
		list:()=>["Drama","Anime","Variety"].map((name,i)=>({
			path:"item-"+i,name:"Watch "+name,mediaKind:"series",
			meta:{type:"episode",series_id:"show"+i,season:"1",episode:"1"},
			categories:["vod"],filters:{section:[name]}
		})),
		getMetadata:path=>({title:["Watch Drama","Watch Anime","Watch Variety"][Number(path.slice(-1))]}),
		stat:path=>({path}),resolveStream:()=>({url:"https://example.com/play"})})`
	dir := t.TempDir()
	root := installV2(t, dir, id, true, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"example.com"}}, script)
	a := v2App(t, dir, id)
	src, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, Name: "Catalog", PluginID: id})
	checkPluginE2E(t, err)
	_, err = a.ScanSource(t.Context(), src.ID)
	checkPluginE2E(t, err)
	w := a.newWelcomeWindow("test")
	tt := ui.NewTester(w.View(), 1380, 880)
	defer tt.Close()
	w.SelectNav(welcome.NavAllMedia)
	tt.Frame()
	updated := strings.Replace(script, "categories:[", `categories:[
		{id:"animation",label:"Animation",match:{filter:"section",value:"Anime"},separate:true},
		{id:"variety",label:"Entertainment",match:{filter:"section",value:"Variety"},separate:true},
		{id:"unused",label:"Unused",match:{filter:"section",value:"Missing"}},`, 1)
	checkPluginE2E(t, os.WriteFile(filepath.Join(root, "main.js"), []byte(updated), 0600))
	checkPluginE2E(t, a.Plugins.HotReload(id, plugin.ReloadSoft))
	w.Refresh()
	tt.Frame()
	for _, row := range []struct{ tab, want string }{
		{"TV Shows", "Watch Drama"}, {"Animation", "Watch Anime"}, {"Entertainment", "Watch Variety"}, {"Catalog", ""}, {"All Media", ""},
	} {
		// Selecting an offscreen tab scrolls the first tab out of view too.
		if row.tab == "Catalog" || row.tab == "All Media" {
			if _, overflow := tt.Find("Library Category Tabs More"); overflow {
				checkPluginE2E(t, tt.Click("Library Category Tabs More"))
				tt.Frame()
			}
		}
		checkPluginE2E(t, tt.Click(row.tab))
		tt.Frame()
		for _, title := range []string{"Watch Drama", "Watch Anime", "Watch Variety"} {
			if tt.HasText(title) != (row.want == "" || row.want == title) || tt.HasText("Unused") {
				t.Fatalf("wrong cards for %s: %v", row.tab, tt.Texts())
			}
		}
	}
}
