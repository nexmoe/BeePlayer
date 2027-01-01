package ffmpeg

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"math/bits"
	"os"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

var errNativeFallback = errors.New("unsupported or incomplete local media headers")

const (
	isoFormat = "mov,mp4,m4a,3gp,3g2,mj2"
	maxCover  = 16 << 20
	maxText   = 256 << 10
)

// Each span is an independently bounded cursor into the same file. Scalar
// reads share one read-ahead window. Skipping mdat, clusters, padding, sample
// tables and cover images does not allocate or read their contents.
type headerReader struct {
	ctx         context.Context
	file        io.ReaderAt
	size        int64
	start, stop int64
	window      [4096]byte
	budget      int64
	steps       int
	failed      bool
}

type mediaSpan struct {
	*headerReader
	pos, end int64
}

func headers(ctx context.Context, f io.ReaderAt, size int64) mediaSpan {
	return mediaSpan{&headerReader{ctx: ctx, file: f, size: size, budget: 32 << 20, steps: 65536}, 0, size}
}

func (s mediaSpan) left() int64 { return s.end - s.pos }

func (s mediaSpan) more() bool {
	if s.failed || s.pos == s.end {
		return false
	}
	s.steps--
	if s.steps < 0 || s.ctx.Err() != nil {
		s.failed = true
	}
	return !s.failed
}

func (s *mediaSpan) take(n int64) mediaSpan {
	if n < 0 || n > s.left() || s.failed {
		s.failed = true
		return mediaSpan{headerReader: s.headerReader}
	}
	sub := mediaSpan{s.headerReader, s.pos, s.pos + n}
	s.pos += n
	return sub
}

func (s mediaSpan) after(n int64) mediaSpan {
	s.take(n)
	return s
}

// view is borrowed until the next read. Both total disk I/O and the number
// of elements visited are capped, including for sparse or cyclic indexes.
func (s mediaSpan) view(off, n int64) []byte {
	if off < 0 || off > s.left() || n < 0 || n > s.left()-off || s.failed {
		s.failed = true
		return nil
	}
	pos := s.pos + off
	if pos >= s.start && pos+n <= s.stop {
		return s.window[pos-s.start : pos-s.start+n]
	}
	if n > int64(len(s.window)) {
		return s.after(off).copyBytes(n)
	}
	size := min(s.size-pos, int64(len(s.window)))
	s.budget -= size
	if s.budget < 0 || s.ctx.Err() != nil {
		s.failed = true
		return nil
	}
	if _, err := s.file.ReadAt(s.window[:size], pos); err != nil {
		s.failed = true
		return nil
	}
	s.start, s.stop = pos, pos+size
	return s.window[:n]
}

func (s mediaSpan) copyBytes(n int64) []byte {
	if n < 0 || n > s.left() || n > s.budget || s.failed || s.ctx.Err() != nil {
		s.failed = true
		return nil
	}
	s.budget -= n
	data := make([]byte, n)
	if _, err := s.file.ReadAt(data, s.pos); err != nil {
		s.failed = true
		return nil
	}
	return data
}

func (s mediaSpan) be(off, n int64) (v uint64) {
	for _, b := range s.view(off, n) {
		v = v<<8 | uint64(b)
	}
	return
}

func (s mediaSpan) le(off, n int64) (v uint64) {
	b := s.view(off, n)
	for i := len(b) - 1; i >= 0; i-- {
		v = v<<8 | uint64(b[i])
	}
	return
}

func (s mediaSpan) fourcc(off int64) string { return string(s.view(off, 4)) }
func (s mediaSpan) text() string {
	if s.left() > maxText {
		s.failed = true
		return ""
	}
	return strings.TrimRight(string(s.view(0, s.left())), "\x00")
}

type nativeMedia struct {
	probeResult
	cover   mediaSpan
	readArt bool
}

func probeNative(ctx context.Context, path string, readArt bool) (probeResult, []byte, error) {
	if err := ctx.Err(); err != nil {
		return probeResult{}, nil, err
	}
	// Do not block on FIFOs, or treat devices as seekable media.
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return probeResult{}, nil, errNativeFallback
	}
	f, err := os.Open(path)
	if err != nil {
		return probeResult{}, nil, errNativeFallback
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return probeResult{}, nil, errNativeFallback
	}
	return parseNative(headers(ctx, f, info.Size()), readArt)
}

func parseNative(file mediaSpan, readArt bool) (probeResult, []byte, error) {
	m := nativeMedia{readArt: readArt}
	m.Format.Tags = make(probeTags)
	switch file.fourcc(0) {
	case "\x1a\x45\xdf\xa3":
		m.matroska(file)
	case "fLaC":
		m.flac(file.after(4))
	case "RIFF":
		m.wave(file)
	case "OggS":
		m.ogg(file)
	default:
		switch file.fourcc(4) {
		case "ftyp", "moov", "mdat", "wide", "free", "skip":
			m.movie(file)
		default:
			if string(file.view(0, 3)) == "ID3" || file.be(0, 2)&0xffe0 == 0xffe0 {
				m.mp3(file)
			}
		}
	}
	if err := file.ctx.Err(); err != nil {
		return probeResult{}, nil, err
	}
	video, audio, _ := m.tracks()
	duration := m.duration()
	if file.failed || video == nil && audio == nil || duration <= 0 || duration >= float64(math.MaxInt64)/1e9 {
		return probeResult{}, nil, errNativeFallback
	}
	for _, s := range m.Streams {
		if (s.Type == "audio" || s.Type == "video") && s.Codec == "" {
			return probeResult{}, nil, errNativeFallback
		}
		if s.Type == "video" && (s.Width <= 0 || s.Height <= 0 || s.Width > 65535 || s.Height > 65535 || rate(s.AverageFPS) <= 0) {
			return probeResult{}, nil, errNativeFallback
		}
	}
	var art []byte
	if m.cover.left() > 0 {
		pic := stream{Type: "video", Index: len(m.Streams)}
		pic.Disposition.Attached = 1
		m.Streams = append(m.Streams, pic)
		if readArt {
			if m.cover.left() > maxCover {
				return probeResult{}, nil, errNativeFallback
			}
			art = m.cover.copyBytes(m.cover.left())
			if artworkMIME(art) == "" {
				return probeResult{}, nil, errNativeFallback
			}
		}
	}
	m.Format.Size = strconv.FormatInt(file.size, 10)
	bitrate := float64(file.size) * 8 / duration
	if bitrate >= math.MaxInt64 {
		return probeResult{}, nil, errNativeFallback
	}
	m.Format.Bitrate = strconv.FormatInt(int64(bitrate), 10)
	if err := file.ctx.Err(); err != nil {
		return probeResult{}, nil, err
	}
	return m.probeResult, art, nil
}

func (m *nativeMedia) picture(data mediaSpan) {
	if m.cover.left() == 0 && data.left() > 0 {
		m.cover = data
	}
}

func (m *nativeMedia) addTrack(s stream, src mediaSpan) {
	if len(m.Streams) >= 128 {
		src.failed = true
		return
	}
	s.Index = len(m.Streams)
	m.Streams = append(m.Streams, s)
}

func decimal(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
func (m *nativeMedia) audio(s mediaSpan, name, codec string, seconds float64) {
	m.Format.Name = name
	m.Format.Duration = decimal(seconds)
	m.addTrack(stream{Type: "audio", Codec: codec, Duration: m.Format.Duration}, s)
}

func tagName(key string) string {
	switch key = strings.ToLower(key); key {
	case "albumartist", "album artist":
		key = "album_artist"
	case "date_released", "year":
		key = "date"
	case "title", "artist", "album", "album_artist", "author", "genre", "date", "description", "comment", "purl", "synopsis":
	default:
		return ""
	}
	return key
}

func (m *nativeMedia) tag(key, value string) {
	if key = tagName(key); key != "" && value != "" && m.Format.Tags[key] == "" {
		m.Format.Tags[key] = value
	}
}

func transfer(v uint64) string {
	switch v {
	case 16:
		return "smpte2084"
	case 18:
		return "arib-std-b67"
	}
	return ""
}

func (s *stream) dolbyVision(data mediaSpan) {
	profile := int(data.be(2, 1) >> 1)
	if profile != 0 {
		record := streamSideData{DoviProfile: profile}
		if data.left() >= 5 {
			record.DoviLevel = int(data.be(2, 2) >> 3 & 63)
			record.DoviCompat = int(data.be(4, 1) >> 4)
		}
		s.SideData = []streamSideData{record}
	}
}

// ISO Base Media File Format and QuickTime. Nesting is fixed by the
// container grammar, never by arbitrary box names supplied by the file.
func (s *mediaSpan) box() (string, mediaSpan) {
	h := s.take(8)
	name, n := h.fourcc(4), h.be(0, 4)
	switch n {
	case 0:
		return name, s.take(s.left())
	case 1:
		n = s.take(8).be(0, 8)
		if n < 16 || n > math.MaxInt64 {
			s.failed = true
		}
		return name, s.take(int64(n) - 16)
	}
	return name, s.take(int64(n) - 8)
}

func movieClock(s mediaSpan) (float64, float64) {
	var scale, duration uint64
	switch s.be(0, 1) {
	case 0:
		scale, duration = s.be(12, 4), s.be(16, 4)
		if duration == math.MaxUint32 {
			duration = 0
		}
	case 1:
		scale, duration = s.be(20, 4), s.be(24, 8)
		if duration == math.MaxUint64 {
			duration = 0
		}
	default:
		s.failed = true
	}
	if scale == 0 {
		s.failed = true
		return 0, 0
	}
	return float64(scale), float64(duration) / float64(scale)
}

func (m *nativeMedia) movie(file mediaSpan) {
	m.Format.Name = isoFormat
	var movie, data bool
	for file.more() {
		name, box := file.box()
		switch name {
		case "mdat":
			data = data || box.left() > 0
		case "moof":
			file.failed = true // fragmented timing requires the demuxer
		case "moov":
			if movie {
				file.failed = true
				return
			}
			movie = true
			for box.more() {
				name, child := box.box()
				switch name {
				case "mvhd":
					_, d := movieClock(child)
					m.Format.Duration = decimal(d)
				case "trak":
					m.movieTrack(child)
				case "udta":
					m.movieTags(child)
				case "meta":
					m.movieMeta(child)
				case "mvex":
					file.failed = true
				}
			}
		}
		if movie && data {
			break
		}
	}
	if !movie || !data {
		file.failed = true
	}
}

var movieCodecs = map[string]string{
	"avc1": "h264", "avc3": "h264", "hvc1": "hevc", "hev1": "hevc", "dvh1": "hevc", "dvhe": "hevc", "av01": "av1", "vp09": "vp9", "mp4v": "mpeg4",
	"apch": "prores", "apcn": "prores", "apcs": "prores", "apco": "prores", "ap4h": "prores", "ap4x": "prores",
	"mp4a": "aac", "Opus": "opus", "fLaC": "flac", "ac-3": "ac3", "ec-3": "eac3", "alac": "alac", ".mp3": "mp3",
	"sowt": "pcm_s16le", "twos": "pcm_s16be", "in24": "pcm_s24be", "in32": "pcm_s32be",
}

func (m *nativeMedia) movieTrack(track mediaSpan) {
	var st stream
	var table mediaSpan
	var scale, seconds float64
	for track.more() {
		name, b := track.box()
		switch name {
		case "tkhd":
			off := int64(40)
			if b.be(0, 1) == 1 {
				off += 12
			}
			st.Disposition.Default = int(b.be(3, 1) & 1)
			// Preserve coded dimensions as ffprobe does. The transform applies
			// to presentation, including the AVFoundation poster.
			a, c := int32(b.be(off, 4)), int32(b.be(off+4, 4))
			switch {
			case a == 0 && c == 65536:
				st.rotation = 90
			case a == 0 && c == -65536:
				st.rotation = 270
			case a == -65536 && c == 0:
				st.rotation = 180
			}
			st.Width, st.Height = int(b.be(off+36, 2)), int(b.be(off+40, 2))
		case "mdia":
			for b.more() {
				name, child := b.box()
				switch name {
				case "hdlr":
					switch child.fourcc(8) {
					case "vide":
						st.Type = "video"
					case "soun":
						st.Type = "audio"
					case "subt", "sbtl", "text", "clcp", "tmcd", "meta":
						st.Type = "data"
					default:
						track.failed = true
					}
				case "mdhd":
					scale, seconds = movieClock(child)
				case "minf":
					for child.more() {
						n, t := child.box()
						if n == "stbl" {
							table = t
						}
					}
				}
			}
		}
	}
	if st.Type == "data" {
		m.addTrack(st, track)
		return
	}
	if st.Type == "" || table.left() == 0 || scale == 0 {
		track.failed = true
		return
	}
	st.Duration = decimal(seconds)
	var count, ticks, samples uint64
	for table.more() {
		name, b := table.box()
		switch name {
		case "stsd":
			if b.be(4, 4) != 1 {
				track.failed = true
				return
			}
			b = b.after(8)
			codec, entry := b.box()
			st.Codec = movieCodecs[codec]
			if st.Type == "video" {
				if w, h := int(entry.be(24, 2)), int(entry.be(26, 2)); w > 0 && h > 0 {
					st.Width, st.Height = w, h
				}
				entry = entry.after(78)
				for entry.more() {
					n, ext := entry.box()
					switch n {
					case "colr":
						if kind := ext.fourcc(0); kind == "nclx" || kind == "nclc" {
							st.ColorTransfer = transfer(ext.be(6, 2))
						}
					case "dvcC", "dvvC", "dvwC":
						st.dolbyVision(ext)
					}
				}
			}
		case "stsz", "stz2":
			samples = b.be(8, 4)
		case "stts":
			if st.Type != "video" {
				continue
			}
			n := b.be(4, 4)
			if b.left() < 8 || n > uint64(b.left()-8)/8 {
				track.failed = true
				return
			}
			if n > 65536 {
				continue // long VFR tables use stsz and mdhd
			}
			for i := int64(8); i < 8+int64(n)*8; i += 8 {
				frames, delta := b.be(i, 4), b.be(i+4, 4)
				count += frames
				if count > math.MaxUint32 || b.failed {
					track.failed = true
					return
				}
				ticks += frames * delta
			}
		}
	}
	if st.Type == "video" {
		if ticks > 0 {
			st.AverageFPS = decimal(float64(count) * scale / float64(ticks))
		} else if seconds > 0 && samples > 0 {
			st.AverageFPS = decimal(float64(samples) / seconds)
		}
	}
	m.addTrack(st, track)
}

var movieTagNames = map[string]string{
	"\xa9nam": "title", "\xa9ART": "artist", "aART": "album_artist", "\xa9alb": "album", "\xa9gen": "genre", "\xa9day": "date", "desc": "description", "ldes": "synopsis", "\xa9cmt": "comment", "purl": "purl", "\xa9url": "purl", "\xa9aut": "author",
}

func (m *nativeMedia) movieTags(s mediaSpan) {
	for s.more() {
		name, b := s.box()
		if name == "meta" {
			m.movieMeta(b)
			continue
		}
		// Classic QuickTime user data begins with a length and language.
		if key := movieTagNames[name]; key != "" {
			n := int64(b.be(0, 2))
			b = b.after(4)
			m.tag(key, b.take(n).text())
		}
	}
}

func (m *nativeMedia) movieMeta(s mediaSpan) {
	// ISO FullBox has a version/flags word. QuickTime can omit it.
	if s.fourcc(4) != "hdlr" {
		s = s.after(4)
	}
	var keys []string
	for s.more() {
		name, b := s.box()
		switch name {
		case "keys":
			n := b.be(4, 4)
			if n > 1024 {
				s.failed = true
				return
			}
			b = b.after(8)
			for range n {
				_, k := b.box()
				keys = append(keys, k.text())
			}
		case "ilst":
			for b.more() {
				atom, item := b.box()
				key := movieTagNames[atom]
				if len(keys) > 0 && len(atom) == 4 {
					if i := binary.BigEndian.Uint32([]byte(atom)); i > 0 && i <= uint32(len(keys)) {
						key = keys[i-1]
					}
				}
				if key == "" && atom != "covr" && atom != "gnre" {
					continue
				}
				for item.more() {
					typ, val := item.box()
					if typ != "data" {
						continue
					}
					kind := val.be(0, 4)
					val = val.after(8)
					switch atom {
					case "covr":
						m.picture(val)
					case "gnre":
						m.tag("genre", id3Genre(int(val.be(0, 2))-1))
					default:
						if kind == 2 {
							m.tag(key, decodeTag(val, 2))
						} else {
							m.tag(key, val.text())
						}
					}
				}
			}
		}
	}
}

// Matroska IDs retain their marker bit. Only Segment and Cluster may
// extend to the end of their parent with an unknown size.
const (
	mkvSegment = 0x18538067
	mkvSeek    = 0x114d9b74
	mkvInfo    = 0x1549a966
	mkvTracks  = 0x1654ae6b
	mkvCluster = 0x1f43b675
	mkvArt     = 0x1941a469
	mkvTags    = 0x1254c367
)

func (s *mediaSpan) vint(id bool) (uint64, bool) {
	n := bits.LeadingZeros8(byte(s.be(0, 1))) + 1
	if n > 8 || id && n > 4 {
		s.failed = true
		return 0, false
	}
	v := s.take(int64(n)).be(0, int64(n))
	if id {
		return v, false
	}
	mask := uint64(1)<<(7*n) - 1
	return v & mask, v&mask == mask
}

func (s *mediaSpan) element() (uint64, mediaSpan) {
	id, _ := s.vint(true)
	size, unknown := s.vint(false)
	if unknown {
		if id != mkvSegment && id != mkvCluster {
			s.failed = true
		}
		size = uint64(s.left())
	}
	return id, s.take(int64(size))
}
func (s mediaSpan) uint() uint64 {
	if s.left() < 1 || s.left() > 8 {
		s.failed = true
		return 0
	}
	return s.be(0, s.left())
}

func (m *nativeMedia) matroska(file mediaSpan) {
	id, header := file.element()
	if id != 0x1a45dfa3 {
		return
	}
	for header.more() {
		id, b := header.element()
		if id == 0x4282 {
			if doc := b.text(); doc != "matroska" && doc != "webm" {
				return
			}
			m.Format.Name = "matroska,webm"
		}
	}
	if m.Format.Name == "" {
		return
	}
	for file.more() {
		id, seg := file.element()
		if id != mkvSegment {
			continue
		}
		// Collect top-level positions first. A second SeekHead can index
		// attachments and tags after the clusters. Never follow a link twice.
		var refs []mkvReference
		seen := make(map[int64]bool)
		scan := seg
		for scan.more() {
			start := scan.pos
			id, b := scan.element()
			if id == mkvCluster {
				break
			}
			seen[start] = true
			if id == mkvSeek {
				refs = append(refs, seekEntries(b)...)
			} else {
				m.mkvSection(id, b)
			}
		}
		for i := 0; i < len(refs); i++ {
			r := refs[i]
			if r.offset >= uint64(seg.left()) || i >= 1024 {
				seg.failed = true
				return
			}
			at := seg.after(int64(r.offset))
			if seen[at.pos] {
				continue
			}
			seen[at.pos] = true
			id, b := at.element()
			if id != r.id {
				seg.failed = true
				return
			}
			if id == mkvSeek {
				refs = append(refs, seekEntries(b)...)
			} else {
				m.mkvSection(id, b)
			}
		}
		return
	}
}

type mkvReference struct{ id, offset uint64 }

func seekEntries(head mediaSpan) []mkvReference {
	var refs []mkvReference
	for head.more() {
		id, seek := head.element()
		if id != 0x4dbb {
			continue
		}
		var r mkvReference
		for seek.more() {
			id, b := seek.element()
			switch id {
			case 0x53ab:
				r.id = b.uint()
			case 0x53ac:
				r.offset = b.uint()
			}
		}
		switch r.id {
		case mkvSeek, mkvInfo, mkvTracks, mkvTags, mkvArt:
			refs = append(refs, r)
		}
	}
	return refs
}

func (m *nativeMedia) mkvSection(id uint64, s mediaSpan) {
	switch id {
	case mkvInfo:
		scale, duration := uint64(1e6), 0.0
		for s.more() {
			id, b := s.element()
			switch id {
			case 0x2ad7b1:
				scale = b.uint()
			case 0x4489:
				switch b.left() {
				case 4:
					duration = float64(math.Float32frombits(uint32(b.uint())))
				case 8:
					duration = math.Float64frombits(b.uint())
				default:
					s.failed = true
				}
			case 0x7ba9:
				m.tag("title", b.text())
			}
		}
		m.Format.Duration = decimal(duration * float64(scale) / 1e9)
	case mkvTracks:
		for s.more() {
			id, b := s.element()
			if id == 0xae {
				m.mkvTrack(b)
			}
		}
	case mkvTags:
		for s.more() {
			id, b := s.element()
			if id == 0x7373 {
				m.mkvTag(b)
			}
		}
	case mkvArt:
		for s.more() {
			id, att := s.element()
			if id != 0x61a7 {
				continue
			}
			a := stream{Tags: probeTags{}}
			var data mediaSpan
			for att.more() {
				id, b := att.element()
				switch id {
				case 0x466e:
					a.Tags["filename"] = b.text()
				case 0x4660:
					a.Tags["mimetype"] = b.text()
				case 0x465c:
					data = b
				}
			}
			if a.isImageAttachment() {
				m.picture(data)
			}
		}
	}
}

var matroskaCodecs = map[string]string{
	"V_MPEG4/ISO/AVC": "h264", "V_MPEGH/ISO/HEVC": "hevc", "V_VP8": "vp8", "V_VP9": "vp9", "V_AV1": "av1", "V_MPEG4/ISO/ASP": "mpeg4", "V_MPEG4/ISO/SP": "mpeg4", "V_MPEG2": "mpeg2video", "V_PRORES": "prores",
	"A_AAC": "aac", "A_OPUS": "opus", "A_VORBIS": "vorbis", "A_FLAC": "flac", "A_MPEG/L3": "mp3", "A_AC3": "ac3", "A_EAC3": "eac3", "A_DTS": "dts", "A_TRUEHD": "truehd", "A_ALAC": "alac",
}

func (m *nativeMedia) mkvTrack(track mediaSpan) {
	var st stream
	var codec string
	var depth uint64
	st.Disposition.Default = 1
	for track.more() {
		id, b := track.element()
		switch id {
		case 0x83:
			switch b.uint() {
			case 1:
				st.Type = "video"
			case 2:
				st.Type = "audio"
			case 17:
				st.Type = "subtitle"
			default:
				track.failed = true
			}
		case 0x86:
			codec = b.text()
		case 0x88:
			st.Disposition.Default = int(b.uint() & 1)
		case 0x23e383:
			if ns := b.uint(); ns > 0 {
				st.AverageFPS = decimal(1e9 / float64(ns))
			}
		case 0xe1:
			for b.more() {
				id, v := b.element()
				if id == 0x6264 {
					depth = v.uint()
				}
			}
		case 0xe0:
			for b.more() {
				id, v := b.element()
				switch id {
				case 0xb0:
					st.Width = int(v.uint())
				case 0xba:
					st.Height = int(v.uint())
				case 0x55b0:
					for v.more() {
						id, c := v.element()
						if id == 0x55ba {
							st.ColorTransfer = transfer(c.uint())
						}
					}
				}
			}
		case 0x41e4: // BlockAdditionMapping
			var kind string
			var data mediaSpan
			for b.more() {
				id, v := b.element()
				switch id {
				case 0x41e7:
					if v.left() == 4 {
						kind = v.fourcc(0)
					}
				case 0x41ed:
					data = v
				}
			}
			if (kind == "dvcC" || kind == "dvvC") && data.left() >= 3 {
				st.dolbyVision(data)
			}
		}
	}
	st.Codec = matroskaCodecs[codec]
	if codec == "A_PCM/INT/LIT" {
		st.Codec = pcmCodec(1, depth)
	}
	if st.Type == "" {
		track.failed = true
		return
	}
	m.addTrack(st, track)
}

func (m *nativeMedia) mkvTag(tag mediaSpan) {
	// A stream, chapter or attachment title must not replace the movie title.
	check := tag
	for check.more() {
		id, b := check.element()
		if id != 0x63c0 {
			continue
		}
		for b.more() {
			id, v := b.element()
			switch id {
			case 0x63c5, 0x63c9, 0x63c4, 0x63c6:
				if v.uint() != 0 {
					return
				}
			}
		}
	}
	for tag.more() {
		id, b := tag.element()
		if id != 0x67c8 {
			continue
		}
		var k, v string
		for b.more() {
			id, text := b.element()
			switch id {
			case 0x45a3:
				k = text.text()
			case 0x4487:
				v = text.text()
			}
		}
		m.tag(k, v)
	}
}

// FLAC and Vorbis comments share both the tag layout and the PICTURE
// structure. A binary PICTURE can be skipped without buffering the image.
func flacClock(s mediaSpan) (uint64, uint64) {
	if s.left() != 34 {
		s.failed = true
		return 0, 0
	}
	v := s.be(10, 8)
	return v >> 44, v & 0xfffffffff
}

func (m *nativeMedia) flac(file mediaSpan) {
	var rate, total uint64
	for file.more() {
		typ := file.be(0, 1)
		size := file.be(1, 3)
		file = file.after(4)
		b := file.take(int64(size))
		switch typ & 127 {
		case 0:
			rate, total = flacClock(b)
		case 4:
			m.comments(b)
		case 6:
			m.flacPicture(b)
		}
		if typ&128 != 0 {
			if rate != 0 && file.left() > 0 {
				m.audio(file, "flac", "flac", float64(total)/float64(rate))
			}
			return
		}
	}
}

func (s *mediaSpan) sizedBE() mediaSpan {
	length := s.take(4).be(0, 4)
	return s.take(int64(length))
}
func (s *mediaSpan) sizedLE() mediaSpan {
	length := s.take(4).le(0, 4)
	return s.take(int64(length))
}

func (m *nativeMedia) flacPicture(b mediaSpan) {
	b = b.after(4)
	mime := b.sizedBE().text()
	if mime == "-->" {
		return
	}
	b.sizedBE() // description
	b = b.after(16)
	m.picture(b.sizedBE())
}

func (m *nativeMedia) comments(b mediaSpan) {
	b.sizedLE() // vendor
	count := b.take(4).le(0, 4)
	if count > 16384 {
		b.failed = true
		return
	}
	// FFmpeg maps Vorbis DESCRIPTION to comment and joins repeated values.
	fields := make(map[string]*strings.Builder)
	for range count {
		if !b.more() {
			b.failed = true
			return
		}
		item := b.sizedLE()
		prefix := item.view(0, min(item.left(), 128))
		i := bytes.IndexByte(prefix, '=')
		if i <= 0 {
			continue
		}
		name := string(prefix[:i])
		value := item.after(int64(i + 1))
		if strings.EqualFold(name, "METADATA_BLOCK_PICTURE") {
			if value.left() == 0 || m.cover.left() > 0 {
				continue
			}
			if !m.readArt {
				m.picture(value)
				continue
			}
			if value.left() > 24<<20 {
				b.failed = true
				return
			}
			encoded := value.view(0, value.left())
			raw := make([]byte, base64.StdEncoding.DecodedLen(len(encoded)))
			n, err := base64.StdEncoding.Decode(raw, encoded)
			if err != nil {
				b.failed = true
				return
			}
			block := headers(b.ctx, bytes.NewReader(raw[:n]), int64(n))
			m.flacPicture(block)
			if block.failed || m.cover.left() == 0 {
				b.failed = true
				return
			}
		} else if key := tagName(name); key != "" {
			if key == "description" {
				key = "comment"
			}
			dst := fields[key]
			if dst == nil {
				dst = new(strings.Builder)
				fields[key] = dst
			}
			if int64(dst.Len())+value.left() > maxText {
				b.failed = true
				return
			}
			if dst.Len() > 0 {
				dst.WriteByte(';')
			}
			dst.WriteString(value.text())
		}
	}
	for k, v := range fields {
		m.tag(k, v.String())
	}
}

func pcmCodec(kind, depth uint64) string {
	if kind == 1 {
		switch depth {
		case 8:
			return "pcm_u8"
		case 16, 24, 32, 64:
			return "pcm_s" + strconv.Itoa(int(depth)) + "le"
		}
	}
	if kind == 3 && (depth == 32 || depth == 64) {
		return "pcm_f" + strconv.Itoa(int(depth)) + "le"
	}
	return ""
}

func (s *mediaSpan) riffChunk() (string, mediaSpan) {
	h := s.take(8)
	size := int64(h.le(4, 4))
	v := s.take(size)
	if size&1 != 0 && s.left() > 0 {
		s.take(1)
	}
	return h.fourcc(0), v
}

func (m *nativeMedia) wave(file mediaSpan) {
	if file.fourcc(8) != "WAVE" {
		return
	}
	n := file.le(4, 4)
	file = file.after(12)
	file = file.take(int64(n) - 4)
	var size, byteRate uint64
	var codec string
	for file.more() {
		name, b := file.riffChunk()
		switch name {
		case "fmt ":
			kind, rate := b.le(0, 2), b.le(4, 4)
			byteRate = b.le(8, 4)
			if kind == 0xfffe {
				kind = b.le(24, 2)
			}
			codec = pcmCodec(kind, b.le(14, 2))
			if rate == 0 || rate*b.le(12, 2) != byteRate {
				file.failed = true
				return
			}
		case "data":
			size += uint64(b.left())
		case "LIST":
			if b.fourcc(0) != "INFO" {
				continue
			}
			b = b.after(4)
			for b.more() {
				key, v := b.riffChunk()
				if tag := waveTags[key]; tag != "" {
					m.tag(tag, v.text())
				}
			}
		case "id3 ", "ID3 ":
			file.failed = true // nested ID3 may also include cover art
		}
	}
	if byteRate != 0 {
		m.audio(file, "wav", codec, float64(size)/float64(byteRate))
	}
}

var waveTags = map[string]string{"INAM": "title", "IART": "artist", "IPRD": "album", "ICMT": "comment", "ICRD": "date", "IGNR": "genre"}

// Read only the first two packets. Ogg lacing can split a large comment
// across many pages, or put several complete packets in a single page.
func (m *nativeMedia) ogg(file mediaSpan) {
	src := file
	var serial, rate uint64
	var codec string
	var partial []byte
	packets := 0
	for page := uint64(0); packets < 2 && src.more(); page++ {
		h := src.take(27)
		flags := h.be(5, 1)
		if h.fourcc(0) != "OggS" || h.be(4, 1) != 0 || h.le(18, 4) != page {
			return
		}
		if page == 0 {
			if flags&2 == 0 {
				return
			}
			serial = h.le(14, 4)
		}
		if h.le(14, 4) != serial || (flags&1 != 0) != (len(partial) > 0) {
			return
		}
		n := int64(h.be(26, 1))
		var laces [255]byte
		copy(laces[:], src.take(n).view(0, n))
		var length int64
		for i, l := range laces[:n] {
			length += int64(l)
			if l == 255 && i+1 < int(n) {
				continue
			}
			packet := src.take(length)
			length = 0
			if len(partial) > 0 || l == 255 {
				if int64(len(partial))+packet.left() > 24<<20 || packet.failed {
					file.failed = true
					return
				}
				partial = append(partial, packet.view(0, packet.left())...)
				if l == 255 {
					continue
				}
				packet = headers(file.ctx, bytes.NewReader(partial), int64(len(partial)))
				partial = nil
			}
			if packets == 0 {
				switch packet.fourcc(0) {
				case "Opus":
					if packet.fourcc(4) != "Head" || packet.left() < 19 {
						return
					}
					codec, rate = "opus", 48000
				case "\x01vor":
					if string(packet.view(1, 6)) != "vorbis" {
						return
					}
					codec, rate = "vorbis", packet.le(12, 4)
				case "\x7fFLA":
					if packet.be(4, 1) != 'C' || packet.fourcc(9) != "fLaC" {
						return
					}
					codec = "flac"
					rate, _ = flacClock(packet.after(17))
				default:
					return
				}
			} else {
				switch codec {
				case "opus":
					if string(packet.view(0, 8)) != "OpusTags" {
						return
					}
					m.comments(packet.after(8))
				case "vorbis":
					if string(packet.view(0, 7)) != "\x03vorbis" {
						return
					}
					m.comments(packet.after(7))
				case "flac":
					if packet.be(0, 1)&127 != 4 {
						return
					}
					m.comments(packet.after(4))
				}
			}
			if packet.failed {
				file.failed = true
				return
			}
			packets++
			if packets == 2 {
				break
			}
		}
	}
	if packets != 2 || rate == 0 {
		return
	}
	// The final page is at most 27 + 255 + 255*255 bytes long.
	n := min(file.left(), int64(65307))
	tail := file.view(file.left()-n, n)
	for i := len(tail) - 27; i >= 0; i-- {
		if tail[i] != 'O' || string(tail[i:i+5]) != "OggS\x00" {
			continue
		}
		h := tail[i:]
		if h[5]&4 == 0 || binary.LittleEndian.Uint32(h[14:]) != uint32(serial) {
			continue
		}
		end := 27 + int(h[26])
		if end > len(h) {
			continue
		}
		for _, l := range h[27:end] {
			end += int(l)
		}
		if end != len(h) {
			continue
		}
		granule := binary.LittleEndian.Uint64(h[6:])
		if granule > math.MaxInt64 {
			return
		}
		// As in ffprobe, container duration includes Opus pre-skip.
		m.audio(file, "ogg", codec, float64(granule)/float64(rate))
		return
	}
}

// ID3v1 numeric genres are also used by ID3v2 TCON and iTunes gnre.
var genres = strings.Split("Blues|Classic Rock|Country|Dance|Disco|Funk|Grunge|Hip-Hop|Jazz|Metal|New Age|Oldies|Other|Pop|R&B|Rap|Reggae|Rock|Techno|Industrial|Alternative|Ska|Death Metal|Pranks|Soundtrack|Euro-Techno|Ambient|Trip-Hop|Vocal|Jazz+Funk|Fusion|Trance|Classical|Instrumental|Acid|House|Game|Sound Clip|Gospel|Noise|AlternRock|Bass|Soul|Punk|Space|Meditative|Instrumental Pop|Instrumental Rock|Ethnic|Gothic|Darkwave|Techno-Industrial|Electronic|Pop-Folk|Eurodance|Dream|Southern Rock|Comedy|Cult|Gangsta|Top 40|Christian Rap|Pop/Funk|Jungle|Native American|Cabaret|New Wave|Psychadelic|Rave|Showtunes|Trailer|Lo-Fi|Tribal|Acid Punk|Acid Jazz|Polka|Retro|Musical|Rock & Roll|Hard Rock|Folk|Folk-Rock|National Folk|Swing|Fast Fusion|Bebob|Latin|Revival|Celtic|Bluegrass|Avantgarde|Gothic Rock|Progressive Rock|Psychedelic Rock|Symphonic Rock|Slow Rock|Big Band|Chorus|Easy Listening|Acoustic|Humour|Speech|Chanson|Opera|Chamber Music|Sonata|Symphony|Booty Bass|Primus|Porn Groove|Satire|Slow Jam|Club|Tango|Samba|Folklore|Ballad|Power Ballad|Rhythmic Soul|Freestyle|Duet|Punk Rock|Drum Solo|A capella|Euro-House|Dance Hall", "|")

func id3Genre(i int) string {
	if i < 0 || i >= len(genres) {
		return ""
	}
	return genres[i]
}

func syncSafe(s mediaSpan) (v int64) {
	for _, b := range s.view(0, 4) {
		if b >= 128 {
			s.failed = true
			return 0
		}
		v = v<<7 | int64(b)
	}
	return
}

func decodeTag(s mediaSpan, enc uint64) string {
	if s.left() > maxText {
		s.failed = true
		return ""
	}
	b := s.view(0, s.left())
	switch enc {
	case 0, 3:
		if i := bytes.IndexByte(b, 0); i >= 0 {
			b = b[:i]
		}
		if enc == 3 || utf8.Valid(b) {
			return string(b)
		}
		var txt strings.Builder
		for _, c := range b {
			txt.WriteRune(rune(c))
		}
		return txt.String()
	case 1, 2:
		var order binary.ByteOrder = binary.BigEndian
		if bytes.HasPrefix(b, []byte{0xff, 0xfe}) {
			order = binary.LittleEndian
			b = b[2:]
		} else if bytes.HasPrefix(b, []byte{0xfe, 0xff}) {
			b = b[2:]
		}
		chars := make([]uint16, 0, len(b)/2)
		for len(b) >= 2 {
			c := order.Uint16(b)
			if c == 0 {
				break
			}
			chars = append(chars, c)
			b = b[2:]
		}
		return string(utf16.Decode(chars))
	}
	s.failed = true
	return ""
}

func skipTerminated(s mediaSpan, enc uint64) mediaSpan {
	step := 1
	if enc == 1 || enc == 2 {
		step = 2
	}
	// Only the description precedes an APIC payload. Do not load the
	// whole picture while looking for a short terminator.
	limit := min(s.left(), maxText)
	for off := int64(0); off < limit && !s.failed; off += 1024 {
		b := s.view(off, min(1024, limit-off))
		for i := 0; i+step <= len(b); i += step {
			if b[i] == 0 && (step == 1 || b[i+1] == 0) {
				return s.after(off + int64(i+step))
			}
		}
	}
	s.failed = true
	return s
}

var id3Names = map[string]string{"TIT2": "title", "TPE1": "artist", "TPE2": "album_artist", "TALB": "album", "TCON": "genre", "TDRC": "date", "TYER": "date", "COMM": "comment"}

func (m *nativeMedia) id3(src *mediaSpan) {
	h := src.take(10)
	version, flags := h.be(3, 1), h.be(5, 1)
	if version != 3 && version != 4 || flags&0x80 != 0 {
		src.failed = true
		return
	}
	tag := src.take(syncSafe(h.after(6)))
	if flags&0x40 != 0 {
		if version == 4 {
			size := syncSafe(tag)
			if size < 4 {
				tag.failed = true
				return
			}
			tag = tag.after(size)
		} else {
			tag = tag.after(4 + int64(tag.be(0, 4)))
		}
	}
	if version == 4 && flags&0x10 != 0 {
		src.take(10)
	}
	for tag.more() && tag.be(0, 1) != 0 {
		frame := tag.take(10)
		name := frame.fourcc(0)
		n := int64(frame.be(4, 4))
		if version == 4 {
			n = syncSafe(frame.after(4))
		}
		b := tag.take(n)
		if n == 0 || frame.be(9, 1) != 0 {
			tag.failed = true
			return
		}
		enc := b.be(0, 1)
		b = b.after(1)
		switch name {
		case "APIC":
			b = skipTerminated(b, 0).after(1) // MIME and picture type
			m.picture(skipTerminated(b, enc))
		case "TXXX":
			key := skipTerminated(b, enc)
			label := b.take(key.pos - b.pos)
			m.tag(decodeTag(label, enc), decodeTag(key, enc))
		case "COMM":
			m.tag("comment", decodeTag(skipTerminated(b.after(3), enc), enc))
		default:
			if key := id3Names[name]; key != "" {
				text := decodeTag(b, enc)
				if key == "genre" {
					if index, err := strconv.Atoi(strings.Trim(text, "()")); err == nil && id3Genre(index) != "" {
						text = id3Genre(index)
					}
				}
				m.tag(key, text)
			}
		}
	}
}

func (m *nativeMedia) mp3(file mediaSpan) {
	if string(file.view(0, 3)) == "ID3" {
		m.id3(&file)
	}
	if file.left() >= 128 && string(file.view(file.left()-128, 3)) == "TAG" {
		tag := file.after(file.left() - 125)
		file.end -= 128
		for _, key := range []string{"title", "artist", "album"} {
			m.tag(key, strings.TrimSpace(decodeTag(tag.take(30), 0)))
		}
		m.tag("date", tag.take(4).text())
		m.tag("comment", strings.TrimSpace(decodeTag(tag.take(30), 0)))
		m.tag("genre", id3Genre(int(tag.be(0, 1))))
	}
	h := file.be(0, 4)
	version, br, sr := h>>19&3, h>>12&15, h>>10&3
	if h>>21 != 0x7ff || version == 1 || h>>17&3 != 1 || br == 0 || br == 15 || sr == 3 {
		return
	}
	rate := [3]int64{44100, 48000, 32000}[sr]
	bitrate := [15]int64{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}[br]
	samples, side := int64(1152), int64(32)
	mono := h>>6&3 == 3
	if mono {
		side = 17
	}
	if version != 3 {
		rate >>= 1
		if version == 0 {
			rate >>= 1
		}
		bitrate = [15]int64{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}[br]
		samples, side = 576, 17
		if mono {
			side = 9
		}
	}
	bitrate *= 1000
	frameSize := samples*bitrate/(8*rate) + int64(h>>9&1)
	if frameSize+4 > file.left() || file.be(frameSize, 4)&0xfffe0c00 != h&0xfffe0c00 {
		return
	}
	frame := file.take(frameSize)
	var frames, padding uint64
	xing := frame.after(4 + side)
	if name := xing.fourcc(0); name == "Xing" || name == "Info" {
		flags := xing.be(4, 4)
		if flags&1 != 0 {
			frames = xing.be(8, 4)
		}
		// LAME-compatible delay and trailing padding are packed as two
		// 12-bit sample counts following the optional Xing fields.
		off := int64(8)
		for i, size := range []int64{4, 4, 100, 4} {
			if flags&(1<<i) != 0 {
				off += size
			}
		}
		if xing.left() >= off+24 {
			switch xing.fourcc(off) {
			case "LAME", "Lavc", "Lavf":
				v := xing.be(off+21, 3)
				padding = (v >> 12) + (v & 0xfff)
			}
		}
	} else if frame.left() >= 54 && frame.fourcc(36) == "VBRI" {
		frames = frame.be(50, 4)
	}
	duration := float64(file.left()+frameSize) * 8 / float64(bitrate)
	if frames != 0 {
		duration = (float64(frames)*float64(samples) - float64(padding)) / float64(rate)
	}
	m.audio(file, "mp3", "mp3", duration)
}
