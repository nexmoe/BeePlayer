package subtitle

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Generate a 100-minute track outside the timed loop. Include single-line cues,
// formatting, dialogue across lines, and non-ASCII text in each format.
func benchmarkParseMovie(b *testing.B, format string, parse func(string) []Cue) {
	var doc strings.Builder
	switch format {
	case "vtt":
		doc.WriteString("WEBVTT\r\n\r\n")
	case "ass":
		doc.WriteString("[Script Info]\r\nTitle: Movie\r\n[Events]\r\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\r\n")
	}
	clock := func(sec int, fraction string) string {
		return fmt.Sprintf("%02d:%02d:%02d%s", sec/3600, sec/60%60, sec%60, fraction)
	}
	lines := [...]string{"The train leaves in ten minutes.", "Wait, where are you going?", "下一站是北京。", "Meet me at the station."}
	for i := range 2000 {
		start := i * 3
		body := lines[i%len(lines)]
		switch format {
		case "srt":
			if i%2 == 0 {
				body = "<i>" + body + "</i>\r\nWe have to go."
			}
			fmt.Fprintf(&doc, "%d\r\n%s --> %s\r\n%s\r\n\r\n", i+1, clock(start, ",120"), clock(start+2, ",840"), body)
		case "vtt":
			if i%2 == 0 {
				body = "<v Maya Chen><i>" + body + "</i>\r\nWe have to go.</v>"
			} else {
				body = "<v.radio Alex>" + body + "</v>"
			}
			fmt.Fprintf(&doc, "%s --> %s align:start\r\n%s\r\n\r\n", clock(start, ".120"), clock(start+2, ".840"), body)
		case "ass":
			if i%2 == 0 {
				body = `{\an8\i1}` + body + `{\i0}\NWe have to go.`
			}
			fmt.Fprintf(&doc, "Dialogue: 0,%s,%s,Default,Maya,0,0,0,,%s\r\n", clock(start, ".12"), clock(start+2, ".84"), body)
		}
	}
	input := doc.String()
	wantFirst := lines[0] + "\nWe have to go."
	b.ReportAllocs()
	for b.Loop() {
		if got := parse(input); len(got) != 2000 || got[1999].EndMs != 5999840 || got[0].Text != wantFirst {
			b.Fatalf("incorrect %s transcript (%d cues)", format, len(got))
		}
	}
}

func BenchmarkParseSRT2000(b *testing.B) { benchmarkParseMovie(b, "srt", ParseSRT) }
func BenchmarkParseVTT2000(b *testing.B) { benchmarkParseMovie(b, "vtt", ParseVTT) }
func BenchmarkParseASS2000(b *testing.B) { benchmarkParseMovie(b, "ass", ParseASS) }

func benchmarkText(b *testing.B, code string) []byte {
	b.Helper()
	line := "1\n00:00:01,000 --> 00:00:03,000\n今天我们一起去看电影。欢迎来到北京！\n\n"
	if code == "SHIFT-JIS" {
		line = "1\n00:00:01,000 --> 00:00:03,000\nこんにちは、きょうもいいおてんきですね。\n\n"
	}
	data := bytes.Repeat([]byte(line), 512)
	if code == "UTF-8" {
		return data
	}
	encoded, err := legacyEncodings[code].NewEncoder().Bytes(data)
	if err != nil {
		b.Fatal(err)
	}
	return encoded
}

func benchmarkDetect(b *testing.B, code, hint string) {
	data := benchmarkText(b, code)
	b.ReportAllocs()
	for b.Loop() {
		if got := DetectEncoding(data, hint); got != code {
			b.Fatalf("got %s, want %s", got, code)
		}
	}
}
func BenchmarkDetectEncodingUTF8(b *testing.B)     { benchmarkDetect(b, "UTF-8", "zh") }
func BenchmarkDetectEncodingGB18030(b *testing.B)  { benchmarkDetect(b, "GB18030", "zh") }
func BenchmarkDetectEncodingShiftJIS(b *testing.B) { benchmarkDetect(b, "SHIFT-JIS", "ja") }
func BenchmarkDecodeGB18030(b *testing.B) {
	data := benchmarkText(b, "GB18030")
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Decode(data, "GB18030"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAutoFileMatcher(b *testing.B) {
	dir := b.TempDir()
	for i := 1; i <= 100; i++ {
		for _, suffix := range []string{".mkv", ".en.srt", ".ja.ass", ".jpg"} {
			name := fmt.Sprintf("Series.S01E%03d%s", i, suffix)
			if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
				b.Fatal(err)
			}
		}
	}
	current := filepath.Join(dir, "Series.S01E001.mkv")
	m := AutoFileMatcher{PreferredLanguages: []string{"ja", "en"}}
	b.ReportAllocs()
	for b.Loop() {
		res, err := m.Match(current)
		if err != nil || len(res.Queue) != 100 || len(res.Subtitles[current]) != 2 {
			b.Fatalf("queue=%d subtitles=%v err=%v", len(res.Queue), res.Subtitles[current], err)
		}
	}
}

func TestSubtitleEncodingBoundaries(t *testing.T) {
	t.Run("user opens Unicode and legacy files with long ASCII introductions", func(t *testing.T) {
		// Given a header longer than a statistical sample and an ISO escape late in the file.
		prefix := bytes.Repeat([]byte("1\r\n00:00:00,000 --> 00:00:01,000\r\n"), 150)
		jp, err := legacyEncodings["SHIFT-JIS"].NewEncoder().String("こんにちはこんにちは")
		if err != nil {
			t.Fatal(err)
		}
		// When auto-detecting the text after the header.
		for code, tail := range map[string]string{"UTF-8": "字幕", "ISO-2022-JP": "\x1b$B", "SHIFT-JIS": jp} {
			data := append(bytes.Clone(prefix), tail...)
			if got := DetectEncoding(data, "ja"); got != code {
				t.Errorf("got %s, want %s", got, code)
			}
		}
		// Then invalid UTF-8 after a BOM is still rejected, and output edits leave input intact.
		if _, err := Decode([]byte{0xef, 0xbb, 0xbf, 0xff}, "auto"); err == nil {
			t.Error("accepted malformed UTF-8")
		}
		out, err := Decode(prefix, "auto")
		if err != nil {
			t.Fatal(err)
		}
		out[0] = '2'
		if prefix[0] != '1' {
			t.Fatal("editing output changed input")
		}
	})
}

func TestTranscriptScannerBoundaries(t *testing.T) {
	for _, tc := range []struct {
		input string
		ms    int64
	}{
		{"1:05.1", 65100}, {"00:01:05,12", 65120}, {"100:0:09.001", 360009001},
		{"00:60:00.000", -1}, {"1:01:2.0", -1}, {"01:01.1234", -1}, {"9223372036854775808:01:02,0", -1},
	} {
		if ms, ok := parseClockMs(tc.input); ok != (tc.ms >= 0) || ok && ms != tc.ms {
			t.Errorf("parseClockMs(%q) = %d,%v", tc.input, ms, ok)
		}
	}
	vtt := "WEBVTT\r\rNOTE\r0:00.1 --> 0:01.2\rignored\r\rID\r0:01.0\t-->\t0:02.0 align:start\r\n<V.a.b A &amp; B>  Hi <i>there</i>\r\n<i></i>\rsecond line</v>\r\r0:02.0-->0:03.0\rignored"
	if got := ParseVTT(vtt); len(got) != 1 || got[0].Speaker != "A & B" || got[0].Text != "Hi there\nsecond line" {
		t.Fatalf("VTT: %+v", got)
	}
	ass := "[Events]\rFormat: Start, End, Actor, Text\rDialogue: 0:00:00.10,0:00:03.15, Maya ,{\\p0}Wait,\\hplease!\\N<i>Thanks.</i>\rDialogue: 0:00:05.00,0:00:07.00,,{\\i1\\p2}m 0 0\r"
	if got := ParseASS(ass); len(got) != 1 || got[0].Speaker != "Maya" || got[0].Text != "Wait, please!\nThanks." {
		t.Fatalf("ASS: %+v", got)
	}
	data := []byte("00:00:02,000 --> 00:00:03,000\r\nHi\r\n\r\n00:00:01,000 --> 00:00:02,000\r\nHi")
	cues, err := ParseTranscript(data, "movie.srt", "utf-8")
	clear(data)
	if err != nil || len(cues) != 1 || cues[0] != (Cue{ID: "cue-0", StartMs: 1000, EndMs: 3000, Text: "Hi"}) {
		t.Fatalf("normalized cues: %+v %v", cues, err)
	}
	parts := SplitHighlightedParts("İKnow KNOW", "know")
	if len(parts) != 4 || parts[0].Text != "İ" || !parts[1].Match || parts[1].Text != "Know" || !parts[3].Match || parts[3].Text != "KNOW" {
		t.Fatalf("Unicode matches: %+v", parts)
	}
}
