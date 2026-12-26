package config

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/i18n"
)

type enumChoice struct{ code, label, i18nKey string }

func preferenceEnumChoice[T ~int](choices map[T]enumChoice, value T) enumChoice {
	if choice, ok := choices[value]; ok {
		return choice
	}
	raw := strconv.Itoa(int(value))
	return enumChoice{code: raw, label: "Unknown (" + raw + ")"}
}

func preferenceEnumLabel[T ~int](choices map[T]enumChoice, value T) string {
	if choice, ok := choices[value]; ok {
		if choice.i18nKey != "" {
			return i18n.T(choice.i18nKey)
		}
		return choice.label
	}
	return i18n.Tf("enum.unknown", map[string]any{"value": strconv.Itoa(int(value))})
}

func decodePreferenceEnum[T ~int](data []byte, value *T, choices map[T]enumChoice) error {
	if len(data) > 0 && data[0] == '"' {
		var input string
		if err := json.Unmarshal(data, &input); err != nil {
			return err
		}
		for key, choice := range choices {
			if strings.EqualFold(input, choice.code) || strings.EqualFold(input, choice.label) {
				*value = key
				return nil
			}
		}
		return fmt.Errorf("invalid preference value %q", input)
	}
	if string(data) == "null" {
		return nil
	}
	var raw int
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if _, ok := choices[T(raw)]; !ok {
		return fmt.Errorf("invalid preference value %d", raw)
	}
	*value = T(raw)
	return nil
}

// The numeric values match IINA's stored preferences. String gives the IINA/mpv
// spelling, Label gives a UI label, and JSON accepts either the integer or its name.

// RenderMode controls the preferred video presentation path.
type RenderMode int

const (
	RenderModeAuto RenderMode = iota
	RenderModeNativeUnderlay
	RenderModeSharedTexture
)

var renderModeChoices = map[RenderMode]enumChoice{
	RenderModeAuto:           {"auto", "Auto", "enum.renderMode.auto"},
	RenderModeNativeUnderlay: {"nativeUnderlay", "Native Underlay", "enum.renderMode.nativeUnderlay"},
	RenderModeSharedTexture:  {"sharedTexture", "Shared Texture", "enum.renderMode.sharedTexture"},
}

func (v RenderMode) String() string { return preferenceEnumChoice(renderModeChoices, v).code }
func (v RenderMode) Label() string  { return preferenceEnumLabel(renderModeChoices, v) }
func (v *RenderMode) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, renderModeChoices)
}

type ActionAfterLaunch int

const (
	ActionAfterLaunchWelcomeWindow ActionAfterLaunch = 0
	ActionAfterLaunchOpenPanel     ActionAfterLaunch = 1
	ActionAfterLaunchNone          ActionAfterLaunch = 2
)

var actionAfterLaunchChoices = map[ActionAfterLaunch]enumChoice{
	ActionAfterLaunchWelcomeWindow: {"welcomeWindow", "Welcome Window", "enum.actionAfterLaunch.welcomeWindow"},
	ActionAfterLaunchOpenPanel:     {"openPanel", "Open Panel", "enum.actionAfterLaunch.openPanel"},
	ActionAfterLaunchNone:          {"none", "None", "enum.actionAfterLaunch.none"},
}

func (v ActionAfterLaunch) String() string {
	return preferenceEnumChoice(actionAfterLaunchChoices, v).code
}
func (v ActionAfterLaunch) Label() string {
	return preferenceEnumLabel(actionAfterLaunchChoices, v)
}
func (v *ActionAfterLaunch) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, actionAfterLaunchChoices)
}

type ArrowButtonAction int

const (
	ArrowButtonActionSpeed    ArrowButtonAction = 0
	ArrowButtonActionPlaylist ArrowButtonAction = 1
	ArrowButtonActionSeek     ArrowButtonAction = 2
)

var arrowButtonActionChoices = map[ArrowButtonAction]enumChoice{
	ArrowButtonActionSpeed:    {"speed", "Speed", "enum.arrowButtonAction.speed"},
	ArrowButtonActionPlaylist: {"playlist", "Playlist", "enum.arrowButtonAction.playlist"},
	ArrowButtonActionSeek:     {"seek", "Seek", "enum.arrowButtonAction.seek"},
}

func (v ArrowButtonAction) String() string {
	return preferenceEnumChoice(arrowButtonActionChoices, v).code
}
func (v ArrowButtonAction) Label() string {
	return preferenceEnumLabel(arrowButtonActionChoices, v)
}
func (v *ArrowButtonAction) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, arrowButtonActionChoices)
}

type Theme int

const (
	ThemeDark   Theme = 0
	ThemeLight  Theme = 2
	ThemeSystem Theme = 4
)

var themeChoices = map[Theme]enumChoice{
	ThemeDark:   {"dark", "Dark", "enum.theme.dark"},
	ThemeLight:  {"light", "Light", "enum.theme.light"},
	ThemeSystem: {"system", "System", "enum.theme.system"},
}

func (v Theme) String() string                   { return preferenceEnumChoice(themeChoices, v).code }
func (v Theme) Label() string                    { return preferenceEnumLabel(themeChoices, v) }
func (v *Theme) UnmarshalJSON(data []byte) error { return decodePreferenceEnum(data, v, themeChoices) }

type OSCPosition int

const (
	OSCPositionFloating OSCPosition = 0
	OSCPositionTop      OSCPosition = 1
	OSCPositionBottom   OSCPosition = 2
	OSCPositionMinimal  OSCPosition = 3
)

var oSCPositionChoices = map[OSCPosition]enumChoice{
	OSCPositionFloating: {"floating", "Floating", "enum.oscPosition.floating"},
	OSCPositionTop:      {"top", "Top", "enum.oscPosition.top"},
	OSCPositionBottom:   {"bottom", "Bottom", "enum.oscPosition.bottom"},
	OSCPositionMinimal:  {"minimal", "Minimal", "enum.oscPosition.minimal"},
}

func (v OSCPosition) String() string { return preferenceEnumChoice(oSCPositionChoices, v).code }
func (v OSCPosition) Label() string  { return preferenceEnumLabel(oSCPositionChoices, v) }
func (v *OSCPosition) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, oSCPositionChoices)
}

type SeekOption int

const (
	SeekOptionRelative SeekOption = 0
	SeekOptionExact    SeekOption = 1
	SeekOptionAuto     SeekOption = 2
)

var seekOptionChoices = map[SeekOption]enumChoice{
	SeekOptionRelative: {"relative", "Relative", "enum.seekOption.relative"},
	SeekOptionExact:    {"exact", "Exact", "enum.seekOption.exact"},
	SeekOptionAuto:     {"auto", "Auto", "enum.seekOption.auto"},
}

func (v SeekOption) String() string { return preferenceEnumChoice(seekOptionChoices, v).code }
func (v SeekOption) Label() string  { return preferenceEnumLabel(seekOptionChoices, v) }
func (v *SeekOption) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, seekOptionChoices)
}

type MouseClickAction int

const (
	MouseClickActionNone        MouseClickAction = 0
	MouseClickActionFullscreen  MouseClickAction = 1
	MouseClickActionPause       MouseClickAction = 2
	MouseClickActionHideOSC     MouseClickAction = 3
	MouseClickActionTogglePIP   MouseClickAction = 4
	MouseClickActionAbLoop      MouseClickAction = 5
	MouseClickActionResetSpeed  MouseClickAction = 6
	MouseClickActionContextMenu MouseClickAction = 7
)

var mouseClickActionChoices = map[MouseClickAction]enumChoice{
	MouseClickActionNone:        {"none", "None", "enum.mouseClickAction.none"},
	MouseClickActionFullscreen:  {"fullscreen", "Fullscreen", "enum.mouseClickAction.fullscreen"},
	MouseClickActionPause:       {"pause", "Pause", "enum.mouseClickAction.pause"},
	MouseClickActionHideOSC:     {"hideOSC", "Hide Playback Controls", "enum.mouseClickAction.hideOSC"},
	MouseClickActionTogglePIP:   {"togglePIP", "Toggle Picture-in-Picture", "enum.mouseClickAction.togglePIP"},
	MouseClickActionAbLoop:      {"abLoop", "A–B Loop", "enum.mouseClickAction.abLoop"},
	MouseClickActionResetSpeed:  {"resetSpeed", "Reset Speed", "enum.mouseClickAction.resetSpeed"},
	MouseClickActionContextMenu: {"contextMenu", "Show Context Menu", "enum.mouseClickAction.contextMenu"},
}

func (v MouseClickAction) String() string {
	return preferenceEnumChoice(mouseClickActionChoices, v).code
}
func (v MouseClickAction) Label() string {
	return preferenceEnumLabel(mouseClickActionChoices, v)
}
func (v *MouseClickAction) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, mouseClickActionChoices)
}

type ScrollAction int

const (
	ScrollActionVolume        ScrollAction = 0
	ScrollActionSeek          ScrollAction = 1
	ScrollActionNone          ScrollAction = 2
	ScrollActionPlaybackSpeed ScrollAction = 4
)

var scrollActionChoices = map[ScrollAction]enumChoice{
	ScrollActionVolume:        {"volume", "Volume", "enum.scrollAction.volume"},
	ScrollActionSeek:          {"seek", "Seek", "enum.scrollAction.seek"},
	ScrollActionNone:          {"none", "None", "enum.scrollAction.none"},
	ScrollActionPlaybackSpeed: {"playbackSpeed", "Playback Speed", "enum.scrollAction.playbackSpeed"},
}

func (v ScrollAction) String() string { return preferenceEnumChoice(scrollActionChoices, v).code }
func (v ScrollAction) Label() string  { return preferenceEnumLabel(scrollActionChoices, v) }
func (v *ScrollAction) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, scrollActionChoices)
}

type PinchAction int

const (
	PinchActionWindowSize PinchAction = 0
	PinchActionFullscreen PinchAction = 1
	PinchActionNone       PinchAction = 2
)

var pinchActionChoices = map[PinchAction]enumChoice{
	PinchActionWindowSize: {"windowSize", "Window Size", "enum.pinchAction.windowSize"},
	PinchActionFullscreen: {"fullscreen", "Fullscreen", "enum.pinchAction.fullscreen"},
	PinchActionNone:       {"none", "None", "enum.pinchAction.none"},
}

func (v PinchAction) String() string { return preferenceEnumChoice(pinchActionChoices, v).code }
func (v PinchAction) Label() string  { return preferenceEnumLabel(pinchActionChoices, v) }
func (v *PinchAction) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, pinchActionChoices)
}

type IINAAutoLoadAction int

const (
	IINAAutoLoadActionDisabled IINAAutoLoadAction = 0
	IINAAutoLoadActionMpvFuzzy IINAAutoLoadAction = 1
	IINAAutoLoadActionIina     IINAAutoLoadAction = 2
)

var iINAAutoLoadActionChoices = map[IINAAutoLoadAction]enumChoice{
	IINAAutoLoadActionDisabled: {"disabled", "Disabled", "enum.iinaAutoLoadAction.disabled"},
	IINAAutoLoadActionMpvFuzzy: {"mpvFuzzy", "mpv Fuzzy Match", "enum.iinaAutoLoadAction.mpvFuzzy"},
	IINAAutoLoadActionIina:     {"iina", "BeePlayer Matching", "enum.iinaAutoLoadAction.iina"},
}

func (v IINAAutoLoadAction) String() string {
	return preferenceEnumChoice(iINAAutoLoadActionChoices, v).code
}
func (v IINAAutoLoadAction) Label() string {
	return preferenceEnumLabel(iINAAutoLoadActionChoices, v)
}
func (v *IINAAutoLoadAction) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, iINAAutoLoadActionChoices)
}

type AutoLoadAction int

const (
	AutoLoadActionNo    AutoLoadAction = 0
	AutoLoadActionExact AutoLoadAction = 1
	AutoLoadActionFuzzy AutoLoadAction = 2
	AutoLoadActionAll   AutoLoadAction = 3
)

var autoLoadActionChoices = map[AutoLoadAction]enumChoice{
	AutoLoadActionNo:    {"no", "No", "enum.autoLoadAction.no"},
	AutoLoadActionExact: {"exact", "Exact", "enum.autoLoadAction.exact"},
	AutoLoadActionFuzzy: {"fuzzy", "Fuzzy", "enum.autoLoadAction.fuzzy"},
	AutoLoadActionAll:   {"all", "All", "enum.autoLoadAction.all"},
}

func (v AutoLoadAction) String() string { return preferenceEnumChoice(autoLoadActionChoices, v).code }
func (v AutoLoadAction) Label() string  { return preferenceEnumLabel(autoLoadActionChoices, v) }
func (v *AutoLoadAction) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, autoLoadActionChoices)
}

type SubOverrideLevel int

const (
	SubOverrideLevelYes   SubOverrideLevel = 0
	SubOverrideLevelForce SubOverrideLevel = 1
	SubOverrideLevelStrip SubOverrideLevel = 2
	SubOverrideLevelScale SubOverrideLevel = 3
	SubOverrideLevelNo    SubOverrideLevel = 4
)

var subOverrideLevelChoices = map[SubOverrideLevel]enumChoice{
	SubOverrideLevelYes:   {"yes", "Yes", "enum.subOverrideLevel.yes"},
	SubOverrideLevelForce: {"force", "Force", "enum.subOverrideLevel.force"},
	SubOverrideLevelStrip: {"strip", "Strip", "enum.subOverrideLevel.strip"},
	SubOverrideLevelScale: {"scale", "Scale", "enum.subOverrideLevel.scale"},
	SubOverrideLevelNo:    {"no", "No", "enum.subOverrideLevel.no"},
}

func (v SubOverrideLevel) String() string {
	return preferenceEnumChoice(subOverrideLevelChoices, v).code
}
func (v SubOverrideLevel) Label() string {
	return preferenceEnumLabel(subOverrideLevelChoices, v)
}
func (v *SubOverrideLevel) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, subOverrideLevelChoices)
}

type SubBorderStyle int

const (
	SubBorderStyleOutlineAndShadow SubBorderStyle = 1
	SubBorderStyleOpaqueBox        SubBorderStyle = 3
	SubBorderStyleBackgroundBox    SubBorderStyle = 4
)

var subBorderStyleChoices = map[SubBorderStyle]enumChoice{
	SubBorderStyleOutlineAndShadow: {"outline-and-shadow", "Outline And Shadow", "enum.subBorderStyle.outlineAndShadow"},
	SubBorderStyleOpaqueBox:        {"opaque-box", "Opaque Box", "enum.subBorderStyle.opaqueBox"},
	SubBorderStyleBackgroundBox:    {"background-box", "Background Box", "enum.subBorderStyle.backgroundBox"},
}

func (v SubBorderStyle) String() string { return preferenceEnumChoice(subBorderStyleChoices, v).code }
func (v SubBorderStyle) Label() string  { return preferenceEnumLabel(subBorderStyleChoices, v) }
func (v *SubBorderStyle) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, subBorderStyleChoices)
}

type SubAlignX int

const (
	SubAlignXLeft   SubAlignX = 0
	SubAlignXCenter SubAlignX = 1
	SubAlignXRight  SubAlignX = 2
)

var subAlignXChoices = map[SubAlignX]enumChoice{
	SubAlignXLeft:   {"left", "Left", "enum.subAlignX.left"},
	SubAlignXCenter: {"center", "Center", "enum.subAlignX.center"},
	SubAlignXRight:  {"right", "Right", "enum.subAlignX.right"},
}

func (v SubAlignX) String() string { return preferenceEnumChoice(subAlignXChoices, v).code }
func (v SubAlignX) Label() string  { return preferenceEnumLabel(subAlignXChoices, v) }
func (v *SubAlignX) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, subAlignXChoices)
}

type SubAlignY int

const (
	SubAlignYTop    SubAlignY = 0
	SubAlignYCenter SubAlignY = 1
	SubAlignYBottom SubAlignY = 2
)

var subAlignYChoices = map[SubAlignY]enumChoice{
	SubAlignYTop:    {"top", "Top", "enum.subAlignY.top"},
	SubAlignYCenter: {"center", "Center", "enum.subAlignY.center"},
	SubAlignYBottom: {"bottom", "Bottom", "enum.subAlignY.bottom"},
}

func (v SubAlignY) String() string { return preferenceEnumChoice(subAlignYChoices, v).code }
func (v SubAlignY) Label() string  { return preferenceEnumLabel(subAlignYChoices, v) }
func (v *SubAlignY) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, subAlignYChoices)
}

type RTSPTransportation int

const (
	RTSPTransportationLavf RTSPTransportation = 0
	RTSPTransportationTcp  RTSPTransportation = 1
	RTSPTransportationUdp  RTSPTransportation = 2
	RTSPTransportationHttp RTSPTransportation = 3
)

var rTSPTransportationChoices = map[RTSPTransportation]enumChoice{
	RTSPTransportationLavf: {"lavf", "FFmpeg Default", "enum.rtspTransportation.lavf"},
	RTSPTransportationTcp:  {"tcp", "TCP", "enum.rtspTransportation.tcp"},
	RTSPTransportationUdp:  {"udp", "UDP", "enum.rtspTransportation.udp"},
	RTSPTransportationHttp: {"http", "HTTP", "enum.rtspTransportation.http"},
}

func (v RTSPTransportation) String() string {
	return preferenceEnumChoice(rTSPTransportationChoices, v).code
}
func (v RTSPTransportation) Label() string {
	return preferenceEnumLabel(rTSPTransportationChoices, v)
}
func (v *RTSPTransportation) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, rTSPTransportationChoices)
}

type ScreenshotFormat int

const (
	ScreenshotFormatPng  ScreenshotFormat = 0
	ScreenshotFormatJpg  ScreenshotFormat = 1
	ScreenshotFormatJpeg ScreenshotFormat = 2
	ScreenshotFormatWebp ScreenshotFormat = 3
	ScreenshotFormatJxl  ScreenshotFormat = 4
	ScreenshotFormatAvif ScreenshotFormat = 5
)

var screenshotFormatChoices = map[ScreenshotFormat]enumChoice{
	ScreenshotFormatPng:  {"png", "PNG", ""},
	ScreenshotFormatJpg:  {"jpg", "JPG", ""},
	ScreenshotFormatJpeg: {"jpeg", "JPEG", ""},
	ScreenshotFormatWebp: {"webp", "WEBP", ""},
	ScreenshotFormatJxl:  {"jxl", "JXL", ""},
	ScreenshotFormatAvif: {"avif", "AVIF", ""},
}

func (v ScreenshotFormat) String() string {
	return preferenceEnumChoice(screenshotFormatChoices, v).code
}
func (v ScreenshotFormat) Label() string {
	return preferenceEnumLabel(screenshotFormatChoices, v)
}
func (v *ScreenshotFormat) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, screenshotFormatChoices)
}

type HardwareDecoderOption int

const (
	HardwareDecoderOptionDisabled HardwareDecoderOption = 0
	HardwareDecoderOptionAuto     HardwareDecoderOption = 1
	HardwareDecoderOptionAutoCopy HardwareDecoderOption = 2
)

var hardwareDecoderOptionChoices = map[HardwareDecoderOption]enumChoice{
	HardwareDecoderOptionDisabled: {"no", "Disabled", "enum.hardwareDecoder.disabled"},
	HardwareDecoderOptionAuto:     {"auto", "Auto", "enum.hardwareDecoder.auto"},
	HardwareDecoderOptionAutoCopy: {"auto-copy", "Auto (Copy)", "enum.hardwareDecoder.autoCopy"},
}

func (v HardwareDecoderOption) String() string {
	return preferenceEnumChoice(hardwareDecoderOptionChoices, v).code
}
func (v HardwareDecoderOption) Label() string {
	return preferenceEnumLabel(hardwareDecoderOptionChoices, v)
}
func (v *HardwareDecoderOption) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, hardwareDecoderOptionChoices)
}

type ToneMappingAlgorithmOption int

const (
	ToneMappingAlgorithmOptionAuto     ToneMappingAlgorithmOption = 0
	ToneMappingAlgorithmOptionClip     ToneMappingAlgorithmOption = 1
	ToneMappingAlgorithmOptionMobius   ToneMappingAlgorithmOption = 2
	ToneMappingAlgorithmOptionReinhard ToneMappingAlgorithmOption = 3
	ToneMappingAlgorithmOptionHable    ToneMappingAlgorithmOption = 4
	ToneMappingAlgorithmOptionBt_2390  ToneMappingAlgorithmOption = 5
	ToneMappingAlgorithmOptionGamma    ToneMappingAlgorithmOption = 6
	ToneMappingAlgorithmOptionLinear   ToneMappingAlgorithmOption = 7
)

var toneMappingAlgorithmOptionChoices = map[ToneMappingAlgorithmOption]enumChoice{
	ToneMappingAlgorithmOptionAuto:     {"auto", "Auto", "enum.toneMapping.auto"},
	ToneMappingAlgorithmOptionClip:     {"clip", "Clip", "enum.toneMapping.clip"},
	ToneMappingAlgorithmOptionMobius:   {"mobius", "Mobius", "enum.toneMapping.mobius"},
	ToneMappingAlgorithmOptionReinhard: {"reinhard", "Reinhard", "enum.toneMapping.reinhard"},
	ToneMappingAlgorithmOptionHable:    {"hable", "Hable", "enum.toneMapping.hable"},
	ToneMappingAlgorithmOptionBt_2390:  {"bt.2390", "BT.2390", "enum.toneMapping.bt2390"},
	ToneMappingAlgorithmOptionGamma:    {"gamma", "Gamma", "enum.toneMapping.gamma"},
	ToneMappingAlgorithmOptionLinear:   {"linear", "Linear", "enum.toneMapping.linear"},
}

func (v ToneMappingAlgorithmOption) String() string {
	return preferenceEnumChoice(toneMappingAlgorithmOptionChoices, v).code
}
func (v ToneMappingAlgorithmOption) Label() string {
	return preferenceEnumLabel(toneMappingAlgorithmOptionChoices, v)
}
func (v *ToneMappingAlgorithmOption) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, toneMappingAlgorithmOptionChoices)
}

type ResizeWindowTiming int

const (
	ResizeWindowTimingAlways       ResizeWindowTiming = 0
	ResizeWindowTimingOnlyWhenOpen ResizeWindowTiming = 1
	ResizeWindowTimingNever        ResizeWindowTiming = 2
)

var resizeWindowTimingChoices = map[ResizeWindowTiming]enumChoice{
	ResizeWindowTimingAlways:       {"always", "Always", "enum.resizeWindowTiming.always"},
	ResizeWindowTimingOnlyWhenOpen: {"onlyWhenOpen", "Only When Open", "enum.resizeWindowTiming.onlyWhenOpen"},
	ResizeWindowTimingNever:        {"never", "Never", "enum.resizeWindowTiming.never"},
}

func (v ResizeWindowTiming) String() string {
	return preferenceEnumChoice(resizeWindowTimingChoices, v).code
}
func (v ResizeWindowTiming) Label() string {
	return preferenceEnumLabel(resizeWindowTimingChoices, v)
}
func (v *ResizeWindowTiming) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, resizeWindowTimingChoices)
}

type ResizeWindowOption int

const (
	ResizeWindowOptionFitScreen   ResizeWindowOption = 0
	ResizeWindowOptionVideoSize05 ResizeWindowOption = 1
	ResizeWindowOptionVideoSize10 ResizeWindowOption = 2
	ResizeWindowOptionVideoSize15 ResizeWindowOption = 3
	ResizeWindowOptionVideoSize20 ResizeWindowOption = 4
)

var resizeWindowOptionChoices = map[ResizeWindowOption]enumChoice{
	ResizeWindowOptionFitScreen:   {"-1.0", "Fit Screen", "enum.resizeWindowOption.fitScreen"},
	ResizeWindowOptionVideoSize05: {"0.5", "50%", ""},
	ResizeWindowOptionVideoSize10: {"1.0", "100%", ""},
	ResizeWindowOptionVideoSize15: {"1.5", "150%", ""},
	ResizeWindowOptionVideoSize20: {"2.0", "200%", ""},
}

func (v ResizeWindowOption) String() string {
	return preferenceEnumChoice(resizeWindowOptionChoices, v).code
}
func (v ResizeWindowOption) Label() string {
	return preferenceEnumLabel(resizeWindowOptionChoices, v)
}
func (v *ResizeWindowOption) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, resizeWindowOptionChoices)
}

type WindowBehaviorWhenPip int

const (
	WindowBehaviorWhenPipDoNothing WindowBehaviorWhenPip = 0
	WindowBehaviorWhenPipHide      WindowBehaviorWhenPip = 1
	WindowBehaviorWhenPipMinimize  WindowBehaviorWhenPip = 2
)

var windowBehaviorWhenPipChoices = map[WindowBehaviorWhenPip]enumChoice{
	WindowBehaviorWhenPipDoNothing: {"doNothing", "Do Nothing", "enum.windowBehaviorWhenPip.doNothing"},
	WindowBehaviorWhenPipHide:      {"hide", "Hide", "enum.windowBehaviorWhenPip.hide"},
	WindowBehaviorWhenPipMinimize:  {"minimize", "Minimize", "enum.windowBehaviorWhenPip.minimize"},
}

func (v WindowBehaviorWhenPip) String() string {
	return preferenceEnumChoice(windowBehaviorWhenPipChoices, v).code
}
func (v WindowBehaviorWhenPip) Label() string {
	return preferenceEnumLabel(windowBehaviorWhenPipChoices, v)
}
func (v *WindowBehaviorWhenPip) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, windowBehaviorWhenPipChoices)
}

type ToolBarButton int

const (
	ToolBarButtonSettings   ToolBarButton = 0
	ToolBarButtonPlaylist   ToolBarButton = 1
	ToolBarButtonPip        ToolBarButton = 2
	ToolBarButtonFullScreen ToolBarButton = 3
	ToolBarButtonMusicMode  ToolBarButton = 4
	ToolBarButtonSubTrack   ToolBarButton = 5
	ToolBarButtonScreenshot ToolBarButton = 6
	ToolBarButtonPlugins    ToolBarButton = 7
	ToolBarButtonLiveText   ToolBarButton = 8
)

var toolBarButtonChoices = map[ToolBarButton]enumChoice{
	ToolBarButtonSettings:   {"settings", "Settings", "enum.toolBarButton.settings"},
	ToolBarButtonPlaylist:   {"playlist", "Playlist", "enum.toolBarButton.playlist"},
	ToolBarButtonPip:        {"pip", "Picture-in-Picture", "enum.toolBarButton.pip"},
	ToolBarButtonFullScreen: {"fullScreen", "Fullscreen", "enum.toolBarButton.fullScreen"},
	ToolBarButtonMusicMode:  {"musicMode", "Music Mode", "enum.toolBarButton.musicMode"},
	ToolBarButtonSubTrack:   {"subTrack", "Subtitle Track", "enum.toolBarButton.subTrack"},
	ToolBarButtonScreenshot: {"screenshot", "Screenshot", "enum.toolBarButton.screenshot"},
	ToolBarButtonPlugins:    {"plugins", "Plugins", "enum.toolBarButton.plugins"},
	ToolBarButtonLiveText:   {"liveText", "Live Text", "enum.toolBarButton.liveText"},
}

func (v ToolBarButton) String() string { return preferenceEnumChoice(toolBarButtonChoices, v).code }
func (v ToolBarButton) Label() string  { return preferenceEnumLabel(toolBarButtonChoices, v) }
func (v *ToolBarButton) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, toolBarButtonChoices)
}

type ReplayGainOption int

const (
	ReplayGainOptionNo    ReplayGainOption = 0
	ReplayGainOptionTrack ReplayGainOption = 1
	ReplayGainOptionAlbum ReplayGainOption = 2
)

var replayGainOptionChoices = map[ReplayGainOption]enumChoice{
	ReplayGainOptionNo:    {"no", "No", "enum.replayGain.no"},
	ReplayGainOptionTrack: {"track", "Track", "enum.replayGain.track"},
	ReplayGainOptionAlbum: {"album", "Album", "enum.replayGain.album"},
}

func (v ReplayGainOption) String() string {
	return preferenceEnumChoice(replayGainOptionChoices, v).code
}
func (v ReplayGainOption) Label() string {
	return preferenceEnumLabel(replayGainOptionChoices, v)
}
func (v *ReplayGainOption) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, replayGainOptionChoices)
}

type GaplessAudioOption int

const (
	GaplessAudioOptionDisabled GaplessAudioOption = 0
	GaplessAudioOptionWeak     GaplessAudioOption = 1
	GaplessAudioOptionStrong   GaplessAudioOption = 2
)

var gaplessAudioOptionChoices = map[GaplessAudioOption]enumChoice{
	GaplessAudioOptionDisabled: {"no", "Disabled", "enum.gaplessAudio.disabled"},
	GaplessAudioOptionWeak:     {"weak", "Weak", "enum.gaplessAudio.weak"},
	GaplessAudioOptionStrong:   {"yes", "Strong", "enum.gaplessAudio.strong"},
}

func (v GaplessAudioOption) String() string {
	return preferenceEnumChoice(gaplessAudioOptionChoices, v).code
}
func (v GaplessAudioOption) Label() string {
	return preferenceEnumLabel(gaplessAudioOptionChoices, v)
}
func (v *GaplessAudioOption) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, gaplessAudioOptionChoices)
}

type DefaultRepeatMode int

const (
	DefaultRepeatModePlaylist DefaultRepeatMode = 0
	DefaultRepeatModeFile     DefaultRepeatMode = 1
)

var defaultRepeatModeChoices = map[DefaultRepeatMode]enumChoice{
	DefaultRepeatModePlaylist: {"playlist", "Playlist", "enum.defaultRepeatMode.playlist"},
	DefaultRepeatModeFile:     {"file", "File", "enum.defaultRepeatMode.file"},
}

func (v DefaultRepeatMode) String() string {
	return preferenceEnumChoice(defaultRepeatModeChoices, v).code
}
func (v DefaultRepeatMode) Label() string {
	return preferenceEnumLabel(defaultRepeatModeChoices, v)
}
func (v *DefaultRepeatMode) UnmarshalJSON(data []byte) error {
	return decodePreferenceEnum(data, v, defaultRepeatModeChoices)
}

// LiquidGlassOption identifies which preference controls a Liquid Glass surface.
type LiquidGlassOption string

const (
	LiquidGlassOptionOSC     LiquidGlassOption = "osc"
	LiquidGlassOptionOSD     LiquidGlassOption = "osd"
	LiquidGlassOptionSidebar LiquidGlassOption = "sidebar"
)

func (v LiquidGlassOption) String() string { return string(v) }
func (v LiquidGlassOption) Label() string {
	switch v {
	case LiquidGlassOptionOSC:
		return i18n.T("enum.liquidGlass.osc")
	case LiquidGlassOptionOSD:
		return i18n.T("enum.liquidGlass.osd")
	case LiquidGlassOptionSidebar:
		return i18n.T("enum.liquidGlass.sidebar")
	default:
		return string(v)
	}
}
func (v LiquidGlassOption) Key() Key {
	switch v {
	case LiquidGlassOptionOSC:
		return KeyUseLiquidGlassOSC
	case LiquidGlassOptionOSD:
		return KeyUseLiquidGlassOSD
	case LiquidGlassOptionSidebar:
		return KeyUseLiquidGlassSidebar
	default:
		return ""
	}
}

const (
	PlaybackErrorShow   = "show-error"
	PlaybackErrorSkip   = "skip-next"
	PlaybackErrorClose  = "close"
	PlaybackErrorIgnore = "ignore"

	RepeatNone     = "none"
	RepeatFile     = "file"
	RepeatPlaylist = "playlist"
)
