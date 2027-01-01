package library

import (
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
)

const (
	YouTubeID  = "youtube"
	BilibiliID = "bilibili"
)

type YTDLPInfo struct {
	ID           string   `json:"id"`
	ExtractorKey string   `json:"extractor_key"`
	Extractor    string   `json:"extractor"`
	Title        string   `json:"title"`
	Uploader     string   `json:"uploader"`
	Channel      string   `json:"channel"`
	Creator      string   `json:"creator"`
	UploadDate   string   `json:"upload_date"`
	Description  string   `json:"description"`
	Duration     float64  `json:"duration"`
	Thumbnail    string   `json:"thumbnail"`
	WebpageURL   string   `json:"webpage_url"`
	Width        int      `json:"width"`
	Height       int      `json:"height"`
	VCodec       string   `json:"vcodec"`
	ACodec       string   `json:"acodec"`
	Tags         []string `json:"tags"`
	Categories   []string `json:"categories"`
}

func ParseYTDLPInfo(r io.Reader) (YTDLPInfo, error) {
	const limit = 16 << 20
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return YTDLPInfo{}, err
	}
	if len(data) > limit {
		return YTDLPInfo{}, errors.New("yt-dlp info JSON exceeds size limit")
	}
	var info *YTDLPInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return YTDLPInfo{}, err
	}
	if info == nil {
		return YTDLPInfo{}, errors.New("expected a yt-dlp info JSON object")
	}
	info.Title = html.UnescapeString(info.Title)
	info.Description = html.UnescapeString(info.Description)
	info.Uploader = html.UnescapeString(info.Uploader)
	info.Channel = html.UnescapeString(info.Channel)
	info.Creator = html.UnescapeString(info.Creator)
	return *info, nil
}

type WebVideoFilename struct {
	Title, Creator, Platform, VideoID, Resolution, VideoCodec string
}

var (
	youtubeVideoID  = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	bilibiliVideoID = regexp.MustCompile(`^BV1[A-Za-z0-9]{9}$`)
	bracketID       = regexp.MustCompile(`\s*\[([A-Za-z0-9_-]+)\]$`)
	parenthesized   = regexp.MustCompile(`\s*\(([^()]*)\)$`)
	videoHeight     = regexp.MustCompile(`^([0-9]{3,4})p(?:[0-9]{2,3})?$`)
	webCodec        = regexp.MustCompile(`^(?:av\.\d+|av01(?:\.[a-z0-9.]+)?|avc[13](?:\.[a-z0-9.]+)?|(?:hevc|hvc1|hev1|vp0?[89])(?:\.[a-z0-9.]+)?)$`)
	releaseID       = regexp.MustCompile(`(?i)^(?:\d{3,4}p.*|(?:4k|8k|web-?dl|webrip|bluray|remux|x26[45]|h26[45]|hevc|hdr10)(?:[0-9_-].*)?|(?:bluray|remux)\d{3,4}p)$`)
	formatSuffix    = regexp.MustCompile(`(?i)\.f[0-9]{2,}$`)
	genericVideoID  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
)

func mediaStem(filename string) string {
	base := path.Base(strings.ReplaceAll(filename, "\\", "/"))
	if ext := path.Ext(base); videoExtension(ext) {
		base = strings.TrimSuffix(base, ext)
	}
	return strings.TrimSpace(base)
}

func downloaderStems(stem string) []string {
	if prefix := formatSuffix.ReplaceAllString(stem, ""); prefix != "" && prefix != stem {
		return []string{stem, prefix}
	}
	return []string{stem}
}

// ParseWebVideoFilename preserves the name's punctuation and reports whether a
// recognized downloader suffix or external ID was present.
func ParseWebVideoFilename(filename string) (WebVideoFilename, bool) {
	stem := mediaStem(filename)
	stems := downloaderStems(stem)
	title := stems[len(stems)-1]
	vidbee := strings.HasSuffix(strings.ToLower(title), " via vidbee")
	if vidbee {
		title = strings.TrimSpace(title[:len(title)-len(" via VidBee")])
	}
	var video WebVideoFilename
	found := vidbee
	if match := bracketID.FindStringSubmatchIndex(title); match != nil && match[0] > 0 {
		id := title[match[2]:match[3]]
		switch {
		case bilibiliVideoID.MatchString(id):
			video.Platform, video.VideoID = BilibiliID, id
		case youtubeVideoID.MatchString(id) && !releaseID.MatchString(id):
			video.Platform, video.VideoID = YouTubeID, id
		}
		if video.VideoID != "" {
			title, found = strings.TrimSpace(title[:match[0]]), true
		}
	}
	if match := parenthesized.FindStringSubmatchIndex(title); match != nil && match[0] > 0 {
		result := video
		fields := strings.Split(title[match[2]:match[3]], ",")
		for _, value := range fields {
			value = strings.TrimSpace(value)
			lower := strings.ToLower(value)
			switch {
			case bilibiliVideoID.MatchString(value):
				result.Platform, result.VideoID = BilibiliID, value
			case extractorPlatform(lower) != "" && (lower != "generic" && lower != "web" || len(fields) > 1):
				if platform := extractorPlatform(lower); platform != result.Platform {
					result.Platform, result.VideoID = platform, ""
				}
			case videoHeight.MatchString(lower):
				height, _ := strconv.Atoi(videoHeight.FindStringSubmatch(lower)[1])
				result.Resolution = resolutionLabel(0, height)
			case lower == "4k" || lower == "8k":
				result.Resolution = strings.ToUpper(lower)
			case webCodec.MatchString(lower):
				result.VideoCodec = lower
			}
		}
		if len(fields) > 1 && result.Platform == YouTubeID && result.VideoID == "" {
			if id := strings.TrimSpace(fields[len(fields)-1]); youtubeVideoID.MatchString(id) && !releaseID.MatchString(id) {
				result.VideoID = id
			}
		}
		prefix := strings.TrimSpace(title[:match[0]])
		creatorSeparator := strings.LastIndex(prefix, " - ")
		if result.Platform == "web" && creatorSeparator >= 0 {
			host := strings.TrimSpace(prefix[creatorSeparator+len(" - "):])
			if platform, _ := ExtractPlatformID("https://" + host); platform != "" && platform != "web" {
				result.Platform = platform
			}
		}
		if len(fields) >= 4 && result.VideoID == "" && (result.Platform == "xiaoyuzhou" || result.Platform == "web") {
			if id := strings.TrimSpace(fields[len(fields)-1]); genericVideoID.MatchString(id) {
				result.VideoID = id
			}
		}
		technical := result.Resolution != "" && result.VideoCodec != ""
		explicit := result.VideoID != "" && result.VideoID != video.VideoID || result.Platform != "" && result.Platform != video.Platform
		if explicit || technical && (creatorSeparator >= 0 || found) || vidbee && (result.Resolution != "" || result.VideoCodec != "") {
			title, video, found = prefix, result, true
			if creatorSeparator >= 0 && len(fields) > 1 {
				title = strings.TrimSpace(prefix[:creatorSeparator])
				video.Creator = strings.TrimSpace(prefix[creatorSeparator+len(" - "):])
				if platform, _ := ExtractPlatformID("https://" + video.Creator); platform != "web" && platform == video.Platform {
					video.Creator = ""
				}
			}
		}
	}
	if video.Platform == "" && found {
		video.Platform = "web"
	}
	if !found {
		title = stem
	}
	video.Title = title
	return video, found
}

func extractorPlatform(extractor string) string {
	name, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(extractor)), ":")
	switch name {
	case "youtube", "youtu.be":
		return YouTubeID
	case "bilibili", "bilibili.com", "b23.tv":
		return BilibiliID
	case "xiaoyuzhou", "xiaoyuzhoufm", "xiaoyuzhoufm.com":
		return "xiaoyuzhou"
	case "vimeo", "dailymotion", "tiktok", "douyin":
		return name
	case "generic", "web":
		return "web"
	}
	return ""
}

func onDomain(host, domain string) bool {
	return host == domain || strings.HasSuffix(host, "."+domain)
}

// ExtractPlatformID accepts original HTTP(S) links. A short-link token is
// useful for indexing, even when it cannot be used by a detail endpoint.
func ExtractPlatformID(rawURL string) (platform, videoID string) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	first := parts[0]
	second := ""
	if len(parts) > 1 {
		second = parts[1]
	}
	switch {
	case onDomain(host, "youtube.com"), onDomain(host, "youtube-nocookie.com"), host == "youtu.be":
		switch {
		case host == "youtu.be":
			videoID = first
		case first == "watch":
			videoID = u.Query().Get("v")
		case first == "shorts" || first == "embed" || first == "live":
			videoID = second
		}
		if !youtubeVideoID.MatchString(videoID) {
			videoID = ""
		}
		return YouTubeID, videoID
	case onDomain(host, "bilibili.com"):
		if first == "video" && bilibiliVideoID.MatchString(second) {
			return BilibiliID, second
		}
		return BilibiliID, ""
	case host == "b23.tv":
		return BilibiliID, first
	case onDomain(host, "xiaoyuzhoufm.com"):
		if first == "episode" || first == "podcast" {
			return "xiaoyuzhou", second
		}
		return "xiaoyuzhou", ""
	}
	for _, platform := range []string{"vimeo", "dailymotion", "tiktok", "douyin"} {
		if onDomain(host, platform+".com") {
			return platform, ""
		}
	}
	return "web", ""
}

func canonicalWebVideoURL(platform, id string) string {
	switch {
	case platform == YouTubeID && youtubeVideoID.MatchString(id):
		return "https://www.youtube.com/watch?v=" + id
	case platform == BilibiliID && bilibiliVideoID.MatchString(id):
		return "https://www.bilibili.com/video/" + id
	}
	return ""
}

func resolutionLabel(width, height int) string {
	long, short := max(width, height), min(width, height)
	if short <= 0 {
		// Some sidecars and filename tags give the vertical resolution alone.
		long, short = 0, long
	}
	switch {
	case long >= 3840 || short >= 2160:
		return "4K"
	case long >= 2560 || short >= 1440:
		return "1440p"
	case long >= 1920 || short >= 1080:
		return "1080p"
	case long >= 1280 || short >= 720:
		return "720p"
	case short > 0:
		return strconv.Itoa(short) + "p"
	default:
		return ""
	}
}
