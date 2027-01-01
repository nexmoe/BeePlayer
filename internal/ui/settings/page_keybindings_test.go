package settings

import (
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/keybind"
)

func TestSettingsKeybindFormatKeycapTokens(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		isDarwin bool
		want     []string
	}{
		{
			name:     "empty",
			raw:      "   ",
			isDarwin: true,
			want:     nil,
		},
		{
			name:     "macos_chord_lowercase",
			raw:      "Meta+Shift+o",
			isDarwin: true,
			want:     []string{"⌘", "⇧", "O"},
		},
		{
			name:     "non_macos_chord_lowercase",
			raw:      "Meta+Shift+o",
			isDarwin: false,
			want:     []string{"Meta", "Shift", "O"},
		},
		{
			name:     "macos_all_modifier_aliases",
			raw:      "Ctrl+Opt+Shift+Cmd+k",
			isDarwin: true,
			want:     []string{"⌃", "⌥", "⇧", "⌘", "K"},
		},
		{
			name:     "non_macos_modifier_aliases",
			raw:      "Control+Alt+Super+f",
			isDarwin: false,
			want:     []string{"Ctrl", "Alt", "Meta", "F"},
		},
		{
			name:     "bare_plus",
			raw:      "+",
			isDarwin: true,
			want:     []string{"+"},
		},
		{
			name:     "meta_plus_plus_darwin",
			raw:      "Meta++",
			isDarwin: true,
			want:     []string{"⌘", "+"},
		},
		{
			name:     "meta_plus_plus_non_darwin",
			raw:      "Meta++",
			isDarwin: false,
			want:     []string{"Meta", "+"},
		},
		{
			name:     "ctrl_shift_plus_plus",
			raw:      "Ctrl+Shift++",
			isDarwin: true,
			want:     []string{"⌃", "⇧", "+"},
		},
		{
			name:     "named_plus_and_sharp",
			raw:      "Meta+PLUS",
			isDarwin: true,
			want:     []string{"⌘", "+"},
		},
		{
			name:     "sharp_key",
			raw:      "SHARP",
			isDarwin: true,
			want:     []string{"#"},
		},
		{
			name:     "space_and_arrows",
			raw:      "SPACE",
			isDarwin: true,
			want:     []string{"Space"},
		},
		{
			name:     "shift_left",
			raw:      "Shift+LEFT",
			isDarwin: true,
			want:     []string{"⇧", "←"},
		},
		{
			name:     "alt_right",
			raw:      "Alt+RIGHT",
			isDarwin: true,
			want:     []string{"⌥", "→"},
		},
		{
			name:     "up_down",
			raw:      "Ctrl+UP",
			isDarwin: false,
			want:     []string{"Ctrl", "↑"},
		},
		{
			name:     "down_arrow",
			raw:      "DOWN",
			isDarwin: true,
			want:     []string{"↓"},
		},
		{
			name:     "enter_variants",
			raw:      "KP_ENTER",
			isDarwin: true,
			want:     []string{"↵"},
		},
		{
			name:     "return_alias",
			raw:      "RETURN",
			isDarwin: true,
			want:     []string{"↵"},
		},
		{
			name:     "esc_bs_del_tab",
			raw:      "ESC",
			isDarwin: true,
			want:     []string{"Esc"},
		},
		{
			name:     "backspace",
			raw:      "BS",
			isDarwin: true,
			want:     []string{"⌫"},
		},
		{
			name:     "backspace_long",
			raw:      "BACKSPACE",
			isDarwin: true,
			want:     []string{"⌫"},
		},
		{
			name:     "delete",
			raw:      "DEL",
			isDarwin: true,
			want:     []string{"⌦"},
		},
		{
			name:     "tab",
			raw:      "Shift+TAB",
			isDarwin: true,
			want:     []string{"⇧", "⇥"},
		},
		{
			name:     "page_up",
			raw:      "PGUP",
			isDarwin: true,
			want:     []string{"PgUp"},
		},
		{
			name:     "page_down",
			raw:      "PGDWN",
			isDarwin: true,
			want:     []string{"PgDn"},
		},
		{
			name:     "single_letter_uppercased",
			raw:      "v",
			isDarwin: true,
			want:     []string{"V"},
		},
		{
			name:     "punctuation_preserved",
			raw:      ".",
			isDarwin: true,
			want:     []string{"."},
		},
		{
			name:     "mouse_double_click",
			raw:      "MBTN_LEFT_DBL",
			isDarwin: true,
			want:     []string{"Double Click"},
		},
		{
			name:     "mouse_right_click",
			raw:      "MBTN_RIGHT",
			isDarwin: true,
			want:     []string{"Right Click"},
		},
		{
			name:     "mouse_wheel_up",
			raw:      "WHEEL_UP",
			isDarwin: true,
			want:     []string{"Scroll ↑"},
		},
		{
			name:     "mouse_wheel_down",
			raw:      "WHEEL_DOWN",
			isDarwin: true,
			want:     []string{"Scroll ↓"},
		},
		{
			name:     "modifier_with_mouse",
			raw:      "Meta+MBTN_RIGHT",
			isDarwin: true,
			want:     []string{"⌘", "Right Click"},
		},
		{
			name:     "function_key",
			raw:      "f11",
			isDarwin: false,
			want:     []string{"F11"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatKeycapTokens(tc.raw, tc.isDarwin)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("formatKeycapTokens(%q, %v) = %#v, want %#v", tc.raw, tc.isDarwin, got, tc.want)
			}
		})
	}
}

func TestSettingsKeybindRedesignLayoutAndBehavior(t *testing.T) {
	dir := t.TempDir()
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set(config.KeyThemeMaterial, config.ThemeLight); err != nil {
		t.Fatal(err)
	}
	mgr := keybind.NewManager(dir)
	w := New(SettingsDeps{
		Config:      cfg,
		Keybinds:    mgr,
		KeybindsDir: dir,
	})
	w.SelectPage(PageKeyBindings)

	tt := ui.NewTester(w.View(), 960, 820)
	t.Cleanup(tt.Close)
	tt.SetLocale(i18n.LangEnglish)
	tt.Frame()

	// 1. Dead empty "Status" column must be gone; 2-column Action + Key layout must render.
	if tt.HasText("Status") {
		t.Fatalf("expected dead Status column header to be removed, texts=%v", tt.Texts())
	}
	if !tt.HasText("Action") || !tt.HasText("Key") {
		t.Fatalf("expected 2-column Action and Key headers, texts=%v", tt.Texts())
	}

	// 2. Built-in preset decluttering: shows subtle Default badge, hides disabled Delete / + Add / Edit / Remove buttons.
	if !tt.HasText("Default") {
		t.Fatalf("expected Default preset badge on built-in profile")
	}
	for _, hiddenBtn := range []string{"Delete", "+ Add", "Edit", "Remove"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, hiddenBtn); ok {
			t.Errorf("built-in preset should not render cluttered disabled button %q", hiddenBtn)
		}
	}
	for _, keptBtn := range []string{"Duplicate…", "Import…", "Export…"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, keptBtn); !ok {
			t.Errorf("expected profile action button %q to be present", keptBtn)
		}
	}

	// 3. Individual tactile keycaps replace raw "Meta+Shift+o" strings in normal mode.
	if tt.HasText("Meta+Shift+o") || tt.HasText("Meta+o") {
		t.Fatalf("expected raw mpv chord strings to be replaced by individual keycap chips in normal mode")
	}
	if runtime.GOOS == "darwin" {
		if !tt.HasText("⌘") || !tt.HasText("⇧") || !tt.HasText("O") {
			t.Fatalf("expected macOS tactile keycaps ⌘, ⇧, O to render, texts=%v", tt.Texts())
		}
	} else {
		if !tt.HasText("Ctrl") || !tt.HasText("Shift") || !tt.HasText("O") {
			t.Fatalf("expected non-macOS tactile keycaps Ctrl, Shift, O to render, texts=%v", tt.Texts())
		}
	}

	// 4. Tall balanced list height fills the tall window cleanly (380-420 DIP).
	tableRect, ok := tt.Find("Key Bindings Table")
	if !ok {
		t.Fatal("Key Bindings Table not found")
	}
	if tableRect.H < 340 || tableRect.H > 425 {
		t.Fatalf("Key Bindings Table height on 820px window = %.1f DIP, want in [340, 425]", tableRect.H)
	}

	// 5. Live filtered count pill tracks filter query and empty state renders cleanly.
	totalCount := len(w.KeyBindings().Mappings())
	if !tt.HasText(strconv.Itoa(totalCount)) {
		t.Fatalf("expected total shortcut count %d in live count pill", totalCount)
	}
	w.KeyBindings().filterQuery.Set("Open URL")
	tt.Frame()
	if !tt.HasText("1") || !tt.HasText("Open URL") {
		t.Fatalf("expected filtered count 1 and Open URL row, texts=%v", tt.Texts())
	}
	w.KeyBindings().filterQuery.Set("zzzz-no-such-shortcut")
	tt.Frame()
	if !tt.HasText("No matching items") {
		t.Fatalf("expected empty filter state 'No matching items', texts=%v", tt.Texts())
	}
	w.KeyBindings().filterQuery.Set("")
	tt.Frame()

	// 6. Toggling "Display raw mpv values" shows raw mpv commands AND raw key alongside keycaps.
	if err := tt.Click("Display raw mpv values"); err != nil {
		t.Fatalf("click Display raw mpv values: %v", err)
	}
	tt.Frame()
	if !tt.HasText("#@beeplayer open-file") {
		t.Fatalf("expected raw mpv command '#@beeplayer open-file' when raw mode is ON, texts=%v", tt.Texts())
	}
	if runtime.GOOS == "darwin" && !tt.HasText("Meta+o") {
		t.Fatalf("expected raw key token 'Meta+o' alongside keycaps when raw mode is ON")
	}
	if err := tt.Click("Display raw mpv values"); err != nil {
		t.Fatalf("toggle Display raw mpv values off: %v", err)
	}
	tt.Frame()

	// 7. Custom profile reveals Delete, + Add, Edit, Remove and flags conflicting rows inline.
	if err := w.KeyBindings().DuplicateProfile("Studio Custom"); err != nil {
		t.Fatalf("DuplicateProfile: %v", err)
	}
	if err := w.KeyBindings().AddBinding("Meta+k", "cycle pause", false); err != nil {
		t.Fatalf("AddBinding 1: %v", err)
	}
	if err := w.KeyBindings().AddBinding("Cmd+k", "seek 5", false); err != nil {
		t.Fatalf("AddBinding 2: %v", err)
	}
	tt.Frame()
	for _, customBtn := range []string{"Delete", "+ Add", "Edit", "Remove"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, customBtn); !ok {
			t.Errorf("custom profile should render button %q", customBtn)
		}
	}
	if !tt.HasText("Conflicts") {
		t.Fatalf("expected Conflicts summary banner on conflicting custom profile")
	}
	w.KeyBindings().filterQuery.Set("Meta+k")
	tt.Frame()
	if !tt.HasText("Conflict") {
		t.Fatalf("expected inline Conflict badge on conflicting row")
	}

	assertReactiveClean(t, tt)
}

func TestSettingsKeybindPreviewDump(t *testing.T) {
	dumpDir := os.Getenv("BEEPLAYER_DUMP_KEYBIND_PREVIEW_DIR")
	if dumpDir == "" {
		t.Skip("set BEEPLAYER_DUMP_KEYBIND_PREVIEW_DIR to render visual preview PNGs")
	}
	if err := os.MkdirAll(dumpDir, 0o755); err != nil {
		t.Fatal(err)
	}

	scenarios := []struct {
		name      string
		locale    string
		theme     config.Theme
		w, h      float32
		custom    bool
		rawMode   bool
		conflicts bool
	}{
		{"zh_light_tall", "zh-Hans", config.ThemeLight, 880, 860, false, false, false},
		{"zh_dark_tall", "zh-Hans", config.ThemeDark, 880, 860, false, false, false},
		{"en_light_tall", "en", config.ThemeLight, 880, 860, false, false, false},
		{"en_dark_compact", "en", config.ThemeDark, 880, 660, false, false, false},
		{"zh_light_custom_conflict", "zh-Hans", config.ThemeLight, 880, 860, true, false, true},
		{"en_dark_raw_mode", "en", config.ThemeDark, 880, 860, false, true, false},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg, err := config.OpenStore("")
			if err != nil {
				t.Fatal(err)
			}
			_ = cfg.Set(config.KeyThemeMaterial, sc.theme)
			_ = cfg.Set(config.KeyDisplayKeyBindingRawValues, sc.rawMode)
			w := New(SettingsDeps{
				Config:      cfg,
				Keybinds:    keybind.NewManager(dir),
				KeybindsDir: dir,
			})
			if sc.custom {
				_ = w.KeyBindings().DuplicateProfile("自定义方案")
				if sc.conflicts {
					_ = w.KeyBindings().AddBinding("Meta+o", "seek 10", false)
				}
			}
			w.SelectPage(PageKeyBindings)

			tt := ui.NewTester(w.View(), sc.w, sc.h)
			defer tt.Close()
			tt.SetScale(2)
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
			tt.SetLocale(sc.locale)
			tt.Frame()
			tt.Advance(250 * time.Millisecond)
			tt.Frame()

			img := tt.Image()
			if img == nil {
				t.Fatal("rendered image is nil")
			}
			out := filepath.Join(dumpDir, sc.name+".png")
			f, err := os.Create(out)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, img); err != nil {
				t.Fatal(err)
			}
		})
	}
}
