package ipc

// MediaToolKeywords describes user-facing intents for desktop tool discovery.
func MediaToolKeywords(name string) []string {
	switch name {
	case "player_subtitle_search":
		return []string{"找字幕", "字幕匹配", "在线字幕", "中文字幕"}
	case "player_subtitle_apply":
		return []string{"下载字幕", "加载字幕", "挂载字幕", "切换字幕"}
	case "media_links":
		return []string{"链接", "分享影片"}
	case "media_search":
		return []string{"找片", "哪里能看", "有没有这部", "跨源搜索"}
	case "catalog_detail", "library_get":
		return []string{"选集", "第几季", "第二季", "第三集", "剧集列表", "影片详情"}
	case "library_play", "catalog_play":
		return []string{"播放", "播第", "第二季第三集"}
	case "library_continue", "library_resume":
		return []string{"接着看", "继续观看", "续播", "上次看到"}
	case "library_list":
		return []string{"收藏", "最近入库", "没看过", "按类型", "科幻片"}
	case "library_set_state":
		return []string{"添加收藏", "取消收藏", "标为已看", "标为未看"}
	case "library_history":
		return []string{"观看记录", "播放历史", "最近看过"}
	case "player_playlist", "player_playlist_edit":
		return []string{"队列", "播放列表", "排进", "下一部"}
	case "player_transcript", "player_transcripts":
		return []string{"台词", "字幕", "字幕搜索", "总结这一段"}
	case "player_chapters":
		return []string{"章节", "章节点"}
	case "player_capture":
		return []string{"截图", "截一张", "视频帧"}
	case "player_clip":
		return []string{"剪片", "裁剪", "导出片段"}
	case "cast_devices", "cast_status", "cast_control":
		return []string{"投屏", "客厅电视", "投到电视"}
	case "source_scan_start", "source_scan_status", "source_scan_cancel":
		return []string{"扫描媒体库", "刷新来源", "扫描进度"}
	case "download_start", "download_get", "download_control":
		return []string{"下载", "离线", "下载进度"}
	default:
		return nil
	}
}
