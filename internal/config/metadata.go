package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/compat"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

// CategoryInfo describes a top-level BeePlayer Settings category.
type CategoryInfo struct {
	ID          string `json:"id"`
	Description string `json:"description"`
}

// AllCategories returns all canonical BeePlayer Settings categories in UI order.
func AllCategories() []CategoryInfo {
	cats := []CategoryInfo{
		{ID: "general", Description: "Language, updates, windowing, history and screenshots"},
		{ID: "library", Description: "Media library auto-scan, skip intro/outro, metadata scrapers and mirrors"},
		{ID: "downloads", Description: "Offline download folder, concurrency, speed limit and auto-cleanup"},
	}
	if CloudSyncFeatureEnabled {
		cats = append(cats, CategoryInfo{ID: "sync", Description: "Cloud sync enablement, target source and snapshot path"})
	}
	return append(cats,
		CategoryInfo{ID: "playback", Description: "Playback speed, repeat/shuffle, seeking, resume, playlist and PiP behavior"},
		CategoryInfo{ID: "ui", Description: "Theme, Liquid Glass, OSD, OSC toolbar, sidebars, thumbnails and music mode"},
		CategoryInfo{ID: "video", Description: "Hardware decoding, render mode, HDR, tone mapping, ICC profile and color adjustments"},
		CategoryInfo{ID: "audio", Description: "Audio device, volume limits, EQ, ReplayGain, gapless playback and S/PDIF passthrough"},
		CategoryInfo{ID: "subtitles", Description: "Subtitle auto-load, styling, fonts, colors, positioning, encoding and online search"},
		CategoryInfo{ID: "control", Description: "Mouse clicks, scrolling, pinch, force touch, arrow keys and media keys"},
		CategoryInfo{ID: "keybindings", Description: "Active keybinding profile and raw binding display"},
		CategoryInfo{ID: "storage", Description: "Default folders for media, playlists, subtitles, screenshots and recordings"},
		CategoryInfo{ID: "associations", Description: "File type associations, icon style, context menus and autoplay"},
		CategoryInfo{ID: "network", Description: "HTTP proxy, streaming cache, HLS preload, adaptive buffering and RTSP transport"},
		CategoryInfo{ID: "review", Description: "Pro Review / Studio mode, color presets, LUT auto-match, framing guides and scopes"},
		CategoryInfo{ID: "plugin", Description: "Plugin system, Developer Mode and MCP server status"},
		CategoryInfo{ID: "advanced", Description: "Advanced mpv user options, custom conf dir, logging and platform workarounds"},
	)
}

// EnumOption describes one valid choice for an integer-backed preference enum.
type EnumOption struct {
	Value int    `json:"value"`
	Code  string `json:"code"`
	Label string `json:"label"`
}

// KeyMeta describes one registered BeePlayer preference key.
type KeyMeta struct {
	Key        Key          `json:"key"`
	Category   string       `json:"category"`
	Type       string       `json:"type"`
	ReadOnly   bool         `json:"readOnly,omitempty"`
	Secret     bool         `json:"secret,omitempty"`
	Enum       []EnumOption `json:"enum,omitempty"`
	StringEnum []string     `json:"stringEnum,omitempty"`
}

// ProtectedKeys are security-sensitive MCP/Developer Mode boundaries that must
// be changed directly in the desktop Settings UI rather than remotely over MCP.
func IsProtectedKey(key Key) bool {
	switch key {
	case KeyPluginDeveloperMode, KeyMCPServerEnabled, KeyMCPServerPort:
		return true
	default:
		return false
	}
}

// IsSecretKey reports whether a preference key holds a sensitive credential.
func IsSecretKey(key Key) bool {
	return key == KeyAssrtToken
}

func enumOptions[T ~int](choices map[T]enumChoice) []EnumOption {
	keys := make([]T, 0, len(choices))
	for k := range choices {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]EnumOption, 0, len(keys))
	for _, k := range keys {
		c := choices[k]
		label := c.label
		if c.i18nKey != "" {
			if t := i18n.T(c.i18nKey); t != "" && t != c.i18nKey {
				label = t
			}
		}
		out = append(out, EnumOption{Value: int(k), Code: c.code, Label: label})
	}
	return out
}

func keyEnumOptions(key Key) []EnumOption {
	switch key {
	case KeyRenderMode:
		return enumOptions(renderModeChoices)
	case KeyArrowButtonAction:
		return enumOptions(arrowButtonActionChoices)
	case KeyThemeMaterial:
		return enumOptions(themeChoices)
	case KeyOscPosition:
		return enumOptions(oSCPositionChoices)
	case KeyUseExactSeek:
		return enumOptions(seekOptionChoices)
	case KeySingleClickAction, KeyDoubleClickAction, KeyRightClickAction, KeyMiddleClickAction, KeyForceTouchAction:
		return enumOptions(mouseClickActionChoices)
	case KeyVerticalScrollAction, KeyHorizontalScrollAction:
		return enumOptions(scrollActionChoices)
	case KeyPinchAction:
		return enumOptions(pinchActionChoices)
	case KeySubtitleMatching:
		return enumOptions(subtitleMatchingChoices)
	case KeySubOverrideLevel, KeySecondarySubOverrideLevel:
		return enumOptions(subOverrideLevelChoices)
	case KeySubBorderStyle:
		return enumOptions(subBorderStyleChoices)
	case KeySubAlignX:
		return enumOptions(subAlignXChoices)
	case KeySubAlignY:
		return enumOptions(subAlignYChoices)
	case KeyTransportRTSPThrough:
		return enumOptions(rTSPTransportationChoices)
	case KeyScreenshotFormat:
		return enumOptions(screenshotFormatChoices)
	case KeyHardwareDecoder:
		return enumOptions(hardwareDecoderOptionChoices)
	case KeyToneMappingAlgorithm:
		return enumOptions(toneMappingAlgorithmOptionChoices)
	case KeyResizeWindowTiming:
		return enumOptions(resizeWindowTimingChoices)
	case KeyResizeWindowOption:
		return enumOptions(resizeWindowOptionChoices)
	case KeyWindowBehaviorWhenPip:
		return enumOptions(windowBehaviorWhenPipChoices)
	case KeyReplayGain:
		return enumOptions(replayGainOptionChoices)
	case KeyGaplessAudio:
		return enumOptions(gaplessAudioOptionChoices)
	case KeyDefaultRepeatMode:
		return enumOptions(defaultRepeatModeChoices)
	default:
		return nil
	}
}

func keyStringEnum(key Key) []string {
	switch key {
	case KeyOnPlaybackError:
		return []string{PlaybackErrorShow, PlaybackErrorSkip, PlaybackErrorClose, PlaybackErrorIgnore}
	case KeyVideoRepeatMode, KeyAudioRepeatMode:
		return []string{RepeatNone, RepeatFile, RepeatPlaylist}
	case KeySkipIntroMode, KeySkipOutroMode:
		return []string{"off", "button", "auto"}
	case KeyAssocIconStyle:
		return []string{"default", "minimal", "classic"}
	case KeyReviewMode:
		return []string{"cinema", "studio"}
	case KeyReviewColorRange:
		return []string{"auto", "full", "limited"}
	case KeyReviewScopesLayout:
		return []string{"corner", "dock", "strip", "floating"}
	case KeyReviewScopesTap:
		return []string{"pre-lut", "post-lut"}
	case KeyReviewScopesScale:
		return []string{"nits", "ire", "code"}
	case KeyReviewTimecodeDisplay:
		return []string{"source", "elapsed", "frames"}
	case KeySyncV2KDFMode:
		return []string{"recovery_key", "passphrase"}
	default:
		return nil
	}
}

func keyCategory(key Key) string {
	switch key {
	case KeyPluginDeveloperMode, KeyMCPServerEnabled, KeyMCPServerPort:
		return "plugin"
	case KeyAppLanguage, KeyAutoCheckUpdates, KeyAutoDownloadUpdates, KeyAutoUpdateIntervalHours,
		KeyAlwaysOpenInNewWindow, KeyGroupSimultaneousOpensInPlaylist,
		KeyAllowDuplicatePlayers, KeyEnableCmdN, KeyRecordPlaybackHistory, KeyRecordRecentFiles,
		KeyTrackAllFilesInRecentOpenMenu, KeyQuitWhenNoOpenedWindow, KeyDismissDefaultPlayerPrompt,
		KeyScreenshotSaveToFile, KeyScreenshotCopyToClipboard, KeyScreenshotIncludeSubtitle,
		KeyScreenshotFormat, KeyScreenshotTemplate, KeyScreenshotShowPreview, KeyEnableLiveText:
		return "general"
	case KeyTmdbMirrorURL, KeyTmdbImageMirrorURL, KeyOmdbMirrorURL,
		KeyScraperDoubanEnabled, KeyDoubanMirrorURL, KeyScraperBangumiEnabled,
		KeyScraperTVmazeEnabled, KeyScraperITunesEnabled, KeyBangumiMirrorURL,
		KeyScraperPriority, KeyLibraryAutoScan, KeySkipIntroMode, KeySkipOutroMode,
		KeyMediaServerMaxBitrateMbps:
		return "library"
	case KeyDownloadDir, KeyDownloadConcurrency, KeyDownloadSpeedLimitKB,
		KeyDownloadPauseDuringPlayback, KeyDownloadDeleteOnWatched:
		return "downloads"
	case KeyCloudSyncEnabled, KeyCloudSyncSourceID, KeyCloudSyncPath,
		KeySyncV2Transport, KeySyncV2DomainPlayback, KeySyncV2DomainLibrary,
		KeySyncV2DomainSettings, KeySyncV2DomainPluginsReview, KeySyncV2DomainSecrets,
		KeySyncV2DesktopScanOnly, KeySyncV2E2EEEnabled, KeySyncV2VaultID,
		KeySyncV2VaultSalt, KeySyncV2KDFMode:
		return "sync"
	case KeyDefaultOpenFolder, KeyTempStorageFolder, KeyPlaylistFolder, KeySubStorageFolder,
		KeyScreenshotFolder, KeyScreenshotSaveToMediaDir, KeyRecordVideoFolder, KeyRecordVideoSaveToMediaDir,
		KeyRecordAudioFolder, KeyRecordAudioSaveToMediaDir, KeyRecordStreamFolder, KeyRecordLiveFolder:
		return "storage"
	case KeyAssocExtensions, KeyAssocCustomExtensions, KeyAssocIconStyle, KeyAssocOpenDialogExtensions,
		KeyAssocFolderContextMenu, KeyAssocShowPlaylistMenu, KeyAssocShowPlayMenu,
		KeyAssocAutoPlayVideo, KeyAssocAutoPlayAudio, KeyAssocAutoPlayAudioCD,
		KeyAssocAutoPlayVCD, KeyAssocAutoPlaySVCD, KeyAssocAutoPlayDVD, KeyAssocAutoPlayBluRay:
		return "associations"
	case KeyHLSPreload, KeyAdaptiveBuffer, KeyStartupSeconds, KeyPausedReadAhead, KeyRewindSeconds,
		KeyStreamDiskBudgetMB, KeyPreloadNext, KeyAutoFailover, KeyDiskBuffer,
		KeyEnableCache, KeyDefaultCacheSize, KeyCachePauseInitial, KeyCachePauseWait, KeySecPrefech,
		KeyShowBufferingThrobber, KeyShowSeekingThrobber, KeyUserAgent, KeyTransportRTSPThrough, KeyHttpProxy:
		return "network"
	case KeyHdrScopesEnabled, KeyHdrScopesMode, KeyReviewMode, KeyReviewAutoSuggestStudio,
		KeyReviewColorPreset, KeyReviewColorRange, KeyReviewLUTDirs, KeyReviewFavoriteLUTs,
		KeyReviewAutoMatchLUT, KeyReviewAutoMatchRules, KeyReviewGuideAspect, KeyReviewGuideDimming,
		KeyReviewGuideSafeAction, KeyReviewGuideSafeTitle, KeyReviewGuideThirds, KeyReviewGuideCrosshair,
		KeyReviewScopesLayout, KeyReviewScopesTap, KeyReviewScopesScale, KeyReviewScopesComposite,
		KeyReviewSidecarAutoSave, KeyReviewTimecodeDisplay:
		return "review"
	case KeyCurrentInputConfigName, KeyDisplayKeyBindingRawValues:
		return "keybindings"
	case KeyUseExactSeek, KeyRelativeSeekAmount, KeyArrowButtonAction,
		KeyVolumeScrollAmount, KeyPlaybackSpeedScrollAmount, KeyVerticalScrollAction,
		KeyHorizontalScrollAction, KeyVideoViewAcceptsFirstMouse,
		KeySingleClickAction, KeyDoubleClickAction, KeyRightClickAction, KeyMiddleClickAction,
		KeyPinchAction, KeyForceTouchAction, KeyFollowGlobalSeekTypeWhenAdjustSlider,
		KeyUseMediaKeys, KeyUseAppleRemote:
		return "control"
	case KeyVideoThreads, KeyVideoAspect, KeyVideoCrop, KeyVideoRotate,
		KeyVideoFlipHorizontal, KeyVideoFlipVertical, KeyVideoDeinterlace,
		KeyVideoContrast, KeyVideoBrightness, KeyVideoSaturation, KeyVideoGamma, KeyVideoHue,
		KeyHardwareDecoder, KeyForceDedicatedGPU, KeyLoadIccProfile, KeyEnableHdrSupport,
		KeyRenderMode, KeyProtectBitmapSubPos, KeyShowHdrBadge, KeySubHdrPeak, KeyImageSubsHdrPeak,
		KeyEnableToneMapping, KeyToneMappingTargetPeak, KeyEnableToneMappingTargetPeakOverride,
		KeyToneMappingTargetPeakOverride, KeyToneMappingAlgorithm,
		KeyEnableToneMappingParamOverride, KeyToneMappingParamOverride,
		KeySavedVideoFilters, KeyAutoRotateVideo:
		return "video"
	case KeyAudioDriverEnableAVFoundation, KeyAudioThreads, KeyAudioDelay, KeyAudioEQPreset,
		KeyAudioEQGains, KeyAudioLanguage, KeyMaxVolume, KeySoftVolume,
		KeySpdifAC3, KeySpdifDTS, KeySpdifDTSHD, KeySpdifEAC3, KeySpdifTRUEHD,
		KeyAudioDevice, KeyAudioDeviceDesc, KeyEnableInitialVolume, KeyInitialVolume,
		KeyRememberedVolume, KeyRememberedMuted, KeyReplayGain, KeyReplayGainPreamp,
		KeyReplayGainClip, KeyReplayGainFallback, KeyGaplessAudio, KeyUserEQPresets,
		KeySavedAudioFilters, KeyAudioAutoLoadExternal, KeyAudioRepeatMode, KeyAudioShuffle,
		KeyResumeAudioPosition, KeyAllowScreenSaverForAudio:
		return "audio"
	case KeySubtitleMatching, KeySubVisible, KeySecondSubVisible, KeySubScale, KeySubDelay,
		KeySubAutoLoadPriorityString, KeySubAutoLoadSearchPath, KeyIgnoreAssStyles,
		KeySubOverrideLevel, KeySecondarySubOverrideLevel, KeySubTextFont, KeySubTextSize,
		KeySubTextColorString, KeySubBold, KeySubItalic, KeySubBlur, KeySubSpacing,
		KeySubBorderSize, KeySubBorderColorString, KeySubShadowSize, KeySubShadowColorString,
		KeySubBorderStyle, KeySubAlignX, KeySubAlignY, KeySubMarginX, KeySubMarginY, KeySubPos,
		KeySubLang, KeyLegacyOnlineSubSource, KeyOnlineSubProvider, KeyOnlineSubProviders, KeyOnlineSubBilingual,
		KeyOnlineSubFormat, KeyDisplayInLetterBox,
		KeySubScaleWithWindow, KeyOpenSubUsername, KeyAssrtToken, KeyDefaultEncoding,
		KeyAutoSearchOnlineSub, KeyAutoLoadOnlineSub, KeyAutoSearchThreshold, KeyRememberedSubSelection,
		KeyRememberedSeriesSubSelections:
		return "subtitles"
	case KeyThemeMaterial, KeyPluginTheme, KeyPluginUIEnabled, KeyUseLiquidGlassOSD, KeyUseLiquidGlassOSC, KeyUseLiquidGlassSidebar,
		KeyControlBarPositionHorizontal, KeyControlBarPositionVertical, KeyControlBarStickToCenter,
		KeyControlBarAutoHideTimeout, KeyEnableControlBarAutoHide, KeyControlBarToolbarButtons,
		KeyEnableOSD, KeyDisableOSDFileStartMsg, KeyDisableOSDPauseResumeMsgs,
		KeyDisableOSDSeekMsg, KeyDisableOSDSpeedMsg, KeyOsdAutoHideTimeout, KeyOsdTextSize,
		KeyUsePhysicalResolution, KeyInitialWindowSizePosition, KeyLockViewportToVideoSize,
		KeyResizeWindowTiming, KeyResizeWindowOption, KeyOscPosition,
		KeyDisablePlaySliderScrolling, KeyDisableVolumeSliderScrolling,
		KeyLeadingSidebarWidth, KeyTrailingSidebarWidth, KeyAgentWindowSize, KeyAgentWindowExpanded, KeyAgentModelPreferences,
		KeyEnableThumbnailPreview, KeyMaxThumbnailPreviewCacheSize, KeyEnableThumbnailForRemoteFiles,
		KeyThumbnailWidth, KeyThumbnailShowChapterTitle, KeyThumbnailShowTimestamp, KeySliderShowHoverTime,
		KeyAutoSwitchToMusicMode, KeyMusicModeShowPlaylist, KeyMusicModeShowAlbumArt,
		KeyDisplayTimeAndBatteryInFullScreen, KeyDisableAnimations, KeyUnlockWindowAspectRatio,
		KeyCompactUI, KeyEdgeToEdgeVideo, KeyDockedControlBarAndTitlebar,
		KeySidebarSettingsDisplayAtLeading, KeySidebarPlaylistDisplayAtLeading, KeySidebarPluginsDisplayAtLeading,
		KeyShowRemainingTime, KeyScaleRemainingTime, KeyTimeDisplayPrecision,
		KeyTouchbarShowRemainingTime, KeyShowTimeMilliseconds, KeyShowChapterPos,
		KeyHideCursorDuringPlayback, KeyAlwaysFloatOnTop, KeyAlwaysShowOnTopIcon,
		KeyResizeWindowOnceOnVideo, KeyCenterWindowOnStart, KeyUseLegacyFullScreen, KeyBlackOutMonitor:
		return "ui"
	case KeyEnableAdvancedSettings, KeyUseMpvOsd, KeyEnableLogging, KeyLogLevel,
		KeyUserOptions, KeyUseUserDefinedConfDir, KeyUserDefinedConfDir, KeyWatchProperties,
		KeyEnableRecentDocumentsWorkaround, KeyRecentDocuments, KeyEnableFFmpegImageDecoder,
		KeyEnableHdrWorkaround, KeyEnableNowPlayingArtwork, KeyEnableDisplayIdle,
		KeyEnableWrongScreenWorkaround:
		return "advanced"
	default:
		return "playback"
	}
}

func inferRawType(key Key, raw json.RawMessage) string {
	if len(keyEnumOptions(key)) > 0 {
		return "enum"
	}
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		switch key {
		case KeyAssocExtensions:
			return "array"
		case KeyUserEQPresets:
			return "object"
		default:
			return "any"
		}
	}
	switch raw[0] {
	case 't', 'f':
		return "boolean"
	case '"':
		return "string"
	case '[':
		return "array"
	case '{':
		return "object"
	default:
		if bytes.ContainsAny(raw, ".eE") {
			return "number"
		}
		return "integer"
	}
}

// AllKeyMetas returns metadata for every registered preference key sorted by key name.
func AllKeyMetas() []KeyMeta {
	keys := make([]Key, 0, len(preferenceDefaults)+1)
	seen := make(map[Key]bool, len(preferenceDefaults)+1)
	for k := range preferenceDefaults {
		if isHiddenKey(k) {
			continue
		}
		seen[k] = true
		keys = append(keys, k)
	}
	if !seen[KeyUserEQPresets] {
		keys = append(keys, KeyUserEQPresets)
	}
	slices.Sort(keys)
	out := make([]KeyMeta, 0, len(keys))
	for _, k := range keys {
		meta, _ := LookupKeyMeta(k)
		out = append(out, meta)
	}
	return out
}

func isHiddenKey(key Key) bool {
	if CloudSyncFeatureEnabled {
		return false
	}
	return keyCategory(key) == "sync"
}

// LookupKeyMeta returns metadata for a known registered preference key.
func LookupKeyMeta(key Key) (KeyMeta, bool) {
	if isHiddenKey(key) {
		return KeyMeta{}, false
	}
	raw, ok := preferenceDefaults[key]
	if !ok && key != KeyUserEQPresets {
		return KeyMeta{}, false
	}
	return KeyMeta{
		Key:        key,
		Category:   keyCategory(key),
		Type:       inferRawType(key, raw),
		ReadOnly:   IsProtectedKey(key),
		Secret:     IsSecretKey(key),
		Enum:       keyEnumOptions(key),
		StringEnum: keyStringEnum(key),
	}, true
}

// DefaultValue returns the decoded registered default for key, if any.
func DefaultValue(key Key) (any, bool) {
	raw, ok := preferenceDefaults[key]
	if !ok {
		return nil, false
	}
	return decodedValue(raw), true
}

// ResolvePreferenceValue validates raw against the preference key's registered
// type and enum constraints, converting enum string codes/labels to their
// canonical integer values. Passing nil clears the override back to default.
func ResolvePreferenceValue(key Key, raw any) (any, error) {
	meta, ok := LookupKeyMeta(key)
	if !ok {
		return nil, fmt.Errorf("unknown preference key %q", key)
	}
	if meta.ReadOnly {
		return nil, fmt.Errorf("ERR_PERMISSION_MISSING: preference %q can only be changed directly in Settings UI", key)
	}
	if raw == nil {
		return nil, nil
	}
	switch meta.Type {
	case "boolean":
		b, ok := raw.(bool)
		if !ok {
			return nil, fmt.Errorf("preference %q expects boolean", key)
		}
		return b, nil
	case "string":
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("preference %q expects string", key)
		}
		if len(meta.StringEnum) > 0 && !slices.Contains(meta.StringEnum, s) {
			return nil, fmt.Errorf("preference %q must be one of %v", key, meta.StringEnum)
		}
		return s, nil
	case "enum":
		switch v := raw.(type) {
		case string:
			if key == KeySubtitleMatching && strings.EqualFold(v, compat.LegacyNamespace) {
				return int(SubtitleMatchingBeePlayer), nil
			}
			for _, opt := range meta.Enum {
				if strings.EqualFold(v, opt.Code) || strings.EqualFold(v, opt.Label) {
					return opt.Value, nil
				}
			}
			return nil, fmt.Errorf("invalid enum choice %q for %q", v, key)
		case float64:
			if math.Trunc(v) != v {
				return nil, fmt.Errorf("preference %q expects integer enum value", key)
			}
			iv := int(v)
			for _, opt := range meta.Enum {
				if opt.Value == iv {
					return iv, nil
				}
			}
			return nil, fmt.Errorf("invalid enum value %d for %q", iv, key)
		case int:
			for _, opt := range meta.Enum {
				if opt.Value == v {
					return v, nil
				}
			}
			return nil, fmt.Errorf("invalid enum value %d for %q", v, key)
		case json.Number:
			iv, err := v.Int64()
			if err != nil {
				return nil, fmt.Errorf("preference %q expects integer enum value", key)
			}
			for _, opt := range meta.Enum {
				if opt.Value == int(iv) {
					return int(iv), nil
				}
			}
			return nil, fmt.Errorf("invalid enum value %d for %q", iv, key)
		default:
			return nil, fmt.Errorf("preference %q expects enum integer or string code", key)
		}
	case "integer":
		switch v := raw.(type) {
		case float64:
			if math.Trunc(v) != v {
				return nil, fmt.Errorf("preference %q expects integer", key)
			}
			return int(v), nil
		case int:
			return v, nil
		case json.Number:
			iv, err := v.Int64()
			if err != nil {
				return nil, fmt.Errorf("preference %q expects integer", key)
			}
			return int(iv), nil
		default:
			return nil, fmt.Errorf("preference %q expects integer", key)
		}
	case "number":
		switch v := raw.(type) {
		case float64:
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return nil, fmt.Errorf("preference %q expects finite number", key)
			}
			return v, nil
		case int:
			return float64(v), nil
		case json.Number:
			fv, err := v.Float64()
			if err != nil {
				return nil, fmt.Errorf("preference %q expects number", key)
			}
			return fv, nil
		default:
			return nil, fmt.Errorf("preference %q expects number", key)
		}
	case "array":
		if _, ok := raw.([]any); !ok {
			if _, okStr := raw.([]string); !okStr {
				return nil, fmt.Errorf("preference %q expects array", key)
			}
		}
		return raw, nil
	case "object":
		if _, ok := raw.(map[string]any); !ok {
			return nil, fmt.Errorf("preference %q expects object", key)
		}
		return raw, nil
	default:
		return raw, nil
	}
}

// Overrides returns a detached copy of all currently persisted overrides.
func (s *Store) Overrides() map[Key]json.RawMessage {
	if s == nil {
		return map[Key]json.RawMessage{}
	}
	raw := s.current().raw
	out := make(map[Key]json.RawMessage, len(raw))
	for k, v := range raw {
		if k == keyPreferencesSchemaVersion {
			continue
		}
		out[k] = append(json.RawMessage(nil), v...)
	}
	return out
}

// ResetKeys clears saved overrides for the specified keys in one atomic commit.
func (s *Store) ResetKeys(keys []Key) error {
	if len(keys) == 0 {
		return nil
	}
	return s.commit(func(old map[Key]json.RawMessage) (map[Key]json.RawMessage, []Key) {
		next := maps.Clone(old)
		var changed []Key
		for _, key := range keys {
			if _, exists := next[key]; exists {
				delete(next, key)
				changed = append(changed, key)
			}
		}
		return next, changed
	})
}

// ResetNonProtected clears all saved overrides except protected keys.
func (s *Store) ResetNonProtected() ([]Key, error) {
	var reset []Key
	err := s.commit(func(old map[Key]json.RawMessage) (map[Key]json.RawMessage, []Key) {
		next := make(map[Key]json.RawMessage)
		for k, v := range old {
			if k == keyPreferencesSchemaVersion || IsProtectedKey(k) {
				next[k] = v
				continue
			}
			reset = append(reset, k)
		}
		slices.Sort(reset)
		return next, reset
	})
	return reset, err
}

// AllStorageFolderKinds returns all supported storage folder kinds in UI order.
func AllStorageFolderKinds() []StorageFolderKind {
	return []StorageFolderKind{
		StorageDefaultOpen,
		StorageTemp,
		StoragePlaylists,
		StorageSubtitles,
		StorageScreenshots,
		StorageRecordVideo,
		StorageRecordAudio,
		StorageRecordStream,
		StorageRecordLive,
	}
}

// StorageFolderKeys returns the folder preference key and optional alongside-media key for kind.
func StorageFolderKeys(kind StorageFolderKind) (folder Key, alongsideMedia Key, ok bool) {
	pref, ok := storagePreferences[kind]
	return pref.folder, pref.alongsideMedia, ok
}

// SetStorageFolder updates a storage folder path (empty string resets to default)
// and optionally its alongside-media toggle when supported.
func SetStorageFolder(cfg *Store, kind StorageFolderKind, path *string, alongsideMedia *bool) error {
	pref, ok := storagePreferences[kind]
	if !ok || cfg == nil {
		return errors.New("unknown storage folder kind")
	}
	if path != nil {
		trimmed := strings.TrimSpace(*path)
		if trimmed == "" {
			if err := cfg.Set(pref.folder, nil); err != nil {
				return err
			}
		} else {
			if err := cfg.Set(pref.folder, trimmed); err != nil {
				return err
			}
		}
	}
	if alongsideMedia != nil {
		if pref.alongsideMedia == "" {
			return fmt.Errorf("storage folder %q does not support alongsideMedia", kind)
		}
		if err := cfg.Set(pref.alongsideMedia, *alongsideMedia); err != nil {
			return err
		}
	}
	return nil
}
