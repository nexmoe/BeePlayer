package settings

import (
	"fmt"
	"math"
	"sync/atomic"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func displayAudioEQPresetName(name string) string {
	switch name {
	case "Flat":
		return i18n.T("settings.audio.eqPreset.flat")
	case "Rock":
		return i18n.T("settings.audio.eqPreset.rock")
	case "Pop":
		return i18n.T("settings.audio.eqPreset.pop")
	case "Classical":
		return i18n.T("settings.audio.eqPreset.classical")
	case "Jazz":
		return i18n.T("settings.audio.eqPreset.jazz")
	case "Bass Boost":
		return i18n.T("settings.audio.eqPreset.bassBoost")
	case "Vocal":
		return i18n.T("settings.audio.eqPreset.vocal")
	case "Custom":
		return i18n.T("settings.audio.eqPreset.custom")
	default:
		return name
	}
}

func clampRoundDelay(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	v = min(12.0, max(-12.0, v))
	v = math.Round(v*100) / 100
	if math.Abs(v) < 0.0005 {
		return 0
	}
	return v
}

func formatDelaySeconds(v float64) string {
	v = clampRoundDelay(v)
	return fmt.Sprintf("%+.2fs", v)
}

func formatEQDB(v float64) string {
	if math.Abs(v) < 0.05 {
		return "0"
	}
	rounded := math.Round(v*10) / 10
	if math.Abs(rounded-math.Round(rounded)) < 0.05 {
		return fmt.Sprintf("%+.0f", rounded)
	}
	return fmt.Sprintf("%+.1f", rounded)
}

func (w *SettingsWindow) buildPageAudio() *Page {
	cfg := w.deps.Config
	return &Page{
		ID:              PageAudio,
		Title:           i18n.T("settings.audio.title"),
		Icon:            "audio",
		ShowSubSections: true,
		Sections: []*Section{
			{
				ID:    sectionID(PageAudio, "Volume"),
				Title: i18n.T("settings.audio.sec.volume"),
				Items: []*Item{
					SwitchRow(cfg, config.KeyEnableInitialVolume,
						i18n.T("settings.audio.setInitialVol"),
						i18n.T("settings.audio.setInitialVolDesc"),
						"volume", "initial",
					).WithIcon("volume").WithNested(
						IntRow(cfg, config.KeyInitialVolume,
							i18n.T("settings.audio.initialVol"),
							i18n.T("settings.audio.initialVolDesc"),
							0, 1000, "%",
							"volume", "initial",
						),
					),
					IntRow(cfg, config.KeyMaxVolume,
						i18n.T("settings.audio.maxVol"),
						i18n.T("settings.audio.maxVolDesc"),
						100, 1000, "%",
						"volume", "boost", "max", "1000",
					).WithIcon("speaker"),
				},
			},
			{
				ID:    sectionID(PageAudio, "Output & Hardware"),
				Title: i18n.T("settings.audio.sec.output"),
				Items: []*Item{
					IntRow(cfg, config.KeyAudioThreads,
						i18n.T("settings.audio.threads"),
						i18n.T("settings.audio.threadsDesc"),
						0, 16, "",
						"threads", "audio",
					).WithIcon("cpu"),
					InlineRow(i18n.T("settings.audio.device"),
						i18n.T("settings.audio.deviceDesc"),
						func(rc *renderCtx) { w.renderAudioDeviceSelector(rc) },
						"audio device", "output", "speakers", "headphones",
					).WithIcon("music"),
					ExpandableSection(i18n.T("settings.audio.spdif"), i18n.T("settings.audio.spdifDesc"), false, []*Item{
						SwitchRow(cfg, config.KeySpdifAC3, "AC3 (Dolby Digital)", "", "spdif", "ac3"),
						SwitchRow(cfg, config.KeySpdifDTS, "DTS", "", "spdif", "dts"),
						SwitchRow(cfg, config.KeySpdifDTSHD, "DTS-HD", "", "spdif", "dts-hd"),
						SwitchRow(cfg, config.KeySpdifEAC3, "E-AC3 (Dolby Digital Plus)", "", "spdif", "eac3"),
						SwitchRow(cfg, config.KeySpdifTRUEHD, "TrueHD (Dolby Atmos)", "", "spdif", "truehd"),
					}, "spdif", "passthrough", "dolby", "dts").WithIcon("audio"),
				},
			},
			{
				ID:    sectionID(PageAudio, "Delay & Equalizer"),
				Title: i18n.T("settings.audio.sec.delayEq"),
				Items: []*Item{
					audioDelayRow(cfg).WithIcon("clock"),
					audioEqualizerRow(cfg).WithIcon("sliders"),
				},
			},
			{
				ID:    sectionID(PageAudio, "ReplayGain & Playback"),
				Title: i18n.T("settings.audio.sec.replayGain"),
				Items: []*Item{
					SelectRow(cfg, config.KeyReplayGain,
						i18n.T("settings.audio.replayGain"),
						i18n.T("settings.audio.replayGainDesc"),
						[]SelectOption{
							IntOpt(config.ReplayGainOptionNo, config.ReplayGainOptionNo.Label()),
							IntOpt(config.ReplayGainOptionTrack, config.ReplayGainOptionTrack.Label()),
							IntOpt(config.ReplayGainOptionAlbum, config.ReplayGainOptionAlbum.Label()),
						},
						"replaygain", "loudness", "normalization",
					).WithIcon("sliders"),
					IntRow(cfg, config.KeyReplayGainPreamp,
						i18n.T("settings.audio.preamp"),
						i18n.T("settings.audio.preampDesc"),
						-150, 150, "dB",
						"replaygain", "preamp",
					),
					SwitchRow(cfg, config.KeyReplayGainClip,
						i18n.T("settings.audio.clip"),
						i18n.T("settings.audio.clipDesc"),
						"replaygain", "clip",
					),
					IntRow(cfg, config.KeyReplayGainFallback,
						i18n.T("settings.audio.fallback"),
						i18n.T("settings.audio.fallbackDesc"),
						-200, 60, "dB",
						"replaygain", "fallback",
					),
					SelectRow(cfg, config.KeyGaplessAudio,
						i18n.T("settings.audio.gapless"),
						i18n.T("settings.audio.gaplessDesc"),
						[]SelectOption{
							IntOpt(config.GaplessAudioOptionDisabled, config.GaplessAudioOptionDisabled.Label()),
							IntOpt(config.GaplessAudioOptionWeak, config.GaplessAudioOptionWeak.Label()),
							IntOpt(config.GaplessAudioOptionStrong, config.GaplessAudioOptionStrong.Label()),
						},
						"gapless", "audio",
					),
					StringRow(cfg, config.KeyAudioLanguage,
						i18n.T("settings.audio.preferredLang"),
						i18n.T("settings.audio.preferredLangDesc"),
						"eng,jpn,zho",
						"language", "audio track",
					).WithIcon("languages"),
				},
			},
		},
	}
}

func audioDelayRow(cfg *config.Store) *Item {
	title := i18n.T("settings.audio.delay")
	desc := i18n.T("settings.audio.delayDesc")
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    []string{"audio delay", "delay", "sync", "offset", "timing"},
		PrefKey:     config.KeyAudioDelay,
	}
	it.Render = func(rc *renderCtx) {
		delaySig := bindPref(cfg, config.KeyAudioDelay,
			func() float64 { return clampRoundDelay(cfg.Float(config.KeyAudioDelay)) },
			func(v float64) { _ = cfg.Set(config.KeyAudioDelay, clampRoundDelay(v)) },
		)

		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(12, settingsCardPadX),
			s.Gap(10),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				if rc.isHighlighted(title, config.KeyAudioDelay) {
					return s.Background(sc.brand.Alpha(0.12))
				}
				return s.Attr{}
			}),
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(settingsCardIconGap)).Children(func() {
				if it.Icon != "" || rc.iconColumn {
					renderCardIconSlot(rc, it.Icon, title)
				}
				ui.Column().Role(ui.RoleNone).Label("Row Text " + title).Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(title).Style(s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
						fs := float32(13)
						if rc.isBigScreen() {
							fs = SettingsTVMetrics(true, 0, 0).TitleFontSize
						}
						return s.Of(s.FontSize(fs), s.TextColor(rc.sc().textPrimary))
					}))
					ui.Text(desc).Style(s.LineHeight(1.4), s.Dynamic(func() s.Attr {
						fs := float32(11.5)
						if rc.isBigScreen() {
							fs = SettingsTVMetrics(true, 0, 0).DescFontSize
						}
						return s.Of(s.FontSize(fs), s.TextColor(rc.sc().textSecondary))
					}))
				})
			})

			bodyPadLeft := float32(0)
			if !rc.isCompact() && (it.Icon != "" || rc.iconColumn) {
				bodyPadLeft = settingsCardIconBoxSize + settingsCardIconGap
			}
			rowStyle := []s.Attr{
				s.Width(s.Fill),
				s.Padding(0, 0, 0, bodyPadLeft),
				s.Align(s.Center),
				s.Gap(8),
			}
			if rc.isCompact() {
				rowStyle = append(rowStyle, s.Wrap(true))
			}
			ui.Row().Style(rowStyle...).Children(func() {
				ui.Badge(func() string {
					return formatDelaySeconds(delaySig.Get())
				}).Style(
					kubaiDynamicBadgeStyle(rc.sc, func() bool { return math.Abs(clampRoundDelay(delaySig.Get())) >= 0.005 }),
					s.MinWidth(60),
				)
				decBtn := ui.Button("-0.05s").
					Label(i18n.T("settings.audio.decDelay")).
					Style(kubaiSecondaryBtnStyle(rc.sc), s.Padding(0, 8), s.FontFeatures("tnum")).
					OnClick(func() { delaySig.Set(clampRoundDelay(delaySig.Peek() - 0.05)) })
				sliderMinW := float32(120)
				if rc.isCompact() {
					sliderMinW = 100
				}
				sl := settingsSlider(rc, delaySig, -12.0, 12.0, 0.05).
					Label(title).
					Style(s.Grow(1), s.MinWidth(sliderMinW))
				incBtn := ui.Button("+0.05s").
					Label(i18n.T("settings.audio.incDelay")).
					Style(kubaiSecondaryBtnStyle(rc.sc), s.Padding(0, 8), s.FontFeatures("tnum")).
					OnClick(func() { delaySig.Set(clampRoundDelay(delaySig.Peek() + 0.05)) })
				resetBtn := ui.Button(i18n.T("common.reset")).
					Label(i18n.T("settings.audio.resetDelay")).
					Style(kubaiSecondaryBtnStyle(rc.sc)).
					OnClick(func() { delaySig.Set(0) })
				if rc.disabled != nil {
					decBtn.Disabled(rc.disabled)
					sl.Disabled(rc.disabled)
					incBtn.Disabled(rc.disabled)
					resetBtn.Disabled(rc.disabled)
				}
			})
		})
	}
	return it
}

func audioEqualizerRow(cfg *config.Store) *Item {
	title := i18n.T("settings.audio.eq")
	desc := i18n.T("settings.audio.eqDesc")
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords: []string{
			"equalizer", "audio equalizer", "eq", "10-band", "bands", "preset",
			"flat", "rock", "pop", "classical", "jazz", "bass boost", "vocal", "custom", "audioEQGains",
		},
		PrefKey: config.KeyAudioEQPreset,
	}
	it.Render = func(rc *renderCtx) {
		presetNames := make([]string, 0, len(config.AudioEQPresets)+1)
		presetByName := make(map[string][10]float64, len(config.AudioEQPresets))
		for _, p := range config.AudioEQPresets {
			presetNames = append(presetNames, p.Name)
			presetByName[p.Name] = p.Gains
		}
		presetNames = append(presetNames, "Custom")

		readPreset := func() string {
			p := cfg.String(config.KeyAudioEQPreset)
			if p == "" {
				return "Flat"
			}
			if _, ok := presetByName[p]; ok || p == "Custom" {
				return p
			}
			return "Custom"
		}

		presetSig := ui.NewSignal(readPreset())
		initGains := config.ReadAudioEQGains(cfg)
		var bandSigs [10]*ui.Signal[float64]
		for i := range bandSigs {
			bandSigs[i] = ui.NewSignal(initGains[i])
		}

		var syncing atomic.Bool
		if cfg != nil {
			dispatch := uiDispatcher()
			syncFromStore := func(config.Key, any) {
				if syncing.Load() {
					return
				}
				nextPreset := readPreset()
				nextGains := config.ReadAudioEQGains(cfg)
				dispatch(func() {
					syncing.Store(true)
					presetSig.Set(nextPreset)
					for i := range bandSigs {
						bandSigs[i].Set(nextGains[i])
					}
					syncing.Store(false)
				})
			}
			unsubPreset := cfg.Subscribe(config.KeyAudioEQPreset, syncFromStore)
			unsubGains := cfg.Subscribe(config.KeyAudioEQGains, syncFromStore)
			ui.OnCleanup(func() {
				unsubPreset()
				unsubGains()
			})
		}

		collectGains := func() [10]float64 {
			var g [10]float64
			for i := range bandSigs {
				g[i] = min(12, max(-12, bandSigs[i].Peek()))
			}
			return g
		}

		ui.Watch(presetSig.Get, func(name, _ string) {
			if syncing.Load() {
				return
			}
			if gains, ok := presetByName[name]; ok {
				syncing.Store(true)
				for i := range bandSigs {
					bandSigs[i].Set(gains[i])
				}
				_ = config.WriteAudioEQ(cfg, name, gains)
				syncing.Store(false)
				return
			}
			cur := collectGains()
			if cfg.String(config.KeyAudioEQPreset) == name && config.ReadAudioEQGains(cfg) == cur {
				return
			}
			syncing.Store(true)
			_ = config.WriteAudioEQ(cfg, "Custom", cur)
			syncing.Store(false)
		})

		for i := range bandSigs {
			idx := i
			ui.Watch(bandSigs[idx].Get, func(_, _ float64) {
				if syncing.Load() {
					return
				}
				cur := collectGains()
				if cur == config.ReadAudioEQGains(cfg) {
					return
				}
				if presetGains, ok := presetByName[presetSig.Peek()]; ok && cur == presetGains {
					return
				}
				syncing.Store(true)
				presetSig.Set("Custom")
				_ = config.WriteAudioEQ(cfg, "Custom", cur)
				syncing.Store(false)
			})
		}

		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(12, settingsCardPadX),
			s.Gap(12),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				if rc.isHighlighted(title, config.KeyAudioEQPreset) {
					return s.Background(sc.brand.Alpha(0.12))
				}
				return s.Attr{}
			}),
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(settingsCardIconGap)).Children(func() {
				if it.Icon != "" || rc.iconColumn {
					renderCardIconSlot(rc, it.Icon, title)
				}
				ui.Column().Role(ui.RoleNone).Label("Row Text " + title).Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(title).Style(s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
						fs := float32(13)
						if rc.isBigScreen() {
							fs = SettingsTVMetrics(true, 0, 0).TitleFontSize
						}
						return s.Of(s.FontSize(fs), s.TextColor(rc.sc().textPrimary))
					}))
					ui.Text(desc).Style(s.LineHeight(1.4), s.Dynamic(func() s.Attr {
						fs := float32(11.5)
						if rc.isBigScreen() {
							fs = SettingsTVMetrics(true, 0, 0).DescFontSize
						}
						return s.Of(s.FontSize(fs), s.TextColor(rc.sc().textSecondary))
					}))
				})
			})

			bodyPadLeft := float32(0)
			if !rc.isCompact() && (it.Icon != "" || rc.iconColumn) {
				bodyPadLeft = settingsCardIconBoxSize + settingsCardIconGap
			}

			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(0, 0, 0, bodyPadLeft),
				s.Gap(10),
			).Children(func() {
				// Top bar: Preset selector + Reset button
				topBarStyle := []s.Attr{
					s.Width(s.Fill),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(10),
				}
				if rc.isCompact() {
					topBarStyle = append(topBarStyle, s.Wrap(true))
				}
				ui.Row().Style(topBarStyle...).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
						ui.Text(i18n.T("settings.audio.eqPreset")).Style(
							s.FontSize(12),
							s.FontWeight(s.Medium),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
						)
						sel := settingsSelectNamed(rc, presetSig, presetNames, displayAudioEQPresetName).
							Label(i18n.T("settings.audio.eqPresetLabel"))
						if rc.isCompact() {
							sel.Style(s.MinWidth(128), s.MaxWidth(180))
						} else {
							sel.Style(s.MinWidth(156), s.MaxWidth(200))
						}
						if rc.disabled != nil {
							sel.Disabled(rc.disabled)
						}
					})

					resetBtn := ui.Button(i18n.T("common.reset")).
						Label(i18n.T("settings.audio.resetEq")).
						Style(kubaiSecondaryBtnStyle(rc.sc)).
						OnClick(func() {
							syncing.Store(true)
							presetSig.Set("Flat")
							for i := range bandSigs {
								bandSigs[i].Set(0)
							}
							_ = config.WriteAudioEQ(cfg, "Flat", [10]float64{})
							syncing.Store(false)
						})
					if rc.disabled != nil {
						resetBtn.Disabled(rc.disabled)
					}
				})

				// 10-band studio fader bay adapted cleanly to Light & Dark modes
				eqPadX := float32(8)
				eqSliderW := float32(28)
				if rc.isCompact() {
					eqPadX = 4
					eqSliderW = 24
				}
				ui.Row().Style(
					s.Width(s.Fill),
					s.Padding(12, eqPadX, 10, eqPadX),
					s.Radius(10),
					s.BorderWidth(1),
					s.Align(s.Stretch),
					s.Gap(2),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						return s.Of(
							s.Background(sc.tileSurface),
							s.BorderColor(sc.cardBorder),
						)
					}),
				).Children(func() {
					for i := range bandSigs {
						idx := i
						bandSig := bandSigs[idx]
						freqLabel := config.AudioEQFreqLabels[idx]

						ui.Column().Style(
							s.Grow(1),
							s.MinWidth(0),
							s.Align(s.Center),
							s.Gap(6),
						).Children(func() {
							ui.Text(func() string {
								return formatEQDB(bandSig.Get())
							}).Style(
								s.FontSize(10.5),
								s.FontWeight(s.Medium),
								s.FontFeatures("tnum"),
								s.SingleLine(true),
								s.Dynamic(func() s.Attr {
									sc := rc.sc()
									if math.Abs(bandSig.Get()) >= 0.05 {
										return s.TextColor(sc.brand)
									}
									return s.TextColor(sc.textMuted)
								}),
							)

							sl := ui.SliderBase(bandSig, -12.0, 12.0, ui.SliderOptions{
								Orientation: ui.Vertical,
								Step:        0.5,
							}).
								Label(i18n.Tf("settings.audio.eqBandLabel", map[string]any{"freq": freqLabel})).
								Style(s.Width(eqSliderW), s.Height(124), s.Cursor(s.CursorPointer))
							if rc.disabled != nil {
								sl.Disabled(rc.disabled)
							}

							curColors := ui.Untrack(rc.sc)
							ui.Effect(func() {
								curColors = rc.sc()
								bandSig.Get()
								sl.Repaint()
							})
							sl.Draw(func(p *ui.Painter, r ui.Rect) {
								sc := curColors
								val := min(12.0, max(-12.0, bandSig.Peek()))

								const (
									trackW    float32 = 4
									padY      float32 = 8
									thumbSize float32 = 14
								)
								cx := r.X + r.W/2
								trackTop := r.Y + padY
								trackBottom := r.Y + r.H - padY
								trackH := max(float32(1), trackBottom-trackTop)
								midY := trackTop + trackH/2

								// Neutral studio track
								trackColor := sc.wellBorder
								if !sc.dark {
									trackColor = sc.mutedBg
								}
								p.Fill(ui.Rect{X: cx - trackW/2, Y: trackTop, W: trackW, H: trackH}, trackColor, trackW/2)

								// Subtle 0 dB center reference notch
								p.Fill(ui.Rect{X: cx - 6, Y: midY - 0.5, W: 12, H: 1}, sc.wellHoverBorder, 0.5)

								// Center-anchored brand gain bar
								frac := float32((val + 12.0) / 24.0)
								thumbY := trackBottom - frac*trackH
								barTop := min(midY, thumbY)
								barBottom := max(midY, thumbY)
								if barBottom-barTop > 0.5 {
									p.Fill(ui.Rect{X: cx - trackW/2, Y: barTop, W: trackW, H: barBottom - barTop}, sc.brand, trackW/2)
								}

								// Crisp raised circular thumb (adapted cleanly to Light & Dark modes)
								thumbRect := ui.Rect{
									X: cx - thumbSize/2,
									Y: thumbY - thumbSize/2,
									W: thumbSize,
									H: thumbSize,
								}
								p.Shadow(thumbRect, thumbSize/2, 0, 1, 3, 0, sc.shadow)
								thumbFill := sc.raisedBg
								if sc.dark {
									thumbFill = sc.raisedHover
								}
								if p.Pressed() {
									thumbFill = sc.raisedPressed
								}
								thumbBorder := sc.raisedBorder
								if p.Hovered() || p.Pressed() {
									thumbBorder = sc.brand
								}
								p.Fill(thumbRect, thumbFill, thumbSize/2)
								p.Border(thumbRect, thumbBorder, 1.25, thumbSize/2)
							})

							ui.Text(freqLabel).Style(
								s.FontSize(11),
								s.FontWeight(s.Medium),
								s.FontFeatures("tnum"),
								s.SingleLine(true),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
							)
						})
					}
				})
			})
		})
	}
	return it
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
	labels := map[string]string{"auto": i18n.T("menu.audio.autoselectDevice")}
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

	sel := settingsSelectNamed(rc, devSig, values, func(v string) string {
		if lbl, ok := labels[v]; ok {
			return lbl
		}
		return v
	}).Label(i18n.T("settings.audio.device"))
	if rc.isCompact() {
		sel.Style(s.Width(s.Fill), s.MinWidth(0))
	} else {
		sel.Style(s.MinWidth(176), s.MaxWidth(240))
	}
	devDescInit := false
	ui.Watch(devSig.Get, func(v, _ string) {
		if !devDescInit {
			devDescInit = true
			return
		}
		if lbl, ok := labels[v]; ok {
			_ = cfg.Set(config.KeyAudioDeviceDesc, lbl)
		}
	})
}
