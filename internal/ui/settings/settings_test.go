package settings

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/kubai"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

type stubExtras struct {
	platform.PlatformExtras
	liveText    bool
	forceTouch  bool
	defaultExts []string
}

func (s *stubExtras) SupportsLiveText() bool               { return s.liveText }
func (s *stubExtras) SupportsForceTouch() bool             { return s.forceTouch }
func (s *stubExtras) SetAsDefaultPlayer(exts []string) error {
	s.defaultExts = append([]string(nil), exts...)
	return nil
}

func TestAll11PagesPresentAndSearchable(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{
		Config: cfg,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: true, forceTouch: true},
	})

	pages := w.Pages()
	if len(pages) != 11 {
		t.Fatalf("expected 11 settings pages, got %d", len(pages))
	}
	wantIDs := []string{
		PageGeneral, PageUI, PageVideo, PageAudio, PageSubtitles,
		PageNetwork, PageControl, PageKeyBindings, PageAdvanced, PagePlugin, PageUtilities,
	}
	for i, id := range wantIDs {
		if pages[i].ID != id {
			t.Errorf("page[%d].ID = %q, want %q", i, pages[i].ID, id)
		}
	}

	// Verify real-time full-text search hits every single one of the 11 pages.
	queries := []struct {
		query  string
		pageID string
	}{
		{"screenshot", PageGeneral},
		{"remaining time", PageUI},
		{"tone mapping", PageVideo},
		{"live text", PageVideo},
		{"spdif", PageAudio},
		{"opensubtitles", PageSubtitles},
		{"yt-dlp", PageNetwork},
		{"pinch", PageControl},
		{"media keys", PageKeyBindings},
		{"mpv.conf", PageAdvanced},
		{"plugin store", PagePlugin},
		{"thumbnail cache", PageUtilities},
	}
	for _, tc := range queries {
		results := w.Search(tc.query)
		if len(results) == 0 {
			t.Errorf("Search(%q) returned 0 results", tc.query)
			continue
		}
		found := false
		for _, r := range results {
			if r.PageID == tc.pageID {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Search(%q) did not include page %q (got %+v)", tc.query, tc.pageID, results)
		}
	}

	if empty := w.Search("   "); len(empty) != 0 {
		t.Errorf("Search empty query returned %d entries, want 0", len(empty))
	}
}

func TestDeprecatedUIControlsRemoved(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{
		Config: cfg,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: true, forceTouch: true},
	})

	// Deprecated multi-OSC layout, toolbar customization, sidebar position, Liquid Glass, and compact toggles must be gone.
	for _, query := range []string{
		"liquid glass",
		"compact interface",
		"osc layout",
		"toolbar buttons",
		"sidebar position",
		"snap floating controller",
		"arrow button action",
		"legacy fullscreen",
		"dedicated gpu",
		"first mouse",
		"enable iina-compatible javascript plugin system",
	} {
		if res := w.Search(query); len(res) != 0 {
			t.Errorf("expected deprecated UI control query %q to return 0 results, got %+v", query, res)
		}
	}

	// Useful UI settings must remain searchable on PageUI.
	for _, query := range []string{
		"theme",
		"initial window size",
		"auto-resize",
		"unlock window aspect ratio",
		"auto-hide timeout",
		"remaining time",
		"osd text size",
		"thumbnail width",
		"picture in picture",
		"disable ui animations",
	} {
		res := w.Search(query)
		found := false
		for _, r := range res {
			if r.PageID == PageUI {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected useful UI setting query %q to match %q, got %+v", query, PageUI, res)
		}
	}
}

func TestLiveTextConditionalVisibility(t *testing.T) {
	wOff := New(SettingsDeps{
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: false},
	})
	if res := wOff.Search("Enable Live Text"); len(res) != 0 {
		t.Errorf("expected Live Text hidden when unsupported, got %+v", res)
	}

	wOn := New(SettingsDeps{
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: true},
	})
	if res := wOn.Search("Enable Live Text"); len(res) == 0 {
		t.Errorf("expected Live Text visible when supported")
	}
}

func TestKeyBindingsProfileCRUDAndConflicts(t *testing.T) {
	dir := t.TempDir()
	cfg, _ := config.OpenStore("")
	mgr := keybind.NewManager(dir)
	var changedProfiles []string

	w := New(SettingsDeps{
		Config:      cfg,
		Keybinds:    mgr,
		KeybindsDir: dir,
		OnKeybindsChanged: func(p string) {
			changedProfiles = append(changedProfiles, p)
		},
	})
	kb := w.KeyBindings()

	// All 4 built-in presets should be present.
	names := kb.Profiles()
	for _, want := range []string{keybind.IINADefault, keybind.MPVDefault, keybind.VLCDefault, keybind.MovistDefault} {
		found := false
		for _, n := range names {
			if n == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing built-in profile %q in %v", want, names)
		}
	}

	// Built-in profiles cannot be modified directly.
	if err := kb.AddBinding("Meta+x", "quit", false); err == nil {
		t.Fatalf("expected error editing built-in profile")
	}
	if err := kb.DeleteProfile(keybind.IINADefault); err == nil {
		t.Fatalf("expected error deleting built-in profile")
	}

	// Duplicate to custom profile.
	if err := kb.DuplicateProfile("My Custom"); err != nil {
		t.Fatalf("DuplicateProfile failed: %v", err)
	}
	if kb.ActiveProfile() != "My Custom" {
		t.Fatalf("ActiveProfile = %q, want My Custom", kb.ActiveProfile())
	}
	if cfg.String(config.KeyCurrentInputConfigName) != "My Custom" {
		t.Fatalf("config KeyCurrentInputConfigName = %q, want My Custom", cfg.String(config.KeyCurrentInputConfigName))
	}

	// Add two conflicting bindings on Meta+k and verify conflict detection + row badge state.
	if err := kb.AddBinding("Meta+k", "cycle pause", false); err != nil {
		t.Fatalf("AddBinding 1 failed: %v", err)
	}
	if err := kb.AddBinding("Cmd+k", "seek 5", false); err != nil {
		t.Fatalf("AddBinding 2 failed: %v", err)
	}
	confs := kb.Conflicts()
	foundConflict := false
	for _, c := range confs {
		if c.Key == "Meta+k" && len(c.Indices) >= 2 {
			foundConflict = true
			break
		}
	}
	if !foundConflict {
		t.Fatalf("expected conflict on Meta+k, got %+v", confs)
	}

	rows := kb.FilteredRows("Meta+k")
	conflictRows := 0
	for _, r := range rows {
		if r.Conflict {
			conflictRows++
		}
	}
	if conflictRows == 0 {
		t.Fatalf("expected FilteredRows to flag conflict rows")
	}

	// Update the second binding to a non-conflicting key and verify conflict resolves.
	lastIdx := len(kb.Mappings()) - 1
	if err := kb.UpdateBinding(lastIdx, "Meta+j", "seek 10", false); err != nil {
		t.Fatalf("UpdateBinding failed: %v", err)
	}
	for _, c := range kb.Conflicts() {
		if c.Key == "Meta+k" {
			t.Fatalf("expected Meta+k conflict to resolve after update")
		}
	}

	// Export and Import under another name.
	exportPath := filepath.Join(t.TempDir(), "exported.conf")
	if err := kb.ExportProfile(exportPath); err != nil {
		t.Fatalf("ExportProfile failed: %v", err)
	}
	if err := kb.ImportProfile("Imported Set", exportPath); err != nil {
		t.Fatalf("ImportProfile failed: %v", err)
	}
	if kb.ActiveProfile() != "Imported Set" {
		t.Fatalf("ActiveProfile = %q, want Imported Set", kb.ActiveProfile())
	}

	// Delete custom profile and verify fallback to IINA Default.
	if err := kb.DeleteProfile("Imported Set"); err != nil {
		t.Fatalf("DeleteProfile failed: %v", err)
	}
	if kb.ActiveProfile() != keybind.IINADefault {
		t.Fatalf("expected fallback to %q, got %q", keybind.IINADefault, kb.ActiveProfile())
	}
	if len(changedProfiles) == 0 {
		t.Fatalf("expected OnKeybindsChanged callback to fire")
	}
}

func TestLivePreferenceBindingsAndSmokeRenderAll11Pages(t *testing.T) {
	cfg, _ := config.OpenStore("")
	secrets := config.NewMemorySecretsStore()
	hist, _ := config.OpenHistoryStore("")
	kbDir := t.TempDir()
	thumbCache, err := ffmpeg.NewCacheManager(t.TempDir(), 50)
	if err != nil {
		t.Fatal(err)
	}
	subCacheDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(subCacheDir, "cached.srt"), []byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n"), 0o600)

	// Plugin store test server
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(rw).Encode([]plugin.StoreEntry{
			{Name: "Online Media", ID: "io.iina.ytdl", URL: "https://example.com/ytdl.iinaplgz", Description: "Play online videos"},
		})
	}))
	defer srv.Close()

	extras := &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: true, forceTouch: true}
	w := New(SettingsDeps{
		Config:      cfg,
		Secrets:     secrets,
		History:     hist,
		Keybinds:    keybind.NewManager(kbDir),
		KeybindsDir: kbDir,
		YTDLP:       &subtitle.YTDLPManager{ManagedByPlugin: true},
		PluginStore: &plugin.StoreClient{URL: srv.URL, Client: srv.Client()},
		ThumbCache:  thumbCache,
		SubCacheDir: subCacheDir,
		Extras:      extras,
	})

	// Fetch plugin store catalog directly
	entries, err := w.Plugins().FetchStore(context.Background())
	if err != nil || len(entries) != 1 || entries[0].ID != "io.iina.ytdl" {
		t.Fatalf("FetchStore got %+v, err=%v", entries, err)
	}

	tt := ui.NewTester(w.View(), 960, 680)
	t.Cleanup(tt.Close)

	// General page: toggle switch and verify config.Store updates live
	if !tt.HasText("Behavior") {
		t.Fatalf("expected General page Behavior section to render")
	}
	if err := tt.Click("Quit after all windows are closed"); err != nil {
		t.Fatalf("click Quit switch: %v", err)
	}
	if !cfg.Bool(config.KeyQuitWhenNoOpenedWindow) {
		t.Fatalf("expected KeyQuitWhenNoOpenedWindow to become true after switch click")
	}

	// UI page: verify deprecated controls are absent, scroll to On-Screen Controller, and toggle remaining time
	w.SelectPage(PageUI)
	tt.Frame()
	if !tt.HasText("Appearance") || !tt.HasText("Theme") {
		t.Fatalf("expected UI page Appearance and Theme to render")
	}
	for _, deprecated := range []string{"Liquid Glass", "Compact interface", "OSC Layout", "Toolbar Buttons", "Sidebar Position"} {
		if tt.HasText(deprecated) {
			t.Fatalf("did not expect deprecated UI setting %q to render", deprecated)
		}
	}
	tt.Scroll(ui.Point{X: 600, Y: 340}, 0, 500)
	tt.Frame()
	if err := tt.Click("Show remaining time instead of total duration"); err != nil {
		t.Fatalf("click Show remaining time: %v", err)
	}
	if !cfg.Bool(config.KeyShowRemainingTime) {
		t.Fatalf("expected KeyShowRemainingTime to become true after switch click")
	}

	// Network page: verify yt-dlp managed-by-plugin warning banner renders
	w.SelectPage(PageNetwork)
	tt.Frame()
	if !tt.HasText("Managed by Plugin") {
		t.Fatalf("expected Network page to show Managed by Plugin badge, texts=%v", tt.Texts())
	}

	// Smoke render every single remaining page
	for _, pid := range []string{PageVideo, PageAudio, PageSubtitles, PageControl, PageKeyBindings, PageAdvanced, PagePlugin, PageUtilities} {
		w.SelectPage(pid)
		tt.Frame()
		page := w.pagesByID[pid]
		if !tt.HasText(page.Title) {
			t.Errorf("page %q did not render title %q", pid, page.Title)
		}
	}

	// Utilities page: click Clear Subtitle Cache & Reset All Preferences
	if err := tt.Click("Clear Subtitle Cache"); err != nil {
		t.Fatalf("click Clear Subtitle Cache: %v", err)
	}
	if entries, _ := os.ReadDir(subCacheDir); len(entries) != 0 {
		t.Fatalf("expected subtitle cache dir to be emptied, found %d files", len(entries))
	}
	if err := tt.Click("Set as Default Player"); err != nil {
		t.Fatalf("click Set as Default Player: %v", err)
	}
	if len(extras.defaultExts) == 0 {
		t.Fatalf("expected SetAsDefaultPlayer to be called with extensions")
	}
	tt.Scroll(ui.Point{X: 600, Y: 340}, 0, 500)
	tt.Frame()
	if err := tt.Click("Reset All Preferences"); err != nil {
		t.Fatalf("click Reset All Preferences: %v", err)
	}
	if cfg.Bool(config.KeyQuitWhenNoOpenedWindow) {
		t.Fatalf("expected KeyQuitWhenNoOpenedWindow reset to false")
	}

	// Test real-time search UI overlay + jump
	w.searchQuery.Set("tone mapping")
	tt.Frame()
	if !tt.HasText("matching settings") {
		t.Fatalf("expected search results view to render")
	}
	w.searchQuery.Set("")
	tt.Frame()

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked signal reads:\n%s", strings.Join(u, "\n"))
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes:\n%s", strings.Join(ow, "\n"))
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("unexpected static effects:\n%s", strings.Join(se, "\n"))
	}
}

func TestUserPersistsAspectAndRawBindingPreferences(t *testing.T) {
	t.Run("user unlocks video aspect and displays raw key bindings", func(t *testing.T) {
		// Given persisted preferences and a headless Settings view.
		path := filepath.Join(t.TempDir(), "preferences.json")
		cfg, err := config.OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		w := New(SettingsDeps{Config: cfg})
		w.SelectPage(PageUI)
		tt := ui.NewTester(w.View(), 960, 680)
		defer tt.Close()
		// When the user scrolls to Window and clicks the aspect and raw display controls.
		tt.Scroll(ui.Point{X: 600, Y: 340}, 0, 260)
		tt.Frame()
		if err := tt.Click("Unlock window aspect ratio"); err != nil {
			t.Fatal(err)
		}
		w.SelectPage(PageKeyBindings)
		tt.Frame()
		if err := tt.Click("Display raw mpv values"); err != nil {
			t.Fatal(err)
		}
		// Then reloading preferences restores both choices and the runtime lock is off.
		reloaded, err := config.OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		if !reloaded.Bool(config.KeyDisplayKeyBindingRawValues) || !reloaded.Bool(config.KeyUnlockWindowAspectRatio) ||
			reloaded.Bool(config.KeyLockViewportToVideoSize) {
			t.Fatal("aspect lock or raw key binding preference did not persist")
		}
		if err := cfg.Set(config.KeyLockViewportToVideoSize, true); err != nil {
			t.Fatal(err)
		}
		if cfg.Bool(config.KeyUnlockWindowAspectRatio) {
			t.Fatal("relocking through the viewport preference left the unlock switch on")
		}
	})
	t.Run("user starts with a legacy unlock-only configuration", func(t *testing.T) {
		// Given a file written before the preferences were paired, When it loads,
		// Then the runtime viewport follows the existing choice.
		path := filepath.Join(t.TempDir(), "preferences.json")
		if err := os.WriteFile(path, []byte(`{"unlockWindowAspectRatio":true}`), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Bool(config.KeyLockViewportToVideoSize) {
			t.Fatal("legacy unlock setting did not turn off the viewport lock")
		}
	})
}

func TestSidebarFlatWithoutSecondarySubmenus(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{
		Config: cfg,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: true, forceTouch: true},
	})

	tt := ui.NewTester(w.View(), 960, 680)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30})
	tt.Frame()

	// Verify compact, calm right-pane top header aligned with macOS traffic lights
	// (no tall blank band, no redundant boxed icon badge).
	hdrBox, okHdr := tt.Find("Settings Header")
	if !okHdr {
		t.Fatal("Settings Header not found")
	}
	if hdrBox.Y > 0.5 || hdrBox.H < 48 || hdrBox.H > 52.5 {
		t.Fatalf("Settings Header bounds = %+v, want compact top header height in [48, 52] flush at Y=0", hdrBox)
	}

	wantCategories := []string{
		"General", "Interface", "Video", "Audio", "Subtitles",
		"Network", "Control", "Key Bindings", "Advanced", "Plugins", "Utilities",
	}

	// Verify across every single page that the left sidebar rail (x < 224) renders
	// ONLY the 11 flat top-level categories and zero secondary sub-section items.
	for _, page := range w.Pages() {
		w.SelectPage(page.ID)
		tt.Frame()

		var sidebarButtons []string
		for _, info := range tt.AccessAll() {
			if strings.HasPrefix(info.Name, "Jump to ") {
				t.Errorf("page %q rendered unexpected secondary submenu button %q", page.ID, info.Name)
			}
			if info.Role == ui.RoleButton && info.UnclippedBounds.X < 224 {
				sidebarButtons = append(sidebarButtons, info.Name)
			}
		}

		if len(sidebarButtons) != len(wantCategories) {
			t.Fatalf("page %q sidebar buttons = %v (len %d), want flat 11 categories %v",
				page.ID, sidebarButtons, len(sidebarButtons), wantCategories)
		}
		for i, want := range wantCategories {
			if sidebarButtons[i] != want {
				t.Errorf("page %q sidebar button[%d] = %q, want %q", page.ID, i, sidebarButtons[i], want)
			}
		}

		// Right-pane sections must still render normally for the active page.
		if len(page.Sections) > 0 && page.Sections[0].Title != "" && !tt.HasText(page.Sections[0].Title) {
			t.Errorf("page %q expected first right-pane section %q to render", page.ID, page.Sections[0].Title)
		}
	}

	// Verify search indexing and clicking a search result still jumps straight to the target page/section.
	w.searchQuery.Set("tone mapping")
	tt.Frame()
	results := w.Search("tone mapping")
	if len(results) == 0 {
		t.Fatalf("expected search results for 'tone mapping'")
	}
	target := results[0]
	if err := tt.Click(target.Title + " — " + target.PageTitle); err != nil {
		t.Fatalf("click search result %q: %v", target.Title, err)
	}
	tt.Frame()
	if got := w.selectedPage.Get(); got != target.PageID {
		t.Fatalf("after clicking search result, selectedPage = %q, want %q", got, target.PageID)
	}
	if got := w.selectedSec.Get(); got != sectionID(target.PageID, target.Section) {
		t.Fatalf("after clicking search result, selectedSec = %q, want %q", got, sectionID(target.PageID, target.Section))
	}
	if got := w.searchQuery.Get(); got != "" {
		t.Fatalf("after clicking search result, searchQuery = %q, want empty", got)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked signal reads:\n%s", strings.Join(u, "\n"))
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes:\n%s", strings.Join(ow, "\n"))
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("unexpected static effects:\n%s", strings.Join(se, "\n"))
	}
}

func TestKubaiIconsAndLightDarkThemes(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{
		Config: cfg,
		YTDLP:  &subtitle.YTDLPManager{ManagedByPlugin: true},
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: true, forceTouch: true},
	})

	// Verify every page icon and item icon resolves cleanly to genuine kubai / line icons.
	for _, p := range w.Pages() {
		spec, ok := pageIconSpecs[p.Icon]
		if !ok || spec.icon == nil {
			t.Fatalf("page %q icon %q missing from pageIconSpecs", p.ID, p.Icon)
		}
		ic := spec.icon()
		if ic == nil || ic.SVG(kubai.Options{Color: spec.color, Variant: kubai.Soft}, false) == nil {
			t.Fatalf("kubai icon for page %q (%q) failed to render SVG", p.ID, p.Icon)
		}
		var checkItems func([]*Item)
		checkItems = func(items []*Item) {
			for _, it := range items {
				if it == nil {
					continue
				}
				if it.Icon != "" {
					ctor, exists := lineIconCtors[it.Icon]
					if !exists || ctor == nil {
						t.Errorf("page %q item %q references unknown line icon %q", p.ID, it.Title, it.Icon)
					} else if ctor().SVG(line.Options{Color: kubaiLightColors.iconMuted, StrokeWidth: 1.65}, false) == nil {
						t.Errorf("line icon %q failed to render SVG", it.Icon)
					}
				}
				checkItems(it.Children)
			}
		}
		for _, sec := range p.Sections {
			checkItems(sec.Items)
		}
	}

	dumpDir := os.Getenv("BEEPLAYER_DUMP_SETTINGS_PREVIEW_DIR")
	if dumpDir != "" {
		_ = os.MkdirAll(dumpDir, 0o755)
	}

	for _, tc := range []struct {
		name  string
		theme config.Theme
	}{
		{"light", config.ThemeLight},
		{"dark", config.ThemeDark},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := cfg.Set(config.KeyThemeMaterial, tc.theme); err != nil {
				t.Fatal(err)
			}
			w.SelectPage(PageGeneral)
			tt := ui.NewTester(w.View(), 880, 660)
			defer tt.Close()
			tt.SetScale(2)
			tt.Frame()

			previewPages := map[string]bool{
				PageGeneral:     true,
				PageUI:          true,
				PageControl:     true,
				PageKeyBindings: true,
				PageNetwork:     true,
				PageUtilities:   true,
			}
			for _, p := range w.Pages() {
				w.SelectPage(p.ID)
				tt.Frame()
				tt.Advance(250 * time.Millisecond)
				tt.Frame()
				if !tt.HasText(p.Title) {
					t.Errorf("[%s] page %q did not render title %q", tc.name, p.ID, p.Title)
				}
				img := tt.Image()
				if img == nil || img.Bounds().Dx() == 0 || img.Bounds().Dy() == 0 {
					t.Fatalf("[%s] page %q rendered empty image", tc.name, p.ID)
				}
				if dumpDir != "" && previewPages[p.ID] {
					f, err := os.Create(filepath.Join(dumpDir, tc.name+"_"+p.ID+".png"))
					if err == nil {
						_ = png.Encode(f, img)
						_ = f.Close()
					}
				}
			}

			// Verify theme switching via SegmentedRow on Interface page
			w.SelectPage(PageUI)
			tt.Frame()
			targetLabel := "Light"
			wantTheme := config.ThemeLight
			if tc.theme == config.ThemeLight {
				targetLabel = "Dark"
				wantTheme = config.ThemeDark
			}
			if err := tt.Click(targetLabel); err != nil {
				t.Fatalf("[%s] click Theme segment %q: %v", tc.name, targetLabel, err)
			}
			tt.Frame()
			if got := config.Theme(cfg.Int(config.KeyThemeMaterial)); got != wantTheme {
				t.Errorf("[%s] Theme after clicking %q = %v, want %v", tc.name, targetLabel, got, wantTheme)
			}

			assertReactiveClean(t, tt)
		})
	}
}

func assertReactiveClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected untracked signal reads:\n%s", strings.Join(u, "\n"))
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected owned writes:\n%s", strings.Join(ow, "\n"))
	}
	if sw := tt.StoreWrites(); len(sw) > 0 {
		t.Errorf("unexpected store writes:\n%s", strings.Join(sw, "\n"))
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("unexpected static effects:\n%s", strings.Join(se, "\n"))
	}
}

func assertDIPNear(t *testing.T, name string, got, want, tol float32) {
	t.Helper()
	if math.Abs(float64(got-want)) > float64(tol) {
		t.Errorf("%s = %.2f DIP, want %.2f DIP (±%.2f)", name, got, want, tol)
	}
}

// firstInkX returns the leftmost painted DIP X coordinate inside rect whose pixel
// differs from bg by at least minDiff in any RGB channel.
func firstInkX(img image.Image, rect ui.Rect, scale float32, bg color.NRGBA, minDiff int) (float32, bool) {
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Floor(float64(rect.X*scale))))
	x1 := min(b.Max.X, int(math.Ceil(float64((rect.X+rect.W)*scale))))
	y0 := max(b.Min.Y, int(math.Floor(float64(rect.Y*scale))))
	y1 := min(b.Max.Y, int(math.Ceil(float64((rect.Y+rect.H)*scale))))
	absDiff := func(a, c uint8) int {
		if a > c {
			return int(a - c)
		}
		return int(c - a)
	}
	for px := x0; px < x1; px++ {
		for py := y0; py < y1; py++ {
			c := color.NRGBAModel.Convert(img.At(px, py)).(color.NRGBA)
			if absDiff(c.R, bg.R) >= minDiff || absDiff(c.G, bg.G) >= minDiff || absDiff(c.B, bg.B) >= minDiff {
				return float32(px) / scale, true
			}
		}
	}
	return 0, false
}

func TestSettingsPixelAlignment(t *testing.T) {
	const tol float32 = 0.5

	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set(config.KeyThemeMaterial, config.ThemeLight); err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{
		Config: cfg,
		YTDLP:  &subtitle.YTDLPManager{ManagedByPlugin: true},
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: true, forceTouch: true},
	})

	tt := ui.NewTester(w.View(), 960, 760)
	t.Cleanup(tt.Close)
	tt.SetScale(2)

	// Verify dynamic alignment across default macOS ControlsLeft=20, shifted ControlsLeft=22,
	// and fullscreen / non-macOS fallback (ControlsLeft=0 -> default 20).
	for _, tc := range []struct {
		name           string
		titleBar       ui.TitleBar
		wantOuterPadX  float32
	}{
		{
			name:          "macos_inset_20",
			titleBar:      ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20},
			wantOuterPadX: 20,
		},
		{
			name:          "macos_inset_22",
			titleBar:      ui.TitleBar{Height: 52, Left: 80, Bottom: 30, ControlsLeft: 22},
			wantOuterPadX: 22,
		},
		{
			name:          "fallback_default_20",
			titleBar:      ui.TitleBar{Height: 48, Left: 0, Bottom: 0, ControlsLeft: 0},
			wantOuterPadX: 20,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w.SelectPage(PageGeneral)
			w.searchQuery.Set("")
			tt.SetTitleBar(tc.titleBar)
			tt.Frame()

			// 1. Left Sidebar Outer Box Rail & Top Spacing:
			// Search box Left & Right == every category pill Left & Right == ControlsLeft,
			// and Top Y == max(tb.Bottom, 28) + settingsSidebarTopGap (20 DIP).
			searchRect, ok := tt.Find("Search Settings")
			if !ok {
				t.Fatal("Search Settings input not found")
			}
			assertDIPNear(t, "search.Left", searchRect.X, tc.wantOuterPadX, tol)
			wantSearchTop := max(tc.titleBar.Bottom, float32(28)) + settingsSidebarTopGap
			assertDIPNear(t, "search.Top", searchRect.Y, wantSearchTop, tol)
			searchRight := searchRect.X + searchRect.W
			wantRight := settingsSidebarWidth - 1 - tc.wantOuterPadX // 1px right border on sidebar
			assertDIPNear(t, "search.Right", searchRight, wantRight, tol)

			// 2. Left Sidebar Inner Icon & Label Rail: identical 10px inner left pad, 20x20 icon box, 10px gap.
			wantIconBoxX := tc.wantOuterPadX + settingsSidebarInnerPadX
			searchIconRect, ok := tt.Find("Settings Search Icon")
			if !ok {
				t.Fatal("Settings Search Icon not found")
			}
			assertDIPNear(t, "searchIcon.Left", searchIconRect.X, wantIconBoxX, tol)
			assertDIPNear(t, "searchIcon.Width", searchIconRect.W, settingsSidebarIconBoxSize, tol)

			wantLabelX := wantIconBoxX + settingsSidebarIconBoxSize + settingsSidebarIconGap
			for _, page := range w.Pages() {
				pillInfo, ok := tt.AccessByRole(ui.RoleButton, page.Title)
				if !ok {
					t.Fatalf("sidebar category button %q not found", page.Title)
				}
				pill := pillInfo.UnclippedBounds
				assertDIPNear(t, page.Title+" pill.Left", pill.X, searchRect.X, tol)
				assertDIPNear(t, page.Title+" pill.Right", pill.X+pill.W, searchRight, tol)

				iconRect, ok := tt.Find("Sidebar Icon " + page.ID)
				if !ok {
					t.Fatalf("Sidebar Icon %q not found", page.ID)
				}
				assertDIPNear(t, page.Title+" icon.Left", iconRect.X, searchIconRect.X, tol)
				assertDIPNear(t, page.Title+" icon.Width", iconRect.W, settingsSidebarIconBoxSize, tol)

				lblRect, ok := tt.Find("Sidebar Label " + page.ID)
				if !ok {
					t.Fatalf("Sidebar Label %q not found", page.ID)
				}
				assertDIPNear(t, page.Title+" label.Left", lblRect.X, wantLabelX, tol)
			}

			// 3. Right Content Pane Rails:
			// Card outer borders sit on the outer rail (sidebarWidth + 28 DIP).
			// Page Title, section headers, and card inner leading content/icon rail all align
			// on the exact same vertical inner rail (outer + 1 + 16 = sidebarWidth + 45 DIP).
			wantContentLeft := settingsSidebarWidth + settingsContentPadX
			wantInnerRailLeft := wantContentLeft + settingsCardInnerRailX
			pageTitleRect, ok := tt.Find("Settings Page Title")
			if !ok {
				t.Fatal("Settings Page Title not found")
			}
			assertDIPNear(t, "pageTitle.Left", pageTitleRect.X, wantInnerRailLeft, 0.01)

			secHeaderRect, ok := tt.Find("Behavior")
			if !ok {
				t.Fatal("Behavior section header not found")
			}
			assertDIPNear(t, "sectionHeader(Behavior).Left", secHeaderRect.X, wantInnerRailLeft, 0.01)
			assertDIPNear(t, "pageTitleVsBehavior.Left", pageTitleRect.X, secHeaderRect.X, 0.01)

			card0Rect, ok := tt.Find("Settings Card " + sectionID(PageGeneral, "Behavior") + " 0")
			if !ok {
				t.Fatal("Behavior card 0 not found")
			}
			card1Rect, ok := tt.Find("Settings Card " + sectionID(PageGeneral, "Behavior") + " 1")
			if !ok {
				t.Fatal("Behavior card 1 not found")
			}
			assertDIPNear(t, "card0.Left", card0Rect.X, wantContentLeft, tol)
			assertDIPNear(t, "card1.Left", card1Rect.X, wantContentLeft, tol)
			assertDIPNear(t, "card0.Right", card0Rect.X+card0Rect.W, 960-settingsContentPadX, tol)

			// 4. Right Content Pane Card Inner Icon, Title, Nested & Hairline Rail.
			wantIconX := wantInnerRailLeft                           // card border (1) + cardPadX (16)
			wantTitleX := wantContentLeft + 1 + settingsCardIconInset // card border (1) + 48
			for _, rowTitle := range []string{
				"At launch",
				"When media is opened",
				"Pause/resume when",
				"Allow multiple player windows",
				"Quit after all windows are closed",
				"Keep window open after playback finishes",
			} {
				iconRect, ok := tt.Find("Row Icon " + rowTitle)
				if !ok {
					t.Fatalf("Row Icon %q not found", rowTitle)
				}
				assertDIPNear(t, "rowIcon("+rowTitle+").Left", iconRect.X, wantIconX, tol)
				assertDIPNear(t, "rowIcon("+rowTitle+").Width", iconRect.W, settingsCardIconBoxSize, tol)

				titleRect, ok := tt.Find("Row Text " + rowTitle)
				if !ok {
					t.Fatalf("Row Text %q not found", rowTitle)
				}
				assertDIPNear(t, "rowTitle("+rowTitle+").Left", titleRect.X, wantTitleX, tol)
			}

			// 5. Painted-ink pixel verification on the 2x headless render for default ControlsLeft=20.
			if tc.name == "macos_inset_20" {
				img := tt.Image()
				if img == nil {
					t.Fatal("rendered image is nil")
				}
				whiteBG := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
				sidebarBG := color.NRGBA{R: 250, G: 250, B: 250, A: 255}

				// Sidebar outer left edge ink: Search box & active General pill both start at ControlsLeft (20).
				searchInkX, ok := firstInkX(img, ui.Rect{X: searchRect.X - 2, Y: searchRect.Y + 6, W: 20, H: searchRect.H - 12}, 2, sidebarBG, 6)
				if !ok {
					t.Fatal("Search box left edge ink not detected")
				}
				genPillInfo, _ := tt.AccessByRole(ui.RoleButton, "General")
				genPill := genPillInfo.UnclippedBounds
				pillInkX, ok := firstInkX(img, ui.Rect{X: genPill.X - 2, Y: genPill.Y + 6, W: 20, H: genPill.H - 12}, 2, sidebarBG, 6)
				if !ok {
					t.Fatal("General pill left edge ink not detected")
				}
				assertDIPNear(t, "painted.searchOuter.Left", searchInkX, tc.wantOuterPadX, 1.0)
				assertDIPNear(t, "painted.generalPillOuter.Left", pillInkX, tc.wantOuterPadX, 1.0)
				assertDIPNear(t, "painted.searchVsPillOuter", searchInkX, pillInkX, 0.5)

				// Right pane outer rail: card0 outer border sits at wantContentLeft (sidebarWidth + 28).
				cardBorderInkX, ok := firstInkX(img, ui.Rect{X: card0Rect.X - 2, Y: card0Rect.Y + 20, W: 10, H: 20}, 2, whiteBG, 12)
				if !ok {
					t.Fatal("card0 outer left border ink not detected")
				}
				assertDIPNear(t, "painted.card0OuterBorder.Left", cardBorderInkX, wantContentLeft, 1.0)

				// Right pane inner rail: General page title + Behavior section header + [AppWindow], [Play], [Pause] icons all align.
				genTitleInkX, ok := firstInkX(img, pageTitleRect, 2, whiteBG, 18)
				if !ok {
					t.Fatal("General page title ink not detected")
				}
				behInkX, ok := firstInkX(img, secHeaderRect, 2, whiteBG, 18)
				if !ok {
					t.Fatal("Behavior text ink not detected")
				}
				appIconRect, _ := tt.Find("Row Icon At launch")
				playIconRect, _ := tt.Find("Row Icon When media is opened")
				pauseIconRect, _ := tt.Find("Row Icon Pause/resume when")
				appInkX, ok := firstInkX(img, appIconRect, 2, whiteBG, 18)
				if !ok {
					t.Fatal("At launch icon ink not detected")
				}
				playInkX, ok := firstInkX(img, playIconRect, 2, whiteBG, 18)
				if !ok {
					t.Fatal("When media is opened icon ink not detected")
				}
				pauseInkX, ok := firstInkX(img, pauseIconRect, 2, whiteBG, 18)
				if !ok {
					t.Fatal("Pause/resume when icon ink not detected")
				}
				assertDIPNear(t, "painted.pageTitleVsBehavior", genTitleInkX, behInkX, 1.0)
				assertDIPNear(t, "painted.pageTitleVsAppWindow", genTitleInkX, appInkX, 1.0)
				assertDIPNear(t, "painted.pageTitleVsPause", genTitleInkX, pauseInkX, 1.5)
				assertDIPNear(t, "painted.BehaviorVsAppWindow", behInkX, appInkX, 1.0)
				assertDIPNear(t, "painted.BehaviorVsPause", behInkX, pauseInkX, 1.0)
				assertDIPNear(t, "painted.BehaviorVsPlay", behInkX, playInkX, 1.5)
			}

			// Nested rows (WithNested) AND every inset hairline between parent, nested children,
			// and sibling rows must align pixel-perfectly at 48px inside icon-column cards (0px delta).
			parentMultiRect, ok := tt.Find("Row Text Allow multiple player windows")
			if !ok {
				t.Fatal("Row Text Allow multiple player windows not found")
			}
			siblingQuitRect, ok := tt.Find("Row Text Quit after all windows are closed")
			if !ok {
				t.Fatal("Row Text Quit after all windows are closed not found")
			}
			assertDIPNear(t, "Allow multiple vs Quit", parentMultiRect.X, siblingQuitRect.X, 0.01)

			nestedAndSiblingTitles := []string{
				"Group media in playlist when opening multiple files at once",
				"Allow opening the same file in multiple windows",
				"Enable New Window shortcut",
				"Quit after all windows are closed",
				"Keep window open after playback finishes",
			}
			for _, rowTitle := range nestedAndSiblingTitles {
				textRect, ok := tt.Find("Row Text " + rowTitle)
				if !ok {
					t.Fatalf("Row Text %q not found", rowTitle)
				}
				assertDIPNear(t, "rowText("+rowTitle+").Left vs parent", textRect.X, parentMultiRect.X, 0.01)

				hlRect, ok := tt.Find("Hairline before " + rowTitle)
				if !ok {
					t.Fatalf("Hairline before %q not found", rowTitle)
				}
				assertDIPNear(t, "hairline("+rowTitle+").Left vs parent", hlRect.X, parentMultiRect.X, 0.01)
				assertDIPNear(t, "hairline("+rowTitle+").Right", hlRect.X+hlRect.W, 960-settingsContentPadX-1-settingsCardPadX, tol)
			}

			// ExpandableSection children and their inset hairlines must also align at 48px (0px delta).
			if err := tt.Click("When media is opened"); err != nil {
				t.Fatalf("expand When media is opened: %v", err)
			}
			tt.Frame()
			expChildRect, ok := tt.Find("Row Text Pause when media is opened")
			if !ok {
				t.Fatal("expanded child 'Pause when media is opened' not found")
			}
			assertDIPNear(t, "expandedChild.Left", expChildRect.X, wantTitleX, 0.01)
			expHairlineRect, ok := tt.Find("Hairline before Pause when media is opened")
			if !ok {
				t.Fatal("Hairline before Pause when media is opened not found")
			}
			assertDIPNear(t, "expandedHairline.Left", expHairlineRect.X, wantTitleX, 0.01)
			// Collapse back for next subtest.
			if err := tt.Click("When media is opened"); err != nil {
				t.Fatalf("collapse When media is opened: %v", err)
			}
			tt.Frame()

			// Search Results view: card aligns to 28px outer rail; count label aligns to inner rail (28 + 1 + 16).
			w.searchQuery.Set("tone mapping")
			tt.Frame()
			resCountRect, ok := tt.Find("Settings Search Results Count")
			if !ok {
				t.Fatal("Settings Search Results Count not found")
			}
			resCardRect, ok := tt.Find("Settings Search Results Card")
			if !ok {
				t.Fatal("Settings Search Results Card not found")
			}
			assertDIPNear(t, "searchResultsCount.Left", resCountRect.X, wantInnerRailLeft, tol)
			assertDIPNear(t, "searchResultsCard.Left", resCardRect.X, wantContentLeft, tol)
			assertDIPNear(t, "searchResultsCard.Right", resCardRect.X+resCardRect.W, 960-settingsContentPadX, tol)

			// Empty search state card must also share the exact same 28px outer content rail.
			w.searchQuery.Set("zzzzzz-nonexistent-setting")
			tt.Frame()
			emptyCardRect, ok := tt.Find("Settings Search Empty Card")
			if !ok {
				t.Fatal("Settings Search Empty Card not found")
			}
			assertDIPNear(t, "searchEmptyCard.Left", emptyCardRect.X, wantContentLeft, tol)

			// Clear button clears the search query cleanly.
			if err := tt.Click("Clear Search"); err != nil {
				t.Fatalf("click Clear Search: %v", err)
			}
			tt.Frame()
			if got := w.searchQuery.Get(); got != "" {
				t.Fatalf("searchQuery after Clear Search = %q, want empty", got)
			}

			// Audit ALL 11 pages: first card aligns on the 28px outer rail;
			// every page title and section header align on the card inner leading rail (outer + 1 + 16).
			for _, p := range w.Pages() {
				w.SelectPage(p.ID)
				tt.Frame()
				pt, ok := tt.Find("Settings Page Title")
				if !ok {
					t.Fatalf("page %q missing Settings Page Title", p.ID)
				}
				assertDIPNear(t, p.ID+".pageTitle.Left", pt.X, wantInnerRailLeft, 0.01)
				if len(p.Sections) > 0 {
					sec := p.Sections[0]
					if sec.Title != "" {
						sh, ok := tt.Find(sec.Title)
						if !ok {
							t.Fatalf("page %q missing section header %q", p.ID, sec.Title)
						}
						assertDIPNear(t, p.ID+".section("+sec.Title+").Left", sh.X, wantInnerRailLeft, 0.01)
						assertDIPNear(t, p.ID+".pageTitleVsSection("+sec.Title+")", pt.X, sh.X, 0.01)
					}
					c0, ok := tt.Find("Settings Card " + sec.ID + " 0")
					if !ok {
						t.Fatalf("page %q missing first card", p.ID)
					}
					assertDIPNear(t, p.ID+".card0.Left", c0.X, wantContentLeft, tol)
					assertDIPNear(t, p.ID+".card0.Right", c0.X+c0.W, 960-settingsContentPadX, tol)
				}
			}

			// Audit Audio page WithNested ("Set initial volume" -> "Initial volume" + hairline).
			w.SelectPage(PageAudio)
			tt.Frame()
			initVolParent, ok := tt.Find("Row Text Set initial volume")
			if !ok {
				t.Fatal("Audio Row Text Set initial volume not found")
			}
			initVolChild, ok := tt.Find("Row Text Initial volume")
			if !ok {
				t.Fatal("Audio Row Text Initial volume not found")
			}
			initVolHL, ok := tt.Find("Hairline before Initial volume")
			if !ok {
				t.Fatal("Audio Hairline before Initial volume not found")
			}
			assertDIPNear(t, "audio.nestedTitle.Left", initVolChild.X, initVolParent.X, 0.01)
			assertDIPNear(t, "audio.nestedHairline.Left", initVolHL.X, initVolParent.X, 0.01)

			// Audit non-icon card (Live Text on Video page) and CustomRow cards (Interface, Key Bindings, Plugins, Utilities).
			w.SelectPage(PageVideo)
			tt.Frame()
			liveHeader, ok := tt.Find("Live Text")
			if !ok {
				t.Fatal("Video Live Text section header not found")
			}
			liveCard, ok := tt.Find("Settings Card " + sectionID(PageVideo, "Live Text") + " 0")
			if !ok {
				t.Fatal("Video Live Text card not found")
			}
			assertDIPNear(t, "video.LiveTextHeader.Left", liveHeader.X, wantInnerRailLeft, 0.01)
			assertDIPNear(t, "video.LiveTextCard.Left", liveCard.X, wantContentLeft, tol)
			liveTitle, ok := tt.Find("Row Text Enable Live Text")
			if !ok {
				t.Fatal("Enable Live Text title not found")
			}
			assertDIPNear(t, "video.EnableLiveText.Left", liveTitle.X, wantInnerRailLeft, 0.01)
			assertDIPNear(t, "video.LiveTextHeaderVsRowText", liveHeader.X, liveTitle.X, 0.01)

			// Audit no-icon multi-row card (Position & ASS on Subtitles page): sibling hairlines align at 16px.
			w.SelectPage(PageSubtitles)
			tt.Frame()
			tt.Scroll(ui.Point{X: 600, Y: 400}, 0, 1200)
			tt.Frame()
			horizAlign, ok := tt.Find("Row Text Horizontal alignment")
			if !ok {
				t.Fatal("Subtitles Row Text Horizontal alignment not found")
			}
			vertAlign, ok := tt.Find("Row Text Vertical alignment")
			if !ok {
				t.Fatal("Subtitles Row Text Vertical alignment not found")
			}
			vertAlignHL, ok := tt.Find("Hairline before Vertical alignment")
			if !ok {
				t.Fatal("Subtitles Hairline before Vertical alignment not found")
			}
			wantNoIconX := wantContentLeft + 1 + settingsCardPadX
			assertDIPNear(t, "subtitles.noIconParent.Left", horizAlign.X, wantNoIconX, 0.01)
			assertDIPNear(t, "subtitles.noIconSibling.Left", vertAlign.X, wantNoIconX, 0.01)
			assertDIPNear(t, "subtitles.noIconHairline.Left", vertAlignHL.X, wantNoIconX, 0.01)

			for _, check := range []struct {
				pageID  string
				secName string
				rowIcon string
			}{
				{PageUI, "Window", "Initial window size & position"},
				{PageKeyBindings, "Configuration", "Profiles & Shortcuts"},
				{PagePlugin, "Installed Plugins", "Manage Plugins"},
				{PageUtilities, "Default Application", "Set BeePlayer as default player"},
			} {
				w.SelectPage(check.pageID)
				tt.Frame()
				cardRect, ok := tt.Find("Settings Card " + sectionID(check.pageID, check.secName) + " 0")
				if !ok {
					t.Fatalf("%s card %q not found", check.pageID, check.secName)
				}
				assertDIPNear(t, check.pageID+" card.Left", cardRect.X, wantContentLeft, tol)
				iconRect, ok := tt.Find("Row Icon " + check.rowIcon)
				if !ok {
					t.Fatalf("%s Row Icon %q not found", check.pageID, check.rowIcon)
				}
				assertDIPNear(t, check.pageID+" rowIcon.Left", iconRect.X, wantIconX, tol)
				textRect, ok := tt.Find("Row Text " + check.rowIcon)
				if !ok {
					t.Fatalf("%s Row Text %q not found", check.pageID, check.rowIcon)
				}
				assertDIPNear(t, check.pageID+" rowText.Left", textRect.X, wantTitleX, 0.01)
			}
		})
	}

	// Verify Escape key in the custom sidebar search field clears a non-empty query.
	w.SelectPage(PageGeneral)
	w.searchQuery.Set("hdr")
	tt.Frame()
	if err := tt.Click("Search Settings"); err != nil {
		t.Fatalf("focus Search Settings: %v", err)
	}
	tt.Frame()
	tt.KeyPress(0, ui.KeyEscape)
	tt.Frame()
	if got := w.searchQuery.Get(); got != "" {
		t.Fatalf("searchQuery after Escape = %q, want empty", got)
	}

	assertReactiveClean(t, tt)
}

func TestNestedAlignmentWithoutIconColumn(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{Config: cfg})
	// Render a card with NO icons containing a WithNested parent + child + sibling to prove
	// nested titles and inset hairlines align at 16px (0px delta from parent title).
	sec := &Section{
		ID:    "test:no-icon-nested",
		Title: "No-Icon Card",
		Items: []*Item{
			SwitchRow(cfg, config.KeyAlwaysOpenInNewWindow, "Parent Option", "").WithNested(
				SwitchRow(cfg, config.KeyAllowDuplicatePlayers, "Nested Child Option", ""),
			),
			SwitchRow(cfg, config.KeyQuitWhenNoOpenedWindow, "Sibling Option", ""),
		},
	}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(600), s.Padding(16, settingsContentPadX)).Children(func() {
			w.renderSection(sec, func() kubaiColors { return kubaiLightColors })
		})
	}, 600, 320)
	t.Cleanup(tt.Close)
	tt.Frame()

	wantX := settingsContentPadX + 1 + settingsCardPadX // 28 + 1 (border) + 16 = 45
	parentRect, ok := tt.Find("Row Text Parent Option")
	if !ok {
		t.Fatal("Row Text Parent Option not found")
	}
	childRect, ok := tt.Find("Row Text Nested Child Option")
	if !ok {
		t.Fatal("Row Text Nested Child Option not found")
	}
	childHL, ok := tt.Find("Hairline before Nested Child Option")
	if !ok {
		t.Fatal("Hairline before Nested Child Option not found")
	}
	siblingRect, ok := tt.Find("Row Text Sibling Option")
	if !ok {
		t.Fatal("Row Text Sibling Option not found")
	}
	siblingHL, ok := tt.Find("Hairline before Sibling Option")
	if !ok {
		t.Fatal("Hairline before Sibling Option not found")
	}

	assertDIPNear(t, "noIcon.parent.Left", parentRect.X, wantX, 0.01)
	assertDIPNear(t, "noIcon.child.Left", childRect.X, parentRect.X, 0.01)
	assertDIPNear(t, "noIcon.childHairline.Left", childHL.X, parentRect.X, 0.01)
	assertDIPNear(t, "noIcon.sibling.Left", siblingRect.X, parentRect.X, 0.01)
	assertDIPNear(t, "noIcon.siblingHairline.Left", siblingHL.X, parentRect.X, 0.01)

	assertReactiveClean(t, tt)
}
