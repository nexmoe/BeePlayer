package player

import (
	"crypto/md5"
	"encoding/hex"
	"path/filepath"
	"strings"
)

// RefreshInspectorStats polls live telemetry from mpv into PlaybackInfo for the InspectorWindow.
func (c *Core) RefreshInspectorStats() {
	if c.MPV == nil {
		return
	}
	videoCodec, _ := c.MPV.GetString("video-codec")
	audioCodec, _ := c.MPV.GetString("audio-codec")
	hwdecCur, _ := c.MPV.GetString("hwdec-current")
	fileFmt, _ := c.MPV.GetString("file-format")
	fileSize, _ := c.MPV.GetInt("file-size")
	estFPS, _ := c.MPV.GetDouble("estimated-vf-fps")
	avSync, _ := c.MPV.GetDouble("avsync")
	dropped, _ := c.MPV.GetInt("frame-drop-count")
	cacheDur, _ := c.MPV.GetDouble("demuxer-cache-duration")
	vBitrate, _ := c.MPV.GetInt("video-bitrate")
	aBitrate, _ := c.MPV.GetInt("audio-bitrate")
	sampleRate, _ := c.MPV.GetInt("audio-params/samplerate")
	channels, _ := c.MPV.GetString("audio-params/channels")
	ignorePath, _ := c.MPV.GetFlag("ignore-path-in-watch-later-config")

	c.Info.Update(func(s *Snapshot) {
		if videoCodec != "" {
			s.VideoCodec = videoCodec
		}
		if audioCodec != "" {
			s.AudioCodec = audioCodec
		}
		s.HWDecCurrent = hwdecCur
		if fileFmt != "" {
			s.FileFormat = fileFmt
		}
		if fileSize > 0 {
			s.FileSize = fileSize
		}
		s.EstimatedFPS = estFPS
		s.AVSync = avSync
		s.DroppedFrames = dropped
		s.DemuxCacheDuration = cacheDur
		s.VideoBitrate = vBitrate
		s.AudioBitrate = aBitrate
		s.SampleRate = int(sampleRate)
		s.Channels = channels
		if s.CurrentURL != "" {
			s.WatchLaterHash = ComputeWatchLaterHash(s.CurrentURL, ignorePath)
		}
	})
}

// ComputeWatchLaterHash computes mpv's uppercase MD5 watch-later hash for a file/URL.
func ComputeWatchLaterHash(path string, ignorePath bool) string {
	target := path
	if ignorePath {
		target = filepath.Base(path)
	}
	sum := md5.Sum([]byte(target))
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}
