package subtitle

import (
	"bytes"
	_ "embed"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	unicodeencoding "golang.org/x/text/encoding/unicode"
	"golang.org/x/text/language"
)

type EncodingInfo struct {
	Name, Code string
	// Supported indicates that Decode can convert the encoding locally.
	Supported bool
}

// Encodings returns IINA's selection list with local conversion availability.
func Encodings() []EncodingInfo { return slices.Clone(encodings) }

var legacyEncodings = map[string]encoding.Encoding{
	"ISO-8859-2": charmap.ISO8859_2, "LATIN3": charmap.ISO8859_3, "LATIN4": charmap.ISO8859_4,
	"ISO-8859-5": charmap.ISO8859_5, "ISO-8859-6": charmap.ISO8859_6, "ISO-8859-7": charmap.ISO8859_7,
	"ISO-8859-8": charmap.ISO8859_8, "LATIN5": charmap.ISO8859_9, "LATIN6": charmap.ISO8859_10,
	"LATIN7": charmap.ISO8859_13, "LATIN8": charmap.ISO8859_14, "LATIN-9": charmap.ISO8859_15,
	"LATIN10": charmap.ISO8859_16, "LATIN1": charmap.ISO8859_1,
	"WINDOWS-1250": charmap.Windows1250, "WINDOWS-1251": charmap.Windows1251, "WINDOWS-1252": charmap.Windows1252,
	"WINDOWS-1253": charmap.Windows1253, "WINDOWS-1254": charmap.Windows1254, "WINDOWS-1255": charmap.Windows1255,
	"WINDOWS-1256": charmap.Windows1256, "WINDOWS-1257": charmap.Windows1257, "WINDOWS-1258": charmap.Windows1258,
	"TIS-620": charmap.Windows874, "WINDOWS-874": charmap.Windows874, "KOI8-R": charmap.KOI8R, "KOI8-U": charmap.KOI8U,
	"SHIFT-JIS": japanese.ShiftJIS, "ISO-2022-JP": japanese.ISO2022JP, "EUC-JP": japanese.EUCJP,
	"EUC-KR": korean.EUCKR, "CP949": korean.EUCKR, "GBK": simplifiedchinese.GBK, "GB18030": simplifiedchinese.GB18030,
	"HZ-GB-2312": simplifiedchinese.HZGB2312, "BIG5": traditionalchinese.Big5, "BIG5-HKSCS": traditionalchinese.Big5,
}

var encodingAliases = map[string]string{
	"UTF8": "UTF-8", "UTF16": "UTF-16", "UTF16LE": "UTF-16LE", "UTF16BE": "UTF-16BE",
	"SJIS": "SHIFT-JIS", "SHIFTJIS": "SHIFT-JIS", "CP932": "SHIFT-JIS", "EUCJP": "EUC-JP", "EUCKR": "EUC-KR",
	"GB2312": "GBK", "CP936": "GBK", "CP950": "BIG5", "BIG-5": "BIG5",
	"ISO-8859-1": "LATIN1", "ISO-8859-3": "LATIN3", "ISO-8859-4": "LATIN4", "ISO-8859-9": "LATIN5",
	"ISO-8859-10": "LATIN6", "ISO-8859-13": "LATIN7", "ISO-8859-14": "LATIN8", "ISO-8859-15": "LATIN-9", "ISO-8859-16": "LATIN10",
}

// Decode converts subtitle text to UTF-8 and strips a Unicode BOM. Pass
// preferred language codes after "auto" to disambiguate legacy code pages.
func Decode(data []byte, code string, preferredLanguages ...string) ([]byte, error) {
	code = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "_", "-"))
	if code == "" || code == "AUTO" {
		code = DetectEncoding(data, preferredLanguages...)
	}
	if alias, ok := encodingAliases[code]; ok {
		code = alias
	}
	if strings.HasPrefix(code, "CP125") && len(code) == 6 {
		code = "WINDOWS-" + code[2:]
	}
	switch code {
	case "UTF-8":
		data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
		if !utf8.Valid(data) {
			return nil, fmt.Errorf("invalid UTF-8 subtitle text")
		}
		return bytes.Clone(data), nil
	case "UTF-16", "UTF-16BE", "UTF-16LE":
		endianness, policy := unicodeencoding.BigEndian, unicodeencoding.IgnoreBOM
		if code == "UTF-16LE" {
			endianness = unicodeencoding.LittleEndian
		}
		if code == "UTF-16" {
			policy = unicodeencoding.UseBOM
		}
		if code == "UTF-16LE" {
			data = bytes.TrimPrefix(data, []byte{0xff, 0xfe})
		}
		if code == "UTF-16BE" {
			data = bytes.TrimPrefix(data, []byte{0xfe, 0xff})
		}
		if len(data)%2 != 0 {
			return nil, fmt.Errorf("invalid UTF-16 subtitle length")
		}
		return unicodeencoding.UTF16(endianness, policy).NewDecoder().Bytes(data)
	default:
		if decoder := legacyEncodings[code]; decoder != nil {
			return decoder.NewDecoder().Bytes(data)
		}
		return nil, fmt.Errorf("unsupported subtitle encoding %q", code)
	}
}

// DetectEncoding recognizes Unicode and ISO-2022-JP signatures and estimates
// common legacy encodings. Text shared by several code pages is ambiguous.
func DetectEncoding(data []byte, preferredLanguages ...string) string {
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		return "UTF-16LE"
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		return "UTF-16BE"
	case bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}):
		return "UTF-8"
	case bytes.Contains(data, []byte("\x1b$B")) || bytes.Contains(data, []byte("\x1b$@")):
		return "ISO-2022-JP"
	}
	sample := data[:min(len(data), 8192)]
	if len(sample)%2 == 0 && len(sample) >= 4 {
		even, odd := 0, 0
		for i := 0; i < len(sample); i += 2 {
			if sample[i] == 0 {
				even++
			}
			if sample[i+1] == 0 {
				odd++
			}
		}
		if even >= len(sample)/5 && odd*4 < even {
			return "UTF-16BE"
		}
		if odd >= len(sample)/5 && even*4 < odd {
			return "UTF-16LE"
		}
	}
	if utf8.Valid(data) {
		return "UTF-8"
	}

	// Decode with a language-specific set first when the user supplies a
	// preference. Invalid and control characters outweigh any script matches.
	for _, hint := range preferredLanguages {
		var codes []string
		var script *unicode.RangeTable
		switch LanguageCode(hint) {
		case "zh":
			codes, script = []string{"GB18030", "BIG5"}, unicode.Han
			lower := strings.ToLower(hint)
			if strings.Contains(lower, "hant") || strings.HasSuffix(lower, "-tw") || strings.HasSuffix(lower, "-hk") {
				codes[0], codes[1] = codes[1], codes[0]
			}
		case "ja":
			codes, script = []string{"SHIFT-JIS", "EUC-JP"}, unicode.Hiragana
		case "ko":
			codes, script = []string{"EUC-KR"}, unicode.Hangul
		case "ru", "uk", "bg", "sr":
			codes, script = []string{"WINDOWS-1251", "KOI8-R", "KOI8-U"}, unicode.Cyrillic
		case "el":
			codes, script = []string{"WINDOWS-1253", "ISO-8859-7"}, unicode.Greek
		case "he":
			codes, script = []string{"WINDOWS-1255", "ISO-8859-8"}, unicode.Hebrew
		case "ar", "fa":
			codes, script = []string{"WINDOWS-1256", "ISO-8859-6"}, unicode.Arabic
		case "th":
			codes, script = []string{"TIS-620"}, unicode.Thai
		}
		best, score := "", 0
		for _, code := range codes {
			if points := decodedScriptScore(sample, code, script); points > score {
				best, score = code, points
			}
		}
		if best != "" {
			return best
		}
	}

	best, score := "WINDOWS-1252", 1
	for _, guess := range []struct {
		code   string
		script *unicode.RangeTable
	}{
		{"SHIFT-JIS", unicode.Hiragana}, {"EUC-JP", unicode.Hiragana}, {"EUC-KR", unicode.Hangul},
		{"GB18030", unicode.Han}, {"BIG5", unicode.Han},
	} {
		if points := decodedScriptScore(sample, guess.code, guess.script); points > score {
			best, score = guess.code, points
		}
	}
	return best
}

func decodedScriptScore(data []byte, code string, script *unicode.RangeTable) int {
	decoded, err := legacyEncodings[code].NewDecoder().Bytes(data)
	if err != nil {
		return -1
	}
	points := 0
	for _, r := range string(decoded) {
		switch {
		case r == utf8.RuneError || (unicode.IsControl(r) && !strings.ContainsRune("\n\r\t", r)):
			points -= 8
		case unicode.Is(script, r):
			points += 2
		case script == unicode.Hiragana && unicode.Is(unicode.Katakana, r):
			points += 2
		}
	}
	return points
}

// Language is an ISO 639-1 or ISO 639-2 entry with its English names.
type Language struct {
	Code  string
	Names []string
}

// iso639Source is IINA's ISO639.strings (196d9ba), distributed under its GPLv3
// license in ../keybind/presets/LICENSE.
//
//go:embed iso639.strings
var iso639Source string

var isoLanguages, isoNames, isoCodes = loadISO639()

func loadISO639() ([]Language, map[string]Language, map[string]string) {
	pattern := regexp.MustCompile(`(?m)^"([a-z]{2,3})"\s*=\s*"([^"]+)";`)
	matches := pattern.FindAllStringSubmatch(iso639Source, -1)
	entries := make([]Language, 0, len(matches))
	names := make(map[string]Language, len(matches))
	codes := make(map[string]string, len(matches))
	for _, match := range matches {
		entry := Language{Code: match[1]}
		for label := range strings.SplitSeq(match[2], ";") {
			entry.Names = append(entry.Names, strings.TrimSpace(label))
		}
		entries = append(entries, entry)
		names[entry.Code] = entry
		for _, label := range entry.Names {
			key := strings.ToLower(label)
			old := codes[key]
			if old == "" || len(entry.Code) < len(old) {
				codes[key] = entry.Code
			}
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		left, right := strings.ToLower(entries[i].Names[0]), strings.ToLower(entries[j].Names[0])
		if left == right {
			return entries[i].Code < entries[j].Code
		}
		return left < right
	})
	return entries, names, codes
}

func ISO639() []Language {
	result := slices.Clone(isoLanguages)
	for i := range result {
		result[i].Names = slices.Clone(result[i].Names)
	}
	return result
}

func LanguageName(code string) string {
	key := baseLanguage(code)
	if entry, ok := isoNames[key]; ok {
		return entry.Names[0]
	}
	return ""
}

// LanguageCode returns the preferred two-letter code where one exists and
// otherwise returns the ISO 639-2 code. Unknown names return an empty string.
func LanguageCode(name string) string {
	input := strings.ToLower(strings.TrimSpace(name))
	if code := isoCodes[input]; code != "" {
		return code
	}
	key := baseLanguage(input)
	if entry, ok := isoNames[key]; ok {
		if code := isoCodes[strings.ToLower(entry.Names[0])]; code != "" {
			return code
		}
		return key
	}
	return ""
}

func baseLanguage(code string) string {
	code = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(code, "_", "-")))
	if _, ok := isoNames[code]; ok {
		return code
	}
	if strings.Contains(code, "-") {
		if tag, err := language.Parse(code); err == nil {
			base, _ := tag.Base()
			return base.String()
		}
	}
	return code
}
