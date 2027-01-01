package settings

import (
	"fmt"
	"math"
	"strings"
	"sync/atomic"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
)

const customAspectOptionValue = "__custom__"

var videoAspectPresetValues = []string{"", "4:3", "16:9", "16:10", "21:9", "5:4"}

func isPresetVideoAspect(v string) bool {
	for _, p := range videoAspectPresetValues {
		if v == p {
			return true
		}
	}
	return false
}

func kubaiDynamicBadgeStyle(colors func() kubaiColors, active func() bool) s.Attr {
	return s.Of(
		s.Height(24),
		s.Padding(0, 8),
		s.Radius(999),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.FontSize(11.5),
		s.FontWeight(s.Medium),
		s.FontFeatures("tnum"),
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if active != nil && active() {
				return s.Of(s.Background(sc.brand.Alpha(0.14)), s.TextColor(sc.brand))
			}
			return s.Of(s.Background(sc.mutedBg), s.TextColor(sc.textSecondary))
		}),
	)
}

func (w *SettingsWindow) buildPageVideo() *Page {
	cfg := w.deps.Config
	sections := []*Section{
		{
			ID:    sectionID(PageVideo, "Decoding"),
			Title: i18n.T("settings.video.sec.decoding"),
			Items: []*Item{
				IntRow(cfg, config.KeyVideoThreads,
					i18n.T("settings.video.threads"),
					i18n.T("settings.video.threadsDesc"),
					0, 64, "",
					"threads", "decoding", "cpu",
				).WithIcon("cpu"),
				SelectRow(cfg, config.KeyHardwareDecoder,
					i18n.T("settings.video.hwdec"),
					i18n.T("settings.video.hwdecDesc"),
					[]SelectOption{
						IntOpt(config.HardwareDecoderOptionDisabled, config.HardwareDecoderOptionDisabled.Label()),
						IntOpt(config.HardwareDecoderOptionAuto, config.HardwareDecoderOptionAuto.Label()),
						IntOpt(config.HardwareDecoderOptionAutoCopy, config.HardwareDecoderOptionAutoCopy.Label()),
					},
					"hwdec", "hardware", "gpu", "videotoolbox", "d3d11va", "vaapi",
				).WithIcon("cpu"),
				SwitchRow(cfg, config.KeyVideoDeinterlace,
					i18n.T("settings.video.deinterlace"),
					i18n.T("settings.video.deinterlaceDesc"),
					"deinterlace", "interlaced",
				).WithIcon("layers"),
			},
		},
	}

	if w.deps.Extras != nil && w.deps.Extras.SupportsLiveText() {
		sections = append(sections, &Section{
			ID:          sectionID(PageVideo, "Live Text"),
			Title:       i18n.T("settings.video.sec.liveText"),
			DesktopOnly: true,
			Items: []*Item{
				SwitchRow(cfg, config.KeyEnableLiveText,
					i18n.T("settings.video.enableLiveText"),
					i18n.T("settings.video.enableLiveTextDesc"),
					"live text", "enable live text", "ocr", "vision",
				),
			},
		})
	}

	sections = append(sections,
		&Section{
			ID:    sectionID(PageVideo, "Geometry & Orientation"),
			Title: i18n.T("settings.video.sec.geometry"),
			Items: []*Item{
				videoAspectRow(cfg).WithIcon("video"),
				SelectRow(cfg, config.KeyVideoCrop,
					i18n.T("settings.video.crop"),
					i18n.T("settings.video.cropDesc"),
					[]SelectOption{
						StrOpt("", i18n.T("common.none")),
						StrOpt("4:3", "4:3"),
						StrOpt("16:9", "16:9"),
						StrOpt("16:10", "16:10"),
						StrOpt("21:9", "21:9"),
						StrOpt("5:4", "5:4"),
					},
					"crop", "aspect", "letterbox", "frame",
				).WithIcon("layout"),
				SegmentedRow(cfg, config.KeyVideoRotate,
					i18n.T("settings.video.rotation"),
					i18n.T("settings.video.rotationDesc"),
					[]SelectOption{
						IntOpt(0, "0°"),
						IntOpt(90, "90°"),
						IntOpt(180, "180°"),
						IntOpt(270, "270°"),
					},
					"rotate", "rotation", "orientation", "angle",
				).WithIcon("rotate-cw"),
				SwitchRow(cfg, config.KeyVideoFlipHorizontal,
					i18n.T("settings.video.flipH"),
					i18n.T("settings.video.flipHDesc"),
					"flip", "mirror", "horizontal",
				),
				SwitchRow(cfg, config.KeyVideoFlipVertical,
					i18n.T("settings.video.flipV"),
					i18n.T("settings.video.flipVDesc"),
					"flip", "mirror", "vertical",
				),
			},
		},
		&Section{
			ID:    sectionID(PageVideo, "Video Equalizer"),
			Title: i18n.T("settings.video.sec.equalizer"),
			Items: []*Item{
				videoEqSliderRow(cfg, config.KeyVideoContrast,
					i18n.T("settings.video.contrast"),
					i18n.T("settings.video.contrastDesc"),
					"equalizer", "video equalizer", "contrast", "picture",
				).WithIcon("sliders"),
				videoEqSliderRow(cfg, config.KeyVideoBrightness,
					i18n.T("settings.video.brightness"),
					i18n.T("settings.video.brightnessDesc"),
					"equalizer", "video equalizer", "brightness", "picture",
				),
				videoEqSliderRow(cfg, config.KeyVideoSaturation,
					i18n.T("settings.video.saturation"),
					i18n.T("settings.video.saturationDesc"),
					"equalizer", "video equalizer", "saturation", "color", "picture",
				),
				videoEqSliderRow(cfg, config.KeyVideoGamma,
					i18n.T("settings.video.gamma"),
					i18n.T("settings.video.gammaDesc"),
					"equalizer", "video equalizer", "gamma", "picture",
				),
				videoEqSliderRow(cfg, config.KeyVideoHue,
					i18n.T("settings.video.hue"),
					i18n.T("settings.video.hueDesc"),
					"equalizer", "video equalizer", "hue", "color", "picture",
				),
				ActionRow(
					i18n.T("settings.video.resetEq"),
					i18n.T("settings.video.resetEqDesc"),
					i18n.T("settings.video.resetEqBtn"),
					false,
					func() {
						for _, k := range []config.Key{
							config.KeyVideoContrast,
							config.KeyVideoBrightness,
							config.KeyVideoSaturation,
							config.KeyVideoGamma,
							config.KeyVideoHue,
						} {
							_ = cfg.Set(k, 0)
						}
					},
					"reset", "equalizer", "video equalizer", "contrast", "brightness", "saturation", "gamma", "hue",
				).WithIcon("rotate-ccw"),
			},
		},
		&Section{
			ID:    sectionID(PageVideo, "Color & HDR"),
			Title: i18n.T("settings.video.sec.colorHDR"),
			Items: []*Item{
				SelectRow(cfg, config.KeyRenderMode,
					i18n.T("settings.video.renderMode"),
					i18n.T("settings.video.renderModeDesc"),
					[]SelectOption{
						IntOpt(config.RenderModeAuto, config.RenderModeAuto.Label()),
						IntOpt(config.RenderModeNativeUnderlay, config.RenderModeNativeUnderlay.Label()),
						IntOpt(config.RenderModeSharedTexture, config.RenderModeSharedTexture.Label()),
					},
					"render mode", "underlay", "shared texture", "hdr", "dolby vision", "gpu-next",
				).WithIcon("layers"),
				SwitchRow(cfg, config.KeyLoadIccProfile,
					i18n.T("settings.video.icc"),
					i18n.T("settings.video.iccDesc"),
					"icc", "color", "profile",
				).WithIcon("video"),
				SwitchRow(cfg, config.KeyEnableHdrSupport,
					i18n.T("settings.video.hdr"),
					i18n.T("settings.video.hdrDesc"),
					"hdr", "edr", "color",
				).WithIcon("sun"),
				SwitchRow(cfg, config.KeyShowHdrBadge,
					i18n.T("settings.video.showHdrBadge"),
					i18n.T("settings.video.showHdrBadgeDesc"),
					"hdr", "dolby vision", "dv", "badge", "format", "hdr10", "hlg",
				).WithIcon("sparkles"),
				SwitchRow(cfg, config.KeyHdrScopesEnabled,
					i18n.T("settings.video.hdrScopes"),
					i18n.T("settings.video.hdrScopesDesc"),
					"hdr", "scopes", "analysis", "waveform", "false color", "gamut",
				).WithIcon("gauge").WithNested(
					SelectRow(cfg, config.KeyHdrScopesMode,
						i18n.T("settings.video.hdrScopesMode"),
						i18n.T("settings.video.hdrScopesModeDesc"),
						[]SelectOption{
							StrOpt("stats", i18n.T("settings.video.hdrScopesMode.stats")),
							StrOpt("false-color", i18n.T("settings.video.hdrScopesMode.falseColor")),
							StrOpt("gamut", i18n.T("settings.video.hdrScopesMode.gamut")),
						},
						"hdr", "scopes", "stats", "false-color", "gamut",
					),
				),
				CardBreak(),
				SwitchRow(cfg, config.KeyEnableToneMapping,
					i18n.T("settings.video.toneMapping"),
					i18n.T("settings.video.toneMappingDesc"),
					"tone mapping", "hdr",
				).WithIcon("sliders").WithNestedWhen(cfg, config.KeyEnableToneMapping,
					SwitchRow(cfg, config.KeyEnableToneMappingTargetPeakOverride,
						i18n.T("settings.video.overridePeak"),
						i18n.T("settings.video.overridePeakDesc"),
						"target peak", "nits", "hdr",
					),
					IntRow(cfg, config.KeyToneMappingTargetPeakOverride,
						i18n.T("settings.video.targetPeak"),
						i18n.T("settings.video.targetPeakDesc"),
						10, 10000, "nits",
						"target peak", "nits", "hdr",
					),
					SelectRow(cfg, config.KeyToneMappingAlgorithm,
						i18n.T("settings.video.tmAlgo"),
						i18n.T("settings.video.tmAlgoDesc"),
						[]SelectOption{
							IntOpt(config.ToneMappingAlgorithmOptionAuto, config.ToneMappingAlgorithmOptionAuto.Label()),
							IntOpt(config.ToneMappingAlgorithmOptionClip, config.ToneMappingAlgorithmOptionClip.Label()),
							IntOpt(config.ToneMappingAlgorithmOptionMobius, config.ToneMappingAlgorithmOptionMobius.Label()),
							IntOpt(config.ToneMappingAlgorithmOptionReinhard, config.ToneMappingAlgorithmOptionReinhard.Label()),
							IntOpt(config.ToneMappingAlgorithmOptionHable, config.ToneMappingAlgorithmOptionHable.Label()),
							IntOpt(config.ToneMappingAlgorithmOptionBt_2390, config.ToneMappingAlgorithmOptionBt_2390.Label()),
							IntOpt(config.ToneMappingAlgorithmOptionGamma, config.ToneMappingAlgorithmOptionGamma.Label()),
							IntOpt(config.ToneMappingAlgorithmOptionLinear, config.ToneMappingAlgorithmOptionLinear.Label()),
						},
						"tone mapping", "algorithm", "bt.2390", "hable", "mobius",
					),
					SwitchRow(cfg, config.KeyEnableToneMappingParamOverride,
						i18n.T("settings.video.overrideParam"),
						i18n.T("settings.video.overrideParamDesc"),
						"tone mapping", "param",
					),
					FloatRow(cfg, config.KeyToneMappingParamOverride,
						i18n.T("settings.video.algoParam"),
						"",
						-100, 100, 0.1, "",
						"tone mapping", "param",
					),
				),
			},
		},
		&Section{
			ID:    sectionID(PageVideo, "Display"),
			Title: i18n.T("settings.video.sec.display"),
			Items: []*Item{
				SwitchRow(cfg, config.KeyUsePhysicalResolution,
					i18n.T("settings.ui.physicalRes"),
					i18n.T("settings.ui.physicalResDesc"),
					"retina", "hidpi", "dpi", "resolution",
				).WithIcon("fullscreen"),
				SwitchRow(cfg, config.KeyBlackOutMonitor,
					i18n.T("settings.general.blackOutMonitor"),
					"",
					"blackout", "monitors", "display",
				).WithIcon("display-lock").desktopOnly(),
			},
		},
	)

	sections = append(sections, &Section{
		ID: sectionID(PageVideo, "Big Screen"), Title: i18n.T("menu.bigScreenMode"),
		Items: []*Item{
			IntRow(cfg, config.KeyHDMIHandshakeDelayMS, i18n.T("settings.tv.hdmiDelay"),
				i18n.T("settings.tv.hdmiDelayDesc"), 0, 5000, "ms", "hdmi", "tv"),
			SwitchRow(cfg, config.KeyTVBackDoublePressExit, i18n.T("settings.tv.doubleBack"), "", "tv"),
			SwitchRow(cfg, config.KeyTVLowEndNoGlass, i18n.T("settings.tv.reduceGlass"), "", "tv"),
		},
	})

	return &Page{
		ID:              PageVideo,
		Title:           i18n.T("settings.video.title"),
		Icon:            "video",
		ShowSubSections: true,
		Sections:        sections,
	}
}

func videoAspectRow(cfg *config.Store) *Item {
	title := i18n.T("settings.video.aspect")
	desc := i18n.T("settings.video.aspectDesc")
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    []string{"aspect", "aspect ratio", "ratio", "4:3", "16:9", "16:10", "21:9", "5:4", "custom", "geometry"},
		PrefKey:     config.KeyVideoAspect,
	}
	it.Render = func(rc *renderCtx) {
		aspectSig := bindPref(cfg, config.KeyVideoAspect,
			func() string { return strings.TrimSpace(cfg.String(config.KeyVideoAspect)) },
			func(v string) { _ = cfg.Set(config.KeyVideoAspect, strings.TrimSpace(v)) },
		)

		initAspect := aspectSig.Peek()
		initMode := initAspect
		initCustom := ""
		if !isPresetVideoAspect(initAspect) {
			initMode = customAspectOptionValue
			initCustom = initAspect
		}

		modeSig := ui.NewSignal(initMode)
		customInputSig := ui.NewSignal(initCustom)
		customErrSig := ui.NewSignal("")
		var syncing atomic.Bool

		ui.Watch(modeSig.Get, func(mode, _ string) {
			if syncing.Load() {
				return
			}
			customErrSig.Set("")
			if mode == customAspectOptionValue {
				cur := aspectSig.Peek()
				if cur != "" && !isPresetVideoAspect(cur) {
					customInputSig.Set(cur)
				}
				return
			}
			syncing.Store(true)
			aspectSig.Set(mode)
			syncing.Store(false)
		})

		ui.Watch(aspectSig.Get, func(val, _ string) {
			if syncing.Load() {
				return
			}
			syncing.Store(true)
			customErrSig.Set("")
			if isPresetVideoAspect(val) {
				modeSig.Set(val)
			} else {
				modeSig.Set(customAspectOptionValue)
				customInputSig.Set(val)
			}
			syncing.Store(false)
		})

		applyCustom := func() {
			raw := strings.TrimSpace(customInputSig.Peek())
			aspect, ok := model.ParseAspect(raw)
			if !ok || aspect.Value() <= 0 || aspect.Value() > 10 {
				customErrSig.Set(i18n.T("settings.video.invalidAspect"))
				return
			}
			customErrSig.Set("")
			aspectSig.Set(raw)
		}

		options := []string{"", "4:3", "16:9", "16:10", "21:9", "5:4", customAspectOptionValue}
		optionLabels := map[string]string{
			"":                      i18n.T("common.default"),
			"4:3":                   "4:3",
			"16:9":                  "16:9",
			"16:10":                 "16:10",
			"21:9":                  "21:9",
			"5:4":                   "5:4",
			customAspectOptionValue: i18n.T("settings.video.custom"),
		}

		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			renderRowShell(rc, it.Icon, title, desc, config.KeyVideoAspect, func() {
				sel := settingsSelectNamed(rc, modeSig, options, func(v string) string {
					if lbl, ok := optionLabels[v]; ok {
						return lbl
					}
					return v
				}).Label(title)
				if rc.isCompact() {
					sel.Style(s.Width(s.Fill), s.MinWidth(0))
				} else {
					sel.Style(s.MinWidth(176), s.MaxWidth(240))
				}
				if rc.disabled != nil {
					sel.Disabled(rc.disabled)
				}
			})

			ui.Show(func() bool { return modeSig.Get() == customAspectOptionValue }, func() {
				leftPad := rc.nestedLeftInset()
				if rc.isCompact() {
					leftPad = settingsCardPadX
				}
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(0, settingsCardPadX, 12, leftPad),
					s.Gap(6),
				).Children(func() {
					customRowStyle := []s.Attr{s.Width(s.Fill), s.Align(s.Center), s.Gap(8)}
					if rc.isCompact() {
						customRowStyle = append(customRowStyle, s.Wrap(true))
					}
					ui.Row().Style(customRowStyle...).Children(func() {
						ui.Text(i18n.T("settings.video.customRatio")).Style(
							s.FontSize(12),
							s.FontWeight(s.Medium),
							s.NoShrink(true),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
						)
						inp := ui.TextInput(customInputSig).
							Placeholder("2.35:1").
							OnTextKey(func(k ui.TextKey) bool {
								if k.Key == ui.KeyEnter && k.Mods == 0 {
									applyCustom()
									return true
								}
								return false
							}).
							Label(i18n.T("settings.video.customAspectLabel")).
							Style(s.Width(132), s.FontFeatures("tnum"), kubaiInputStyle(rc.sc))
						btn := ui.Button(i18n.T("common.apply")).
							Label(i18n.T("settings.video.applyCustomAspect")).
							Style(kubaiSecondaryBtnStyle(rc.sc)).
							OnClick(applyCustom)
						if rc.disabled != nil {
							inp.Disabled(rc.disabled)
							btn.Disabled(rc.disabled)
						}
					})
					ui.Show(func() bool { return customErrSig.Get() != "" }, func() {
						ui.Text(customErrSig).Style(
							s.FontSize(11.5),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().danger) }),
						)
					})
				})
			})
		})
	}
	return it
}

func videoEqSliderRow(cfg *config.Store, key config.Key, title, desc string, keywords ...string) *Item {
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    keywords,
		PrefKey:     key,
	}
	it.Render = func(rc *renderCtx) {
		sig := bindPref(cfg, key,
			func() float64 { return float64(min(100, max(-100, cfg.Int(key)))) },
			func(v float64) { _ = cfg.Set(key, min(100, max(-100, int(math.Round(v))))) },
		)
		renderRowShell(rc, it.Icon, title, desc, key, func() {
			ui.Badge(func() string {
				n := int(math.Round(sig.Get()))
				if n > 0 {
					return fmt.Sprintf("+%d", n)
				}
				return fmt.Sprintf("%d", n)
			}).Style(
				kubaiDynamicBadgeStyle(rc.sc, func() bool { return int(math.Round(sig.Get())) != 0 }),
				s.MinWidth(44),
			)
			sl := settingsSlider(rc, sig, -100, 100, 1).
				Label(title)
			if rc.isCompact() {
				sl.Style(s.Grow(1), s.MinWidth(0))
			} else {
				sl.Style(s.Width(180))
			}
			if rc.disabled != nil {
				sl.Disabled(rc.disabled)
			}
		})
	}
	return it
}
