package config

import (
	"encoding/json"
	"runtime"

	"github.com/nexmoe/BeePlayer/internal/model"
)

// DefaultScreenshotTemplate is the default filename template for saved screenshots.
const DefaultScreenshotTemplate = "beeplayer.org-%F-%n"

// CloudSyncFeatureEnabled gates Sync v2 settings, MCP tools, and automatic sync.
const CloudSyncFeatureEnabled = true

// Key is the name used for a persisted preference.
type Key = string

// PluginThemeSelection ties a saved preset to its provider so another plugin
// registering the same theme ID cannot take over after an uninstall.
type PluginThemeSelection struct {
	PluginID string `json:"pluginId"`
	ThemeID  string `json:"themeId"`
}

const (
	KeyPluginDeveloperMode                     Key = "pluginDeveloperMode"
	KeyMCPServerEnabled                        Key = "mcpServerEnabled"
	KeyMCPServerPort                           Key = "mcpServerPort"
	KeyAppLanguage                             Key = "appLanguage"
	KeyAutoCheckUpdates                        Key = "autoCheckUpdates"
	KeyAutoDownloadUpdates                     Key = "autoDownloadUpdates"
	KeyAutoUpdateIntervalHours                 Key = "autoUpdateIntervalHours"
	KeyAlwaysOpenInNewWindow                   Key = "alwaysOpenInNewWindow"
	KeyGroupSimultaneousOpensInPlaylist        Key = "groupSimultaneousOpensInPlaylist"
	KeyAllowDuplicatePlayers                   Key = "allowDuplicatePlayers"
	KeyEnableCmdN                              Key = "enableCmdN"
	KeyRecordPlaybackHistory                   Key = "recordPlaybackHistory"
	KeyRecordRecentFiles                       Key = "recordRecentFiles"
	KeyTrackAllFilesInRecentOpenMenu           Key = "trackAllFilesInRecentOpenMenu"
	KeyThemeMaterial                           Key = "themeMaterial"
	KeyPluginTheme                             Key = "pluginTheme"
	KeyPluginUIEnabled                         Key = "pluginUIEnabled"
	KeyUseLiquidGlassOSD                       Key = "useLiquidGlassOSD"
	KeyUseLiquidGlassOSC                       Key = "useLiquidGlassOSC"
	KeyUseLiquidGlassSidebar                   Key = "useLiquidGlassSidebar"
	KeySoftVolume                              Key = "softVolume"
	KeyPauseWhenOpen                           Key = "pauseWhenOpen"
	KeyFullScreenWhenOpen                      Key = "fullScreenWhenOpen"
	KeyUseLegacyFullScreen                     Key = "useLegacyFullScreen"
	KeyBlackOutMonitor                         Key = "blackOutMonitor"
	KeyQuitWhenNoOpenedWindow                  Key = "quitWhenNoOpenedWindow"
	KeyKeepOpenOnFileEnd                       Key = "keepOpenOnFileEnd"
	KeyResizeWindowOnceOnVideo                 Key = "resizeWindowOnceOnVideo"
	KeyCenterWindowOnStart                     Key = "centerWindowOnStart"
	KeySpeedAudioPitchCorrection               Key = "speedAudioPitchCorrection"
	KeySpeedStep                               Key = "speedStep"
	KeyArrowHoldSpeedEnabled                   Key = "arrowHoldSpeedEnabled"
	KeyArrowHoldSpeedForward                   Key = "arrowHoldSpeedForward"
	KeyArrowHoldSpeedBackward                  Key = "arrowHoldSpeedBackward"
	KeyOnPlaybackError                         Key = "onPlaybackError"
	KeyVideoRepeatMode                         Key = "videoRepeatMode"
	KeyVideoShuffle                            Key = "videoShuffle"
	KeyAudioRepeatMode                         Key = "audioRepeatMode"
	KeyAudioShuffle                            Key = "audioShuffle"
	KeyAudioAutoLoadExternal                   Key = "audioAutoLoadExternal"
	KeyAutoRotateVideo                         Key = "autoRotateVideo"
	KeyUseMediaTitle                           Key = "useMediaTitle"
	KeyShowTimeMilliseconds                    Key = "showTimeMilliseconds"
	KeyResumeAudioPosition                     Key = "resumeAudioPosition"
	KeyHideCursorDuringPlayback                Key = "hideCursorDuringPlayback"
	KeyTrashFileOnFinish                       Key = "trashFileOnFinish"
	KeyThumbnailShowChapterTitle               Key = "thumbnailShowChapterTitle"
	KeyThumbnailShowTimestamp                  Key = "thumbnailShowTimestamp"
	KeySliderShowHoverTime                     Key = "sliderShowHoverTime"
	KeyPauseWhileSeeking                       Key = "pauseWhileSeeking"
	KeySeekStepNormal                          Key = "seekStepNormal"
	KeySeekStepMedium                          Key = "seekStepMedium"
	KeySeekStepLarge                           Key = "seekStepLarge"
	KeySeekStepExtraLarge                      Key = "seekStepExtraLarge"
	KeySeekUseKeyframes                        Key = "seekUseKeyframes"
	KeyResumeLastPosition                      Key = "resumeLastPosition"
	KeyPreventScreenSaver                      Key = "preventScreenSaver"
	KeyAllowScreenSaverForAudio                Key = "allowScreenSaverForAudio"
	KeyAlwaysFloatOnTop                        Key = "alwaysFloatOnTop"
	KeyAlwaysShowOnTopIcon                     Key = "alwaysShowOnTopIcon"
	KeyPauseWhenMinimized                      Key = "pauseWhenMinimized"
	KeyPauseWhenInactive                       Key = "pauseWhenInactive"
	KeyPlayWhenEnteringFullScreen              Key = "playWhenEnteringFullScreen"
	KeyPauseWhenLeavingFullScreen              Key = "pauseWhenLeavingFullScreen"
	KeyPauseWhenGoesToSleep                    Key = "pauseWhenGoesToSleep"
	KeyAutoRepeat                              Key = "autoRepeat"
	KeyDefaultRepeatMode                       Key = "defaultRepeatMode"
	KeyShowChapterPos                          Key = "showChapterPos"
	KeyScreenshotSaveToFile                    Key = "screenshotSaveToFile"
	KeyScreenshotCopyToClipboard               Key = "screenshotCopyToClipboard"
	KeyScreenshotFolder                        Key = "screenShotFolder"
	KeyScreenshotIncludeSubtitle               Key = "screenShotIncludeSubtitle"
	KeyScreenshotFormat                        Key = "screenShotFormat"
	KeyScreenshotTemplate                      Key = "screenShotTemplate"
	KeyScreenshotShowPreview                   Key = "screenshotShowPreview"
	KeyEnableLiveText                          Key = "enableLiveText"
	KeyPlaylistAutoAdd                         Key = "playlistAutoAdd"
	KeyPlaylistAutoPlayNext                    Key = "playlistAutoPlayNext"
	KeyPlaylistShowMetadata                    Key = "playlistShowMetadata"
	KeyPlaylistShowMetadataInMusicMode         Key = "playlistShowMetadataInMusicMode"
	KeyControlBarPositionHorizontal            Key = "controlBarPositionHorizontal"
	KeyControlBarPositionVertical              Key = "controlBarPositionVertical"
	KeyControlBarStickToCenter                 Key = "controlBarStickToCenter"
	KeyControlBarAutoHideTimeout               Key = "controlBarAutoHideTimeout"
	KeyEnableControlBarAutoHide                Key = "enableControlBarAutoHide"
	KeyControlBarToolbarButtons                Key = "controlBarToolbarButtons"
	KeyEnableOSD                               Key = "enableOSD"
	KeyDisableOSDFileStartMsg                  Key = "disableOSDFileStartMsg"
	KeyDisableOSDPauseResumeMsgs               Key = "disableOSDPauseResumeMsgs"
	KeyDisableOSDSeekMsg                       Key = "disableOSDSeekMsg"
	KeyDisableOSDSpeedMsg                      Key = "disableOSDSpeedMsg"
	KeyOsdAutoHideTimeout                      Key = "osdAutoHideTimeout"
	KeyOsdTextSize                             Key = "osdTextSize"
	KeyUsePhysicalResolution                   Key = "usePhysicalResolution"
	KeyInitialWindowSizePosition               Key = "initialWindowSizePosition"
	KeyLockViewportToVideoSize                 Key = "lockViewportToVideoSize"
	KeyResizeWindowTiming                      Key = "resizeWindowTiming"
	KeyResizeWindowOption                      Key = "resizeWindowOption"
	KeyOscPosition                             Key = "oscPosition"
	KeyDisablePlaySliderScrolling              Key = "disablePlaySliderScrolling"
	KeyDisableVolumeSliderScrolling            Key = "disableVolumeSliderScrolling"
	KeyLeadingSidebarWidth                     Key = "leadingSidebarWidth"
	KeyTrailingSidebarWidth                    Key = "trailingSidebarWidth"
	KeyAgentWindowSize                         Key = "agentWindowSize"
	KeyAgentWindowExpanded                     Key = "agentWindowExpanded"
	KeyAgentModelPreferences                   Key = "agentModelPreferences"
	KeyPrefetchPlaylistVideoDuration           Key = "prefetchPlaylistVideoDuration"
	KeyEnableThumbnailPreview                  Key = "enableThumbnailPreview"
	KeyMaxThumbnailPreviewCacheSize            Key = "maxThumbnailPreviewCacheSize"
	KeyEnableThumbnailForRemoteFiles           Key = "enableThumbnailForRemoteFiles"
	KeyThumbnailWidth                          Key = "thumbnailWidth"
	KeyAutoSwitchToMusicMode                   Key = "autoSwitchToMusicMode"
	KeyMusicModeShowPlaylist                   Key = "musicModeShowPlaylist"
	KeyMusicModeShowAlbumArt                   Key = "musicModeShowAlbumArt"
	KeyDisplayTimeAndBatteryInFullScreen       Key = "displayTimeAndBatteryInFullScreen"
	KeyWindowBehaviorWhenPip                   Key = "windowBehaviorWhenPip"
	KeyPauseWhenPip                            Key = "pauseWhenPip"
	KeyTogglePipByMinimizingWindow             Key = "togglePipByMinimizingWindow"
	KeyTogglePipByMinimizingWindowForVideoOnly Key = "togglePipByMinimizingWindowForVideoOnly"
	KeyDisableAnimations                       Key = "disableAnimations"
	KeyUnlockWindowAspectRatio                 Key = "unlockWindowAspectRatio"
	KeyCompactUI                               Key = "compactUI"
	KeyEdgeToEdgeVideo                         Key = "edgeToEdgeVideo"
	KeyDockedControlBarAndTitlebar             Key = "dockedControlBarAndTitlebar"
	KeySidebarSettingsDisplayAtLeading         Key = "sidebarSettingsDisplayAtLeading"
	KeySidebarPlaylistDisplayAtLeading         Key = "sidebarPlaylistDisplayAtLeading"
	KeySidebarPluginsDisplayAtLeading          Key = "sidebarPluginsDisplayAtLeading"
	KeyVideoThreads                            Key = "videoThreads"
	KeyVideoAspect                             Key = "videoAspect"
	KeyVideoCrop                               Key = "videoCrop"
	KeyVideoRotate                             Key = "videoRotate"
	KeyVideoFlipHorizontal                     Key = "videoFlipHorizontal"
	KeyVideoFlipVertical                       Key = "videoFlipVertical"
	KeyVideoDeinterlace                        Key = "videoDeinterlace"
	KeyVideoContrast                           Key = "videoContrast"
	KeyVideoBrightness                         Key = "videoBrightness"
	KeyVideoSaturation                         Key = "videoSaturation"
	KeyVideoGamma                              Key = "videoGamma"
	KeyVideoHue                                Key = "videoHue"
	KeyHardwareDecoder                         Key = "hardwareDecoder"
	KeyForceDedicatedGPU                       Key = "forceDedicatedGPU"
	KeyLoadIccProfile                          Key = "loadIccProfile"
	KeyHDMIHandshakeDelayMS                    Key = "hdmiHandshakeDelayMS"
	KeyTVBackDoublePressExit                   Key = "tvBackDoublePressExit"
	KeyTVSwapConfirmBack                       Key = "tvSwapConfirmBack"
	KeyTVNavigationSounds                      Key = "tvNavigationSounds"
	KeyTVLowEndNoGlass                         Key = "tvLowEndNoGlass"
	KeyEnableHdrSupport                        Key = "enableHdrSupport"
	KeyRenderMode                              Key = "renderMode"
	KeyProtectBitmapSubPos                     Key = "protectBitmapSubPos"
	KeyShowHdrBadge                            Key = "showHdrBadge"
	KeySubHdrPeak                              Key = "subHdrPeak"
	KeyImageSubsHdrPeak                        Key = "imageSubsHdrPeak"
	KeyEnableToneMapping                       Key = "enableToneMapping"
	KeyToneMappingTargetPeak                   Key = "toneMappingTargetPeak"
	KeyEnableToneMappingTargetPeakOverride     Key = "enableToneMappingTargetPeakOverride"
	KeyToneMappingTargetPeakOverride           Key = "toneMappingTargetPeakOverride"
	KeyToneMappingAlgorithm                    Key = "toneMappingAlgorithm"
	KeyEnableToneMappingParamOverride          Key = "enableToneMappingParamOverride"
	KeyToneMappingParamOverride                Key = "toneMappingParamOverride"
	KeyAudioDriverEnableAVFoundation           Key = "audioDriverEnableAVFoundation"
	KeyAudioThreads                            Key = "audioThreads"
	KeyAudioDelay                              Key = "audioDelay"
	KeyAudioEQPreset                           Key = "audioEQPreset"
	KeyAudioEQGains                            Key = "audioEQGains"
	KeyAudioLanguage                           Key = "audioLanguage"
	KeyMaxVolume                               Key = "maxVolume"
	KeySpdifAC3                                Key = "spdifAC3"
	KeySpdifDTS                                Key = "spdifDTS"
	KeySpdifDTSHD                              Key = "spdifDTSHD"
	KeySpdifEAC3                               Key = "spdifEAC3"
	KeySpdifTRUEHD                             Key = "spdifTRUEHD"
	KeyAudioDevice                             Key = "audioDevice"
	KeyAudioDeviceDesc                         Key = "audioDeviceDesc"
	KeyEnableInitialVolume                     Key = "enableInitialVolume"
	KeyInitialVolume                           Key = "initialVolume"
	KeyRememberedVolume                        Key = "rememberedVolume"
	KeyRememberedMuted                         Key = "rememberedMuted"
	KeyRememberedSpeed                         Key = "rememberedSpeed"
	KeyRememberedSubSelection                  Key = "rememberedSubSelection"
	KeyRememberedSeriesSubSelections           Key = "rememberedSeriesSubSelections"
	KeyReplayGain                              Key = "replayGain"
	KeyReplayGainPreamp                        Key = "replayGainPreamp"
	KeyReplayGainClip                          Key = "replayGainClip"
	KeyReplayGainFallback                      Key = "replayGainFallback"
	KeyGaplessAudio                            Key = "gaplessAudio"
	KeyUserEQPresets                           Key = "userEQPresets"
	KeySubtitleMatching                        Key = "subtitleMatching"
	KeySubVisible                              Key = "subVisible"
	KeySecondSubVisible                        Key = "secondSubVisible"
	KeySubScale                                Key = "subScale"
	KeySubDelay                                Key = "subDelay"
	KeySubAutoLoadPriorityString               Key = "subAutoLoadPriorityString"
	KeySubAutoLoadSearchPath                   Key = "subAutoLoadSearchPath"
	KeyIgnoreAssStyles                         Key = "ignoreAssStyles"
	KeySubOverrideLevel                        Key = "subOverrideLevel"
	KeySecondarySubOverrideLevel               Key = "secondarySubOverrideLevel"
	KeySubTextFont                             Key = "subTextFont"
	KeySubTextSize                             Key = "subTextSize"
	KeySubTextColorString                      Key = "subTextColorString"
	KeySubBold                                 Key = "subBold"
	KeySubItalic                               Key = "subItalic"
	KeySubBlur                                 Key = "subBlur"
	KeySubSpacing                              Key = "subSpacing"
	KeySubBorderSize                           Key = "subBorderSize"
	KeySubBorderColorString                    Key = "subBorderColorString"
	KeySubShadowSize                           Key = "subShadowSize"
	KeySubShadowColorString                    Key = "subShadowColorString"
	KeySubBorderStyle                          Key = "subBorderStyle"
	KeySubAlignX                               Key = "subAlignX"
	KeySubAlignY                               Key = "subAlignY"
	KeySubMarginX                              Key = "subMarginX"
	KeySubMarginY                              Key = "subMarginY"
	KeySubPos                                  Key = "subPos"
	KeySubLang                                 Key = "subLang"
	KeyLegacyOnlineSubSource                   Key = "onlineSubSource"
	KeyOnlineSubProvider                       Key = "onlineSubProvider"
	KeyOnlineSubProviders                      Key = "onlineSubProviders"
	KeyOnlineSubBilingual                      Key = "onlineSubBilingual"
	KeyOnlineSubFormat                         Key = "onlineSubFormat"
	KeyDisplayInLetterBox                      Key = "displayInLetterBox"
	KeySubScaleWithWindow                      Key = "subScaleWithWindow"
	KeyOpenSubUsername                         Key = "openSubUsername"
	KeyAssrtToken                              Key = "assrtToken"
	KeyDefaultEncoding                         Key = "defaultEncoding"
	KeyAutoSearchOnlineSub                     Key = "autoSearchOnlineSub"
	KeyAutoLoadOnlineSub                       Key = "autoLoadOnlineSub"
	KeyAutoSearchThreshold                     Key = "autoSearchThreshold"
	KeyHLSPreload                              Key = "hlsPreload"
	KeyAdaptiveBuffer                          Key = "adaptiveBuffer"
	KeyStartupSeconds                          Key = "startupSeconds"
	KeyPausedReadAhead                         Key = "pausedReadAhead"
	KeyRewindSeconds                           Key = "rewindSeconds"
	KeyStreamDiskBudgetMB                      Key = "streamDiskBudgetMB"
	KeyPreloadNext                             Key = "preloadNext"
	KeyAutoFailover                            Key = "autoFailover"
	KeyDiskBuffer                              Key = "diskBuffer"
	KeyEnableCache                             Key = "enableCache"
	KeyDefaultCacheSize                        Key = "defaultCacheSize"
	KeyCachePauseInitial                       Key = "cachePauseInitial"
	KeyCachePauseWait                          Key = "cachePauseWait"
	KeySecPrefech                              Key = "secPrefech"
	KeyShowBufferingThrobber                   Key = "showBufferingThrobber"
	KeyShowSeekingThrobber                     Key = "showSeekingThrobber"
	KeyUserAgent                               Key = "userAgent"
	KeyTransportRTSPThrough                    Key = "transportRTSPThrough"
	KeyTmdbMirrorURL                           Key = "tmdbMirrorURL"
	KeyTmdbImageMirrorURL                      Key = "tmdbImageMirrorURL"
	KeyOmdbMirrorURL                           Key = "omdbMirrorURL"
	KeyScraperDoubanEnabled                    Key = "scraperDoubanEnabled"
	KeyDoubanMirrorURL                         Key = "doubanMirrorUrl"
	KeyScraperBangumiEnabled                   Key = "scraperBangumiEnabled"
	KeyScraperTVmazeEnabled                    Key = "scraperTVmazeEnabled"
	KeyScraperITunesEnabled                    Key = "scraperITunesEnabled"
	KeyBangumiMirrorURL                        Key = "bangumiMirrorUrl"
	KeyScraperPriority                         Key = "scraperPriority"
	KeyHdrScopesEnabled                        Key = "hdrScopesEnabled"
	KeyHdrScopesMode                           Key = "hdrScopesMode"
	KeyReviewMode                              Key = "reviewMode"
	KeyReviewAutoSuggestStudio                 Key = "reviewAutoSuggestStudio"
	KeyReviewColorPreset                       Key = "reviewColorPreset"
	KeyReviewColorRange                        Key = "reviewColorRange"
	KeyReviewLUTDirs                           Key = "reviewLUTDirs"
	KeyReviewFavoriteLUTs                      Key = "reviewFavoriteLUTs"
	KeyReviewAutoMatchLUT                      Key = "reviewAutoMatchLUT"
	KeyReviewAutoMatchRules                    Key = "reviewAutoMatchRules"
	KeyReviewGuideAspect                       Key = "reviewGuideAspect"
	KeyReviewGuideDimming                      Key = "reviewGuideDimming"
	KeyReviewGuideSafeAction                   Key = "reviewGuideSafeAction"
	KeyReviewGuideSafeTitle                    Key = "reviewGuideSafeTitle"
	KeyReviewGuideThirds                       Key = "reviewGuideThirds"
	KeyReviewGuideCrosshair                    Key = "reviewGuideCrosshair"
	KeyReviewScopesLayout                      Key = "reviewScopesLayout"
	KeyReviewScopesTap                         Key = "reviewScopesTap"
	KeyReviewScopesScale                       Key = "reviewScopesScale"
	KeyReviewScopesComposite                   Key = "reviewScopesComposite"
	KeyReviewSidecarAutoSave                   Key = "reviewSidecarAutoSave"
	KeyReviewTimecodeDisplay                   Key = "reviewTimecodeDisplay"
	KeyCloudSyncEnabled                        Key = "cloudSyncEnabled"
	KeyCloudSyncSourceID                       Key = "cloudSyncSourceID"
	KeyCloudSyncPath                           Key = "cloudSyncPath"
	KeySyncV2Transport                         Key = "syncV2Transport"
	KeySyncV2DomainPlayback                    Key = "syncV2DomainPlayback"
	KeySyncV2DomainLibrary                     Key = "syncV2DomainLibrary"
	KeySyncV2DomainSettings                    Key = "syncV2DomainSettings"
	KeySyncV2DomainPluginsReview               Key = "syncV2DomainPluginsReview"
	KeySyncV2DomainSecrets                     Key = "syncV2DomainSecrets"
	KeySyncV2DesktopScanOnly                   Key = "syncV2DesktopScanOnly"
	KeySyncV2E2EEEnabled                       Key = "syncV2E2EEEnabled"
	KeySyncV2VaultID                           Key = "syncV2VaultID"
	KeySyncV2VaultSalt                         Key = "syncV2VaultSalt"
	KeySyncV2KDFMode                           Key = "syncV2KDFMode"
	KeyDownloadDir                             Key = "downloadDir"
	KeyDownloadConcurrency                     Key = "downloadConcurrency"
	KeyDownloadSpeedLimitKB                    Key = "downloadSpeedLimitKB"
	KeyDownloadPauseDuringPlayback             Key = "downloadPauseDuringPlayback"
	KeyDownloadDeleteOnWatched                 Key = "downloadDeleteOnWatched"
	KeyLibraryAutoScan                         Key = "libraryAutoScan"
	KeySkipIntroMode                           Key = "skipIntroMode"
	KeySkipOutroMode                           Key = "skipOutroMode"
	KeyMediaServerMaxBitrateMbps               Key = "mediaServerMaxBitrateMbps"
	KeyHttpProxy                               Key = "httpProxy"
	KeyUseExactSeek                            Key = "useExactSeek"
	KeyRelativeSeekAmount                      Key = "relativeSeekAmount"
	KeyArrowButtonAction                       Key = "arrowBtnAction"
	KeyVolumeScrollAmount                      Key = "volumeScrollAmount"
	KeyPlaybackSpeedScrollAmount               Key = "playbackSpeedScrollAmount"
	KeyVerticalScrollAction                    Key = "verticalScrollAction"
	KeyHorizontalScrollAction                  Key = "horizontalScrollAction"
	KeyVideoViewAcceptsFirstMouse              Key = "videoViewAcceptsFirstMouse"
	KeySingleClickAction                       Key = "singleClickAction"
	KeyDoubleClickAction                       Key = "doubleClickAction"
	KeyRightClickAction                        Key = "rightClickAction"
	KeyMiddleClickAction                       Key = "middleClickAction"
	KeyPinchAction                             Key = "pinchAction"
	KeyForceTouchAction                        Key = "forceTouchAction"
	KeyShowRemainingTime                       Key = "showRemainingTime"
	KeyScaleRemainingTime                      Key = "scaleRemainingTime"
	KeyTimeDisplayPrecision                    Key = "timeDisplayPrecision"
	KeyTouchbarShowRemainingTime               Key = "touchbarShowRemainingTime"
	KeyFollowGlobalSeekTypeWhenAdjustSlider    Key = "followGlobalSeekTypeWhenAdjustSlider"
	KeyUseMediaKeys                            Key = "useMediaKeys"
	KeyUseAppleRemote                          Key = "useAppleRemote"
	KeyCurrentInputConfigName                  Key = "currentInputConfigName"
	KeyEnableAdvancedSettings                  Key = "enableAdvancedSettings"
	KeyUseMpvOsd                               Key = "useMpvOsd"
	KeyEnableLogging                           Key = "enableLogging"
	KeyLogLevel                                Key = "logLevel"
	KeyDisplayKeyBindingRawValues              Key = "displayKeyBindingRawValues"
	KeyUserOptions                             Key = "userOptions"
	KeyUseUserDefinedConfDir                   Key = "useUserDefinedConfDir"
	KeyUserDefinedConfDir                      Key = "userDefinedConfDir"
	KeyWatchProperties                         Key = "watchProperties"
	KeySavedVideoFilters                       Key = "savedVideoFilters"
	KeySavedAudioFilters                       Key = "savedAudioFilters"
	KeyEnableRecentDocumentsWorkaround         Key = "enableRecentDocumentsWorkaround"
	KeyRecentDocuments                         Key = "recentDocuments"
	KeyEnableFFmpegImageDecoder                Key = "enableFFmpegImageDecoder"
	KeyEnableHdrWorkaround                     Key = "enableHdrWorkaround"
	KeyEnableNowPlayingArtwork                 Key = "enableNowPlayingArtwork"
	KeyEnableDisplayIdle                       Key = "enableDisplayIdle"
	KeyEnableWrongScreenWorkaround             Key = "enableWrongScreenWorkaround"

	KeyAssocExtensions           Key = "assocExtensions"
	KeyAssocCustomExtensions     Key = "assocCustomExtensions"
	KeyAssocIconStyle            Key = "assocIconStyle"
	KeyAssocOpenDialogExtensions Key = "assocOpenDialogExtensions"
	KeyAssocFolderContextMenu    Key = "assocFolderContextMenu"
	KeyAssocShowPlaylistMenu     Key = "assocShowPlaylistMenu"
	KeyAssocShowPlayMenu         Key = "assocShowPlayMenu"
	KeyAssocAutoPlayVideo        Key = "assocAutoPlayVideo"
	KeyAssocAutoPlayAudio        Key = "assocAutoPlayAudio"
	KeyAssocAutoPlayAudioCD      Key = "assocAutoPlayAudioCD"
	KeyAssocAutoPlayVCD          Key = "assocAutoPlayVCD"
	KeyAssocAutoPlaySVCD         Key = "assocAutoPlaySVCD"
	KeyAssocAutoPlayDVD          Key = "assocAutoPlayDVD"
	KeyAssocAutoPlayBluRay       Key = "assocAutoPlayBluRay"

	KeyDismissDefaultPlayerPrompt Key = "dismissDefaultPlayerPrompt"
)

// userEQPresets has no registered default. A missing value remains absent.
var preferenceDefaults = encodeDefaults(map[Key]any{
	KeyPluginDeveloperMode:                     false,
	KeyMCPServerEnabled:                        true,
	KeyMCPServerPort:                           0,
	KeyAppLanguage:                             "",
	KeyAutoCheckUpdates:                        true,
	KeyAutoDownloadUpdates:                     true,
	KeyAutoUpdateIntervalHours:                 24,
	KeyAlwaysOpenInNewWindow:                   true,
	KeyGroupSimultaneousOpensInPlaylist:        false,
	KeyAllowDuplicatePlayers:                   false,
	KeyEnableCmdN:                              false,
	KeyRecordPlaybackHistory:                   true,
	KeyRecordRecentFiles:                       true,
	KeyTrackAllFilesInRecentOpenMenu:           true,
	KeyThemeMaterial:                           ThemeDark,
	KeyPluginTheme:                             PluginThemeSelection{},
	KeyPluginUIEnabled:                         true,
	KeyUseLiquidGlassOSD:                       true,
	KeyUseLiquidGlassOSC:                       true,
	KeyUseLiquidGlassSidebar:                   true,
	KeySoftVolume:                              100,
	KeyPauseWhenOpen:                           false,
	KeyFullScreenWhenOpen:                      false,
	KeyUseLegacyFullScreen:                     false,
	KeyBlackOutMonitor:                         false,
	KeyQuitWhenNoOpenedWindow:                  false,
	KeyKeepOpenOnFileEnd:                       true,
	KeyResizeWindowOnceOnVideo:                 false,
	KeyCenterWindowOnStart:                     false,
	KeySpeedAudioPitchCorrection:               true,
	KeySpeedStep:                               float64(0.1),
	KeyArrowHoldSpeedEnabled:                   true,
	KeyArrowHoldSpeedForward:                   float64(2.0),
	KeyArrowHoldSpeedBackward:                  float64(0.5),
	KeyOnPlaybackError:                         PlaybackErrorShow,
	KeyVideoRepeatMode:                         RepeatNone,
	KeyVideoShuffle:                            false,
	KeyAudioRepeatMode:                         RepeatNone,
	KeyAudioShuffle:                            false,
	KeyAudioAutoLoadExternal:                   false,
	KeyAutoRotateVideo:                         true,
	KeyUseMediaTitle:                           true,
	KeyShowTimeMilliseconds:                    false,
	KeyResumeAudioPosition:                     false,
	KeyHideCursorDuringPlayback:                true,
	KeyTrashFileOnFinish:                       false,
	KeyThumbnailShowChapterTitle:               true,
	KeyThumbnailShowTimestamp:                  true,
	KeySliderShowHoverTime:                     true,
	KeyPauseWhileSeeking:                       false,
	KeySeekStepNormal:                          float64(5),
	KeySeekStepMedium:                          float64(30),
	KeySeekStepLarge:                           float64(60),
	KeySeekStepExtraLarge:                      float64(300),
	KeySeekUseKeyframes:                        true,
	KeyResumeLastPosition:                      true,
	KeyPreventScreenSaver:                      true,
	KeyAllowScreenSaverForAudio:                false,
	KeyAlwaysFloatOnTop:                        false,
	KeyAlwaysShowOnTopIcon:                     false,
	KeyPauseWhenMinimized:                      false,
	KeyPauseWhenInactive:                       false,
	KeyPlayWhenEnteringFullScreen:              false,
	KeyPauseWhenLeavingFullScreen:              false,
	KeyPauseWhenGoesToSleep:                    true,
	KeyAutoRepeat:                              false,
	KeyDefaultRepeatMode:                       DefaultRepeatModePlaylist,
	KeyShowChapterPos:                          false,
	KeyScreenshotSaveToFile:                    true,
	KeyScreenshotCopyToClipboard:               false,
	KeyScreenshotFolder:                        "~/Pictures/Screenshots",
	KeyScreenshotIncludeSubtitle:               true,
	KeyScreenshotFormat:                        ScreenshotFormatPng,
	KeyScreenshotTemplate:                      DefaultScreenshotTemplate,
	KeyScreenshotShowPreview:                   true,
	KeyEnableLiveText:                          false,
	KeyPlaylistAutoAdd:                         true,
	KeyPlaylistAutoPlayNext:                    true,
	KeyPlaylistShowMetadata:                    true,
	KeyPlaylistShowMetadataInMusicMode:         true,
	KeyControlBarPositionHorizontal:            float64(0.5),
	KeyControlBarPositionVertical:              float64(0.1),
	KeyControlBarStickToCenter:                 true,
	KeyControlBarAutoHideTimeout:               float64(2.5),
	KeyEnableControlBarAutoHide:                true,
	KeyControlBarToolbarButtons:                []ToolBarButton{ToolBarButtonPlugins, ToolBarButtonPip, ToolBarButtonPlaylist, ToolBarButtonSettings},
	KeyEnableOSD:                               true,
	KeyDisableOSDFileStartMsg:                  false,
	KeyDisableOSDPauseResumeMsgs:               false,
	KeyDisableOSDSeekMsg:                       false,
	KeyDisableOSDSpeedMsg:                      false,
	KeyOsdAutoHideTimeout:                      float64(1),
	KeyOsdTextSize:                             float64(20),
	KeyUsePhysicalResolution:                   true,
	KeyInitialWindowSizePosition:               "",
	KeyLockViewportToVideoSize:                 true,
	KeyResizeWindowTiming:                      ResizeWindowTimingOnlyWhenOpen,
	KeyResizeWindowOption:                      ResizeWindowOptionVideoSize10,
	KeyOscPosition:                             OSCPositionFloating,
	KeyDisablePlaySliderScrolling:              false,
	KeyDisableVolumeSliderScrolling:            false,
	KeyLeadingSidebarWidth:                     420,
	KeyTrailingSidebarWidth:                    420,
	KeyAgentWindowSize:                         map[string]any{},
	KeyAgentWindowExpanded:                     false,
	KeyAgentModelPreferences:                   map[string]any{},
	KeyPrefetchPlaylistVideoDuration:           true,
	KeyEnableThumbnailPreview:                  true,
	KeyMaxThumbnailPreviewCacheSize:            500,
	KeyEnableThumbnailForRemoteFiles:           false,
	KeyThumbnailWidth:                          320,
	KeyAutoSwitchToMusicMode:                   true,
	KeyMusicModeShowPlaylist:                   false,
	KeyMusicModeShowAlbumArt:                   true,
	KeyDisplayTimeAndBatteryInFullScreen:       false,
	KeyWindowBehaviorWhenPip:                   WindowBehaviorWhenPipHide,
	KeyPauseWhenPip:                            false,
	KeyTogglePipByMinimizingWindow:             false,
	KeyTogglePipByMinimizingWindowForVideoOnly: false,
	KeyDisableAnimations:                       false,
	KeyUnlockWindowAspectRatio:                 false,
	KeyCompactUI:                               false,
	KeyEdgeToEdgeVideo:                         false,
	KeyDockedControlBarAndTitlebar:             false,
	KeySidebarSettingsDisplayAtLeading:         false,
	KeySidebarPlaylistDisplayAtLeading:         true,
	KeySidebarPluginsDisplayAtLeading:          true,
	KeyVideoThreads:                            0,
	KeyVideoAspect:                             "",
	KeyVideoCrop:                               "",
	KeyVideoRotate:                             0,
	KeyVideoFlipHorizontal:                     false,
	KeyVideoFlipVertical:                       false,
	KeyVideoDeinterlace:                        false,
	KeyVideoContrast:                           0,
	KeyVideoBrightness:                         0,
	KeyVideoSaturation:                         0,
	KeyVideoGamma:                              0,
	KeyVideoHue:                                0,
	KeyHardwareDecoder:                         HardwareDecoderOptionAuto,
	KeyForceDedicatedGPU:                       false,
	KeyLoadIccProfile:                          true,
	KeyHDMIHandshakeDelayMS:                    0,
	KeyTVBackDoublePressExit:                   true,
	KeyTVLowEndNoGlass:                         false,
	KeyTVSwapConfirmBack:                       false,
	KeyTVNavigationSounds:                      true,
	KeyEnableHdrSupport:                        true,
	KeyRenderMode:                              RenderModeAuto,
	KeyProtectBitmapSubPos:                     false,
	KeyShowHdrBadge:                            true,
	KeySubHdrPeak:                              float64(203),
	KeyImageSubsHdrPeak:                        float64(203),
	KeyEnableToneMapping:                       true,
	KeyToneMappingTargetPeak:                   0,
	KeyEnableToneMappingTargetPeakOverride:     false,
	KeyToneMappingTargetPeakOverride:           400,
	KeyToneMappingAlgorithm:                    ToneMappingAlgorithmOptionAuto,
	KeyEnableToneMappingParamOverride:          false,
	KeyToneMappingParamOverride:                float64(1),
	KeyAudioDriverEnableAVFoundation:           false,
	KeyAudioThreads:                            0,
	KeyAudioDelay:                              float64(0),
	KeyAudioEQPreset:                           "Flat",
	KeyAudioEQGains:                            []float64{0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
	KeyAudioLanguage:                           "",
	KeyMaxVolume:                               100,
	KeySpdifAC3:                                false,
	KeySpdifDTS:                                false,
	KeySpdifDTSHD:                              false,
	KeySpdifEAC3:                               false,
	KeySpdifTRUEHD:                             false,
	KeyAudioDevice:                             "auto",
	KeyAudioDeviceDesc:                         "Autoselect device",
	KeyEnableInitialVolume:                     false,
	KeyInitialVolume:                           100,
	KeyRememberedVolume:                        100.0,
	KeyRememberedMuted:                         false,
	KeyRememberedSpeed:                         1.0,
	KeyRememberedSubSelection:                  map[string]any{},
	KeyRememberedSeriesSubSelections:           map[string]any{},
	KeyReplayGain:                              ReplayGainOptionNo,
	KeyReplayGainPreamp:                        0,
	KeyReplayGainClip:                          false,
	KeyReplayGainFallback:                      0,
	KeyGaplessAudio:                            GaplessAudioOptionWeak,
	KeySubtitleMatching:                        SubtitleMatchingBeePlayer,
	KeySubVisible:                              true,
	KeySecondSubVisible:                        true,
	KeySubScale:                                float64(1),
	KeySubDelay:                                float64(0),
	KeySubAutoLoadPriorityString:               "",
	KeySubAutoLoadSearchPath:                   "./*",
	KeyIgnoreAssStyles:                         false,
	KeySubOverrideLevel:                        SubOverrideLevelScale,
	KeySecondarySubOverrideLevel:               SubOverrideLevelScale,
	KeySubTextFont:                             "sans-serif",
	KeySubTextSize:                             float64(55),
	KeySubTextColorString:                      "1.0/1.0/1.0/1.0",
	KeySubBold:                                 false,
	KeySubItalic:                               false,
	KeySubBlur:                                 float64(0),
	KeySubSpacing:                              float64(0),
	KeySubBorderSize:                           float64(3),
	KeySubBorderColorString:                    "0.0/0.0/0.0/1.0",
	KeySubShadowSize:                           float64(0),
	KeySubShadowColorString:                    "0.0/0.0/0.0/0.0",
	KeySubBorderStyle:                          SubBorderStyleOutlineAndShadow,
	KeySubAlignX:                               SubAlignXCenter,
	KeySubAlignY:                               SubAlignYBottom,
	KeySubMarginX:                              float64(25),
	KeySubMarginY:                              float64(22),
	KeySubPos:                                  float64(100),
	KeySubLang:                                 "",
	KeyLegacyOnlineSubSource:                   1,
	KeyOnlineSubProvider:                       ":opensubtitles",
	KeyOnlineSubProviders:                      []string{":subf2m", ":subvault", ":shooter"},
	KeyOnlineSubBilingual:                      false,
	KeyOnlineSubFormat:                         "",
	KeyDisplayInLetterBox:                      true,
	KeySubScaleWithWindow:                      true,
	KeyOpenSubUsername:                         "",
	KeyAssrtToken:                              "",
	KeyDefaultEncoding:                         "auto",
	KeyAutoSearchOnlineSub:                     true,
	KeyAutoLoadOnlineSub:                       false,
	KeyAutoSearchThreshold:                     0,
	KeyHLSPreload:                              true,
	KeyAdaptiveBuffer:                          true,
	KeyStartupSeconds:                          3,
	KeyPausedReadAhead:                         600,
	KeyRewindSeconds:                           120,
	KeyStreamDiskBudgetMB:                      2048,
	KeyPreloadNext:                             true,
	KeyAutoFailover:                            true,
	KeyDiskBuffer:                              true,
	KeyEnableCache:                             true,
	KeyDefaultCacheSize:                        DefaultNetworkCacheKiB,
	KeyCachePauseInitial:                       true,
	KeyCachePauseWait:                          DefaultNetworkRecoverySeconds,
	KeySecPrefech:                              DefaultNetworkReadAheadSeconds,
	KeyShowBufferingThrobber:                   true,
	KeyShowSeekingThrobber:                     true,
	KeyUserAgent:                               "",
	KeyTransportRTSPThrough:                    RTSPTransportationTcp,
	KeyTmdbMirrorURL:                           "",
	KeyTmdbImageMirrorURL:                      "",
	KeyOmdbMirrorURL:                           "",
	KeyScraperDoubanEnabled:                    true,
	KeyDoubanMirrorURL:                         "",
	KeyScraperBangumiEnabled:                   true,
	KeyScraperTVmazeEnabled:                    true,
	KeyScraperITunesEnabled:                    true,
	KeyBangumiMirrorURL:                        "",
	KeyScraperPriority:                         "", // Automatic, based on the requested metadata language.
	KeyHdrScopesEnabled:                        false,
	KeyHdrScopesMode:                           "stats",
	KeyReviewMode:                              "cinema",
	KeyReviewAutoSuggestStudio:                 true,
	KeyReviewColorPreset:                       "rec709-gamma24",
	KeyReviewColorRange:                        "auto",
	KeyReviewLUTDirs:                           []string{},
	KeyReviewFavoriteLUTs:                      []string{},
	KeyReviewAutoMatchLUT:                      true,
	KeyReviewAutoMatchRules:                    map[string]string{},
	KeyReviewGuideAspect:                       "none",
	KeyReviewGuideDimming:                      0.5,
	KeyReviewGuideSafeAction:                   false,
	KeyReviewGuideSafeTitle:                    false,
	KeyReviewGuideThirds:                       false,
	KeyReviewGuideCrosshair:                    false,
	KeyReviewScopesLayout:                      "corner",
	KeyReviewScopesTap:                         "pre-lut",
	KeyReviewScopesScale:                       "nits",
	KeyReviewScopesComposite:                   []string{},
	KeyReviewSidecarAutoSave:                   false,
	KeyReviewTimecodeDisplay:                   "source",
	KeyCloudSyncEnabled:                        false,
	KeyCloudSyncSourceID:                       "",
	KeyCloudSyncPath:                           "/beeplayer-sync/snapshot.json",
	KeySyncV2Transport:                         defaultSyncV2Transport(),
	KeySyncV2DomainPlayback:                    true,
	KeySyncV2DomainLibrary:                     true,
	KeySyncV2DomainSettings:                    true,
	KeySyncV2DomainPluginsReview:               true,
	KeySyncV2DomainSecrets:                     true,
	KeySyncV2DesktopScanOnly:                   true,
	KeySyncV2E2EEEnabled:                       true,
	KeySyncV2VaultID:                           "",
	KeySyncV2VaultSalt:                         "",
	KeySyncV2KDFMode:                           "recovery_key",
	KeyDownloadDir:                             "",
	KeyDownloadConcurrency:                     2,
	KeyDownloadSpeedLimitKB:                    0,
	KeyDownloadPauseDuringPlayback:             true,
	KeyDownloadDeleteOnWatched:                 false,
	KeyLibraryAutoScan:                         true,
	KeySkipIntroMode:                           "button",
	KeySkipOutroMode:                           "button",
	KeyMediaServerMaxBitrateMbps:               0,
	KeyHttpProxy:                               "",
	KeyUseExactSeek:                            SeekOptionRelative,
	KeyRelativeSeekAmount:                      3,
	KeyArrowButtonAction:                       ArrowButtonActionSpeed,
	KeyVolumeScrollAmount:                      3,
	KeyPlaybackSpeedScrollAmount:               3,
	KeyVerticalScrollAction:                    ScrollActionVolume,
	KeyHorizontalScrollAction:                  ScrollActionSeek,
	KeyVideoViewAcceptsFirstMouse:              false,
	KeySingleClickAction:                       MouseClickActionPause,
	KeyDoubleClickAction:                       MouseClickActionFullscreen,
	KeyRightClickAction:                        MouseClickActionContextMenu,
	KeyMiddleClickAction:                       MouseClickActionNone,
	KeyPinchAction:                             PinchActionWindowSize,
	KeyForceTouchAction:                        MouseClickActionNone,
	KeyShowRemainingTime:                       false,
	KeyScaleRemainingTime:                      false,
	KeyTimeDisplayPrecision:                    0,
	KeyTouchbarShowRemainingTime:               true,
	KeyFollowGlobalSeekTypeWhenAdjustSlider:    false,
	KeyUseMediaKeys:                            true,
	KeyUseAppleRemote:                          false,
	KeyCurrentInputConfigName:                  "BeePlayer Default",
	KeyEnableAdvancedSettings:                  false,
	KeyUseMpvOsd:                               false,
	KeyEnableLogging:                           false,
	KeyLogLevel:                                1,
	KeyDisplayKeyBindingRawValues:              false,
	KeyUserOptions:                             [][]string{},
	KeyUseUserDefinedConfDir:                   false,
	KeyUserDefinedConfDir:                      "~/.config/mpv/",
	KeyWatchProperties:                         []string{},
	KeySavedVideoFilters:                       []model.SavedFilter{},
	KeySavedAudioFilters:                       []model.SavedFilter{},
	KeyEnableRecentDocumentsWorkaround:         false,
	KeyRecentDocuments:                         []any{},
	KeyEnableFFmpegImageDecoder:                true,
	KeyEnableHdrWorkaround:                     false,
	KeyEnableNowPlayingArtwork:                 true,
	KeyEnableDisplayIdle:                       true,
	KeyEnableWrongScreenWorkaround:             true,

	KeyAssocExtensions:           nil,
	KeyAssocCustomExtensions:     []CustomFileAssociation{},
	KeyAssocIconStyle:            "default",
	KeyAssocOpenDialogExtensions: []string{},
	KeyAssocFolderContextMenu:    false,
	KeyAssocShowPlaylistMenu:     true,
	KeyAssocShowPlayMenu:         true,
	KeyAssocAutoPlayVideo:        false,
	KeyAssocAutoPlayAudio:        false,
	KeyAssocAutoPlayAudioCD:      false,
	KeyAssocAutoPlayVCD:          false,
	KeyAssocAutoPlaySVCD:         false,
	KeyAssocAutoPlayDVD:          false,
	KeyAssocAutoPlayBluRay:       false,

	KeyDismissDefaultPlayerPrompt: false,
})

func defaultSyncV2Transport() string {
	switch runtime.GOOS {
	case "darwin", "ios":
		return "icloud"
	default:
		return "none"
	}
}

func encodeDefaults(values map[Key]any) map[Key]json.RawMessage {
	defaults := make(map[Key]json.RawMessage, len(values))
	for key, value := range values {
		data, err := json.Marshal(value)
		if err != nil {
			panic(err)
		}
		defaults[key] = data
	}
	return defaults
}

// Forward buffering limits for on-demand network media.
const (
	// Five minutes plus headroom for segment boundaries. The byte limit
	// is a ceiling, not a reservation. It must be set before mpv goes idle.
	DefaultNetworkReadAheadSeconds = 330
	DefaultNetworkCacheKiB         = 2 * 1024 * 1024
	DefaultNetworkRecoverySeconds  = 8.0
)

// Defaults returns an independent snapshot of the registered defaults.
func Defaults() map[Key]json.RawMessage {
	result := make(map[Key]json.RawMessage, len(preferenceDefaults))
	for key, data := range preferenceDefaults {
		result[key] = append(json.RawMessage(nil), data...)
	}
	return result
}
