package settings

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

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

	// All 5 macOS static sidebar groups are visible.
	for _, g := range []string{"Media & Sync", "Playback", "Controls", "System & Files", "Extensions & Tools"} {
		if !tt.HasText(g) {
			t.Fatalf("expected sidebar group header %q", g)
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

	// Icon style selector must be completely removed.
	if tt.HasText("Icon style") || len(w.Search("Icon style")) != 0 {
		t.Fatalf("Icon style should be completely removed from Associations")
	}

	// Initial Card 1 footer shows selected count, System default legend, and Apply Associations CTA without scrolling!
	wantInitialCount := fmt.Sprintf("%d / %d selected", len(defaultExts), len(allBuiltIn))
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
	wantVideoPill := fmt.Sprintf("Video (%d/%d)", countPresent(defaultExts, model.VideoExtensions), len(model.VideoExtensions))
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

	// 4. Apply Associations right inside Card 1 footer clears pending changes and uses unified default icon style.
	tt.Scroll(ui.Point{X: 600, Y: 360}, 0, -1000)
	tt.Frame()
	if err := tt.Click("Apply Associations"); err != nil {
		t.Fatalf("click Apply Associations: %v", err)
	}
	tt.Frame()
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
	if !tt.HasText("Applied file associations") {
		t.Fatalf("expected positive status banner after Apply Associations")
	}

	// Test ErrUserActionRequired calm info guidance.
	extras.applyErr = fmt.Errorf("windows settings: %w", platform.ErrUserActionRequired)
	if err := tt.Click("Apply Associations"); err != nil {
		t.Fatalf("click Apply Associations (ErrUserActionRequired): %v", err)
	}
	tt.Frame()
	if !tt.HasText("System Default Apps settings opened") || as.statusTone.Peek() != "info" {
		t.Fatalf("expected calm info guidance for ErrUserActionRequired, msg=%q tone=%q", as.statusMsg.Peek(), as.statusTone.Peek())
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

	extras := &mockAssocStorageExtras{
		PlatformExtras: platform.NewPlatformExtras(),
	}
	w := New(SettingsDeps{
		Config:      cfg,
		History:     hist,
		ThumbCache:  thumbCache,
		SubCacheDir: subCacheDir,
		Extras:      extras,
	})
	w.SelectPage(PageStorage)

	tt := ui.NewTester(w.View(), 960, 760)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Verify Default Folders section renders all 4 rows.
	for _, title := range []string{
		"Default Open Folder",
		"Temporary Storage",
		"Playlists",
		"Subtitles & Downloads",
	} {
		if !tt.HasText(title) {
			t.Fatalf("Storage page missing Default Folder row %q", title)
		}
	}

	// Edit Default Open Folder path and click Reset to restore OS default.
	customOpen := filepath.Join(t.TempDir(), "custom-open")
	if err := cfg.Set(config.KeyDefaultOpenFolder, customOpen); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := config.ConfiguredStorageFolder(cfg, config.StorageDefaultOpen); got != customOpen {
		t.Fatalf("ConfiguredStorageFolder(DefaultOpen) = %q, want %q", got, customOpen)
	}
	if err := tt.Click("Reset Default Open Folder"); err != nil {
		t.Fatalf("click Reset Default Open Folder: %v", err)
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
	if err := tt.Click("Open Playlists"); err != nil {
		t.Fatalf("click Open Playlists: %v", err)
	}
	tt.Frame()
	if info, statErr := os.Stat(playlistDir); statErr != nil || !info.IsDir() {
		t.Fatalf("expected Open Playlists to create %q, err=%v", playlistDir, statErr)
	}
	if len(extras.openedDirs) != 1 || extras.openedDirs[0] != playlistDir {
		t.Fatalf("openedDirs = %v, want [%q]", extras.openedDirs, playlistDir)
	}

	// Scroll to Capture & Recording section and verify all 5 rows + Reset Screenshots + 3 nested switches.
	customShots := filepath.Join(t.TempDir(), "shots")
	if err := cfg.Set(config.KeyScreenshotFolder, customShots); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Reset Screenshots", 14); !ok {
		t.Fatalf("Reset Screenshots button not found")
	}
	if err := tt.Click("Reset Screenshots"); err != nil {
		t.Fatalf("click Reset Screenshots: %v", err)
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

	// Verify moved Screenshots, History, and Clear Cache & Data sections render in Storage and actions work cleanly.
	for _, title := range []string{
		"Screenshots",
		"Save screenshot to file",
		"History",
		"Enable playback history",
		"Clear Cache & Data",
		"Thumbnail cache",
		"Subtitle cache",
		"Playback history",
	} {
		if _, ok := scrollUntilVisible(tt, title, 32); !ok {
			t.Fatalf("Storage page missing Storage section/item %q", title)
		}
	}
	if err := tt.Click("Clear Thumbnail Cache"); err != nil {
		t.Fatalf("click Clear Thumbnail Cache: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Clear Subtitle Cache"); err != nil {
		t.Fatalf("click Clear Subtitle Cache: %v", err)
	}
	tt.Frame()
	if entries, _ := os.ReadDir(subCacheDir); len(entries) != 0 {
		t.Fatalf("expected subtitle cache dir emptied from Storage page, got %d entries", len(entries))
	}
	if err := tt.Click("Clear History"); err != nil {
		t.Fatalf("click Clear History: %v", err)
	}
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Storage Status Banner", 8); !ok {
		t.Fatalf("expected Storage Status Banner after clearing history")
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
		for step := 0; step < 24; step++ {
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

func TestAboutPageVidBeeLayoutAndActions(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	var checkedUpdates int
	var openedURLs []string
	w := New(SettingsDeps{
		Config:            cfg,
		Version:           "0.2.0",
		MPVVersion:        "0.41.0",
		FFmpegVersion:     "8.0.1",
		OnCheckForUpdates: func() { checkedUpdates++ },
	})
	w.About().openExternal = func(url string) {
		openedURLs = append(openedURLs, url)
	}
	w.SelectPage(PageAbout)

	tt := ui.NewTester(w.View(), 960, 820)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Card 1: Brand hero + version pill + Automatic Updates (default ON).
	for _, want := range []string{
		"BeePlayer",
		"v0.2.0",
		"Check for Updates",
		"Automatic Updates",
	} {
		if !tt.HasText(want) {
			t.Fatalf("About Card 1 missing %q, texts=%v", want, tt.Texts())
		}
	}
	if !cfg.Bool(config.KeyAutoCheckUpdates) || !cfg.Bool(config.KeyAutoDownloadUpdates) {
		t.Fatalf("expected Automatic Updates keys to default ON (check=%v, download=%v)",
			cfg.Bool(config.KeyAutoCheckUpdates), cfg.Bool(config.KeyAutoDownloadUpdates))
	}
	for _, forbidden := range []string{
		"Receive beta updates",
		"Playback Engine",
		"Release Notes",
		"LGPL-2.1+",
		"Up to date",
	} {
		if tt.HasText(forbidden) {
			t.Fatalf("About page should not render %q before check, texts=%v", forbidden, tt.Texts())
		}
	}
	if res := w.Search("Playback Engine"); len(res) != 0 {
		t.Fatalf("Search(\"Playback Engine\") = %+v, want 0 results", res)
	}

	// Real embedded product logos must decode cleanly and render with expected non-zero bounds.
	if aboutBeePlayerBm == nil || aboutVidBeeBm == nil || aboutLMSpeedBm == nil {
		t.Fatalf("expected all 3 embedded product PNG bitmaps to decode cleanly")
	}
	for _, logo := range []struct {
		label string
		size  float32
	}{
		{"BeePlayer Logo", 52},
		{"VidBee Logo", 40},
		{"LMSpeed Logo", 40},
	} {
		r, ok := tt.Find(logo.label)
		if !ok {
			t.Fatalf("missing product logo %q", logo.label)
		}
		assertDIPNear(t, logo.label+".W", r.W, logo.size, 0.5)
		assertDIPNear(t, logo.label+".H", r.H, logo.size, 0.5)
	}

	// Card 2: Equal-width VidBee & LMSpeed promo cards.
	vidCard, okV := tt.Find("Promo Card VidBee")
	lmCard, okL := tt.Find("Promo Card LMSpeed")
	if !okV || !okL {
		t.Fatalf("expected both Promo Card VidBee (%v) and Promo Card LMSpeed (%v)", okV, okL)
	}
	assertDIPNear(t, "promoCards.WidthEqual", vidCard.W, lmCard.W, 1.0)
	assertDIPNear(t, "promoCards.TopAligned", vidCard.Y, lmCard.Y, 1.0)
	assertDIPNear(t, "promoCards.HeightEqual", vidCard.H, lmCard.H, 1.0)

	// Card 3: Share This App.
	for _, want := range []string{"Share This App", "Share on X", "Share on Facebook", "Copy Link", "Follow @nexmoe"} {
		if !tt.HasText(want) {
			t.Fatalf("About Card 3 missing %q", want)
		}
	}

	// Card 4: 34x34 soft rounded icon tiles on all 4 Feedback & Support rows.
	for _, iconName := range []string{"message-square", "mail", "link", "book-open"} {
		r, ok := tt.Find("Support Icon " + iconName)
		if !ok {
			t.Fatalf("missing Card 4 support icon tile %q", iconName)
		}
		assertDIPNear(t, "supportIcon("+iconName+").W", r.W, 34, 0.5)
		assertDIPNear(t, "supportIcon("+iconName+").H", r.H, 34, 0.5)
	}

	// Interactive actions on Card 1, 2, 3.
	if err := tt.Click("Check for Updates"); err != nil {
		t.Fatalf("click Check for Updates: %v", err)
	}
	tt.Frame()
	if checkedUpdates != 1 {
		t.Fatalf("checkedUpdates = %d, want 1", checkedUpdates)
	}
	if !tt.HasText("Up to date") {
		t.Fatalf("expected concise Up to date status text after clicking Check for Updates")
	}

	// Automatic Updates defaults ON and toggles BOTH KeyAutoCheckUpdates and KeyAutoDownloadUpdates.
	if err := tt.Click("Automatic Updates"); err != nil {
		t.Fatalf("click Automatic Updates (turn off): %v", err)
	}
	tt.Frame()
	if cfg.Bool(config.KeyAutoCheckUpdates) || cfg.Bool(config.KeyAutoDownloadUpdates) {
		t.Fatalf("expected Automatic Updates OFF to set both keys false (check=%v, download=%v)",
			cfg.Bool(config.KeyAutoCheckUpdates), cfg.Bool(config.KeyAutoDownloadUpdates))
	}
	if err := tt.Click("Automatic Updates"); err != nil {
		t.Fatalf("click Automatic Updates (turn back on): %v", err)
	}
	tt.Frame()
	if !cfg.Bool(config.KeyAutoCheckUpdates) || !cfg.Bool(config.KeyAutoDownloadUpdates) {
		t.Fatalf("expected Automatic Updates ON to set both keys true (check=%v, download=%v)",
			cfg.Bool(config.KeyAutoCheckUpdates), cfg.Bool(config.KeyAutoDownloadUpdates))
	}

	if err := tt.Click("Copy Link"); err != nil {
		t.Fatalf("click Copy Link: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != aboutWebsiteURL {
		t.Fatalf("clipboard = %q, want %q", got, aboutWebsiteURL)
	}
	if !tt.HasText("Copied") {
		t.Fatalf("expected Copy Link button to flip to Copied")
	}

	// Click external links across all 4 cards and verify URLs.
	linkChecks := []struct {
		label string
		url   string
	}{
		{"BeePlayer GitHub", aboutGitHubURL},
		{"Visit VidBee", aboutVidBeeURL},
		{"Visit LMSpeed", aboutLMSpeedURL},
		{"Share on X", aboutShareXURL},
		{"Share on Facebook", aboutShareFBURL},
		{"Follow @nexmoe", aboutFollowXURL},
		{"GitHub", aboutIssuesURL},
		{"Email Feedback", aboutFeedbackMailTo},
		{"team@beeplayer.org", aboutSupportMailTo},
		{"Visit Official Website", aboutWebsiteURL},
		{"MPL-2.0", aboutLicenseURL},
	}
	for _, lc := range linkChecks {
		if _, ok := scrollUntilVisible(tt, lc.label, 12); !ok {
			t.Fatalf("About link button %q not found", lc.label)
		}
		before := len(openedURLs)
		if err := tt.Click(lc.label); err != nil {
			t.Fatalf("click %q: %v", lc.label, err)
		}
		tt.Frame()
		if len(openedURLs) != before+1 || openedURLs[before] != lc.url {
			t.Fatalf("clicking %q opened %v, want %q", lc.label, openedURLs[before:], lc.url)
		}
	}

	assertReactiveClean(t, tt)
}
