package plugin

import (
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// PluginCategory classifies a plugin by its primary user-facing capability.
type PluginCategory string

const (
	CategoryMediaServer PluginCategory = "media-server"
	CategoryNAS         PluginCategory = "nas"
	CategoryCloud       PluginCategory = "cloud"
	CategoryOnline      PluginCategory = "online"
	CategoryScraper     PluginCategory = "scraper"
	CategorySubtitle    PluginCategory = "subtitle"
	CategoryPlayback    PluginCategory = "playback"
	// CategorySource covers generic file/protocol adapters and legacy source filters.
	CategorySource PluginCategory = "source"
)

func CategoryFilters() []string {
	return []string{string(CategoryMediaServer), string(CategoryNAS), string(CategoryCloud),
		string(CategoryOnline), string(CategoryScraper), string(CategorySubtitle), string(CategoryPlayback), string(CategorySource)}
}

func (c PluginCategory) IsSource() bool {
	switch c {
	case CategoryMediaServer, CategoryNAS, CategoryCloud, CategoryOnline, CategorySource:
		return true
	}
	return false
}

// MatchesFilter keeps the original source query inclusive for IPC clients.
// Store tabs use exact equality so each plugin appears in only one category.
func (c PluginCategory) MatchesFilter(filter PluginCategory) bool {
	return filter == "" || c == filter || (filter == CategorySource && c.IsSource())
}

// SourceCategory also classifies installed packages from before the store split.
func SourceCategory(kind vfs.SourceKind) PluginCategory {
	switch {
	case kind.IsNASMedia(), kind.IsNASShare():
		return CategoryNAS
	case kind.IsMediaServer():
		return CategoryMediaServer
	case kind.IsWebDAVDrive():
		return CategoryCloud
	case kind.IsStreaming():
		return CategoryOnline
	default:
		return CategorySource
	}
}

// NormalizeCategory maps manifest or store catalog category values (and common aliases)
// to one of BeePlayer's canonical PluginCategory values.
func NormalizeCategory(raw string) PluginCategory {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "source", "sources", "media-source", "media-sources", "protocol":
		return CategorySource
	case "media-server", "media-servers":
		return CategoryMediaServer
	case "nas":
		return CategoryNAS
	case "cloud", "cloud-drive":
		return CategoryCloud
	case "online", "stream", "iptv":
		return CategoryOnline
	case "scraper", "scrapers", "metadata":
		return CategoryScraper
	case "subtitle", "subtitles":
		return CategorySubtitle
	case "playback", "video", "audio", "danmaku", "review", "studio", "tool", "tools", "utility", "utilities", "other":
		return CategoryPlayback
	default:
		return ""
	}
}

// An old generic "source" declaration can be refined by a known adapter ID,
// but must never be reclassified as playback based on the plugin's name.
func refineSource(id string, cat PluginCategory) PluginCategory {
	if cat != CategorySource {
		return cat
	}
	id = strings.ToLower(strings.TrimSpace(id))
	if kind, ok := strings.CutPrefix(id, "io.beeplayer.source."); ok {
		return SourceCategory(vfs.SourceKind(kind))
	}
	switch id {
	case extman.YTDLP, "org.beeplayer.charts", "org.beeplayer.applecms", "org.beeplayer.drpy", "org.beeplayer.iptv", "org.beeplayer.opencinema":
		return CategoryOnline
	}
	return CategorySource
}

// An explicit category wins, except that source can be made more specific.
func (c PluginCategory) withFallback(next PluginCategory) PluginCategory {
	if c == "" || (c == CategorySource && next.IsSource()) {
		return next
	}
	return c
}

// EffectiveCategory prefers catalog metadata, then the package and its capabilities.
func (e StoreEntry) EffectiveCategory() PluginCategory {
	cat := NormalizeCategory(e.Category)
	if e.Manifest != nil {
		cat = cat.withFallback(NormalizeCategory(e.Manifest.Category))
	}
	for _, capName := range e.Capabilities {
		if cat != "" && cat != CategorySource {
			break
		}
		cat = cat.withFallback(NormalizeCategory(capName))
	}
	if cat == "" && e.Manifest != nil {
		cat = e.Manifest.permissionCategory()
	}
	if cat != "" {
		return refineSource(e.ID, cat)
	}
	return inferCategoryFromID(e.ID, e.Name, e.URL)
}

func (m Manifest) permissionCategory() PluginCategory {
	switch {
	case slices.Contains(m.Permissions, PermissionBeePlayerSource):
		return CategorySource
	case slices.Contains(m.Permissions, PermissionBeePlayerScraper):
		return CategoryScraper
	case len(m.SubProviders) > 0:
		return CategorySubtitle
	case slices.Contains(m.Permissions, PermissionBeePlayerDanmaku):
		return CategoryPlayback
	}
	return ""
}

// EffectiveCategory prefers explicit manifest metadata, then permissions and ID.
func (m Manifest) EffectiveCategory() PluginCategory {
	cat := NormalizeCategory(m.Category)
	if cat == "" {
		cat = m.permissionCategory()
	}
	if cat != "" {
		return refineSource(m.Identifier, cat)
	}
	return inferCategoryFromID(m.Identifier, m.Name, m.GHRepo)
}

func (p *ManagedPlugin) EffectiveCategory() PluginCategory {
	if p == nil {
		return CategoryPlayback
	}
	return p.Manifest.EffectiveCategory()
}

func inferCategoryFromID(id, name, repo string) PluginCategory {
	idL := strings.ToLower(strings.TrimSpace(id))
	switch {
	case idL == extman.HDRScopes || idL == StudioID:
		return CategoryPlayback
	case strings.Contains(idL, ".source."):
		return refineSource(idL, CategorySource)
	case strings.Contains(idL, ".subtitle."):
		return CategorySubtitle
	case strings.Contains(idL, ".scraper."):
		return CategoryScraper
	case idL == extman.YTDLP || strings.HasSuffix(idL, ".ytdl") || idL == "org.beeplayer.charts":
		return CategoryOnline
	}
	combined := strings.ToLower(id + " " + name + " " + repo)
	switch {
	case strings.Contains(combined, "scraper") || strings.Contains(combined, "bangumi") || strings.Contains(combined, "tmdb"):
		return CategoryScraper
	case strings.Contains(combined, "jellyfin") ||
		strings.Contains(combined, "emby") ||
		strings.Contains(combined, "plex") ||
		strings.Contains(combined, "fnos"):
		return CategoryMediaServer
	case strings.Contains(combined, "iptv") ||
		strings.Contains(combined, "applecms") ||
		strings.Contains(combined, "drpy") ||
		strings.Contains(combined, "opencinema") ||
		strings.Contains(combined, "online-media") ||
		strings.Contains(combined, "online media") ||
		strings.Contains(combined, "ytdl") ||
		strings.Contains(combined, "yt-dlp"):
		return CategoryOnline
	default:
		return CategoryPlayback
	}
}
