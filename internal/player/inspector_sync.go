package player

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

// InspectorTrack captures detailed MediaInfo-style per-stream metadata parsed
// from libmpv's track-list property.
type InspectorTrack struct {
	ID               int
	SourceID         int64
	Type             model.TrackType
	Title            string
	Lang             string
	Codec            string
	DecoderDesc      string
	DemuxW           int
	DemuxH           int
	DemuxFPS         float64
	DemuxChannels    string
	DemuxSampleRate  int
	DemuxBitrate     int64
	Default          bool
	Forced           bool
	External         bool
	ExternalFilename string
	Selected         bool
	AlbumArt         bool
}

// InspectorSystemInfo holds cached host hardware, OS, and Go runtime diagnostics.
type InspectorSystemInfo struct {
	OS          string
	OSVersion   string
	Arch        string
	CPU         string
	LogicalCPUs int
	GPU         string
	RAMBytes    uint64
	GoVersion   string
	HeapAlloc   uint64
	SysMem      uint64
}

var cachedHardwareInfo = sync.OnceValue(func() platform.SystemDetails {
	return platform.NewPlatformExtras().SystemInfo()
})

// ReadInspectorSystemInfo returns cached host OS/CPU/GPU/RAM details paired with
// lightweight Go process memory statistics. Safe and fast to call without blocking.
func ReadInspectorSystemInfo() InspectorSystemInfo {
	hw := cachedHardwareInfo()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	osName := hw.OS
	if osName == "" {
		osName = runtime.GOOS
	}
	logicalCPUs := hw.LogicalCPUs
	if logicalCPUs <= 0 {
		logicalCPUs = runtime.NumCPU()
	}
	return InspectorSystemInfo{
		OS:          osName,
		OSVersion:   hw.OSVersion,
		Arch:        runtime.GOARCH,
		CPU:         hw.CPU,
		LogicalCPUs: logicalCPUs,
		GPU:         hw.GPU,
		RAMBytes:    hw.RAMBytes,
		GoVersion:   runtime.Version(),
		HeapAlloc:   ms.HeapAlloc,
		SysMem:      ms.Sys,
	}
}

// InspectorSnapshot combines the usual playback state with properties sampled
// only while the Inspector is open.
type InspectorSnapshot struct {
	Snapshot
	ResumePlayback, ResumePlaybackKnown                                bool
	VideoDecoder, AudioDecoder, VideoOutput, AudioOutput, AudioFormat  string
	PixelFormat, HardwarePixelFormat, Primaries, Transfer, ColorMatrix string
	ColorLevels, OutputColorSpace, Comment                             string
	ChapterCount, EditionCount, DecoderDroppedFrames, MistimedFrames   int64
	CacheBytes, CacheSpeed                                             int64
	DisplayFPS, EstimatedDisplayFPS, TotalAVSync, SignalPeak           float64
	WatchLaterFile, WatchLaterContents, WatchLaterError                string
	Watched                                                            map[string]string
	TrackSourceIDs                                                     map[string]int64

	// Pipeline & runtime versions
	Demuxer          string
	MPVVersion       string
	FFmpegVersion    string
	AudioDevice      string
	AudioDeviceDesc  string
	VideoFilterChain string
	AudioFilterChain string

	// Video Input -> Output pipeline
	VideoOutWidth       int
	VideoOutHeight      int
	VideoOutPixelFormat string
	VideoOutAspect      float64
	VideoBitDepth       int
	VideoOutPrimaries   string
	VideoOutTransfer    string

	// Audio Input -> Output pipeline
	AudioOutSampleRate   int
	AudioOutFormat       string
	AudioOutChannels     string
	AudioChannelCount    int
	AudioOutChannelCount int

	// Rich container metadata & MediaInfo-style detailed tracks
	Metadata       map[string]string
	DetailedTracks []InspectorTrack
}

// ReadInspector fetches live properties and resolves the resume file through
// mpv's own path and watch-later directory properties.
func (c *Core) ReadInspector(watch ...string) InspectorSnapshot {
	out := InspectorSnapshot{Snapshot: c.Info.Snapshot()}
	if c.MPV == nil {
		return out
	}
	str := func(key string) string { value, _ := c.MPV.GetString(key); return value }
	integer := func(key string) int64 { value, _ := c.MPV.GetInt(key); return value }
	number := func(key string) float64 { value, _ := c.MPV.GetDouble(key); return value }

	path := str("path")
	if path != "" {
		out.CurrentURL = path
	}
	if node, err := c.MPV.GetNode("track-list"); err == nil {
		out.DetailedTracks, out.TrackSourceIDs = parseInspectorTracks(node)
	}
	if node, err := c.MPV.GetNode("metadata"); err == nil {
		out.Metadata = parseInspectorMetadata(node)
	}

	out.MediaTitle = str("media-title")
	out.FileFormat = str("file-format")
	out.FileSize = integer("file-size")
	resume, resumeErr := c.MPV.GetFlag("options/resume-playback")
	out.ResumePlayback, out.ResumePlaybackKnown = resume, resumeErr == nil
	out.Comment = str("metadata/by-key/comment")
	if out.Comment == "" && len(out.Metadata) > 0 {
		out.Comment = out.Metadata["comment"]
	}
	out.Duration = number("duration")
	out.ChapterCount = integer("chapters")
	out.EditionCount = integer("editions")

	// Pipeline & versions
	out.Demuxer = str("current-demuxer")
	out.MPVVersion = str("mpv-version")
	out.FFmpegVersion = str("ffmpeg-version")
	out.AudioDevice = str("audio-device")
	out.VideoFilterChain = str("vf")
	out.AudioFilterChain = str("af")

	out.VideoCodec = str("current-tracks/video/codec")
	out.AudioCodec = str("current-tracks/audio/codec")
	out.VideoDecoder = firstInspectorValue(str("video-codec"), str("current-tracks/video/decoder-desc"))
	out.AudioDecoder = firstInspectorValue(str("audio-codec"), str("current-tracks/audio/decoder-desc"))
	out.HWDecCurrent = str("hwdec-current")
	out.VideoOutput = str("current-vo")
	out.AudioOutput = str("current-ao")
	out.AudioDeviceDesc = resolveAudioDeviceDesc(out.AudioDevice, out.AudioOutput, out.AudioDevices)

	// Video input -> output
	out.VideoWidth, out.VideoHeight = int(integer("width")), int(integer("height"))
	out.VideoOutWidth, out.VideoOutHeight = int(integer("video-out-params/w")), int(integer("video-out-params/h"))
	if aspect := number("video-params/aspect"); aspect > 0 {
		out.VideoAspect = aspect
	}
	out.VideoOutAspect = number("video-out-params/aspect")
	out.VideoBitrate = integer("video-bitrate")
	out.PixelFormat = str("video-params/pixelformat")
	out.HardwarePixelFormat = str("video-params/hw-pixelformat")
	out.VideoOutPixelFormat = str("video-out-params/pixelformat")
	out.VideoBitDepth = InferPixelFormatBitDepth(out.PixelFormat, out.HardwarePixelFormat)
	out.Primaries = str("video-params/primaries")
	// mpv calls the transfer characteristic “gamma”.
	out.Transfer = str("video-params/gamma")
	out.ColorMatrix = str("video-params/colormatrix")
	out.ColorLevels = str("video-params/colorlevels")
	out.SignalPeak = number("video-params/sig-peak")
	out.VideoOutPrimaries = str("video-out-params/primaries")
	out.VideoOutTransfer = str("video-out-params/gamma")
	out.OutputColorSpace = strings.Trim(strings.Join([]string{
		out.VideoOutPrimaries, out.VideoOutTransfer,
	}, " "), " ")

	// Audio input -> output
	out.AudioBitrate = integer("audio-bitrate")
	out.AudioFormat = str("audio-params/format")
	out.SampleRate = int(integer("audio-params/samplerate"))
	out.Channels = str("audio-params/channels")
	out.AudioChannelCount = int(integer("audio-params/channel-count"))
	out.AudioOutSampleRate = int(integer("audio-out-params/samplerate"))
	out.AudioOutFormat = str("audio-out-params/format")
	out.AudioOutChannels = str("audio-out-params/channels")
	out.AudioOutChannelCount = int(integer("audio-out-params/channel-count"))

	// Live telemetry
	out.FPS = number("container-fps")
	out.EstimatedFPS = number("estimated-vf-fps")
	out.DisplayFPS = number("display-fps")
	out.EstimatedDisplayFPS = number("estimated-display-fps")
	out.AVSync = number("avsync")
	out.TotalAVSync = number("total-avsync-change")
	out.DroppedFrames = integer("frame-drop-count")
	out.DecoderDroppedFrames = integer("decoder-frame-drop-count")
	out.MistimedFrames = integer("mistimed-frame-count")
	out.CacheBytes = integer("demuxer-cache-state/total-bytes")
	if out.CacheBytes == 0 {
		out.CacheBytes = integer("demuxer-cache-state/fw-bytes")
	}
	out.CacheSpeed = integer("demuxer-cache-state/raw-input-rate")
	out.DemuxCacheDuration = number("demuxer-cache-state/cache-duration")

	if len(watch) != 0 {
		out.Watched = make(map[string]string, len(watch))
		for _, name := range watch {
			out.Watched[name] = str(name)
		}
	}
	out.WatchLaterHash = ""
	if path != "" {
		ignorePath, _ := c.MPV.GetFlag("options/ignore-path-in-watch-later-config")
		out.WatchLaterHash = InspectorWatchLaterHash(out.CurrentURL, ignorePath)
		dir := str("current-watch-later-dir")
		if dir == "" {
			// Older libmpv versions do not expose the resolved state directory.
			dir = str("options/watch-later-dir")
			if strings.HasPrefix(dir, "~~") {
				dir = ""
			}
		}
		if dir != "" {
			out.readResumeFile(filepath.Join(dir, out.WatchLaterHash))
		}
	}
	return out
}

func resolveAudioDeviceDesc(device, currentAO string, devices []model.AudioDevice) string {
	if device != "" {
		for _, d := range devices {
			if d.Name == device && d.Desc != "" {
				return d.Desc
			}
		}
	}
	return currentAO
}

// InferPixelFormatBitDepth infers component bit depth (8, 10, 12, 16) from mpv
// pixelformat and hw-pixelformat strings. Returns 0 when unknown.
func InferPixelFormatBitDepth(pixelFormat, hwPixelFormat string) int {
	for _, candidate := range []string{hwPixelFormat, pixelFormat} {
		if depth := pixelFormatBitDepth(candidate); depth > 0 {
			return depth
		}
	}
	return 0
}

func pixelFormatBitDepth(raw string) int {
	f := strings.ToLower(strings.TrimSpace(raw))
	if f == "" {
		return 0
	}
	// Skip opaque hardware wrapper identifiers without embedded bit-depth info.
	switch f {
	case "videotoolbox", "d3d11", "dxva2_vld", "cuda", "vaapi", "vulkan", "vdpau", "mediacodec", "drm_prime", "opencl", "qsv":
		return 0
	}
	switch {
	case strings.Contains(f, "p16"), strings.Contains(f, "016"), strings.Contains(f, "rgb48"), strings.Contains(f, "rgba64"), strings.Contains(f, "bgra64"), strings.Contains(f, "gray16"), strings.Contains(f, "ayuv64"), strings.Contains(f, "f16"):
		return 16
	case strings.Contains(f, "p14"), strings.Contains(f, "014"):
		return 14
	case strings.Contains(f, "p12"), strings.Contains(f, "012"), strings.Contains(f, "gray12"):
		return 12
	case strings.Contains(f, "p10"), strings.Contains(f, "010"), strings.Contains(f, "210"), strings.Contains(f, "rgb10"), strings.Contains(f, "bgr10"), strings.Contains(f, "gray10"), strings.Contains(f, "x2rgb10"), strings.Contains(f, "x2bgr10"):
		return 10
	case strings.Contains(f, "p9"), strings.Contains(f, "gray9"):
		return 9
	case strings.HasPrefix(f, "yuv420p"), strings.HasPrefix(f, "yuvj420p"),
		strings.HasPrefix(f, "yuv422p"), strings.HasPrefix(f, "yuvj422p"),
		strings.HasPrefix(f, "yuv444p"), strings.HasPrefix(f, "yuvj444p"),
		strings.HasPrefix(f, "nv12"), strings.HasPrefix(f, "nv21"),
		strings.HasPrefix(f, "uyvy"), strings.HasPrefix(f, "yuyv"),
		f == "rgb24", f == "bgr24", f == "rgba", f == "bgra", f == "argb", f == "abgr",
		f == "rgb0", f == "bgr0", f == "0rgb", f == "0bgr", f == "gray", f == "gray8":
		return 8
	default:
		return 0
	}
}

func parseInspectorMetadata(node any) map[string]string {
	raw, ok := node.(map[string]any)
	if !ok || len(raw) == 0 {
		return nil
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		key := strings.ToLower(strings.TrimSpace(k))
		if key == "" || v == nil {
			continue
		}
		val := strings.TrimSpace(fmt.Sprint(v))
		if val == "" {
			continue
		}
		out[key] = val
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func parseInspectorTracks(node any) ([]InspectorTrack, map[string]int64) {
	items, _ := node.([]any)
	if len(items) == 0 {
		return nil, nil
	}
	tracks := make([]InspectorTrack, 0, len(items))
	sourceIDs := make(map[string]int64, len(items))
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		trackType := model.TrackType(nodeString(entry["type"]))
		id := int(nodeInt64(entry["id"]))
		srcID, hasSrcID := nodeInt64OK(entry["src-id"])
		if hasSrcID {
			sourceIDs[fmt.Sprintf("%s:%d", trackType, id)] = srcID
		}
		tracks = append(tracks, InspectorTrack{
			ID:               id,
			SourceID:         srcID,
			Type:             trackType,
			Title:            nodeString(entry["title"]),
			Lang:             nodeString(entry["lang"]),
			Codec:            nodeString(entry["codec"]),
			DecoderDesc:      nodeString(entry["decoder-desc"]),
			DemuxW:           int(nodeInt64(entry["demux-w"])),
			DemuxH:           int(nodeInt64(entry["demux-h"])),
			DemuxFPS:         nodeFloat64(entry["demux-fps"]),
			DemuxChannels:    nodeString(entry["demux-channels"]),
			DemuxSampleRate:  int(nodeInt64(entry["demux-samplerate"])),
			DemuxBitrate:     nodeInt64(entry["demux-bitrate"]),
			Default:          nodeBool(entry["default"]),
			Forced:           nodeBool(entry["forced"]),
			External:         nodeBool(entry["external"]),
			ExternalFilename: nodeString(entry["external-filename"]),
			Selected:         nodeBool(entry["selected"]),
			AlbumArt:         nodeBool(entry["albumart"]),
		})
	}
	if len(sourceIDs) == 0 {
		sourceIDs = nil
	}
	return tracks, sourceIDs
}

func nodeString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func nodeBool(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return false
}

func nodeInt64OK(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	case float64:
		return int64(n), true
	default:
		return 0, false
	}
}

func nodeInt64(v any) int64 {
	n, _ := nodeInt64OK(v)
	return n
}

func nodeFloat64(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case int:
		return float64(n)
	default:
		return 0
	}
}

func firstInspectorValue(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// InspectorWatchLaterHash uses mpv's normalized absolute path for local media
// and hashes protocol URLs byte-for-byte, even with ignore-path enabled.
func InspectorWatchLaterHash(path string, ignorePath bool) string {
	if path == "" {
		return ""
	}
	if scheme, _, ok := strings.Cut(path, "://"); ok && scheme != "" && filepath.VolumeName(path) == "" &&
		strings.IndexFunc(scheme, func(r rune) bool {
			return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-+", r)
		}) < 0 {
		return ComputeWatchLaterHash(path, false)
	}
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute
	}
	return ComputeWatchLaterHash(path, ignorePath)
}

func (out *InspectorSnapshot) readResumeFile(path string) {
	out.WatchLaterFile = path
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		out.WatchLaterError = err.Error()
		return
	}
	defer file.Close()
	const limit = 64 << 10
	stat, err := file.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		out.WatchLaterError = "Resume configuration is not a regular file"
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		out.WatchLaterError = err.Error()
		return
	}
	if len(data) > limit {
		out.WatchLaterError = "Resume configuration exceeds " + strconv.Itoa(limit/1024) + " KiB"
		return
	}
	out.WatchLaterContents = string(data)
}
