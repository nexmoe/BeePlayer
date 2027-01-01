// Package ffmpeg provides BeePlayer's auxiliary media pipeline and thumbnail cache.
package ffmpeg

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
	_ "golang.org/x/image/webp"
)

const (
	TimelineThumbnailLogicalWidth = 320
	TimelineThumbnailPixelWidth   = 2 * TimelineThumbnailLogicalWidth
)

var (
	ErrNoArtwork = errors.New("media has no attached artwork")
	ErrNoVideo   = errors.New("media has no video stream")
)

// Controller decodes local media. Its zero value discovers the tools on demand.
// Desktop prefers local header readers and the CLI. Mobile uses libav directly.
type Controller struct {
	// FFmpeg and FFprobe optionally override executable discovery.
	FFmpeg, FFprobe string
	// InProcess forces libav even when desktop tools or native readers exist.
	InProcess bool
}

func NewController() *Controller { return &Controller{} }

type probeTags map[string]string

func (tags probeTags) get(key string) string {
	if value, ok := tags[key]; ok {
		return value
	}
	for name, value := range tags {
		if strings.EqualFold(name, key) {
			return value
		}
	}
	return ""
}

type streamSideData struct {
	DoviProfile int    `json:"dv_profile"`
	DoviLevel   int    `json:"dv_level"`
	DoviCompat  int    `json:"dv_bl_signal_compatibility_id"`
	Type        string `json:"side_data_type"`
}

type stream struct {
	rotation      int
	Index         int
	Codec         string `json:"codec_name"`
	Type          string `json:"codec_type"`
	Width, Height int
	AverageFPS    string `json:"avg_frame_rate"`
	BaseFPS       string `json:"r_frame_rate"`
	Duration      string
	Start         string           `json:"start_time"`
	ColorTransfer string           `json:"color_transfer"`
	SideData      []streamSideData `json:"side_data_list"`
	Tags          probeTags
	Disposition   struct {
		Default  int
		Attached int `json:"attached_pic"`
		Timed    int `json:"timed_thumbnails"`
	}
}

func (s *stream) needsSDRConversion() bool {
	if s == nil {
		return false
	}
	if s.ColorTransfer == "smpte2084" || s.ColorTransfer == "arib-std-b67" {
		return true
	}
	for _, side := range s.SideData {
		if side.DoviProfile > 0 {
			return true
		}
	}
	return false
}

var vulkanDeviceArgs = []string{"-init_hw_device", "vulkan=bee", "-filter_hw_device", "bee"}

// thumbnailColorFilter chooses an SDR conversion only for tagged HDR video.
// The libplacebo filter operates on Vulkan frames and therefore needs a
// device and an explicit upload/download around it.
func thumbnailColorFilter(video *stream, filters map[string]bool, vulkan bool) (string, []string, error) {
	if !video.needsSDRConversion() {
		return "", nil, nil
	}
	if filters["libplacebo"] && vulkan {
		return "format=yuv420p10le,hwupload,libplacebo=colorspace=bt709:color_primaries=bt709:color_trc=bt709:range=tv:format=yuv420p,hwdownload,format=yuv420p,", vulkanDeviceArgs, nil
	}
	if filters["zscale"] && filters["tonemap"] {
		// This fallback maps conventional PQ/HLG to SDR. Unlike libplacebo,
		// zscale does not apply Dolby Vision RPU reshaping and cannot be
		// assumed to correct Profile 5 IPTPQc2 color. It remains a best-effort
		// preview when the preferred filter or a Vulkan device is unavailable.
		return "zscale=t=linear:npl=100,format=gbrpf32le,tonemap=tonemap=mobius:desat=0,zscale=p=bt709:t=bt709:m=bt709:r=tv,format=yuv420p,", nil, nil
	}
	return "", nil, errHDRThumbnailUnsupported
}

var errHDRThumbnailUnsupported = errors.New("HDR thumbnail conversion requires FFmpeg libplacebo with Vulkan or zscale and tonemap filters")

// Each path holds only its latest probe. Closing ready publishes the immutable
// capabilities to concurrent callers without tying their lifetimes together.
type colorProbe struct {
	info    os.FileInfo
	ready   chan struct{}
	filters map[string]bool
	vulkan  bool
	err     error
}

var colorProbes sync.Map

func (c *Controller) thumbnailColorOptions(ctx context.Context, bin string, video *stream) (string, []string, error) {
	if !video.needsSDRConversion() {
		return "", nil, nil
	}
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	var err error
	if bin == "" {
		bin, err = findExecutable("ffmpeg")
	} else if !filepath.IsAbs(bin) {
		bin, err = exec.LookPath(bin)
		if err == nil {
			bin, err = filepath.Abs(bin)
		}
	}
	if err != nil {
		return "", nil, err
	}
	info, err := os.Stat(bin)
	if err != nil {
		return "", nil, err
	}
	for {
		if cached, ok := colorProbes.Load(bin); ok {
			probe := cached.(*colorProbe)
			if !sameRevision(info, probe.info) || info.Mode() != probe.info.Mode() {
				colorProbes.CompareAndDelete(bin, probe)
				continue
			}
			select {
			case <-ctx.Done():
				return "", nil, ctx.Err()
			case <-probe.ready:
			}
			if err := ctx.Err(); err != nil {
				return "", nil, err
			}
			if errors.Is(probe.err, context.Canceled) || errors.Is(probe.err, context.DeadlineExceeded) {
				continue // Another caller cancelled its own probe.
			}
			if probe.err != nil {
				return "", nil, probe.err
			}
			return thumbnailColorFilter(video, probe.filters, probe.vulkan)
		}
		probe := &colorProbe{info: info, ready: make(chan struct{})}
		if _, loaded := colorProbes.LoadOrStore(bin, probe); loaded {
			continue
		}
		probe.err = probe.run(ctx, bin)
		if probe.err != nil {
			colorProbes.CompareAndDelete(bin, probe)
		}
		close(probe.ready)
		if probe.err != nil {
			return "", nil, probe.err
		}
		return thumbnailColorFilter(video, probe.filters, probe.vulkan)
	}
}

func (p *colorProbe) run(ctx context.Context, bin string) error {
	out, err := runTool(ctx, bin, "ffmpeg", 2<<20, nil, "-hide_banner", "-filters")
	if err != nil {
		return err
	}
	p.filters = make(map[string]bool)
	for line := range bytes.SplitSeq(out, []byte{'\n'}) {
		fields := bytes.Fields(line)
		if len(fields) >= 2 {
			switch name := string(fields[1]); name {
			case "libplacebo", "zscale", "tonemap":
				p.filters[name] = true
			}
		}
	}
	if p.filters["libplacebo"] {
		_, err := runTool(ctx, bin, "ffmpeg", 1<<20, nil, "-hide_banner", "-loglevel", "error",
			"-init_hw_device", "vulkan=bee", "-filter_hw_device", "bee",
			"-f", "lavfi", "-i", "color=s=16x16:d=0.04", "-frames:v", "1", "-f", "null", "-")
		p.vulkan = err == nil
	}
	return ctx.Err()
}

type probeResult struct {
	Streams []stream
	Format  struct {
		Name           string `json:"format_name"`
		Duration, Size string
		Bitrate        string `json:"bit_rate"`
		Start          string `json:"start_time"`
		Tags           probeTags
	}
}

func (c *Controller) localProbe(ctx context.Context, path string) (probeResult, error) {
	if !c.InProcess && c.FFprobe == "" && filepath.IsAbs(path) {
		if p, _, err := probeNative(ctx, path, false); !errors.Is(err, errNativeFallback) {
			return p, err
		}
	}
	return c.probe(ctx, path)
}

func (c *Controller) probe(ctx context.Context, path string) (probeResult, error) {
	if c.useLibAV("ffprobe", c.FFprobe) {
		in, err := openAV(ctx, path)
		if err != nil {
			return probeResult{}, err
		}
		defer in.close()
		return in.probe(), ctx.Err()
	}
	args := []string{"-v", "error", "-show_format", "-show_streams", "-of", "json"}
	args = append(args, thumbnailInputOptions(path)...)
	output, err := runTool(ctx, c.FFprobe, "ffprobe", 16<<20, nil, append(args, "-i", path)...)
	var result probeResult
	if err == nil {
		if err = json.Unmarshal(output, &result); err != nil {
			err = fmt.Errorf("read ffprobe metadata: %w", err)
		}
	}
	return result, err
}

func (p probeResult) tracks() (video, audio, artwork *stream) {
	for i := range p.Streams {
		s := &p.Streams[i]
		switch {
		case s.Type == "video" && s.Disposition.Attached != 0:
			if s.Disposition.Timed == 0 && (artwork == nil || artwork.Type == "attachment") {
				artwork = s
			}
		case s.Type == "video" && s.Disposition.Timed == 0:
			if video == nil || (video.Disposition.Default == 0 && s.Disposition.Default != 0) {
				video = s
			}
		case s.Type == "audio":
			if audio == nil || (audio.Disposition.Default == 0 && s.Disposition.Default != 0) {
				audio = s
			}
		case s.Type == "attachment" && artwork == nil && s.isImageAttachment():
			artwork = s
		}
	}
	return
}

func (s *stream) isImageAttachment() bool {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(s.Tags.get("mimetype"))), "image/") {
		return true
	}
	name := strings.ToLower(s.Tags.get("filename"))
	switch filepath.Ext(name) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return strings.HasPrefix(name, "cover.") || strings.HasPrefix(name, "thumb.")
	}
	return false
}

func number(s string) float64 {
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0
	}
	return n
}

func rate(s string) float64 {
	a, b, ok := strings.Cut(s, "/")
	if !ok {
		return max(0, number(a))
	}
	if number(b) <= 0 {
		return 0
	}
	return max(0, number(a)/number(b))
}

func (p probeResult) duration() float64 {
	duration := number(p.Format.Duration)
	if duration <= 0 {
		for _, track := range p.Streams {
			duration = max(duration, number(track.Duration))
		}
	}
	return max(0, duration)
}

func (s *stream) hdr() (format string, doviProfile int) {
	for _, side := range s.SideData {
		if side.DoviProfile > 0 {
			return "Dolby Vision", side.DoviProfile
		}
	}
	switch s.ColorTransfer {
	case "smpte2084":
		return "PQ", 0
	case "arib-std-b67":
		return "HLG", 0
	}
	return "", 0
}

// MediaMetadata describes container tags and the primary playable streams.
type MediaMetadata struct {
	Title, Artist, Genre, Date, Description, SourceURL string
	DurationSec                                        float64
	Width, Height                                      int
	VideoCodec, AudioCodec, HDRFormat                  string
	HasArtwork                                         bool
}

var metadataLink = regexp.MustCompile(`(?i)https?://[^\s<>"'，。！？）】」》]+`)

func metadataURL(text string) string {
	for _, match := range metadataLink.FindAllString(text, -1) {
		link := strings.TrimRight(match, ".,;:!?)]}")
		if u, err := url.Parse(link); err == nil && u.Hostname() != "" && u.User == nil {
			return link
		}
	}
	return ""
}

func (c *Controller) ProbeMediaMetadata(ctx context.Context, filePath string) (*MediaMetadata, error) {
	path, err := localPath(filePath)
	if err != nil {
		return nil, err
	}
	p, err := c.localProbe(ctx, path)
	if err != nil {
		return nil, err
	}
	video, audio, artwork := p.tracks()
	tags := p.Format.Tags
	firstTag := func(keys ...string) string {
		for _, key := range keys {
			if value := strings.TrimSpace(tags.get(key)); value != "" {
				return value
			}
		}
		return ""
	}
	comment := firstTag("comment")
	meta := &MediaMetadata{
		Title: firstTag("title"), Artist: firstTag("artist", "album_artist", "author"),
		Genre: firstTag("genre"), Date: firstTag("date"), Description: firstTag("description", "synopsis"),
		DurationSec: p.duration(), HasArtwork: artwork != nil,
	}
	for _, text := range []string{firstTag("purl"), comment, tags.get("description"), tags.get("synopsis")} {
		if meta.SourceURL = metadataURL(text); meta.SourceURL != "" {
			break
		}
	}
	if meta.Description == "" && comment != metadataURL(comment) {
		meta.Description = comment
	}
	if video != nil {
		meta.Width, meta.Height, meta.VideoCodec = video.Width, video.Height, video.Codec
		meta.HDRFormat, _ = video.hdr()
	}
	if audio != nil {
		meta.AudioCodec = audio.Codec
	}
	return meta, nil
}

func (c *Controller) ProbeVideoInfo(ctx context.Context, filePath string) (*model.VideoInfo, error) {
	path, err := localPath(filePath)
	if err != nil {
		return nil, err
	}
	p, err := c.localProbe(ctx, path)
	if err != nil {
		return nil, err
	}
	return p.videoInfo(path, filePath), nil
}

// VideoStreamInfo keeps the demuxer's stream index, which is distinct from mpv's
// video-only track ID. File and thumbnail defaults are not a playback selection.
type VideoStreamInfo struct {
	Index                        int
	Codec, Transfer              string
	DVProfile, DVLevel, DVCompat int
	HDR10Plus                    bool
}

// ProbePlaybackInfo reads container tags and indexed video metadata in one pass.
func (c *Controller) ProbePlaybackInfo(ctx context.Context, filePath string) (*model.VideoInfo, []VideoStreamInfo, error) {
	path, err := localPath(filePath)
	if err != nil {
		return nil, nil, err
	}
	p, err := c.localProbe(ctx, path)
	if err != nil {
		return nil, nil, err
	}
	var streams []VideoStreamInfo
	for _, s := range p.Streams {
		if s.Type != "video" || s.Disposition.Attached != 0 || s.Disposition.Timed != 0 {
			continue
		}
		v := VideoStreamInfo{Index: s.Index, Codec: s.Codec, Transfer: s.ColorTransfer}
		for _, side := range s.SideData {
			if side.DoviProfile > 0 {
				v.DVProfile, v.DVLevel, v.DVCompat = side.DoviProfile, side.DoviLevel, side.DoviCompat
			}
			if side.Type == "HDR10+ Dynamic Metadata (SMPTE 2094-40)" {
				v.HDR10Plus = true
			}
		}
		streams = append(streams, v)
	}
	return p.videoInfo(path, filePath), streams, nil
}

func (p probeResult) videoInfo(path, filePath string) *model.VideoInfo {
	video, audio, artwork := p.tracks()
	info := &model.VideoInfo{
		Path: filePath, Format: p.Format.Name,
		HasVideo: video != nil, HasAudio: audio != nil, HasArtwork: artwork != nil,
	}
	info.FileSize, _ = strconv.ParseInt(p.Format.Size, 10, 64)
	info.Bitrate, _ = strconv.ParseInt(p.Format.Bitrate, 10, 64)
	duration := p.duration()
	if duration > 0 && duration < float64(math.MaxInt64)/float64(time.Second) {
		info.Duration = time.Duration(duration * float64(time.Second))
	}
	tags := func(key string) string {
		if value := p.Format.Tags.get(key); value != "" {
			return value
		}
		if audio != nil {
			return audio.Tags.get(key)
		}
		return ""
	}
	info.Title, info.Artist, info.Album = tags("title"), tags("artist"), tags("album")
	if info.FileSize <= 0 {
		if stat, err := os.Stat(path); err == nil {
			info.FileSize = stat.Size()
		}
	}
	if video != nil {
		info.Width, info.Height, info.VideoCodec = video.Width, video.Height, video.Codec
		info.HDRFormat, info.DoviProfile = video.hdr()
		info.FPS = rate(video.AverageFPS)
		if info.FPS <= 0 {
			info.FPS = rate(video.BaseFPS)
		}
	}
	if audio != nil {
		info.AudioCodec = audio.Codec
	}
	return info
}

func (c *Controller) ReadArtwork(ctx context.Context, filePath string) ([]byte, string, error) {
	path, err := localPath(filePath)
	if err != nil {
		return nil, "", err
	}
	if c.InProcess {
		return avArtwork(ctx, path)
	}
	if c.FFprobe == "" && c.FFmpeg == "" {
		_, data, err := probeNative(ctx, path, true)
		if err == nil {
			if len(data) == 0 {
				return nil, "", ErrNoArtwork
			}
			return data, artworkMIME(data), nil
		}
		if !errors.Is(err, errNativeFallback) {
			return nil, "", err
		}
	}
	if c.useLibAV("ffmpeg", c.FFmpeg) {
		return avArtwork(ctx, path)
	}
	p, err := c.probe(ctx, path)
	if err != nil {
		return nil, "", err
	}
	_, _, artwork := p.tracks()
	if artwork == nil {
		return nil, "", ErrNoArtwork
	}
	if artwork.Type == "attachment" {
		return c.readAttachment(ctx, path, artwork.Index)
	}
	data, err := c.frame(ctx, path, artwork.Index, nil, "copy", nil)
	if err == nil {
		if mime := artworkMIME(data); mime != "" {
			return data, mime, nil
		}
	}
	data, err = c.frame(ctx, path, artwork.Index, nil, "png", nil)
	if err == nil && len(data) == 0 {
		err = errors.New("FFmpeg returned an empty artwork frame")
	}
	if err != nil {
		return nil, "", err
	}
	return data, "image/png", nil
}

func artworkMIME(data []byte) string {
	switch mime := http.DetectContentType(data); mime {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/bmp":
		return mime
	}
	return ""
}

func (c *Controller) readAttachment(ctx context.Context, path string, index int) ([]byte, string, error) {
	dir, err := os.MkdirTemp("", "beeplayer-artwork-*")
	if err != nil {
		return nil, "", err
	}
	defer os.RemoveAll(dir)
	name := filepath.Join(dir, "artwork")
	// The null output and zero duration let FFmpeg finish after dumping the
	// attachment without decoding the media or reporting a missing output.
	if _, err := runTool(ctx, c.FFmpeg, "ffmpeg", 1<<20, nil, "-v", "error", "-nostdin",
		fmt.Sprintf("-dump_attachment:%d", index), name, "-i", path, "-map", "0", "-c", "copy", "-t", "0", "-f", "null", "-"); err != nil {
		return nil, "", err
	}
	file, err := os.Open(name)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()
	const limit = 16 << 20
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > limit {
		return nil, "", errors.New("artwork attachment exceeds size limit")
	}
	mime := artworkMIME(data)
	if mime == "" {
		return nil, "", errors.New("unsupported artwork attachment format")
	}
	return data, mime, nil
}

// GenerateThumbnails decodes timeline previews in a single background pass.
// Progress delivers newly generated frames synchronously in timestamp order.
func (c *Controller) GenerateThumbnails(ctx context.Context, filePath string, width, count int, onProgress func([]model.Thumbnail, float64)) ([]model.Thumbnail, error) {
	var thumbs []model.Thumbnail
	_, err := c.StreamThumbnails(ctx, filePath, width, count, func(batch []model.Thumbnail, progress float64) {
		thumbs = append(thumbs, batch...)
		if onProgress != nil {
			detached := slices.Clone(batch)
			for i := range detached {
				detached[i].RGBA = bytes.Clone(detached[i].RGBA)
			}
			onProgress(detached, progress)
		}
	})
	if err != nil {
		return nil, err
	}
	return thumbs, nil
}

// StreamThumbnails delivers decoded previews as they arrive and returns the
// compressed JPEGs for caching without retaining a second decoded timeline.
func (c *Controller) StreamThumbnails(ctx context.Context, filePath string, width, count int, onProgress func([]model.Thumbnail, float64)) (ThumbnailBatch, error) {
	return c.streamThumbnails(ctx, filePath, width, count, onProgress, nil)
}

func (c *Controller) streamThumbnails(ctx context.Context, filePath string, width, count int, onProgress func([]model.Thumbnail, float64), publish func(ThumbnailBatch, float64)) (ThumbnailBatch, error) {
	batch := ThumbnailBatch{width: width}
	if width <= 0 || width > 16384 || count <= 0 || count > 10000 {
		return batch, errors.New("thumbnail width or count is out of range")
	}
	path, err := thumbnailInput(filePath)
	if err != nil {
		return batch, err
	}
	if c.useLibAV("ffmpeg", c.FFmpeg) {
		return avFrames(ctx, path, width, count, 0, false, onProgress, publish)
	}
	p, err := c.localProbe(ctx, path)
	if err != nil {
		return batch, err
	}
	video, _, _ := p.tracks()
	if video == nil {
		return batch, ErrNoVideo
	}
	duration := number(video.Duration)
	if duration <= 0 {
		duration = number(p.Format.Duration)
	}
	if duration <= 0 {
		count = 1
	}
	bin := c.FFmpeg
	if bin == "" {
		if bin, err = findExecutable("ffmpeg"); err != nil {
			return batch, err
		}
	}
	colorFilter, colorArgs, err := c.thumbnailColorOptions(ctx, bin, video)
	if err != nil {
		return batch, err
	}
	interval := duration / float64(count)
	// Fit square-pixel previews inside the target and the source dimensions.
	// The height bound keeps portrait previews sharp without excessive pixels.
	maxHeight := min(width, (64<<20)/width)
	widthLimit := fmt.Sprintf("min(iw,%d)", width)
	heightLimit := fmt.Sprintf("min(ih,%d)", maxHeight)
	// Keep cache-only exports at their original Lanczos 4:4:4 quality.
	// Live scrubbing favors lower latency and smaller JPEGs.
	scale, format := "lanczos", "yuvj444p"
	if onProgress != nil || publish != nil {
		scale, format = "fast_bilinear", "yuvj420p"
	}
	filter := fmt.Sprintf("select=isnan(prev_selected_t)+gte(t-prev_selected_t\\,%s),showinfo=checksum=0,"+colorFilter+
		"scale=w='max(1,trunc(min(%s,%s*dar)/2)*2)':h='max(1,trunc(min(%s,%s/dar)/2)*2)':flags=%s,setsar=1",
		strconv.FormatFloat(interval, 'f', 9, 64), widthLimit, heightLimit, heightLimit, widthLimit, scale)
	const boundary = "beeplayer-thumbnail"
	args := []string{"-hide_banner", "-loglevel", "info", "-nostdin", "-skip_frame", "nokey", "-threads", "2", "-filter_threads", "1"}
	args = append(args, colorArgs...)
	args = append(args, thumbnailInputOptions(path)...)
	args = append(args, "-i", path, "-map", fmt.Sprintf("0:%d", video.Index), "-vf", filter, "-fps_mode", "passthrough",
		"-frames:v", strconv.Itoa(count), "-c:v", "mjpeg", "-q:v", "2", "-qmin", "2", "-qmax", "3",
		"-pix_fmt", format, "-threads:v", "1", "-f", "mpjpeg", "-boundary_tag", boundary, "pipe:1")
	streamCtx, stop := context.WithCancel(ctx)
	defer stop()
	cmd := lowPriorityCommand(streamCtx, bin, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return batch, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return batch, err
	}
	cmd.WaitDelay = 2 * time.Second
	if err = cmd.Start(); err != nil {
		return batch, err
	}
	var workers sync.WaitGroup
	wait := sync.OnceValue(func() error {
		workers.Wait() // finish both pipes before Wait closes them
		return cmd.Wait()
	})
	// A caller's progress callback can also unwind the stack.
	defer func() {
		stop()
		_ = wait()
	}()
	// showinfo emits the source timestamp before each corresponding JPEG. A
	// bounded channel keeps the pipe drained even when decoding is cancelled.
	timestamps := make(chan float64, count+1)
	var logText strings.Builder
	workers.Go(func() {
		scanner := bufio.NewScanner(stderr)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		sent := 0
		for scanner.Scan() {
			line := scanner.Bytes()
			if logText.Len() < 1<<20 {
				logText.Write(line)
				logText.WriteByte('\n')
			}
			if sent >= count || !bytes.Contains(line, []byte("showinfo")) {
				continue
			}
			if _, rest, ok := bytes.Cut(line, []byte("pts_time:")); ok {
				for field := range bytes.FieldsSeq(rest) {
					if t, e := strconv.ParseFloat(string(field), 64); e == nil && !math.IsNaN(t) && !math.IsInf(t, 0) {
						timestamps <- max(0, t)
						sent++
					}
					break
				}
			}
		}
		close(timestamps)
		// A pathological log line must not leave the child blocked on stderr.
		_, _ = io.Copy(io.Discard, stderr)
	})
	reader := multipart.NewReader(stdout, boundary)
	next := func() (thumbnailFrame, error) {
		return readThumbnailFrame(streamCtx, reader, timestamps)
	}
	lastProgress, err := batch.collect(streamCtx, &workers, count, duration, next, onProgress, publish)
	if err != nil {
		stop()
	}
	waitErr := wait()
	if ctx.Err() != nil {
		return ThumbnailBatch{}, ctx.Err()
	}
	if err != nil {
		return ThumbnailBatch{}, err
	}
	if waitErr != nil {
		return ThumbnailBatch{}, fmt.Errorf("ffmpeg thumbnails: %w: %s", waitErr, logText.String())
	}
	if len(batch.frames) == 0 {
		return ThumbnailBatch{}, errors.New("FFmpeg returned no preview frames")
	}
	if onProgress != nil && lastProgress < 1 {
		onProgress(nil, 1)
		if err := ctx.Err(); err != nil {
			return ThumbnailBatch{}, err
		}
	}
	return batch, nil
}

func readThumbnailFrame(ctx context.Context, reader *multipart.Reader, timestamps <-chan float64) (thumbnailFrame, error) {
	part, err := reader.NextRawPart()
	if errors.Is(err, io.EOF) {
		return thumbnailFrame{}, io.EOF
	}
	if err != nil {
		return thumbnailFrame{}, fmt.Errorf("read thumbnail header: %w", err)
	}
	n, err := strconv.Atoi(part.Header.Get("Content-Length"))
	if err != nil || n <= 0 || n > 64<<20 || part.Header.Get("Content-Type") != "image/jpeg" {
		return thumbnailFrame{}, errors.New("invalid thumbnail JPEG header")
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(part, data); err != nil {
		return thumbnailFrame{}, fmt.Errorf("read thumbnail JPEG: %w", err)
	}
	select {
	case timestamp, ok := <-timestamps:
		if !ok {
			return thumbnailFrame{}, errors.New("ffmpeg omitted thumbnail timestamp")
		}
		return thumbnailFrame{timestamp: timestamp, data: data}, nil
	case <-ctx.Done():
		return thumbnailFrame{}, ctx.Err()
	}
}

func previewProgress(n, count int, timestamp, duration float64) float64 {
	progress := float64(n) / float64(count)
	if duration > 0 {
		progress = math.Min(1, math.Max(progress, timestamp/duration))
	}
	return progress
}

type previewDecode struct {
	frame thumbnailFrame
	ready chan struct{}
	thumb model.Thumbnail
	err   error
}

// One producer pairs JPEGs with timestamps in source order. Workers may
// finish out of order, but only the caller publishes results. Backpressure
// limits the decoded images in flight even if the callback stalls.
func (batch *ThumbnailBatch) collect(ctx context.Context, group *sync.WaitGroup, count int, duration float64,
	next func() (thumbnailFrame, error), onProgress func([]model.Thumbnail, float64), publish func(ThumbnailBatch, float64)) (float64, error) {
	batch.frames = make([]thumbnailFrame, 0, count)
	if onProgress == nil {
		for range count {
			frame, err := next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return 0, err
			}
			batch.frames = append(batch.frames, frame)
			if publish != nil {
				publish(*batch, previewProgress(len(batch.frames), count, frame.timestamp, duration))
				if err := ctx.Err(); err != nil {
					return 0, err
				}
			}
		}
		return 0, ctx.Err()
	}

	// Keep the concurrent RGBA budget near 64 MiB even for large targets.
	width := batch.width
	workers := min(count, 4, runtime.NumCPU(), max(1, (16<<20)/width/width))
	jobs := make(chan *previewDecode)
	ordered := make(chan *previewDecode, workers-1)
	var readErr error
	group.Go(func() {
		defer close(jobs)
		defer close(ordered)
		for i := 0; i < count && ctx.Err() == nil; i++ {
			frame, err := next()
			if err != nil {
				if err != io.EOF {
					readErr = err
				}
				return
			}
			job := &previewDecode{frame: frame, ready: make(chan struct{})}
			select {
			case ordered <- job:
			case <-ctx.Done():
				return
			}
			jobs <- job
		}
	})
	for range workers {
		group.Go(func() {
			for job := range jobs {
				if job.err = ctx.Err(); job.err == nil {
					job.thumb, job.err = job.frame.decode(ctx, width)
				}
				close(job.ready)
			}
		})
	}
	progress := 0.0
	for job := range ordered {
		<-job.ready
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if job.err != nil {
			return 0, fmt.Errorf("decode thumbnail: %w", job.err)
		}
		batch.frames = append(batch.frames, job.frame)
		progress = previewProgress(len(batch.frames), count, job.frame.timestamp, duration)
		onProgress([]model.Thumbnail{job.thumb}, progress)
	}
	return progress, readErr
}

// ExtractPoster fast-seeks a local media file and decodes a single scaled JPEG
// preview frame suitable for library/recent cards, returning both the decoded
// RGBA thumbnail and a single-frame ThumbnailBatch ready for ThumbnailCache.
func (c *Controller) ExtractPoster(ctx context.Context, filePath string, width int, atSec float64) (model.Thumbnail, ThumbnailBatch, error) {
	var thumb model.Thumbnail
	frame, err := c.posterFrame(ctx, filePath, width, atSec, &thumb)
	if err != nil {
		return model.Thumbnail{}, ThumbnailBatch{}, err
	}
	if thumb.RGBA == nil {
		thumb, err = frame.decode(ctx, width)
		if err != nil {
			return model.Thumbnail{}, ThumbnailBatch{}, fmt.Errorf("decode poster: %w", err)
		}
	}
	return thumb, ThumbnailBatch{width: width, frames: []thumbnailFrame{frame}}, nil
}

// ExtractPosterJPEG returns the compressed frame without decoding it again.
func (c *Controller) ExtractPosterJPEG(ctx context.Context, filePath string, width int, atSec float64) ([]byte, error) {
	frame, err := c.posterFrame(ctx, filePath, width, atSec, nil)
	return frame.data, err
}

// ExtractStreamPoster seeks once in an HTTP playback stream using a fast
// keyframe seek and returns both the decoded thumbnail and a ThumbnailBatch.
func (c *Controller) ExtractStreamPoster(ctx context.Context, raw string, width int, atSec float64) (model.Thumbnail, ThumbnailBatch, error) {
	var thumb model.Thumbnail
	frame, err := c.streamPosterFrame(ctx, raw, width, atSec, &thumb)
	if err != nil {
		return model.Thumbnail{}, ThumbnailBatch{}, err
	}
	if thumb.RGBA == nil {
		thumb, err = frame.decode(ctx, width)
		if err != nil {
			return model.Thumbnail{}, ThumbnailBatch{}, fmt.Errorf("decode stream poster: %w", err)
		}
	}
	return thumb, ThumbnailBatch{width: width, frames: []thumbnailFrame{frame}}, nil
}

// ExtractStreamPosterJPEG returns the compressed stream frame without decoding it again.
func (c *Controller) ExtractStreamPosterJPEG(ctx context.Context, raw string, width int, atSec float64) ([]byte, error) {
	frame, err := c.streamPosterFrame(ctx, raw, width, atSec, nil)
	return frame.data, err
}

func (c *Controller) streamPosterFrame(ctx context.Context, raw string, width int, atSec float64, pixels *model.Thumbnail) (thumbnailFrame, error) {
	if width <= 0 || width > 16384 || atSec < 0 || math.IsNaN(atSec) || math.IsInf(atSec, 0) {
		return thumbnailFrame{}, errors.New("thumbnail width or position is out of range")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return thumbnailFrame{}, errors.New("thumbnail input must be an HTTP stream")
	}
	if c.useLibAV("ffmpeg", c.FFmpeg) {
		frame, err := avPoster(ctx, raw, width, atSec)
		if err == nil {
			if pixels != nil {
				if thumb, decErr := frame.decode(ctx, width); decErr == nil {
					*pixels = thumb
				}
			}
			return frame, nil
		}
		if !errors.Is(err, errHDRThumbnailUnsupported) || ctx.Err() != nil {
			return thumbnailFrame{}, err
		}
	}
	p, err := c.probe(ctx, raw)
	if err != nil {
		return thumbnailFrame{}, err
	}
	video, _, _ := p.tracks()
	if video == nil {
		return thumbnailFrame{}, ErrNoVideo
	}
	data, err := c.extractPosterJPEG(ctx, raw, width, atSec, video)
	seekUsed := atSec
	if (err != nil || len(data) == 0) && atSec > 0 && ctx.Err() == nil {
		seekUsed = 0
		data, err = c.extractPosterJPEG(ctx, raw, width, 0, video)
	}
	if err != nil {
		return thumbnailFrame{}, err
	}
	if len(data) == 0 {
		return thumbnailFrame{}, ErrNoVideo
	}
	return thumbnailFrame{timestamp: seekUsed, data: data}, nil
}

// ExtractStreamThumbnail seeks once in an HTTP playback stream. Input URLs
// carrying provider access policies must be served by the playback proxy.
func (c *Controller) ExtractStreamThumbnail(ctx context.Context, raw string, width int, atSec float64) (model.Thumbnail, error) {
	if width <= 0 || width > 16384 || atSec < 0 || math.IsNaN(atSec) || math.IsInf(atSec, 0) {
		return model.Thumbnail{}, errors.New("thumbnail width or position is out of range")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return model.Thumbnail{}, errors.New("thumbnail input must be an HTTP stream")
	}
	if c.useLibAV("ffmpeg", c.FFmpeg) {
		batch, err := avFrames(ctx, raw, width, 1, atSec, true, nil, nil)
		if err != nil {
			return model.Thumbnail{}, err
		}
		return batch.frames[0].decode(ctx, width)
	}
	p, err := c.probe(ctx, raw)
	if err != nil {
		return model.Thumbnail{}, err
	}
	video, _, _ := p.tracks()
	if video == nil {
		return model.Thumbnail{}, ErrNoVideo
	}
	data, err := c.extractPosterJPEG(ctx, raw, width, atSec, video)
	if err != nil {
		return model.Thumbnail{}, err
	}
	if len(data) == 0 {
		return model.Thumbnail{}, ErrNoVideo
	}
	return (thumbnailFrame{timestamp: atSec, data: data}).decode(ctx, width)
}

func (c *Controller) posterFrame(ctx context.Context, filePath string, width int, atSec float64, pixels *model.Thumbnail) (thumbnailFrame, error) {
	if width <= 0 || width > 16384 {
		return thumbnailFrame{}, errors.New("poster width is out of range")
	}
	path, err := localPath(filePath)
	if err != nil {
		return thumbnailFrame{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return thumbnailFrame{}, err
	}
	if !info.Mode().IsRegular() {
		return thumbnailFrame{}, errors.New("poster extraction requires a regular media file")
	}
	if math.IsNaN(atSec) || math.IsInf(atSec, 0) || atSec < 0 {
		atSec = 0
	}
	// Preserve the macOS native poster fast path even on machines without
	// command line tools. Other native decoders can probe and decode in one pass.
	useAV := c.useLibAV("ffmpeg", c.FFmpeg)
	if useAV && (c.InProcess || runtime.GOOS != "darwin") {
		return avPoster(ctx, path, width, atSec)
	}
	p, err := c.localProbe(ctx, path)
	if err != nil {
		return thumbnailFrame{}, err
	}
	video, _, _ := p.tracks()
	if video == nil {
		return thumbnailFrame{}, ErrNoVideo
	}
	// Use the same explicit tone mapping as timeline thumbnails for HDR
	// and Dolby Vision. Preserve caller-supplied tool selection.
	if c.FFmpeg == "" && c.FFprobe == "" && p.Format.Name == isoFormat && !video.needsSDRConversion() {
		seek := atSec
		if d := p.duration(); d > 0 && seek >= d {
			seek = 0
		}
		if frame, e := nativePoster(ctx, path, width, seek, pixels); !errors.Is(e, errNativeFallback) {
			return frame, e
		}
	}
	if useAV {
		return avPoster(ctx, path, width, atSec)
	}
	data, err := c.extractPosterJPEG(ctx, path, width, atSec, video)
	seekUsed := atSec
	if (err != nil || len(data) == 0) && atSec > 0 && ctx.Err() == nil {
		seekUsed = 0
		data, err = c.extractPosterJPEG(ctx, path, width, 0, video)
	}
	if err != nil {
		return thumbnailFrame{}, err
	}
	if len(data) == 0 {
		return thumbnailFrame{}, ErrNoVideo
	}
	return thumbnailFrame{timestamp: seekUsed, data: data}, nil
}

func (c *Controller) extractPosterJPEG(ctx context.Context, path string, width int, seekSec float64, video *stream) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bin := c.FFmpeg
	if bin == "" {
		var err error
		if bin, err = findExecutable("ffmpeg"); err != nil {
			return nil, err
		}
	}
	colorFilter, colorArgs, err := c.thumbnailColorOptions(ctx, bin, video)
	if err != nil {
		return nil, err
	}
	maxHeight := min(width, (64<<20)/width)
	widthLimit := fmt.Sprintf("min(iw,%d)", width)
	heightLimit := fmt.Sprintf("min(ih,%d)", maxHeight)
	filter := fmt.Sprintf(colorFilter+"scale=w='max(1,trunc(min(%s,%s*dar)/2)*2)':h='max(1,trunc(min(%s,%s/dar)/2)*2)':flags=lanczos,setsar=1",
		widthLimit, heightLimit, heightLimit, widthLimit)
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-threads", "2", "-filter_threads", "1"}
	args = append(args, colorArgs...)
	if seekSec > 0 {
		args = append(args, "-ss", strconv.FormatFloat(seekSec, 'f', 3, 64))
	}
	args = append(args, thumbnailInputOptions(path)...)
	args = append(args, "-i", path, "-map", fmt.Sprintf("0:%d", video.Index), "-vf", filter,
		"-frames:v", "1", "-c:v", "mjpeg", "-q:v", "3", "-qmin", "2", "-qmax", "4",
		"-pix_fmt", "yuvj444p", "-threads:v", "1", "-f", "image2pipe", "pipe:1")
	cmd := lowPriorityCommand(ctx, bin, args...)
	configureCommand(cmd)
	cmd.WaitDelay = 2 * time.Second
	output, stderr := limitedOutput{limit: 32 << 20}, limitedOutput{limit: 1 << 20}
	cmd.Stdout, cmd.Stderr = &output, &stderr
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("ffmpeg poster: %w: %s", err, strings.TrimSpace(stderr.buffer.String()))
	}
	return output.buffer.Bytes(), nil
}

func (c *Controller) DecodeImage(ctx context.Context, filePath string) ([]byte, int, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, 0, err
	}
	path, err := localPath(filePath)
	if err != nil {
		return nil, 0, 0, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, 0, err
	}
	rgba, w, h, err := decodePixels(ctx, f, 0)
	var signature [12]byte
	if err != nil {
		_, _ = f.ReadAt(signature[:], 0)
	}
	f.Close()
	webp := string(signature[:4]) == "RIFF" && string(signature[8:]) == "WEBP"
	if err == nil || (!errors.Is(err, image.ErrFormat) && !webp) || ctx.Err() != nil {
		return rgba, w, h, err
	}
	data, err := c.frame(ctx, path, -1, nil, "png", nil)
	jxl := signature[0] == 0xff && signature[1] == 0x0a || string(signature[:]) == "\x00\x00\x00\x0cJXL \x0d\x0a\x87\x0a"
	if (err != nil || len(data) == 0) && jxl && ctx.Err() == nil {
		// Some FFmpeg builds omit libjxl. Use the reference decoder when installed.
		var fallbackErr error
		data, fallbackErr = runTool(ctx, "", "djxl", 256<<20, nil, path, "-", "--output_format", "png", "--quiet")
		err = errors.Join(err, fallbackErr)
		if fallbackErr == nil {
			err = nil
		}
	}
	if err != nil {
		return nil, 0, 0, err
	}
	return decodePixels(ctx, bytes.NewReader(data), 0)
}

// ExtractSubtitleWebVTT extracts a single text subtitle stream (e.g. selector "0:2" or "0:s:0")
// from mediaPath as WebVTT bytes via FFmpeg.
func (c *Controller) ExtractSubtitleWebVTT(ctx context.Context, mediaPath, streamSelector string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(streamSelector) == "" {
		return nil, errors.New("subtitle stream selector is empty")
	}
	inputPath, err := thumbnailInput(mediaPath)
	if err != nil {
		return nil, err
	}
	if c.useLibAV("ffmpeg", c.FFmpeg) {
		return avWebVTT(ctx, inputPath, streamSelector)
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	args = append(args, thumbnailInputOptions(inputPath)...)
	args = append(args, "-i", inputPath, "-map", streamSelector, "-vn", "-an", "-dn", "-c:s", "webvtt", "-f", "webvtt", "pipe:1")
	return runTool(ctx, c.FFmpeg, "ffmpeg", 16<<20, nil, args...)
}

func pixelBytes(w, h int) (int, bool) {
	const maxPixels = 64 << 20
	if w <= 0 || h <= 0 || w > maxPixels/h {
		return 0, false
	}
	return w * h * 4, true
}

func decodePixels(ctx context.Context, r io.ReadSeeker, maxDimension int) ([]byte, int, int, error) {
	cfg, _, err := image.DecodeConfig(r)
	if err != nil {
		return nil, 0, 0, err
	}
	if _, ok := pixelBytes(cfg.Width, cfg.Height); !ok || (maxDimension > 0 && (cfg.Width > maxDimension || cfg.Height > maxDimension)) {
		return nil, 0, 0, errors.New("unsupported image dimensions")
	}
	if _, err = r.Seek(0, io.SeekStart); err != nil {
		return nil, 0, 0, err
	}
	img, _, err := image.Decode(r)
	if err != nil {
		return nil, 0, 0, err
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, 0, err
	}
	bounds := img.Bounds()
	n, ok := pixelBytes(bounds.Dx(), bounds.Dy())
	if !ok {
		return nil, 0, 0, errors.New("unsupported image dimensions")
	}
	if rgba, ok := img.(*image.RGBA); ok && bounds.Min == (image.Point{}) && rgba.Stride == bounds.Dx()*4 && len(rgba.Pix) >= n {
		return rgba.Pix[:n:n], bounds.Dx(), bounds.Dy(), ctx.Err()
	}
	if nrgba, ok := img.(*image.NRGBA); ok && bounds.Min == (image.Point{}) && nrgba.Stride == bounds.Dx()*4 && len(nrgba.Pix) >= n {
		pix := nrgba.Pix[:n:n]
		for i := 0; i < n; i += 4 {
			a := pix[i+3]
			if a == 255 {
				continue
			}
			if a == 0 {
				pix[i], pix[i+1], pix[i+2] = 0, 0, 0
				continue
			}
			au := uint32(a)
			pix[i] = uint8((uint32(pix[i]) * 0x101 * au / 0xff) >> 8)
			pix[i+1] = uint8((uint32(pix[i+1]) * 0x101 * au / 0xff) >> 8)
			pix[i+2] = uint8((uint32(pix[i+2]) * 0x101 * au / 0xff) >> 8)
		}
		return pix, bounds.Dx(), bounds.Dy(), ctx.Err()
	}
	rgba := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, bounds.Min, draw.Src)
	return rgba.Pix, bounds.Dx(), bounds.Dy(), ctx.Err()
}

func thumbnailInput(path string) (string, error) {
	if !strings.Contains(path, "://") || filepath.IsAbs(path) {
		return localPath(path)
	}
	u, err := url.Parse(path)
	if err == nil && u.Hostname() != "" {
		switch strings.ToLower(u.Scheme) {
		case "http", "https", "rtsp", "rtsps", "rtmp", "rtmps", "ftp":
			return path, nil
		}
	}
	return "", errors.New("unsupported remote thumbnail source")
}

func thumbnailInputOptions(path string) []string {
	if filepath.IsAbs(path) || !strings.Contains(path, "://") {
		return nil
	}
	// Remote playlists can reference other inputs. Restrict nested opens
	// to network transports and omit the local filesystem protocols.
	return []string{"-protocol_whitelist", "http,https,tcp,tls,udp,rtp,rtsp,rtmp,rtmps,ftp,crypto"}
}

func localPath(path string) (string, error) {
	if path == "" {
		return "", errors.New("media path is empty")
	}
	return filepath.Abs(path)
}

func (c *Controller) frame(ctx context.Context, path string, index int, input []string, codec string, frameLog *string) ([]byte, error) {
	if input == nil {
		input = []string{"-i", path}
	}
	selector := "0:v:0"
	if index >= 0 {
		selector = "0:" + strconv.Itoa(index)
	}
	level := "error"
	if frameLog != nil {
		level = "info"
	}
	args := append([]string{"-hide_banner", "-loglevel", level, "-nostdin"}, input...)
	args = append(args, "-map", selector, "-frames:v", "1", "-c:v", codec)
	if codec == "png" {
		args = append(args, "-pix_fmt", "rgba", "-threads:v", "1")
	}
	return runTool(ctx, c.FFmpeg, "ffmpeg", 256<<20, frameLog, append(args, "-f", "image2pipe", "pipe:1")...)
}

type limitedOutput struct {
	buffer bytes.Buffer
	limit  int
}

func (b *limitedOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.buffer.Len() {
		return 0, errors.New("FFmpeg output exceeds size limit")
	}
	return b.buffer.Write(p)
}

func runTool(ctx context.Context, override, name string, limit int, log *string, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if runtime.GOOS == "ios" || runtime.GOOS == "android" {
		return nil, fmt.Errorf("%s subprocess is unavailable on %s", name, runtime.GOOS)
	}
	if override == "" {
		var err error
		override, err = findExecutable(name)
		if err != nil {
			return nil, err
		}
	}
	cmd := exec.CommandContext(ctx, override, args...)
	configureCommand(cmd)
	cmd.WaitDelay = 2 * time.Second
	output, stderr := limitedOutput{limit: limit}, limitedOutput{limit: 1 << 20}
	cmd.Stdout, cmd.Stderr = &output, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(stderr.buffer.String()))
	}
	if log != nil {
		*log = stderr.buffer.String()
	}
	return output.buffer.Bytes(), nil
}
