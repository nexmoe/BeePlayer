package keybind

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/compat"
)

func TestInputConf(t *testing.T) {
	t.Run("legacy commands and the saved default name still load", func(t *testing.T) {
		bindings := ParseInputConf(compat.LegacyBindingPrefix + " x open-file\n")
		if len(bindings) != 1 || !bindings[0].IsAppCommand || FormatInputConf(bindings) != AppCommandPrefix+" x open-file\n" {
			t.Fatalf("legacy command did not round-trip using the current syntax: %+v", bindings)
		}
		manager := NewManager(t.TempDir())
		oldProfile, err := manager.LoadForPlatform(compat.LegacyDefaultProfile, "windows")
		if err != nil {
			t.Fatal(err)
		}
		current, err := manager.LoadForPlatform(BeePlayerDefault, "windows")
		if err != nil || !reflect.DeepEqual(oldProfile, current) {
			t.Fatalf("legacy profile differs from the current default: %v", err)
		}
	})
	t.Run("user imports shortcuts with sections, quotes and application commands", func(t *testing.T) {
		// Given bindings with an escaped hash, a quoted hash and an application action.
		input := "# comment\r\n  #@beeplayer Meta+Shift+v video-panel # panel\r\n" +
			"Ctrl++ {menu} show-text \"Hello # world\" # text\n" +
			"x show-text one\\#two ; cycle pause\nwrong\n"
		// When they parse and export the profile.
		bindings := ParseInputConf(input)
		// Then commands and comments round-trip and the visible action names are readable.
		if len(bindings) != 3 || !bindings[0].IsAppCommand || bindings[0].NormalizedKey != "Meta+V" ||
			bindings[1].Section != "menu" || bindings[1].NormalizedKey != "Ctrl+PLUS" ||
			!reflect.DeepEqual(bindings[1].Action, []string{"{menu}", "show-text", "Hello # world"}) ||
			bindings[2].Action[1] != "one#two" {
			t.Fatalf("bindings = %+v", bindings)
		}
		if actual := ParseInputConf(FormatInputConf(bindings)); !reflect.DeepEqual(actual, bindings) {
			t.Fatalf("round trip = %+v", actual)
		}
		if got := TranslateAction(bindings[0]); got != "Video panel" {
			t.Fatal(got)
		}
		if got := TranslateAction(ParseInputConf("LEFT no-osd seek -5 relative+exact")[0]); got != "Seek backward 5s (exact)" {
			t.Fatal(got)
		}
	})
	t.Run("user duplicates and shares a preset and sees conflicting shortcuts", func(t *testing.T) {
		// Given the built-in profiles.
		manager := NewManager(t.TempDir())
		for _, name := range []string{"BeePlayer Default", "mpv Default", "VLC Default", "Movist Default"} {
			profile, err := manager.Load(name)
			if err != nil || len(profile) < 20 {
				t.Fatalf("%s: %d bindings, %v", name, len(profile), err)
			}
		}
		// When they duplicate and export one, then import it under a new name.
		if err := manager.Duplicate("BeePlayer Default", "Mine"); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "export.conf")
		if err := manager.Export("Mine", path); err != nil {
			t.Fatal(err)
		}
		if err := manager.Import("Imported", path); err != nil {
			t.Fatal(err)
		}
		// Then the same bindings load and canonical duplicates share a conflict.
		original, _ := manager.Load("BeePlayer Default")
		imported, err := manager.Load("Imported")
		if err != nil || !reflect.DeepEqual(imported, original) {
			t.Fatalf("import: %v", err)
		}
		conflicts := FindConflicts(ParseInputConf("Shift+Ctrl+a cycle pause\nctrl+A seek 4\nCtrl+A {menu} ignore\n"))
		if len(conflicts) != 1 || len(conflicts[0].Indices) != 2 || conflicts[0].Key != "Ctrl+A" {
			t.Fatalf("conflicts = %+v", conflicts)
		}
	})
}

func TestPortableProfiles(t *testing.T) {
	t.Run("user keeps sequence separators and literal characters on any platform", func(t *testing.T) {
		// Given several established mpv spellings and a literal minus sequence.
		for input, want := range map[string]string{
			" meta+alt+Shift+k ": "Alt+Meta+K", "Shift+=": "PLUS", "ctrl+shift+#": "Ctrl+SHARP",
			"Esc": "ESC", "axis_left": "WHEEL_LEFT", "Alt+-": "Alt+-", "Ctrl+--shift+x": "Ctrl+--X",
			"Ctrl++-shift+esc": "Ctrl+PLUS-Shift+ESC", "-------": "-------",
			"Ctrl+pageup": "Ctrl+PGUP", "default-bindings": "default-bindings",
		} {
			// When the key is normalized for conflict detection.
			// Then equivalent spellings resolve to the same mpv key.
			if got := NormalizeKey(input); got != want {
				t.Errorf("%q = %q, want %q", input, got, want)
			}
		}
		if got := MapKeyPlatform("Meta+x-Meta+y", "darwin", "linux"); got != "Ctrl+x-Ctrl+y" {
			t.Fatal(got)
		}
		if got := MapKeyPlatform("Ctrl+x", "windows", "darwin"); got != "Meta+x" {
			t.Fatal(got)
		}
		if got := MapKeyPlatform("Ctrl+Meta+x", "darwin", "windows"); got != "Ctrl+Meta+x" {
			t.Fatal(got)
		}
	})
	t.Run("user edits a profile with quoted commands and reads the translated sequence", func(t *testing.T) {
		// Given an mpv custom quote, JSON escape, and multiple commands.
		binding := "a ignore ; show-text `-quote # ; here-` ; show-text \"line\\n\\u732b\" # final"
		// When parsed and translated in the shortcut editor.
		mapping := ParseInputConf(binding)[0]
		// Then quoted delimiters and JSON escapes stay inside the arguments.
		want := []string{"ignore", ";", "show-text", "quote # ; here", ";", "show-text", "line\n猫"}
		if !reflect.DeepEqual(mapping.Action, want) || mapping.Comment != "final" {
			t.Fatalf("%+v", mapping)
		}
		if got := TranslateAction(mapping); got != "Ignore; show-text quote # ; here; show-text line\n猫" {
			t.Fatal(got)
		}
		if got := ParseInputConf(FormatInputConf([]KeyMapping{{RawKey: "x", Action: []string{"show-text", "a\nb"}, Section: "menu"}})); len(got) != 1 || got[0].Action[2] != "a\nb" {
			t.Fatalf("formatted arguments: %+v", got)
		}
	})
	t.Run("user gets the native default while their imported bindings stay intact", func(t *testing.T) {
		// Given a built-in profile and one named by the user.
		manager := NewManager(t.TempDir())
		if err := manager.Save("Mine", ParseInputConf("Meta+o loadfile myfile")); err != nil {
			t.Fatal(err)
		}
		// When they open them on Windows.
		builtin, err := manager.LoadForPlatform(BeePlayerDefault, "windows")
		if err != nil {
			t.Fatal(err)
		}
		mine, err := manager.LoadForPlatform("Mine", "windows")
		// Then the Video panel shortcut uses Ctrl in the default and Meta in the custom profile.
		if err != nil || len(mine) != 1 || mine[0].NormalizedKey != "Meta+o" {
			t.Fatalf("custom: %+v, %v", mine, err)
		}
		for _, binding := range builtin {
			if binding.RawAction == "video-panel" {
				if binding.NormalizedKey != "Ctrl+V" {
					t.Fatalf("default: %+v", binding)
				}
				return
			}
		}
		t.Fatal("default has no Video panel binding")
	})
	t.Run("user cannot replace a profile when duplicating into an occupied name", func(t *testing.T) {
		// Given a custom shortcut profile.
		manager := NewManager(t.TempDir())
		original := ParseInputConf("x ignore")
		if err := manager.Save("Mine", original); err != nil {
			t.Fatal(err)
		}
		// When a duplicate, built-in overwrite, and path outside the profile directory are requested.
		if err := manager.Duplicate(BeePlayerDefault, "Mine"); err == nil {
			t.Fatal("duplicate overwrote an existing profile")
		}
		if err := manager.Save(BeePlayerDefault, original); err == nil {
			t.Fatal("built-in profile overwritten")
		}
		if err := manager.Save("../other", original); err == nil {
			t.Fatal("profile escaped its directory")
		}
		// Then the user's original bindings remain intact and listed.
		got, err := manager.Load("Mine")
		if err != nil || !reflect.DeepEqual(got, original) {
			t.Fatalf("custom: %+v, %v", got, err)
		}
		names, err := manager.Names()
		if err != nil || !reflect.DeepEqual(names, append(PresetNames(), "Mine")) {
			t.Fatalf("%v, %v", names, err)
		}
	})
}

func TestTranslateActionLocalized(t *testing.T) {
	videoPanel := ParseInputConf("#@beeplayer Meta+Shift+v video-panel")[0]
	seekBack := ParseInputConf("LEFT no-osd seek -5 relative+exact")[0]

	cases := []struct {
		locale     string
		videoPanel string
		seekBack   string
	}{
		{"en", "Video panel", "Seek backward 5s (exact)"},
		{"zh-Hans", "视频面板", "快退 5s（精确）"},
		{"ja", "ビデオパネル", "5s 巻き戻し（正確）"},
		{"ko", "비디오 패널", "5s 뒤로 탐색 (정확)"},
	}

	for _, tc := range cases {
		t.Run(tc.locale, func(t *testing.T) {
			t.Setenv("MYGO_LOCALE", tc.locale)
			if got := TranslateAction(videoPanel); got != tc.videoPanel {
				t.Errorf("TranslateAction(video-panel) = %q, want %q", got, tc.videoPanel)
			}
			if got := TranslateAction(seekBack); got != tc.seekBack {
				t.Errorf("TranslateAction(seek -5 exact) = %q, want %q", got, tc.seekBack)
			}
		})
	}
}
