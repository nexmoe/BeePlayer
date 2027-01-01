package settings

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
)

type mockSyncV2Controller struct {
	mu           sync.Mutex
	status       syncv2.StatusSnapshot
	hasEncKey    bool
	subs         map[int]func(syncv2.StatusSnapshot)
	nextSubID    int
	syncNowCalls int
	syncNowErr   error
	reloadCalls  int
	reloadErr    error

	generatedKey   string
	appliedKey     string
	appliedPass    string
	disableCalls   int
	removedDevices []string
	removeErr      error
	resetCalls     int

	exportCalls []mockBackupCall
	exportErr   error
	importCalls []mockBackupCall
	importErr   error
}

type mockBackupCall struct {
	Path        string
	KeyMaterial syncv2.BackupKeyMaterial
}

var _ SyncV2Controller = (*mockSyncV2Controller)(nil)

func newMockSyncV2Controller() *mockSyncV2Controller {
	return &mockSyncV2Controller{
		status: syncv2.StatusSnapshot{
			Channel:         "icloud",
			ICloudAvailable: true,
		},
		hasEncKey: true,
		subs:      make(map[int]func(syncv2.StatusSnapshot)),
	}
}

func (m *mockSyncV2Controller) EmitStatus(snap syncv2.StatusSnapshot) {
	m.mu.Lock()
	m.status = snap
	fns := make([]func(syncv2.StatusSnapshot), 0, len(m.subs))
	for _, fn := range m.subs {
		fns = append(fns, fn)
	}
	m.mu.Unlock()
	for _, fn := range fns {
		fn(snap)
	}
}

func (m *mockSyncV2Controller) Status() syncv2.StatusSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

func (m *mockSyncV2Controller) SubscribeStatus(fn func(syncv2.StatusSnapshot)) func() {
	m.mu.Lock()
	id := m.nextSubID
	m.nextSubID++
	m.subs[id] = fn
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.subs, id)
		m.mu.Unlock()
	}
}

func (m *mockSyncV2Controller) SyncNow(context.Context) error {
	m.mu.Lock()
	m.syncNowCalls++
	err := m.syncNowErr
	if err == nil {
		m.status.LastSyncedAt = time.Now().UnixMilli()
		m.status.LastError = ""
		m.status.PendingCount = 0
	}
	m.mu.Unlock()
	return err
}

func (m *mockSyncV2Controller) ReloadConfig(context.Context) error {
	m.mu.Lock()
	m.reloadCalls++
	err := m.reloadErr
	m.mu.Unlock()
	return err
}

func (m *mockSyncV2Controller) HasEncryptionKey() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hasEncKey
}

func (m *mockSyncV2Controller) GenerateRecoveryKey() (string, error) {
	m.mu.Lock()
	preset := m.generatedKey
	m.mu.Unlock()
	if preset != "" {
		return preset, nil
	}
	raw, err := syncv2.GenerateRecoveryKey()
	if err != nil {
		return "", err
	}
	formatted := syncv2.FormatRecoveryKey(raw)
	m.mu.Lock()
	m.generatedKey = formatted
	m.mu.Unlock()
	return formatted, nil
}

func (m *mockSyncV2Controller) SetRecoveryKey(_ context.Context, formattedKey string) error {
	if _, err := syncv2.ParseRecoveryKey(formattedKey); err != nil {
		return err
	}
	m.mu.Lock()
	m.appliedKey = formattedKey
	m.hasEncKey = true
	m.mu.Unlock()
	return nil
}

func (m *mockSyncV2Controller) SetPassphrase(_ context.Context, passphrase string) error {
	if strings.TrimSpace(passphrase) == "" {
		return syncv2.ErrInvalidKey
	}
	m.mu.Lock()
	m.appliedPass = passphrase
	m.hasEncKey = true
	m.mu.Unlock()
	return nil
}

func (m *mockSyncV2Controller) DisableEncryption(context.Context) error {
	m.mu.Lock()
	m.disableCalls++
	m.hasEncKey = false
	m.appliedKey = ""
	m.appliedPass = ""
	m.mu.Unlock()
	return nil
}

func (m *mockSyncV2Controller) RemoveDevice(_ context.Context, deviceID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.removeErr != nil {
		return m.removeErr
	}
	m.removedDevices = append(m.removedDevices, deviceID)
	kept := m.status.Devices[:0]
	for _, d := range m.status.Devices {
		if d.DeviceID != deviceID {
			kept = append(kept, d)
		}
	}
	m.status.Devices = kept
	return nil
}

func (m *mockSyncV2Controller) ResetRemoteVault(context.Context) error {
	m.mu.Lock()
	m.resetCalls++
	m.mu.Unlock()
	return nil
}

func (m *mockSyncV2Controller) ExportBackupToPath(_ context.Context, path string, km syncv2.BackupKeyMaterial) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.exportErr != nil {
		return m.exportErr
	}
	m.exportCalls = append(m.exportCalls, mockBackupCall{Path: path, KeyMaterial: km})
	return nil
}

func (m *mockSyncV2Controller) ImportBackupFromPath(_ context.Context, path string, km syncv2.BackupKeyMaterial) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.importErr != nil {
		return m.importErr
	}
	m.importCalls = append(m.importCalls, mockBackupCall{Path: path, KeyMaterial: km})
	return nil
}

func TestSyncV2LiveStatusAndSimplifiedGeneralUI(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	_ = cfg.Set(config.KeyCloudSyncEnabled, true)

	mock := newMockSyncV2Controller()
	w := New(SettingsDeps{Config: cfg})
	// Test late binding via SetSyncV2 as well.
	w.SetSyncV2(mock)
	w.SelectPage(PageSync)

	if got := w.selectedPage.Peek(); got != PageGeneral {
		t.Fatalf("SelectPage(PageSync) selectedPage = %q, want %q", got, PageGeneral)
	}
	if got := w.selectedSec.Peek(); got != sectionID(PageGeneral, "Cloud Sync") {
		t.Fatalf("SelectPage(PageSync) selectedSec = %q, want %q", got, sectionID(PageGeneral, "Cloud Sync"))
	}

	tt := ui.NewTester(w.View(), 960, 820)
	t.Cleanup(tt.Close)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 30, ControlsLeft: 20})
	tt.Frame()

	// Scroll to Cloud Sync section on General page.
	if _, ok := scrollUntilVisible(tt, "iCloud Cloud Sync", 48); !ok {
		t.Fatal("iCloud Cloud Sync row not found on General page")
	}

	// An active channel has no availability result until the first request returns.
	for _, syncing := range []bool{false, true} {
		mock.EmitStatus(syncv2.StatusSnapshot{Channel: "icloud", Syncing: syncing})
		tt.Frame()
		if !tt.HasText(i18n.T("settings.sync.statusSyncing")) || tt.HasText(i18n.T("settings.sync.icloudUnavailableFallback")) {
			t.Fatalf("iCloud startup reported an entitlement failure: %v", tt.Texts())
		}
	}

	// Emit live status update with pending changes, clock drift warning, error, and current device.
	mock.EmitStatus(syncv2.StatusSnapshot{
		Channel:         "icloud",
		ICloudAvailable: true,
		CurrentDeviceID: "dev-mac",
		Devices: []syncv2.DeviceInfo{
			{DeviceID: "dev-mac", Name: "MacBook Pro", Platform: "darwin", AppVersion: "0.4.0", LastSeenAt: time.Now().UnixMilli()},
		},
		PendingCount:   4,
		ClockDriftWarn: true,
		LastError:      "network timeout",
	})
	tt.Frame()

	for _, want := range []string{
		"Cloud Sync",
		"iCloud Cloud Sync",
		"iCloud",
		"End-to-End Encrypted",
		"4 pending changes",
		"Clock drift detected",
		"network timeout",
		"Retry",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected simplified Cloud Sync text %q, texts=%v", want, tt.Texts())
		}
	}

	// Click manual sync / retry button -> invokes SyncNow and clears error + pending badge.
	if err := tt.Click("Sync Now"); err != nil {
		t.Fatalf("click Sync Now: %v", err)
	}
	tt.Frame()
	if mock.syncNowCalls != 1 {
		t.Fatalf("SyncNow calls = %d, want 1", mock.syncNowCalls)
	}
	if tt.HasText("network timeout") || tt.HasText("4 pending changes") {
		t.Fatalf("expected error and pending badge cleared after successful SyncNow, texts=%v", tt.Texts())
	}

	// Toggle iCloud Cloud Sync switch -> persists KeyCloudSyncEnabled & calls ReloadConfig.
	beforeReloads := mock.reloadCalls
	if err := tt.Click("iCloud Cloud Sync"); err != nil {
		t.Fatalf("click iCloud Cloud Sync switch: %v", err)
	}
	tt.Frame()
	if cfg.Bool(config.KeyCloudSyncEnabled) {
		t.Fatal("expected KeyCloudSyncEnabled=false after toggling off")
	}
	if mock.reloadCalls <= beforeReloads {
		t.Fatalf("expected ReloadConfig called on iCloud Cloud Sync toggle, calls=%d", mock.reloadCalls)
	}

	// Emit unavailable iCloud status -> verify subtle availability note appears.
	mock.EmitStatus(syncv2.StatusSnapshot{
		Channel:         "unavailable",
		ICloudAvailable: false,
		ICloudReason:    "Sign in to iCloud in System Settings.",
	})
	tt.Frame()
	if !tt.HasText("Sign in to iCloud in System Settings.") {
		t.Fatalf("expected iCloud unavailability note, texts=%v", tt.Texts())
	}

	// Verify NO domain toggles and NO E2EE key configuration inputs are rendered anywhere on General.
	forbidden := []string{
		"Watch Progress & Favorites",
		"Media Sources & Scraped Index",
		"Desktop-only auto-scan",
		"General Settings & Shortcuts",
		"Plugin Manifest & Review Markers",
		"Encrypted Credentials Vault",
		"Requires E2EE",
		"Set Up Encryption",
		"Manage Key",
		"Disable Encryption",
		"Generate Recovery Key",
		"Apply Recovery Key",
		"Apply Passphrase",
	}
	for step := 0; step < 8; step++ {
		for _, text := range forbidden {
			if tt.HasText(text) {
				t.Fatalf("did not expect removed Sync control %q to render", text)
			}
		}
		tt.Scroll(ui.Point{X: 600, Y: 400}, 0, 220)
		tt.Frame()
	}

	assertReactiveClean(t, tt)
}

func TestSyncV2DevicesRemovalAndEncryptedBackupControls(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	mock := newMockSyncV2Controller()
	nowMS := time.Now().UnixMilli()
	mock.status = syncv2.StatusSnapshot{
		Channel:         "icloud",
		ICloudAvailable: true,
		CurrentDeviceID: "dev-mac",
		Devices: []syncv2.DeviceInfo{
			{DeviceID: "dev-ios", Name: "iPhone 17", Platform: "ios", AppVersion: "0.4.0", LastSeenAt: nowMS - 60_000},
			{DeviceID: "dev-mac", Name: "Demo MacBook Pro", Platform: "darwin", AppVersion: "0.4.0", LastSeenAt: nowMS},
		},
	}

	w := New(SettingsDeps{Config: cfg, SyncV2: mock})
	w.SelectPage(PageSync)

	tt := ui.NewTester(w.View(), 960, 820)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Verify Synced Devices independent group renders each device as an item, pinned ordering, & Remove device callback.
	macRect, ok := scrollUntilVisible(tt, "Demo MacBook Pro", 48)
	if !ok {
		t.Fatal("Demo MacBook Pro device not found")
	}
	iosRect, ok := tt.Find("iPhone 17")
	if !ok {
		t.Fatal("iPhone 17 device not found")
	}
	if macRect.Y >= iosRect.Y {
		t.Fatalf("expected current device pinned above other devices: mac.Y=%v ios.Y=%v", macRect.Y, iosRect.Y)
	}
	for _, want := range []string{"Demo MacBook Pro", "This Device", "macOS", "iPhone 17", "iOS"} {
		if !tt.HasText(want) {
			t.Fatalf("expected device text %q, texts=%v", want, tt.Texts())
		}
	}
	if _, ok := tt.Find("Remove Demo MacBook Pro"); ok {
		t.Fatal("expected current device row not to show a Remove button")
	}
	if err := tt.Click("Remove iPhone 17"); err != nil {
		t.Fatalf("click Remove iPhone 17: %v", err)
	}
	tt.Frame()
	if len(mock.removedDevices) != 0 {
		t.Fatalf("expected confirmation dialog before removing device, got removedDevices=%v", mock.removedDevices)
	}
	if err := tt.Click("Confirm Remove Synced Device"); err != nil {
		t.Fatalf("confirm Remove iPhone 17: %v", err)
	}
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if len(mock.removedDevices) != 1 || mock.removedDevices[0] != "dev-ios" {
		t.Fatalf("removedDevices = %v, want [dev-ios]", mock.removedDevices)
	}
	if _, ok := tt.Find("Remove iPhone 17"); ok {
		t.Fatal("expected removed device row to disappear from synced devices list")
	}
	if !tt.HasText("Removed iPhone 17 from synced devices.") {
		t.Fatalf("expected removal toast confirmation, texts=%v", tt.Texts())
	}

	// 2. Open Local Encrypted Backup modal -> panel is collapsed by default inside the modal.
	if _, ok := scrollUntilVisible(tt, "Local Encrypted Backup (.beebackup)", 20); !ok {
		t.Fatal("Local Encrypted Backup row not found")
	}
	if err := tt.Click("Local Encrypted Backup (.beebackup)"); err != nil {
		t.Fatalf("open Local Encrypted Backup modal: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Export Backup"); !ok {
		t.Fatal("Export Backup button not found")
	}
	if _, ok := tt.Find("Sync Backup Panel"); ok {
		t.Fatal("expected Sync Backup Panel to be collapsed by default")
	}

	// 3. Test Export Backup with password via simple inline panel.
	if err := tt.Click("Export Backup"); err != nil {
		t.Fatalf("click Export Backup: %v", err)
	}
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Export", 16); !ok {
		t.Fatal("Export confirm button not found")
	}
	w.Sync().backupPath.Set("/tmp/test-export.beebackup")
	w.Sync().backupPassword.Set("correct-horse-battery-staple")
	tt.Frame()
	if err := tt.Click("Export"); err != nil {
		t.Fatalf("click Export confirm: %v", err)
	}
	tt.Frame()
	if len(mock.exportCalls) != 1 {
		t.Fatalf("exportCalls = %d, want 1", len(mock.exportCalls))
	}
	if mock.exportCalls[0].Path != "/tmp/test-export.beebackup" || mock.exportCalls[0].KeyMaterial.Passphrase != "correct-horse-battery-staple" {
		t.Fatalf("unexpected export call: %+v", mock.exportCalls[0])
	}
	if !tt.HasText("Encrypted backup exported to /tmp/test-export.beebackup") {
		t.Fatalf("expected export confirmation text, texts=%v", tt.Texts())
	}

	// 4. Test Import Backup with password via simple inline panel.
	if err := tt.Click("Import Backup"); err != nil {
		t.Fatalf("click Import Backup: %v", err)
	}
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Import", 16); !ok {
		t.Fatal("Import confirm button not found")
	}
	w.Sync().backupPath.Set("/tmp/test-import.beebackup")
	w.Sync().backupPassword.Set("my-backup-password")
	tt.Frame()
	if err := tt.Click("Import"); err != nil {
		t.Fatalf("click Import confirm: %v", err)
	}
	tt.Frame()
	if len(mock.importCalls) != 1 {
		t.Fatalf("importCalls = %d, want 1", len(mock.importCalls))
	}
	if mock.importCalls[0].Path != "/tmp/test-import.beebackup" || mock.importCalls[0].KeyMaterial.Passphrase != "my-backup-password" {
		t.Fatalf("unexpected import call: %+v", mock.importCalls[0])
	}
	if !tt.HasText("Encrypted backup imported from /tmp/test-import.beebackup") {
		t.Fatalf("expected import confirmation text, texts=%v", tt.Texts())
	}

	// 5. Test error feedback on failed import.
	mock.importErr = errors.New("corrupted archive")
	if err := tt.Click("Import Backup"); err != nil {
		t.Fatalf("reopen Import Backup: %v", err)
	}
	tt.Frame()
	w.Sync().backupPath.Set("/tmp/bad.beebackup")
	w.Sync().backupPassword.Set("wrong-pass")
	tt.Frame()
	if _, ok := scrollUntilVisible(tt, "Import", 16); !ok {
		t.Fatal("Import confirm button not visible after reopen")
	}
	if err := tt.Click("Import"); err != nil {
		t.Fatalf("click Import confirm (err): %v", err)
	}
	tt.Frame()
	if !w.Sync().backupIsErr.Peek() || !strings.Contains(w.Sync().backupMsg.Peek(), "corrupted archive") {
		t.Fatalf("expected error feedback for corrupted archive, got err=%v msg=%q", w.Sync().backupIsErr.Peek(), w.Sync().backupMsg.Peek())
	}

	assertReactiveClean(t, tt)
}

func TestSyncV2ResponsiveCompactAndExpandedNoOverflow(t *testing.T) {
	for _, vp := range []struct {
		name string
		w, h float32
	}{
		{"Desktop_960x760", 960, 760},
		{"iPhone14_390x844", 390, 844},
		{"iPhoneSE_375x812", 375, 812},
		{"MinWidth_360x800", 360, 800},
	} {
		t.Run(vp.name, func(t *testing.T) {
			cfg, err := config.OpenStore("")
			if err != nil {
				t.Fatal(err)
			}
			_ = cfg.Set(config.KeyCloudSyncEnabled, true)

			mock := newMockSyncV2Controller()
			mock.status = syncv2.StatusSnapshot{
				Channel:         "unavailable",
				ICloudAvailable: false,
				ICloudReason:    "iCloud requires a signed Apple iCloud entitlement. You can still use encrypted .beebackup files below.",
				PendingCount:    7,
				ClockDriftWarn:  true,
				LastError:       "temporary offline error",
				CurrentDeviceID: "d1",
				Devices: []syncv2.DeviceInfo{
					{DeviceID: "d1", Name: "Demo MacBook Pro", Platform: "darwin", AppVersion: "0.4.0", LastSeenAt: time.Now().UnixMilli()},
					{DeviceID: "d2", Name: "iPhone 17", Platform: "ios", AppVersion: "0.4.0", LastSeenAt: time.Now().UnixMilli()},
				},
			}

			w := New(SettingsDeps{Config: cfg, SyncV2: mock})
			w.Sync().backupPanelMode.Set("export")
			w.SelectPage(PageSync)

			tt := ui.NewTester(w.View(), vp.w, vp.h)
			defer tt.Close()
			tt.Frame()

			// Scroll through the entire General page (including Cloud Sync) checking zero horizontal overflow.
			for step := 0; step < 30; step++ {
				assertNoHorizontalOverflow(t, tt, vp.w, vp.name)
				tt.Scroll(ui.Point{X: vp.w / 2, Y: vp.h / 2}, 0, 220)
				tt.Frame()
			}
			assertNoHorizontalOverflow(t, tt, vp.w, vp.name+"/bottom")
			assertReactiveClean(t, tt)
		})
	}
}

func TestSyncV2FourLocaleRendering(t *testing.T) {
	cfg, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	mock := newMockSyncV2Controller()
	mock.status.CurrentDeviceID = "dev-mac"
	mock.status.Devices = []syncv2.DeviceInfo{
		{DeviceID: "dev-mac", Name: "MacBook Pro", Platform: "darwin", AppVersion: "0.4.0", LastSeenAt: time.Now().UnixMilli()},
	}
	w := New(SettingsDeps{Config: cfg, SyncV2: mock})
	w.SelectPage(PageSync)

	tt := ui.NewTester(w.View(), 960, 820)
	t.Cleanup(tt.Close)

	for _, loc := range []string{i18n.LangEnglish, i18n.LangChineseSimplified, i18n.LangJapanese, i18n.LangKorean} {
		tt.SetLocale(loc)
		tt.Frame()
		for _, key := range []string{
			"settings.library.title",
			"settings.sync.title",
			"settings.sync.icloudEnable",
			"settings.sync.e2eeAlwaysOnBadge",
			"settings.sync.devicesTitle",
			"settings.sync.currentDeviceBadge",
			"settings.sync.backupTitle",
		} {
			want := i18n.In(loc, key)
			if !tt.HasText(want) {
				t.Errorf("locale %s: missing Sync v2 label %q (%s)", loc, want, key)
			}
		}
	}
	assertReactiveClean(t, tt)
}
