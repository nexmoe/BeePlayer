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

	// Track languages, subtitle appearance and online search.
	KeyAudioLanguage, KeyAudioAutoLoadExternal, KeySubLang, KeySubtitleMatching,
	KeySubVisible, KeySecondSubVisible, KeySubScale, KeySubAutoLoadPriorityString,
	KeyIgnoreAssStyles, KeySubOverrideLevel, KeySecondarySubOverrideLevel,
	KeySubTextFont, KeySubTextSize, KeySubTextColorString, KeySubBold, KeySubItalic,
	KeySubBlur, KeySubSpacing, KeySubBorderSize, KeySubBorderColorString,
	KeySubShadowSize, KeySubShadowColorString, KeySubBorderStyle,
	KeySubAlignX, KeySubAlignY, KeySubMarginX, KeySubMarginY, KeySubPos,
	KeyDisplayInLetterBox, KeySubScaleWithWindow, KeySubHdrPeak, KeyDefaultEncoding,
	KeyOnlineSubProvider, KeyAutoSearchOnlineSub, KeyAutoSearchThreshold,

	// Scraper selection, mirrors and saved filters and EQ.
	KeyScraperDoubanEnabled, KeyScraperBangumiEnabled, KeyScraperTVmazeEnabled,
	KeyScraperITunesEnabled, KeyScraperPriority,
	KeyTmdbMirrorURL, KeyTmdbImageMirrorURL, KeyOmdbMirrorURL,
	KeyDoubanMirrorURL, KeyBangumiMirrorURL,
	KeySavedVideoFilters, KeySavedAudioFilters, KeyAudioEQPreset, KeyAudioEQGains,
	KeyUserEQPresets,
}

// PortablePreferenceKeys returns a copy of the Sync v2 settings allowlist.
func PortablePreferenceKeys() []Key {
	return slices.Clone(portablePreferenceKeys)
}

func IsPortableKey(key Key) bool {
	return slices.Contains(portablePreferenceKeys, key)
}
