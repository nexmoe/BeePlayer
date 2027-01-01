package harness

import "github.com/nexmoe/BeePlayer/internal/harness/mcp"

// Review only known queries from the app-owned server. Do not infer safety
// from name prefixes or tool descriptions. New and mixed-purpose tools ask.
func autoReviewMCP(server, tool string) bool {
	if server != BeePlayerMCPServerID {
		return false
	}
	switch tool {
	case "beeplayer_status",
		"plugin_list", "plugin_get", "plugin_store_list", "plugin_store_get",
		"plugin_sources", "plugin_settings_get", "plugin_commands", "plugin_tools_list",
		"plugin_skills_list", "plugin_skill_read", "plugin_search", "plugin_providers_list",
		"plugin_themes_list", "plugin_slots", "plugin_windows_list", "plugin_shaders_list",
		"plugin_scraper_search", "plugin_danmaku_query",
		"source_list", "source_browse", "source_search", "source_resolve",
		"catalog_list", "catalog_browse", "catalog_detail",
		"media_links", "library_search", "library_get", "library_match_candidates",
		"media_search", "library_list", "library_continue", "library_history",
		"player_tracks", "player_playlist", "player_chapters", "player_transcripts", "player_transcript",
		"source_scan_status", "download_get", "cast_status",
		"player_list", "player_network", "downloads_list",
		"settings_pages", "settings_list", "settings_get", "settings_storage_get",
		"settings_keybinds_list", "settings_keybinds_get", "settings_filters_list",
		"settings_associations_get", "settings_ai_providers_list", "settings_ai_skills_list",
		"settings_mcp_servers_list":
		return true
	}
	return false
}

// ACP clients can ask for permission before they call our proxy. Only handle
// structured requests for tools actually offered to this peer. The proxy
// independently checks the real invocation, even after an allow_once reply.
func (t *turn) autoReviewProxyRequest(kind string, input any) bool {
	switch kind {
	case "", "read", "search", "fetch", "other":
	default:
		return false
	}
	args, ok := input.(map[string]any)
	if !ok || args["server"] != "beeplayer" {
		return false
	}
	name, _ := args["tool"].(string)
	for _, offered := range t.tools {
		if offered.Name != name || offered.RequiresApproval != nil {
			continue
		}
		if server, tool, ok := mcp.ParseToolName(name); ok {
			return autoReviewMCP(server, tool)
		}
		// Native tools without an approval policy already run directly in
		// API sessions. Interactive questions still wait for user input.
		return true
	}
	return false
}
