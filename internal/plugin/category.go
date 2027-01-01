package plugin

import (
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/extman"
)

// PluginCategory classifies a plugin by its primary user-facing capability.
type PluginCategory string

const (
	CategorySource   PluginCategory = "source"
	CategoryScraper  PluginCategory = "scraper"
	CategoryPlayback PluginCategory = "playback"
)

// NormalizeCategory maps manifest or store catalog category values (and common aliases)
// to one of BeePlayer's canonical PluginCategory values.
func NormalizeCategory(raw string) PluginCategory {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "source", "sources", "media-source", "media-sources", "media-server", "media-servers", "online", "stream", "iptv", "protocol", "cloud":
		return CategorySource
	case "scraper", "scrapers", "metadata":
		return CategoryScraper
	case "playback", "video", "audio", "subtitle", "subtitles", "danmaku", "review", "studio", "tool", "tools", "utility", "utilities", "other":
		return CategoryPlayback
	default:
		return ""
	}
}

// EffectiveCategory returns the canonical functional category for a store entry,
// preferring explicit metadata and falling back to capabilities and well-known IDs.
func (e StoreEntry) EffectiveCategory() PluginCategory {
	if cat := NormalizeCategory(e.Category); cat != "" {
		return cat
	}
	for _, capName := range e.Capabilities {
		if cat := NormalizeCategory(capName); cat != "" {
			return cat
		}
	}
	return inferCategoryFromID(e.ID, e.Name, e.URL)
}

// EffectiveCategory returns the canonical functional category for a manifest,
// preferring explicit manifest metadata and falling back to declared permissions and ID.
func (m Manifest) EffectiveCategory() PluginCategory {
	if cat := NormalizeCategory(m.Category); cat != "" {
		return cat
	}
	if slices.Contains(m.Permissions, PermissionBeePlayerSource) {
		return CategorySource
	}
	if slices.Contains(m.Permissions, PermissionBeePlayerScraper) {
		return CategoryScraper
	}
	if slices.Contains(m.Permissions, PermissionBeePlayerDanmaku) || len(m.SubProviders) > 0 {
		return CategoryPlayback
	}
	return inferCategoryFromID(m.Identifier, m.Name, m.GHRepo)
}

// EffectiveCategory returns the canonical functional category for an installed plugin,
// preferring explicit manifest metadata and falling back to declared permissions and ID.
func (p *ManagedPlugin) EffectiveCategory() PluginCategory {
	if p == nil {
		return CategoryPlayback
	}
	return p.Manifest.EffectiveCategory()
}

func inferCategoryFromID(id, name, repo string) PluginCategory {
	idL := strings.ToLower(strings.TrimSpace(id))
	switch {
	case idL == extman.YTDLP:
		return CategorySource
	case idL == extman.HDRScopes || idL == StudioID:
		return CategoryPlayback
	case strings.Contains(idL, ".source.") || strings.HasSuffix(idL, ".ytdl"):
		return CategorySource
	case strings.Contains(idL, ".scraper."):
		return CategoryScraper
	}
	combined := strings.ToLower(id + " " + name + " " + repo)
	switch {
	case strings.Contains(combined, "scraper") || strings.Contains(combined, "bangumi") || strings.Contains(combined, "tmdb"):
		return CategoryScraper
	case strings.Contains(combined, "jellyfin") ||
		strings.Contains(combined, "emby") ||
		strings.Contains(combined, "plex") ||
		strings.Contains(combined, "fnos") ||
		strings.Contains(combined, "iptv") ||
		strings.Contains(combined, "applecms") ||
		strings.Contains(combined, "drpy") ||
		strings.Contains(combined, "opencinema") ||
		strings.Contains(combined, "online-media") ||
		strings.Contains(combined, "online media") ||
		strings.Contains(combined, "ytdl") ||
		strings.Contains(combined, "yt-dlp"):
		return CategorySource
	default:
		return CategoryPlayback
	}
}
