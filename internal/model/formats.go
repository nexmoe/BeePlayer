package model

// The format catalog combines IINA's document and UTI extensions, its playback
// and subtitle lists, and common additional formats. Treat these slices as read-only.

// VideoExtensions lists video containers, elementary streams, and animations.
var VideoExtensions = []string{
	"3g2", "3gp", "3gp2", "3gpp", "amv", "apng", "asf", "av1", "avi", "dat",
	"divx", "dv", "f4p", "f4v", "flv", "gif", "h264", "h265", "hevc", "m1v",
	"m2p", "m2ts", "m2v", "m4v", "mcf", "mk3d", "mkv", "moov", "mov", "mp4",
	"mpeg", "mpeg1", "mpeg2", "mpeg4", "mpg", "mpv", "mt2s", "mts", "mxf",
	"ogm", "ogv", "ps", "qt", "rm", "rmvb", "swf", "ts", "vob", "webm",
	"webp", "wmv", "wtv", "xvid", "yuv",
}

// AudioExtensions lists audio containers and elementary streams.
var AudioExtensions = []string{
	"a52", "aa3", "aac", "ac3", "acm", "aif", "aiff", "alac", "ape", "caf",
	"dff", "dsf", "dts", "dtshd", "eac3", "f4a", "f4b", "flac", "m2a",
	"m4a", "m4b", "mka", "mogg", "mp1", "mp2", "mp3", "mpa", "mpg3", "oga",
	"ogg", "opus", "pcm", "ra", "ram", "tak", "thd", "tta", "vox", "wav",
	"wma", "wv", "xm",
}

// PlaylistExtensions lists playlists and cue sheets.
var PlaylistExtensions = []string{"cue", "m3u", "m3u8", "pls"}

// SubtitleExtensions lists formats accepted as external subtitle tracks.
var SubtitleExtensions = []string{
	"aqt", "ass", "idx", "js", "jss", "lrc", "mks", "mpl", "rt", "scc", "smi",
	"srt", "ssa", "sub", "sup", "txt", "utf", "utf-8", "utf8", "vtt",
}

// PluginExtensions lists IINA-compatible plugin directories and packages.
var PluginExtensions = []string{"iinaplgz", "iinaplugin"}
