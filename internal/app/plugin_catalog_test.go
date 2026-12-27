package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// Surface: desktop plugin host and media library
func TestPluginCatalog(t *testing.T) {
	const id = "org.example.tv"
	const script = `beeplayer.vfs.registerProvider({
 id:"tv",name:"TV",multiInstance:true,scan:false,scrape:false,
 list:()=>[{path:"foo",name:"CCTV-2",mediaKind:"video",artworkUrl:"https://logos.example/tv.png",subtitle:"Finance",live:true},
 {path:"film",name:"First",mediaKind:"movie",scrape:false}],
 stat:path=>({path}), resolveStream:()=>({url:"https://logos.example/video"}),
 getMetadata:(path,ctx)=>path==="film"?{title:"One",year:2025,overview:ctx.config.summary,artworkUrl:"https://logos.example/one.jpg"}:null
 });`
	setup := func(t *testing.T) (*Application, string, string) {
		dir := t.TempDir()
		root := installV2(t, dir, id, true, map[string]any{"permissions": []string{"beeplayer-source", "network-request"}, "allowedDomains": []string{"logos.example"}}, script)
		a := v2App(t, dir, id)
		row, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: welcome.SourcePlugin, Name: "TV", PluginID: id, PluginFields: map[string]string{"summary": "A story"}})
		checkPluginE2E(t, err)
		return a, root, row.ID
	}
	t.Run("user sees channel logos and plugin metadata after manually scanning a browse-only source", func(t *testing.T) {
		// Given a source with its own catalog and automatic scanning disabled.
		a, _, source := setup(t)
		// When the user explicitly scans it.
		result, err := a.ScanSource(t.Context(), source)
		checkPluginE2E(t, err)
		// Then both entries keep their identity and artwork without movie matching.
		if result.Visited != 2 {
			t.Fatalf("indexed %d entries, want 2", result.Visited)
		}
		items, err := a.LibraryDB.ListMediaItems(t.Context())
		checkPluginE2E(t, err)
		if len(items) != 2 {
			t.Fatalf("got %d items", len(items))
		}
		for _, item := range items {
			switch item.Title {
			case "One":
				if item.Year != 2025 || item.Overview != "A story" || item.PosterKey != "https://logos.example/one.jpg" || item.Kind != "movie" {
					t.Errorf("movie = %+v", item)
				}
			case "CCTV-2":
				if item.Kind != "video" || item.PosterKey != "https://logos.example/tv.png" {
					t.Errorf("channel = %+v", item)
				}
			default:
				t.Errorf("unexpected item %+v", item)
			}
		}
	})
	t.Run("user rescans an existing IPTV entry and keeps its identity while the logo updates", func(t *testing.T) {
		// Given a channel indexed by an older host as a film with no poster.
		a, root, source := setup(t)
		ctx := t.Context()
		const itemID = "legacy-channel"
		checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, library.MediaItem{ID: itemID, Kind: "movie", Title: "Old title"}))
		checkPluginE2E(t, a.LibraryDB.PutMediaFile(ctx, library.MediaFile{ID: library.MediaFileID(source, "foo"), ItemID: itemID, SourceID: source, Path: "foo"}))
		// When scanning before and after updating the channel's logo in the plugin.
		for _, logo := range []string{"tv.png", "revised.png"} {
			if logo != "tv.png" {
				checkPluginE2E(t, os.WriteFile(filepath.Join(root, "main.js"), []byte(strings.ReplaceAll(script, "tv.png", logo)), 0600))
				checkPluginE2E(t, a.Plugins.HotReload(id, plugin.ReloadSoft))
			}
			_, err := a.ScanSource(ctx, source)
			checkPluginE2E(t, err)
			// Then this same library record uses the plugin name and latest logo.
			item, err := a.LibraryDB.GetMediaItem(ctx, itemID)
			checkPluginE2E(t, err)
			if item.Kind != "video" || !library.DecodeMediaMetadata(item.MetadataJSON).Live || item.ScrapePending() || item.Title != "CCTV-2" || item.PosterKey != "https://logos.example/"+logo || item.BackdropKey != item.PosterKey {
				t.Fatalf("unexpected channel after rescan: %+v", item)
			}
		}
	})
	t.Run("user sees successful activation, listing and reload and can browse the updated instance", func(t *testing.T) {
		// Given an existing configured source and a plugin that never calls console.log.
		a, root, source := setup(t)
		ws := welcomeSources{app: a}
		_, err := ws.ListDir(t.Context(), source, "")
		checkPluginE2E(t, err)
		// When the developer edits the source and reloads it.
		checkPluginE2E(t, os.WriteFile(filepath.Join(root, "main.js"), []byte(strings.ReplaceAll(script, "CCTV-2", "CCTV-3")), 0600))
		checkPluginE2E(t, a.Plugins.HotReload(id, plugin.ReloadSoft))
		// Then the shared diagnostic feed includes lifecycle and list records, and the same source sees the new code.
		if rows := a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: id, Source: "lifecycle"}); len(rows) < 2 {
			t.Errorf("missing lifecycle events: %v", rows)
		}
		if rows := a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: id, Source: "vfs", Contains: "list"}); len(rows) != 1 {
			t.Errorf("missing list event: %v", rows)
		}
		entries, err := ws.ListDir(t.Context(), source, "")
		checkPluginE2E(t, err)
		if len(entries) != 2 || entries[0].Name != "CCTV-3" {
			t.Fatalf("stale catalog: %+v", entries)
		}
	})
}
