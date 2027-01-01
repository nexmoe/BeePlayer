package sourceplugin

import (
	"embed"
	"io/fs"
	"slices"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin/cloud"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

//go:embed store/*.beeplugin
var storePackages embed.FS

type storeSource struct {
	kind vfs.SourceKind
	name string
}

// The picker, Store and native registry must agree on which adapters need a package.
var storeSources = func() []storeSource {
	sources := []storeSource{
		{vfs.SourceEmby, "Emby"},
		{vfs.SourceJellyfin, "Jellyfin"},
		{vfs.SourcePlex, "Plex"},
		{vfs.SourceFnOS, "$t:welcome.sources.fnosName"},
	}
	for _, kind := range []vfs.SourceKind{vfs.SourceUGREEN, vfs.SourceZSpace, vfs.SourceXiaomi, vfs.SourceHuawei,
		vfs.SourceHikvision, vfs.SourceLenovo, vfs.SourceTerraMaster, vfs.SourceSynology, vfs.SourceQNAP} {
		sources = append(sources, storeSource{kind, "$t:welcome.sources." + string(kind) + "Name"})
	}
	for _, drive := range cloud.Drives() {
		sources = append(sources, storeSource{drive.Kind, drive.Name})
	}
	for _, kind := range []vfs.SourceKind{vfs.SourceNetflix, vfs.SourceAppleTV, vfs.SourceDisneyPlus} {
		sources = append(sources, storeSource{kind, kind.StreamingName()})
	}
	return sources
}()

func StoreSourceKinds() []vfs.SourceKind {
	kinds := make([]vfs.SourceKind, 0, len(storeSources))
	for _, source := range storeSources {
		kinds = append(kinds, source.kind)
	}
	return kinds
}

var defaultStoreClient = sync.OnceValue(func() *plugin.StoreClient {
	entries := make([]plugin.StoreEntry, 0, len(storeSources)+9)
	for _, source := range storeSources {
		entries = append(entries, sourceEntry(source))
	}
	entries = append(entries, plugin.StoreEntry{
		ID: "io.beeplayer.scraper.bilibili-pgc", Category: string(plugin.CategoryScraper), Name: "$t:settings.plugin.store.bilibili.name", Version: "1.0.0", Author: "BeePlayer",
		Description: "$t:settings.plugin.store.bilibili.description", Official: true, Bundle: "bilibili-pgc.beeplugin",
	}, plugin.StoreEntry{
		ID: "org.beeplayer.charts", Category: string(plugin.CategoryOnline), Name: "$t:settings.plugin.store.charts.name", Version: "1.0.0", Author: "BeePlayer Community",
		Description: "$t:settings.plugin.store.charts.description", Official: true, Bundle: "charts.beeplugin",
	}, plugin.StoreEntry{
		ID: plugin.StudioID, Category: string(plugin.CategoryPlayback), Name: "$t:review.mode.studio", Version: "1.0.0", Author: "BeePlayer",
		Description: "$t:settings.plugin.builtinStudioDescription", Official: true, Bundle: "studio.beeplugin",
	}, plugin.StoreEntry{
		ID: extman.YTDLP, Category: string(plugin.CategoryOnline), Name: "$t:settings.plugin.store.ytdlp.name", Version: "1.0.0", Author: "BeePlayer",
		Description: "$t:settings.plugin.store.ytdlp.desc", Official: true, Bundle: "ytdlp.beeplugin",
	}, plugin.StoreEntry{
		ID: extman.HDRScopes, Category: string(plugin.CategoryPlayback), Name: "$t:settings.plugin.store.hdrScopes.name", Version: "1.0.1", Author: "BeePlayer",
		Description: "$t:settings.plugin.store.hdrScopes.desc", Official: true, Bundle: "hdr-scopes.beeplugin",
	}, plugin.StoreEntry{
		ID: "org.beeplayer.douban-watch-history", Category: string(plugin.CategoryPlayback), Name: "$t:settings.plugin.store.doubanWatchHistory.name", Version: "1.1.1",
		Author: "BeePlayer", Official: true, Bundle: "douban-watch-history.beeplugin",
	}, plugin.StoreEntry{
		ID: "io.beeplayer.cast", Category: string(plugin.CategoryPlayback), Name: "$t:settings.plugin.store.cast.name", Version: "1.3.1",
		Author: "BeePlayer", Official: true, Bundle: "cast.beeplugin",
	})
	for _, tool := range []struct{ id, version string }{{"danmaku", "1.0.0"}, {"skip-intro", "1.0.1"}} {
		entries = append(entries, plugin.StoreEntry{
			ID: "io.beeplayer." + tool.id, Category: string(plugin.CategoryPlayback),
			Name: "$t:settings.plugin.store." + tool.id + ".name", Version: tool.version,
			Author: "BeePlayer", Official: true, Bundle: tool.id + ".beeplugin",
		})
	}
	return packageStore(entries...)
})

func Store() *plugin.StoreClient {
	// Return a shallow copy so callers can customize URL/Client without
	// mutating the shared singleton, while sharing the memoized catalog cache.
	copy := *defaultStoreClient()
	return &copy
}

func sourceEntry(source storeSource) plugin.StoreEntry {
	kind := string(source.kind)
	return plugin.StoreEntry{
		ID: "io.beeplayer.source." + kind, Category: string(plugin.SourceCategory(source.kind)), Name: source.name, Version: "1.0.1", Author: "BeePlayer",
		Description: "$t:settings.plugin.builtinSource." + kind, Official: true, Bundle: kind + ".beeplugin",
	}
}

// BundledPackages provides local source packages for migration and subscription recovery.
func BundledPackages() *plugin.StoreClient {
	return packageStore(
		plugin.StoreEntry{ID: "org.beeplayer.applecms", Category: string(plugin.CategoryOnline), Name: "AppleCMS", Version: "1.0.1", Description: "$t:settings.plugin.store.applecms", Bundle: "applecms.beeplugin"},
		plugin.StoreEntry{ID: "org.beeplayer.drpy", Category: string(plugin.CategoryOnline), Name: "DRPY", Version: "1.0.1", Description: "$t:settings.plugin.store.drpy", Bundle: "drpy.beeplugin"},
		plugin.StoreEntry{ID: "org.beeplayer.iptv", Category: string(plugin.CategoryOnline), Name: "IPTV / M3U", Version: "1.0.1", Description: "$t:settings.plugin.store.iptv", Bundle: "iptv.beeplugin"},
		plugin.StoreEntry{ID: "org.beeplayer.opencinema", Category: string(plugin.CategoryOnline), Name: "Open Cinema", Version: "1.0.1", Description: "$t:settings.plugin.store.opencinema", Bundle: "open-cinema.beeplugin"},
	)
}

func packageStore(entries ...plugin.StoreEntry) *plugin.StoreClient {
	packages, err := fs.Sub(storePackages, "store")
	if err != nil {
		panic(err)
	}
	client := &plugin.StoreClient{BundledPackages: packages, BundledEntries: entries}
	cached := sync.OnceValue(func() []plugin.StoreEntry {
		return client.BuildStoreCatalog()
	})
	client.CatalogCache = func() []plugin.StoreEntry {
		return slices.Clone(cached())
	}
	return client
}
