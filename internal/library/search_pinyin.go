package library

import (
	_ "embed"
	"strings"
)

// MyGo's CLI generates this table from Unicode 16.0 Unihan kMandarin.
// See THIRD_PARTY_LICENSES.md. To refresh from the pinned MyGo module:
// cp "$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)/cmd/mygo/pinyin.bin" internal/library/unihan.bin
//
//go:embed unihan.bin
var unihan string

// The first line names the syllables. Each U+4E00..U+9FFF entry is a
// big-endian uint16 index, with zero marking a missing reading.
var unihanSyllables, unihanReadings = func() ([]string, string) {
	line, data, _ := strings.Cut(unihan, "\n")
	return append([]string{""}, strings.Fields(line)...), data
}()

// PinyinQuery accepts Latin keyboard input, including mixed numbers and
// space-separated syllables. Leave numeric, native-script and syntax queries
// to the existing file, episode and media search paths.
func PinyinQuery(query string) string {
	query = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(query)), " ", "")
	letter := false
	for _, r := range query {
		if 'a' <= r && r <= 'z' {
			letter = true
		} else if r < '0' || r > '9' {
			return ""
		}
	}
	if !letter {
		return ""
	}
	return query
}

// PinyinKeys supplements the persisted media index for TV-only previews,
// including provider titles and controls with no stored search metadata.
// Preserve the index's common readings (e.g. 地 = di, 女 = nv) and use
// Unihan for other characters without changing the on-disk index format.
func PinyinKeys(title string) (string, string) {
	if !containsHan(title) {
		return "", ""
	}
	text := normalizedText(title, false)
	var full, initials strings.Builder
	full.Grow(len(text))
	initials.Grow(len(text) / 3)
	for i, r := range text {
		if r == ' ' {
			continue
		}
		sound := pinyin[r]
		switch {
		case r == '哪' && strings.HasPrefix(text[i:], "哪吒"):
			sound = "ne"
		case r == '重' && strings.HasPrefix(text[i:], "重庆"):
			sound = "chong"
		case sound == "" && r >= 0x4e00 && r <= 0x9fff:
			n := 2 * (r - 0x4e00)
			sound = unihanSyllables[int(unihanReadings[n])<<8|int(unihanReadings[n+1])]
		}
		if sound == "" {
			full.WriteRune(r)
			initials.WriteRune(r)
			continue
		}
		full.WriteString(sound)
		initials.WriteByte(sound[0])
	}
	return full.String(), initials.String()
}
