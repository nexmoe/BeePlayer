// Package ffmpeg provides BeePlayer's auxiliary media pipeline and thumbnail cache.
package ffmpeg

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
	_ "golang.org/x/image/webp"
)

var (
	ErrNoArtwork = errors.New("media has no attached artwork")
	ErrNoVideo   = errors.New("media has no video stream")
)

// Controller decodes local media. Its zero value discovers the tools on demand.
// Media operations use FFmpeg's CLI so no libav structure layout crosses the Go ABI.
type Controller struct {
	// FFmpeg and FFprobe optionally override executable discovery.
	FFmpeg, FFprobe string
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

type stream struct {
	Index         int
	Codec         string `json:"codec_name"`
	Type          string `json:"codec_type"`
	Width, Height int
	AverageFPS    string `json:"avg_frame_rate"`
	BaseFPS       string `json:"r_frame_rate"`
	Duration      string
	Start         string `json:"start_time"`
	Tags          probeTags
	Disposition   struct {
		Default  int
		Attached int `json:"attached_pic"`
		Timed    int `json:"timed_thumbnails"`
	}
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

func (c *Controller) probe(ctx context.Context, path string) (probeResult, error) {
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
			if s.Disposition.Timed == 0 && artwork == nil {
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
		}
	}
	return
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

func (c *Controller) ProbeVideoInfo(ctx context.Context, filePath string) (*model.VideoInfo, error) {
	path, err := localPath(filePath)
	if err != nil {
		return nil, err
	}
	p, err := c.probe(ctx, path)
	if err != nil {
		return nil, err
	}
	video, audio, artwork := p.tracks()
	info := &model.VideoInfo{
		Path: filePath, Format: p.Format.Name,
		HasVideo: video != nil, HasAudio: audio != nil, HasArtwork: artwork != nil,
	}
	info.FileSize, _ = strconv.ParseInt(p.Format.Size, 10, 64)
	info.Bitrate, _ = strconv.ParseInt(p.Format.Bitrate, 10, 64)
	duration := number(p.Format.Duration)
	if duration <= 0 {
		for _, track := range p.Streams {
			duration = max(duration, number(track.Duration))
		}
	}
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
		info.FPS = rate(video.AverageFPS)
		if info.FPS <= 0 {
			info.FPS = rate(video.BaseFPS)
		}
	}
	if audio != nil {
		info.AudioCodec = audio.Codec
	}
	return info, nil
}

func (c *Controller) ReadArtwork(ctx context.Context, filePath string) ([]byte, string, error) {
	path, err := localPath(filePath)
	if err != nil {
		return nil, "", err
	}
	p, err := c.probe(ctx, path)
	if err != nil {
		return nil, "", err
	}
	_, _, artwork := p.tracks()
	if artwork == nil {
		return nil, "", ErrNoArtwork
	}
	data, err := c.frame(ctx, path, artwork.Index, nil, "copy", nil)
	if err == nil && len(data) > 0 {
		if mime := http.DetectContentType(data); mime == "image/jpeg" || mime == "image/png" ||
			mime == "image/gif" || mime == "image/webp" || mime == "image/bmp" {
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

// GenerateThumbnails decodes timeline previews in a single background pass.
// Progress delivers newly generated frames synchronously in timestamp order.
func (c *Controller) GenerateThumbnails(ctx context.Context, filePath string, width, count int, onProgress func([]model.Thumbnail, float64)) ([]model.Thumbnail, error) {
	if width <= 0 || width > 16384 || count <= 0 || count > 10000 {
		return nil, errors.New("thumbnail width or count is out of range")
	}
	path, err := thumbnailInput(filePath)
	if err != nil {
		return nil, err
	}
	p, err := c.probe(ctx, path)
	if err != nil {
		return nil, err
	}
	video, _, _ := p.tracks()
	if video == nil {
		return nil, ErrNoVideo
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
			return nil, err
		}
	}
	interval := duration / float64(count)
	maxHeight := min(16384, (64<<20)/width)
	filter := fmt.Sprintf("select=isnan(prev_selected_t)+gte(t-prev_selected_t\\,%s),showinfo,scale=w=%d:h=min(%d\\,max(1\\,round(%d/dar))),setsar=1", strconv.FormatFloat(interval, 'f', 9, 64), width, maxHeight, width)
	args := []string{"-hide_banner", "-loglevel", "info", "-nostdin", "-skip_frame", "nokey", "-threads", "2", "-filter_threads", "1"}
	args = append(args, thumbnailInputOptions(path)...)
	args = append(args, "-i", path, "-map", fmt.Sprintf("0:%d", video.Index), "-vf", filter, "-fps_mode", "passthrough",
		"-frames:v", strconv.Itoa(count), "-c:v", "png", "-threads:v", "1", "-f", "image2pipe", "pipe:1")
	cmd := lowPriorityCommand(ctx, bin, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	cmd.WaitDelay = 2 * time.Second
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	// showinfo emits the source timestamp before each corresponding PNG. A
	// bounded channel keeps the pipe drained even when decoding is cancelled.
	timestamps := make(chan float64, count+1)
	var logText strings.Builder
	logDone := make(chan struct{})
	go func() {
		defer close(logDone)
		scanner := bufio.NewScanner(stderr)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		sent := 0
		for scanner.Scan() {
			line := scanner.Text()
			if logText.Len() < 1<<20 {
				logText.WriteString(line)
				logText.WriteByte('\n')
			}
			if strings.Contains(line, "showinfo") {
				if _, rest, ok := strings.Cut(line, "pts_time:"); ok {
					if fields := strings.Fields(rest); len(fields) > 0 {
						if t, e := strconv.ParseFloat(fields[0], 64); e == nil && !math.IsNaN(t) && !math.IsInf(t, 0) && sent < count {
							timestamps <- max(0, t)
							sent++
						}
					}
				}
			}
		}
		close(timestamps)
		// A pathological log line must not leave the child blocked on stderr.
		_, _ = io.Copy(io.Discard, stderr)
	}()
	reader := bufio.NewReader(stdout)
	var thumbs []model.Thumbnail
	lastProgress := 0.0
	for len(thumbs) < count {
		if _, peekErr := reader.Peek(1); errors.Is(peekErr, io.EOF) {
			break
		} else if peekErr != nil {
			err = peekErr
			break
		}
		header, peekErr := reader.Peek(24)
		if peekErr != nil || !bytes.Equal(header[:8], []byte("\x89PNG\r\n\x1a\n")) || string(header[12:16]) != "IHDR" {
			err = errors.New("invalid thumbnail PNG header")
			break
		}
		w, h := int(binary.BigEndian.Uint32(header[16:20])), int(binary.BigEndian.Uint32(header[20:24]))
		if _, ok := pixelBytes(w, h); !ok {
			err = errors.New("unsupported thumbnail dimensions")
			break
		}
		img, readErr := png.Decode(reader)
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				err = fmt.Errorf("decode thumbnail: %w", readErr)
			}
			break
		}
		bounds := img.Bounds()
		w, h = bounds.Dx(), bounds.Dy()
		if _, ok := pixelBytes(w, h); !ok {
			err = errors.New("unsupported thumbnail dimensions")
			break
		}
		rgba := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(rgba, rgba.Bounds(), img, bounds.Min, draw.Src)
		timestamp, ok := <-timestamps
		if !ok {
			err = errors.New("ffmpeg omitted thumbnail timestamp")
			break
		}
		thumb := model.Thumbnail{RealTime: timestamp, Width: w, Height: h, RGBA: rgba.Pix}
		thumbs = append(thumbs, thumb)
		if onProgress != nil {
			copyThumb := thumb
			copyThumb.RGBA = bytes.Clone(thumb.RGBA)
			progress := float64(len(thumbs)) / float64(count)
			if duration > 0 {
				progress = math.Min(1, math.Max(progress, timestamp/duration))
			}
			onProgress([]model.Thumbnail{copyThumb}, progress)
			lastProgress = progress
		}
		if ctx.Err() != nil {
			break
		}
	}
	if err != nil || ctx.Err() != nil {
		_ = cmd.Process.Kill()
	}
	<-logDone
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	if waitErr != nil {
		return nil, fmt.Errorf("ffmpeg thumbnails: %w: %s", waitErr, logText.String())
	}
	if len(thumbs) == 0 {
		return nil, errors.New("FFmpeg returned no preview frames")
	}
	if onProgress != nil && lastProgress < 1 {
		onProgress(nil, 1)
	}
	return thumbs, nil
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
	rgba, w, h, err := decodePixels(ctx, f)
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
	return decodePixels(ctx, bytes.NewReader(data))
}

func pixelBytes(w, h int) (int, bool) {
	const maxPixels = 64 << 20
	if w <= 0 || h <= 0 || w > maxPixels/h {
		return 0, false
	}
	return w * h * 4, true
}

func decodePixels(ctx context.Context, r io.ReadSeeker) ([]byte, int, int, error) {
	cfg, _, err := image.DecodeConfig(r)
	if err != nil {
		return nil, 0, 0, err
	}
	if _, ok := pixelBytes(cfg.Width, cfg.Height); !ok {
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
	if _, ok := pixelBytes(bounds.Dx(), bounds.Dy()); !ok {
		return nil, 0, 0, errors.New("unsupported image dimensions")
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
