package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestFileAssociationDefaultsAndCatalog(t *testing.T) {
	cfg, err := OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Get(KeyAssocExtensions) != nil {
		t.Fatal("default selection must be stored as null")
	}
	got := ReadFileAssociations(cfg)
	want := FileAssociationConfig{
		Extensions: DefaultAssociatedExtensions(), CustomExtensions: []CustomFileAssociation{},
		IconStyle: "default", OpenDialogExtensions: []string{}, ShowPlaylistMenu: true, ShowPlayMenu: true,
	}
	if !reflect.DeepEqual(got, want) || !slices.IsSorted(got.Extensions) {
		t.Fatalf("defaults = %+v", got)
	}

	expectedDefault := make(map[string]bool)
	expectedCatalog := make(map[string]string)
	for category, exts := range map[string][]string{
		"video": model.VideoExtensions, "audio": model.AudioExtensions,
		"subtitle": model.SubtitleExtensions, "playlist": model.PlaylistExtensions,
	} {
		for _, ext := range exts {
			expectedCatalog[ext] = category
			if category != "subtitle" {
				expectedDefault[ext] = true
			}
		}
	}
	for _, ext := range got.Extensions {
		if !expectedDefault[ext] {
			t.Fatalf("extra or duplicate default extension %q", ext)
		}
		delete(expectedDefault, ext)
	}
	if len(expectedDefault) != 0 {
		t.Fatalf("missing defaults %v", expectedDefault)
	}
	got.Extensions[0] = "changed"
	if ReadFileAssociations(cfg).Extensions[0] == "changed" {
		t.Fatal("read returned a writable reference to the defaults")
	}

	entries := AllKnownAssociationExtensions([]CustomFileAssociation{
		{Extension: ".MYVideo", Description: "Home video"},
		{Extension: ".MP4", Description: "An alternate description"},
		{Extension: "../invalid"},
	})
	expectedCatalog["myvideo"] = "custom"
	previous := ""
	for _, entry := range entries {
		if entry.Extension <= previous || expectedCatalog[entry.Extension] != entry.Category || entry.Description == "" {
			t.Fatalf("unexpected entry %+v after %q", entry, previous)
		}
		if entry.Extension == "myvideo" && entry.Description != "Home video" {
			t.Fatalf("custom description = %q", entry.Description)
		}
		delete(expectedCatalog, entry.Extension)
		previous = entry.Extension
	}
	if len(expectedCatalog) != 0 {
		t.Fatalf("missing catalog entries %v", expectedCatalog)
	}
}

func TestNormalizeExtension(t *testing.T) {
	for raw, want := range map[string]string{
		" .MKV ": "mkv", "X-Y+1": "x-y+1", "0": "0", ".a" + strings.Repeat("0", 31): "a" + strings.Repeat("0", 31),
	} {
		if got, err := NormalizeExtension(raw); err != nil || got != want {
			t.Errorf("NormalizeExtension(%q) = %q, %v", raw, got, err)
		}
	}
	for _, raw := range []string{"", ".", "..mkv", "a.b", "a b", "../mp4", `x\y`, "a_b", "+abc", "-abc", "é", strings.Repeat("a", 33)} {
		if _, err := NormalizeExtension(raw); err == nil {
			t.Errorf("accepted invalid extension %q", raw)
		}
	}
}

func TestWriteFileAssociationsCommitsTogetherAndReloads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs.json")
	cfg, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set(KeySoftVolume, 75); err != nil {
		t.Fatal(err)
	}
	input := FileAssociationConfig{
		Extensions: []string{".MP4", " .mp3 ", "mp4"},
		CustomExtensions: []CustomFileAssociation{
			{Extension: ".ZZZ", Description: "Home video", IconStyle: "minimal"},
			{Extension: "aaa", Description: "Home audio"},
			{Extension: "zzz", Description: "Duplicate"},
		},
		IconStyle: "classic", OpenDialogExtensions: []string{"ZZZ", ".ASS", "ass"},
		FolderContextMenu: true, ShowPlaylistMenu: false, ShowPlayMenu: false,
		AutoPlay: AutoPlayOptions{Video: true, Audio: true, AudioCD: true, VCD: true, SVCD: true, DVD: true, BluRay: true},
	}
	want := input
	want.Extensions = []string{"mp3", "mp4"}
	want.CustomExtensions = []CustomFileAssociation{
		{Extension: "aaa", Description: "Home audio"},
		{Extension: "zzz", Description: "Home video", IconStyle: "minimal"},
	}
	want.OpenDialogExtensions = []string{"ass", "zzz"}
	check := func(got FileAssociationConfig) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("associations = %+v, want %+v", got, want)
		}
	}

	notified := 0
	stop := cfg.Subscribe(KeyAssocAutoPlayAudio, func(Key, any) {
		notified++
		check(ReadFileAssociations(cfg))
		reloaded, err := OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		check(ReadFileAssociations(reloaded))
	})
	if err := WriteFileAssociations(cfg, input); err != nil {
		t.Fatal(err)
	}
	stop()
	if notified != 1 || input.CustomExtensions[0].Extension != ".ZZZ" || input.Extensions[0] != ".MP4" {
		t.Fatalf("notifications = %d, input = %+v", notified, input)
	}
	check(ReadFileAssociations(cfg))

	want.CustomExtensions = want.CustomExtensions[:1]
	if err := WriteFileAssociations(cfg, want); err != nil {
		t.Fatal(err)
	}
	reloaded, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	check(ReadFileAssociations(reloaded))

	if err := ResetFileAssociations(reloaded); err != nil {
		t.Fatal(err)
	}
	reloaded, err = OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defaults, err := OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	want = ReadFileAssociations(defaults)
	check(ReadFileAssociations(reloaded))
	if reloaded.Int(KeySoftVolume) != 75 || len(reloaded.values) != 1 {
		t.Fatalf("reset overrides = %v", reloaded.values)
	}
}

func TestWriteFileAssociationsRejectsInvalidAndFailedWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs.json")
	cfg, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	original := ReadFileAssociations(cfg)
	calls := 0
	defer cfg.Subscribe(KeyAssocExtensions, func(Key, any) { calls++ })()
	write := original
	write.Extensions = []string{"mkv"}
	for _, invalid := range []FileAssociationConfig{
		{Extensions: []string{"../bad"}},
		{Extensions: write.Extensions, CustomExtensions: []CustomFileAssociation{{Extension: ".mp4/bad"}}},
		{Extensions: write.Extensions, OpenDialogExtensions: []string{"*"}},
		{Extensions: write.Extensions, IconStyle: "unknown"},
		{Extensions: write.Extensions, CustomExtensions: []CustomFileAssociation{{Extension: "abc", IconStyle: "unknown"}}},
	} {
		if err := WriteFileAssociations(cfg, invalid); err == nil {
			t.Fatalf("accepted %+v", invalid)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("validation touched disk: %v", err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAssociations(cfg, write); err == nil {
		t.Fatal("write succeeded over a directory")
	}
	if got := ReadFileAssociations(cfg); !reflect.DeepEqual(got, original) || calls != 0 {
		t.Fatalf("failed write published preferences %+v with %d notifications", got, calls)
	}
}

func TestReadFileAssociationsNormalizesImportedPreferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs.json")
	data := []byte(`{
		"assocExtensions": [".MKV", "../../bad", "mkv"],
		"assocCustomExtensions": [{"extension":".ABC","description":"Custom","iconStyle":"unsupported"}],
		"assocOpenDialogExtensions": ["..bad", " .MP4", "MKV"],
		"assocIconStyle": "unsupported",
		"assocShowPlayMenu": "bad"
	}`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	got := ReadFileAssociations(cfg)
	if !slices.Equal(got.Extensions, []string{"mkv"}) ||
		!slices.Equal(got.OpenDialogExtensions, []string{"mkv", "mp4"}) ||
		!slices.Equal(got.CustomExtensions, []CustomFileAssociation{{Extension: "abc", Description: "Custom"}}) ||
		got.IconStyle != "default" || !got.ShowPlayMenu {
		t.Fatalf("imported preferences = %+v", got)
	}
}
