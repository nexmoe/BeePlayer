package settings

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

const (
	secretKeyOpenSubPassword = "opensubtitles.password"
	secretKeyAssrtToken      = "assrt.token"
)

type subtitleColorSwatch struct {
	NameKey string
	Value   string
	Color   s.Color
}

var subtitleQuickColorSwatches = []subtitleColorSwatch{
	{NameKey: "settings.subtitles.color.white", Value: "1.0/1.0/1.0/1.0", Color: s.Hex("#FFFFFF")},
	{NameKey: "settings.subtitles.color.yellow", Value: "1.0/0.92/0.23/1.0", Color: s.Hex("#FFEB3B")},
	{NameKey: "settings.subtitles.color.cyan", Value: "0.0/0.9/1.0/1.0", Color: s.Hex("#00E6FF")},
	{NameKey: "settings.subtitles.color.green", Value: "0.4/1.0/0.5/1.0", Color: s.Hex("#66FF80")},
}

func clampRoundSubScale(v float64) float64 {
	if math.IsNaN(v) || v <= 0 {
		return 1.0
	}
	v = min(4.0, max(0.25, v))
	return math.Round(v*100) / 100
}

func (w *SettingsWindow) buildPageSubtitles() *Page {
	cfg := w.deps.Config

	encOptions := make([]SelectOption, 0, len(subtitle.Encodings()))
	for _, enc := range subtitle.Encodings() {
		encOptions = append(encOptions, StrOpt(enc.Code, enc.Name))
	}

	return &Page{
		ID:              PageSubtitles,
		Title:           i18n.T("settings.subtitles.title"),
		Icon:            "subtitles",
		ShowSubSections: true,
		Sections: []*Section{
			{
				ID:    sectionID(PageSubtitles, "Auto Load"),
				Title: i18n.T("settings.subtitles.sec.autoLoad"),
				Items: []*Item{
					SelectRow(cfg, config.KeySubAutoLoadIINA,
						i18n.T("settings.general.autoLoadLocalSubs"),
						i18n.T("settings.subtitles.autoLoadDesc"),
						[]SelectOption{
							IntOpt(config.IINAAutoLoadActionDisabled, config.IINAAutoLoadActionDisabled.Label()),
							IntOpt(config.IINAAutoLoadActionMpvFuzzy, config.IINAAutoLoadActionMpvFuzzy.Label()),
							IntOpt(config.IINAAutoLoadActionIina, config.IINAAutoLoadActionIina.Label()),
						},
						"autoload", "local", "match",
					).WithIcon("subtitles"),
					ExpandableSection(i18n.T("settings.subtitles.advRules"), i18n.T("settings.subtitles.advRulesDesc"), false, []*Item{
						StringRow(cfg, config.KeySubAutoLoadPriorityString,
							i18n.T("settings.subtitles.priorityKeywords"),
							i18n.T("settings.subtitles.priorityKeywordsDesc"),
							"chs,eng",
							"priority",
						),
						StringRow(cfg, config.KeySubAutoLoadSearchPath,
							i18n.T("settings.subtitles.searchPaths"),
							i18n.T("settings.subtitles.searchPathsDesc"),
							"./*",
							"search path",
						),
					}, "auto-load", "search path").WithIcon("sliders"),
					StringRow(cfg, config.KeySubLang,
						i18n.T("settings.subtitles.preferredLang"),
						i18n.T("settings.subtitles.preferredLangDesc"),
						"eng,zho,jpn",
						"language", "iso639",
					).WithIcon("languages"),
					SelectRow(cfg, config.KeyDefaultEncoding,
						i18n.T("settings.subtitles.defaultEncoding"),
						i18n.T("settings.subtitles.defaultEncodingDesc"),
						encOptions,
						"encoding", "charset", "utf-8", "gbk", "shift-jis",
					),
				},
			},
			{
				ID:    sectionID(PageSubtitles, "Display & Sync"),
				Title: i18n.T("settings.subtitles.sec.displaySync"),
				Items: []*Item{
					SwitchRow(cfg, config.KeySubVisible,
						i18n.T("settings.subtitles.showPrimary"),
						i18n.T("settings.subtitles.showPrimaryDesc"),
						"visible", "visibility", "show", "primary", "subtitles", "show primary subtitles",
					).WithIcon("eye"),
					SwitchRow(cfg, config.KeySecondSubVisible,
						i18n.T("settings.subtitles.showSecondary"),
						i18n.T("settings.subtitles.showSecondaryDesc"),
						"visible", "visibility", "secondary", "subtitles", "show secondary subtitles",
					),
					subScaleRow(cfg).WithIcon("text"),
					subDelayRow(cfg).WithIcon("clock"),
					CardBreak(),
					FloatRow(cfg, config.KeySubHdrPeak,
						i18n.T("settings.subtitles.hdrPeak"),
						i18n.T("settings.subtitles.hdrPeakDesc"),
						0, 1000, 1, "nits",
						"hdr", "peak", "brightness", "nits", "text", "subtitles",
					).WithIcon("sun"),
					FloatRow(cfg, config.KeyImageSubsHdrPeak,
						i18n.T("settings.subtitles.imageHdrPeak"),
						i18n.T("settings.subtitles.imageHdrPeakDesc"),
						0, 1000, 1, "nits",
						"hdr", "peak", "brightness", "nits", "graphic", "pgs", "vobsub", "bitmap",
					).WithIcon("sparkles"),
					SwitchRow(cfg, config.KeyProtectBitmapSubPos,
						i18n.T("settings.subtitles.protectBitmapPos"),
						i18n.T("settings.subtitles.protectBitmapPosDesc"),
						"bitmap", "pgs", "vobsub", "position", "protect",
					).WithIcon("layers"),
				},
			},
			{
				ID:    sectionID(PageSubtitles, "Online Subtitles"),
				Title: i18n.T("settings.subtitles.sec.online"),
				Items: []*Item{
					InlineRow(i18n.T("settings.subtitles.provider"),
						i18n.T("settings.subtitles.providerDesc"),
						func(rc *renderCtx) { w.renderOnlineSubtitleProvider(rc) },
						"opensubtitles", "shooter", "assrt", "online", "provider",
					).WithIcon("network"),
					SwitchRow(cfg, config.KeyAutoSearchOnlineSub,
						i18n.T("settings.subtitles.autoSearch"),
						i18n.T("settings.subtitles.autoSearchDesc"),
						"online", "auto search",
					),
					IntRow(cfg, config.KeyAutoSearchThreshold,
						i18n.T("settings.subtitles.autoSearchThreshold"),
						i18n.T("settings.subtitles.autoSearchThresholdDesc"),
						0, 360, "min",
						"online", "threshold",
					),
					CustomRow(i18n.T("settings.subtitles.credentials"),
						i18n.T("settings.subtitles.credentialsDesc"),
						func(rc *renderCtx) { w.renderSubtitleCredentials(rc) },
						"opensubtitles", "password", "assrt", "token", "account", "secrets",
					).WithIcon("save"),
				},
			},
			{
				ID:    sectionID(PageSubtitles, "Text Styling"),
				Title: i18n.T("settings.subtitles.sec.styling"),
				Items: []*Item{
					StringRow(cfg, config.KeySubTextFont,
						i18n.T("settings.subtitles.fontFamily"),
						i18n.T("settings.subtitles.fontFamilyDesc"),
						"sans-serif",
						"font", "typography",
					).WithIcon("text"),
					FloatRow(cfg, config.KeySubTextSize,
						i18n.T("settings.subtitles.fontSize"),
						"",
						8, 200, 1, "pt",
						"font", "size",
					),
					SwitchRow(cfg, config.KeySubBold, i18n.T("settings.subtitles.bold"), "", "bold", "font"),
					SwitchRow(cfg, config.KeySubItalic, i18n.T("settings.subtitles.italic"), "", "italic", "font"),
					subTextColorRow(cfg),
					SelectRow(cfg, config.KeySubBorderStyle,
						i18n.T("settings.subtitles.borderStyle"),
						"",
						[]SelectOption{
							IntOpt(config.SubBorderStyleOutlineAndShadow, config.SubBorderStyleOutlineAndShadow.Label()),
							IntOpt(config.SubBorderStyleOpaqueBox, config.SubBorderStyleOpaqueBox.Label()),
							IntOpt(config.SubBorderStyleBackgroundBox, config.SubBorderStyleBackgroundBox.Label()),
						},
						"border", "background", "box", "outline",
					),
					FloatRow(cfg, config.KeySubBorderSize,
						i18n.T("settings.subtitles.borderWidth"),
						"",
						0, 20, 0.5, "px",
						"border", "outline",
					),
					StringRow(cfg, config.KeySubBorderColorString,
						i18n.T("settings.subtitles.borderColor"),
						"",
						"0.0/0.0/0.0/1.0",
						"border", "background", "color",
					),
					FloatRow(cfg, config.KeySubShadowSize,
						i18n.T("settings.subtitles.shadowOffset"),
						"",
						0, 20, 0.5, "px",
						"shadow",
					),
					StringRow(cfg, config.KeySubShadowColorString,
						i18n.T("settings.subtitles.shadowColor"),
						"",
						"0.0/0.0/0.0/0.5",
						"shadow", "color",
					),
					ExpandableSection(i18n.T("settings.subtitles.blurSpacing"), i18n.T("settings.subtitles.blurSpacingDesc"), false, []*Item{
						FloatRow(cfg, config.KeySubBlur, i18n.T("settings.subtitles.blur"), "", 0, 20, 0.5, "", "blur"),
						FloatRow(cfg, config.KeySubSpacing, i18n.T("settings.subtitles.spacing"), "", -10, 10, 0.5, "", "spacing"),
					}, "blur", "spacing"),
				},
			},
			{
				ID:    sectionID(PageSubtitles, "Position & ASS"),
				Title: i18n.T("settings.subtitles.sec.positionASS"),
				Items: []*Item{
					SelectRow(cfg, config.KeySubAlignX,
						i18n.T("settings.subtitles.alignX"),
						"",
						[]SelectOption{
							IntOpt(config.SubAlignXLeft, config.SubAlignXLeft.Label()),
							IntOpt(config.SubAlignXCenter, config.SubAlignXCenter.Label()),
							IntOpt(config.SubAlignXRight, config.SubAlignXRight.Label()),
						},
						"align", "horizontal",
					),
					SelectRow(cfg, config.KeySubAlignY,
						i18n.T("settings.subtitles.alignY"),
						"",
						[]SelectOption{
							IntOpt(config.SubAlignYTop, config.SubAlignYTop.Label()),
							IntOpt(config.SubAlignYCenter, config.SubAlignYCenter.Label()),
							IntOpt(config.SubAlignYBottom, config.SubAlignYBottom.Label()),
						},
						"align", "vertical",
					),
					FloatRow(cfg, config.KeySubMarginX, i18n.T("settings.subtitles.marginX"), "", 0, 300, 1, "px", "margin"),
					FloatRow(cfg, config.KeySubMarginY, i18n.T("settings.subtitles.marginY"), "", 0, 300, 1, "px", "margin"),
					FloatRow(cfg, config.KeySubPos, i18n.T("settings.subtitles.vertPos"), "", 0, 150, 1, "%", "position"),
					SwitchRow(cfg, config.KeySubScaleWithWindow, i18n.T("settings.subtitles.scaleWithWindow"), "", "scale"),
					SwitchRow(cfg, config.KeyDisplayInLetterBox, i18n.T("settings.subtitles.letterbox"), "", "letterbox"),
					SelectRow(cfg, config.KeySubOverrideLevel,
						i18n.T("settings.subtitles.assOverride"),
						i18n.T("settings.subtitles.assOverrideDesc"),
						[]SelectOption{
							IntOpt(config.SubOverrideLevelNo, config.SubOverrideLevelNo.Label()),
							IntOpt(config.SubOverrideLevelYes, config.SubOverrideLevelYes.Label()),
							IntOpt(config.SubOverrideLevelScale, config.SubOverrideLevelScale.Label()),
							IntOpt(config.SubOverrideLevelForce, config.SubOverrideLevelForce.Label()),
							IntOpt(config.SubOverrideLevelStrip, config.SubOverrideLevelStrip.Label()),
						},
						"ass", "ssa", "override",
					),
					SelectRow(cfg, config.KeySecondarySubOverrideLevel,
						i18n.T("settings.subtitles.secondAssOverride"),
						"",
						[]SelectOption{
							IntOpt(config.SubOverrideLevelNo, config.SubOverrideLevelNo.Label()),
							IntOpt(config.SubOverrideLevelYes, config.SubOverrideLevelYes.Label()),
							IntOpt(config.SubOverrideLevelScale, config.SubOverrideLevelScale.Label()),
							IntOpt(config.SubOverrideLevelForce, config.SubOverrideLevelForce.Label()),
							IntOpt(config.SubOverrideLevelStrip, config.SubOverrideLevelStrip.Label()),
						},
						"ass", "secondary", "override",
					),
					SwitchRow(cfg, config.KeyIgnoreAssStyles,
						i18n.T("settings.subtitles.ignoreASS"),
						i18n.T("settings.subtitles.ignoreASSDesc"),
						"ass", "ignore",
					),
				},
			},
		},
	}
}

func subScaleRow(cfg *config.Store) *Item {
	title := i18n.T("settings.subtitles.scale")
	desc := i18n.T("settings.subtitles.scaleDesc")
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    []string{"subtitle scale", "scale", "size", "zoom", "magnification"},
		PrefKey:     config.KeySubScale,
	}
	it.Render = func(rc *renderCtx) {
		scaleSig := bindPref(cfg, config.KeySubScale,
			func() float64 { return clampRoundSubScale(cfg.Float(config.KeySubScale)) },
			func(v float64) { _ = cfg.Set(config.KeySubScale, clampRoundSubScale(v)) },
		)

		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(12, settingsCardPadX),
			s.Gap(10),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				if rc.isHighlighted(title, config.KeySubScale) {
					return s.Background(sc.brand.Alpha(0.12))
				}
				return s.Attr{}
			}),
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(settingsCardIconGap)).Children(func() {
				if it.Icon != "" || rc.iconColumn {
					renderCardIconSlot(it.Icon, title)
				}
				ui.Column().Role(ui.RoleNone).Label("Row Text " + title).Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
						return s.TextColor(rc.sc().textPrimary)
					}))
					ui.Text(desc).Style(s.FontSize(11.5), s.LineHeight(1.4), s.Dynamic(func() s.Attr {
						return s.TextColor(rc.sc().textSecondary)
					}))
				})
			})

			bodyPadLeft := float32(0)
			if !rc.isCompact() && (it.Icon != "" || rc.iconColumn) {
				bodyPadLeft = settingsCardIconBoxSize + settingsCardIconGap
			}
			scaleRowStyle := []s.Attr{
				s.Width(s.Fill),
				s.Padding(0, 0, 0, bodyPadLeft),
				s.Align(s.Center),
				s.Gap(8),
			}
			if rc.isCompact() {
				scaleRowStyle = append(scaleRowStyle, s.Wrap(true))
			}
			ui.Row().Style(scaleRowStyle...).Children(func() {
				ui.Badge(func() string {
					return fmt.Sprintf("%.2fx", clampRoundSubScale(scaleSig.Get()))
				}).Style(
					kubaiDynamicBadgeStyle(rc.sc, func() bool { return math.Abs(clampRoundSubScale(scaleSig.Get())-1.0) >= 0.005 }),
					s.MinWidth(56),
				)
				scaleMinW := float32(140)
				if rc.isCompact() {
					scaleMinW = 100
				}
				sl := ui.StepSlider(scaleSig, 0.25, 4.00, 0.05).
					Label(title).
					Style(s.Grow(1), s.MinWidth(scaleMinW))
				resetBtn := ui.Button(i18n.T("common.reset")).
					Label(i18n.T("settings.subtitles.resetScale")).
					Style(kubaiSecondaryBtnStyle(rc.sc)).
					OnClick(func() { scaleSig.Set(1.0) })
				if rc.disabled != nil {
					sl.Disabled(rc.disabled)
					resetBtn.Disabled(rc.disabled)
				}
			})
		})
	}
	return it
}

func subDelayRow(cfg *config.Store) *Item {
	title := i18n.T("settings.subtitles.delay")
	desc := i18n.T("settings.subtitles.delayDesc")
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    []string{"subtitle delay", "delay", "sync", "offset", "timing"},
		PrefKey:     config.KeySubDelay,
	}
	it.Render = func(rc *renderCtx) {
		delaySig := bindPref(cfg, config.KeySubDelay,
			func() float64 { return clampRoundDelay(cfg.Float(config.KeySubDelay)) },
			func(v float64) { _ = cfg.Set(config.KeySubDelay, clampRoundDelay(v)) },
		)

		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(12, settingsCardPadX),
			s.Gap(10),
			s.Dynamic(func() s.Attr {
				sc := rc.sc()
				if rc.isHighlighted(title, config.KeySubDelay) {
					return s.Background(sc.brand.Alpha(0.12))
				}
				return s.Attr{}
			}),
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(settingsCardIconGap)).Children(func() {
				if it.Icon != "" || rc.iconColumn {
					renderCardIconSlot(it.Icon, title)
				}
				ui.Column().Role(ui.RoleNone).Label("Row Text " + title).Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
						return s.TextColor(rc.sc().textPrimary)
					}))
					ui.Text(desc).Style(s.FontSize(11.5), s.LineHeight(1.4), s.Dynamic(func() s.Attr {
						return s.TextColor(rc.sc().textSecondary)
					}))
				})
			})

			bodyPadLeft := float32(0)
			if !rc.isCompact() && (it.Icon != "" || rc.iconColumn) {
				bodyPadLeft = settingsCardIconBoxSize + settingsCardIconGap
			}
			delayRowStyle := []s.Attr{
				s.Width(s.Fill),
				s.Padding(0, 0, 0, bodyPadLeft),
				s.Align(s.Center),
				s.Gap(8),
			}
			if rc.isCompact() {
				delayRowStyle = append(delayRowStyle, s.Wrap(true))
			}
			ui.Row().Style(delayRowStyle...).Children(func() {
				ui.Badge(func() string {
					return formatDelaySeconds(delaySig.Get())
				}).Style(
					kubaiDynamicBadgeStyle(rc.sc, func() bool { return math.Abs(clampRoundDelay(delaySig.Get())) >= 0.005 }),
					s.MinWidth(60),
				)
				decBtn := ui.Button("-0.05s").
					Label(i18n.T("settings.subtitles.decDelay")).
					Style(kubaiSecondaryBtnStyle(rc.sc), s.Padding(0, 8), s.FontFeatures("tnum")).
					OnClick(func() { delaySig.Set(clampRoundDelay(delaySig.Peek() - 0.05)) })
				delayMinW := float32(120)
				if rc.isCompact() {
					delayMinW = 100
				}
				sl := ui.StepSlider(delaySig, -12.0, 12.0, 0.05).
					Label(title).
					Style(s.Grow(1), s.MinWidth(delayMinW))
				incBtn := ui.Button("+0.05s").
					Label(i18n.T("settings.subtitles.incDelay")).
					Style(kubaiSecondaryBtnStyle(rc.sc), s.Padding(0, 8), s.FontFeatures("tnum")).
					OnClick(func() { delaySig.Set(clampRoundDelay(delaySig.Peek() + 0.05)) })
				resetBtn := ui.Button(i18n.T("common.reset")).
					Label(i18n.T("settings.subtitles.resetDelay")).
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

func subTextColorRow(cfg *config.Store) *Item {
	title := i18n.T("settings.subtitles.textColor")
	desc := i18n.T("settings.subtitles.textColorDesc")
	it := &Item{
		Title:       title,
		Description: desc,
		Keywords:    []string{"color", "text color", "swatch", "white", "yellow", "cyan", "green"},
		PrefKey:     config.KeySubTextColorString,
	}
	it.Render = func(rc *renderCtx) {
		colorSig := bindPref(cfg, config.KeySubTextColorString,
			func() string { return cfg.String(config.KeySubTextColorString) },
			func(v string) { _ = cfg.Set(config.KeySubTextColorString, v) },
		)

		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			renderRowShell(rc, it.Icon, title, desc, config.KeySubTextColorString, func() {
				inp := ui.TextInput(colorSig).
					Placeholder("1.0/1.0/1.0/1.0").
					Label(title)
				if rc.isCompact() {
					inp.Style(s.Width(s.Fill), s.MinWidth(0), s.FontFeatures("tnum"), kubaiInputStyle(rc.sc))
				} else {
					inp.Style(s.Width(220), s.FontFeatures("tnum"), kubaiInputStyle(rc.sc))
				}
				if rc.disabled != nil {
					inp.Disabled(rc.disabled)
				}
			})

			leftPad := rc.nestedLeftInset()
			if rc.isCompact() {
				leftPad = settingsCardPadX
			}
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(0, settingsCardPadX, 12, leftPad),
				s.Align(s.Center),
				s.Gap(8),
				s.Wrap(true),
			).Children(func() {
				for _, sw := range subtitleQuickColorSwatches {
					swatch := sw
					swatchName := i18n.T(swatch.NameKey)
					btn := ui.ButtonBase().
						Label(i18n.Tf("settings.subtitles.swatchLabel", map[string]any{"name": swatchName})).
						OnClick(func() { colorSig.Set(swatch.Value) }).
						Style(
							s.Height(28),
							s.Padding(0, 10, 0, 7),
							s.Radius(999),
							s.Align(s.Center),
							s.Gap(6),
							s.Cursor(s.CursorPointer),
							ui.Animate(settingsRowTransition),
							s.Dynamic(func() s.Attr {
								sc := rc.sc()
								active := strings.EqualFold(strings.TrimSpace(colorSig.Get()), swatch.Value)
								if active {
									return s.Of(
										s.Background(sc.brand.Alpha(0.12)),
										s.BorderWidth(1.5),
										s.BorderColor(sc.brand),
										s.TextColor(sc.textPrimary),
									)
								}
								return s.Of(
									s.Background(sc.raisedBg),
									s.BorderWidth(1),
									s.BorderColor(sc.raisedBorder),
									s.TextColor(sc.textSecondary),
									s.Hover(s.Background(sc.raisedHover), s.TextColor(sc.textPrimary)),
								)
							}),
						)
					if rc.disabled != nil {
						btn.Disabled(rc.disabled)
					}
					btn.Children(func() {
						ui.Box().Role(ui.RoleNone).Style(
							s.Width(14),
							s.Height(14),
							s.Radius(7),
							s.Background(swatch.Color),
							s.BorderWidth(1),
							s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								sc := rc.sc()
								return s.BorderColor(sc.raisedBorder)
							}),
						)
						ui.Text(swatchName).Role(ui.RoleNone).Style(
							s.FontSize(12),
							s.FontWeight(s.Medium),
						)
					})
				}
			})
		})
	}
	return it
}

func (w *SettingsWindow) renderOnlineSubtitleProvider(rc *renderCtx) {
	cfg := w.deps.Config
	provSig := bindPref(cfg, config.KeyOnlineSubProvider,
		func() string {
			v := cfg.String(config.KeyOnlineSubProvider)
			if v == "" {
				return subtitle.OpenSubID
			}
			return v
		},
		func(v string) { _ = cfg.Set(config.KeyOnlineSubProvider, v) },
	)

	ids := []string{subtitle.OpenSubID, subtitle.ShooterID, subtitle.AssrtID}
	names := map[string]string{
		subtitle.OpenSubID: "OpenSubtitles",
		subtitle.ShooterID: "Shooter",
		subtitle.AssrtID:   "Assrt",
	}
	if w.deps.Subtitles != nil {
		for _, p := range w.deps.Subtitles.Providers() {
			if _, ok := names[p.ID()]; !ok {
				ids = append(ids, p.ID())
			}
			names[p.ID()] = p.Name()
		}
	}

	sel := ui.SelectNamed(provSig, ids, func(id string) string {
		if n, ok := names[id]; ok {
			return n
		}
		return id
	}).Label(i18n.T("settings.subtitles.provider"))
	if rc.isCompact() {
		sel.Style(s.Width(s.Fill), s.MinWidth(0), kubaiSelectStyle(rc.sc))
	} else {
		sel.Style(s.MinWidth(176), s.MaxWidth(240), kubaiSelectStyle(rc.sc))
	}
}

func (w *SettingsWindow) renderSubtitleCredentials(rc *renderCtx) {
	cfg := w.deps.Config
	secrets := w.deps.Secrets

	userSig := bindPref(cfg, config.KeyOpenSubUsername,
		func() string { return cfg.String(config.KeyOpenSubUsername) },
		func(v string) { _ = cfg.Set(config.KeyOpenSubUsername, v) },
	)

	initPass := ""
	if b, err := secrets.Get(secretKeyOpenSubPassword); err == nil {
		initPass = string(b)
	}
	initToken := ""
	if b, err := secrets.Get(secretKeyAssrtToken); err == nil {
		initToken = string(b)
	}

	passSig := ui.NewSignal(initPass)
	tokenSig := ui.NewSignal(initToken)
	statusSig := ui.NewSignal("")

	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		if rc.isCompact() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				ui.Text(i18n.T("settings.subtitles.openSubAccount")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
					return s.TextColor(rc.sc().textSecondary)
				}))
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
					ui.TextInput(userSig).Placeholder(i18n.T("win.openURL.username")).Label("OpenSubtitles " + i18n.T("win.openURL.username")).Style(s.Grow(1), s.MinWidth(110), kubaiInputStyle(rc.sc))
					ui.TextInput(passSig).Password(true).Placeholder(i18n.T("win.openURL.password")).Label("OpenSubtitles " + i18n.T("win.openURL.password")).Style(s.Grow(1), s.MinWidth(110), kubaiInputStyle(rc.sc))
					ui.Button(i18n.T("common.save")).Label("Save OpenSubtitles Credentials").Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).OnClick(func() {
						if err := secrets.Set(secretKeyOpenSubPassword, []byte(passSig.Peek())); err != nil {
							statusSig.Set(i18n.Tf("settings.subtitles.errSavePass", map[string]any{"err": err.Error()}))
							return
						}
						statusSig.Set(i18n.T("settings.subtitles.savedOpenSub"))
					})
				})
			})
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				ui.Text(i18n.T("settings.subtitles.assrtToken")).Style(s.FontSize(12), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
					return s.TextColor(rc.sc().textSecondary)
				}))
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
					ui.TextInput(tokenSig).Password(true).Placeholder(i18n.T("settings.subtitles.apiTokenPlaceholder")).Label(i18n.T("settings.subtitles.assrtToken")).Style(s.Grow(1), s.MinWidth(140), kubaiInputStyle(rc.sc))
					ui.Button(i18n.T("common.save")).Label("Save Assrt Token").Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).OnClick(func() {
						tok := tokenSig.Peek()
						if err := secrets.Set(secretKeyAssrtToken, []byte(tok)); err != nil {
							statusSig.Set(i18n.Tf("settings.subtitles.errSaveToken", map[string]any{"err": err.Error()}))
							return
						}
						statusSig.Set(i18n.T("settings.subtitles.savedAssrt"))
					})
				})
			})
		} else {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(i18n.T("settings.subtitles.openSubAccount")).Style(s.Width(148), s.NoShrink(true), s.FontSize(12), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
					return s.TextColor(rc.sc().textSecondary)
				}))
				ui.TextInput(userSig).Placeholder(i18n.T("win.openURL.username")).Label("OpenSubtitles " + i18n.T("win.openURL.username")).Style(s.Grow(1), kubaiInputStyle(rc.sc))
				ui.TextInput(passSig).Password(true).Placeholder(i18n.T("win.openURL.password")).Label("OpenSubtitles " + i18n.T("win.openURL.password")).Style(s.Grow(1), kubaiInputStyle(rc.sc))
				ui.Button(i18n.T("common.save")).Label("Save OpenSubtitles Credentials").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
					if err := secrets.Set(secretKeyOpenSubPassword, []byte(passSig.Peek())); err != nil {
						statusSig.Set(i18n.Tf("settings.subtitles.errSavePass", map[string]any{"err": err.Error()}))
						return
					}
					statusSig.Set(i18n.T("settings.subtitles.savedOpenSub"))
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(i18n.T("settings.subtitles.assrtToken")).Style(s.Width(148), s.NoShrink(true), s.FontSize(12), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
					return s.TextColor(rc.sc().textSecondary)
				}))
				ui.TextInput(tokenSig).Password(true).Placeholder(i18n.T("settings.subtitles.apiTokenPlaceholder")).Label(i18n.T("settings.subtitles.assrtToken")).Style(s.Grow(1), kubaiInputStyle(rc.sc))
				ui.Button(i18n.T("common.save")).Label("Save Assrt Token").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
					tok := tokenSig.Peek()
					if err := secrets.Set(secretKeyAssrtToken, []byte(tok)); err != nil {
						statusSig.Set(i18n.Tf("settings.subtitles.errSaveToken", map[string]any{"err": err.Error()}))
						return
					}
					statusSig.Set(i18n.T("settings.subtitles.savedAssrt"))
				})
			})
		}
		ui.Show(func() bool { return statusSig.Get() != "" }, func() {
			ui.Text(statusSig).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
				return s.TextColor(rc.sc().positive)
			}))
		})
	})
}
