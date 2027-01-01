package config

import (
	"runtime"
	"strings"
	"testing"
)

func TestPortablePreferenceKeys(t *testing.T) {
	seen := make(map[Key]bool)
	for _, key := range PortablePreferenceKeys() {
		if seen[key] {
			t.Errorf("duplicate portable key %q", key)
		}
		seen[key] = true
		if _, ok := preferenceDefaults[key]; !ok && key != KeyUserEQPresets {
			t.Errorf("unregistered portable key %q", key)
		}
		if IsProtectedKey(key) || IsSecretKey(key) {
			t.Errorf("sensitive key %q is portable", key)
		}
		if !IsPortableKey(key) {
			t.Errorf("IsPortableKey(%q) rejected an allowlisted key", key)
		}
		switch keyCategory(key) {
		case "storage", "associations", "sync":
			t.Errorf("device-local %s key %q is portable", keyCategory(key), key)
		}
	}
	for key := range preferenceDefaults {
		lower := strings.ToLower(key)
		if IsProtectedKey(key) || IsSecretKey(key) || strings.HasPrefix(lower, "syncv2") ||
			strings.HasPrefix(lower, "cloudsync") || strings.HasPrefix(lower, "assoc") {
			if IsPortableKey(key) {
				t.Errorf("excluded key %q is portable", key)
			}
		}
	}
	for _, key := range []Key{
		KeyHardwareDecoder, KeyForceDedicatedGPU, KeyRenderMode, KeyVideoThreads,
		KeyLoadIccProfile, KeyEnableHdrSupport, KeyEnableHdrWorkaround, KeyEnableToneMapping,
		KeyToneMappingTargetPeakOverride, KeyToneMappingAlgorithm, KeyToneMappingParamOverride,
		KeyHDMIHandshakeDelayMS, KeyTVLowEndNoGlass,
		KeyAudioDriverEnableAVFoundation, KeyAudioThreads, KeyAudioDevice, KeyAudioDeviceDesc,
		KeySpdifAC3, KeySpdifDTS, KeySpdifDTSHD, KeySpdifEAC3, KeySpdifTRUEHD,
		KeyUsePhysicalResolution, KeyInitialWindowSizePosition, KeyLockViewportToVideoSize,
		KeyResizeWindowTiming, KeyResizeWindowOption, KeyResizeWindowOnceOnVideo, KeyCenterWindowOnStart,
		KeyUnlockWindowAspectRatio, KeyLeadingSidebarWidth, KeyTrailingSidebarWidth, KeyAgentWindowSize,
		KeyControlBarPositionHorizontal, KeyControlBarPositionVertical,
		KeySubAutoLoadSearchPath,
		KeyDownloadDir, KeyReviewLUTDirs, KeyUserDefinedConfDir, KeyRecentDocuments, KeyOpenSubUsername,
		KeyLibraryAutoScan,
	} {
		if IsPortableKey(key) {
			t.Errorf("hardware, rendering, geometry or local data key %q is portable", key)
		}
	}
	for _, key := range []Key{KeyAppLanguage, KeyThemeMaterial, KeyResumeLastPosition, KeySubTextFont,
		KeyOnlineSubProvider, KeyScraperPriority, KeyCurrentInputConfigName, KeySavedAudioFilters, KeyUserEQPresets,
		KeyAgentModelPreferences, KeyRememberedSubSelection, KeyRememberedSeriesSubSelections,
		KeyProtectBitmapSubPos, KeyImageSubsHdrPeak, KeyReplayGain, KeyAutoSwitchToMusicMode,
		KeyRecordPlaybackHistory, KeyTVBackDoublePressExit, KeyTVSwapConfirmBack, KeyTVNavigationSounds} {
		if !IsPortableKey(key) {
			t.Errorf("expected %q in the portable preferences", key)
		}
	}
	keys := PortablePreferenceKeys()
	keys[0] = KeyMCPServerPort
	if IsPortableKey(KeyMCPServerPort) || IsPortableKey("futurePreference") {
		t.Fatal("portable key whitelist admitted an unknown or protected key")
	}
}

func TestSyncV2PreferenceDefaults(t *testing.T) {
	transport := "none"
	if runtime.GOOS == "darwin" || runtime.GOOS == "ios" {
		transport = "icloud"
	}
	for key, want := range map[Key]any{
		KeySyncV2Transport: transport, KeySyncV2DomainPlayback: true, KeySyncV2DomainLibrary: true,
		KeySyncV2DomainSettings: true, KeySyncV2DomainPluginsReview: true, KeySyncV2DomainSecrets: true,
		KeySyncV2DesktopScanOnly: true, KeySyncV2E2EEEnabled: true, KeySyncV2VaultID: "",
		KeySyncV2VaultSalt: "", KeySyncV2KDFMode: "recovery_key",
	} {
		got, ok := DefaultValue(key)
		if !ok || got != want {
			t.Errorf("default for %q = %v (%v), want %v", key, got, ok, want)
		}
		if keyCategory(key) != "sync" {
			t.Errorf("key %q is missing sync metadata", key)
		}
		if _, visible := LookupKeyMeta(key); visible != CloudSyncFeatureEnabled {
			t.Errorf("key %q visibility = %v with cloud sync feature = %v", key, visible, CloudSyncFeatureEnabled)
		}
	}
}
