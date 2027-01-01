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
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type stubExtras struct {
	platform.PlatformExtras
	liveText    bool
	forceTouch  bool
	defaultExts []string
}

func (s *stubExtras) SupportsLiveText() bool   { return s.liveText }
func (s *stubExtras) SupportsForceTouch() bool { return s.forceTouch }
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
	if len(pages) != 12 {
		t.Fatalf("expected 12 settings pages, got %d", len(pages))
	}
	wantPages := []struct {
		id    string
		group string
	}{
		{PageGeneral, ""},
		{PagePlayback, "Playback"},
		{PageVideo, "Playback"},
		{PageAudio, "Playback"},
		{PageSubtitles, "Playback"},
		{PageControl, "Playback"},
		{PageStorage, "System & Files"},
		{PageAssociations, "System & Files"},
		{PageAI, "Extensions & Tools"},
		{PagePlugin, "Extensions & Tools"},
		{PageAdvanced, "Extensions & Tools"},
		{PageAbout, "Extensions & Tools"},
	}
	for i, want := range wantPages {
		if pages[i].ID != want.id {
			t.Errorf("page[%d].ID = %q, want %q", i, pages[i].ID, want.id)
		}
		if pages[i].Group != want.group {
			t.Errorf("page[%d].Group = %q, want %q", i, pages[i].Group, want.group)
		}
	}

	// Backward-compatible redirects:
	// SelectPage(PageUI/PageSync/"cloud-sync") -> PageGeneral, SelectPage(PageLibrary) -> PagePlugin (Scrapers),
	// SelectPage(PageDownloads/PageNetwork/PageUtilities) -> PageAdvanced, SelectPage(PageKeyBindings) -> PageControl.
	w.SelectPage(PageVideo)
	w.SelectPage(PageUI)
	if got := w.selectedPage.Peek(); got != PageGeneral {
		t.Errorf("SelectPage(PageUI) selected %q, want %q", got, PageGeneral)
	}
	w.SelectPage(PageLibrary)
	if got := w.selectedPage.Peek(); got != PagePlugin {
		t.Errorf("SelectPage(PageLibrary) selected %q, want %q", got, PagePlugin)
	}
	if got := w.pluginState.storeCategory.Peek(); got != storeCategoryScraper {
		t.Errorf("SelectPage(PageLibrary) storeCategory = %d, want %d", got, storeCategoryScraper)
	}
	w.SelectPage(PageDownloads)
	if got := w.selectedPage.Peek(); got != PageAdvanced {
		t.Errorf("SelectPage(PageDownloads) selected %q, want %q", got, PageAdvanced)
	}
	if got := w.selectedSec.Peek(); got != sectionID(PageAdvanced, "Offline Downloads") {
		t.Errorf("SelectPage(PageDownloads) selectedSec = %q, want %q", got, sectionID(PageAdvanced, "Offline Downloads"))
	}
	w.SelectPage(PageVideo)
	w.SelectPage(PageSync)
	if got := w.selectedPage.Peek(); got != PageGeneral {
		t.Errorf("SelectPage(PageSync) selected %q, want %q", got, PageGeneral)
	}
	if got := w.selectedSec.Peek(); got != sectionID(PageGeneral, "Cloud Sync") {
		t.Errorf("SelectPage(PageSync) selectedSec = %q, want %q", got, sectionID(PageGeneral, "Cloud Sync"))
	}
	w.SelectPage(PageVideo)
	w.SelectPage("cloud-sync")
	if got := w.selectedPage.Peek(); got != PageGeneral {
		t.Errorf("SelectPage(\"cloud-sync\") selected %q, want %q", got, PageGeneral)
	}
	if got := w.selectedSec.Peek(); got != sectionID(PageGeneral, "Cloud Sync") {
		t.Errorf("SelectPage(\"cloud-sync\") selectedSec = %q, want %q", got, sectionID(PageGeneral, "Cloud Sync"))
	}
	w.SelectPage(PageKeyBindings)
	if got := w.selectedPage.Peek(); got != PageControl {
		t.Errorf("SelectPage(PageKeyBindings) selected %q, want %q", got, PageControl)
	}
	w.SelectPage(PageNetwork)
	if got := w.selectedPage.Peek(); got != PageAdvanced {
		t.Errorf("SelectPage(PageNetwork) selected %q, want %q", got, PageAdvanced)
	}
	if got := w.selectedSec.Peek(); got != sectionID(PageAdvanced, "Network") {
		t.Errorf("SelectPage(PageNetwork) selectedSec %q, want %q", got, sectionID(PageAdvanced, "Network"))
	}
	w.SelectPage(PageUtilities)
	if got := w.selectedPage.Peek(); got != PageAdvanced {
		t.Errorf("SelectPage(PageUtilities) selected %q, want %q", got, PageAdvanced)
	}
	w.SelectPage(PageControl)
	if got := w.selectedPage.Peek(); got != PageControl {
		t.Errorf("SelectPage(PageControl) selected %q, want %q", got, PageControl)
	}

	// General has 4 clean sections (Appearance & Language, Cloud Sync, Synced Devices, App & Windows).
	if len(pages[0].Sections) != 4 {
		t.Fatalf("General page has %d sections, want 4", len(pages[0].Sections))
	}
	wantGeneralOrder := []string{
		sectionID(PageGeneral, "Appearance & Language"),
		sectionID(PageGeneral, "Cloud Sync"),
		sectionID(PageGeneral, "Synced Devices"),
		sectionID(PageGeneral, "App & Windows"),
	}
	for i, want := range wantGeneralOrder {
		if pages[0].Sections[i].ID != want {
			t.Fatalf("General section[%d] = %q, want %q", i, pages[0].Sections[i].ID, want)
		}
	}

	// Verify zero duplicate PrefKeys across all 14 pages.
	seenPrefPage := make(map[config.Key]string)
	for _, e := range w.searchIndex.Entries() {
		if e.PrefKey == "" {
			continue
		}
		if prevPage, dup := seenPrefPage[e.PrefKey]; dup {
			t.Errorf("duplicate preference key %q indexed on both %q and %q", e.PrefKey, prevPage, e.PageID)
		}
		seenPrefPage[e.PrefKey] = e.PageID
	}

	// Verify real-time full-text search hits every single one of the 17 pages
	// and reflects all relocated sections cleanly.
	queries := []struct {
		query  string
		pageID string
	}{
		{"allow multiple player windows", PageGeneral},
		{"always float on top", PageGeneral},
		{"download directory", PageAdvanced},
		{"concurrent downloads", PageAdvanced},
		{"seek intervals", PagePlayback},
		{"picture in picture", PagePlayback},
		{"tone mapping", PageVideo},
		{"live text", PageVideo},
		{"black out other monitors", PageVideo},
		{"physical resolution", PageVideo},
		{"spdif", PageAudio},
		{"opensubtitles", PageSubtitles},
		{"pinch", PageControl},
		{"remaining time", PageControl},
		{"osd text size", PageControl},
		{"media keys", PageControl},
		{"profiles & shortcuts", PageControl},
		{"default open folder", PageStorage},
		{"screenshot", PageStorage},
		{"playback history", PageStorage},
		{"artwork & poster cache", PageStorage},
		{"thumbnail cache", PageStorage},
		{"plugin temporary cache", PageStorage},
		{"clear all caches", PageStorage},
		{"streaming playback cache", PageStorage},
		{"enable cache", PageStorage},
		{"autoplay", PageAssociations},
		{"yt-dlp", PagePlugin},
		{"codex", PageAI},
		{"mcp", PageAI},
		{"skills", PageAI},
		{"plugin store", PagePlugin},
		{"mpv.conf", PageAdvanced},
		{"http proxy", PageAdvanced},
		{"user-agent", PageAdvanced},
		{"rtsp", PageAdvanced},
		{"beeplayer-cli", PageAdvanced},
		{"reset", PageAdvanced},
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
		"enable the retired plugin runtime",
		"Progress Bar & Preview",
		"Show thumbnail preview on seek bar",
		"Show chapter title at top",
		"Show timestamp at bottom",
		"Thumbnail width",
		"Maximum thumbnail cache size",
		"Generate thumbnails for remote / network files",
		"Show chapter segments & markers on seek bar",
		"Show chapter tick marks on progress bar",
		"Show time when hovering seek bar",
		"receive beta updates",
		"prerelease",
	} {
		if res := w.Search(query); len(res) != 0 {
			t.Errorf("expected deprecated UI control query %q to return 0 results, got %+v", query, res)
		}
	}

	// Useful UI settings must remain searchable on their relocated pages.
	for _, tc := range []struct {
		query  string
		pageID string
	}{
		{"theme", PageGeneral},
		{"initial window size", PagePlayback},
		{"auto-resize", PagePlayback},
		{"unlock window aspect ratio", PagePlayback},
		{"osd text size", PageControl},
		{"pause while dragging seek bar", PagePlayback},
		{"picture in picture", PagePlayback},
		{"disable ui animations", PageGeneral},
		{"auto-hide timeout", PageControl},
		{"remaining time", PageControl},
		{"physical resolution", PageVideo},
		{"screenshot", PageStorage},
		{"recent documents", PageStorage},
	} {
		res := w.Search(tc.query)
		found := false
		for _, r := range res {
			if r.PageID == tc.pageID {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected useful UI setting query %q to match %q, got %+v", tc.query, tc.pageID, res)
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
	for _, want := range []string{keybind.BeePlayerDefault, keybind.MPVDefault, keybind.VLCDefault, keybind.MovistDefault} {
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
	if err := kb.DeleteProfile(keybind.BeePlayerDefault); err == nil {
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

	// Delete custom profile and verify fallback to BeePlayer Default.
	if err := kb.DeleteProfile("Imported Set"); err != nil {
		t.Fatalf("DeleteProfile failed: %v", err)
	}
	if kb.ActiveProfile() != keybind.BeePlayerDefault {
		t.Fatalf("expected fallback to %q, got %q", keybind.BeePlayerDefault, kb.ActiveProfile())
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
			{Name: "Online Media", ID: "example.plugin.ytdl", URL: "https://example.com/ytdl.beeplugin", Description: "Play online videos"},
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

		PluginStore: &plugin.StoreClient{URL: srv.URL, Client: srv.Client()},
		ThumbCache:  thumbCache,
		SubCacheDir: subCacheDir,
		Extras:      extras,
	})

	// Fetch plugin store catalog directly
	entries, err := w.Plugins().FetchStore(context.Background())
	if err != nil || len(entries) != 1 || entries[0].ID != "example.plugin.ytdl" {
		t.Fatalf("FetchStore got %+v, err=%v", entries, err)
	}

	tt := ui.NewTester(w.View(), 960, 680)
	t.Cleanup(tt.Close)

	// General page: toggle switch and verify config.Store updates live
	if !tt.HasText("Appearance & Language") || !tt.HasText("Theme") {
		t.Fatalf("expected General page Appearance & Language and Theme to render")
	}
	for _, deprecated := range []string{"Liquid Glass", "Compact interface", "OSC Layout", "Toolbar Buttons", "Sidebar Position"} {
		if tt.HasText(deprecated) {
			t.Fatalf("did not expect deprecated UI setting %q to render", deprecated)
		}
	}
	// Scroll to App & Windows -> Quit after all windows are closed
	if _, ok := scrollUntilVisible(tt, "Quit after all windows are closed", 10); !ok {
		t.Fatalf("Quit after all windows are closed not found")
	}
	if err := tt.Click("Quit after all windows are closed"); err != nil {
		t.Fatalf("click Quit switch: %v", err)
	}
	if !cfg.Bool(config.KeyQuitWhenNoOpenedWindow) {
		t.Fatalf("expected KeyQuitWhenNoOpenedWindow to become true after switch click")
	}

	// Control page -> Control Bar -> Show remaining time instead of total duration
	w.SelectPage(PageControl)
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Show remaining time instead of total duration", 16); !ok {
		t.Fatalf("Show remaining time instead of total duration not found on Control page")
	}
	if err := tt.Click("Show remaining time instead of total duration"); err != nil {
		t.Fatalf("click Show remaining time: %v", err)
	}
	if !cfg.Bool(config.KeyShowRemainingTime) {
		t.Fatalf("expected KeyShowRemainingTime to become true after switch click")
	}

	// Networking preferences live in Advanced (via legacy PageNetwork redirect) and are independent of the optional resolver.
	w.SelectPage(PageNetwork)
	tt.Frame()
	if got := w.selectedPage.Peek(); got != PageAdvanced {
		t.Fatalf("SelectPage(PageNetwork) selected %q, want %q", got, PageAdvanced)
	}
	if tt.HasText("yt-dlp") || tt.HasText("Managed by Plugin") {
		t.Fatalf("unexpected resolver controls on Advanced page, texts=%v", tt.Texts())
	}

	// Smoke render every single remaining page (including legacy PageKeyBindings alias -> PageControl)
	for _, pid := range []string{PagePlayback, PageVideo, PageAudio, PageSubtitles, PageKeyBindings, PageStorage, PageAssociations, PageAdvanced, PagePlugin, PageUtilities} {
		w.SelectPage(pid)
		tt.Frame()
		page := w.pagesByID[w.selectedPage.Peek()]
		if !tt.HasText(page.Title) {
			t.Errorf("page %q did not render title %q", pid, page.Title)
		}
	}

	// Storage page: click Clear Subtitle Cache
	w.SelectPage(PageStorage)
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Clear Subtitle Cache", 32); !ok {
		t.Fatalf("Clear Subtitle Cache not found on Storage page")
	}
	if err := tt.Click("Clear Subtitle Cache"); err != nil {
		t.Fatalf("click Clear Subtitle Cache: %v", err)
	}
	if entries, _ := os.ReadDir(subCacheDir); len(entries) != 0 {
		t.Fatalf("expected subtitle cache dir to be emptied, found %d files", len(entries))
	}

	// Backwards-compatible PageUtilities -> PageAdvanced redirect, plus always-enabled Reset All Preferences
	w.SelectPage(PageUtilities)
	tt.Frame()
	if got := w.selectedPage.Peek(); got != PageAdvanced {
		t.Fatalf("SelectPage(PageUtilities) selected %q, want %q", got, PageAdvanced)
	}
	if _, ok := scrollUntilVisible(tt, "Reset All Preferences", 32); !ok {
		t.Fatalf("Reset All Preferences not found on Advanced page")
	}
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
		w.SelectPage(PagePlayback)
		tt := ui.NewTester(w.View(), 960, 680)
		defer tt.Close()
		// When the user toggles aspect lock on Playback and displays raw key bindings.
		if _, ok := scrollUntilVisible(tt, "Keep video aspect ratio", 12); !ok {
			t.Fatal("Keep video aspect ratio not found")
		}
		if err := tt.Click("Keep video aspect ratio"); err != nil {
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
		"General",
		"Playback", "Video", "Audio", "Subtitles", "Controls & Shortcuts",
		"Storage", "Associations",
		"AI Assistant", "Plugins", "Advanced", "About",
	}
	wantGroups := []string{"Playback", "System & Files", "Extensions & Tools"}

	// Verify across every single page that the left sidebar rail (x < 224) renders
	// ONLY the 12 top-level categories in 3 static groups (with General and Library ungrouped at top)
	// and zero secondary sub-section items.
	for _, page := range w.Pages() {
		w.SelectPage(page.ID)
		tt.Frame()

		for _, g := range wantGroups {
			if _, ok := tt.Find("Sidebar Group Label " + g); !ok {
				t.Errorf("page %q missing sidebar group header %q", page.ID, g)
			}
		}
		if _, ok := tt.Find("Sidebar Group Label Media & Sync"); ok {
			t.Errorf("page %q rendered unexpected orphan Media & Sync group header", page.ID)
		}
		if _, ok := tt.Find("Sidebar Group Label Controls"); ok {
			t.Errorf("page %q rendered unexpected orphan Controls group header", page.ID)
		}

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
			t.Fatalf("page %q sidebar buttons = %v (len %d), want %d categories %v",
				page.ID, sidebarButtons, len(sidebarButtons), len(wantCategories), wantCategories)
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
				PageGeneral:      true,
				PageControl:      true,
				PageStorage:      true,
				PageAssociations: true,
				PageKeyBindings:  true,
				PageAdvanced:     true,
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

			// Verify theme switching via SelectRow on General page (Appearance & Language)
			w.SelectPage(PageGeneral)
			tt.Frame()
			targetLabel := "Light"
			wantTheme := config.ThemeLight
			if tc.theme == config.ThemeLight {
				targetLabel = "Dark"
				wantTheme = config.ThemeDark
			}
			if err := tt.Click("Theme"); err != nil {
				t.Fatalf("[%s] open Theme select: %v", tc.name, err)
			}
			tt.Frame()
			if err := tt.Click(targetLabel); err != nil {
				t.Fatalf("[%s] click Theme option %q: %v", tc.name, targetLabel, err)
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

		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: true, forceTouch: true},
	})

	tt := ui.NewTester(w.View(), 960, 760)
	t.Cleanup(tt.Close)
	tt.SetScale(2)

	// Verify dynamic alignment across default macOS ControlsLeft=20, shifted ControlsLeft=22,
	// and fullscreen / non-macOS fallback (ControlsLeft=0 -> default 20).
	for _, tc := range []struct {
		name          string
		titleBar      ui.TitleBar
		wantOuterPadX float32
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
			for _, g := range []string{"Playback", "System & Files", "Extensions & Tools"} {
				grpRect, ok := tt.Find("Sidebar Group Label " + g)
				if !ok {
					t.Fatalf("Sidebar Group Label %q not found", g)
				}
				assertDIPNear(t, "sidebarGroup("+g+").Left", grpRect.X, wantIconBoxX, tol)
			}
			// Standalone General sits above the first named group header ("Playback") with breathing room.
			genPillInfoTop, okGen := tt.AccessByRole(ui.RoleButton, "General")
			pbGrpTop, okPB := tt.Find("Sidebar Group Label Playback")
			if !okGen || !okPB {
				t.Fatal("missing General pill or Playback group header")
			}
			if gap := pbGrpTop.Y - (genPillInfoTop.UnclippedBounds.Y + genPillInfoTop.UnclippedBounds.H); gap < 10 {
				t.Errorf("breathing room between General pill and Playback group header = %.2f DIP, want >= 10 DIP", gap)
			}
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

			secHeaderRect, ok := tt.Find("Appearance & Language")
			if !ok {
				t.Fatal("Appearance & Language section header not found")
			}
			assertDIPNear(t, "sectionHeader(Appearance & Language).Left", secHeaderRect.X, wantInnerRailLeft, 0.01)
			assertDIPNear(t, "pageTitleVsAppearance.Left", pageTitleRect.X, secHeaderRect.X, 0.01)

			card0Rect, ok := tt.Find("Settings Card " + sectionID(PageGeneral, "Appearance & Language") + " 0")
			if !ok {
				t.Fatal("Appearance & Language card 0 not found")
			}
			card1Rect, ok := tt.Find("Settings Card " + sectionID(PageGeneral, "App & Windows") + " 0")
			if !ok {
				t.Fatal("App & Windows card 0 not found")
			}
			assertDIPNear(t, "card0.Left", card0Rect.X, wantContentLeft, tol)
			assertDIPNear(t, "card1.Left", card1Rect.X, wantContentLeft, tol)
			assertDIPNear(t, "card0.Right", card0Rect.X+card0Rect.W, 960-settingsContentPadX, tol)

			// 4. Right Content Pane Card Inner Icon, Title, Nested & Hairline Rail.
			wantIconX := wantInnerRailLeft                            // card border (1) + cardPadX (16)
			wantTitleX := wantContentLeft + 1 + settingsCardIconInset // card border (1) + 48
			for _, rowTitle := range []string{
				"Language",
				"Theme",
				"Edge-to-edge video",
				"Disable UI animations",
				"Allow multiple player windows",
				"Quit after all windows are closed",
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
				tt.Advance(250 * time.Millisecond)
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

				// Right pane inner rail: General page title + Appearance & Language section header + card icons align.
				genTitleInkX, ok := firstInkX(img, pageTitleRect, 2, whiteBG, 18)
				if !ok {
					t.Fatal("General page title ink not detected")
				}
				secInkX, ok := firstInkX(img, secHeaderRect, 2, whiteBG, 18)
				if !ok {
					t.Fatal("Appearance & Language text ink not detected")
				}
				langIconRect, _ := tt.Find("Row Icon Language")
				themeIconRect, _ := tt.Find("Row Icon Theme")
				edgeIconRect, _ := tt.Find("Row Icon Edge-to-edge video")
				langInkX, ok := firstInkX(img, langIconRect, 2, whiteBG, 18)
				if !ok {
					t.Fatal("Language icon ink not detected")
				}
				themeInkX, ok := firstInkX(img, themeIconRect, 2, whiteBG, 18)
				if !ok {
					t.Fatal("Theme icon ink not detected")
				}
				edgeInkX, ok := firstInkX(img, edgeIconRect, 2, whiteBG, 18)
				if !ok {
					t.Fatal("Edge-to-edge video icon ink not detected")
				}
				assertDIPNear(t, "painted.pageTitleVsSection", genTitleInkX, secInkX, 1.5)
				assertDIPNear(t, "painted.pageTitleVsLanguage", genTitleInkX, langInkX, 1.5)
				assertDIPNear(t, "painted.pageTitleVsTheme", genTitleInkX, themeInkX, 1.5)
				assertDIPNear(t, "painted.pageTitleVsEdgeToEdge", genTitleInkX, edgeInkX, 1.5)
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
				"Always float on top while playing",
				"Always show on-top pin icon in title bar",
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

			// ExpandableSection now opens its child settings in a responsive ModalDialog/Drawer.
			w.SelectPage(PagePlayback)
			tt.Frame()
			if _, ok := scrollUntilVisible(tt, "When media is opened", 10); !ok {
				t.Fatal("When media is opened not found on Playback")
			}
			if err := tt.Click("When media is opened"); err != nil {
				t.Fatalf("open When media is opened modal: %v", err)
			}
			tt.Frame()
			if _, ok := tt.Find("Row Text Pause when media is opened"); !ok {
				t.Fatal("modal child 'Pause when media is opened' not found")
			}
			if err := tt.Click("Close"); err != nil {
				t.Fatalf("close When media is opened modal: %v", err)
			}
			tt.Frame()
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			w.SelectPage(PageGeneral)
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
					if !sec.Frameless {
						c0, ok := tt.Find("Settings Card " + sec.ID + " 0")
						if !ok {
							t.Fatalf("page %q missing first card", p.ID)
						}
						assertDIPNear(t, p.ID+".card0.Left", c0.X, wantContentLeft, tol)
						assertDIPNear(t, p.ID+".card0.Right", c0.X+c0.W, 960-settingsContentPadX, tol)
					} else if p.ID == PagePlugin {
						c0, ok := tt.Find("Plugins Browser Content")
						if !ok {
							t.Fatalf("page %q missing Plugins Browser Content", p.ID)
						}
						assertDIPNear(t, p.ID+".card0.Left", c0.X, wantContentLeft, tol)
						assertDIPNear(t, p.ID+".card0.Right", c0.X+c0.W, 960-settingsContentPadX, tol)
					}
				}
			}

			// Audit Audio page WithNestedWhen ("Set initial volume" -> "Initial volume" + hairline).
			_ = cfg.Set(config.KeyEnableInitialVolume, true)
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
				cardIdx string
				rowIcon string
			}{
				{PageAdvanced, "Offline Downloads", "0", "Download directory"},
				{PagePlayback, "Window & Speed", "0", "Initial window size & position"},
				{PageKeyBindings, "Configuration", "0", "Profiles & Shortcuts"},
				{PageStorage, "Clear Cache", "0", "Artwork & poster cache"},
				{PageAssociations, "File Extensions", "0", "Associated formats"},
			} {
				w.SelectPage(check.pageID)
				tt.Frame()
				cardRect, ok := tt.Find("Settings Card " + sectionID(check.pageID, check.secName) + " " + check.cardIdx)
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

func TestUtilitiesRedirectToAdvanced(t *testing.T) {
	const (
		winW float32 = 960
		winH float32 = 820
		tol  float32 = 0.5
	)
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set(config.KeyThemeMaterial, config.ThemeLight); err != nil {
		t.Fatal(err)
	}
	// Ensure mpv advanced overrides are disabled by default.
	if cfg.Bool(config.KeyEnableAdvancedSettings) {
		t.Fatal("expected KeyEnableAdvancedSettings=false by default")
	}
	if err := cfg.Set(config.KeyQuitWhenNoOpenedWindow, true); err != nil {
		t.Fatal(err)
	}

	w := New(SettingsDeps{
		Config: cfg,
		Extras: &stubExtras{PlatformExtras: platform.NewPlatformExtras()},
	})
	w.utilitiesState.thumbCacheMB.Set("75.03 MB")

	// Backwards-compatible SelectPage(PageUtilities) must redirect to PageAdvanced.
	w.SelectPage(PageUtilities)
	if got := w.selectedPage.Peek(); got != PageAdvanced {
		t.Fatalf("SelectPage(PageUtilities) selected %q, want %q", got, PageAdvanced)
	}

	tt := ui.NewTester(w.View(), winW, winH)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	wantCardLeft := settingsSidebarWidth + settingsContentPadX
	wantTextRailX := wantCardLeft + settingsCardBorderWidth + settingsCardPadX
	wantBtnRight := winW - settingsContentPadX - settingsCardBorderWidth - settingsCardPadX

	// 1. Redundant Default Application / File Associations jump button is removed.
	if tt.HasText("Manage…") {
		t.Fatal("redundant File Associations Manage… button should not appear on Advanced page")
	}

	// 1.5. Proxy & Connection section merged into PageAdvanced: always enabled even when KeyEnableAdvancedSettings == false.
	if _, ok := scrollUntilVisible(tt, "HTTP proxy", 24); !ok {
		t.Fatal("HTTP proxy row not found on Advanced page")
	}
	if !tt.HasText("Local network direct connection") {
		t.Fatal("LAN proxy bypass row not found on Advanced page")
	}

	// 2. Command Line Tool on PageAdvanced: always enabled even when KeyEnableAdvancedSettings == false.
	if _, ok := scrollUntilVisible(tt, "Check Status", 32); !ok {
		t.Fatal("Check Status button not found on Advanced page")
	}
	cliText, ok := tt.Find("Row Text beeplayer-cli helper")
	if !ok {
		t.Fatal("Row Text beeplayer-cli helper not found on Advanced page")
	}
	checkBtn, ok := tt.Find("Check Status")
	if !ok {
		t.Fatal("Check Status button not found on Advanced page")
	}
	assertDIPNear(t, "cli.rowText.Left", cliText.X, wantTextRailX, tol)
	assertDIPNear(t, "cli.checkBtn.Right", checkBtn.X+checkBtn.W, wantBtnRight, tol)
	assertDIPNear(t, "cli.inlineVerticalAlignment", cliText.Y+cliText.H/2, checkBtn.Y+checkBtn.H/2, 4.0)

	if err := tt.Click("Check Status"); err != nil {
		t.Fatalf("click Check Status while KeyEnableAdvancedSettings=false: %v", err)
	}
	tt.Frame()
	if !tt.HasText("CLI status:") {
		t.Fatalf("expected CLI status text in unified toast, texts=%v", tt.Texts())
	}
	if err := tt.Click("Dismiss"); err != nil {
		t.Fatalf("click Dismiss toast: %v", err)
	}
	tt.Frame()
	if tt.HasText("CLI status:") {
		t.Fatalf("expected status toast to be dismissed")
	}

	// 3. Reset Preferences on PageAdvanced: always enabled even when KeyEnableAdvancedSettings == false.
	resetCard, ok := tt.Find("Settings Card " + sectionID(PageAdvanced, "Reset") + " 0")
	if !ok {
		t.Fatal("Reset card not found on Advanced page")
	}
	if resetCard.H > 72 {
		t.Fatalf("Reset card height = %.1f DIP, expected single compact row (<= 72 DIP) with no phantom empty row", resetCard.H)
	}
	if _, ok := scrollUntilVisible(tt, "Reset All Preferences", 12); !ok {
		t.Fatal("Reset All Preferences button not found on Advanced page")
	}
	if err := tt.Click("Reset All Preferences"); err != nil {
		t.Fatalf("click Reset All Preferences while KeyEnableAdvancedSettings=false: %v", err)
	}
	tt.Frame()
	if cfg.Bool(config.KeyQuitWhenNoOpenedWindow) {
		t.Fatal("expected Reset All Preferences to reset KeyQuitWhenNoOpenedWindow even when KeyEnableAdvancedSettings=false")
	}
	if !tt.HasText("All preferences reset to defaults.") {
		t.Fatalf("expected reset confirmation banner on Advanced page, texts=%v", tt.Texts())
	}

	assertReactiveClean(t, tt)
}

func TestSettingsLiveLocaleSwitchingAndLanguageSelector(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{Config: cfg})
	tt := ui.NewTester(w.View(), 960, 820)
	t.Cleanup(tt.Close)
	t.Cleanup(func() { tt.SetLocale("") })
	tt.SetLocale(i18n.LangEnglish)
	tt.Frame()

	// Default English renders General, Language, Video, Subtitles.
	if !tt.HasText("General") || !tt.HasText("Language") || !tt.HasText("Follow System") {
		t.Fatalf("expected default English General/Language texts, got %v", tt.Texts())
	}

	// Switch live through zh-Hans -> ja -> ko -> en and verify headings & sidebar update in place.
	cases := []struct {
		locale  string
		general string
		lang    string
		video   string
		subs    string
		search  string
	}{
		{"zh-Hans", "通用", "语言", "视频", "字幕", "语言"},
		{"ja", "一般", "言語", "ビデオ", "字幕", "言語"},
		{"ko", "일반", "언어", "비디오", "자막", "언어"},
		{"en", "General", "Language", "Video", "Subtitles", "Language"},
	}

	for _, tc := range cases {
		tt.SetLocale(tc.locale)
		tt.Frame()
		for _, want := range []string{tc.general, tc.lang, tc.video, tc.subs} {
			if !tt.HasText(want) {
				t.Fatalf("locale %s: expected text %q, got %v", tc.locale, want, tt.Texts())
			}
		}

		for _, key := range []string{
			"settings.group.playback",
			"settings.group.systemFiles", "settings.group.extensionsTools",
			"settings.general.sec.appearanceLanguage",
		} {
			if label := i18n.In(tc.locale, key); !tt.HasText(label) {
				t.Errorf("locale %s: missing Settings label %q", tc.locale, label)
			}
		}
		for _, page := range []struct{ id, titleKey string }{
			{PageControl, "settings.control.mergedTitle"},
			{PageAssociations, "settings.associations.title"},
			{PageStorage, "settings.storage.title"},
		} {
			title := i18n.In(tc.locale, page.titleKey)
			if err := tt.Click(title); err != nil {
				tt.Scroll(ui.Point{X: 110, Y: 360}, 0, 260)
				tt.Frame()
				if err2 := tt.Click(title); err2 != nil {
					tt.Scroll(ui.Point{X: 110, Y: 360}, 0, -400)
					tt.Frame()
					if err3 := tt.Click(title); err3 != nil {
						t.Fatalf("locale %s: navigate to %s: %v", tc.locale, title, err3)
					}
				}
			}
			tt.Frame()
			if w.selectedPage.Peek() != page.id || !tt.HasText(title) {
				t.Fatalf("locale %s: Settings did not navigate to %s", tc.locale, title)
			}
			switch page.id {
			case PageAssociations:
				for _, key := range []string{
					"settings.associations.sec.fileExtensions",
					"settings.associations.formatsTitle",
					"settings.associations.applyBtn",
					"settings.associations.systemDefault",
				} {
					if label := i18n.In(tc.locale, key); !tt.HasText(label) {
						t.Errorf("locale %s: missing Associations label %q", tc.locale, label)
					}
				}
			}
		}
		for _, key := range []string{"settings.storage.sec.defaultFolders", "settings.storage.defaultOpen", "common.default"} {
			if label := i18n.In(tc.locale, key); !tt.HasText(label) {
				t.Errorf("locale %s: missing Storage label %q", tc.locale, label)
			}
		}

		// The current locale's Storage metadata is indexed as well as rendered.
		storageTitle := i18n.In(tc.locale, "settings.storage.defaultOpen")
		w.searchQuery.Set(storageTitle)
		tt.Frame()
		if _, ok := tt.Find("Settings Search Results Count"); !ok || !tt.HasText(storageTitle) {
			t.Fatalf("locale %s: localized Storage search found no results for %q", tc.locale, storageTitle)
		}

		// Localized search finds the Language setting.
		w.searchQuery.Set(tc.search)
		tt.Frame()
		if !tt.HasText(tc.lang) {
			t.Fatalf("locale %s: search %q did not match %q, texts=%v", tc.locale, tc.search, tc.lang, tt.Texts())
		}

		// Technical keyword search (HDR) works in every language.
		w.searchQuery.Set("HDR")
		tt.Frame()
		if _, ok := tt.Find("Settings Search Results Card"); !ok {
			t.Fatalf("locale %s: expected HDR search results card", tc.locale)
		}

		w.searchQuery.Set("zz-no-matching-setting-zz")
		tt.Frame()
		if want := i18n.In(tc.locale, "settings.noMatchingTitle"); !tt.HasText(want) {
			t.Errorf("locale %s: missing search empty state %q", tc.locale, want)
		}
		w.searchQuery.Set("")
		w.SelectPage(PageGeneral)
		tt.Frame()
	}

	// Changing KeyAppLanguage preference persists cleanly.
	if err := cfg.Set(config.KeyAppLanguage, "ja"); err != nil {
		t.Fatalf("set KeyAppLanguage: %v", err)
	}
	if got := cfg.String(config.KeyAppLanguage); got != "ja" {
		t.Fatalf("KeyAppLanguage = %q, want \"ja\"", got)
	}

	assertReactiveClean(t, tt)
}

func TestOpeningSettingsDoesNotPersistUntouchedDefaults(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{Config: cfg})
	tt := ui.NewTester(w.View(), 960, 820)
	t.Cleanup(tt.Close)

	for _, page := range []string{PageGeneral, PagePlayback, PageVideo, PageAudio, PageSubtitles, PageControl, PageAdvanced} {
		w.SelectPage(page)
		tt.Frame()
	}

	for _, key := range []config.Key{
		config.KeySingleClickAction,
		config.KeyDoubleClickAction,
		config.KeyRightClickAction,
		config.KeyAudioDeviceDesc,
		config.KeyUserOptions,
		config.KeyThemeMaterial,
	} {
		if cfg.HasOverride(key) {
			t.Fatalf("opening Settings unexpectedly persisted untouched default for %q", key)
		}
	}
	assertReactiveClean(t, tt)
}

func TestSettingsWindowsCustomWindowControls(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	w := New(SettingsDeps{Config: cfg})
	w.goos = "windows"

	// Embedded desktop view aligns custom window controls at CenterY == 40 (matching Welcome logo & header).
	tt := ui.NewTester(w.EmbeddedView(), 1000, 740)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{})
	tt.Frame()

	secHeader, okSec := tt.Find("Embedded Sidebar Header")
	closeBtn, okClose := tt.Find("Close Window")
	maxBtn, okMax := tt.Find("Maximize Window")
	if !okSec || !okClose || !okMax {
		t.Fatalf("missing embedded settings nodes: secHeader=%v close=%v max=%v", okSec, okClose, okMax)
	}
	assertDIPNear(t, "win.settings.layer2TopSpacer.H", secHeader.H, studio.CustomHeaderTopPad+2, 0.5)
	assertDIPNear(t, "win.settings.close.CenterY", closeBtn.Y+closeBtn.H/2, 40, 1.0)
	assertDIPNear(t, "win.settings.close.Right", closeBtn.X+closeBtn.W, 1000-studio.CustomHeaderRightPad, 1.0)
	snapRect := tt.MaximizeButton()
	assertDIPNear(t, "win.settings.snap.X", snapRect.X, maxBtn.X, 0.5)
	assertDIPNear(t, "win.settings.snap.Y", snapRect.Y, maxBtn.Y, 0.5)
	assertReactiveClean(t, tt)

	// Compact view (Level 1 & Level 2) keeps custom window controls visible.
	ttCompact := ui.NewTester(w.EmbeddedView(), 520, 740)
	t.Cleanup(ttCompact.Close)
	ttCompact.SetTitleBar(ui.TitleBar{})
	ttCompact.Frame()
	if _, ok := ttCompact.Find("Close Window"); !ok {
		t.Fatal("expected custom Close Window button in compact Settings Level 1")
	}
	w.SelectPage(PageVideo)
	ttCompact.Frame()
	if _, ok := ttCompact.Find("Close Window"); !ok {
		t.Fatal("expected custom Close Window button in compact Settings Level 2")
	}
	assertReactiveClean(t, ttCompact)
}

func TestEmbeddedCustomRowsMatchGeneralStyle(t *testing.T) {
	for _, mode := range []struct {
		name    string
		compact bool
	}{
		{name: "wide"},
		{name: "compact", compact: true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			w := newResponsiveTestWindow(t)
			cfg := w.deps.Config
			sec := &Section{
				ID: "test:embedded-row-style",
				Items: []*Item{
					SwitchRow(cfg, config.KeyAlwaysOpenInNewWindow, "General switch", "").WithIcon("windows-multi"),
					CustomRow("Custom control", "", nil).WithIcon("code"),
					ExpandableSection("Disclosure", "", false, nil).WithIcon("layers"),
				},
			}
			tt := ui.NewTester(func() {
				w.renderSectionWithMode(sec, func() kubaiColors { return kubaiLightColors }, func() bool { return mode.compact }, true)
			}, 360, 320)
			t.Cleanup(tt.Close)
			tt.Frame()

			find := func(label string) ui.Rect {
				t.Helper()
				rect, ok := tt.Find(label)
				if !ok {
					t.Fatalf("missing %q", label)
				}
				return rect
			}
			generalTitle := find("Row Text General switch")
			generalIcon := find("Row Icon General switch")
			for _, title := range []string{"Custom control", "Disclosure"} {
				assertDIPNear(t, title+" title", find("Row Text "+title).X, generalTitle.X, 0.01)
				assertDIPNear(t, title+" divider", find("Hairline before "+title).X, generalTitle.X, 0.01)
				icon := find("Row Icon " + title)
				assertDIPNear(t, title+" icon left", icon.X, generalIcon.X, 0.01)
				assertDIPNear(t, title+" icon width", icon.W, generalIcon.W, 0.01)
				assertDIPNear(t, title+" icon height", icon.H, generalIcon.H, 0.01)
			}
		})
	}
}

func TestSettingsWideCenteredMaxWidthColumn(t *testing.T) {
	const (
		winW = float32(1440)
		winH = float32(900)
		tol  = float32(1.0)
	)
	paneW := winW - settingsSidebarWidth
	wantColLeft := settingsSidebarWidth + (paneW-settingsContentMaxWidth)/2

	t.Run("embedded_centered_and_aligned", func(t *testing.T) {
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		w := New(SettingsDeps{Config: cfg})
		w.goos = "darwin"
		tt := ui.NewTester(w.EmbeddedView(), winW, winH)
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
		tt.Frame()

		header, ok := tt.Find("Settings Header")
		if !ok {
			t.Fatal("missing Settings Header")
		}
		assertDIPNear(t, "embedded header.W", header.W, paneW, tol)

		title, ok := tt.Find("Settings Page Title")
		if !ok {
			t.Fatal("missing Settings Page Title")
		}
		secHeader, ok := tt.Find("Appearance & Language")
		if !ok {
			t.Fatal("missing Appearance & Language section header")
		}
		card0, ok := tt.Find("Settings Card " + sectionID(PageGeneral, "Appearance & Language") + " 0")
		if !ok {
			t.Fatal("missing Appearance & Language card 0")
		}
		langIcon, ok := tt.Find("Row Icon Language")
		if !ok {
			t.Fatal("missing Row Icon Language")
		}
		wantEmbeddedInnerLeft := wantColLeft + settingsEmbeddedCardPadX
		assertDIPNear(t, "embedded card0.W", card0.W, settingsContentMaxWidth, tol)
		assertDIPNear(t, "embedded card0.Left", card0.X, wantColLeft, tol)
		assertDIPNear(t, "embedded title.Left", title.X, wantEmbeddedInnerLeft, tol)
		assertDIPNear(t, "embedded secHeader.Left", secHeader.X, wantEmbeddedInnerLeft, tol)
		assertDIPNear(t, "embedded langIcon.Left", langIcon.X, wantEmbeddedInnerLeft, tol)

		// Search results card shares the same centered max-width column, and count aligns to inner rail.
		w.searchQuery.Set("language")
		tt.Frame()
		resCard, ok := tt.Find("Settings Search Results Card")
		if !ok {
			t.Fatal("missing Settings Search Results Card")
		}
		resCount, ok := tt.Find("Settings Search Results Count")
		if !ok {
			t.Fatal("missing Settings Search Results Count")
		}
		assertDIPNear(t, "embedded searchCard.W", resCard.W, settingsContentMaxWidth, tol)
		assertDIPNear(t, "embedded searchCard.Left", resCard.X, wantColLeft, tol)
		assertDIPNear(t, "embedded searchCount.Left", resCount.X, wantEmbeddedInnerLeft, tol)
		w.searchQuery.Set("")
		tt.Frame()

		// Plugins page stays full-width for its multi-column store/installed grid, with title aligned to inner rail.
		w.SelectPage(PagePlugin)
		tt.Frame()
		pluginTitle, ok := tt.Find("Settings Page Title")
		if !ok {
			t.Fatal("missing Plugins Settings Page Title")
		}
		assertDIPNear(t, "embedded plugins title.Left", pluginTitle.X, settingsSidebarWidth+settingsContentPadX+settingsEmbeddedCardPadX, tol)
		assertReactiveClean(t, tt)
	})

	t.Run("standalone_centered_and_aligned", func(t *testing.T) {
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		w := New(SettingsDeps{Config: cfg})
		w.goos = "darwin"
		tt := ui.NewTester(w.View(), winW, winH)
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
		tt.Frame()

		title, ok := tt.Find("Settings Page Title")
		if !ok {
			t.Fatal("missing Settings Page Title")
		}
		card0, ok := tt.Find("Settings Card " + sectionID(PageGeneral, "Appearance & Language") + " 0")
		if !ok {
			t.Fatal("missing Appearance & Language card 0")
		}
		assertDIPNear(t, "standalone card0.W", card0.W, settingsContentMaxWidth, tol)
		assertDIPNear(t, "standalone card0.Left", card0.X, wantColLeft, tol)
		assertDIPNear(t, "standalone title.Left", title.X, wantColLeft+settingsCardInnerRailX, tol)
		assertReactiveClean(t, tt)
	})

	t.Run("windows_embedded_controls_stay_pinned_right", func(t *testing.T) {
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		w := New(SettingsDeps{Config: cfg})
		w.goos = "windows"
		tt := ui.NewTester(w.EmbeddedView(), winW, winH)
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{})
		tt.Frame()

		title, ok := tt.Find("Settings Page Title")
		if !ok {
			t.Fatal("missing Settings Page Title")
		}
		card0, ok := tt.Find("Settings Card " + sectionID(PageGeneral, "Appearance & Language") + " 0")
		if !ok {
			t.Fatal("missing Appearance & Language card 0")
		}
		closeBtn, ok := tt.Find("Close Window")
		if !ok {
			t.Fatal("missing Close Window")
		}
		assertDIPNear(t, "win card0.W", card0.W, settingsContentMaxWidth, tol)
		assertDIPNear(t, "win card0.Left", card0.X, wantColLeft, tol)
		assertDIPNear(t, "win title.Left", title.X, wantColLeft+settingsEmbeddedCardPadX, tol)
		assertDIPNear(t, "win close.Right", closeBtn.X+closeBtn.W, winW-studio.CustomHeaderRightPad, tol)
		assertDIPNear(t, "win close.CenterY", closeBtn.Y+closeBtn.H/2, 40, tol)
		assertReactiveClean(t, tt)
	})
}

func TestSettingsEmbeddedInnerRailAlignmentAllPagesAndCompact(t *testing.T) {
	const tol float32 = 1.0

	t.Run("wide_embedded_all_pages_and_sections", func(t *testing.T) {
		cfg, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		w := New(SettingsDeps{
			Config:      cfg,
			Keybinds:    keybind.NewManager(dir),
			KeybindsDir: dir,
			Extras:      &stubExtras{PlatformExtras: platform.NewPlatformExtras(), liveText: true, forceTouch: true},
		})
		w.goos = "darwin"
		const winW, winH float32 = 1040, 820
		tt := ui.NewTester(w.EmbeddedView(), winW, winH)
		t.Cleanup(tt.Close)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})

		wantCardLeft := settingsSidebarWidth + settingsContentPadX
		wantInnerLeft := wantCardLeft + settingsEmbeddedCardPadX

		for _, p := range w.Pages() {
			w.SelectPage(p.ID)
			tt.Frame()

			pt, ok := tt.Find("Settings Page Title")
			if !ok {
				t.Fatalf("page %q missing Settings Page Title", p.ID)
			}
			assertDIPNear(t, p.ID+".pageTitle.Left", pt.X, wantInnerLeft, tol)

			for _, sec := range p.Sections {
				if sec.Title == "" || (sec.Visible != nil && !sec.Visible()) {
					continue
				}
				sh, ok := tt.Find(sec.Title)
				if !ok {
					continue
				}
				assertDIPNear(t, p.ID+".section("+sec.Title+").Left", sh.X, wantInnerLeft, tol)
				if !sec.Frameless {
					if card, ok := tt.Find("Settings Card " + sec.ID + " 0"); ok {
						assertDIPNear(t, p.ID+".card("+sec.Title+").Left", card.X, wantCardLeft, tol)
					}
				}
			}
		}

		// Plugin page "Developer & System" heading also aligns with the embedded inner rail.
		w.SelectPage(PagePlugin)
		tt.Frame()
		if devSec, ok := tt.Find(i18n.T("settings.plugin.developerSystem")); ok {
			assertDIPNear(t, "plugin.developerSystem.Left", devSec.X, wantInnerLeft, tol)
		}
		assertReactiveClean(t, tt)
	})

	t.Run("compact_level1_root_and_groups", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			embedded  bool
			wantInset float32
		}{
			{name: "embedded", embedded: true, wantInset: settingsEmbeddedCardPadX},
			{name: "standalone", embedded: false, wantInset: settingsCardInnerRailX},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cfg, err := config.OpenStore("")
				if err != nil {
					t.Fatal(err)
				}
				w := New(SettingsDeps{Config: cfg})
				w.goos = "darwin"
				view := w.View()
				if tc.embedded {
					view = w.EmbeddedView()
				}
				tt := ui.NewTester(view, 402, 874)
				t.Cleanup(tt.Close)
				tt.Frame()

				card0, ok := tt.Find("Compact Category Group 0")
				if !ok {
					t.Fatal("missing Compact Category Group 0")
				}
				wantInnerLeft := card0.X + tc.wantInset

				rootTitle, ok := tt.Find("Settings Compact Root Title")
				if !ok {
					t.Fatal("missing Settings Compact Root Title")
				}
				assertDIPNear(t, "compactRootTitle.Left", rootTitle.X, wantInnerLeft, tol)

				genBadge, ok := tt.Find("Compact Category Badge " + PageGeneral)
				if !ok {
					t.Fatal("missing Compact Category Badge general")
				}
				assertDIPNear(t, "compactGeneralBadge.Left", genBadge.X, wantInnerLeft, tol)

				pbGroup, ok := tt.Find("Sidebar Group Label Playback")
				if !ok {
					t.Fatal("missing Sidebar Group Label Playback")
				}
				assertDIPNear(t, "compactPlaybackGroup.Left", pbGroup.X, wantInnerLeft, tol)
				assertReactiveClean(t, tt)
			})
		}
	})
}
