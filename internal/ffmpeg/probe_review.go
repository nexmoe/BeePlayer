package ffmpeg

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ReviewProbeResult describes the primary playable picture and all audio
// tracks. Stream maps use ffprobe indices, including data tracks such as tmcd.
// Unknown rates and depths are zero. DropFrame follows the source timecode,
// since a fractional frame rate alone does not imply drop-frame numbering.
type ReviewProbeResult struct {
	Timecode          string         `json:"timecode"`
	ReelName          string         `json:"reel_name"`
	ContainerTimecode string         `json:"container_timecode"`
	ContainerReelName string         `json:"container_reel_name"`
	StreamTimecodes   map[int]string `json:"stream_timecodes"`
	StreamReelNames   map[int]string `json:"stream_reel_names"`
	FPSNum            int            `json:"fps_num"`
	FPSDen            int            `json:"fps_den"`
	DropFrame         bool           `json:"drop_frame"`

	CodecName         string `json:"codec_name"`
	Profile           string `json:"profile"`
	PixFmt            string `json:"pix_fmt"`
	BitDepth          int    `json:"bit_depth"`
	ChromaSubsampling string `json:"chroma_subsampling"`
	ColorPrimaries    string `json:"color_primaries"`
	ColorTransfer     string `json:"color_transfer"`
	ColorSpace        string `json:"color_space"`
	ColorRange        string `json:"color_range"`
	HDRFormat         string `json:"hdr_format"`
	DoviProfile       int    `json:"dv_profile"`
	// Keep the complete payload (mastering display, content light levels,
	// Dolby Vision configuration, dynamic HDR metadata, etc.).
	SideData       []map[string]any    `json:"side_data_list"`
	CameraMake     string              `json:"make"`
	CameraModel    string              `json:"model"`
	CameraMetadata map[string]string   `json:"camera_metadata"`
	AudioStreams   []ReviewAudioStream `json:"audio_streams"`
}

type ReviewAudioStream struct {
	Index         int    `json:"index"`
	Codec         string `json:"codec"`
	Channels      int    `json:"channels"`
	ChannelLayout string `json:"channel_layout"`
	SampleRate    int    `json:"sample_rate"`
}

// ProbeReviewMetadata uses the same tool discovery, cancellation, output
// bounds and network input restrictions as the thumbnail probe.
func (c *Controller) ProbeReviewMetadata(ctx context.Context, mediaPath string) (*ReviewProbeResult, error) {
	path, err := thumbnailInput(mediaPath)
	if err != nil {
		return nil, err
	}
	args := []string{"-v", "error", "-show_format", "-show_streams", "-of", "json"}
	args = append(args, thumbnailInputOptions(path)...)
	data, err := runTool(ctx, c.FFprobe, "ffprobe", 16<<20, nil, append(args, "-i", path)...)
	if err != nil {
		return nil, err
	}
	return parseReviewProbeJSON(data)
}

type reviewStream struct {
	stream
	CodecTag       string `json:"codec_tag_string"`
	Profile        string
	PixFmt         string           `json:"pix_fmt"`
	RawBits        json.RawMessage  `json:"bits_per_raw_sample"`
	SampleBits     json.RawMessage  `json:"bits_per_sample"`
	ColorPrimaries string           `json:"color_primaries"`
	ColorSpace     string           `json:"color_space"`
	ColorRange     string           `json:"color_range"`
	SideDataList   []map[string]any `json:"side_data_list"`
	Channels       int
	ChannelLayout  string          `json:"channel_layout"`
	SampleRate     json.RawMessage `json:"sample_rate"`
}

// ffprobe emits some integer fields as decimal strings and others as numbers.
func probePositiveInt(raw json.RawMessage) int {
	value, err := strconv.Atoi(strings.Trim(string(raw), `"`))
	if err != nil || value < 1 {
		return 0
	}
	return value
}

func parseReviewProbeJSON(data []byte) (*ReviewProbeResult, error) {
	var raw struct {
		Format  *struct{ Tags probeTags }
		Streams []reviewStream
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("read ffprobe review metadata: %w", err)
	}
	if raw.Format == nil && raw.Streams == nil {
		return nil, fmt.Errorf("ffprobe omitted both format and streams")
	}
	result := &ReviewProbeResult{
		StreamTimecodes: make(map[int]string),
		StreamReelNames: make(map[int]string),
		CameraMetadata:  make(map[string]string),
	}
	var container probeTags
	if raw.Format != nil {
		container = raw.Format.Tags
		result.ContainerTimecode = reviewTimecode(container)
		result.ContainerReelName = strings.TrimSpace(container.get("reel_name"))
	}
	var video *reviewStream
	var trackTC, trackReel, otherTC, otherReel string
	for i := range raw.Streams {
		s := &raw.Streams[i]
		tc := reviewTimecode(s.Tags)
		reel := strings.TrimSpace(s.Tags.get("reel_name"))
		if tc != "" {
			result.StreamTimecodes[s.Index] = tc
		}
		if reel != "" {
			result.StreamReelNames[s.Index] = reel
		}
		if s.Type == "video" && (s.Disposition.Attached != 0 || s.Disposition.Timed != 0) {
			continue
		}
		result.collectCameraTags(s.Tags)
		switch s.Type {
		case "video":
			if video == nil || video.Disposition.Default == 0 && s.Disposition.Default != 0 {
				video = s
			}
		case "audio":
			result.AudioStreams = append(result.AudioStreams, ReviewAudioStream{
				Index: s.Index, Codec: s.Codec, Channels: s.Channels,
				ChannelLayout: s.ChannelLayout, SampleRate: probePositiveInt(s.SampleRate),
			})
		case "data":
			if s.CodecTag == "tmcd" || s.Codec == "tmcd" {
				trackTC = firstReviewValue(trackTC, tc)
				trackReel = firstReviewValue(trackReel, reel)
			}
		}
		otherTC = firstReviewValue(otherTC, tc)
		otherReel = firstReviewValue(otherReel, reel)
	}
	// Prefer explicit video metadata, followed by the timecode track and
	// container. Retain auxiliary track tags even when they disagree.
	result.Timecode = firstReviewValue(trackTC, result.ContainerTimecode, otherTC)
	result.ReelName = firstReviewValue(trackReel, result.ContainerReelName, otherReel)
	result.collectCameraTags(container)
	if video != nil {
		result.setReviewVideo(video)
	}
	result.DropFrame = strings.Contains(result.Timecode, ";")
	return result, nil
}

func firstReviewValue(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func reviewTimecode(tags probeTags) string {
	return firstReviewValue(tags.get("timecode"), tags.get("material_package_timecode"), tags.get("source_package_timecode"))
}

func (r *ReviewProbeResult) collectCameraTags(tags probeTags) {
	for k, v := range tags {
		key := strings.ToLower(k)
		if key == "encoder" || key == "handler_name" || key == "make" || key == "model" ||
			strings.HasPrefix(key, "com.sony.") || strings.HasPrefix(key, "com.apple.") ||
			strings.HasPrefix(key, "com.canon.") || strings.HasPrefix(key, "com.dji.") {
			r.CameraMetadata[key] = v
		}
	}
	r.CameraMake = firstReviewValue(tags.get("make"), tags.get("com.apple.quicktime.make"), tags.get("com.sony.make"), tags.get("com.canon.make"), tags.get("com.dji.make"), r.CameraMake)
	r.CameraModel = firstReviewValue(tags.get("model"), tags.get("com.apple.quicktime.model"), tags.get("com.sony.model"), tags.get("com.canon.model"), tags.get("com.dji.model"), r.CameraModel)
}

func (r *ReviewProbeResult) setReviewVideo(s *reviewStream) {
	r.Timecode = firstReviewValue(reviewTimecode(s.Tags), r.Timecode)
	r.ReelName = firstReviewValue(s.Tags.get("reel_name"), r.ReelName)
	r.collectCameraTags(s.Tags)
	r.FPSNum, r.FPSDen = reviewFrameRate(s.AverageFPS, s.BaseFPS)
	r.CodecName, r.Profile, r.PixFmt = s.Codec, s.Profile, s.PixFmt
	r.BitDepth, r.ChromaSubsampling = reviewPixelFormat(s.PixFmt)
	if bits := probePositiveInt(s.RawBits); bits > 0 {
		r.BitDepth = bits
	} else if bits := probePositiveInt(s.SampleBits); bits > 0 && bits <= 16 {
		r.BitDepth = bits
	}
	r.ColorPrimaries, r.ColorTransfer, r.ColorSpace, r.ColorRange = s.ColorPrimaries, s.ColorTransfer, s.ColorSpace, s.ColorRange
	r.HDRFormat, _ = s.hdr()
	r.SideData = s.SideDataList
	for _, side := range r.SideData {
		kind, _ := side["side_data_type"].(string)
		kind = strings.ToLower(kind)
		profile, _ := strconv.Atoi(fmt.Sprint(side["dv_profile"]))
		if profile > 0 || strings.Contains(kind, "dovi") || strings.Contains(kind, "dolby vision") {
			r.HDRFormat = "Dolby Vision"
			if profile > 0 {
				r.DoviProfile = profile
			}
		}
	}
}

func reviewFrameRate(rates ...string) (int, int) {
	for _, rate := range rates {
		a, b, ok := strings.Cut(strings.TrimSpace(rate), "/")
		if !ok {
			b = "1"
		}
		num, errNum := strconv.Atoi(a)
		den, errDen := strconv.Atoi(b)
		if errNum == nil && errDen == nil && num > 0 && den > 0 {
			return num, den
		}
	}
	return 0, 0
}

var reviewPixelDepth = regexp.MustCompile(`(?:p|gray|xyz|x2rgb|x2bgr|p[024]|y2|v2|f)(9|10|12|14|16|32)(?:le|be)?$`)

func reviewPixelFormat(format string) (depth int, chroma string) {
	f := strings.ToLower(format)
	switch {
	case strings.Contains(f, "420"), strings.HasPrefix(f, "p0"), f == "nv12", f == "nv21":
		chroma = "4:2:0"
	case strings.Contains(f, "422"), strings.HasPrefix(f, "p2"), strings.HasPrefix(f, "y2"), f == "nv16", f == "v210":
		chroma = "4:2:2"
	case strings.Contains(f, "444"), strings.HasPrefix(f, "p4"), strings.HasPrefix(f, "gbr"), strings.Contains(f, "rgb"), strings.Contains(f, "bgr"), strings.HasPrefix(f, "xyz"):
		chroma = "4:4:4"
	}
	if match := reviewPixelDepth.FindStringSubmatch(f); match != nil {
		depth, _ = strconv.Atoi(match[1])
	} else if chroma == "4:4:4" && (strings.Contains(f, "48") || strings.Contains(f, "64")) {
		depth = 16
	} else if chroma != "" || f == "gray" {
		depth = 8
	}
	return depth, chroma
}
