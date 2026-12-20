package settings

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
)

func (w *SettingsWindow) buildPageAudio() *Page {
	cfg := w.deps.Config
	return &Page{
		ID:              PageAudio,
		Title:           "Audio",
		Icon:            "audio",
		ShowSubSections: true,
		Sections: []*Section{
			{
				ID:    sectionID(PageAudio, "Volume"),
				Title: "Volume",
				Items: []*Item{
					SwitchRow(cfg, config.KeyEnableInitialVolume,
						"Set initial volume",
						"Apply a fixed volume whenever a new player window starts.",
						"volume", "initial",
					).WithIcon("volume").WithNested(
						IntRow(cfg, config.KeyInitialVolume,
							"Initial volume",
							"Starting volume percentage (0–1000%).",
							0, 1000, "%",
							"volume", "initial",
						),
					),
					IntRow(cfg, config.KeyMaxVolume,
						"Maximum volume",
						"Allow boosting volume above 100% (up to 1000%).",
						100, 1000, "%",
						"volume", "boost", "max", "1000",
					).WithIcon("speaker"),
				},
			},
			{
				ID:    sectionID(PageAudio, "Output & Hardware"),
				Title: "Output & Hardware",
				Items: []*Item{
					IntRow(cfg, config.KeyAudioThreads,
						"Number of audio threads",
						"Set to 0 for automatic thread count.",
						0, 16, "",
						"threads", "audio",
					).WithIcon("cpu"),
					CustomRow("Preferred audio output device",
						"Select the default audio output device for playback.",
						func(rc *renderCtx) { w.renderAudioDeviceSelector(rc) },
						"audio device", "output", "speakers", "headphones",
					).WithIcon("music"),
					ExpandableSection("S/PDIF passthrough", "Pass compressed surround bitstreams directly to an external receiver.", false, []*Item{
						SwitchRow(cfg, config.KeySpdifAC3, "AC3 (Dolby Digital)", "", "spdif", "ac3"),
						SwitchRow(cfg, config.KeySpdifDTS, "DTS", "", "spdif", "dts"),
						SwitchRow(cfg, config.KeySpdifDTSHD, "DTS-HD", "", "spdif", "dts-hd"),
						SwitchRow(cfg, config.KeySpdifEAC3, "E-AC3 (Dolby Digital Plus)", "", "spdif", "eac3"),
						SwitchRow(cfg, config.KeySpdifTRUEHD, "TrueHD (Dolby Atmos)", "", "spdif", "truehd"),
					}, "spdif", "passthrough", "dolby", "dts").WithIcon("audio"),
				},
			},
			{
				ID:    sectionID(PageAudio, "ReplayGain & Playback"),
				Title: "ReplayGain & Playback",
				Items: []*Item{
					SelectRow(cfg, config.KeyReplayGain,
						"ReplayGain",
						"Adjust playback loudness using track or album ReplayGain tags.",
						[]SelectOption{
							IntOpt(config.ReplayGainOptionNo, config.ReplayGainOptionNo.Label()),
							IntOpt(config.ReplayGainOptionTrack, config.ReplayGainOptionTrack.Label()),
							IntOpt(config.ReplayGainOptionAlbum, config.ReplayGainOptionAlbum.Label()),
						},
						"replaygain", "loudness", "normalization",
					).WithIcon("sliders"),
					IntRow(cfg, config.KeyReplayGainPreamp,
						"ReplayGain pre-amplification",
						"Gain applied before ReplayGain adjustment.",
						-150, 150, "dB",
						"replaygain", "preamp",
					),
					SwitchRow(cfg, config.KeyReplayGainClip,
						"Allow ReplayGain clipping",
						"Disable clipping prevention when applying ReplayGain.",
						"replaygain", "clip",
					),
					IntRow(cfg, config.KeyReplayGainFallback,
						"ReplayGain fallback gain",
						"Default gain applied to files without ReplayGain metadata.",
						-200, 60, "dB",
						"replaygain", "fallback",
					),
					SelectRow(cfg, config.KeyGaplessAudio,
						"Gapless audio",
						"Eliminate silence gaps between consecutive tracks in a playlist.",
						[]SelectOption{
							IntOpt(config.GaplessAudioOptionDisabled, config.GaplessAudioOptionDisabled.Label()),
							IntOpt(config.GaplessAudioOptionWeak, config.GaplessAudioOptionWeak.Label()),
							IntOpt(config.GaplessAudioOptionStrong, config.GaplessAudioOptionStrong.Label()),
						},
						"gapless", "audio",
					),
					StringRow(cfg, config.KeyAudioLanguage,
						"Preferred audio languages",
						"Comma-separated ISO-639 language codes (for example eng,jpn,zho).",
						"eng,jpn,zho",
						"language", "audio track",
					).WithIcon("languages"),
				},
			},
		},
	}
}

func (w *SettingsWindow) renderAudioDeviceSelector(rc *renderCtx) {
	cfg := w.deps.Config
	devSig := bindPref(cfg, config.KeyAudioDevice,
		func() string {
			v := cfg.String(config.KeyAudioDevice)
			if v == "" {
				return "auto"
			}
			return v
		},
		func(v string) { _ = cfg.Set(config.KeyAudioDevice, v) },
	)

	values := []string{"auto"}
	labels := map[string]string{"auto": "Autoselect device"}
	if w.deps.Players != nil {
		if active := w.deps.Players.Active(); active != nil {
			for _, dev := range active.Info.Snapshot().AudioDevices {
				if dev.Name == "" || dev.Name == "auto" {
					continue
				}
				values = append(values, dev.Name)
				desc := dev.Desc
				if desc == "" {
					desc = dev.Name
				}
				labels[dev.Name] = desc
			}
		}
	}
	cur := devSig.Peek()
	if cur != "" {
		if _, exists := labels[cur]; !exists {
			values = append(values, cur)
			desc := cfg.String(config.KeyAudioDeviceDesc)
			if desc == "" {
				desc = cur
			}
			labels[cur] = desc
		}
	}

	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.SelectNamed(devSig, values, func(v string) string {
			if lbl, ok := labels[v]; ok {
				return lbl
			}
			return v
		}).Label("Preferred audio output device").Style(s.MinWidth(240), kubaiSelectStyle(rc.sc))
	})
	ui.Watch(devSig.Get, func(v, _ string) {
		if lbl, ok := labels[v]; ok {
			_ = cfg.Set(config.KeyAudioDeviceDesc, lbl)
		}
	})
}
