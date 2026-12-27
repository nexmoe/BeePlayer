package subtitle

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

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
