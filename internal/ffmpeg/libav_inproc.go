package ffmpeg

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/nexmoe/BeePlayer/internal/model"
)

// Use the native demuxer when a tool is absent. An explicit desktop
// executable is authoritative, including its errors.
func (c *Controller) useLibAV(name, override string) bool {
	if c.InProcess || runtime.GOOS == "ios" || runtime.GOOS == "android" {
		return true
	}
	if override != "" {
		return false
	}
	_, err := findExecutable(name)
	return err != nil
}

// Only the common LP64 prefixes of FFmpeg 7, 8 and 9 are used. Verified with
// offsetof from avformat.h, codec_par.h, packet.h, frame.h and avcodec.h.
// In particular AVStream.r_frame_rate and AVFrame.sample_aspect_ratio move
// in FFmpeg 8. Never read them through these prefixes or allocate a prefix
// as if it were a full native object. AVSubtitle is caller-allocated.
type avFormat struct {
	_                        uintptr
	input                    *struct{ name *byte }
	_                        [28]byte
	count                    uint32 // 44
	streams                  **avStream
	_                        [40]byte
	start, duration, bitrate int64 // 96
	_                        [72]byte
	tags                     uintptr // 192
	_                        [16]byte
	interrupt, opaque        uintptr // 216,224
}
type avRational struct{ num, den int32 }

func (q avRational) value() float64 {
	if q.num <= 0 || q.den <= 0 {
		return 0
	}
	return float64(q.num) / float64(q.den)
}

type avStream struct {
	_               uintptr
	index           int32
	_               int32
	params          *avParams // 16
	_               uintptr
	base            avRational // 32
	start, duration int64
	_               int64
	disposition     int32 // 64
	_               int32
	aspect          avRational
	tags            uintptr
	fps             avRational
	picture         avPacket // 96
}
type avParams struct {
	kind, codec   int32
	_             [8]byte
	extra         *byte
	extraSize     int32
	_             int32
	side          *avSideData
	sideCount     int32
	_             [28]byte
	width, height int32 // 72
	aspect        avRational
	_             [20]byte
	transfer      int32 // 108
}
type avSideData struct {
	data *byte
	size uintptr
	kind int32
	_    int32
}
type avPacket struct {
	_                  uintptr
	pts, dts           int64
	data               *byte
	size, index, flags int32
	_                  [20]byte
	duration           int64 // 64
}
type avFrame struct {
	planes        [8]*byte
	strides       [8]int32
	_             uintptr
	width, height int32 // 104
	_             int32
	format        int32
	_             [16]byte
	pts           int64 // 136
}
type avSubtitle struct {
	format            uint16
	_                 uint16
	start, end, count uint32
	rects             **avRect
	pts               int64
}
type avRect struct {
	_         [76]byte
	kind      int32
	text, ass *byte
}
type avTag struct{ key, value *byte }

const (
	avEOF   = -541478725
	avNoPTS = math.MinInt64
)

var errLibAVUnavailable = errors.New("in-process FFmpeg requires compatible 64-bit FFmpeg 7, 8 or 9 libraries")

func supportedAV(v LibraryVersions) bool {
	major := v.AVFormat >> 16
	return unsafe.Sizeof(uintptr(0)) == 8 && major >= 61 && major <= 63 && v.AVCodec>>16 == major && v.AVUtil>>16 == major-2 && v.SWScale>>16 == major-53
}

type libAV struct {
	versions    LibraryVersions
	allocFormat func() *avFormat
	openInput   func(**avFormat, string, uintptr, *uintptr) int32
	findInfo    func(*avFormat, uintptr) int32
	closeInput  func(**avFormat)
	read        func(*avFormat, *avPacket) int32
	seek        func(*avFormat, int32, int64, int32) int32
	codecName   func(int32) string
	dictSet     func(*uintptr, string, string, int32) int32
	dictFree    func(*uintptr)
	iterate     func(uintptr, *avTag) *avTag
	allocPacket func() *avPacket
	freePacket  func(**avPacket)
	unrefPacket func(*avPacket)
	findDecoder func(int32) uintptr
	allocCodec  func(uintptr) uintptr
	freeCodec   func(*uintptr)
	parameters  func(uintptr, *avParams) int32
	openCodec   func(uintptr, uintptr, *uintptr) int32
	send        func(uintptr, *avPacket) int32
	receive     func(uintptr, *avFrame) int32
	allocFrame  func() *avFrame
	freeFrame   func(**avFrame)
	getScale    func(int32, int32, int32, int32, int32, int32, int32, uintptr, uintptr, uintptr) uintptr
	scale       func(uintptr, **byte, *int32, int32, int32, **byte, *int32) int32
	freeScale   func(uintptr)
	decodeSub   func(uintptr, *avSubtitle, *int32, *avPacket) int32
	freeSub     func(*avSubtitle)
	strError    func(int32, *byte, uintptr) int32
	interrupt   uintptr
}

var loadLibAV = sync.OnceValues(discoverLibAV)

// One process-wide callback, and only an integer token in C memory. Interrupt
// blocked HTTP opens and reads too, without retaining Go pointers in FFmpeg.
var avContexts sync.Map
var avToken atomic.Uint64

func avInterrupt(token uintptr) int32 {
	if ctx, ok := avContexts.Load(token); ok && ctx.(context.Context).Err() != nil {
		return 1
	}
	return 0
}

type avInput struct {
	*libAV
	ctx     context.Context
	format  *avFormat
	streams []*avStream
	token   uintptr
}

func (in *avInput) close() {
	if in.format != nil {
		in.closeInput(&in.format)
	}
	avContexts.Delete(in.token)
}

func (in *avInput) failure(op string, code int32) error {
	if err := in.ctx.Err(); err != nil {
		return err
	}
	var b [256]byte
	if in.strError(code, &b[0], uintptr(len(b))) < 0 {
		return fmt.Errorf("libav %s: %d", op, code)
	}
	return fmt.Errorf("libav %s: %s", op, bytes.TrimRight(b[:], "\x00"))
}

func openAV(ctx context.Context, path string) (*avInput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.IndexByte(path, 0) >= 0 {
		return nil, errors.New("invalid media path")
	}
	// A blocking open of a local FIFO cannot be interrupted by FFmpeg.
	if filepath.IsAbs(path) {
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, errors.New("libav requires a regular media file")
		}
	}
	api, err := loadLibAV()
	if err != nil {
		return nil, err
	}
	in := &avInput{libAV: api, ctx: ctx, token: uintptr(avToken.Add(1))}
	var options uintptr
	defer api.dictFree(&options)
	if opts := thumbnailInputOptions(path); len(opts) > 0 {
		if rc := api.dictSet(&options, "protocol_whitelist", opts[1], 0); rc < 0 {
			return nil, in.failure("protocol whitelist", rc)
		}
		if rc := api.dictSet(&options, "rw_timeout", "15000000", 0); rc < 0 {
			return nil, in.failure("network timeout", rc)
		}
	}
	in.format = api.allocFormat()
	if in.format == nil {
		return nil, errors.New("libav: format allocation failed")
	}
	avContexts.Store(in.token, ctx)
	in.format.interrupt, in.format.opaque = api.interrupt, in.token
	ok := false
	defer func() {
		if !ok {
			in.close()
		}
	}()
	if rc := api.openInput(&in.format, path, 0, &options); rc < 0 {
		return nil, in.failure("open input", rc)
	}
	if rc := api.findInfo(in.format, 0); rc < 0 {
		return nil, in.failure("read streams", rc)
	}
	f := in.format
	if f.count == 0 || f.count > 4096 || f.streams == nil || f.input == nil {
		return nil, errors.New("libav: invalid stream table")
	}
	in.streams = unsafe.Slice(f.streams, int(f.count))
	for i, s := range in.streams {
		if s == nil || s.index != int32(i) || s.params == nil || s.base.value() == 0 {
			return nil, errors.New("libav: invalid stream parameters")
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ok = true
	return in, nil
}

// FFmpeg owns NUL-terminated strings. Copy before closing the input or
// freeing the subtitle. Avoid scanning or copying unbounded metadata.
func avString(p *byte, limit int) string {
	if p == nil {
		return ""
	}
	for n := 0; n < limit; n++ {
		if *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) == 0 {
			return string(unsafe.Slice(p, n))
		}
	}
	return ""
}

func (in *avInput) tags(dict uintptr) probeTags {
	var tags probeTags
	entry := in.iterate(dict, nil)
	for i := 0; entry != nil && i < 512; i++ {
		key := strings.ToLower(avString(entry.key, 256))
		switch key {
		case "title", "album", "artist", "album_artist", "genre", "author", "date", "description", "comment", "synopsis", "purl", "mimetype", "filename":
			if tags == nil {
				tags = make(probeTags)
			}
			tags[key] = avString(entry.value, maxText)
		}
		entry = in.iterate(dict, entry)
	}
	return tags
}

func seconds(ticks int64, base float64) float64 {
	if ticks == avNoPTS {
		return 0
	}
	return float64(ticks) * base
}

func (in *avInput) probe() probeResult {
	var p probeResult
	f := in.format
	p.Format.Name = avString(f.input.name, 1024)
	p.Format.Duration = decimal(seconds(f.duration, 1e-6))
	p.Format.Start = decimal(seconds(f.start, 1e-6))
	p.Format.Bitrate = strconv.FormatInt(f.bitrate, 10)
	p.Format.Tags = in.tags(f.tags)
	for _, s := range in.streams {
		par := s.params
		v := stream{Index: int(s.index), Codec: in.codecName(par.codec), Width: int(par.width), Height: int(par.height),
			Tags: in.tags(s.tags), Start: decimal(seconds(s.start, s.base.value())), Duration: decimal(seconds(s.duration, s.base.value())),
			AverageFPS: decimal(s.fps.value()), ColorTransfer: transfer(uint64(par.transfer))}
		switch par.kind {
		case 0:
			v.Type = "video"
		case 1:
			v.Type = "audio"
		case 3:
			v.Type = "subtitle"
		case 4:
			v.Type = "attachment"
		}
		v.Disposition.Default = int(s.disposition & 1)
		v.Disposition.Attached = int(s.disposition & 1024)
		v.Disposition.Timed = int(s.disposition & 2048)
		if par.side != nil && par.sideCount > 0 && par.sideCount <= 256 {
			for _, side := range unsafe.Slice(par.side, par.sideCount) {
				if side.data == nil || side.size == 0 {
					continue
				}
				switch side.kind {
				case 29: // AV_PKT_DATA_DOVI_CONF, AVDOVIDecoderConfigurationRecord
					if side.size >= 8 {
						record := unsafe.Slice(side.data, 8)
						v.SideData = append(v.SideData, streamSideData{DoviProfile: int(record[2]), DoviLevel: int(record[3]), DoviCompat: int(record[7])})
					}
				case 31: // AV_PKT_DATA_DYNAMIC_HDR10_PLUS
					v.SideData = append(v.SideData, streamSideData{Type: "HDR10+ Dynamic Metadata (SMPTE 2094-40)"})
				}
			}
		}
		p.Streams = append(p.Streams, v)
	}
	return p
}

func avArtwork(ctx context.Context, path string) ([]byte, string, error) {
	in, err := openAV(ctx, path)
	if err != nil {
		return nil, "", err
	}
	defer in.close()
	_, _, cover := in.probe().tracks()
	if cover == nil {
		return nil, "", ErrNoArtwork
	}
	s := in.streams[cover.Index]
	data, n := s.picture.data, s.picture.size
	if cover.Type == "attachment" {
		data, n = s.params.extra, s.params.extraSize
	}
	if data == nil || n <= 0 || n > maxCover {
		return nil, "", errors.New("invalid artwork size")
	}
	b := unsafe.Slice(data, n)
	mime := artworkMIME(b)
	if mime == "" {
		return nil, "", errors.New("unsupported artwork attachment format")
	}
	return bytes.Clone(b), mime, nil
}

func (in *avInput) decoder(s *avStream, keyframesOnly bool) (uintptr, error) {
	codec := in.findDecoder(s.params.codec)
	if codec == 0 {
		return 0, fmt.Errorf("libav: decoder unavailable for %s", in.codecName(s.params.codec))
	}
	d := in.allocCodec(codec)
	if d == 0 {
		return 0, errors.New("libav: decoder allocation failed")
	}
	var opts uintptr
	defer in.dictFree(&opts)
	rc := in.parameters(d, s.params)
	if rc >= 0 && s.params.kind == 0 {
		rc = in.dictSet(&opts, "max_pixels", "67108864", 0)
		if rc >= 0 {
			rc = in.dictSet(&opts, "threads", "1", 0)
		}
		if rc >= 0 && keyframesOnly {
			rc = in.dictSet(&opts, "skip_frame", "nokey", 0)
		}
	}
	if rc >= 0 {
		rc = in.openCodec(d, codec, &opts)
	}
	if rc < 0 {
		in.freeCodec(&d)
		return 0, in.failure("open decoder", rc)
	}
	return d, nil
}

// Deliver only the selected stream. A nil packet drains delayed video frames.
func (in *avInput) packets(s *avStream, visit func(*avPacket) (bool, error)) error {
	pkt := in.allocPacket()
	if pkt == nil {
		return errors.New("libav: packet allocation failed")
	}
	defer in.freePacket(&pkt)
	for in.ctx.Err() == nil {
		rc := in.read(in.format, pkt)
		if rc == avEOF {
			_, err := visit(nil)
			return err
		}
		if rc < 0 {
			return in.failure("read packet", rc)
		}
		if pkt.index == s.index {
			stop, err := visit(pkt)
			if stop || err != nil {
				return err
			}
		}
		in.unrefPacket(pkt)
	}
	return in.ctx.Err()
}

// Scale into a padded, aligned stride. Some SIMD implementations write
// through the end of the last vector, including the final scanline.
func (in *avInput) jpegFrame(f *avFrame, s *avStream, limit int) ([]byte, error) {
	w, h := int(f.width), int(f.height)
	if _, ok := pixelBytes(w, h); !ok || f.format < 0 || f.planes[0] == nil {
		return nil, errors.New("libav: invalid decoded frame")
	}
	aspect := s.aspect.value()
	if aspect == 0 {
		aspect = s.params.aspect.value()
	}
	if aspect == 0 {
		aspect = 1
	}
	ratio := float64(w) / float64(h) * aspect
	dw, dh := min(w, limit), min(h, limit, (64<<20)/limit)
	dw = max(1, min(dw, int(math.Round(float64(dh)*ratio))))
	dh = max(1, min(dh, int(math.Round(float64(dw)/ratio))))
	const rgba = 26
	const bilinear = 2
	scale := in.getScale(f.width, f.height, f.format, int32(dw), int32(dh), rgba, bilinear, 0, 0, 0)
	if scale == 0 {
		return nil, errors.New("libav: unsupported video pixel format")
	}
	defer in.freeScale(scale)
	stride := (dw*4 + 63) &^ 63
	img := &image.RGBA{Pix: make([]byte, stride*dh+64), Stride: stride, Rect: image.Rect(0, 0, dw, dh)}
	planes := [4]*byte{&img.Pix[0]}
	strides := [4]int32{int32(stride)}
	if in.scale(scale, &f.planes[0], &f.strides[0], 0, f.height, &planes[0], &strides[0]) != int32(dh) {
		return nil, errors.New("libav: incomplete scaled frame")
	}
	var data bytes.Buffer
	if err := jpeg.Encode(&data, img, &jpeg.Options{Quality: 90}); err != nil {
		return nil, err
	}
	return data.Bytes(), nil
}

func avFrames(ctx context.Context, path string, width, count int, seek float64, exact bool, progress func([]model.Thumbnail, float64), publish func(ThumbnailBatch, float64)) (ThumbnailBatch, error) {
	batch := ThumbnailBatch{width: width}
	in, err := openAV(ctx, path)
	if err != nil {
		return batch, err
	}
	defer in.close()
	p := in.probe()
	video, _, _ := p.tracks()
	if video == nil {
		return batch, ErrNoVideo
	}
	if video.needsSDRConversion() {
		return batch, errHDRThumbnailUnsupported
	}
	s := in.streams[video.Index]
	base := s.base.value()
	duration := number(video.Duration)
	if duration <= 0 {
		duration = p.duration()
	}
	if duration <= 0 {
		count = 1
	}
	start := seconds(in.format.start, 1e-6)
	if seek > 0 && (duration <= 0 || seek < duration) {
		target := (seek + start) / base
		if target < math.MaxInt64 && target > math.MinInt64 {
			if rc := in.seek(in.format, s.index, int64(target), 1); rc < 0 {
				return batch, in.failure("seek", rc)
			}
		}
	}
	decoder, err := in.decoder(s, !exact)
	if err != nil {
		return batch, err
	}
	defer in.freeCodec(&decoder)
	f := in.allocFrame()
	if f == nil {
		return batch, errors.New("libav: frame allocation failed")
	}
	defer in.freeFrame(&f)
	next := 0.0
	if exact {
		next = seek
	}
	err = in.packets(s, func(pkt *avPacket) (bool, error) {
		if rc := in.send(decoder, pkt); rc < 0 {
			return true, in.failure("send video", rc)
		}
		for ctx.Err() == nil {
			rc := in.receive(decoder, f)
			if rc == avEOF || rc == -int32(syscall.EAGAIN) {
				return false, nil
			}
			if rc < 0 {
				return true, in.failure("decode video", rc)
			}
			pts := f.pts
			if pts == avNoPTS && pkt != nil {
				pts = pkt.pts
			}
			at := max(0, seconds(pts, base)-start)
			if at+base/2 < next {
				continue
			}
			data, err := in.jpegFrame(f, s, width)
			if err != nil {
				return true, err
			}
			frame := thumbnailFrame{timestamp: at, data: data}
			batch.frames = append(batch.frames, frame)
			next = at + duration/float64(count)
			if publish != nil {
				publish(batch, float64(len(batch.frames))/float64(count))
			}
			if progress != nil {
				thumb, err := frame.decode(ctx, width)
				if err != nil {
					return true, err
				}
				progress([]model.Thumbnail{thumb}, float64(len(batch.frames))/float64(count))
			}
			if len(batch.frames) == count {
				return true, ctx.Err()
			}
		}
		return true, ctx.Err()
	})
	if err != nil {
		return ThumbnailBatch{}, err
	}
	if len(batch.frames) == 0 {
		return batch, ErrNoVideo
	}
	if progress != nil && len(batch.frames) < count {
		progress(nil, 1)
	}
	return batch, ctx.Err()
}

func avPoster(ctx context.Context, path string, width int, at float64) (thumbnailFrame, error) {
	batch, err := avFrames(ctx, path, width, 1, at, false, nil, nil)
	if err != nil && at > 0 && ctx.Err() == nil {
		batch, err = avFrames(ctx, path, width, 1, 0, false, nil, nil)
	}
	if err != nil {
		return thumbnailFrame{}, err
	}
	return batch.frames[0], nil
}

func (in *avInput) subtitleStream(selector string) (*avStream, error) {
	spec, ok := strings.CutPrefix(selector, "0:")
	relative := strings.HasPrefix(spec, "s:")
	index, err := strconv.Atoi(strings.TrimPrefix(spec, "s:"))
	if ok && err == nil && index >= 0 {
		for _, s := range in.streams {
			if s.params.kind != 3 {
				continue
			}
			if (relative && index == 0) || (!relative && index == int(s.index)) {
				return s, nil
			}
			if relative {
				index--
			}
		}
	}
	return nil, fmt.Errorf("no subtitle stream for selector %q", selector)
}

// libavcodec returns ASS events as ReadOrder,Layer,Style,Name,MarginL,
// MarginR,MarginV,Effect,Text even for decoded mov_text and SubRip packets.
var assOverrides = regexp.MustCompile(`\{\\[^}]*\}`)
var assEscapes = strings.NewReplacer(`\N`, "\n", `\n`, "\n", `\h`, " ")
var vttEscapes = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\x00", "�")

func assText(event string) string {
	if fields := strings.SplitN(event, ",", 9); len(fields) == 9 {
		event = fields[8]
	}
	return assEscapes.Replace(assOverrides.ReplaceAllString(event, ""))
}

func vttTime(ms int64) string {
	return fmt.Sprintf("%02d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

func writeCue(out *bytes.Buffer, start, end int64, text string) error {
	start = max(start, 0)
	if end <= start {
		return nil
	}
	var lines []string
	for line := range strings.SplitSeq(strings.ReplaceAll(text, "\r", "\n"), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, vttEscapes.Replace(strings.ToValidUTF8(line, "�")))
		}
	}
	if len(lines) == 0 {
		return nil
	}
	fmt.Fprintf(out, "%s --> %s\n%s\n\n", vttTime(start), vttTime(end), strings.Join(lines, "\n"))
	if out.Len() > 16<<20 {
		return errors.New("WebVTT output exceeds size limit")
	}
	return nil
}

func avWebVTT(ctx context.Context, path, selector string) ([]byte, error) {
	in, err := openAV(ctx, path)
	if err != nil {
		return nil, err
	}
	defer in.close()
	s, err := in.subtitleStream(selector)
	if err != nil {
		return nil, err
	}
	switch name := in.codecName(s.params.codec); name {
	case "ass", "ssa", "subrip", "srt", "text", "webvtt", "mov_text", "microdvd", "sami", "mpl2", "jacosub", "realtext", "subviewer", "subviewer1", "vplayer", "pjs":
	default:
		return nil, fmt.Errorf("unsupported text subtitle codec %q", name)
	}
	decoder, err := in.decoder(s, false)
	if err != nil {
		return nil, err
	}
	defer in.freeCodec(&decoder)
	var out bytes.Buffer
	out.WriteString("WEBVTT\n\n")
	base := s.base.value() * 1000
	offset := seconds(in.format.start, 0.001)
	err = in.packets(s, func(pkt *avPacket) (bool, error) {
		if pkt == nil || pkt.pts == avNoPTS {
			return false, nil
		}
		if pkt.size > maxText {
			return true, errors.New("libav: subtitle packet exceeds limit")
		}
		var sub avSubtitle
		var got int32
		if rc := in.decodeSub(decoder, &sub, &got, pkt); rc < 0 {
			return true, in.failure("decode subtitles", rc)
		}
		if got == 0 {
			return false, nil
		}
		defer in.freeSub(&sub)
		if sub.format != 1 || sub.count > 1024 || sub.count > 0 && sub.rects == nil {
			return true, errors.New("invalid text subtitle")
		}
		var text strings.Builder
		for _, r := range unsafe.Slice(sub.rects, sub.count) {
			if r == nil {
				continue
			}
			if text.Len() > 0 {
				text.WriteByte('\n')
			}
			if r.ass != nil {
				text.WriteString(assText(avString(r.ass, maxText)))
			} else {
				text.WriteString(avString(r.text, maxText))
			}
			if text.Len() > maxText {
				return true, errors.New("subtitle cue exceeds limit")
			}
		}
		pts := int64(math.Round(float64(pkt.pts)*base - offset))
		start := pts + int64(sub.start)
		end := pts + int64(sub.end)
		if end <= start || sub.end == math.MaxUint32 {
			end = pts + int64(math.Round(float64(pkt.duration)*base))
		}
		if end <= start {
			end = start + 2000
		}
		return false, writeCue(&out, start, end, text.String())
	})
	if err != nil {
		return nil, err
	}
	return out.Bytes(), ctx.Err()
}
