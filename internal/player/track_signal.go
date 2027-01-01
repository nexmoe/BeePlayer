package player

import (
	"math"
	"strconv"

	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/playback"
)

// mpv IDs are scoped to the media type. The demuxer's index spans all streams.
type videoIdentity struct {
	id, index, source int
	indexed, external bool
	codec             string
}

type demuxVideo struct {
	videoIdentity
	selected      bool
	profile       string
	width, height int
	fps           float64
	dv            mpv.DoviInfo
}

// All evidence belongs to a single revision. The stream list is immutable
// after publication and contains no album art or thumbnail tracks.
type selectedVideo struct {
	tracks  []demuxVideo
	current demuxVideo
	decoded playback.Signal
	probe   ffmpeg.VideoStreamInfo
	scan    mpv.DoviInfo
}

type videoObservation struct {
	generation, revision uint64
	vid                  int
	tracks               []demuxVideo
	current              demuxVideo
	params               map[string]any
	fps                  float64
}

func parseVideoTrack(m map[string]any) demuxVideo {
	if m["type"] != "video" || nodeBool(m["albumart"]) || nodeBool(m["image"]) || nodeBool(m["dependent"]) {
		return demuxVideo{}
	}
	index, indexed := nodeInt64OK(m["ff-index"])
	return demuxVideo{
		videoIdentity: videoIdentity{
			id: int(nodeInt64(m["id"])), source: int(nodeInt64(m["src-id"])), index: int(index), indexed: indexed && index >= 0,
			external: nodeBool(m["external"]), codec: nodeString(m["codec"]),
		},
		selected: nodeBool(m["selected"]), profile: nodeString(m["codec-profile"]),
		width: int(nodeInt64(m["demux-w"])), height: int(nodeInt64(m["demux-h"])), fps: validVideoNumber(m["demux-fps"]),
		dv: mpv.DoviInfo{
			Profile:       int(nodeInt64(m["dolby-vision-profile"])),
			Level:         int(nodeInt64(m["dolby-vision-level"])),
			Compatibility: int(nodeInt64(m["dolby-vision-bl-signal-compatibility-id"])),
		},
	}
}

func videoTracksFromNode(value any) []demuxVideo {
	nodes, _ := value.([]any)
	var tracks []demuxVideo
	for _, node := range nodes {
		m, _ := node.(map[string]any)
		if t := parseVideoTrack(m); t.id > 0 {
			tracks = append(tracks, t)
		}
	}
	return tracks
}

// During on_preloaded a stock libmpv may not know the pending auto-selection.
// Leave ambiguous files unbound until the demuxer publishes its selection.
func (c *Core) preloadedVideoSignal() playback.Signal {
	raw, _ := c.MPV.GetNode("track-list")
	vid, _ := c.MPV.GetString("vid")
	if vid == "" || vid == "auto" {
		vid, _ = c.MPV.GetString("pending-vid")
	}
	return pendingVideoSignal(videoTracksFromNode(raw), vid)
}

func pendingVideoSignal(tracks []demuxVideo, vid string) playback.Signal {
	id, _ := strconv.Atoi(vid)
	if (vid == "" || vid == "auto") && len(tracks) == 1 {
		id = tracks[0].id
	}
	for _, t := range tracks {
		if t.id != id {
			continue
		}
		return playback.Signal{TrackID: id, Codec: t.codec, Profile: t.profile, Width: t.width, Height: t.height, FPS: t.fps,
			DVProfile: t.dv.Profile, DVLevel: t.dv.Level, DVCompat: t.dv.Compatibility}
	}
	return playback.Signal{}
}

func validVideoNumber(v any) float64 {
	n := nodeFloat64(v)
	if n > 0 && !math.IsInf(n, 0) {
		return n
	}
	return 0
}

// A property event has no binding to the decoder which emitted it. Read a
// fresh sample bracketed by vid checks, then check the generation and revision
// again while committing. Never call libmpv under the snapshot lock.
func (c *Core) observeVideo(name string, value any) *videoObservation {
	s := c.Info.published()
	o := &videoObservation{generation: s.PlaybackGeneration, revision: s.VideoSignal.Revision, vid: s.VID, tracks: s.videoTrack.tracks}
	if c.MPV != nil {
		vid, _ := c.MPV.GetInt("vid")
		o.vid = int(vid)
	} else if name == "vid" {
		if id, ok := decodeTrackID(value); ok {
			o.vid = id
		}
	}
	if name == "track-list" {
		o.tracks = videoTracksFromNode(value)
		if c.MPV == nil {
			for _, t := range o.tracks {
				if t.selected {
					o.vid = t.id
					break
				}
			}
		}
	}
	for _, t := range o.tracks {
		if t.id == o.vid {
			o.current = t
			break
		}
	}
	if c.MPV == nil {
		if name == "video-params" {
			o.params, _ = value.(map[string]any)
		}
		return o
	}
	if o.vid > 0 {
		raw, _ := c.MPV.GetNode("current-tracks/video")
		if m, ok := raw.(map[string]any); ok {
			if int(nodeInt64(m["id"])) != o.vid {
				o.current = demuxVideo{}
				return o
			}
			o.current = parseVideoTrack(m)
		}
		raw, _ = c.MPV.GetNode("video-params")
		o.params, _ = raw.(map[string]any)
		if o.current.id > 0 {
			o.fps, _ = c.MPV.GetDouble("container-fps")
		}
	}
	after, _ := c.MPV.GetInt("vid")
	if int(after) != o.vid {
		o.vid, o.current, o.params = int(after), demuxVideo{}, nil
	}
	return o
}

func (s *Snapshot) resetVideoSignal() {
	s.VID = 0
	s.VideoSignal = playback.Signal{Revision: s.VideoSignal.Revision + 1}
	s.VideoOutput = playback.Output{}
	s.videoTrack = selectedVideo{}
	s.VideoHDR, s.DoviProfile, s.DoviEL, s.HDRFormat = false, 0, "", ""
	s.FPS, s.EstimatedFPS = 0, 0
	s.VideoCodec, s.HWDecCurrent, s.VideoBitrate = "", "", 0
	s.VideoWidth, s.VideoHeight, s.DisplayWidth, s.DisplayHeight = 0, 0, 0, 0
	s.VideoRotation, s.DisplayRotation, s.VideoAspect = 0, 0, 0
	s.outputVideoWidth, s.outputVideoHeight, s.outputPixelAspect = 0, 0, 0
}

func (o *videoObservation) apply(s *Snapshot) {
	if o.generation != s.PlaybackGeneration || o.revision != s.VideoSignal.Revision {
		return
	}
	old := s.videoTrack.current
	if s.VID != o.vid || old.videoIdentity != o.current.videoIdentity ||
		old.dv.Profile != o.current.dv.Profile || (len(o.tracks) == 1) != (len(s.videoTrack.tracks) == 1) {
		s.resetVideoSignal()
	}
	s.VID = o.vid
	s.videoTrack.current, s.videoTrack.tracks = o.current, o.tracks
	if p := o.params; p != nil && o.vid > 0 {
		s.VideoWidth, s.VideoHeight = videoParamInt(p, "w"), videoParamInt(p, "h")
		s.VideoRotation = videoParamInt(p, "rotate")
		s.VideoAspect, _ = p["aspect"].(float64)
		s.videoTrack.decoded = playback.Signal{
			Width: s.VideoWidth, Height: s.VideoHeight,
			Transfer: nodeString(p["gamma"]), Primaries: nodeString(p["primaries"]), Matrix: nodeString(p["colormatrix"]),
			BitDepth: InferPixelFormatBitDepth(nodeString(p["pixelformat"]), nodeString(p["hw-pixelformat"])),
			MaxCLL:   validVideoNumber(p["max-cll"]), MaxFALL: validVideoNumber(p["max-fall"]),
			MinLuma: validVideoNumber(p["min-luma"]), MaxLuma: validVideoNumber(p["max-luma"]),
		}
	}
	if o.current.id > 0 {
		s.FPS = validVideoNumber(o.fps)
		if s.FPS == 0 {
			s.FPS = o.current.fps
		}
	}
	s.mergeVideoSignal()
}

// The decoded transfer overrides container fallback. Authoritative DV
// configuration takes precedence over an inferred RPU profile. A matching
// RPU can add P7 layer evidence, never replace the stream configuration.
func (s *Snapshot) mergeVideoSignal() {
	v := &s.videoTrack
	t := v.current
	if t.id == 0 {
		return
	}
	signal := v.decoded
	signal.Revision, signal.TrackID = s.VideoSignal.Revision, t.id
	signal.Codec, signal.Profile, signal.FPS = t.codec, t.profile, s.FPS
	if signal.Width == 0 {
		signal.Width = t.width
	}
	if signal.Height == 0 {
		signal.Height = t.height
	}
	if signal.Transfer == "" {
		switch v.probe.Transfer {
		case "smpte2084":
			signal.Transfer = "pq"
		case "arib-std-b67":
			signal.Transfer = "hlg"
		}
	}
	signal.HDR10Plus = v.probe.HDR10Plus
	dv := t.dv
	scan := v.scan
	// An unindexed scan cannot contradict explicit SDR on a stream with
	// no DV configuration. A decoder may still present a DV track as SDR.
	if dv.Profile == 0 && v.probe.DVProfile == 0 && signal.Base() == "sdr" {
		scan = mpv.DoviInfo{}
	}
	for _, extra := range []mpv.DoviInfo{
		{Profile: v.probe.DVProfile, Level: v.probe.DVLevel, Compatibility: v.probe.DVCompat},
		scan,
	} {
		if extra.Profile == 0 || dv.Profile != 0 && dv.Profile != extra.Profile {
			continue
		}
		dv.Profile = extra.Profile
		if dv.Level == 0 {
			dv.Level = extra.Level
		}
		if dv.Compatibility == 0 {
			dv.Compatibility = extra.Compatibility
		}
		if dv.Profile == 7 {
			dv.EL = extra.EL
		}
	}
	signal.DVProfile, signal.DVLevel, signal.DVCompat, signal.EL = dv.Profile, dv.Level, dv.Compatibility, dv.EL
	s.VideoSignal = signal
	s.DoviProfile, s.DoviEL = dv.Profile, dv.EL
	switch {
	case dv.Profile > 0:
		s.HDRFormat = "Dolby Vision"
	case signal.Transfer == "pq" && signal.HDR10Plus:
		s.HDRFormat = "HDR10+"
	case signal.Transfer == "pq":
		s.HDRFormat = "PQ"
	case signal.Transfer == "hlg":
		s.HDRFormat = "HLG"
	default:
		s.HDRFormat = ""
	}
	s.VideoHDR = s.HDRFormat != ""
}
