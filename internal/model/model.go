package model

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// PlayerState describes the playback lifecycle.
type PlayerState uint8

const (
	StateIdle PlayerState = iota
	StateLoading
	StatePlaying
	StatePaused
	StateStopping
	StateShuttingDown
	StateShutDown
)

func (s PlayerState) String() string {
	switch s {
	case StateIdle:
		return "idle"
	case StateLoading:
		return "loading"
	case StatePlaying:
		return "playing"
	case StatePaused:
		return "paused"
	case StateStopping:
		return "stopping"
	case StateShuttingDown:
		return "shuttingDown"
	case StateShutDown:
		return "shutDown"
	default:
		return "unknown"
	}
}

// CanTransitionTo enforces playback state transition guards:
//   - loading cannot jump directly to idle (must pass through stopping or finish loading)
//   - stopping can only transition to idle
//   - shuttingDown can only transition to shutDown
//   - shutDown is terminal
func (s PlayerState) CanTransitionTo(next PlayerState) bool {
	if s == next {
		return true
	}
	switch s {
	case StateLoading:
		return next != StateIdle
	case StateStopping:
		return next == StateIdle || next == StateShuttingDown
	case StateShuttingDown:
		return next == StateShutDown
	case StateShutDown:
		return false
	default:
		return true
	}
}

// LoopStatus represents the mpv A-B loop state.
type LoopStatus uint8

const (
	LoopCleared LoopStatus = iota
	LoopASet
	LoopBSet
)

// MediaAudioStatus classifies whether current media is audio-only.
type MediaAudioStatus uint8

const (
	MediaAudioUnknown MediaAudioStatus = iota
	MediaIsAudio
	MediaNotAudio
)

// TrackType matches mpv track types plus the secondary subtitle slot.
type TrackType string

const (
	TrackVideo     TrackType = "video"
	TrackAudio     TrackType = "audio"
	TrackSub       TrackType = "sub"
	TrackSecondSub TrackType = "secondSub"
)

// Track represents an mpv media track (MPVTrack).
type Track struct {
	ID               int       `json:"id"`
	Type             TrackType `json:"type"`
	Title            string    `json:"title,omitempty"`
	Lang             string    `json:"lang,omitempty"`
	Codec            string    `json:"codec,omitempty"`
	External         bool      `json:"external,omitempty"`
	ExternalFilename string    `json:"externalFilename,omitempty"`
	FFIndex          int       `json:"ffIndex,omitempty"`
	HasFFIndex       bool      `json:"hasFfIndex,omitempty"`
	Default          bool      `json:"default,omitempty"`
	Forced           bool      `json:"forced,omitempty"`
	Selected         bool      `json:"selected,omitempty"`
	AlbumArt         bool      `json:"albumart,omitempty"`
	DemuxW           int       `json:"demuxW,omitempty"`
	DemuxH           int       `json:"demuxH,omitempty"`
	DemuxFPS         float64   `json:"demuxFps,omitempty"`
	DemuxChannels    string    `json:"demuxChannels,omitempty"`
	DemuxSampleRate  int       `json:"demuxSampleRate,omitempty"`
	DemuxBitrate     int64     `json:"demuxBitrate,omitempty"`
	DecoderDesc      string    `json:"decoderDesc,omitempty"`
}

// ReadableTitle formats a human-friendly track label.
func (t Track) ReadableTitle() string {
	if t.ID == 0 {
		return "<None>"
	}
	parts := make([]string, 0, 4)
	if t.Lang != "" {
		parts = append(parts, "["+t.Lang+"]")
	}
	if t.Title != "" {
		parts = append(parts, t.Title)
	}
	if len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("#%d", t.ID))
	}
	if t.Codec != "" {
		parts = append(parts, "("+t.Codec+")")
	}
	if t.External {
		parts = append(parts, "[ext]")
	}
	return strings.Join(parts, " ")
}

// PlaylistItem is a playlist entry with persisted playback progress.
type PlaylistItem struct {
	Filename   string  `json:"filename"`
	Title      string  `json:"title,omitempty"`
	Artist     string  `json:"artist,omitempty"`
	Subtitle   string  `json:"subtitle,omitempty"`
	ArtworkKey string  `json:"artworkKey,omitempty"`
	IsCurrent  bool    `json:"isCurrent"`
	IsPlaying  bool    `json:"isPlaying"`
	IsNetwork  bool    `json:"isNetwork"`
	Duration   float64 `json:"duration,omitempty"` // seconds, 0 if unknown
	Progress   float64 `json:"progress,omitempty"` // last played position in seconds
	Watched    bool    `json:"watched,omitempty"`  // true once playback completed
}

// PlaylistProgressRatio returns the normalized playback ratio in [0, 1] for an item.
func PlaylistProgressRatio(position, duration float64, watched bool) float64 {
	if watched {
		return 1
	}
	if duration <= 0 || math.IsNaN(duration) || math.IsInf(duration, 0) ||
		position <= 0 || math.IsNaN(position) || math.IsInf(position, 0) {
		return 0
	}
	r := position / duration
	if r < 0 {
		return 0
	}
	if r > 1 {
		return 1
	}
	return r
}

// IsPlaylistProgressWatched reports whether the recorded progress qualifies as finished.
func IsPlaylistProgressWatched(position, duration float64, watched bool) bool {
	if watched {
		return true
	}
	if duration <= 0 || position <= 0 || math.IsNaN(duration) || math.IsNaN(position) {
		return false
	}
	ratio := position / duration
	if duration >= 10 {
		return ratio >= 0.95
	}
	return ratio >= 0.98
}

// Chapter describes a chapter on the playback timeline.
type Chapter struct {
	Index int     `json:"index"`
	Title string  `json:"title"`
	Time  float64 `json:"time"` // start time in seconds
}

// AudioDevice is an available audio output.
type AudioDevice struct {
	Name string `json:"name"`
	Desc string `json:"desc"`
}

// Filter represents an mpv video or audio filter.
type Filter struct {
	Name        string            `json:"name"`
	Label       string            `json:"label,omitempty"`
	Params      map[string]string `json:"params,omitempty"`
	RawParamStr string            `json:"rawParamStr,omitempty"`
	Enabled     bool              `json:"enabled"`
}

// StringFormat produces the mpv filter syntax string.
func (f Filter) StringFormat() string {
	var b strings.Builder
	if f.Label != "" {
		b.WriteByte('@')
		b.WriteString(f.Label)
		b.WriteByte(':')
	}
	if !f.Enabled {
		b.WriteByte('!')
	}
	b.WriteString(f.Name)
	if f.RawParamStr != "" {
		b.WriteByte('=')
		b.WriteString(f.RawParamStr)
	} else if len(f.Params) > 0 {
		b.WriteByte('=')
		first := true
		for k, v := range f.Params {
			if !first {
				b.WriteByte(':')
			}
			first = false
			b.WriteString(k)
			b.WriteByte('=')
			b.WriteString(v)
		}
	}
	return b.String()
}

// SavedFilter represents a user-saved filter preset in FilterWindow.
type SavedFilter struct {
	Name         string `json:"name"`
	FilterString string `json:"filterString"`
	ShortcutKey  string `json:"shortcutKey,omitempty"`
	IsEnabled    bool   `json:"isEnabled"`
}

// VideoEQ stores five video equalizer parameters (-100..100).
type VideoEQ struct {
	Contrast   int `json:"contrast"`
	Brightness int `json:"brightness"`
	Saturation int `json:"saturation"`
	Gamma      int `json:"gamma"`
	Hue        int `json:"hue"`
}

// AudioEQFreqs lists the ten equalizer band frequencies in Hz.
var AudioEQFreqs = [10]float64{31.25, 62.5, 125, 250, 500, 1000, 2000, 4000, 8000, 16000}

// AudioEQ stores gain in dB (-12..12) for the 10 standard bands.
type AudioEQ struct {
	Preset string      `json:"preset,omitempty"`
	Gains  [10]float64 `json:"gains"`
}

// HistoryEntry records a playback session and its reopenable location.
type HistoryEntry struct {
	URL        string        `json:"url"`
	Name       string        `json:"name"`
	SourceName string        `json:"sourceName,omitempty"`
	Date       time.Time     `json:"date"`
	Duration   time.Duration `json:"duration"`
	Progress   time.Duration `json:"progress"`
	MPVMD5     string        `json:"mpvMd5,omitempty"`
	IsNetwork  bool          `json:"isNetwork"`

	AutomaticPlaylistItem bool `json:"automaticPlaylistItem,omitempty"`
}

// VideoInfo holds metadata probed by FFmpegController or mpv.
type VideoInfo struct {
	Path        string        `json:"path"`
	Title       string        `json:"title,omitempty"`
	Format      string        `json:"format,omitempty"`
	FileSize    int64         `json:"fileSize"`
	Duration    time.Duration `json:"duration"`
	Bitrate     int64         `json:"bitrate"`
	Width       int           `json:"width"`
	Height      int           `json:"height"`
	FPS         float64       `json:"fps"`
	VideoCodec  string        `json:"videoCodec,omitempty"`
	DoviProfile int           `json:"doviProfile,omitempty"`
	DoviEL      string        `json:"doviEL,omitempty"`
	HDRFormat   string        `json:"hdrFormat,omitempty"`
	AudioCodec  string        `json:"audioCodec,omitempty"`
	HasVideo    bool          `json:"hasVideo"`
	HasAudio    bool          `json:"hasAudio"`
	HasArtwork  bool          `json:"hasArtwork"`
	Artist      string        `json:"artist,omitempty"`
	Album       string        `json:"album,omitempty"`
}

// Thumbnail is one decoded timeline preview frame.
type Thumbnail struct {
	RealTime float64 // timestamp in seconds
	Width    int
	Height   int
	RGBA     []byte // premultiplied RGBA pixels
}

// OSDType enumerates kinds of on-screen notifications.
type OSDType string

const OSDFileStart OSDType = "fileStart"

const (
	OSDPause            OSDType = "pause"
	OSDResume           OSDType = "resume"
	OSDVolume           OSDType = "volume"
	OSDSpeed            OSDType = "speed"
	OSDAspect           OSDType = "aspect"
	OSDCrop             OSDType = "crop"
	OSDRotate           OSDType = "rotate"
	OSDDeinterlace      OSDType = "deinterlace"
	OSDHwdec            OSDType = "hwdec"
	OSDAudioDelay       OSDType = "audioDelay"
	OSDSubDelay         OSDType = "subDelay"
	OSDSubScale         OSDType = "subScale"
	OSDSubPos           OSDType = "subPos"
	OSDSubVisible       OSDType = "subVisible"
	OSDMute             OSDType = "mute"
	OSDUnmute           OSDType = "unmute"
	OSDScreenshot       OSDType = "screenshot"
	OSDABLoop           OSDType = "abLoop"
	OSDFileLoop         OSDType = "fileLoop"
	OSDPlaylistLoop     OSDType = "playlistLoop"
	OSDChapter          OSDType = "chapter"
	OSDTrack            OSDType = "track"
	OSDContrast         OSDType = "contrast"
	OSDBrightness       OSDType = "brightness"
	OSDGamma            OSDType = "gamma"
	OSDHue              OSDType = "hue"
	OSDSaturation       OSDType = "saturation"
	OSDFindOnlineSub    OSDType = "findOnlineSub"
	OSDDownloadedSub    OSDType = "downloadedSub"
	OSDNoSubFound       OSDType = "noSubFound"
	OSDNetworkError     OSDType = "networkError"
	OSDAddToPlaylist    OSDType = "addToPlaylist"
	OSDClearPlaylist    OSDType = "clearPlaylist"
	OSDSeek             OSDType = "seek"
	OSDRecordingStarted OSDType = "recordingStarted"
	OSDRecordingStopped OSDType = "recordingStopped"
	OSDCopiedText       OSDType = "copiedText"
	OSDShuffleOn        OSDType = "shuffleOn"
	OSDShuffleOff       OSDType = "shuffleOff"
	OSDCustom           OSDType = "custom"
)

// OSDDurationPersistent keeps an OSD message visible until it is replaced or hidden.
const OSDDurationPersistent time.Duration = -1

// OSDMessage is emitted to the UI OSDView.
type OSDMessage struct {
	Type           OSDType
	Text           string
	Detail         string
	Progress       float64 // 0..1 when HasProgress is true
	HasProgress    bool
	ScreenshotPath string
	ScreenshotRGBA []byte
	ScreenshotW    int
	ScreenshotH    int
	Duration       time.Duration // 0 uses preference osdAutoHideTimeout; < 0 persists
}

// FormatVideoTime formats seconds as H:MM:SS or MM:SS.
func FormatVideoTime(sec float64, showSign bool) string {
	if math.IsNaN(sec) || math.IsInf(sec, 0) {
		return "00:00"
	}
	neg := sec < 0
	if neg {
		sec = -sec
	}
	total := int(math.Round(sec))
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	var buf [24]byte
	b := buf[:0]
	if neg {
		b = append(b, '-')
	} else if showSign && total > 0 {
		b = append(b, '+')
	}
	if h > 0 {
		b = strconv.AppendInt(b, int64(h), 10)
		b = append(b, ':', byte('0'+m/10), byte('0'+m%10), ':', byte('0'+s/10), byte('0'+s%10))
	} else {
		b = append(b, byte('0'+m/10), byte('0'+m%10), ':', byte('0'+s/10), byte('0'+s%10))
	}
	return string(b)
}

// Aspect parses strings like "16:9", "4:3", "2.35:1", or float strings.
type Aspect struct {
	Width  float64
	Height float64
}

func ParseAspect(s string) (Aspect, bool) {
	s = strings.TrimSpace(s)
	if s == "" || s == "Default" || s == "-1" {
		return Aspect{}, false
	}
	if idx := strings.IndexByte(s, ':'); idx > 0 {
		w, err1 := strconv.ParseFloat(strings.TrimSpace(s[:idx]), 64)
		h, err2 := strconv.ParseFloat(strings.TrimSpace(s[idx+1:]), 64)
		if err1 == nil && err2 == nil && w > 0 && h > 0 {
			return Aspect{Width: w, Height: h}, true
		}
		return Aspect{}, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 {
		return Aspect{}, false
	}
	return Aspect{Width: v, Height: 1}, true
}

func (a Aspect) Value() float64 {
	if a.Height <= 0 {
		return 0
	}
	return a.Width / a.Height
}

// GeometryDef expresses an mpv geometry specification (`WxH+X+Y` with optional `%`).
type GeometryDef struct {
	X       string
	Y       string
	W       string
	H       string
	XSign   string
	YSign   string
	HasPos  bool
	HasSize bool
	Raw     string
}

// ParseGeometry parses an mpv-style geometry string like "800x600", "50%", "50%:50%", "+100-50".
func ParseGeometry(raw string) (GeometryDef, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return GeometryDef{}, false
	}
	g := GeometryDef{Raw: s}
	// Split at first '+' or '-' for position
	posIdx := strings.IndexAny(s, "+-")
	sizePart := s
	posPart := ""
	if posIdx >= 0 {
		sizePart = s[:posIdx]
		posPart = s[posIdx:]
	}
	if sizePart != "" {
		g.HasSize = true
		if xIdx := strings.IndexByte(sizePart, 'x'); xIdx >= 0 {
			g.W = sizePart[:xIdx]
			g.H = sizePart[xIdx+1:]
		} else if cIdx := strings.IndexByte(sizePart, ':'); cIdx >= 0 {
			// mpv x:y position shorthand
			g.HasSize = false
			g.HasPos = true
			g.XSign = "+"
			g.YSign = "+"
			g.X = sizePart[:cIdx]
			g.Y = sizePart[cIdx+1:]
		} else {
			g.W = sizePart
		}
	}
	if posPart != "" {
		g.HasPos = true
		g.XSign = string(posPart[0])
		rest := posPart[1:]
		if second := strings.IndexAny(rest, "+-"); second >= 0 {
			g.X = rest[:second]
			g.YSign = string(rest[second])
			g.Y = rest[second+1:]
		} else {
			g.X = rest
		}
	}
	return g, g.HasSize || g.HasPos
}
