package ipc

type desktopAccess uint8

const (
	nonDesktopMethod desktopAccess = iota
	mcpDesktopMethod
	developerDesktopMethod
)

// Desktop tools have application-wide scope. The narrower exception for a
// linked plugin must never authorize arbitrary directories or library access.
func IsDesktopMethod(method string) bool {
	return desktopMethodAccess(method) != nonDesktopMethod
}

func desktopMethodAccess(method string) desktopAccess {
	switch method {
	case "player_list", "player_open", "player_control", "player_network",
		"source_list", "source_browse", "source_search", "source_resolve", "source_scan", "source_play",
		"library_search", "library_get", "library_play", "library_match_candidates", "library_rematch",
		"downloads_list", "download_control":
		return mcpDesktopMethod
	case "plugin_load_dev", "plugin_unload_dev", "plugin_sources", "plugin_source_preview", "player_network_limit":
		return developerDesktopMethod
	default:
		return nonDesktopMethod
	}
}

type DesktopParams struct {
	Dir        string            `json:"dir,omitempty"`
	Config     map[string]string `json:"config,omitempty"`
	Path       string            `json:"path,omitempty"`
	Query      string            `json:"query,omitempty"`
	SourceID   string            `json:"sourceId,omitempty"`
	ItemID     string            `json:"itemId,omitempty"`
	VersionID  string            `json:"versionId,omitempty"`
	EpisodeID  string            `json:"episodeId,omitempty"`
	ProviderID string            `json:"providerId,omitempty"`
	ExternalID string            `json:"externalId,omitempty"`
	DownloadID string            `json:"downloadId,omitempty"`
	Lock       bool              `json:"lock,omitempty"`
	Player     string            `json:"player,omitempty"`
	Action     string            `json:"action,omitempty"`
	Value      *float64          `json:"value,omitempty"`
	Offset     int               `json:"offset,omitempty"`
	Limit      int               `json:"limit,omitempty"`
}
