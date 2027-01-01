package settings

import (
	"image"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/color"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
)

const PageReview = "review"

func (w *SettingsWindow) buildPageReview() *Page {
	cfg := w.deps.Config
	var guides []SelectOption
	for _, aspect := range uireview.AllGuideAspects {
		label := string(aspect)
		if aspect == uireview.GuideAspectNone {
			label = i18n.T("review.guides.none")
		}
		guides = append(guides, StrOpt(string(aspect), label))
	}
	var iconImg image.Image
	if w.deps.Plugins != nil {
		iconImg = w.pluginPageIconImage(w.deps.Plugins.Plugin(plugin.StudioID))
	}
	return &Page{ID: PageReview, Title: i18n.T("review.settings.title"), Icon: "sliders", IconImage: iconImg, ShowSubSections: true, Sections: []*Section{
		{ID: sectionID(PageReview, "Workspace"), Title: i18n.T("review.hud.title"), DesktopOnly: true, Items: []*Item{
			SelectRow(cfg, config.KeyReviewMode, i18n.T("review.settings.mode"), "", []SelectOption{
				StrOpt(string(review.ModeCinema), i18n.T("review.mode.cinema")),
				StrOpt(string(review.ModeStudio), i18n.T("review.mode.studio")),
			}),
			SwitchRow(cfg, config.KeyReviewAutoSuggestStudio, i18n.T("review.settings.autoSuggestStudio"), "", "ProRes", "Log", "camera"),
			SelectRow(cfg, config.KeyReviewTimecodeDisplay, i18n.T("review.settings.timecodeDisplay"), "", []SelectOption{
				StrOpt(string(config.TimecodeSource), i18n.T("review.timecode.source")),
				StrOpt(string(config.TimecodeElapsed), i18n.T("review.timecode.elapsed")),
				StrOpt(string(config.TimecodeFrames), i18n.T("review.timecode.frames")),
			}, "SMPTE", "TC"),
		}},
		{ID: sectionID(PageReview, "Color"), Title: i18n.T("review.color.title"), DesktopOnly: true, Items: []*Item{
			SelectRow(cfg, config.KeyReviewColorPreset, i18n.T("review.settings.colorPreset"), "", []SelectOption{
				StrOpt(string(color.PresetRec709Gamma24), i18n.T("review.color.rec709Gamma24")),
				StrOpt(string(color.PresetRec709Gamma22), i18n.T("review.color.rec709Gamma22")),
				StrOpt(string(color.PresetAppleQuickTime196), i18n.T("review.color.appleQuickTime196")),
				StrOpt(string(color.PresetDisplayP3), i18n.T("review.color.displayP3")),
				StrOpt(string(color.PresetNativeHDR), i18n.T("review.color.nativeHDR")),
			}, "Rec.709"),
			SelectRow(cfg, config.KeyReviewColorRange, i18n.T("review.settings.colorRange"), "", []SelectOption{
				StrOpt(string(color.RangeAuto), i18n.T("review.color.rangeAuto")),
				StrOpt(string(color.RangeFull), i18n.T("review.color.rangeFull")),
				StrOpt(string(color.RangeLimited), i18n.T("review.color.rangeLimited")),
			}, "range"),
			CardBreak(),
			SwitchRow(cfg, config.KeyReviewAutoMatchLUT, i18n.T("review.settings.autoMatchLUT"), "", "Log"),
			reviewLUTPaths(cfg, config.KeyReviewLUTDirs, i18n.T("review.settings.lutDirs")),
			reviewLUTPaths(cfg, config.KeyReviewFavoriteLUTs, i18n.T("review.settings.favoriteLUTs")),
			reviewLogRules(cfg),
		}},
		{ID: sectionID(PageReview, "Guides"), Title: i18n.T("review.settings.guides"), DesktopOnly: true, Items: []*Item{
			SelectRow(cfg, config.KeyReviewGuideAspect, i18n.T("review.guides.aspect"), "", guides),
			reviewDimming(cfg),
			SwitchRow(cfg, config.KeyReviewGuideSafeAction, i18n.T("review.guides.safeAction"), ""),
			SwitchRow(cfg, config.KeyReviewGuideSafeTitle, i18n.T("review.guides.safeTitle"), ""),
			SwitchRow(cfg, config.KeyReviewGuideThirds, i18n.T("review.guides.thirds"), ""),
			SwitchRow(cfg, config.KeyReviewGuideCrosshair, i18n.T("review.guides.crosshair"), ""),
			CardBreak(),
			SelectRow(cfg, config.KeyReviewScopesLayout, i18n.T("review.settings.scopes"), "", []SelectOption{
				StrOpt("corner", i18n.T("review.scopes.corner")), StrOpt("canvas", i18n.T("review.scopes.canvas")),
			}),
			SelectRow(cfg, config.KeyReviewScopesTap, i18n.T("review.scopes.tap"), "", []SelectOption{
				StrOpt("pre-lut", i18n.T("review.scopes.preLUT")), StrOpt("post-lut", i18n.T("review.scopes.postLUT")),
			}),
			SelectRow(cfg, config.KeyReviewScopesScale, i18n.T("review.scopes.scale"), "", []SelectOption{
				StrOpt("nits", i18n.T("review.scopes.nits")), StrOpt("ire", i18n.T("review.scopes.ire")),
			}),
			reviewScopePanels(cfg),
			CardBreak(),
			SwitchRow(cfg, config.KeyReviewSidecarAutoSave, i18n.T("review.settings.sidecarAutoSave"), i18n.T("review.settings.sidecarDescription"), "sidecar"),
		}},
	}}
}

// Paths may contain commas and drive letters. Each line is one path, and
// storage stays a JSON array rather than a single delimited string.
func reviewLUTPaths(cfg *config.Store, key config.Key, title string) *Item {
	item := CustomRow(title, "", func(rc *renderCtx) {
		paths := bindPref(cfg, key, func() string { return strings.Join(cfg.Strings(key), "\n") }, func(text string) {
			lines := []string{}
			for line := range strings.SplitSeq(text, "\n") {
				if p := strings.TrimSpace(line); p != "" && !slices.Contains(lines, p) {
					lines = append(lines, p)
				}
			}
			_ = cfg.Set(key, lines)
		})
		ui.TextArea(paths).Label(title).Style(kubaiInputStyle(rc.sc), s.Width(s.Fill), s.Height(68))
		if key == config.KeyReviewLUTDirs {
			add := i18n.T("review.settings.addLUTDir")
			ui.Button(add).Label(add).Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
				if !mygo.App.IsReady() {
					return
				}
				picked, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: add, Directory: true, Multiple: true})
				if err == nil && len(picked) > 0 {
					paths.Set(strings.Join(append(cfg.ReviewLUTDirs(), picked...), "\n"))
				}
			})
		}
	}, "cube", "3dl")
	item.PrefKey = key
	return item
}

func reviewLogRules(cfg *config.Store) *Item {
	title := i18n.T("review.settings.autoMatchRules")
	const key = config.KeyReviewAutoMatchRules
	var profiles []string
	for _, p := range []lut.LogProfile{lut.SLog3, lut.SLog2, lut.CLog2, lut.CLog3, lut.VLog, lut.FLog, lut.FLog2, lut.NLog, lut.DLog, lut.DLogM, lut.AppleLog, lut.ARRI_LogC3, lut.ARRI_LogC4, lut.RED_Log3G10} {
		profiles = append(profiles, string(p))
	}
	return ModalEditRow(ModalEditRowOptions{
		Title:       title,
		PrefKey:     key,
		DialogWidth: 480,
		Keywords:    []string{"Log", "LUT"},
		Summary: func() string {
			n := len(cfg.ReviewAutoMatchRules())
			if n == 0 {
				return i18n.T("common.none")
			}
			return i18n.Tf("settings.ai.providers.countBadge", map[string]any{"count": n})
		},
		RenderBody: func(rc *renderCtx, _ func()) {
			selected := ui.NewSignal(profiles[0])
			rowStyle := []s.Attr{s.Width(s.Fill), s.Gap(8), s.Align(s.Center)}
			if rc.isCompact() {
				rowStyle = append(rowStyle, s.Wrap(true))
			}
			ui.Row().Style(rowStyle...).Children(func() {
				sel := settingsSelect(rc, selected, profiles).Label(i18n.T("review.color.transfer"))
				if rc.isCompact() {
					sel.Style(s.MinWidth(120))
				} else {
					sel.Style(s.MinWidth(140))
				}
				ui.Dynamic(func() {
					profile := lut.LogProfile(selected.Get())
					path := bindPref(cfg, key, func() string { return cfg.ReviewAutoMatchRules()[profile] }, func(value string) {
						rules := cfg.ReviewAutoMatchRules()
						if value == "" {
							delete(rules, profile)
						} else {
							rules[profile] = value
						}
						_ = cfg.Set(key, rules)
					})
					inpMinW := float32(0)
					if rc.isCompact() {
						inpMinW = 140
					}
					ui.TextInput(path).Placeholder(i18n.T("review.lut.technical")).Label(title + " Input").Style(kubaiInputStyle(rc.sc), s.Grow(1), s.MinWidth(inpMinW))
				})
			})
		},
	})
}

func reviewDimming(cfg *config.Store) *Item {
	const key = config.KeyReviewGuideDimming
	title := i18n.T("review.guides.dimming")
	it := &Item{
		Title:   title,
		PrefKey: key,
	}
	it.Render = func(rc *renderCtx) {
		levels := []string{"25%", "50%", "75%", "100%"}
		value := bindPref(cfg, key, func() string { return levels[int(cfg.ReviewGuides().Dimming*4)-1] }, func(v string) {
			if i := slices.Index(levels, v); i >= 0 {
				_ = cfg.Set(key, float64(i+1)/4)
			}
		})
		renderSelectOrDrawerRow(rc, it.Icon, title, "", key, value, levels, nil, 176, 240)
	}
	return it
}

func reviewScopePanels(cfg *config.Store) *Item {
	const key = config.KeyReviewScopesComposite
	title := i18n.T("review.scopes.composite")
	panels := []SelectOption{
		StrOpt("waveform", i18n.T("review.scopes.waveform")), StrOpt("parade", i18n.T("review.scopes.parade")),
		StrOpt("vectorscope", i18n.T("review.scopes.vectorscope")), StrOpt("histogram", i18n.T("review.scopes.histogram")),
		StrOpt("false-color", i18n.T("review.scopes.falseColor")), StrOpt("gamut", i18n.T("review.scopes.gamut")),
		StrOpt("luminance", i18n.T("review.scopes.luminance")),
	}
	item := CustomRow(title, "", func(rc *renderCtx) {
		ui.Column().Label(title).Style(s.Gap(6)).Children(func() {
			for _, panel := range panels {
				enabled := bindPref(cfg, key, func() bool { return slices.Contains(cfg.Strings(key), panel.Value) }, func(on bool) {
					modes := slices.DeleteFunc(cfg.Strings(key), func(v string) bool { return v == panel.Value })
					if on {
						modes = append(modes, panel.Value)
					}
					_ = cfg.Set(key, modes)
				})
				settingsCheckbox(rc, enabled, panel.Label).Label(panel.Label)
			}
		})
	})
	item.PrefKey = key
	for _, panel := range panels {
		item.Keywords = append(item.Keywords, panel.Label)
	}
	return item
}
