package ipc

// PlaybackWindowTool describes an MCP command for a selected player.
type PlaybackWindowTool struct {
	Name, Description string
	Properties        map[string]any
	Actions           []string
	Required          []string
}

func PlaybackWindowTools() []PlaybackWindowTool {
	type object = map[string]any
	value := object{"type": "number"}
	integer := object{"type": "integer"}
	str := object{"type": "string"}
	enabled := object{"type": "boolean"}
	coordinate := object{"type": "integer"}
	dimension := object{"type": "integer", "minimum": 1}
	geometry := object{"type": "object", "properties": object{"x": coordinate, "y": coordinate, "width": dimension, "height": dimension}, "additionalProperties": false}
	return []PlaybackWindowTool{
		{Name: "seek_player", Description: "Seek the player to an absolute timestamp in seconds.", Properties: object{"seconds": value}, Required: []string{"seconds"}},
		{Name: "select_video", Description: "Play another item in the current window by zero-based playlist index.", Properties: object{"index": integer}, Required: []string{"index"}},
		{Name: "get_player_state", Description: "Inspect the current playback window: transport, tracks, sound, display, chapters, audio devices, playback sources, filters and playlist. Offset and limit page through the playlist.", Properties: object{"offset": integer, "limit": integer}},
		{Name: "control_playback", Description: "Control the current window's transport. seek_relative takes signed seconds in value, speed takes a multiplier, volume takes a percent, mute takes enabled, chapter takes a zero-based index. Use seek_player for an absolute position.", Actions: []string{"resume", "pause", "stop", "seek_relative", "frame_forward", "frame_backward", "speed", "volume", "mute", "chapter", "skip_segment", "dismiss_segment"}, Properties: object{"value": value, "enabled": enabled, "index": integer}},
		{Name: "control_player_playlist", Description: "Control the current window's queue, loops and playback source. Open or append takes an absolute media path or an HTTP(S) URL in path. Move/remove take zero-based index (and toIndex for move). Shuffle and loops take enabled. A/B loop points use startSec and endSec. switch_source takes id (empty for automatic). Use select_video for a playlist index.", Actions: []string{"open", "append", "next", "previous", "move", "remove", "clear", "shuffle", "loop_file", "loop_playlist", "ab_loop", "clear_ab_loop", "switch_source"}, Properties: object{"path": str, "index": integer, "toIndex": integer, "enabled": enabled, "startSec": value, "endSec": value, "id": str}},
		{Name: "control_player_tracks", Description: "Control audio, video and subtitle tracks. select takes kind (audio, video, subtitle, secondary_subtitle) and trackId (0 disables). Subtitle visibility takes enabled. delay takes seconds in value, scale takes a multiplier, position takes a percent. audio_device takes an id from get_player_state. load_external takes kind (audio or subtitle) and an absolute local file in path.", Actions: []string{"select", "visibility", "delay", "scale", "position", "audio_device", "load_external"}, Properties: object{"kind": str, "trackId": integer, "enabled": enabled, "value": value, "id": str, "path": str}},
		{Name: "control_player_av", Description: "Adjust the video's aspect ratio or crop (text, empty resets), rotation (degrees in value), mirror/flip/hardware_decoding/deinterlace (enabled), video equalizer (kind brightness/contrast/saturation/gamma/hue and value -100..100), audio equalizer (10 gains in dB), or the current audio/video filters (kind and index, plus toIndex for move).", Actions: []string{"aspect", "crop", "rotate", "mirror", "flip", "hardware_decoding", "deinterlace", "video_eq", "reset_video_eq", "audio_eq", "reset_audio_eq", "toggle_filter", "remove_filter", "move_filter"}, Properties: object{"text": str, "value": value, "enabled": enabled, "kind": str, "index": integer, "toIndex": integer, "gains": object{"type": "array", "items": value, "minItems": 10, "maxItems": 10}}},
		{Name: "control_player_capture", Description: "Take a screenshot of the current frame (enabled includes subtitles), start a local recording (kind video, audio, stream or live), or stop the current recording. Captures use the user's screenshot and recording preferences.", Actions: []string{"screenshot", "start_recording", "stop_recording"}, Properties: object{"enabled": enabled, "kind": str}},
		{Name: "control_player_window", Description: "Inspect or control this window. fullscreen, on_top, pip, video_fill and controls take enabled. scale uses a multiplier; actual_size restores the video size; set_bounds takes geometry with x, y, width, height in DIPs (only fields to change). panel takes kind: transcript, overview, playlist, plugins, markers, audio, subtitles, secondary_subtitles, chapters, sources, network, speed, volume, quick_settings, online_subtitles, video_settings, audio_filters, video_filters, inspector, or none.", Actions: []string{"state", "fullscreen", "on_top", "pip", "video_fill", "controls", "minimize", "maximize", "restore", "focus", "close", "scale", "actual_size", "set_bounds", "panel", "music_mode"}, Properties: object{"enabled": enabled, "value": value, "kind": str, "geometry": geometry}},
	}
}

func IsPlaybackWindowTool(name string) bool {
	switch name {
	case "seek_player", "select_video", "get_player_state", "control_playback", "control_player_playlist", "control_player_tracks",
		"control_player_av", "control_player_capture", "control_player_window":
		return true
	}
	return false
}
