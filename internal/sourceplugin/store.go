package sourceplugin

import (
	"embed"
	"io/fs"

	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

//go:embed store/*.beeplugin
var storePackages embed.FS

var storeMediaServers = []struct {
	kind vfs.SourceKind
	name string
}{
	{vfs.SourceEmby, "Emby"},
	{vfs.SourceJellyfin, "Jellyfin"},
	{vfs.SourcePlex, "Plex"},
	{vfs.SourceFnOS, "$t:welcome.sources.fnosName"},
}

func StoreSourceKinds() []vfs.SourceKind {
	kinds := make([]vfs.SourceKind, 0, len(storeMediaServers))
	for _, server := range storeMediaServers {
		kinds = append(kinds, server.kind)
	}
	return kinds
}

func Store() *plugin.StoreClient {
	entries := make([]plugin.StoreEntry, 0, len(storeMediaServers)+3)
	for _, server := range storeMediaServers {
		entries = append(entries, mediaServerEntry(string(server.kind), server.name))
	}
	entries = append(entries, plugin.StoreEntry{
		ID: "io.beeplayer.scraper.bilibili-pgc", Category: string(plugin.CategoryScraper), Name: "哔哩哔哩番剧", Version: "1.0.0", Author: "BeePlayer",
		Description: "刮削哔哩哔哩番剧、国创与影视的公开元数据。", Official: true, Bundle: "bilibili-pgc.beeplugin",
	}, plugin.StoreEntry{
		ID: extman.YTDLP, Category: string(plugin.CategorySource), Name: "$t:settings.plugin.store.ytdlp.name", Version: "1.0.0", Author: "BeePlayer",
		Description: "$t:settings.plugin.store.ytdlp.desc", Official: true, Bundle: "ytdlp.beeplugin",
	}, plugin.StoreEntry{
		ID: extman.HDRScopes, Category: string(plugin.CategoryPlayback), Name: "$t:settings.plugin.store.hdrScopes.name", Version: "1.0.0", Author: "BeePlayer",
		Description: "$t:settings.plugin.store.hdrScopes.desc", Official: true, Bundle: "hdr-scopes.beeplugin",
	})
	return packageStore(entries...)
}

func mediaServerEntry(kind, name string) plugin.StoreEntry {
	return plugin.StoreEntry{
		ID: "io.beeplayer.source." + kind, Category: string(plugin.CategorySource), Name: name, Version: "1.0.1", Author: "BeePlayer",
		Description: "$t:settings.plugin.builtinSource." + kind, Official: true, Bundle: kind + ".beeplugin",
	}
}

// BundledPackages provides local source packages for migration and subscription recovery.
func BundledPackages() *plugin.StoreClient {
	return packageStore(
		plugin.StoreEntry{ID: "org.beeplayer.applecms", Category: string(plugin.CategorySource), Name: "AppleCMS", Version: "1.0.1", Description: "$t:settings.plugin.store.applecms", Bundle: "applecms.beeplugin"},
		plugin.StoreEntry{ID: "org.beeplayer.drpy", Category: string(plugin.CategorySource), Name: "DRPY", Version: "1.0.1", Description: "$t:settings.plugin.store.drpy", Bundle: "drpy.beeplugin"},
		plugin.StoreEntry{ID: "org.beeplayer.iptv", Category: string(plugin.CategorySource), Name: "IPTV / M3U", Version: "1.0.1", Description: "$t:settings.plugin.store.iptv", Bundle: "iptv.beeplugin"},
		plugin.StoreEntry{ID: "org.beeplayer.opencinema", Category: string(plugin.CategorySource), Name: "Open Cinema", Version: "1.0.1", Description: "$t:settings.plugin.store.opencinema", Bundle: "open-cinema.beeplugin"},
	)
}

func packageStore(entries ...plugin.StoreEntry) *plugin.StoreClient {
	packages, err := fs.Sub(storePackages, "store")
	if err != nil {
		panic(err)
	}
	return &plugin.StoreClient{BundledPackages: packages, BundledEntries: entries}
}
