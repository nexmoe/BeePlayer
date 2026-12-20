package player

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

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
		out.TrackSourceIDs = inspectorTrackSourceIDs(node)
	}
	out.MediaTitle = str("media-title")
	out.FileFormat = str("file-format")
	out.FileSize = integer("file-size")
	resume, resumeErr := c.MPV.GetFlag("options/resume-playback")
	out.ResumePlayback, out.ResumePlaybackKnown = resume, resumeErr == nil
	out.Comment = str("metadata/by-key/comment")
	out.Duration = number("duration")
	out.ChapterCount = integer("chapters")
	out.EditionCount = integer("editions")
	out.VideoCodec = str("current-tracks/video/codec")
	out.AudioCodec = str("current-tracks/audio/codec")
	out.VideoDecoder = firstInspectorValue(str("video-codec"), str("current-tracks/video/decoder-desc"))
	out.AudioDecoder = firstInspectorValue(str("audio-codec"), str("current-tracks/audio/decoder-desc"))
	out.HWDecCurrent = str("hwdec-current")
	out.VideoOutput = str("current-vo")
	out.AudioOutput = str("current-ao")
	out.VideoWidth, out.VideoHeight = int(integer("width")), int(integer("height"))
	out.VideoBitrate = integer("video-bitrate")
	out.AudioBitrate = integer("audio-bitrate")
	out.AudioFormat = str("audio-params/format")
	out.SampleRate = int(integer("audio-params/samplerate"))
	out.Channels = str("audio-params/channels")
	out.PixelFormat = str("video-params/pixelformat")
	out.HardwarePixelFormat = str("video-params/hw-pixelformat")
	out.Primaries = str("video-params/primaries")
	// mpv calls the transfer characteristic “gamma”.
	out.Transfer = str("video-params/gamma")
	out.ColorMatrix = str("video-params/colormatrix")
	out.ColorLevels = str("video-params/colorlevels")
	out.SignalPeak = number("video-params/sig-peak")
	out.OutputColorSpace = strings.Trim(strings.Join([]string{
		str("video-out-params/primaries"), str("video-out-params/gamma"),
	}, " "), " ")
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

func inspectorTrackSourceIDs(node any) map[string]int64 {
	items, _ := node.([]any)
	sourceIDs := make(map[string]int64, len(items))
	for _, item := range items {
		entry, _ := item.(map[string]any)
		if sourceID, ok := entry["src-id"].(int64); ok {
			sourceIDs[fmt.Sprintf("%s:%d", entry["type"], entry["id"])] = sourceID
		}
	}
	return sourceIDs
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
