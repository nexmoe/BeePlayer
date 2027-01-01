package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/compat"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestPreferences(t *testing.T) {
	t.Run("user changes a preference and sees it restored after reopening", func(t *testing.T) {
		// Given an empty preferences file location and a UI observing volume.
		path := filepath.Join(t.TempDir(), "nested", "preferences.json")
		store, err := OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		signal, stopSignal := Signal[int](store, KeyMaxVolume)
		defer stopSignal()
		var received []int
		stop := store.Subscribe(KeyMaxVolume, func(_ Key, _ any) {
			received = append(received, store.Int(KeyMaxVolume))
		})
		defer stop()
		if signal.Get() != 100 || store.String(KeyOnlineSubProvider) != ":opensubtitles" ||
			Theme(store.Int(KeyThemeMaterial)) != ThemeDark || len(Defaults()) < 170 {
			t.Fatal("Player defaults were not loaded")
		}
		// When the volume and typed preferences change.
		for key, value := range map[Key]any{KeyMaxVolume: 125, KeyThemeMaterial: ThemeLight,
			KeyControlBarPositionHorizontal: 0.75, KeyWatchProperties: []string{"pause"}, KeyCompactUI: true} {
			if err := store.Set(key, value); err != nil {
				t.Fatal(err)
			}
		}
		// Then the signal and the new instance see the saved values.
		reopened, err := OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		if signal.Get() != 125 || reopened.Int(KeyMaxVolume) != 125 ||
			!reopened.Bool(KeyCompactUI) || reopened.Float(KeyControlBarPositionHorizontal) != 0.75 ||
			!reflect.DeepEqual(reopened.Strings(KeyWatchProperties), []string{"pause"}) {
			t.Fatal("changes were lost")
		}
		var theme Theme
		if err := reopened.JSON(KeyThemeMaterial, &theme); err != nil || theme != ThemeLight {
			t.Fatalf("theme = %v, %v", theme, err)
		}
		if err := store.ResetDefaults(); err != nil {
			t.Fatal(err)
		}
		if signal.Get() != 100 || !reflect.DeepEqual(received, []int{125, 100}) {
			t.Fatalf("notifications = %v, signal = %d", received, signal.Get())
		}
	})
	t.Run("user keeps their current settings when saving fails", func(t *testing.T) {
		// Given the preferences directory becomes unwritable because a file occupies its path.
		dir := filepath.Join(t.TempDir(), "settings")
		store, err := OpenStore(filepath.Join(dir, "prefs.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir, nil, 0600); err != nil {
			t.Fatal(err)
		}
		// When a change cannot be persisted.
		if err := store.Set(KeyMaxVolume, 42); err == nil {
			t.Fatal("expected save error")
		}
		// Then the previous value remains visible.
		if got := store.Int(KeyMaxVolume); got != 100 {
			t.Fatalf("volume = %d", got)
		}
	})
}

func TestOnlineSubtitleSourcesPreserveSavedChoices(t *testing.T) {
	file := filepath.Join(t.TempDir(), "preferences.json")
	cfg, err := OpenStore(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(OnlineSubtitleProviderIDs(cfg)) < 2 {
		t.Fatal("a new profile should enable multiple online subtitle sources")
	}
	if err := cfg.Set(KeyOnlineSubProvider, ":assrt"); err != nil {
		t.Fatal(err)
	}
	if got := OnlineSubtitleProviderIDs(cfg); !slices.Equal(got, []string{":assrt"}) {
		t.Fatalf("saved single-source choice was lost: %v", got)
	}
	if err := cfg.Set(KeyOnlineSubProviders, []string{}); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenStore(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := OnlineSubtitleProviderIDs(reopened); len(got) != 0 {
		t.Fatalf("explicitly disabling all sources was lost on reopen: %v", got)
	}
}

func TestAutomaticUpdateDefaultsForExistingPreferences(t *testing.T) {
	file := filepath.Join(t.TempDir(), "preferences.json")
	if err := os.WriteFile(file, []byte(`{"receiveBetaUpdate":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := OpenStore(file)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Bool(KeyAutoCheckUpdates) || !cfg.Bool(KeyAutoDownloadUpdates) || cfg.Int(KeyAutoUpdateIntervalHours) != 24 {
		t.Fatal("existing preferences must inherit automatic updates and the daily interval")
	}
	if _, ok := Defaults()["receiveBetaUpdate"]; ok {
		t.Fatal("deprecated receiveBetaUpdate preference still has a registered default")
	}
}

func TestRenamedPreferencesMigration(t *testing.T) {
	file := filepath.Join(t.TempDir(), "preferences.json")
	old := map[Key]any{
		compat.LegacySubtitlePreference: compat.LegacyNamespace,
		compat.LegacyPluginToggle:       true,
		KeyCurrentInputConfigName:       compat.LegacyDefaultProfile,
	}
	if err := writeJSON(file, old); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		cfg, err := OpenStore(file)
		if err != nil {
			t.Fatal(err)
		}
		if mode := cfg.Int(KeySubtitleMatching); mode != int(SubtitleMatchingBeePlayer) {
			t.Fatalf("subtitle matching = %d", mode)
		}
		if profile := cfg.String(KeyCurrentInputConfigName); profile != "BeePlayer Default" {
			t.Fatalf("profile = %q", profile)
		}
		if cfg.HasOverride(compat.LegacySubtitlePreference) || cfg.HasOverride(compat.LegacyPluginToggle) {
			t.Fatal("retired keys remain after migration")
		}
	}
}

func TestLegacyMouseClickDefaultsMigration(t *testing.T) {
	t.Run("migrates legacy polluted single=hideOSC double=pause defaults", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "preferences.json")
		if err := os.WriteFile(file, []byte(`{"singleClickAction":3,"doubleClickAction":2,"rightClickAction":7}`), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := OpenStore(file)
		if err != nil {
			t.Fatal(err)
		}
		if got := MouseClickAction(cfg.Int(KeySingleClickAction)); got != MouseClickActionPause {
			t.Fatalf("singleClickAction = %v, want %v", got, MouseClickActionPause)
		}
		if got := MouseClickAction(cfg.Int(KeyDoubleClickAction)); got != MouseClickActionFullscreen {
			t.Fatalf("doubleClickAction = %v, want %v", got, MouseClickActionFullscreen)
		}
		if cfg.HasOverride(KeySingleClickAction) || cfg.HasOverride(KeyDoubleClickAction) {
			t.Fatal("migrated legacy click defaults should no longer be stored as overrides")
		}
	})

	t.Run("preserves explicit user override to single=hideOSC double=pause after migration", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "preferences.json")
		cfg, err := OpenStore(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.Set(KeySingleClickAction, MouseClickActionHideOSC); err != nil {
			t.Fatal(err)
		}
		if err := cfg.Set(KeyDoubleClickAction, MouseClickActionPause); err != nil {
			t.Fatal(err)
		}
		reopened, err := OpenStore(file)
		if err != nil {
			t.Fatal(err)
		}
		if got := MouseClickAction(reopened.Int(KeySingleClickAction)); got != MouseClickActionHideOSC {
			t.Fatalf("reopened singleClickAction = %v, want %v", got, MouseClickActionHideOSC)
		}
		if got := MouseClickAction(reopened.Int(KeyDoubleClickAction)); got != MouseClickActionPause {
			t.Fatalf("reopened doubleClickAction = %v, want %v", got, MouseClickActionPause)
		}
	})
}

func TestLegacyScreenshotTemplateDefaultMigration(t *testing.T) {
	t.Run("default screenshot template includes beeplayer.org", func(t *testing.T) {
		cfg, err := OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.String(KeyScreenshotTemplate); got != "beeplayer.org-%F-%n" {
			t.Fatalf("default screenshot template = %q, want %q", got, "beeplayer.org-%F-%n")
		}
	})

	t.Run("migrates legacy %F-%n screenshot template override without clobbering v1 click overrides", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "preferences.json")
		if err := os.WriteFile(file, []byte(`{"_preferencesSchemaVersion":1,"singleClickAction":3,"doubleClickAction":2,"screenShotTemplate":"%F-%n"}`), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := OpenStore(file)
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.String(KeyScreenshotTemplate); got != DefaultScreenshotTemplate {
			t.Fatalf("migrated screenshot template = %q, want %q", got, DefaultScreenshotTemplate)
		}
		if cfg.HasOverride(KeyScreenshotTemplate) {
			t.Fatal("migrated legacy screenshot template should no longer be stored as an override")
		}
		if got := MouseClickAction(cfg.Int(KeySingleClickAction)); got != MouseClickActionHideOSC {
			t.Fatalf("v1 singleClickAction = %v, want %v", got, MouseClickActionHideOSC)
		}
		if got := MouseClickAction(cfg.Int(KeyDoubleClickAction)); got != MouseClickActionPause {
			t.Fatalf("v1 doubleClickAction = %v, want %v", got, MouseClickActionPause)
		}
	})

	t.Run("preserves custom templates and explicit overrides back to %F-%n", func(t *testing.T) {
		customFile := filepath.Join(t.TempDir(), "custom.json")
		if err := os.WriteFile(customFile, []byte(`{"screenShotTemplate":"%F-%t"}`), 0600); err != nil {
			t.Fatal(err)
		}
		customCfg, err := OpenStore(customFile)
		if err != nil {
			t.Fatal(err)
		}
		if got := customCfg.String(KeyScreenshotTemplate); got != "%F-%t" {
			t.Fatalf("custom screenshot template = %q, want %%F-%%t", got)
		}

		explicitFile := filepath.Join(t.TempDir(), "explicit.json")
		cfg, err := OpenStore(explicitFile)
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.Set(KeyScreenshotTemplate, "%F-%n"); err != nil {
			t.Fatal(err)
		}
		reopened, err := OpenStore(explicitFile)
		if err != nil {
			t.Fatal(err)
		}
		if got := reopened.String(KeyScreenshotTemplate); got != "%F-%n" {
			t.Fatalf("reopened screenshot template = %q, want %%F-%%n", got)
		}
	})
}

func TestHistoryFiltersAndSecrets(t *testing.T) {
	t.Run("user replays a file and sees one updated entry in history", func(t *testing.T) {
		// Given a saved playback record.
		path := filepath.Join(t.TempDir(), "history.json")
		history, err := OpenHistoryStore(path)
		if err != nil {
			t.Fatal(err)
		}
		entry := model.HistoryEntry{URL: "/media/episode.mkv", Name: "Episode", Date: time.Date(2025, 3, 8, 0, 0, 0, 0, time.UTC)}
		if err := history.Add(entry); err != nil {
			t.Fatal(err)
		}
		// When the same file is replayed and history is reopened.
		entry.Progress = 5 * time.Minute
		if err := history.Add(entry); err != nil {
			t.Fatal(err)
		}
		history.SetEnabled(false)
		if err := history.Add(model.HistoryEntry{URL: "/media/other.mkv"}); err != nil {
			t.Fatal(err)
		}
		history, err = OpenHistoryStore(path)
		if err != nil {
			t.Fatal(err)
		}
		// Then only the updated entry is available to search and group.
		list := history.Search("EPISODE")
		if len(history.Entries()) != 1 || len(list) != 1 || list[0].Progress != 5*time.Minute {
			t.Fatalf("history = %+v", history.Entries())
		}
		if len(history.GroupByDate(time.UTC)["2025-03-08"]) != 1 || len(history.GroupByFolder()[filepath.FromSlash("/media")]) != 1 {
			t.Fatal("grouping lost the entry")
		}
		if err := history.Remove(entry.URL); err != nil || len(history.Entries()) != 0 {
			t.Fatalf("remove: %v", err)
		}
		if err := history.Clear(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("user saves and reloads a custom filter and can keep credentials in memory", func(t *testing.T) {
		// Given a crop preset and a headless secrets store.
		path := filepath.Join(t.TempDir(), "filters.json")
		store, err := OpenFilterStore(path)
		if err != nil {
			t.Fatal(err)
		}
		filter, err := FilterPresets(VideoFilters)[0].Build(map[string]string{"w": "1920", "h": "800"})
		if err != nil || filter.StringFormat() != "crop=1920:800" {
			t.Fatalf("crop = %+v, %v", filter, err)
		}
		secrets := NewMemorySecretsStore()
		// When the user saves and reloads their filter and sets a token.
		saved := []model.SavedFilter{{Name: "Cinema", FilterString: filter.StringFormat(), IsEnabled: true}}
		if err := store.Set(VideoFilters, saved); err != nil {
			t.Fatal(err)
		}
		store, err = OpenFilterStore(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := secrets.Set("subtitle-token", []byte("headless")); err != nil {
			t.Fatal(err)
		}
		// Then the filter survives and the credential can be retrieved and deleted.
		got, err := store.List(VideoFilters)
		if err != nil || !reflect.DeepEqual(got, saved) {
			t.Fatalf("filters = %+v, %v", got, err)
		}
		token, err := secrets.Get("subtitle-token")
		if err != nil || string(token) != "headless" {
			t.Fatalf("credential retrieval: %v", err)
		}
		if err := secrets.Delete("subtitle-token"); err != nil {
			t.Fatal(err)
		}
		if _, err := secrets.Get("subtitle-token"); !errors.Is(err, mygo.ErrSecretNotFound) {
			t.Fatalf("deleted credential: %v", err)
		}
	})
}

func TestPreferenceContracts(t *testing.T) {
	t.Run("user can import named enum preferences and export numeric values", func(t *testing.T) {
		// Given a mixture of serialized enum names and raw values.
		cases := []struct {
			input string
			value interface {
				String() string
				Label() string
			}
			json, code string
		}{
			{`2`, new(ArrowButtonAction), "2", "seek"},
			{`"System"`, new(Theme), "4", "system"},
			{`"minimal"`, new(OSCPosition), "3", "minimal"},
			{`"exact"`, new(SeekOption), "1", "exact"},
			{`5`, new(MouseClickAction), "5", "abLoop"},
			{`"contextMenu"`, new(MouseClickAction), "7", "contextMenu"},
			{`"playbackSpeed"`, new(ScrollAction), "4", "playbackSpeed"},
			{`"windowSize"`, new(PinchAction), "0", "windowSize"},
			{`"beeplayer"`, new(SubtitleMatching), "2", "beeplayer"},
			{`"` + compat.LegacyNamespace + `"`, new(SubtitleMatching), "2", "beeplayer"},
			{`"fuzzy"`, new(AutoLoadAction), "2", "fuzzy"},
			{`"no"`, new(SubOverrideLevel), "4", "no"},
			{`"opaque-box"`, new(SubBorderStyle), "3", "opaque-box"},
			{`"right"`, new(SubAlignX), "2", "right"},
			{`"bottom"`, new(SubAlignY), "2", "bottom"},
			{`"tcp"`, new(RTSPTransportation), "1", "tcp"},
			{`"webp"`, new(ScreenshotFormat), "3", "webp"},
			{`"auto-copy"`, new(HardwareDecoderOption), "2", "auto-copy"},
			{`"bt.2390"`, new(ToneMappingAlgorithmOption), "5", "bt.2390"},
			{`"never"`, new(ResizeWindowTiming), "2", "never"},
			{`"1.5"`, new(ResizeWindowOption), "3", "1.5"},
			{`"minimize"`, new(WindowBehaviorWhenPip), "2", "minimize"},
			{`"liveText"`, new(ToolBarButton), "8", "liveText"},
			{`"album"`, new(ReplayGainOption), "2", "album"},
			{`"yes"`, new(GaplessAudioOption), "2", "yes"},
			{`"file"`, new(DefaultRepeatMode), "1", "file"},
		}
		for _, test := range cases {
			// When a value is loaded and written back.
			if err := json.Unmarshal([]byte(test.input), test.value); err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(test.value)
			// Then its serialized value and displayed name are stable.
			if err != nil || string(data) != test.json || test.value.String() != test.code || test.value.Label() == "" {
				t.Fatalf("%T: got %s, %q, %v", test.value, data, test.value, err)
			}
		}
		var theme Theme
		if err := json.Unmarshal([]byte(`1`), &theme); err == nil {
			t.Fatal("deprecated theme ID was accepted")
		}
		if err := json.Unmarshal([]byte(`"bad"`), &theme); err == nil {
			t.Fatal("unknown theme name was accepted")
		}
		if got := Theme(1).Label(); got != "Unknown (1)" {
			t.Fatalf("legacy theme label = %s", got)
		}
		if LiquidGlassOptionSidebar.Key() != "useLiquidGlassSidebar" || LiquidGlassOptionOSC.Label() != "Playback Controls" {
			t.Fatal("Liquid Glass controls were mapped incorrectly")
		}
	})
	t.Run("user edits preferences from several consumers while an observer reacts", func(t *testing.T) {
		// Given an observer which saves another preference and a UI observing a list.
		path := filepath.Join(t.TempDir(), "prefs.json")
		store, err := OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		stop := store.Subscribe(KeyMaxVolume, func(_ Key, value any) {
			if value == json.Number("120") {
				if err := store.Set(KeyCompactUI, true); err != nil {
					t.Error(err)
				}
			}
		})
		defer stop()
		var updates []func()
		signal, stopUI := SignalFunc(store, KeyWatchProperties, slices.Equal[[]string], func(fn func()) { updates = append(updates, fn) })
		defer stopUI()
		// When writers commit concurrently and the UI applies a dispatched update.
		var writers sync.WaitGroup
		for key, value := range map[Key]any{KeyMaxVolume: 120, KeyWatchProperties: []string{"pause", "time-pos"}, KeyThumbnailWidth: 160} {
			writers.Go(func() {
				if err := store.Set(key, value); err != nil {
					t.Error(err)
				}
			})
		}
		writers.Wait()
		for _, update := range updates {
			update()
		}
		// Then all successful edits and the follow-up edit persist in the same JSON file.
		read, err := OpenStore(path)
		if err != nil || read.Int(KeyMaxVolume) != 120 || !read.Bool(KeyCompactUI) ||
			read.Int(KeyThumbnailWidth) != 160 || !reflect.DeepEqual(signal.Get(), []string{"pause", "time-pos"}) {
			t.Fatalf("updates were lost: %v", err)
		}
		before := len(updates)
		if err := store.Set(KeyWatchProperties, []string{"pause", "time-pos"}); err != nil || len(updates) != before {
			t.Fatalf("an unchanged list notified the subscriber: %v", err)
		}
		stopUI()
		if err := store.Set(KeyWatchProperties, nil); err != nil || len(updates) != before {
			t.Fatalf("a disposed signal received an update: %v", err)
		}
	})
	t.Run("user sees readable filter defaults and validation errors", func(t *testing.T) {
		// Given the built-in video and audio presets.
		expected := map[string]string{
			"crop": "crop", "expand": "expand=::::0:1", "sharpen": "lavfi=[unsharp=5:5:0:5:5:0]",
			"blur": "lavfi=[unsharp=5:5:-1:5:5:-1]", "delogo": "lavfi=[delogo=x=1:y=1:w=1:h=1]",
			"negative": "lavfi=[lutrgb=r=negval:g=negval:b=negval]", "vflip": "vflip", "hflip": "hflip",
			"lut3d":      "lavfi=[lut3d=file=''\\''look.cube'\\''':interp=nearest]",
			"custom_mpv": "format=yuv420p", "custom_ffmpeg": "lavfi=[format=yuv420p]",
			"dynaudnorm": "lavfi=[dynaudnorm]",
		}
		values := map[string]map[string]string{
			"blur": {"amount": "1"}, "lut3d": {"file": "look.cube"},
			"custom_mpv":    {"name": "format", "string": "yuv420p"},
			"custom_ffmpeg": {"name": "format", "string": "yuv420p"},
			"equalizer":     {"1000": "-2.5"},
		}
		// When the user selects a preset, edits arguments, or enters an invalid value.
		for _, kind := range []FilterKind{VideoFilters, AudioFilters} {
			for _, preset := range FilterPresets(kind) {
				filter, err := preset.Build(values[preset.ID])
				if err != nil {
					t.Fatalf("%s: %v", preset.ID, err)
				}
				// Then each preset produces mpv syntax and invalid values are rejected.
				if preset.ID == "equalizer" {
					graph := filter.StringFormat()
					if strings.Count(graph, "equalizer=f=") != 10 || !strings.Contains(graph, "f=1000:t=o:w=1:g=-2.5") {
						t.Fatal(graph)
					}
				} else if got := filter.StringFormat(); got != expected[preset.ID] {
					t.Fatalf("%s: %s", preset.ID, got)
				}
				if _, err := preset.Build(map[string]string{"unexpected": "x"}); err == nil {
					t.Fatalf("unknown %s parameter was accepted", preset.ID)
				}
			}
		}
		if _, err := FilterPresets(VideoFilters)[2].Build(map[string]string{"msize": "4"}); err == nil {
			t.Fatal("an even sharpen matrix was accepted")
		}
		lut, err := FilterPresets(VideoFilters)[8].Build(map[string]string{"file": `C:\looks\warm [HDR].cube`})
		if err != nil {
			t.Fatal(err)
		}
		quoted, ok := strings.CutPrefix(lut.RawParamStr, "%")
		length, graph, matched := strings.Cut(quoted, "%")
		if !ok || !matched || length != strconv.Itoa(len(graph)) || !strings.Contains(graph, `C:\looks\warm [HDR].cube`) {
			t.Fatalf("LUT path quoting: %q", lut.RawParamStr)
		}
	})
}

func TestLocalizedEnumsAndFilterPresets(t *testing.T) {
	cases := []struct {
		locale    string
		themeDark string
		cropLabel string
	}{
		{"en", "Dark", "Crop"},
		{"zh-Hans", "深色", "裁剪"},
		{"ja", "ダーク", "切り抜き"},
		{"ko", "다크", "자르기"},
	}

	for _, tc := range cases {
		t.Run(tc.locale, func(t *testing.T) {
			t.Setenv("MYGO_LOCALE", tc.locale)
			if got := ThemeDark.Label(); got != tc.themeDark {
				t.Errorf("ThemeDark.Label() = %q, want %q", got, tc.themeDark)
			}
			presets := FilterPresets(VideoFilters)
			if len(presets) == 0 || presets[0].ID != "crop" || presets[0].Label != tc.cropLabel {
				t.Errorf("FilterPresets(VideoFilters)[0] = %+v, want label %q", presets[0], tc.cropLabel)
			}
		})
	}
}
