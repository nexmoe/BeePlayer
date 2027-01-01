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
	if IsPlaybackWindowTool(method) {
		return mcpDesktopMethod
	}
	switch method {
	case "player_list", "player_open", "player_control", "player_network",
		"player_tracks", "player_playlist", "player_playlist_edit", "player_chapters", "player_transcripts", "player_transcript", "player_capture", "player_clip",
		"player_subtitle_search", "player_subtitle_apply",
		"cast_devices", "cast_status", "cast_control",
		"source_list", "source_browse", "source_search", "source_resolve", "source_scan", "source_play",
		"source_scan_start", "source_scan_status", "source_scan_cancel",
		"media_links", "media_search", "library_search", "library_get", "library_play", "library_match_candidates", "library_rematch",
		"library_list", "library_continue", "library_history", "library_resume", "library_set_state",
		"downloads_list", "download_control", "download_start", "download_get",
		"plugin_store_list", "plugin_store_get", "plugin_install",
		"plugin_get", "plugin_activate", "plugin_uninstall",
		"plugin_settings_get", "plugin_settings_set",
		"plugin_commands", "plugin_command_run", "plugin_surface_action",
		"plugin_tools_list", "plugin_tool_call", "plugin_skills_list", "plugin_skill_read", "plugin_search",
		"plugin_sources", "plugin_source_add", "plugin_source_update", "plugin_source_delete",
		"catalog_list", "catalog_browse", "catalog_detail", "catalog_play",
		"plugin_themes_list", "plugin_theme_select", "plugin_slot_override",
		"plugin_windows_list", "plugin_window_control",
		"plugin_shaders_list", "plugin_shader_control",
		"plugin_providers_list", "plugin_scraper_search", "plugin_danmaku_query",
		"settings_pages", "settings_list", "settings_get", "settings_set", "settings_reset",
		"settings_export", "settings_import",
		"settings_storage_get", "settings_storage_set", "settings_cache_clear",
		"settings_keybinds_list", "settings_keybinds_get", "settings_keybinds_manage",
		"settings_filters_list", "settings_filters_manage",
		"settings_associations_get", "settings_associations_set",
		"settings_secrets_status", "settings_secret_set", "settings_secret_test", "settings_sync",
		"settings_ai_providers_list", "settings_ai_provider_manage",
		"settings_mcp_servers_list", "settings_mcp_server_manage",
		"settings_ai_skills_list", "settings_ai_skill_manage":
		return mcpDesktopMethod
	case "plugin_load_dev", "plugin_unload_dev", "plugin_source_preview", "player_network_limit",
		"plugin_pack", "plugin_scaffold":
		return developerDesktopMethod
	default:
		return nonDesktopMethod
	}
}

const MaxMediaLinkQueries = 20

type DesktopParams struct {
	Dir        string            `json:"dir,omitempty"`
	Config     map[string]string `json:"config,omitempty"`
	Path       string            `json:"path,omitempty"`
	Query      string            `json:"query,omitempty"`
	Queries    []string          `json:"queries,omitempty"`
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
	Season     *int              `json:"season,omitempty"`
}
