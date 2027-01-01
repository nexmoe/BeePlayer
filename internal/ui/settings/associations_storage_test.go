package settings

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

type mockAssocStorageExtras struct {
	platform.PlatformExtras

	appliedReqs          []platform.FileAssociationRequest
	applyErr             error
	refreshIconCalls     int
	refreshErr           error
	openDefaultAppsCalls int
	openAppsErr          error
	queriedExts          [][]string
	defaultMap           map[string]bool
	openedDirs           []string
	openDirErr           error
}

var _ platform.FileAssociationExtras = (*mockAssocStorageExtras)(nil)

func (m *mockAssocStorageExtras) ApplyFileAssociations(req platform.FileAssociationRequest) error {
	m.appliedReqs = append(m.appliedReqs, req)
	return m.applyErr
}

func (m *mockAssocStorageExtras) RefreshFileIcons() error {
	m.refreshIconCalls++
	return m.refreshErr
}

func (m *mockAssocStorageExtras) OpenDefaultAppsSettings() error {
	m.openDefaultAppsCalls++
	return m.openAppsErr
}

func (m *mockAssocStorageExtras) QueryDefaultExtensions(exts []string) map[string]bool {
	m.queriedExts = append(m.queriedExts, slices.Clone(exts))
	res := make(map[string]bool, len(exts))
	for _, ext := range exts {
		res[ext] = m.defaultMap[ext]
	}
	return res
}

func (m *mockAssocStorageExtras) OpenInFileManager(path string) error {
	m.openedDirs = append(m.openedDirs, path)
	return m.openDirErr
}

func TestGroupedSidebarNavigationToStorageAndAssociations(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	extras := &mockAssocStorageExtras{
		PlatformExtras: platform.NewPlatformExtras(),
		defaultMap:     map[string]bool{"mp4": true, "mkv": true},
	}
	w := New(SettingsDeps{
		Config: cfg,
		Extras: extras,
	})

	tt := ui.NewTester(w.View(), 960, 720)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	// Top-level Library entry and all 3 macOS static sidebar groups are visible.
	for _, g := range []string{"Library", "Playback", "System & Files", "Extensions & Tools"} {
		if !tt.HasText(g) {
			t.Fatalf("expected sidebar label %q", g)
		}
	}

	// Click Storage in sidebar -> Storage page renders Default Folders & Capture & Recording.
	if err := tt.Click("Storage"); err != nil {
		t.Fatalf("click Storage sidebar item: %v", err)
	}
	tt.Frame()
	if got := w.selectedPage.Peek(); got != PageStorage {
		t.Fatalf("selectedPage = %q, want %q", got, PageStorage)
	}
	if !tt.HasText("Default Folders") || !tt.HasText("Default Open Folder") {
		t.Fatalf("Storage page did not render Default Folders")
	}

	// Click Associations in sidebar -> Associations page renders File Extensions.
	if err := tt.Click("Associations"); err != nil {
		t.Fatalf("click Associations sidebar item: %v", err)
	}
	tt.Frame()
	if got := w.selectedPage.Peek(); got != PageAssociations {
		t.Fatalf("selectedPage = %q, want %q", got, PageAssociations)
	}
	if !tt.HasText("File Extensions") || !tt.HasText("Associated formats") {
		t.Fatalf("Associations page did not render File Extensions")
	}

	assertReactiveClean(t, tt)
}

func TestAssociationsPageFullWorkflow(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "prefs.json")
	cfg, err := config.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	extras := &mockAssocStorageExtras{
		PlatformExtras: platform.NewPlatformExtras(),
		defaultMap:     map[string]bool{"3g2": true, "mp4": true, "mkv": true},
	}
	w := New(SettingsDeps{
		Config: cfg,
		Extras: extras,
	})
	w.SelectPage(PageAssociations)

	tt := ui.NewTester(w.View(), 960, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	as := w.Associations()
	allBuiltIn := config.AllKnownAssociationExtensions(nil)
	defaultExts := config.DefaultAssociatedExtensions()
	initialExts := defaultExts
	if runtime.GOOS == "darwin" {
		initialExts = nil
	}

	// Icon style selector must be completely removed.
	if tt.HasText("Icon style") || len(w.Search("Icon style")) != 0 {
		t.Fatalf("Icon style should be completely removed from Associations")
	}

	// Initial Card 1 footer shows selected count, System default legend, and Apply Associations CTA without scrolling!
	wantInitialCount := fmt.Sprintf("%d / %d selected", len(initialExts), len(allBuiltIn))
	if !tt.HasText(wantInitialCount) {
		t.Fatalf("expected initial count %q in Card 1 footer, texts=%v", wantInitialCount, tt.Texts())
	}
	if !tt.HasText("System default") {
		t.Fatalf("expected System default legend in Card 1 footer")
	}
	if applyRect, ok := tt.Find("Apply Associations"); !ok || applyRect.Y+applyRect.H > 760 {
		t.Fatalf("expected Apply Associations CTA immediately visible in Card 1 without scrolling, rect=%+v ok=%v", applyRect, ok)
	}

	// Category pills show live counts (e.g. Video (X/Y)).
	wantVideoPill := fmt.Sprintf("Video (%d/%d)", countPresent(initialExts, model.VideoExtensions), len(model.VideoExtensions))
	if !tt.HasText(wantVideoPill) {
		t.Fatalf("expected category pill %q, texts=%v", wantVideoPill, tt.Texts())
	}

	// 1. Quiet toolbar & category pills: Clear -> Video -> Audio -> Subtitles -> Playlists -> Select All -> Defaults.
	if err := tt.Click("Clear"); err != nil {
		t.Fatalf("click Clear: %v", err)
	}
	tt.Frame()
	if got := len(as.SelectedExtensions()); got != 0 {
		t.Fatalf("after Clear, selected count = %d, want 0", got)
	}
	if !as.HasPendingChanges() || !tt.HasText("Unsaved changes · 0 selected") {
		t.Fatalf("expected pending changes pill after Clear, texts=%v", tt.Texts())
	}

	if err := tt.Click("Select Video"); err != nil {
		t.Fatalf("click Video: %v", err)
	}
	tt.Frame()
	if !allPresent(as.SelectedExtensions(), model.VideoExtensions) {
		t.Fatalf("expected all video extensions selected after clicking Video")
	}
	if len(as.SelectedExtensions()) != len(model.VideoExtensions) {
		t.Fatalf("expected only video extensions (%d), got %d", len(model.VideoExtensions), len(as.SelectedExtensions()))
	}

	if err := tt.Click("Select Audio"); err != nil {
		t.Fatalf("click Audio: %v", err)
	}
	tt.Frame()
	if !allPresent(as.SelectedExtensions(), model.AudioExtensions) {
		t.Fatalf("expected audio extensions added after clicking Audio")
	}

	if err := tt.Click("Select Subtitles"); err != nil {
		t.Fatalf("click Subtitles: %v", err)
	}
	tt.Frame()
	if !allPresent(as.SelectedExtensions(), model.SubtitleExtensions) {
		t.Fatalf("expected subtitle extensions added after clicking Subtitles")
	}

	if err := tt.Click("Select Playlists"); err != nil {
		t.Fatalf("click Playlists: %v", err)
	}
	tt.Frame()
	if !allPresent(as.SelectedExtensions(), model.PlaylistExtensions) {
		t.Fatalf("expected playlist extensions added after clicking Playlists")
	}

	// Toggle Video off again to verify category toggle behavior.
	if err := tt.Click("Select Video"); err != nil {
		t.Fatalf("toggle Video off: %v", err)
	}
	tt.Frame()
	if slices.Contains(as.SelectedExtensions(), "mp4") {
		t.Fatalf("expected mp4 unchecked after toggling Video off")
	}

	if err := tt.Click("Select All"); err != nil {
		t.Fatalf("click Select All: %v", err)
	}
	tt.Frame()
	if got := len(as.SelectedExtensions()); got != len(allBuiltIn) {
		t.Fatalf("after Select All, selected = %d, want %d", got, len(allBuiltIn))
	}

	if err := tt.Click("Defaults"); err != nil {
		t.Fatalf("click Defaults: %v", err)
	}
	tt.Frame()
	if !slices.Equal(as.SelectedExtensions(), defaultExts) {
		t.Fatalf("after Defaults, selected mismatch")
	}

	// 2. Filter input + individual extension toggle.
	as.filterQuery.Set("mkv")
	tt.Frame()
	if !tt.HasText(".mkv") {
		t.Fatalf("expected .mkv visible when filtering by mkv")
	}
	if tt.HasText(".3g2") {
		t.Fatalf("expected .3g2 hidden when filtering by mkv")
	}
	if err := tt.Click(".mkv"); err != nil {
		t.Fatalf("toggle .mkv chip: %v", err)
	}
	tt.Frame()
	if slices.Contains(as.SelectedExtensions(), "mkv") {
		t.Fatalf("expected mkv unchecked after clicking .mkv")
	}
	if err := tt.Click(".mkv"); err != nil {
		t.Fatalf("re-check .mkv chip: %v", err)
	}
	tt.Frame()
	if !slices.Contains(as.SelectedExtensions(), "mkv") {
		t.Fatalf("expected mkv re-checked after second click")
	}

	as.filterQuery.Set("zzzz-no-match")
	tt.Frame()
	if !tt.HasText("No matching extensions") {
		t.Fatalf("expected empty filter state text")
	}
	as.filterQuery.Set("")
	tt.Frame()

	// 3. Custom extensions: add invalid, add valid .beeclip, verify persisted & auto-checked.
	as.customExtInput.Set("bad ext!")
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Add Custom Extension", 12); !ok {
		t.Fatalf("Add Custom Extension button not found")
	}
	if err := tt.Click("Add Custom Extension"); err != nil {
		t.Fatalf("click Add Custom Extension (invalid): %v", err)
	}
	tt.Frame()
	if len(as.CustomExtensions()) != 0 {
		t.Fatalf("invalid custom extension should not be added")
	}

	as.customExtInput.Set(".beeclip")
	as.customDescInput.Set("BeePlayer Custom Clip")
	tt.Frame()
	if err := tt.Click("Add Custom Extension"); err != nil {
		t.Fatalf("click Add Custom Extension (.beeclip): %v", err)
	}
	tt.Frame()
	if got := as.CustomExtensions(); len(got) != 1 || got[0].Extension != "beeclip" || got[0].Description != "BeePlayer Custom Clip" {
		t.Fatalf("custom extensions = %+v, want beeclip", got)
	}
	if !slices.Contains(as.SelectedExtensions(), "beeclip") {
		t.Fatalf("new custom extension .beeclip should be auto-checked")
	}
	if persisted := config.ReadFileAssociations(cfg); len(persisted.CustomExtensions) != 1 || persisted.CustomExtensions[0].Extension != "beeclip" {
		t.Fatalf("custom extension did not persist to config: %+v", persisted.CustomExtensions)
	}

	// Open file dialog filter: expand, save, reset.
	if _, ok := scrollUntilVisible(tt, "Open file dialog filter", 12); !ok {
		t.Fatalf("Open file dialog filter disclosure not found")
	}
	if err := tt.Click("Open file dialog filter"); err != nil {
		t.Fatalf("expand Open file dialog filter: %v", err)
	}
	tt.Frame()
	as.openDialogRaw.Set(".mp4, mkv")
	tt.Frame()
	if err := tt.Click("Save Open Dialog Filter"); err != nil {
		t.Fatalf("click Save Open Dialog Filter: %v", err)
	}
	tt.Frame()
	if got := config.ReadFileAssociations(cfg).OpenDialogExtensions; !slices.Equal(got, []string{"mkv", "mp4"}) {
		t.Fatalf("OpenDialogExtensions = %v, want [mkv mp4]", got)
	}
	if err := tt.Click("Reset Open Dialog Filter"); err != nil {
		t.Fatalf("click Reset Open Dialog Filter: %v", err)
	}
	tt.Frame()
	if got := config.ReadFileAssociations(cfg).OpenDialogExtensions; len(got) != 0 {
		t.Fatalf("OpenDialogExtensions after Reset = %v, want empty", got)
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatalf("close Open file dialog filter modal: %v", err)
	}
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	// 4. Apply Associations right inside Card 1 footer clears pending changes and uses unified default icon style.
	tt.Scroll(ui.Point{X: 600, Y: 360}, 0, -1000)
	tt.Frame()
	if err := tt.Click("Apply Associations"); err != nil {
		t.Fatalf("click Apply Associations: %v", err)
	}
	registered := fmt.Sprintf("Registered %d formats. BeePlayer is the default for %d of them.",
		len(as.SelectedExtensions()), countPresent(as.SelectedExtensions(), []string{"3g2", "mp4", "mkv"}))
	wantStatus := "Applied file associations"
	if runtime.GOOS == "windows" {
		wantStatus = registered
	}
	waitForStatus := func(text string) {
		t.Helper()
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
			tt.Frame()
			if tt.HasText(text) {
				return
			}
		}
		t.Fatalf("missing %q, texts=%v", text, tt.Texts())
	}
	waitForStatus(wantStatus)
	if runtime.GOOS == "windows" && !tt.HasText("Open Windows Settings") {
		t.Fatal("missing shortcut to finish choosing defaults in Windows")
	}
	if len(extras.appliedReqs) != 1 {
		t.Fatalf("expected 1 ApplyFileAssociations call, got %d", len(extras.appliedReqs))
	}
	if extras.appliedReqs[0].IconStyle != unifiedAssocIconStyle {
		t.Fatalf("ApplyFileAssociations IconStyle = %q, want %q", extras.appliedReqs[0].IconStyle, unifiedAssocIconStyle)
	}
	if !slices.Contains(extras.appliedReqs[0].Extensions, "beeclip") {
		t.Fatalf("ApplyFileAssociations request missing custom .beeclip")
	}
	if as.HasPendingChanges() {
		t.Fatalf("expected hasPendingChanges to clear after Apply Associations")
	}

	// Given some formats still open with another player, when the user applies
	// the selection, then BeePlayer reports the count without launching Settings.
	extras.applyErr = fmt.Errorf("windows settings: %w", platform.ErrUserActionRequired)
	if err := tt.Click("Apply Associations"); err != nil {
		t.Fatalf("click Apply Associations (ErrUserActionRequired): %v", err)
	}
	waitForStatus(registered)
	if !tt.HasText("Open Windows Settings") || extras.openDefaultAppsCalls != 0 {
		t.Fatal("the shortcut to Windows Settings should be optional")
	}
	extras.applyErr = nil

	// Card 3 System & Maintenance actions.
	if _, ok := scrollUntilVisible(tt, "Open Default Apps…", 14); !ok {
		t.Fatalf("Open Default Apps… button not found")
	}
	if err := tt.Click("Open Default Apps…"); err != nil {
		t.Fatalf("click Open Default Apps…: %v", err)
	}
	tt.Frame()
	if extras.openDefaultAppsCalls != 1 {
		t.Fatalf("openDefaultAppsCalls = %d, want 1", extras.openDefaultAppsCalls)
	}

	// Given a system settings session, when the user changes a format and
	// returns, then the picker reflects that choice without a manual refresh.
	tt.SetWindowActive(false)
	tt.Frame()
	extras.defaultMap["3gp"] = true
	tt.SetWindowActive(true)
	waitForStatus("Default indicator .3gp")
	waitForStatus("Refreshed system status")

	// Test error feedback when OpenDefaultAppsSettings returns an error.
	extras.openAppsErr = errors.New("settings unavailable")
	if err := tt.Click("Open Default Apps…"); err != nil {
		t.Fatalf("click Open Default Apps… (error): %v", err)
	}
	tt.Frame()
	if as.statusTone.Peek() != "error" || as.statusMsg.Peek() != "settings unavailable" {
		t.Fatalf("expected error status, got msg=%q tone=%q", as.statusMsg.Peek(), as.statusTone.Peek())
	}
	extras.openAppsErr = nil

	if _, ok := scrollUntilVisible(tt, "Refresh Now", 10); !ok {
		t.Fatalf("Refresh Now button not found")
	}
	if err := tt.Click("Refresh Now"); err != nil {
		t.Fatalf("click Refresh Now: %v", err)
	}
	tt.Frame()
	if len(extras.queriedExts) == 0 || !as.DefaultStatus()["3g2"] {
		t.Fatalf("expected Refresh Now to populate defaultStatus from QueryDefaultExtensions")
	}

	if err := tt.Click("Rebuild Icon Cache"); err != nil {
		t.Fatalf("click Rebuild Icon Cache: %v", err)
	}
	tt.Frame()
	if extras.refreshIconCalls != 1 {
		t.Fatalf("refreshIconCalls = %d, want 1", extras.refreshIconCalls)
	}

	// Remove custom extension .beeclip via removable chip X button and verify removal persists.
	tt.Scroll(ui.Point{X: 600, Y: 360}, 0, -400)
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Remove .beeclip", 12); !ok {
		t.Fatalf("Remove .beeclip button not found")
	}
	if err := tt.Click("Remove .beeclip"); err != nil {
		t.Fatalf("click Remove .beeclip: %v", err)
	}
	tt.Frame()
	if len(as.CustomExtensions()) != 0 || slices.Contains(as.SelectedExtensions(), "beeclip") {
		t.Fatalf("expected .beeclip removed from custom and selected lists")
	}

	// 5. Explorer & Context Menu + AutoPlay switches.
	if _, ok := scrollUntilVisible(tt, "Associate with folder context menu", 14); !ok {
		t.Fatalf("Associate with folder context menu switch not found")
	}
	if err := tt.Click("Associate with folder context menu"); err != nil {
		t.Fatalf("click folder context menu switch: %v", err)
	}
	if !cfg.Bool(config.KeyAssocFolderContextMenu) {
		t.Fatalf("KeyAssocFolderContextMenu did not toggle to true")
	}
	if err := tt.Click("Show \"Add to Playlist\" menu"); err != nil {
		t.Fatalf("click playlist menu switch: %v", err)
	}
	if cfg.Bool(config.KeyAssocShowPlaylistMenu) {
		t.Fatalf("KeyAssocShowPlaylistMenu did not toggle to false")
	}
	if err := tt.Click("Show \"Play with BeePlayer\" menu"); err != nil {
		t.Fatalf("click play menu switch: %v", err)
	}
	if cfg.Bool(config.KeyAssocShowPlayMenu) {
		t.Fatalf("KeyAssocShowPlayMenu did not toggle to false")
	}

	autoPlayCases := []struct {
		label string
		key   config.Key
	}{
		{"Video files", config.KeyAssocAutoPlayVideo},
		{"Audio files", config.KeyAssocAutoPlayAudio},
		{"Audio CD", config.KeyAssocAutoPlayAudioCD},
		{"VCD", config.KeyAssocAutoPlayVCD},
		{"SVCD", config.KeyAssocAutoPlaySVCD},
		{"DVD", config.KeyAssocAutoPlayDVD},
		{"Blu-ray Disc", config.KeyAssocAutoPlayBluRay},
	}
	for _, tc := range autoPlayCases {
		if _, ok := scrollUntilVisible(tt, tc.label, 14); !ok {
			t.Fatalf("AutoPlay switch %q not found", tc.label)
		}
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click AutoPlay %q: %v", tc.label, err)
		}
		tt.Frame()
		if !cfg.Bool(tc.key) {
			t.Errorf("AutoPlay %q (%s) did not toggle to true", tc.label, tc.key)
		}
	}

	assertReactiveClean(t, tt)
}

func TestStoragePageFoldersResetNestedAndReveal(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "prefs.json")
	cfg, err := config.OpenStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	hist, err := config.OpenHistoryStore("")
	if err != nil {
		t.Fatal(err)
	}
	thumbCache, err := ffmpeg.NewCacheManager(t.TempDir(), 50)
	if err != nil {
		t.Fatal(err)
	}
	subCacheDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(subCacheDir, "cached.srt"), []byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n"), 0o600)
	artworkDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(artworkDir, "poster.jpg"), make([]byte, 128*1024), 0o600)
	pluginsDir := t.TempDir()
	pluginSandboxTmp := filepath.Join(pluginsDir, ".tmp", "io.test.demo")
	if err := os.MkdirAll(pluginSandboxTmp, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(pluginSandboxTmp, "scratch.bin"), make([]byte, 64*1024), 0o600)

	extras := &mockAssocStorageExtras{
		PlatformExtras: platform.NewPlatformExtras(),
	}
	w := New(SettingsDeps{
		Config:          cfg,
		History:         hist,
		ThumbCache:      thumbCache,
		SubCacheDir:     subCacheDir,
		ArtworkCacheDir: artworkDir,
		PluginsDir:      pluginsDir,
		Extras:          extras,
	})
	w.SelectPage(PageStorage)

	// Verify Storage section order: caches at top, folder settings at the very bottom.
	storagePage := w.pagesByID[PageStorage]
	var nonFramelessIDs []string
	for _, sec := range storagePage.Sections {
		if !sec.Frameless {
			nonFramelessIDs = append(nonFramelessIDs, sec.ID)
		}
	}
	wantOrder := []string{
		sectionID(PageStorage, "Clear Cache"),
		sectionID(PageStorage, "Streaming Cache"),
		sectionID(PageStorage, "Screenshots"),
		sectionID(PageStorage, "History"),
		sectionID(PageStorage, "Default Folders"),
		sectionID(PageStorage, "Capture & Recording"),
	}
	if !slices.Equal(nonFramelessIDs, wantOrder) {
		t.Fatalf("Storage section order = %v, want %v", nonFramelessIDs, wantOrder)
	}

	// Verify standalone Network page was dissolved into Advanced and neither holds Streaming Cache.
	if w.pagesByID[PageNetwork] != nil {
		t.Fatal("standalone Network page should be merged into Advanced")
	}
	advancedPage := w.pagesByID[PageAdvanced]
	if advancedPage == nil {
		t.Fatal("missing Advanced page")
	}
	foundNetworkSec := false
	for _, sec := range advancedPage.Sections {
		if sec.ID == sectionID(PageAdvanced, "Network") {
			foundNetworkSec = true
		}
		if sec.ID == sectionID(PageNetwork, "Cache") || sec.ID == sectionID(PageAdvanced, "Cache") {
			t.Fatal("Advanced page should not contain Cache section (relocated to Storage)")
		}
	}
	if !foundNetworkSec {
		t.Fatal("Advanced page missing merged Network section")
	}

	tt := ui.NewTester(w.View(), 960, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Verify Clear Cache & Data section is at the top of Storage and all unified cache actions work.
	for _, title := range []string{
		"Clear Cache & Data",
		"Artwork & poster cache",
		"Thumbnail cache",
		"Subtitle cache",
		"Plugin temporary cache",
		"All caches",
		"Playback history",
	} {
		if !tt.HasText(title) {
			t.Fatalf("Storage page missing cache section/item %q", title)
		}
	}
	if got := w.utilitiesState.pluginTempCacheMB.Peek(); got == "0.00 MB" {
		t.Fatalf("expected non-zero plugin temp cache size before clear, got %q", got)
	}
	if got := w.utilitiesState.totalCacheMB.Peek(); got == "0.00 MB" {
		t.Fatalf("expected non-zero total cache size before clear, got %q", got)
	}
	if _, ok := scrollUntilVisible(tt, "Clear Plugin Cache", 12); !ok {
		t.Fatal("Clear Plugin Cache button not visible")
	}
	if err := tt.Click("Clear Plugin Cache"); err != nil {
		t.Fatalf("click Clear Plugin Cache: %v", err)
	}
	tt.Frame()
	if info, err := os.Stat(pluginSandboxTmp); err != nil || !info.IsDir() {
		t.Fatalf("expected plugin sandbox root dir %q to remain intact, err=%v", pluginSandboxTmp, err)
	}
	if entries, _ := os.ReadDir(pluginSandboxTmp); len(entries) != 0 {
		t.Fatalf("expected plugin temp cache dir emptied, got %d entries", len(entries))
	}
	if got := w.utilitiesState.pluginTempCacheMB.Peek(); got != "0.00 MB" {
		t.Fatalf("expected plugin temp cache 0.00 MB after clear, got %q", got)
	}

	// Repopulate plugin temp file and test Clear All Caches in one click.
	_ = os.WriteFile(filepath.Join(pluginSandboxTmp, "scratch2.bin"), make([]byte, 64*1024), 0o600)
	w.utilitiesState.RefreshStats()
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Clear All Caches", 12); !ok {
		t.Fatal("Clear All Caches button not visible")
	}
	if err := tt.Click("Clear All Caches"); err != nil {
		t.Fatalf("click Clear All Caches: %v", err)
	}
	tt.Frame()
	if entries, _ := os.ReadDir(artworkDir); len(entries) != 0 {
		t.Fatalf("expected artwork cache emptied by Clear All Caches, got %d entries", len(entries))
	}
	if entries, _ := os.ReadDir(subCacheDir); len(entries) != 0 {
		t.Fatalf("expected subtitle cache emptied by Clear All Caches, got %d entries", len(entries))
	}
	if entries, _ := os.ReadDir(pluginSandboxTmp); len(entries) != 0 {
		t.Fatalf("expected plugin temp cache emptied by Clear All Caches, got %d entries", len(entries))
	}
	if got := w.utilitiesState.totalCacheMB.Peek(); got != "0.00 MB" {
		t.Fatalf("expected total cache 0.00 MB after Clear All Caches, got %q", got)
	}

	if _, ok := scrollUntilVisible(tt, "Clear History", 12); !ok {
		t.Fatal("Clear History button not visible")
	}
	if err := tt.Click("Clear History"); err != nil {
		t.Fatalf("click Clear History: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Playback history cleared.") {
		t.Fatalf("expected unified feedback toast after clearing history, texts=%v", tt.Texts())
	}

	// Verify Streaming Playback Cache section renders on Storage and binds live to config.
	for _, title := range []string{
		"Streaming Playback Cache",
		"Enable cache",
		"Maximum cache size",
		"Seconds to prefetch",
		"Show buffering indicator",
		"Show seeking indicator",
	} {
		if _, ok := scrollUntilVisible(tt, title, 20); !ok {
			t.Fatalf("Storage page missing Streaming Cache item %q", title)
		}
	}
	tt.Scroll(ui.Point{X: 600, Y: 360}, 0, -400)
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Enable cache", 12); !ok {
		t.Fatal("Enable cache switch not visible")
	}
	if err := tt.Click("Enable cache"); err != nil {
		t.Fatalf("click Enable cache: %v", err)
	}
	tt.Frame()
	if cfg.Bool(config.KeyEnableCache) {
		t.Fatal("expected KeyEnableCache=false after toggle on Storage page")
	}

	// Verify Screenshots & History sections sit above directory settings.
	for _, title := range []string{
		"Screenshots",
		"Save screenshot to file",
		"History",
		"Enable playback history",
	} {
		if _, ok := scrollUntilVisible(tt, title, 24); !ok {
			t.Fatalf("Storage page missing section/item %q", title)
		}
	}

	// Scroll down to Default Folders at the bottom and verify all 4 rows.
	for _, title := range []string{
		"Default Open Folder",
		"Temporary Storage",
		"Playlists",
		"Subtitles & Downloads",
	} {
		if _, ok := scrollUntilVisible(tt, title, 24); !ok {
			t.Fatalf("Storage page missing Default Folder row %q", title)
		}
	}

	// Edit Default Open Folder path and click Reset inside the edit modal to restore OS default.
	customOpen := filepath.Join(t.TempDir(), "custom-open")
	if err := cfg.Set(config.KeyDefaultOpenFolder, customOpen); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Default Open Folder", 12); !ok {
		t.Fatalf("Default Open Folder row not found")
	}
	if err := tt.Click("Default Open Folder"); err != nil {
		t.Fatalf("open Default Open Folder modal: %v", err)
	}
	tt.Frame()
	if got := config.ConfiguredStorageFolder(cfg, config.StorageDefaultOpen); got != customOpen {
		t.Fatalf("ConfiguredStorageFolder(DefaultOpen) = %q, want %q", got, customOpen)
	}
	if err := tt.Click("Reset Default Open Folder"); err != nil {
		t.Fatalf("click Reset Default Open Folder: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("close Default Open Folder modal: %v", err)
	}
	tt.Frame()
	if got := cfg.String(config.KeyDefaultOpenFolder); got != "" {
		t.Fatalf("KeyDefaultOpenFolder after Reset = %q, want empty override", got)
	}
	if got := config.ConfiguredStorageFolder(cfg, config.StorageDefaultOpen); got != config.DefaultStorageFolder(config.StorageDefaultOpen) {
		t.Fatalf("ConfiguredStorageFolder after Reset = %q, want default %q", got, config.DefaultStorageFolder(config.StorageDefaultOpen))
	}

	// Set a non-existent folder for Playlists and click Open -> creates dir and reveals via Extras.
	playlistDir := filepath.Join(t.TempDir(), "nested", "playlists")
	if err := cfg.Set(config.KeyPlaylistFolder, playlistDir); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Playlists", 12); !ok {
		t.Fatalf("Playlists row not found")
	}
	if err := tt.Click("Playlists"); err != nil {
		t.Fatalf("open Playlists modal: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Open Playlists"); err != nil {
		t.Fatalf("click Open Playlists: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("close Playlists modal: %v", err)
	}
	tt.Frame()
	if info, statErr := os.Stat(playlistDir); statErr != nil || !info.IsDir() {
		t.Fatalf("expected Open Playlists to create %q, err=%v", playlistDir, statErr)
	}
	if len(extras.openedDirs) != 1 || extras.openedDirs[0] != playlistDir {
		t.Fatalf("openedDirs = %v, want [%q]", extras.openedDirs, playlistDir)
	}

	// Scroll to Capture & Recording section at the very bottom and verify all 5 rows + Reset Screenshots + 3 nested switches.
	customShots := filepath.Join(t.TempDir(), "shots")
	if err := cfg.Set(config.KeyScreenshotFolder, customShots); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Video Recording", 18); !ok {
		t.Fatalf("Capture & Recording section not scrolled into view")
	}
	shotBtn, ok := tt.AccessByRole(ui.RoleButton, "Screenshots")
	if !ok {
		t.Fatalf("Screenshots button row not found")
	}
	tt.ClickAt(ui.Point{X: shotBtn.Bounds.X + shotBtn.Bounds.W/2, Y: shotBtn.Bounds.Y + shotBtn.Bounds.H/2})
	tt.Frame()
	if err := tt.Click("Reset Screenshots"); err != nil {
		t.Fatalf("click Reset Screenshots: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("close Screenshots modal: %v", err)
	}
	tt.Frame()
	if got := cfg.String(config.KeyScreenshotFolder); got != "~/Pictures/Screenshots" {
		t.Fatalf("KeyScreenshotFolder after Reset = %q, want ~/Pictures/Screenshots", got)
	}

	// Verify all 5 Capture & Recording titles exist when scrolled.
	for _, title := range []string{
		"Screenshots",
		"Video Recording",
		"Audio Recording",
		"Media Stream Recording",
		"Live Stream Capture",
	} {
		if _, ok := scrollUntilVisible(tt, title, 18); !ok {
			t.Fatalf("Storage page missing Capture & Recording row %q", title)
		}
	}

	// Toggle all 3 nested "Save alongside playing media when writable" switches cleanly.
	tt.Scroll(ui.Point{X: 600, Y: 360}, 0, -4000)
	tt.Frame()
	nestedKeys := []config.Key{
		config.KeyScreenshotSaveToMediaDir,
		config.KeyRecordVideoSaveToMediaDir,
		config.KeyRecordAudioSaveToMediaDir,
	}
	for idx, key := range nestedKeys {
		var clicked bool
		for step := 0; step < 36; step++ {
			var matches []ui.AccessInfo
			for _, info := range tt.AccessAll() {
				if info.Role == ui.RoleSwitch && info.Name == "Save alongside playing media when writable" {
					matches = append(matches, info)
				}
			}
			if idx < len(matches) {
				b := matches[idx].UnclippedBounds
				if b.H > 0 && b.Y >= 56 && b.Y+b.H <= 720 {
					tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
					tt.Frame()
					clicked = true
					break
				}
			}
			tt.Scroll(ui.Point{X: 600, Y: 360}, 0, 180)
			tt.Frame()
		}
		if !clicked {
			t.Fatalf("could not locate nested switch #%d (%s)", idx, key)
		}
		if !cfg.Bool(key) {
			t.Errorf("nested switch #%d (%s) did not toggle to true", idx, key)
		}
	}

	assertReactiveClean(t, tt)
}

func TestAssociationConfirmation(t *testing.T) {
	t.Run("user picks one format on a new Mac without requesting every other type", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("macOS requests a confirmation for each change")
		}
		// Given the user has never picked formats on this Mac.
		cfg, err := config.OpenStore(filepath.Join(t.TempDir(), "prefs.json"))
		if err != nil {
			t.Fatal(err)
		}
		w := New(SettingsDeps{Config: cfg, Extras: platform.NewPlatformExtras()})
		w.SelectPage(PageAssociations)
		tt := ui.NewTester(w.View(), 960, 760)
		t.Cleanup(tt.Close)
		tt.Frame()
		// When they choose one format in Associations.
		if _, ok := scrollUntilVisible(tt, ".3gp", 8); !ok {
			t.Fatal(".3gp toggle not found in Associations")
		}
		if err := tt.Click(".3gp"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		// Then only that format is selected for their next confirmation.
		if got := config.ReadFileAssociations(cfg).Extensions; !slices.Equal(got, []string{"3gp"}) || !tt.HasText("Unsaved changes · 1 selected") {
			t.Fatalf("unexpected selection: %v", got)
		}
	})
}
