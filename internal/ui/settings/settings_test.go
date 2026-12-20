package settings

import (
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

			if u := tt.Untracked(); len(u) > 0 {
				t.Errorf("[%s] unexpected untracked signal reads:\n%s", tc.name, strings.Join(u, "\n"))
			}
			if ow := tt.OwnedWrites(); len(ow) > 0 {
				t.Errorf("[%s] unexpected owned writes:\n%s", tc.name, strings.Join(ow, "\n"))
			}
			if se := tt.StaticEffects(); len(se) > 0 {
				t.Errorf("[%s] unexpected static effects:\n%s", tc.name, strings.Join(se, "\n"))
			}
		})
	}
}
