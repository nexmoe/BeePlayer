package settings

import "github.com/nexmoe/BeePlayer/internal/config"

func (w *SettingsWindow) buildPageVideo() *Page {
	cfg := w.deps.Config
	sections := []*Section{
		{
			ID:    sectionID(PageVideo, "Decoding"),
			Title: "Decoding",
			Items: []*Item{
				IntRow(cfg, config.KeyVideoThreads,
					"Number of threads",
					"Set to 0 to let FFmpeg automatically choose the optimal thread count.",
					0, 64, "",
					"threads", "decoding", "cpu",
				).WithIcon("cpu"),
				SelectRow(cfg, config.KeyHardwareDecoder,
					"Hardware decoder",
					"Use platform GPU acceleration (VideoToolbox / D3D11VA / VA-API).",
					[]SelectOption{
						IntOpt(config.HardwareDecoderOptionDisabled, config.HardwareDecoderOptionDisabled.Label()),
						IntOpt(config.HardwareDecoderOptionAuto, config.HardwareDecoderOptionAuto.Label()),
						IntOpt(config.HardwareDecoderOptionAutoCopy, config.HardwareDecoderOptionAutoCopy.Label()),
					},
					"hwdec", "hardware", "gpu", "videotoolbox", "d3d11va", "vaapi",
				).WithIcon("cpu"),
				SwitchRow(cfg, config.KeyForceDedicatedGPU,
					"Force dedicated GPU",
					"Prefer the discrete graphics processor on dual-GPU systems.",
					"gpu", "discrete", "dedicated",
				).WithIcon("display-lock"),
			},
		},
	}

	if w.deps.Extras != nil && w.deps.Extras.SupportsLiveText() {
		sections = append(sections, &Section{
			ID:    sectionID(PageVideo, "Live Text"),
			Title: "Live Text",
			Items: []*Item{
				SwitchRow(cfg, config.KeyEnableLiveText,
					"Enable Live Text",
					"Recognize and select text directly in paused video frames using Vision OCR.",
					"live text", "ocr", "vision",
				),
			},
		})
	}

	sections = append(sections, &Section{
		ID:    sectionID(PageVideo, "Color & HDR"),
		Title: "Color & HDR",
		Items: []*Item{
			SwitchRow(cfg, config.KeyLoadIccProfile,
				"Load ICC profile",
				"Apply the display's calibrated ICC color profile for accurate color reproduction.",
				"icc", "color", "profile",
			).WithIcon("video"),
			SwitchRow(cfg, config.KeyEnableHdrSupport,
				"Enable HDR",
				"Output wide-gamut / high dynamic range frames on HDR-capable displays.",
				"hdr", "edr", "color",
			).WithIcon("sun"),
			SwitchRow(cfg, config.KeyEnableToneMapping,
				"Enable tone mapping",
				"Map HDR highlights smoothly onto SDR or lower-peak displays.",
				"tone mapping", "hdr",
			).WithIcon("sliders"),
			SwitchRow(cfg, config.KeyEnableToneMappingTargetPeakOverride,
				"Override target peak brightness",
				"Manually specify target display peak luminance instead of auto-detection.",
				"target peak", "nits", "hdr",
			),
			IntRow(cfg, config.KeyToneMappingTargetPeakOverride,
				"Target peak",
				"Target display peak brightness in nits (10–10000).",
				10, 10000, "nits",
				"target peak", "nits", "hdr",
			),
			SelectRow(cfg, config.KeyToneMappingAlgorithm,
				"Tone mapping algorithm",
				"Curve used by mpv/libplacebo to compress HDR highlights.",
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
				"Override algorithm parameter",
				"Supply a custom numeric parameter to the chosen tone mapping curve.",
				"tone mapping", "param",
			),
			FloatRow(cfg, config.KeyToneMappingParamOverride,
				"Algorithm parameter",
				"",
				-100, 100, 0.1, "",
				"tone mapping", "param",
			),
		},
	})

	return &Page{
		ID:              PageVideo,
		Title:           "Video",
		Icon:            "video",
		ShowSubSections: true,
		Sections:        sections,
	}
}
