package menu

import (
	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/color"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
)

type reviewMenuColorOption struct {
	preset   color.Preset
	labelKey string
	fallback string
}

var reviewMenuColorPresets = []reviewMenuColorOption{
	{preset: color.PresetRec709Gamma24, labelKey: "review.color.rec709Gamma24", fallback: "Rec.709 (Gamma 2.4)"},
	{preset: color.PresetRec709Gamma22, labelKey: "review.color.rec709Gamma22", fallback: "Rec.709 / sRGB (Gamma 2.2)"},
	{preset: color.PresetAppleQuickTime196, labelKey: "review.color.appleQuickTime196", fallback: "QuickTime 1.96 Simulation"},
	{preset: color.PresetDisplayP3, labelKey: "review.color.displayP3", fallback: "Display P3"},
	{preset: color.PresetNativeHDR, labelKey: "review.color.nativeHDR", fallback: "Native HDR (PQ / HLG)"},
}

type reviewMenuExportOption struct {
	format   uireview.ExportFormat
	labelKey string
	fallback string
}

var reviewMenuExportFormats = []reviewMenuExportOption{
	{format: uireview.ExportFCPXML, labelKey: "review.export.fcpxml", fallback: "Final Cut Pro / Resolve (FCPXML 1.10)"},
	{format: uireview.ExportPremiereXML, labelKey: "review.export.premiereXML", fallback: "Premiere Pro XML (XMEML v5)"},
	{format: uireview.ExportEDL, labelKey: "review.export.edl", fallback: "CMX 3600 EDL"},
	{format: uireview.ExportResolveCSV, labelKey: "review.export.resolveCSV", fallback: "DaVinci Resolve Markers CSV"},
	{format: uireview.ExportOTIO, labelKey: "review.export.otio", fallback: "OpenTimelineIO (.otio)"},
	{format: uireview.ExportHTMLReport, labelKey: "review.export.htmlReport", fallback: "Offline HTML Report"},
}

func reviewT(key, fallback string) string {
	v := i18n.T(key)
	if v == "" || v == key {
		return fallback
	}
	return v
}

type reviewMenuState struct {
	inStudio      bool
	colorPreset   color.Preset
	lutBypass     bool
	guideAspect   string
	scopesEnabled bool
	audioMeters   bool
}

func (mc *MenuController) hasReviewCallbacks() bool {
	d := mc.deps
	return d.OnToggleStudioMode != nil ||
		d.OnOpenStudioWorkbench != nil ||
		d.OnSetReviewColorPreset != nil ||
		d.OnLoadReviewLUT != nil ||
		d.OnToggleReviewLUTBypass != nil ||
		d.OnSetReviewGuide != nil ||
		d.OnToggleReviewScopes != nil ||
		d.OnToggleReviewAudioMeters != nil ||
		d.OnOpenCompareFile != nil ||
		d.OnExportReviewNLE != nil
}

func (mc *MenuController) readReviewMenuState(core *player.Core) reviewMenuState {
	st := reviewMenuState{
		colorPreset: color.PresetRec709Gamma24,
		guideAspect: string(uireview.GuideAspectNone),
	}
	if mc.deps.Config != nil {
		st.inStudio = mc.deps.Config.ReviewMode() == review.ModeStudio
		st.colorPreset = mc.deps.Config.ReviewColorPreset()
		st.guideAspect = mc.deps.Config.ReviewGuides().Aspect
		st.scopesEnabled = mc.deps.Config.Bool(config.KeyHdrScopesEnabled)
	}
	// Only attach/query core.Review() when review callbacks are wired so plain Cinema
	// cores (and stub-backend tests) never eagerly allocate a ReviewController.
	if core != nil && mc.hasReviewCallbacks() {
		revSnap := core.Review().Snapshot()
		st.inStudio = revSnap.WorkspaceMode == review.ModeStudio
		if revSnap.ColorPreset != "" {
			st.colorPreset = revSnap.ColorPreset
		}
		st.lutBypass = revSnap.LUTBypass
		st.audioMeters = revSnap.AudioMeterEnabled
	}
	return st
}

func (mc *MenuController) isCoreInStudioMode(core *player.Core) bool {
	if core == nil || !mc.hasReviewCallbacks() {
		return false
	}
	return core.Review().Snapshot().WorkspaceMode == review.ModeStudio
}

func (mc *MenuController) buildReviewMenu(core *player.Core, hasCore bool) *mygo.MenuItem {
	return &mygo.MenuItem{
		ID:      "menu.review",
		Label:   reviewT("review.hud.title", "Studio Review"),
		Submenu: mc.buildReviewMenuItems("review", core, hasCore),
	}
}

func (mc *MenuController) buildContextReviewSubmenu(core *player.Core, hasCore bool) *mygo.MenuItem {
	return &mygo.MenuItem{
		ID:      "ctx.review",
		Label:   reviewT("review.hud.title", "Studio Review"),
		Submenu: mc.buildReviewMenuItems("ctx.review", core, hasCore),
	}
}

func (mc *MenuController) buildReviewMenuItems(prefix string, core *player.Core, hasCore bool) []*mygo.MenuItem {
	st := mc.readReviewMenuState(core)

	colorItems := make([]*mygo.MenuItem, 0, len(reviewMenuColorPresets))
	for _, opt := range reviewMenuColorPresets {
		preset := opt.preset
		colorItems = append(colorItems, &mygo.MenuItem{
			ID:       prefix + ".colorPreset." + string(preset),
			Label:    reviewT(opt.labelKey, opt.fallback),
			Type:     mygo.MenuItemRadio,
			Checked:  st.colorPreset == preset,
			Disabled: !hasCore || mc.deps.OnSetReviewColorPreset == nil,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.OnSetReviewColorPreset != nil && core != nil {
					mc.deps.OnSetReviewColorPreset(core, string(preset))
				}
			},
		})
	}

	guideItems := make([]*mygo.MenuItem, 0, len(uireview.AllGuideAspects))
	for _, aspect := range uireview.AllGuideAspects {
		asp := aspect
		lbl := string(asp)
		if asp == uireview.GuideAspectNone {
			lbl = reviewT("review.guides.none", "None")
		}
		guideItems = append(guideItems, &mygo.MenuItem{
			ID:       prefix + ".guide." + string(asp),
			Label:    lbl,
			Type:     mygo.MenuItemRadio,
			Checked:  st.guideAspect == string(asp),
			Disabled: !hasCore || mc.deps.OnSetReviewGuide == nil,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.OnSetReviewGuide != nil && core != nil {
					mc.deps.OnSetReviewGuide(core, string(asp))
				}
			},
		})
	}

	exportItems := make([]*mygo.MenuItem, 0, len(reviewMenuExportFormats))
	for _, opt := range reviewMenuExportFormats {
		format := opt.format
		exportItems = append(exportItems, &mygo.MenuItem{
			ID:       prefix + ".export." + string(format),
			Label:    reviewT(opt.labelKey, opt.fallback),
			Disabled: !hasCore || mc.deps.OnExportReviewNLE == nil,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.OnExportReviewNLE != nil && core != nil {
					mc.deps.OnExportReviewNLE(core, string(format))
				}
			},
		})
	}

	return []*mygo.MenuItem{
		{
			ID:          prefix + ".toggleStudioMode",
			Label:       reviewT("review.mode.studio", "Studio Mode"),
			Type:        mygo.MenuItemCheckbox,
			Checked:     st.inStudio,
			Accelerator: "CmdOrCtrl+Shift+P",
			Disabled:    !hasCore || mc.deps.OnToggleStudioMode == nil,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.OnToggleStudioMode != nil && core != nil {
					mc.deps.OnToggleStudioMode(core)
				}
			},
		},
		{
			ID:       prefix + ".openWorkbench",
			Label:    reviewT("review.cull.title", "Studio Culling Workbench"),
			Disabled: mc.deps.OnOpenStudioWorkbench == nil,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.OnOpenStudioWorkbench != nil {
					mc.deps.OnOpenStudioWorkbench()
				}
			},
		},
		mygo.Separator(),
		{
			ID:      prefix + ".colorPreset",
			Label:   reviewT("review.color.preset", "Color Reference Preset"),
			Submenu: colorItems,
		},
		{
			ID:       prefix + ".loadLUT",
			Label:    reviewT("review.lut.load", "Load .cube LUT…"),
			Disabled: !hasCore || mc.deps.OnLoadReviewLUT == nil,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.OnLoadReviewLUT != nil && core != nil {
					mc.deps.OnLoadReviewLUT(core)
				}
			},
		},
		{
			ID:       prefix + ".bypassLUT",
			Label:    reviewT("review.lut.bypass", "Bypass LUT"),
			Type:     mygo.MenuItemCheckbox,
			Checked:  st.lutBypass,
			Disabled: !hasCore || mc.deps.OnToggleReviewLUTBypass == nil,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.OnToggleReviewLUTBypass != nil && core != nil {
					mc.deps.OnToggleReviewLUTBypass(core)
				}
			},
		},
		mygo.Separator(),
		{
			ID:      prefix + ".guides",
			Label:   reviewT("review.guides.aspect", "Aspect Guides"),
			Submenu: guideItems,
		},
		{
			ID:       prefix + ".compareFile",
			Label:    reviewT("review.compare.open", "Compare A/B File…"),
			Disabled: !hasCore || mc.deps.OnOpenCompareFile == nil,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.OnOpenCompareFile != nil && core != nil {
					mc.deps.OnOpenCompareFile(core)
				}
			},
		},
		{
			ID:       prefix + ".toggleScopes",
			Label:    reviewT("review.scopes.title", "Scopes"),
			Type:     mygo.MenuItemCheckbox,
			Checked:  st.scopesEnabled,
			Disabled: !hasCore || mc.deps.OnToggleReviewScopes == nil,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.OnToggleReviewScopes != nil && core != nil {
					mc.deps.OnToggleReviewScopes(core)
				}
			},
		},
		{
			ID:       prefix + ".toggleAudioMeters",
			Label:    reviewT("review.audio.title", "Audio Meters"),
			Type:     mygo.MenuItemCheckbox,
			Checked:  st.audioMeters,
			Disabled: !hasCore || mc.deps.OnToggleReviewAudioMeters == nil,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if mc.deps.OnToggleReviewAudioMeters != nil && core != nil {
					mc.deps.OnToggleReviewAudioMeters(core)
				}
			},
		},
		mygo.Separator(),
		{
			ID:      prefix + ".exportNLE",
			Label:   reviewT("review.export.title", "Export to NLE"),
			Submenu: exportItems,
		},
	}
}
