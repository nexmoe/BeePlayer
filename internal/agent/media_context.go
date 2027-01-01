package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

// MediaContext exposes media operations independently of the presentation.
type MediaContext interface {
	MediaKey() string
	Title() string
	MediaPath() string
	DurationSec() float64
	CurrentTimeSec() float64
	HasVideo() bool
	ListSubtitles() []SubtitleSource
	LoadTranscript(ctx context.Context, sourceKey string) ([]TranscriptCue, error)
	Chapters() []ChapterInfo
	SeekTo(sec float64) error
	CaptureFrame(ctx context.Context, atSec float64, width int) ([]byte, int, int, error)
	ExportClip(ctx context.Context, startSec, endSec float64, outPath string) error
}

type SubtitleSource struct {
	Key      string
	Title    string
	Language string
	Codec    string
	TrackID  int
	External bool
	Selected bool
}

type TranscriptCue = subtitle.Cue

type ChapterInfo struct {
	Index    int
	Title    string
	StartSec float64
}

type ArtifactRef struct {
	ID         string
	ThreadID   string
	RunID      string
	Kind       string // "image" or "video"
	Name       string
	FilePath   string
	PosterPath string
	StartSec   float64
	EndSec     float64
	Width      int
	Height     int
	CreatedAt  time.Time
}

type ResponsePart struct {
	Key      string
	Text     string
	Artifact *ArtifactRef
	Caption  string
}

// TranscriptLoaderFunc can use the sidebar's transcript cache with the same
// media URL, subtitle tracks and decoding settings used by the player.
type TranscriptLoaderFunc func(ctx context.Context, mediaURL string, track model.Track, tracks []model.Track, codepage string, languages []string) ([]subtitle.Cue, error)

// PlayerMediaContext adapts the player's current media. Set its configuration
// before sharing the adapter with concurrent callers.
type PlayerMediaContext struct {
	Core              *player.Core
	FFmpeg            *ffmpeg.Controller
	TranscriptLoader  TranscriptLoaderFunc
	SubtitleCodepage  string
	SubtitleLanguages []string
	ControlWindow     WindowControl
	// ResolveMediaKey can supply the library's stable file ID for a transient playback URL.
	ResolveMediaKey func(mediaURL string) string
}

var _ MediaContext = (*PlayerMediaContext)(nil)

func NewPlayerMediaContext(core *player.Core, ff *ffmpeg.Controller) *PlayerMediaContext {
	return &PlayerMediaContext{Core: core, FFmpeg: ff}
}

func (m *PlayerMediaContext) snapshot() player.Snapshot {
	if m.Core == nil || m.Core.Info == nil {
		return player.Snapshot{}
	}
	return m.Core.Info.Snapshot()
}

func (m *PlayerMediaContext) ffmpegController() *ffmpeg.Controller {
	if m.FFmpeg == nil {
		return ffmpeg.NewController()
	}
	return m.FFmpeg
}

// MediaKeyForURL uses the same path and private URL identity as library watch progress.
func MediaKeyForURL(rawURL string) string { return library.LegacyMediaKey(rawURL) }

// MediaKeyForSnapshot returns the stable agent media identity for a player snapshot.
// When TrackedMedia supplied a stable MediaKey (such as a library file ID),
// it is preferred over the transient playback URL so chats survive restarts,
// route failovers, signed URL refreshes, and offline/online switches.
func MediaKeyForSnapshot(s player.Snapshot) string {
	if s.MediaKey != "" {
		return MediaKeyForURL(s.MediaKey)
	}
	return MediaKeyForURL(s.CurrentURL)
}

func (m *PlayerMediaContext) MediaKey() string {
	return m.mediaKeyForSnapshot(m.snapshot())
}

func (m *PlayerMediaContext) mediaKeyForSnapshot(s player.Snapshot) string {
	if s.CurrentURL != "" && m.ResolveMediaKey != nil {
		if key := m.ResolveMediaKey(s.CurrentURL); key != "" {
			return MediaKeyForURL(key)
		}
	}
	return MediaKeyForSnapshot(s)
}

func (m *PlayerMediaContext) Title() string {
	s := m.snapshot()
	return s.DisplayTitle(s.Title == "")
}

func (m *PlayerMediaContext) MediaPath() string       { return m.snapshot().CurrentURL }
func (m *PlayerMediaContext) DurationSec() float64    { return m.snapshot().Duration }
func (m *PlayerMediaContext) CurrentTimeSec() float64 { return m.snapshot().Position }

func (m *PlayerMediaContext) HasVideo() bool {
	s := m.snapshot()
	if s.CurrentURL == "" || s.IsAudioOnly == model.MediaIsAudio {
		return false
	}
	if s.IsAudioOnly == model.MediaNotAudio || s.VideoWidth > 0 && s.VideoHeight > 0 {
		return true
	}
	for _, track := range s.VideoTracks {
		if !track.AlbumArt {
			return true
		}
	}
	return false
}

func subtitleSourceKey(track model.Track) string {
	return "sub:" + strconv.Itoa(track.ID)
}

func (m *PlayerMediaContext) ListSubtitles() []SubtitleSource {
	s := m.snapshot()
	var sources []SubtitleSource
	for _, track := range s.SubTracks {
		if track.ID <= 0 || !subtitle.IsTextSubtitleCodec(track.Codec) {
			continue
		}
		sources = append(sources, SubtitleSource{
			Key: subtitleSourceKey(track), TrackID: track.ID, Title: track.ReadableTitle(),
			Language: track.Lang, Codec: track.Codec, External: track.External,
			Selected: track.Selected || s.SID == track.ID || s.SecondSID == track.ID,
		})
	}
	return sources
}

func (m *PlayerMediaContext) LoadTranscript(ctx context.Context, sourceKey string) ([]TranscriptCue, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s := m.snapshot()
	if s.CurrentURL == "" {
		return nil, errors.New("no media is loaded")
	}
	embeddedIdx := 0
	for _, track := range s.SubTracks {
		if track.ID > 0 && subtitleSourceKey(track) == sourceKey {
			if !subtitle.IsTextSubtitleCodec(track.Codec) {
				return nil, subtitle.ErrBitmapSubtitle
			}
			if m.TranscriptLoader != nil {
				cues, err := m.TranscriptLoader(ctx, s.CurrentURL, track, s.SubTracks, m.SubtitleCodepage, m.SubtitleLanguages)
				return append([]TranscriptCue(nil), cues...), err
			}
			if track.External {
				return m.loadExternalTranscript(ctx, track.ExternalFilename)
			}
			selector := fmt.Sprintf("0:s:%d", embeddedIdx)
			if track.HasFFIndex && track.FFIndex >= 0 {
				selector = fmt.Sprintf("0:%d", track.FFIndex)
			}
			path, err := mediaFileURL(s.CurrentURL)
			if err != nil {
				return nil, err
			}
			data, err := m.ffmpegController().ExtractSubtitleWebVTT(ctx, path, selector)
			if err != nil {
				return nil, err
			}
			return subtitle.ParseTranscript(data, "subtitle.vtt", "utf-8", m.SubtitleLanguages...)
		}
		if !track.External {
			embeddedIdx++
		}
	}
	return nil, fmt.Errorf("subtitle source %q is unavailable", sourceKey)
}

const maxTranscriptFileBytes = 16 << 20

var subtitleHTTP = &http.Client{
	Timeout:       8 * time.Second,
	Transport:     &http.Transport{DisableKeepAlives: true, ResponseHeaderTimeout: 5 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (m *PlayerMediaContext) loadExternalTranscript(ctx context.Context, rawPath string) ([]TranscriptCue, error) {
	path, err := mediaFileURL(rawPath)
	if err != nil {
		return nil, err
	}
	var r io.ReadCloser
	if strings.Contains(path, "://") && !filepath.IsAbs(path) {
		// The player attaches remote sidecars through the local VFS HTTP gateway.
		u, err := url.Parse(path)
		if err != nil {
			return nil, errors.New("invalid subtitle URL")
		}
		port, portErr := strconv.ParseUint(u.Port(), 10, 16)
		if u.Scheme != "http" || u.Hostname() != "127.0.0.1" || portErr != nil ||
			port == 0 || u.User != nil || u.Fragment != "" {
			return nil, errors.New("subtitle URL must use an IPv4 loopback HTTP port")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, err
		}
		resp, err := subtitleHTTP.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK || resp.ContentLength > maxTranscriptFileBytes {
			resp.Body.Close()
			return nil, fmt.Errorf("subtitle fetch failed or exceeded the size limit (HTTP %d)", resp.StatusCode)
		}
		r, path = resp.Body, u.Path
	} else {
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() > maxTranscriptFileBytes {
			return nil, errors.New("subtitle must be a regular file within the size limit")
		}
		r, err = os.Open(path)
		if err != nil {
			return nil, err
		}
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, maxTranscriptFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxTranscriptFileBytes {
		return nil, errors.New("subtitle exceeds the size limit")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return subtitle.ParseTranscript(data, path, m.SubtitleCodepage, m.SubtitleLanguages...)
}

func mediaFileURL(raw string) (string, error) {
	if !strings.HasPrefix(strings.ToLower(raw), "file://") {
		return raw, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Path == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("invalid media file URL")
	}
	path := u.Path
	if runtime.GOOS == "windows" {
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			path = "//" + u.Host + path
		} else if len(path) >= 3 && path[0] == '/' && path[2] == ':' {
			path = path[1:]
		}
	} else if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", errors.New("media file URL has a non-local host")
	}
	return filepath.FromSlash(path), nil
}

func (m *PlayerMediaContext) Chapters() []ChapterInfo {
	chapters := m.snapshot().Chapters
	if len(chapters) == 0 {
		return nil
	}
	result := make([]ChapterInfo, len(chapters))
	for i, chapter := range chapters {
		result[i] = ChapterInfo{Index: chapter.Index, Title: chapter.Title, StartSec: chapter.Time}
	}
	return result
}

func (m *PlayerMediaContext) SeekTo(sec float64) error {
	if !finiteNonnegative(sec) {
		return errors.New("seek time must be finite and nonnegative")
	}
	if m.MediaPath() == "" {
		return errors.New("no media is loaded")
	}
	return m.Core.SeekTo(sec)
}

// CaptureFrame returns a PNG encoded from the same SDR poster pixels used by BeePlayer.
func (m *PlayerMediaContext) CaptureFrame(ctx context.Context, atSec float64, width int) ([]byte, int, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, 0, err
	}
	path, err := mediaFileURL(m.MediaPath())
	if err != nil {
		return nil, 0, 0, err
	}
	if !finiteNonnegative(atSec) {
		return nil, 0, 0, errors.New("frame time must be finite and nonnegative")
	}
	thumb, _, err := m.ffmpegController().ExtractPoster(ctx, path, width, atSec)
	if err != nil {
		return nil, 0, 0, err
	}
	frame := &image.RGBA{Pix: thumb.RGBA, Stride: thumb.Width * 4, Rect: image.Rect(0, 0, thumb.Width, thumb.Height)}
	var out bytes.Buffer
	if err := png.Encode(&out, frame); err != nil {
		return nil, 0, 0, fmt.Errorf("encode captured frame: %w", err)
	}
	return out.Bytes(), thumb.Width, thumb.Height, nil
}

// ExportClip copies the primary streams when the container and keyframes permit
// it, falling back to an encoded clip when required.
func (m *PlayerMediaContext) ExportClip(ctx context.Context, startSec, endSec float64, outPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s := m.snapshot()
	if s.Duration > 0 && finiteNonnegative(s.Duration) && endSec > s.Duration && finiteNonnegative(endSec) {
		endSec = s.Duration
	}
	if !finiteNonnegative(startSec) || !finiteNonnegative(endSec) || endSec-startSec < 0.000001 {
		return errors.New("clip range must be finite, nonnegative and at least one microsecond long")
	}
	path, err := mediaFileURL(s.CurrentURL)
	if err != nil {
		return err
	}
	if path == "" || strings.TrimSpace(outPath) == "" {
		return errors.New("clip input and output paths are required")
	}
	var inputOptions []string
	var requireVideo bool
	ff := m.ffmpegController()
	if strings.Contains(path, "://") && !filepath.IsAbs(path) {
		u, err := url.Parse(path)
		if err != nil || u.Hostname() == "" {
			return errors.New("invalid remote clip source")
		}
		switch u.Scheme {
		case "http", "https", "rtsp", "rtsps", "rtmp", "rtmps", "ftp":
			inputOptions = []string{"-protocol_whitelist", "http,https,tcp,tls,udp,rtp,rtsp,rtmp,rtmps,ftp,crypto"}
		default:
			return errors.New("unsupported remote clip source")
		}
		requireVideo = s.IsAudioOnly == model.MediaNotAudio || s.VideoWidth > 0
	} else {
		path, err = filepath.Abs(path)
		if err != nil {
			return err
		}
		info, err := ff.ProbeVideoInfo(ctx, path)
		if err != nil {
			return err
		}
		requireVideo = info.HasVideo
	}
	outPath, err = filepath.Abs(outPath)
	if err != nil {
		return err
	}
	if path == outPath {
		return errors.New("clip output would replace its source")
	}
	bin, err := clipFFmpegBinary(ff.FFmpeg)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(outPath), ".beeplayer-clip-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	clip := filepath.Join(tmp, "clip"+filepath.Ext(outPath))
	duration := endSec - startSec
	base := append([]string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y"}, inputOptions...)
	base = append(base, "-ss", strconv.FormatFloat(startSec, 'f', 6, 64), "-i", path,
		"-t", strconv.FormatFloat(duration, 'f', 6, 64), "-map", "0:V:0?", "-map", "0:a:0?", "-map_metadata", "-1", "-map_chapters", "-1")
	encode := func(copyStreams bool) error {
		args := append([]string(nil), base...)
		if copyStreams {
			args = append(args, "-c", "copy", "-avoid_negative_ts", "make_zero")
		}
		cmd := exec.CommandContext(ctx, bin, append(args, clip)...)
		cmd.WaitDelay = 2 * time.Second
		output, err := cmd.CombinedOutput()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return fmt.Errorf("ffmpeg clip: %w: %s", err, strings.TrimSpace(string(output)))
		}
		info, err := ff.ProbeVideoInfo(ctx, clip)
		if err != nil {
			return err
		}
		if info.Duration <= 0 || (requireVideo && !info.HasVideo) || (!info.HasVideo && !info.HasAudio) {
			return errors.New("ffmpeg produced a clip without the expected media")
		}
		// Input seeking with stream copy can include a long GOP before the cut.
		// Allow normal frame/packet rounding and encode when the excess is larger.
		if copyStreams && info.Duration.Seconds() > duration+0.15 {
			return errors.New("stream-copy clip exceeded the requested duration")
		}
		return nil
	}
	if copyErr := encode(true); copyErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := encode(false); err != nil {
			return errors.Join(copyErr, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(clip, outPath)
}

func clipFFmpegBinary(override string) (string, error) {
	if platform.IsMobile() {
		return "", errors.ErrUnsupported
	}
	if override != "" {
		return override, nil
	}
	// The controller's executable discovery is internal to its package.
	// Check the app bundle and the environments used by BeePlayer installs.
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, folder := range []string{dir, filepath.Join(dir, "..", "Frameworks"), filepath.Join(dir, "deps", runtime.GOOS+"-"+runtime.GOARCH)} {
			for _, candidate := range []string{filepath.Join(folder, "ffmpeg"), filepath.Join(folder, "..", "bin", "ffmpeg")} {
				if path, err := exec.LookPath(candidate); err == nil {
					return path, nil
				}
			}
		}
	}
	if bin, err := exec.LookPath("ffmpeg"); err == nil {
		return bin, nil
	}
	if runtime.GOOS == "darwin" {
		for _, candidate := range []string{"/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg"} {
			if bin, err := exec.LookPath(candidate); err == nil {
				return bin, nil
			}
		}
	}
	return "", errors.New("locate ffmpeg in the application or PATH")
}
