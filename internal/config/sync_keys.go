package config

import "slices"

// portablePreferenceKeys is an explicit allowlist for the Sync v2 settings
// domain. New preferences are local until they are reviewed and added here.
var portablePreferenceKeys = []Key{
	// Appearance and language.
	KeyAppLanguage, KeyThemeMaterial, KeyUseLiquidGlassOSD, KeyUseLiquidGlassOSC,
	KeyUseLiquidGlassSidebar, KeyCompactUI, KeyDisableAnimations,
	KeyEnableOSD, KeyOsdAutoHideTimeout, KeyOsdTextSize,
	KeyDisableOSDFileStartMsg, KeyDisableOSDPauseResumeMsgs, KeyDisableOSDSeekMsg,
	KeyDisableOSDSpeedMsg, KeyControlBarToolbarButtons, KeyControlBarAutoHideTimeout,
	KeyEnableControlBarAutoHide, KeyShowChapterPos, KeyShowRemainingTime,
	KeyScaleRemainingTime, KeyTimeDisplayPrecision, KeyShowTimeMilliseconds,
	KeyThumbnailShowChapterTitle, KeyThumbnailShowTimestamp, KeySliderShowHoverTime,
	KeyUseMediaTitle, KeyPlaylistShowMetadata, KeyPlaylistShowMetadataInMusicMode,
	KeyMusicModeShowPlaylist, KeyMusicModeShowAlbumArt,

	// Playback, seeking and controls.
	KeyPauseWhenOpen, KeyKeepOpenOnFileEnd, KeyOnPlaybackError,
	KeyRecordPlaybackHistory, KeyAutoSwitchToMusicMode,
	KeySpeedAudioPitchCorrection, KeySpeedStep, KeyRememberedSpeed,
	KeyArrowHoldSpeedEnabled, KeyArrowHoldSpeedForward, KeyArrowHoldSpeedBackward,
	KeyVideoRepeatMode, KeyVideoShuffle, KeyAudioRepeatMode, KeyAudioShuffle,
	KeyAutoRepeat, KeyDefaultRepeatMode, KeyResumeLastPosition, KeyResumeAudioPosition,
	KeyPlaylistAutoAdd, KeyPlaylistAutoPlayNext, KeyPauseWhileSeeking,
	KeySeekStepNormal, KeySeekStepMedium, KeySeekStepLarge, KeySeekStepExtraLarge,
	KeySeekUseKeyframes, KeyUseExactSeek, KeyRelativeSeekAmount,
	KeyFollowGlobalSeekTypeWhenAdjustSlider, KeyArrowButtonAction,
	KeyVolumeScrollAmount, KeyPlaybackSpeedScrollAmount, KeyVerticalScrollAction,
	KeyHorizontalScrollAction, KeySingleClickAction, KeyDoubleClickAction,
	KeyRightClickAction, KeyMiddleClickAction, KeyCurrentInputConfigName,
	KeyDisplayKeyBindingRawValues, KeySkipIntroMode, KeySkipOutroMode,
	KeyTVBackDoublePressExit, KeyTVSwapConfirmBack, KeyTVNavigationSounds,

	// Track languages, subtitle appearance and online search.
	KeyAudioLanguage, KeyAudioAutoLoadExternal, KeySubLang, KeySubtitleMatching,
	KeyRememberedSubSelection, KeyRememberedSeriesSubSelections,
	KeySubVisible, KeySecondSubVisible, KeySubScale, KeySubAutoLoadPriorityString,
	KeyIgnoreAssStyles, KeySubOverrideLevel, KeySecondarySubOverrideLevel,
	KeySubTextFont, KeySubTextSize, KeySubTextColorString, KeySubBold, KeySubItalic,
	KeySubBlur, KeySubSpacing, KeySubBorderSize, KeySubBorderColorString,
	KeySubShadowSize, KeySubShadowColorString, KeySubBorderStyle,
	KeySubAlignX, KeySubAlignY, KeySubMarginX, KeySubMarginY, KeySubPos,
	KeyDisplayInLetterBox, KeySubScaleWithWindow, KeyProtectBitmapSubPos,
	KeySubHdrPeak, KeyImageSubsHdrPeak, KeyDefaultEncoding,
	KeyOnlineSubProvider, KeyOnlineSubProviders, KeyOnlineSubBilingual, KeyOnlineSubFormat,
	KeyAutoSearchOnlineSub, KeyAutoLoadOnlineSub, KeyAutoSearchThreshold,

	// Scraper selection, mirrors, AI model preferences, and saved filters and EQ.
	KeyScraperDoubanEnabled, KeyScraperBangumiEnabled, KeyScraperTVmazeEnabled,
	KeyScraperITunesEnabled, KeyScraperPriority,
	KeyTmdbMirrorURL, KeyTmdbImageMirrorURL, KeyOmdbMirrorURL,
	KeyDoubanMirrorURL, KeyBangumiMirrorURL,
	KeyAgentModelPreferences,
	KeySavedVideoFilters, KeySavedAudioFilters, KeyAudioEQPreset, KeyAudioEQGains,
	KeyUserEQPresets, KeyReplayGain, KeyReplayGainPreamp, KeyReplayGainClip, KeyReplayGainFallback,
}

// PortablePreferenceKeys returns a copy of the Sync v2 settings allowlist.
func PortablePreferenceKeys() []Key {
	return slices.Clone(portablePreferenceKeys)
}

func IsPortableKey(key Key) bool {
	return slices.Contains(portablePreferenceKeys, key)
}
