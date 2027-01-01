package player

import (
	"context"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/render"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

type mpvPreference struct {
	option string
	key    config.Key
	value  func(*config.Store, config.Key) string
}

var mpvPreferencesByOption = []mpvPreference{
	{"icc-profile-auto", config.KeyLoadIccProfile, boolPreference},
	// mpv's HiDPI scaling makes a video pixel a logical pixel. Disable
	// that conversion when the preference asks for physical pixels.
	{"hidpi-window-scale", config.KeyUsePhysicalResolution, func(cfg *config.Store, key config.Key) string {
		return mpvFlag(!cfg.Bool(key))
	}},
	{"hwdec", config.KeyHardwareDecoder, enumPreference(config.HardwareDecoderOptionAuto)},
	{"vd-lavc-threads", config.KeyVideoThreads, intPreference},
	{"video-aspect-override", config.KeyVideoAspect, aspectPreference},
	{"video-rotate", config.KeyVideoRotate, rotationPreference},
	{"audio-pitch-correction", config.KeySpeedAudioPitchCorrection, boolPreference},
	{"audio-file-auto", config.KeyAudioAutoLoadExternal, func(cfg *config.Store, key config.Key) string {
		if cfg.Bool(key) {
			return "fuzzy"
		}
		return "no"
	}},
	{"hr-seek", config.KeySeekUseKeyframes, func(cfg *config.Store, key config.Key) string {
		return mpvFlag(!cfg.Bool(key))
	}},
	// SystemSync owns the application's sleep and display assertions.
	{"stop-screensaver", config.KeyPreventScreenSaver, func(*config.Store, config.Key) string { return "no" }},
	{"deinterlace", config.KeyVideoDeinterlace, boolPreference},
	{"contrast", config.KeyVideoContrast, picturePreference},
	{"brightness", config.KeyVideoBrightness, picturePreference},
	{"saturation", config.KeyVideoSaturation, picturePreference},
	{"gamma", config.KeyVideoGamma, picturePreference},
	{"hue", config.KeyVideoHue, picturePreference},
	{"ad-lavc-threads", config.KeyAudioThreads, intPreference},
	{"audio-delay", config.KeyAudioDelay, delayPreference},
	{"sub-use-margins", config.KeyDisplayInLetterBox, boolPreference},
	{"sub-ass-force-margins", config.KeyDisplayInLetterBox, boolPreference},
	{"alang", config.KeyAudioLanguage, (*config.Store).String},
	{"volume-max", config.KeyMaxVolume, intPreference},
	{"gapless-audio", config.KeyGaplessAudio, enumPreference(config.GaplessAudioOptionWeak)},
	{"replaygain", config.KeyReplayGain, enumPreference(config.ReplayGainOptionNo)},
	{"replaygain-preamp", config.KeyReplayGainPreamp, floatPreference},
	{"replaygain-fallback", config.KeyReplayGainFallback, floatPreference},
	{"replaygain-clip", config.KeyReplayGainClip, boolPreference},
	{"sub-visibility", config.KeySubVisible, boolPreference},
	{"secondary-sub-visibility", config.KeySecondSubVisible, boolPreference},
	{"sub-scale", config.KeySubScale, subScalePreference},
	{"sub-delay", config.KeySubDelay, delayPreference},
	{"sub-pos", config.KeySubPos, floatPreference},
	{"sub-hdr-peak", config.KeySubHdrPeak, floatPreference},
	{"image-subs-hdr-peak", config.KeyImageSubsHdrPeak, floatPreference},
	{"sub-align-x", config.KeySubAlignX, enumPreference(config.SubAlignXCenter)},
	{"sub-align-y", config.KeySubAlignY, enumPreference(config.SubAlignYBottom)},
	{"sub-margin-x", config.KeySubMarginX, roundedPreference},
	{"sub-margin-y", config.KeySubMarginY, roundedPreference},
	{"sub-font-size", config.KeySubTextSize, floatPreference},
	{"sub-color", config.KeySubTextColorString, (*config.Store).String},
	{"sub-bold", config.KeySubBold, boolPreference},
	{"sub-italic", config.KeySubItalic, boolPreference},
	{"sub-blur", config.KeySubBlur, floatPreference},
	{"sub-spacing", config.KeySubSpacing, floatPreference},
	{"sub-border-style", config.KeySubBorderStyle, enumPreference(config.SubBorderStyleOutlineAndShadow)},
	{"sub-border-size", config.KeySubBorderSize, floatPreference},
	{"sub-border-color", config.KeySubBorderColorString, (*config.Store).String},
	{"sub-shadow-offset", config.KeySubShadowSize, floatPreference},
	// libmpv names this color sub-back-color, also used by the box styles.
	{"sub-back-color", config.KeySubShadowColorString, (*config.Store).String},
	{"sub-scale-by-window", config.KeySubScaleWithWindow, boolPreference},
	{"secondary-sub-ass-override", config.KeySecondarySubOverrideLevel, enumPreference(config.SubOverrideLevelScale)},
	{"slang", config.KeySubLang, (*config.Store).String},
	{"http-proxy", config.KeyHttpProxy, proxyPreference},
	{"user-agent", config.KeyUserAgent, (*config.Store).String},
	{"rtsp-transport", config.KeyTransportRTSPThrough, enumPreference(config.RTSPTransportationTcp)},
	{"ytdl-raw-options", config.KeyYtdlRawOptions, (*config.Store).String},
	{"cache", config.KeyEnableCache, boolPreference},
	{"cache-pause-initial", config.KeyCachePauseInitial, boolPreference},
	{"cache-pause-wait", config.KeyCachePauseWait, floatPreference},
	{"cache-secs", config.KeySecPrefech, intPreference},
	{"demuxer-max-bytes", config.KeyDefaultCacheSize, func(cfg *config.Store, key config.Key) string {
		if cfg.Int(key) <= 0 {
			return ""
		}
		return intPreference(cfg, key) + "KiB"
	}},
}

func boolPreference(cfg *config.Store, key config.Key) string  { return mpvFlag(cfg.Bool(key)) }
func intPreference(cfg *config.Store, key config.Key) string   { return strconv.Itoa(cfg.Int(key)) }
func floatPreference(cfg *config.Store, key config.Key) string { return number(cfg.Float(key)) }
func roundedPreference(cfg *config.Store, key config.Key) string {
	return strconv.FormatFloat(cfg.Float(key), 'f', 0, 64)
}

func aspectPreference(cfg *config.Store, key config.Key) string {
	aspect, ok := model.ParseAspect(cfg.String(key))
	ratio := aspect.Value()
	// libmpv accepts positive aspect overrides up to 10.
	if ok && ratio > 0 && ratio <= 10 {
		return number(ratio)
	}
	return "-1"
}

func rotationPreference(cfg *config.Store, key config.Key) string {
	if !cfg.Bool(config.KeyAutoRotateVideo) && !cfg.HasOverride(key) {
		return "no"
	}
	angle := (cfg.Int(key)%360 + 360) % 360
	return strconv.Itoa((angle + 45) / 90 * 90 % 360)
}

func picturePreference(cfg *config.Store, key config.Key) string {
	return strconv.Itoa(min(100, max(-100, cfg.Int(key))))
}

func delayPreference(cfg *config.Store, key config.Key) string {
	return number(min(12, max(-12, cfg.Float(key))))
}

func subScalePreference(cfg *config.Store, key config.Key) string {
	scale := cfg.Float(key)
	if scale <= 0 {
		return "1"
	}
	return number(min(4, max(0.25, scale)))
}

func enumPreference[T fmt.Stringer](fallback T) func(*config.Store, config.Key) string {
	return func(cfg *config.Store, key config.Key) string {
		value := fallback
		if err := cfg.JSON(key, &value); err != nil {
			return fallback.String()
		}
		return value.String()
	}
}

func proxyPreference(cfg *config.Store, key config.Key) string {
	proxy := strings.TrimSpace(cfg.String(key))
	if proxy != "" && !strings.Contains(proxy, "://") {
		return "http://" + proxy
	}
	return proxy
}

var spdifPreferences = []struct {
	option string
	key    config.Key
}{
	{option: "ac3", key: config.KeySpdifAC3},
	{option: "dts", key: config.KeySpdifDTS},
	{option: "dts-hd", key: config.KeySpdifDTSHD},
	{option: "eac3", key: config.KeySpdifEAC3},
	{option: "truehd", key: config.KeySpdifTRUEHD},
}

const (
	openPauseHook  = "beeplayer:pause-when-opening"
	ytdlPathOption = "ytdl_hook-ytdl_path"
)

// The HDR surface applies its own defaults for these options each time it
// switches output format. Keep the player's configured values across switches.
var renderColorOptions = []string{"icc-profile-auto", "tone-mapping", "target-peak"}

var optionalMPVPreferences = []string{"tone-mapping-param", "sub-hdr-peak", "image-subs-hdr-peak", "ytdl", "ytdl-raw-options", "script-opts"}

type playerMPVPreferences struct {
	hdrScopes hdrScopesState
	core      *Core
	cfg       *config.Store

	mu           sync.Mutex
	closed       bool
	off          []func()
	previous     map[string]string
	rawBase      map[string]optionBaseline
	savedVolume  float64
	ytdlPath     string
	colorOptions map[string]string
	media        model.MediaAudioStatus
	unavailable  map[string]bool
}

type optionBaseline struct {
	value string
	known bool
}

func (p *playerMPVPreferences) values() map[string]string {
	cfg := p.cfg
	options := subtitleTextOptions(cfg)
	for _, pref := range mpvPreferencesByOption {
		options[pref.option] = pref.value(cfg, pref.key)
	}
	if cfg.Bool(config.KeyProtectBitmapSubPos) && p.core != nil && p.core.Info != nil {
		s := p.core.Info.Snapshot()
		for _, track := range s.SubTracks {
			if track.ID == s.SID && bitmapSubtitleCodec(track.Codec) {
				options["sub-pos"] = "100"
				break
			}
		}
	}
	options["video-crop"] = p.cropPreference()

	var codecs []string
	for _, pref := range spdifPreferences {
		if cfg.Bool(pref.key) {
			codecs = append(codecs, pref.option)
		}
	}
	options["audio-spdif"] = strings.Join(codecs, ",")
	options["audio-device"] = cfg.String(config.KeyAudioDevice)
	if options["audio-device"] == "" {
		options["audio-device"] = "auto"
	}

	options["volume"] = number(initialPlaybackVolume(cfg, p.savedVolume))
	options["sub-ass-override"] = enumPreference(config.SubOverrideLevelScale)(cfg, config.KeySubOverrideLevel)
	if cfg.Bool(config.KeyIgnoreAssStyles) {
		options["sub-ass-override"] = "strip"
	}

	options["tone-mapping"], options["target-peak"] = "auto", "auto"
	if cfg.Bool(config.KeyEnableToneMapping) {
		options["tone-mapping"] = enumPreference(config.ToneMappingAlgorithmOptionAuto)(cfg, config.KeyToneMappingAlgorithm)
		if cfg.Bool(config.KeyEnableToneMappingTargetPeakOverride) {
			options["target-peak"] = intPreference(cfg, config.KeyToneMappingTargetPeakOverride)
		}
		if cfg.Bool(config.KeyEnableToneMappingParamOverride) {
			options["tone-mapping-param"] = floatPreference(cfg, config.KeyToneMappingParamOverride)
		}
	}

	options["keep-open"] = boolPreference(cfg, config.KeyKeepOpenOnFileEnd)
	if cfg.Bool(config.KeyTrashFileOnFinish) {
		// Holding a file open suppresses END_FILE. Release it so the OS
		// can move it to Trash and we can distinguish EOF from user stops.
		options["keep-open"] = "no"
	} else if cfg.Bool(config.KeyKeepOpenOnFileEnd) && !cfg.Bool(config.KeyPlaylistAutoPlayNext) {
		options["keep-open"] = "always"
	}
	mode := playbackRepeatMode(cfg, p.media)
	options["loop-file"] = loopOption(mode == config.RepeatFile)
	options["loop-playlist"] = loopOption(mode == config.RepeatPlaylist)
	options["osd-level"] = "0"
	if useMPVOSD(cfg) {
		options["osd-level"] = "1"
	}
	options["ytdl"] = mpvFlag(p.builtinYTDL())
	return options
}

func bitmapSubtitleCodec(codec string) bool {
	switch strings.ToLower(codec) {
	case "hdmv_pgs_subtitle", "pgssub", "dvd_subtitle", "dvdsub", "dvb_subtitle", "dvbsub", "xsub":
		return true
	default:
		return false
	}
}

func (p *playerMPVPreferences) cropPreference() string {
	crop := strings.TrimSpace(p.cfg.String(config.KeyVideoCrop))
	if crop == "None" {
		return ""
	}
	if !slices.Contains(config.VideoCropPresets, crop) {
		return crop
	}
	if p.core.MPV == nil {
		return ""
	}

	// A bare W:H is a position in mpv's geometry syntax. Compute a centered
	// rectangle in the filtered frame's coordinates once a video is available.
	raw, err := p.core.MPV.GetNode("video-out-params")
	if err != nil {
		raw, _ = p.core.MPV.GetNode("video-params")
	}
	params, _ := raw.(map[string]any)
	w, h := videoParamInt(params, "w"), videoParamInt(params, "h")
	if w <= 0 || h <= 0 {
		return ""
	}
	par, _ := params["par"].(float64)
	if par <= 0 {
		par = 1
	}
	aspect, _ := model.ParseAspect(crop)
	ratio := aspect.Value() / par
	if videoParamInt(params, "rotate")%180 != 0 {
		ratio = 1 / aspect.Value() / par
	}
	width := max(1, int(math.Round(min(float64(w), float64(h)*ratio))))
	height := max(1, int(math.Round(min(float64(h), float64(w)/ratio))))
	if width == w && height == h {
		return ""
	}
	return fmt.Sprintf("%dx%d+%d+%d", width, height, (w-width)/2, (h-height)/2)
}

func useMPVOSD(cfg *config.Store) bool {
	return cfg != nil && cfg.Bool(config.KeyEnableAdvancedSettings) && cfg.Bool(config.KeyUseMpvOsd)
}

func (p *playerMPVPreferences) builtinYTDL() bool {
	managed := false
	if p.core.manager != nil {
		d := p.core.manager.Deps
		managed = d.YTDLP != nil && d.YTDLP.ManagedByPlugin || slices.Contains(d.PluginIDs, subtitle.YTDLPPluginID)
	}
	return subtitle.ShouldUseBuiltinYTDL(p.cfg.Bool(config.KeyYtdlEnabled), managed)
}

func (p *playerMPVPreferences) userOptions() (map[string]string, error) {
	if !p.cfg.Bool(config.KeyEnableAdvancedSettings) {
		return nil, nil
	}
	var pairs [][]string
	if err := p.cfg.JSON(config.KeyUserOptions, &pairs); err != nil {
		return nil, err
	}
	options := make(map[string]string, len(pairs))
	for _, pair := range pairs {
		if len(pair) >= 2 && pair[0] != "" {
			if platform.IsMobile() && pair[0] == "ytdl" {
				continue
			}
			options[pair[0]] = pair[1]
		}
	}
	return options, nil
}

func (c *Core) prepareMPVPreferences(options, optional map[string]string) error {
	cfg := c.deps.Config
	if cfg == nil {
		c.applyHardwarePreference(options)
		return nil
	}
	volume, _, _ := rememberedPlayback(cfg)
	p := &playerMPVPreferences{
		core: c, cfg: cfg, rawBase: make(map[string]optionBaseline),
		savedVolume: volume,
	}
	c.mpvPrefs = p
	p.previous = p.values()
	p.ytdlPath = p.ytdlSearchPath()
	for name, value := range p.previous {
		if value == "" && (name == "user-agent" || name == "demuxer-max-bytes") {
			continue
		}
		options[name] = value
	}
	c.applyHardwarePreference(options)
	options["pause"] = boolPreference(cfg, config.KeyPauseWhenOpen)
	// mpv discovers its config file and autoloaded scripts during initialization.
	if cfg.Bool(config.KeyEnableAdvancedSettings) && cfg.Bool(config.KeyUseUserDefinedConfDir) {
		if dir := expandPreferencePath(strings.TrimSpace(cfg.String(config.KeyUserDefinedConfDir))); dir != "" {
			options["config"], options["config-dir"] = "yes", dir
		}
	}

	raw, err := p.userOptions()
	if err != nil {
		return err
	}
	// Raw user options override the built-in preferences. The caller's
	// explicit pre-init options are applied last by Core.Start.
	for name, value := range raw {
		if _, explicit := c.deps.PreInitOptions[name]; explicit {
			continue
		}
		base, known := options[name]
		p.rawBase[name] = optionBaseline{value: base, known: known}
		options[name] = value
		p.previous[name] = value
	}
	if _, explicit := c.deps.PreInitOptions["script-opts"]; p.ytdlPath != "" && !explicit {
		if options["script-opts"] != "" {
			options["script-opts"] += ","
		}
		options["script-opts"] += fmt.Sprintf("%s=%%%d%%%s", ytdlPathOption, len(p.ytdlPath), p.ytdlPath)
	}
	for _, name := range optionalMPVPreferences {
		if value, exists := options[name]; exists {
			if _, explicit := raw[name]; !explicit {
				optional[name] = value
				delete(options, name)
			}
		}
	}
	return nil
}

func (c *Core) applyHardwarePreference(options map[string]string) {
	if c.manager == nil || c.manager.Deps.Hardware == nil {
		return
	}
	caps, err := c.manager.Deps.Hardware.Probe(context.Background())
	if err != nil {
		return
	}
	if codecs := platform.HWDecCodecs(caps); codecs != "" {
		options["hwdec-codecs"] = codecs
	} else {
		options["hwdec"] = "no"
	}
}

func expandPreferencePath(path string) string {
	if home, err := os.UserHomeDir(); err == nil {
		if path == "~" {
			return home
		}
		if rest, ok := strings.CutPrefix(filepath.ToSlash(path), "~/"); ok {
			return filepath.Join(home, rest)
		}
	}
	return path
}

func (p *playerMPVPreferences) ytdlSearchPath() string {
	manager := subtitle.YTDLPManager{SearchPath: p.cfg.String(config.KeyYtdlSearchPath)}
	if p.core.manager != nil && p.core.manager.Deps.YTDLP != nil {
		shared := p.core.manager.Deps.YTDLP
		manager.DataDir = shared.DataDir
		if path := shared.ResolveManaged(); path != "" {
			manager.SetManagedExecutable(path)
		}
	}
	if executable := manager.Resolve(); executable != "" {
		return strings.Join([]string{executable, "yt-dlp", "yt-dlp_x86", "youtube-dl"}, string(os.PathListSeparator))
	}
	return ""
}

func (c *Core) startMPVPreferences() {
	p := c.mpvPrefs
	if p == nil {
		return
	}
	applyRenderMode := func(config.Key, any) {
		mode := config.RenderModeAuto
		if p.cfg.JSON(config.KeyRenderMode, &mode) != nil {
			mode = config.RenderModeAuto
		}
		requested := render.RenderModeAuto
		switch mode {
		case config.RenderModeNativeUnderlay:
			requested = render.RenderModeNativeUnderlay
		case config.RenderModeSharedTexture:
			requested = render.RenderModeSharedTexture
		}
		_ = c.Engine.SetRenderMode(requested)
	}
	p.off = append(p.off, p.cfg.Subscribe(config.KeyRenderMode, applyRenderMode))
	applyRenderMode(config.KeyRenderMode, nil)
	// Initial video property events can already trigger a crop sync. Publish
	// the complete capability map under the same lock as syncOptions readers.
	unavailable := make(map[string]bool)
	for _, name := range optionalMPVPreferences {
		if _, err := c.MPV.GetString("option-info/" + name + "/type"); err != nil {
			unavailable[name] = true
		}
	}
	p.mu.Lock()
	p.unavailable = unavailable
	p.mu.Unlock()
	keys := []config.Key{
		config.KeyVideoCrop, config.KeyVideoFlipHorizontal, config.KeyVideoFlipVertical,
		config.KeyAudioEQPreset, config.KeyAudioEQGains,
		config.KeyAudioDevice, config.KeyAudioDeviceDesc,
		config.KeyEnableInitialVolume, config.KeyInitialVolume,
		config.KeyIgnoreAssStyles, config.KeySubOverrideLevel, config.KeySubTextFont, config.KeyDefaultEncoding,
		config.KeyProtectBitmapSubPos,
		config.KeyEnableToneMapping, config.KeyToneMappingAlgorithm,
		config.KeyEnableToneMappingTargetPeakOverride, config.KeyToneMappingTargetPeakOverride,
		config.KeyEnableToneMappingParamOverride, config.KeyToneMappingParamOverride,
		config.KeyKeepOpenOnFileEnd, config.KeyPlaylistAutoPlayNext, config.KeyAutoRepeat, config.KeyDefaultRepeatMode,
		config.KeyAutoRotateVideo, config.KeyTrashFileOnFinish, config.KeyVideoRepeatMode, config.KeyAudioRepeatMode,
		config.KeyYtdlEnabled, config.KeyYtdlSearchPath,
		config.KeyEnableAdvancedSettings, config.KeyUseMpvOsd, config.KeyUserOptions,
		config.KeyEnableLogging, config.KeyLogLevel,
	}
	for _, pref := range mpvPreferencesByOption {
		keys = append(keys, pref.key)
	}
	for _, pref := range spdifPreferences {
		keys = append(keys, pref.key)
	}
	for _, key := range slices.Compact(slices.Sorted(slices.Values(keys))) {
		p.off = append(p.off, p.cfg.Subscribe(key, func(key config.Key, _ any) { p.sync(key) }))
	}
	for _, key := range []config.Key{config.KeyHdrScopesEnabled, config.KeyHdrScopesMode} {
		p.off = append(p.off, p.cfg.Subscribe(key, func(config.Key, any) { c.syncHDRScopes() }))
	}
	p.sync("")
	if p.cfg.Bool(config.KeyHdrScopesEnabled) {
		c.syncHDRScopes()
	}
	p.observeRenderColorOptions()
	c.bindPlaybackMemory()
	c.MPV.AddHook(openPauseHook, "on_load", 0, func(done func()) {
		defer done()
		c.restorePlaybackMemory()
		p.applyOpenPause()
	})
}

const subtitleVisibilityHook = "beeplayer:subtitle-visibility"

func (c *Core) stopMPVPreferences() {
	if c.MPV != nil {
		c.MPV.RemoveHooks(subtitleVisibilityHook)
	}
	if p := c.mpvPrefs; p != nil {
		p.mu.Lock()
		p.closed = true
		if p.hdrScopes.path != "" {
			old := p.hdrScopes.path
			_ = c.replaceHDRScopes(&p.hdrScopes, false, p.hdrScopes.options)
			_ = os.Remove(old)
		}
		for _, off := range p.off {
			off()
		}
		p.mu.Unlock()
		c.MPV.RemoveHooks(openPauseHook)
		c.MPV.RemoveHooks(playbackMemoryHook)
	}
}

func (c *Core) bindSubtitleVisibility() {
	names := []string{"sub-visibility", "secondary-sub-visibility"}
	initial := make(map[string]string, len(names))
	for _, name := range names {
		c.removeWatchLaterOption(name)
		initial[name], _ = c.MPV.GetString(name)
	}
	for _, hook := range []string{"on_load", "on_after_end_file"} {
		c.MPV.AddHook(subtitleVisibilityHook, hook, 0, func(done func()) {
			defer done()
			values := initial
			if p := c.mpvPrefs; p != nil {
				p.mu.Lock()
				defer p.mu.Unlock()
				if p.closed {
					return
				}
				values = p.previous
			}
			// Older resume files can still set these options before on_load.
			for _, name := range names {
				want := values[name]
				if current, _ := c.MPV.GetString(name); want != "" && current != want {
					_ = c.MPV.SetString(name, want)
				}
			}
		})
	}
}

func (p *playerMPVPreferences) sync(key config.Key) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	errs := append(p.syncOptions(key), p.syncMediaFilters(key)...)
	if key == "" || key == config.KeyEnableAdvancedSettings || key == config.KeyEnableLogging || key == config.KeyLogLevel {
		if err := p.syncLogger(); err != nil {
			errs = append(errs, err)
		}
	}
	p.mu.Unlock()
	for _, err := range errs {
		logger.Logf(logger.General, logger.LevelWarning, "Apply player preference: %v", err)
	}
}

func (p *playerMPVPreferences) syncMediaFilters(key config.Key) []error {
	var errs []error
	for _, flip := range []struct {
		key config.Key
		set func(bool) error
	}{
		{config.KeyVideoFlipHorizontal, p.core.SetFlipHorizontal},
		{config.KeyVideoFlipVertical, p.core.SetFlipVertical},
	} {
		if key != "" && key != flip.key {
			continue
		}
		enabled := p.cfg.Bool(flip.key)
		if key == flip.key || (key == "" && enabled) {
			if err := flip.set(enabled); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", flip.key, err))
			}
		}
	}
	if key != "" && key != config.KeyAudioEQPreset && key != config.KeyAudioEQGains {
		return errs
	}

	eq := model.AudioEQ{Preset: p.cfg.String(config.KeyAudioEQPreset), Gains: config.ReadAudioEQGains(p.cfg)}
	var err error
	if eq.Preset == "Flat" && eq.Gains == [10]float64{} {
		err = p.core.ResetAudioEQ()
	} else {
		err = p.core.SetAudioEQ(eq)
	}
	if err != nil {
		errs = append(errs, fmt.Errorf("audio equalizer: %w", err))
	}
	return errs
}

func (c *Core) syncMPVCropPreference() {
	if p := c.mpvPrefs; p != nil {
		crop := strings.TrimSpace(p.cfg.String(config.KeyVideoCrop))
		if crop != "None" && slices.Contains(config.VideoCropPresets, crop) {
			p.sync(config.KeyVideoCrop)
		}
	}
}

func (p *playerMPVPreferences) syncOptions(key config.Key) []error {
	const toneParam = "tone-mapping-param"
	controller := p.core.MPV
	options := p.values()
	raw, err := p.userOptions()
	if err != nil {
		return []error{err}
	}
	var errs []error
	for name := range raw {
		if _, explicit := p.core.deps.PreInitOptions[name]; explicit {
			delete(raw, name)
			continue
		}
		if _, known := p.rawBase[name]; !known {
			value, err := controller.GetString("options/" + name)
			p.rawBase[name] = optionBaseline{value: value, known: err == nil}
		}
	}
	for name, base := range p.rawBase {
		if _, exists := raw[name]; exists {
			continue
		}
		if _, applied := p.previous[name]; !applied {
			delete(p.rawBase, name)
			continue
		}
		if name == toneParam && (!base.known || base.value == "default") {
			continue // Reset to the current algorithm's default below.
		}
		if _, managed := options[name]; managed {
			continue
		}
		if !base.known {
			base.value, _ = controller.GetString("option-info/" + name + "/default-value")
		}
		options[name] = base.value
	}
	maps.Copy(options, raw)

	_, paramConfigured := options[toneParam]
	_, paramApplied := p.previous[toneParam]
	resetToneParam := !paramConfigured && paramApplied
	if resetToneParam {
		options[toneParam] = ""
	}

	var scriptOptionsChanged bool
	for _, name := range slices.Sorted(maps.Keys(options)) {
		value := options[name]
		previous, seen := p.previous[name]
		_, rawOverride := raw[name]
		if !rawOverride && p.unavailable[name] {
			continue
		}
		if name == toneParam && resetToneParam {
			// mpv 0.41 exposes "default" but rejects writing it. Use the
			// default for the algorithm that is now set on the player.
			algorithm, tracked := p.colorOptions["tone-mapping"]
			if !tracked {
				algorithm, _ = controller.GetString("options/tone-mapping")
			}
			value = defaultToneMappingParam(algorithm)
		}
		forceRotation := name == "video-rotate" && (key == config.KeyVideoRotate ||
			(key == config.KeyAutoRotateVideo && !p.core.manualRotation.Load()))
		if seen && previous == value && !forceRotation {
			if !rawOverride {
				delete(p.rawBase, name)
			}
			continue
		}
		if _, explicit := p.core.deps.PreInitOptions[name]; explicit && key == "" {
			continue
		}
		if name == "video-rotate" && key == config.KeyAutoRotateVideo && p.core.manualRotation.Load() && !rawOverride {
			continue
		}
		requested := value
		if value == "" && !rawOverride && (name == "user-agent" || name == "demuxer-max-bytes") {
			value, _ = controller.GetString("option-info/" + name + "/default-value")
		}
		if err := controller.SetString("options/"+name, value); err != nil {
			errs = append(errs, fmt.Errorf("mpv option %s: %w", name, err))
			continue
		}
		p.previous[name] = requested
		if _, tracked := p.colorOptions[name]; tracked {
			if actual, err := controller.GetString("options/" + name); err == nil {
				p.colorOptions[name] = actual
			}
		}
		if !rawOverride {
			delete(p.rawBase, name)
		}
		scriptOptionsChanged = scriptOptionsChanged || name == "script-opts"
	}

	if key == "" || key == config.KeyAudioDevice || key == config.KeyAudioDeviceDesc {
		if _, explicit := p.core.deps.PreInitOptions["audio-device"]; !explicit || key != "" {
			if _, overridden := raw["audio-device"]; !overridden {
				if err := p.restoreAudioDevice(options["audio-device"]); err != nil {
					errs = append(errs, err)
				}
			}
		}
	}
	if !p.unavailable["script-opts"] && (key == "" || key == config.KeyYtdlSearchPath || scriptOptionsChanged) {
		if err := p.syncYTDLSearchPath(scriptOptionsChanged); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

func defaultToneMappingParam(algorithm string) string {
	switch algorithm {
	case "mobius", "spline":
		return "0.3"
	case "reinhard":
		return "0.5"
	case "gamma":
		return "1.8"
	default:
		return "1"
	}
}

func (p *playerMPVPreferences) observeRenderColorOptions() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.colorOptions = make(map[string]string, len(renderColorOptions))
	for _, name := range renderColorOptions {
		if value, err := p.core.MPV.GetString("options/" + name); err == nil {
			p.colorOptions[name] = value
		}
	}
	_, _ = p.core.MPV.AttachNative(func(lib *mpv.Library, handle uintptr) error {
		for name := range p.colorOptions {
			// The controller removes userdata 0 observers on shutdown.
			lib.ObserveProperty(handle, 0, "options/"+name, mpv.FormatNone)
		}
		return nil
	}, func() {})
}

func (c *Core) syncMPVRenderPreference(property string) {
	name, ok := strings.CutPrefix(property, "options/")
	if !ok || c.mpvPrefs == nil || !slices.Contains(renderColorOptions, name) {
		return
	}
	p := c.mpvPrefs
	p.mu.Lock()
	defer p.mu.Unlock()
	want, configured := p.colorOptions[name]
	if p.closed || !configured {
		return
	}
	if current, err := c.MPV.GetString(property); err == nil && current != want {
		_ = c.MPV.SetString(property, want)
	}
}

func (p *playerMPVPreferences) restoreAudioDevice(preferred string) error {
	controller := p.core.MPV
	node, err := controller.GetNode("audio-device-list")
	if err != nil {
		return err
	}
	devices, err := mpv.DecodeAudioDevices(node)
	if err != nil {
		return err
	}

	// Keep the saved name and description so an unavailable device can still
	// be displayed in Settings and restored in a later session.
	desc := p.cfg.String(config.KeyAudioDeviceDesc)
	device := "auto"
	matches := 0
	for _, candidate := range devices {
		if candidate.Name == preferred {
			return controller.SetString("audio-device", preferred)
		}
		if preferred != "auto" && candidate.Name != "auto" && desc != "" && candidate.Desc == desc {
			device = candidate.Name
			matches++
		}
	}
	if matches != 1 {
		device = "auto"
	}
	return controller.SetString("audio-device", device)
}

// RefreshYTDLP picks up a newly activated resolver package on the next open.
func (c *Core) RefreshYTDLP() {
	if p := c.mpvPrefs; p != nil {
		p.mu.Lock()
		defer p.mu.Unlock()
		if !p.closed {
			_ = p.syncYTDLSearchPath(false)
		}
	}
}

func (p *playerMPVPreferences) syncYTDLSearchPath(reapply bool) error {
	path := p.ytdlSearchPath()
	if path == p.ytdlPath && (!reapply || path == "") {
		return nil
	}
	node, err := p.core.MPV.GetNode("options/script-opts")
	if err != nil {
		return err
	}
	options, _ := node.(map[string]any)
	if options == nil {
		options = make(map[string]any)
	}
	pickedPath := path
	if path == "" {
		path = strings.Join([]string{"yt-dlp", "yt-dlp_x86", "youtube-dl"}, string(os.PathListSeparator))
	}
	options[ytdlPathOption] = path
	if err := p.core.MPV.SetNode("options/script-opts", options); err != nil {
		return err
	}
	p.ytdlPath = pickedPath
	return nil
}

func (p *playerMPVPreferences) syncLogger() error {
	log := logger.Default()
	log.SetLevel(logger.Level(p.cfg.Int(config.KeyLogLevel)))
	enabled := p.cfg.Bool(config.KeyEnableAdvancedSettings) && p.cfg.Bool(config.KeyEnableLogging)
	log.SetEnabled(enabled)
	if enabled && p.core.manager != nil {
		if ytdlp := p.core.manager.Deps.YTDLP; ytdlp != nil && ytdlp.DataDir != "" {
			return log.SetFile(filepath.Join(ytdlp.DataDir, "logs", "beeplayer.log"))
		}
	}
	return nil
}

// on_load runs for explicit opens and playlist advances, before mpv can
// start playback. Read the preference at that point so edits affect the next
// file without touching pause on the current file.
func (p *playerMPVPreferences) applyOpenPause() {
	value := boolPreference(p.cfg, config.KeyPauseWhenOpen)
	if value == "no" {
		raw, _ := p.userOptions()
		if option, ok := raw["pause"]; ok {
			value = option
		}
		if option, ok := p.core.deps.PreInitOptions["pause"]; ok {
			value = option
		}
	}
	_ = p.core.MPV.SetString("pause", value)
}

func (c *Core) emitPlaybackOSD(kind model.OSDType, message string) {
	if useMPVOSD(c.deps.Config) {
		if message != "" && c.MPV != nil {
			_ = c.MPV.Command("show-text", message)
		}
		return
	}
	c.Info.EmitOSD(model.OSDMessage{Type: kind, Text: message})
}
