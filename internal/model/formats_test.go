package model

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Union of the macOS document and UTI filename extensions from IINA's
// Info.plist (196d9ba7), excluding its wildcard.
const iinaDocumentExtensions = `
	3g2 3gp 3gp2 3gpp a52 aa3 aac ac3 acm aif aiff amv ape asf avi caf cue dat
	dff divx dsf dv f4a f4b f4p f4v flac flv gif iinaplgz iinaplugin m1v m2a
	m2p m2ts m2v m3u m3u8 m4a m4b m4v mcf mk3d mka mks mkv moov mov mp1 mp2
	mp3 mp4 mpa mpeg mpeg1 mpeg2 mpeg4 mpg mpg3 mpv mt2s mts mxf oga ogg ogm
	ogv opus pcm pls ps qt ra ram rm rmvb swf tak ts tta vob vox wav webm wma
	wmv wtv wv xm xvid yuv
`

func TestIINADocumentFormatParity(t *testing.T) {
	t.Run("user can associate every explicit IINA document extension", func(t *testing.T) {
		// Given IINA's explicit document extensions and BeePlayer's format catalog.
		iinaExtensions := strings.Fields(iinaDocumentExtensions)
		if len(iinaExtensions) != 91 {
			t.Fatalf("IINA fixture has %d extensions, want 91", len(iinaExtensions))
		}
		catalog := make(map[string]string)
		addUniqueExtensions(t, catalog, "video", VideoExtensions)
		addUniqueExtensions(t, catalog, "audio", AudioExtensions)
		addUniqueExtensions(t, catalog, "playlist", PlaylistExtensions)
		addUniqueExtensions(t, catalog, "subtitle", SubtitleExtensions)
		addUniqueExtensions(t, catalog, "plugin", PluginExtensions)

		// When the packaging manifest declares the file associations.
		data, err := os.ReadFile("../../mygo.config.ts")
		if err != nil {
			t.Fatal(err)
		}
		_, section, found := strings.Cut(string(data), "fileAssociations: [")
		section, _, closed := strings.Cut(section, "\n  ],")
		if !found || !closed {
			t.Fatal("mygo.config.ts has no complete fileAssociations array")
		}
		entry := regexp.MustCompile(`(?m)^[ \t]*media\((\[[^\]]*\]),`)
		registered := make(map[string]string)
		for _, match := range entry.FindAllStringSubmatch(section, -1) {
			var exts []string
			if err := json.Unmarshal([]byte(match[1]), &exts); err != nil {
				t.Fatalf("parse mygo.config.ts extensions: %v", err)
			}
			addUniqueExtensions(t, registered, "mygo.config.ts", exts)
		}

		// Then each explicit IINA extension is cataloged and registered exactly once.
		for _, ext := range iinaExtensions {
			if _, ok := catalog[ext]; !ok {
				t.Errorf("format catalog is missing .%s", ext)
			}
			if _, ok := registered[ext]; !ok {
				t.Errorf("mygo.config.ts is missing .%s", ext)
			}
		}
		// The default player and plugin formats must remain in sync with packaging.
		for ext, category := range catalog {
			if _, ok := registered[ext]; !ok && category != "subtitle" {
				t.Errorf("mygo.config.ts is missing %s format .%s", category, ext)
			}
		}
		for ext := range registered {
			if _, ok := catalog[ext]; !ok {
				t.Errorf("mygo.config.ts registers uncataloged extension .%s", ext)
			}
		}
	})
}

func TestAdditionalFormats(t *testing.T) {
	t.Run("user can select modern media and external subtitle formats", func(t *testing.T) {
		// Given the supported additions and IINA's external subtitle suffixes.
		cases := []struct {
			category string
			want     string
			actual   []string
		}{
			{"video", "apng av1 h264 h265 hevc webp", VideoExtensions},
			{"audio", "alac dts dtshd eac3 mogg thd", AudioExtensions},
			{"playlist", "cue m3u m3u8 pls", PlaylistExtensions},
			{"subtitle", "aqt ass idx js jss lrc mks mpl rt scc smi srt ssa sub sup txt utf utf-8 utf8 vtt", SubtitleExtensions},
			{"plugin", "iinaplgz iinaplugin", PluginExtensions},
		}
		// When the app lists formats by category, Then each appears in its expected category.
		for _, test := range cases {
			for _, ext := range strings.Fields(test.want) {
				if !slices.Contains(test.actual, ext) {
					t.Errorf("%s catalog is missing .%s", test.category, ext)
				}
			}
		}
	})
}

func addUniqueExtensions(t *testing.T, byExtension map[string]string, source string, exts []string) {
	t.Helper()
	for _, ext := range exts {
		if ext == "" || ext == "*" || strings.HasPrefix(ext, ".") || ext != strings.ToLower(ext) {
			t.Errorf("invalid extension %q in %s", ext, source)
		}
		if previous, exists := byExtension[ext]; exists {
			t.Errorf("duplicate extension .%s in %s and %s", ext, previous, source)
		}
		byExtension[ext] = source
	}
}
