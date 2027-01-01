package ffmpeg

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Check the header reader separately too. A successful CLI retry would otherwise
// hide a regression on machines with FFmpeg installed.
func TestNativeMedia(t *testing.T) {
	for _, tc := range []struct {
		name, video, audio string
		cover              bool
	}{
		{"front.mp4", "libx264", "aac", true},
		{"tail.mp4", "mpeg4", "aac", false},
		{"track.m4a", "", "aac", true},
		{"movie.mov", "libx264", "pcm_s16le", false},
		{"movie.mkv", "libx264", "flac", true},
		{"track.mka", "", "flac", true},
		{"movie.webm", "libvpx-vp9", "libopus", false},
		{"song.flac", "", "flac", true},
		{"old.mp3", "", "libmp3lame", true},
		{"utf8.mp3", "", "libmp3lame", true},
		{"no-xing.mp3", "", "libmp3lame", false},
		{"pcm.wav", "", "pcm_s16le", false},
		{"opus.ogg", "", "libopus", false},
		{"vorbis.ogg", "", "vorbis", false},
		{"flac.oga", "", "flac", false},
	} {
		t.Run("user imports "+tc.name, func(t *testing.T) {
			// Given a locally encoded clip with non-ASCII metadata and optional original art.
			dir, ctx := t.TempDir(), t.Context()
			path := filepath.Join(dir, tc.name)
			args := []string{"-f", "lavfi", "-i", compatTone}
			if tc.video != "" {
				args = append(args, "-f", "lavfi", "-i", "testsrc2=s=128x72:r=25:d=1")
			}
			var cover []byte
			mkv := filepath.Ext(path) == ".mkv" || filepath.Ext(path) == ".mka"
			if tc.cover {
				var jpg string
				jpg, cover = compatCover(t, dir)
				if mkv {
					args = append(args, "-attach", jpg, "-metadata:s:t", "mimetype=image/jpeg")
				} else {
					args = append(args, "-i", jpg)
				}
			}
			args = append(args, "-map", "0:a", "-c:a", tc.audio)
			if tc.video != "" {
				args = append(args, "-map", "1:v", "-c:v:0", tc.video, "-threads:v:0", "1")
			}
			if tc.cover && !mkv {
				if tc.video != "" {
					args = append(args, "-map", "2:v", "-c:v:1", "copy", "-disposition:v:1", "attached_pic")
				} else {
					args = append(args, "-map", "1:v", "-c:v", "copy", "-disposition:v", "attached_pic")
				}
			}
			switch tc.name {
			case "front.mp4":
				args = append(args, "-movflags", "+faststart")
			case "old.mp3":
				args = append(args, "-id3v2_version", "3")
			case "no-xing.mp3":
				args = append(args, "-write_xing", "0", "-b:a", "128k")
			case "vorbis.ogg":
				args = append(args, "-ac", "2", "-strict", "experimental")
			}
			makeMedia(t, ctx, append(args, "-metadata", "title=Bee 蜂", "-metadata", "artist=Sample", "-metadata", "album=Collection", "-metadata", "genre=Rock", "-metadata", "date=2020", "-metadata", "comment=Test note", path)...)
			bin, _ := findExecutable("ffprobe")
			cli := &Controller{FFprobe: bin}
			want, err := cli.ProbeVideoInfo(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			// When the library reads headers, opens the item and retrieves the original picture.
			p, art, err := probeNative(ctx, path, true)
			if err != nil {
				t.Fatalf("in-process probe: %v", err)
			}
			c := NewController()
			got, err := c.ProbeVideoInfo(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			// Then stream selection, timing and tags agree with the installed demuxer.
			if got.Format != want.Format || got.FileSize != want.FileSize || got.Width != want.Width || got.Height != want.Height || got.VideoCodec != want.VideoCodec || got.AudioCodec != want.AudioCodec || got.HasArtwork != tc.cover || got.Title != want.Title || got.Artist != want.Artist || got.Album != want.Album || math.Abs(got.FPS-want.FPS) > 0.001 || math.Abs(got.Duration.Seconds()-want.Duration.Seconds()) > .03 || got.Bitrate <= 0 {
				t.Fatalf("got %+v, ffprobe %+v", got, want)
			}
			m, err := c.ProbeMediaMetadata(ctx, path)
			if err != nil || m.Title != "Bee 蜂" || m.Artist != "Sample" || m.HasArtwork != tc.cover || m.DurationSec != p.duration() {
				t.Fatalf("library %+v, %v", m, err)
			}
			if !bytes.Equal(art, cover) {
				t.Fatalf("cover %d bytes, want %d", len(art), len(cover))
			}
			compatCheckCover(t, ctx, c, path, cover)
			if tc.cover {
				compatCheckCover(t, ctx, cli, path, cover)
			}
		})
	}
}

func TestNativeFallback(t *testing.T) {
	t.Run("user opens a transport stream and cancels another scan", func(t *testing.T) {
		// Given a format requiring the demuxer.
		path := filepath.Join(t.TempDir(), "broadcast.ts")
		makeMedia(t, t.Context(), "-f", "lavfi", "-i", "testsrc2=s=80x48:r=25:d=1", "-c:v", "mpeg2video", path)
		// When the library probes it and a cancelled request follows.
		_, _, err := probeNative(t.Context(), path, false)
		info, probeErr := NewController().ProbeVideoInfo(t.Context(), path)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, cancelErr := NewController().ProbeMediaMetadata(ctx, path)
		// Then FFmpeg reports the real stream, and cancellation still wins.
		if !errors.Is(err, errNativeFallback) || probeErr != nil || info.VideoCodec != "mpeg2video" || !errors.Is(cancelErr, context.Canceled) {
			t.Fatalf("info=%+v, errors %v %v %v", info, err, probeErr, cancelErr)
		}
	})
}

func TestNativeLargeMovie(t *testing.T) {
	t.Run("user scans a movie with an extended media box before its index", func(t *testing.T) {
		// Given a real trailer with the same media offsets and an enlarged
		// 64-bit mdat, including a sparse gap bigger than the entire read budget.
		data := offlineMovie(t, "mp4")
		start := bytes.Index(data, []byte("free")) - 4
		moov := bytes.Index(data, []byte("moov")) - 4
		if start < 0 || moov < start+16 || string(data[start+12:start+16]) != "mdat" {
			t.Fatal("unexpected source layout")
		}
		const gap = 48 << 20
		binary.BigEndian.PutUint32(data[start:], 1)
		copy(data[start+4:], "mdat")
		binary.BigEndian.PutUint64(data[start+8:], uint64(moov-start+gap))
		path := compatFile(t, t.TempDir(), "large.m4v", data[:moov])
		f, err := os.OpenFile(path, os.O_RDWR, 0600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err = f.WriteAt(data[moov:], int64(moov+gap)); err != nil {
			t.Fatal(err)
		}
		// When the library scans the extended file without requesting picture data.
		src := headers(t.Context(), f, int64(len(data)+gap))
		budget := src.budget
		p, pic, err := parseNative(src, false)
		v, _, art := p.tracks()
		// Then it finds both tracks and reads only a few kilobytes.
		if err != nil || v == nil || v.Width != 320 || v.Height != 180 || v.Codec != "h264" || p.duration() != 1 || art == nil || pic != nil || budget-src.budget > 16<<10 {
			t.Fatalf("video %+v, cover %+v, bytes %d: %v", v, art, budget-src.budget, err)
		}
	})
}

func TestNativeCorrupt(t *testing.T) {
	t.Run("user scans incomplete headers and containers with impossible lengths", func(t *testing.T) {
		// Given two playable offline samples, and truncated or oversized declarations.
		for _, ext := range []string{"mp4", "mkv"} {
			data := offlineMovie(t, ext)
			if p, _, err := parseNative(headers(t.Context(), bytes.NewReader(data), int64(len(data))), true); err != nil || p.duration() != 1 {
				t.Fatalf("offline %s: %v", ext, err)
			}
			for i := 0; i < min(len(data), 512); i++ {
				if _, _, err := parseNative(headers(t.Context(), bytes.NewReader(data[:i]), int64(i)), true); !errors.Is(err, errNativeFallback) {
					t.Fatalf("accepted %d-byte %s prefix", i, ext)
				}
			}
		}
		for _, data := range [][]byte{
			[]byte("\x00\x00\x00\x01moov\xff\xff\xff\xff\xff\xff\xff\xff"),
			[]byte("\x00\x00\x00\x04ftyp"),
			[]byte("\x1a\x45\xdf\xa3\xff"),
			[]byte("ID3\x04\x00\x00\x7f\x7f\x7f\x7fTIT2"),
			[]byte("fLaC\x84\xff\xff\xff\xff\xff\xff\xff"),
			[]byte("RIFF\xff\xff\xff\xffWAVE"),
			append([]byte("OggS"), make([]byte, 31)...),
		} {
			// When the file is probed, no partial track or image can escape.
			p, pic, err := parseNative(headers(t.Context(), bytes.NewReader(data), int64(len(data))), true)
			// Then the native reader explicitly delegates to the full demuxer.
			if !errors.Is(err, errNativeFallback) || len(p.Streams) != 0 || pic != nil {
				t.Fatalf("invalid %x: %v", data, err)
			}
		}
	})
}

func FuzzNativeHeaders(f *testing.F) {
	for _, ext := range []string{"mp4", "mkv"} {
		f.Add(offlineMovie(f, ext))
	}
	for _, s := range []string{"ID3\x04\x00\x00\x00\x00\x00\x00", "OggS", "fLaC", "RIFF\x04\x00\x00\x00WAVE", "\xff\xfb\x90\x00"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		// Given arbitrary local bytes, when a scan asks for cover art, then
		// the result must be a bounded playable entry or a clean retry.
		p, pic, err := parseNative(headers(t.Context(), bytes.NewReader(data), int64(len(data))), true)
		if err != nil {
			if len(p.Streams) != 0 || pic != nil {
				t.Fatal("partial result")
			}
			return
		}
		v, a, cover := p.tracks()
		if v == nil && a == nil || p.duration() <= 0 || len(pic) > maxCover || (cover != nil) != (pic != nil) {
			t.Fatal("incomplete native probe")
		}
	})
}

func TestNativeOggPicture(t *testing.T) {
	t.Run("user reads a cover from comments spanning multiple Ogg pages", func(t *testing.T) {
		// Given an Opus stream whose second packet crosses a 65,025-byte page.
		dir := t.TempDir()
		_, jpg := compatCover(t, dir)
		picture := binary.BigEndian.AppendUint32(nil, 3)
		picture = binary.BigEndian.AppendUint32(picture, 10)
		picture = append(picture, "image/jpeg"...)
		for _, n := range []int{0, 24, 24, 24, 0, len(jpg)} {
			picture = binary.BigEndian.AppendUint32(picture, uint32(n))
		}
		picture = append(picture, jpg...)
		path := filepath.Join(dir, "cover.opus")
		tags := compatFile(t, dir, "metadata.txt", []byte(";FFMETADATA1\ncomment="+strings.Repeat("a", 67000)+"\nMETADATA_BLOCK_PICTURE="+base64.StdEncoding.EncodeToString(picture)+"\n"))
		makeMedia(t, t.Context(), "-f", "lavfi", "-i", compatTone, "-f", "ffmetadata", "-i", tags, "-map_metadata", "1", "-c:a", "libopus", path)
		// When the library reads the title block and cover independently.
		p, art, err := probeNative(t.Context(), path, true)
		v, a, cover := p.tracks()
		// Then the cover has its exact original bytes and is never playable video.
		if err != nil || v != nil || a == nil || a.Codec != "opus" || cover == nil || !bytes.Equal(art, jpg) {
			t.Fatalf("Opus audio %+v, artwork size %d: %v", a, len(art), err)
		}
		compatCheckCover(t, t.Context(), NewController(), path, jpg)
		bin, _ := findExecutable("ffprobe")
		compatCheckCover(t, t.Context(), &Controller{FFprobe: bin}, path, jpg)
	})
}

func TestNativeMovieTags(t *testing.T) {
	for _, ext := range []string{".mp4", ".mkv", ".flac", ".mp3"} {
		t.Run("user inspects embedded library links in "+ext, func(t *testing.T) {
			// Given an album with metadata used in the library detail view.
			path := filepath.Join(t.TempDir(), "tagged"+ext)
			args := []string{"-f", "lavfi", "-i", compatTone}
			if ext == ".mp4" {
				args = append(args, "-movflags", "use_metadata_tags")
			}
			makeMedia(t, t.Context(), append(args, "-metadata", "title=Test title", "-metadata", "genre=Rock", "-metadata", "date=2021", "-metadata", "description=Long note", "-metadata", "comment=Other note", "-metadata", "purl=https://example.com/track", path)...)
			// When the item is probed with and without a tool override.
			_, _, err := probeNative(t.Context(), path, false)
			if err != nil {
				t.Fatal(err)
			}
			bin, _ := findExecutable("ffprobe")
			cli := &Controller{FFprobe: bin}
			want, err := cli.ProbeMediaMetadata(t.Context(), path)
			if err != nil {
				t.Fatal(err)
			}
			got, err := NewController().ProbeMediaMetadata(t.Context(), path)
			// Then descriptive metadata and links match independent ffprobe output.
			if err != nil || got.SourceURL != "https://example.com/track" || got.Title != want.Title || got.Genre != want.Genre || got.Date != want.Date || got.Description != want.Description || got.SourceURL != want.SourceURL {
				t.Fatalf("native %+v, cli %+v, %v", got, want, err)
			}
		})
	}
}

// The FFmpeg muxer normally writes all of its tags before the first cluster.
// This small EBML fixture checks the less common, indexed tail layout.
func TestNativeMatroskaIndex(t *testing.T) {
	t.Run("user opens a movie with indexed metadata after the first cluster", func(t *testing.T) {
		// Given an index pointing across media data at a title and a cover.
		el := func(id string, body ...string) string {
			content := strings.Join(body, "")
			if len(content) > 16382 {
				t.Fatal("fixture element too large")
			}
			return id + string(binary.BigEndian.AppendUint16(nil, 0x4000|uint16(len(content)))) + content
		}
		seek := func(id string, off int) string {
			return el("\x4d\xbb", el("\x53\xab", id), el("\x53\xac", string(binary.BigEndian.AppendUint32(nil, uint32(off)))))
		}
		const tagsID = "\x12\x54\xc3\x67"
		const artID = "\x19\x41\xa4\x69"
		index := func(title, picture int) string {
			return el("\x11\x4d\x9b\x74", seek(tagsID, title), seek(artID, picture), seek("\x11\x4d\x9b\x74", 0))
		}
		header := el("\x1a\x45\xdf\xa3", el("\x42\x82", "matroska"))
		info := el("\x15\x49\xa9\x66", el("\x44\x89", string(binary.BigEndian.AppendUint64(nil, math.Float64bits(1000)))))
		track := el("\xae", el("\x83", "\x01"), el("\x86", "V_MPEGH/ISO/HEVC"), el("\x23\xe3\x83", "\x02\x62\x5a\x00"),
			el("\xe0", el("\xb0", "\x01\x40"), el("\xba", "\xb4"), el("\x55\xb0", el("\x55\xba", "\x10"))),
			el("\x41\xe4", el("\x41\xe7", "dvvC"), el("\x41\xed", "\x01\x00\x10\x05")))
		body := info + el("\x16\x54\xae\x6b", track) + el("\x1f\x43\xb6\x75", strings.Repeat("\x00", 8192))
		tags := el(tagsID, el("\x73\x73", el("\x67\xc8", el("\x45\xa3", "TITLE"), el("\x44\x87", "Indexed"))))
		_, jpg := compatCover(t, t.TempDir())
		art := el(artID, el("\x61\xa7", el("\x46\x6e", "cover.jpg"), el("\x46\x60", "image/jpeg"), el("\x46\x5c", string(jpg))))
		off := len(index(0, 0)) + len(body)
		file := header + el("\x18\x53\x80\x67", index(off, off+len(tags)), body, tags, art)
		// When a user scans the movie with a self-referencing seek entry.
		p, cover, err := parseNative(headers(t.Context(), strings.NewReader(file), int64(len(file))), true)
		v, _, _ := p.tracks()
		if err != nil || v == nil {
			t.Fatal(err)
		}
		hdr, profile := v.hdr()
		// Then the reader resolves the index once and reports Dolby Vision over PQ.
		if p.Format.Tags["title"] != "Indexed" || p.duration() != 1 || !bytes.Equal(jpg, cover) || v.Codec != "hevc" || v.ColorTransfer != "smpte2084" || hdr != "Dolby Vision" || profile != 8 || rate(v.AverageFPS) != 25 {
			t.Fatalf("video %+v, tags %+v, cover %d", v, p.Format.Tags, len(cover))
		}
	})
}

func TestNativeExplicitTools(t *testing.T) {
	t.Run("user selects a missing tool for a supported movie", func(t *testing.T) {
		// Given a real supported movie and explicit executable overrides.
		dir := t.TempDir()
		movie := compatFile(t, dir, "file.mp4", offlineMovie(t, "mp4"))
		probe := &Controller{FFprobe: filepath.Join(dir, "missing-ffprobe")}
		decoder := &Controller{FFmpeg: filepath.Join(dir, "missing-ffmpeg")}
		// When the file is opened, an explicit override must take precedence.
		_, a := probe.ProbeMediaMetadata(t.Context(), movie)
		_, b := probe.ProbeVideoInfo(t.Context(), movie)
		_, _, c := probe.ReadArtwork(t.Context(), movie)
		_, d := probe.ExtractPosterJPEG(t.Context(), movie, 64, 0)
		_, e := decoder.ExtractPosterJPEG(t.Context(), movie, 64, 0)
		// Then the OS reports the missing executable even for a native format.
		// Unix poster extraction may invoke nice, which reports the path on stderr.
		if e == nil || !strings.Contains(e.Error(), "missing-ffmpeg") {
			t.Errorf("missing decoder: %v", e)
		}
		for _, err := range []error{a, b, c, d} {
			if !errors.Is(err, os.ErrNotExist) {
				t.Errorf("expected missing tool, got %v", err)
			}
		}
	})
}

func TestNativeAudioClocks(t *testing.T) {
	for _, tc := range []struct{ name, encoder, rate, codec string }{
		{"low.mp3", "libmp3lame", "11025", "mp3"},
		{"voice.mp3", "libmp3lame", "22050", "mp3"},
		{"eight.wav", "pcm_u8", "22050", "pcm_u8"},
		{"float.wav", "pcm_f32le", "44100", "pcm_f32le"},
		{"studio.wav", "pcm_s24le", "96000", "pcm_s24le"},
	} {
		t.Run("user imports "+tc.name+" at its original sample rate", func(t *testing.T) {
			// Given a second of audio at a non-default sample rate.
			path := filepath.Join(t.TempDir(), tc.name)
			makeMedia(t, t.Context(), "-f", "lavfi", "-i", compatTone, "-ar", tc.rate, "-c:a", tc.encoder, path)
			// When timing is derived from the stream header.
			p, _, err := probeNative(t.Context(), path, false)
			_, a, _ := p.tracks()
			// Then byte depth, MPEG version and encoder padding do not alter the duration.
			if err != nil || a == nil || a.Codec != tc.codec || math.Abs(p.duration()-1) > .001 {
				t.Fatalf("audio %+v, duration %f: %v", a, p.duration(), err)
			}
		})
	}
	t.Run("user imports a legacy MP3 tagged only at EOF", func(t *testing.T) {
		// Given raw CBR frames followed by an ID3v1 tag.
		path := filepath.Join(t.TempDir(), "legacy.mp3")
		makeMedia(t, t.Context(), "-f", "lavfi", "-i", compatTone, "-c:a", "libmp3lame", "-write_xing", "0", "-id3v2_version", "0", path)
		tag := make([]byte, 128)
		copy(tag, "TAGFirst song")
		copy(tag[33:], "Caf\xe9")
		copy(tag[63:], "Record")
		copy(tag[93:], "1987")
		copy(tag[97:], "First edition")
		tag[127] = 17
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write(tag); err != nil {
			f.Close()
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		// When the item is indexed in the library.
		p, _, err := probeNative(t.Context(), path, false)
		tags := p.Format.Tags
		// Then the Latin-1 artist and numeric genre are preserved.
		if err != nil || tags["title"] != "First song" || tags["artist"] != "Café" || tags["album"] != "Record" || tags["date"] != "1987" || tags["genre"] != "Rock" || tags["comment"] != "First edition" {
			t.Fatalf("tags %+v: %v", tags, err)
		}
	})
}

func TestNativeMovieVariants(t *testing.T) {
	t.Run("user opens a movie with Dolby Vision configuration", func(t *testing.T) {
		// Given a sample entry with a profile-5 configuration record. The
		// packet data is irrelevant to this container-level contract.
		data := offlineMovie(t, "mp4")
		off := bytes.Index(data, []byte("avcC"))
		if off < 8 {
			t.Fatal("missing configuration box")
		}
		copy(data[off:], "dvcC\x01\x00\x0a")
		// When the movie metadata is inspected before tone mapping.
		p, _, err := parseNative(headers(t.Context(), bytes.NewReader(data), int64(len(data))), false)
		v, _, _ := p.tracks()
		if err != nil || v == nil {
			t.Fatal(err)
		}
		// Then the profile is reported separately from the transfer characteristics.
		if hdr, profile := v.hdr(); hdr != "Dolby Vision" || profile != 5 || !v.needsSDRConversion() {
			t.Fatalf("HDR %s profile %d", hdr, profile)
		}
	})
	t.Run("user opens a fragmented movie through the full demuxer", func(t *testing.T) {
		// Given a movie whose timing lives in fragments.
		path := filepath.Join(t.TempDir(), "fragments.mp4")
		makeMedia(t, t.Context(), "-f", "lavfi", "-i", "testsrc2=s=96x64:r=25:d=1", "-c:v", "libx264", "-movflags", "+frag_keyframe+empty_moov", path)
		// When headers alone cannot describe the timeline.
		_, _, probeErr := probeNative(t.Context(), path, false)
		info, err := NewController().ProbeVideoInfo(t.Context(), path)
		// Then ffprobe supplies the correct presentation duration.
		if !errors.Is(probeErr, errNativeFallback) || err != nil || info.VideoCodec != "h264" || math.Abs(info.Duration.Seconds()-1) > .1 {
			t.Fatalf("info %+v native %v CLI %v", info, probeErr, err)
		}
	})
}
