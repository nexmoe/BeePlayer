package model

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Explicit document and UTI filename extensions covered by desktop associations.
const expectedDocumentExtensions = `
	3g2 3gp 3gp2 3gpp a52 aa3 aac ac3 acm aif aiff amv ape asf avi caf cue dat
	dff divx dsf dv f4a f4b f4p f4v flac flv gif m1v m2a
	m2p m2ts m2v m3u m3u8 m4a m4b m4v mcf mk3d mka mks mkv moov mov mp1 mp2
	mp3 mp4 mpa mpeg mpeg1 mpeg2 mpeg4 mpg mpg3 mpv mt2s mts mxf oga ogg ogm
	ogv opus pcm pls ps qt ra ram rm rmvb swf tak ts tta vob vox wav webm wma
	wmv wtv wv xm xvid yuv
`

func TestDocumentFormatCoverage(t *testing.T) {
	t.Run("user can associate every expected document extension", func(t *testing.T) {
		// Given the expected document extensions and the player format catalog.
		documentExtensions := strings.Fields(expectedDocumentExtensions)
		if len(documentExtensions) != 89 {
			t.Fatalf("Document fixture has %d extensions, want 89", len(documentExtensions))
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

		// Then each expected extension is cataloged and registered exactly once.
		for _, ext := range documentExtensions {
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
		// Given the supported additions and the external subtitle suffixes.
		cases := []struct {
			category string
			want     string
			actual   []string
		}{
			{"video", "apng av1 h264 h265 hevc webp", VideoExtensions},
			{"audio", "alac dts dtshd eac3 mogg thd", AudioExtensions},
			{"playlist", "cue m3u m3u8 pls", PlaylistExtensions},
			{"subtitle", "aqt ass idx js jss lrc mks mpl rt scc smi srt ssa sub sup txt utf utf-8 utf8 vtt", SubtitleExtensions},
			{"plugin", "beeplugin", PluginExtensions},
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

func TestDarwinImportedTypeDeclarations(t *testing.T) {
	data, err := os.ReadFile("../../mygo.config.ts")
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	if !strings.Contains(src, "UTImportedTypeDeclarations: importedTypes") {
		t.Fatal("mygo.config.ts macos.infoPlist must declare UTImportedTypeDeclarations")
	}
	_, section, found := strings.Cut(src, "const importedTypes = [")
	section, _, closed := strings.Cut(section, "\n];")
	if !found || !closed {
		t.Fatal("mygo.config.ts has no complete importedTypes array")
	}
	entry := regexp.MustCompile(`^importedType\(("(?:[^"\\]|\\.)*"),\s*("(?:[^"\\]|\\.)*"),\s*(\[[^\]]+\]),\s*(\[[^\]]+\])\),?$`)
	catalog := make(map[string]string)
	addUniqueExtensions(t, catalog, "video", VideoExtensions)
	addUniqueExtensions(t, catalog, "audio", AudioExtensions)
	addUniqueExtensions(t, catalog, "playlist", PlaylistExtensions)
	addUniqueExtensions(t, catalog, "subtitle", SubtitleExtensions)
	addUniqueExtensions(t, catalog, "plugin", PluginExtensions)

	seenIDs := make(map[string]bool)
	declaredExts := make(map[string]string)
	for line := range strings.SplitSeq(strings.TrimSpace(section), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		match := entry.FindStringSubmatch(trimmed)
		if match == nil {
			t.Fatalf("unsupported importedType entry in mygo.config.ts: %s", trimmed)
		}
		var id, desc string
		var conforms, exts []string
		raw := "[" + strings.Join(match[1:], ",") + "]"
		if err := json.Unmarshal([]byte(raw), &[]any{&id, &desc, &conforms, &exts}); err != nil {
			t.Fatalf("parse importedType entry %s: %v", trimmed, err)
		}
		if id == "" || strings.HasPrefix(id, "public.") || strings.HasPrefix(id, "com.apple.") || strings.HasPrefix(id, "dyn.") {
			t.Errorf("invalid imported UTI identifier %q", id)
		}
		if seenIDs[id] {
			t.Errorf("duplicate imported UTI identifier %q", id)
		}
		seenIDs[id] = true
		if desc == "" || len(conforms) == 0 || len(exts) == 0 {
			t.Errorf("incomplete importedType %q", id)
		}
		addUniqueExtensions(t, declaredExts, id, exts)
		for _, ext := range exts {
			if _, ok := catalog[ext]; !ok {
				t.Errorf("importedType %q references uncataloged extension .%s", id, ext)
			}
		}
	}

	// BeePlayer owns this type on iOS and macOS. Registering it again as
	// imported would conflict with the exported package declaration.
	_, exported, found := strings.Cut(src, "const exportedTypes = [")
	exported, _, closed = strings.Cut(exported, "\n];")
	if !found || !closed || strings.Count(src, "UTExportedTypeDeclarations: exportedTypes") < 2 ||
		!strings.Contains(exported, `UTTypeIdentifier: "io.beeplayer.plugin"`) ||
		!strings.Contains(exported, `"public.filename-extension": ["beeplugin"]`) ||
		!strings.Contains(exported, `"public.mime-type": ["application/x-beeplugin"]`) ||
		declaredExts["beeplugin"] != "" {
		t.Error("expected .beeplugin to be exported by BeePlayer on both Darwin platforms")
	}

	// Extensions that have no built-in macOS CoreTypes UTI (including all 16
	// extensions that fail Launch Services with status -50 without declarations).
	required := strings.Fields(`
		aa3 acm alac amv apng av1 cue dat dff divx dsf dts dtshd h264 h265 hevc
		m1v m2a m2p mcf mk3d mka mks mkv mogg moov mp1 mpa
		mpeg1 mpeg2 mpeg4 mpg3 mpv mt2s ogm ogv pcm swf tak thd tta vob vox wtv
		wv xm xvid yuv a52 ape
		aqt ass idx jss lrc mpl rt smi srt ssa sub sup utf utf-8 utf8
	`)
	for _, ext := range required {
		if _, ok := declaredExts[ext]; !ok {
			t.Errorf("mygo.config.ts UTImportedTypeDeclarations is missing .%s", ext)
		}
	}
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
