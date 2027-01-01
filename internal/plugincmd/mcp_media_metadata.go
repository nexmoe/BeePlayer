package plugincmd

func toolOutputSchema(name string) object {
	str := object{"type": "string"}
	num := object{"type": "number"}
	boolean := object{"type": "boolean"}
	rows := func(fields object) object {
		return object{"type": "array", "items": object{"type": "object", "properties": fields}}
	}
	page := func(key string, fields object) object {
		return object{key: rows(fields), "total": num, "nextOffset": num}
	}
	card := object{"itemId": str, "title": str, "kind": str, "year": num, "detailUrl": str}
	episodes := object{"episodeId": str, "title": str, "season": num, "episode": num, "detailUrl": str, "watched": boolean}
	var fields object
	switch name {
	case "media_links":
		fields = object{"results": rows(object{"query": str, "searchUrl": str, "matches": rows(card)})}
	case "media_search":
		fields = object{"results": rows(object{"title": str, "searchUrl": str, "library": rows(card),
			"sources": rows(object{"sourceId": str, "status": str, "items": rows(object{"title": str, "availability": str, "detailUrl": str})})})}
	case "library_search", "library_list":
		fields = page("items", card)
	case "library_continue":
		fields = page("items", object{"resumeId": str, "itemId": str, "episodeId": str, "positionSec": num, "nextUp": boolean})
	case "library_history":
		fields = page("items", object{"title": str, "positionSec": num, "lastPlayedAt": str, "watched": boolean})
	case "library_get":
		fields = page("episodes", episodes)
		fields["seasons"], fields["itemId"], fields["detailUrl"] = rows(object{"season": num, "episodeCount": num}), str, str
	case "catalog_detail":
		fields = object{"catalogId": str, "sourceId": str, "detailUrl": str, "nextCursor": str, "seasons": rows(object{"season": num, "episodes": rows(episodes)})}
	case "plugin_search":
		fields = object{"query": str, "groups": rows(object{"pluginId": str, "status": str, "items": rows(object{"title": str})})}
	case "player_playlist":
		fields = page("items", object{"index": num, "title": str, "current": boolean})
		fields["player"], fields["currentIndex"] = str, num
	case "player_tracks":
		track := rows(object{"id": num, "title": str, "language": str, "selected": boolean})
		fields = object{"player": str, "video": track, "audio": track, "subtitles": track}
	case "player_chapters":
		fields = page("chapters", object{"index": num, "title": str, "startSec": num, "endSec": num})
	case "player_transcript":
		fields = object{"lines": object{"type": "array", "items": str}, "total": num, "nextOffset": num, "hasMore": boolean, "key": str,
			"cues": rows(object{"startSec": num, "endSec": num, "text": str})}
	case "player_transcripts":
		fields = object{"tracks": rows(object{"key": str, "language": str, "active": boolean})}
	case "player_subtitle_search":
		fields = object{"player": str, "complete": boolean, "query": object{"type": "object"},
			"candidates": rows(object{"id": str, "name": str, "language": str, "providerId": str, "confidence": str}),
			"sources":    rows(object{"id": str, "name": str, "state": str, "count": num})}
	case "player_subtitle_apply":
		fields = object{"id": str, "trackId": num, "slot": str, "language": str}
	case "source_scan_start", "source_scan_status", "source_scan_cancel":
		fields = object{"scanId": str, "sourceId": str, "state": str, "progress": object{"type": "object"}}
	case "download_start", "downloads_list":
		fields = page("downloads", object{"downloadId": str, "state": str, "doneBytes": num, "totalBytes": num})
	case "download_get":
		task := object{"downloadId": str, "state": str, "doneBytes": num, "totalBytes": num}
		fields = page("children", task)
		fields["download"] = object{"type": "object", "properties": task}
	case "player_clip":
		fields = object{"path": str, "startSec": num, "endSec": num}
	case "cast_devices", "cast_status", "cast_control":
		fields = object{"state": str, "selected": str, "position": num, "duration": num, "error": str,
			"devices": object{"type": "array", "items": str}}
	default:
		return nil
	}
	return object{"type": "object", "properties": fields}
}

func readOnlyTool(name string) bool {
	switch name {
	case "beeplayer_status", "media_links", "media_search", "library_search", "library_list", "library_get", "library_continue", "library_history",
		"plugin_search", "catalog_list", "catalog_browse", "catalog_detail", "source_list", "source_browse", "source_search",
		"player_list", "player_network", "player_playlist", "player_tracks", "player_transcripts", "player_transcript", "player_chapters", "player_capture", "player_subtitle_search",
		"source_scan_status", "downloads_list", "download_get", "cast_status", "get_player_state":
		return true
	default:
		return false
	}
}
