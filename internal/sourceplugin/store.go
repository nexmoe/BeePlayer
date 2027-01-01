package sourceplugin

import (
	"embed"
	"io/fs"

	"github.com/nexmoe/BeePlayer/internal/plugin"
)

//go:embed store/*.beeplugin
var storePackages embed.FS

// Store provides installable native BeePlayer packages even before a remote catalog is configured.
func Store() *plugin.StoreClient {
	packages, err := fs.Sub(storePackages, "store")
	if err != nil {
		panic(err)
	}
	return &plugin.StoreClient{BundledPackages: packages, BundledEntries: []plugin.StoreEntry{
		{ID: "org.beeplayer.openstream", Name: "OpenStream", Version: "2.0.1", Description: "$t:settings.plugin.store.openstream", Bundle: "openstream.beeplugin"},
		{ID: "org.beeplayer.applecms", Name: "AppleCMS", Version: "1.0.1", Description: "$t:settings.plugin.store.applecms", Bundle: "applecms.beeplugin"},
		{ID: "org.beeplayer.drpy", Name: "DRPY", Version: "1.0.1", Description: "$t:settings.plugin.store.drpy", Bundle: "drpy.beeplugin"},
		{ID: "org.beeplayer.iptv", Name: "IPTV / M3U", Version: "1.0.1", Description: "$t:settings.plugin.store.iptv", Bundle: "iptv.beeplugin"},
		{ID: "org.beeplayer.opencinema", Name: "Open Cinema", Version: "1.0.1", Description: "$t:settings.plugin.store.opencinema", Bundle: "open-cinema.beeplugin"},
	}}
}
