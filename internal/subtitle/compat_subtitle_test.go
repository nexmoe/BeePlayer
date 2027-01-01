package subtitle

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/unicode/norm"
)

func TestCompatSubtitleEncoding(t *testing.T) {
	for _, tc := range []struct {
		code, label, text string
		enc               encoding.Encoding
	}{
		{"UTF-8", "with BOM", "字幕 🎥", unicode.UTF8BOM},
		{"UTF-16LE", "with BOM", "字幕 🎥", unicode.UTF16(unicode.LittleEndian, unicode.UseBOM)},
		{"UTF-16BE", "with BOM", "字幕 🎥", unicode.UTF16(unicode.BigEndian, unicode.UseBOM)},
		{"UTF-16LE", "without BOM", "字幕 🎥", unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM)},
		{"UTF-16BE", "without BOM", "字幕 🎥", unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM)},
		{"GB18030", "zh-Hans", "简体中文字幕 𠀀", simplifiedchinese.GB18030},
		{"GBK", "zh-Hans", "欢迎观看这部电影", simplifiedchinese.GBK},
		{"BIG5", "zh-Hant", "繁體中文字幕", traditionalchinese.Big5},
		{"SHIFT-JIS", "ja", "これは日本語の字幕です", japanese.ShiftJIS},
		{"EUC-JP", "ja", "こんにちは世界", japanese.EUCJP},
		{"ISO-2022-JP", "ja", "映画を見ましょう", japanese.ISO2022JP},
		{"EUC-KR", "ko", "안녕하세요 한국어 자막", korean.EUCKR},
		{"WINDOWS-1250", "cs", "Dobrý den", charmap.Windows1250},
		{"WINDOWS-1251", "ru", "Привет мир", charmap.Windows1251},
		{"WINDOWS-1252", "en", "A café", charmap.Windows1252},
		{"WINDOWS-1255", "he", "שלום עולם", charmap.Windows1255},
		{"WINDOWS-1256", "ar", "مرحبا بالعالم", charmap.Windows1256},
		{"KOI8-R", "ru", "Скорость ≤ 60 км/ч", charmap.KOI8R},
	} {
		t.Run("user reads "+tc.code+" "+tc.label, func(t *testing.T) {
			// Given an SRT cue encoded independently of BeePlayer's alias table.
			want := "1\r\n00:00:00,250 --> 00:00:02,000\r\n" + tc.text + "\r\n"
			raw, err := tc.enc.NewEncoder().Bytes([]byte(want))
			if err != nil {
				t.Fatal(err)
			}
			// When the user selects a code page or lets language preferences guide detection.
			explicit, err := Decode(raw, tc.code)
			if err != nil || !utf8.Valid(explicit) || string(explicit) != want {
				t.Fatalf("explicit decode: %q, %v", explicit, err)
			}
			var hints []string
			if !strings.HasPrefix(tc.code, "UTF-") {
				hints = []string{tc.label}
			}
			detected := DetectEncoding(raw, hints...)
			decoded, err := Decode(raw, detected)
			auto, autoErr := Decode(raw, "auto", hints...)
			// Then both automatic paths agree, without a BOM or replacement characters.
			if err != nil || autoErr != nil || !utf8.Valid(decoded) || !bytes.Equal(auto, decoded) {
				t.Fatalf("detected %s: %q, %v / %v", detected, decoded, err, autoErr)
			}
			if string(decoded) != want {
				t.Fatalf("%s decoded %q, want %q", detected, decoded, want)
			}
			if strings.HasPrefix(tc.code, "UTF-") && detected != tc.code {
				t.Errorf("detected %s, want %s", detected, tc.code)
			}
		})
	}
}

// Automatic detection has no Windows-1250 candidate. Dobrý den uses bytes
// shared with 1252. Exercise distinct Polish bytes via the manual override.
func TestCompatSubtitleManualOverride(t *testing.T) {
	for _, tc := range []struct {
		code, text string
		enc        encoding.Encoding
	}{
		{"WINDOWS-1250", "Zażółć gęślą jaźń", charmap.Windows1250},
		{"KOI8-R", "Привет, мир!", charmap.KOI8R},
	} {
		t.Run("user selects "+tc.code+" for ambiguous text", func(t *testing.T) {
			// Given a cue without distinguishing punctuation, when the encoding
			// is chosen manually, then the original characters are restored.
			raw, err := tc.enc.NewEncoder().Bytes([]byte(tc.text))
			if err != nil {
				t.Fatal(err)
			}
			text, err := Decode(raw, tc.code)
			if err != nil || string(text) != tc.text {
				t.Fatalf("manual conversion: %q, %v", text, err)
			}
		})
	}
}

func TestCompatSubtitleHints(t *testing.T) {
	for _, tc := range []struct{ hint, raw, code, text string }{
		{"zh-Hans", "\xc4\xe3\xba\xc3", "GB18030", "你好"},
		{"zh-Hant", "\xc4\xe3\xba\xc3", "BIG5", "斕疑"},
		{"ko", "\xc4\xe3\xba\xc3", "EUC-KR", "콱봤"},
		{"ru", "\xc4\xe3\xba\xc3", "WINDOWS-1251", "ДгєГ"},
		{"ja", "\xa4\xa2", "EUC-JP", "あ"},
		{"zh-Hant", "\xa4\xa2", "BIG5", "丐"},
	} {
		t.Run("user resolves ambiguous bytes with "+tc.hint+" as "+tc.code, func(t *testing.T) {
			// Given bytes valid in multiple scripts, when the preferred language changes,
			// then identical bytes must produce the selected script and exact characters.
			raw := []byte(tc.raw)
			got := DetectEncoding(raw, tc.hint)
			text, err := Decode(raw, "auto", tc.hint)
			if got != tc.code || err != nil || string(text) != tc.text {
				t.Fatalf("detected %s, text %q, error %v", got, text, err)
			}
		})
	}
}

func TestCompatSubtitleBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name   string
		data   []byte
		code   string
		reject bool
	}{
		{"empty", nil, "auto", false},
		{"ASCII", []byte("1\n00:00:00,000 --> 00:00:01,000\nHello\n"), "auto", false},
		{"2 MiB", bytes.Repeat([]byte("字幕!\n"), 1<<18), "auto", false},
		{"invalid UTF-8", []byte{0xc3, 0x28}, "UTF-8", true},
		{"unknown code", []byte("a"), "x-unknown", true},
		{"odd UTF-16", []byte{0xfe, 0xff, 1}, "auto", true},
	} {
		t.Run("user imports "+tc.name, func(t *testing.T) {
			// Given a boundary input, when imported, then it is preserved or rejected atomically.
			out, err := Decode(tc.data, tc.code)
			if tc.reject {
				if err == nil || len(out) != 0 {
					t.Fatalf("bad input returned %d bytes and %v", len(out), err)
				}
			} else if err != nil || !bytes.Equal(out, tc.data) || !utf8.Valid(out) || DetectEncoding(tc.data) != "UTF-8" {
				t.Fatalf("decoded %d of %d bytes: %v", len(out), len(tc.data), err)
			}
		})
	}
}

func TestCompatSubtitleFolders(t *testing.T) {
	for _, tc := range []struct{ name, video, subtitle string }{
		{"multilingual release", "[Fans] 星海 🎬 #50%? [HD] S01E03", "星海 🎬 #50%? S01E03"},
		{"download", "旅行 Vlog [BV1xx].f137", "旅行 Vlog [BV1xx]"},
		{"NFC video with NFD sidecars", "Café Adventures S02E05", norm.NFD.String("Café Adventures S02E05")},
		{"NFD video with NFC sidecars", norm.NFD.String("Café Adventures S02E05"), "Café Adventures S02E05"},
	} {
		t.Run("user opens "+tc.name, func(t *testing.T) {
			// Given competing languages, an unrelated episode and two subtitle directories.
			dir := t.TempDir()
			write := func(name string) string {
				if runtime.GOOS == "windows" {
					name = strings.ReplaceAll(name, "?", "？")
				}
				p := filepath.Join(dir, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte("fixture"), 0600); err != nil {
					t.Fatal(err)
				}
				return p
			}
			video := write(tc.video + ".mkv")
			var want []string
			for i, suffix := range []string{".zh-Hans.ass", ".en.srt", ".ja.vtt", ".ssa", ".sub", ".idx", ".lrc"} {
				prefix := []string{"Subs/", "Subtitles/", ""}[i%3]
				want = append(want, norm.NFC.String(write(prefix+tc.subtitle+suffix)))
			}
			write("Subs/" + tc.subtitle + ".txt")
			write("Subtitles/Unrelated S01E08.zh-Hans.ass")
			write("." + tc.subtitle + ".en.srt")
			// When opening the video with the default sibling folder search.
			m := AutoFileMatcher{PreferredLanguages: []string{"zh-Hans", "en", "ja"}}
			result, err := m.Match(video)
			if err != nil {
				t.Fatal(err)
			}
			// Then the first three choices follow preferences and no unwanted track leaks in.
			got := slices.Clone(result.Subtitles[video])
			for i := range got {
				got[i] = norm.NFC.String(got[i])
			}
			if len(got) != len(want) || !slices.Equal(got[:3], want[:3]) || !slices.Equal(result.Queue, []string{video}) {
				t.Fatalf("queue %q tracks %q, want %q", result.Queue, got, want)
			}
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Fatalf("tracks %q, want %q", got, want)
			}
		})
	}
}
