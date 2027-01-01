package menu

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/color"
	uireview "github.com/nexmoe/BeePlayer/internal/ui/review"
)

func TestBuildAppMenuOmitsTopLevelReviewAndContextMenuExposesStudioSubmenu(t *testing.T) {
	deps, cinemaCore, _ := setupTestMenuDeps(t)

	var (
		toggledStudio   bool
		openedWorkbench bool
		gotPreset       string
		loadedLUT       bool
		toggledBypass   bool
		gotGuide        string
		toggledScopes   bool
		toggledMeters   bool
		openedCompare   bool
		gotExportFormat string
	)
	var studioCore *player.Core
	deps.OnToggleStudioMode = func(c *player.Core) { toggledStudio = c == studioCore }
	deps.OnOpenStudioWorkbench = func() { openedWorkbench = true }
	deps.OnSetReviewColorPreset = func(c *player.Core, p string) {
		if c == studioCore {
			gotPreset = p
		}
	}
	deps.OnLoadReviewLUT = func(c *player.Core) { loadedLUT = c == studioCore }
	deps.OnToggleReviewLUTBypass = func(c *player.Core) { toggledBypass = c == studioCore }
	deps.OnSetReviewGuide = func(c *player.Core, a string) {
		if c == studioCore {
			gotGuide = a
		}
	}
	deps.OnToggleReviewScopes = func(c *player.Core) { toggledScopes = c == studioCore }
	deps.OnToggleReviewAudioMeters = func(c *player.Core) { toggledMeters = c == studioCore }
	deps.OnOpenCompareFile = func(c *player.Core) { openedCompare = c == studioCore }
	deps.OnExportReviewNLE = func(c *player.Core, f string) {
		if c == studioCore {
			gotExportFormat = f
		}
	}

	mc := New(deps)

	// Cinema mode: zero top-level menu.review pollution and zero ctx.review context submenu.
	if revTop := mc.BuildAppMenu().ItemByID("menu.review"); revTop != nil {
		t.Fatalf("app menu must not include top-level menu.review in Cinema mode")
	}
	if ctxRev := mc.BuildContextMenu(cinemaCore).ItemByID("ctx.review"); ctxRev != nil {
		t.Fatalf("Cinema mode context menu must not include ctx.review")
	}

	_ = deps.Config.Set(config.KeyReviewMode, review.ModeStudio)
	_ = deps.Config.Set(config.KeyReviewColorPreset, color.PresetDisplayP3)
	_ = deps.Config.Set(config.KeyReviewGuideAspect, "9:16")
	_ = deps.Config.Set(config.KeyHdrScopesEnabled, true)

	studioCore = deps.Manager.NewPlayerCore()

	// Even in Studio mode, top-level app menu keeps the normal player structure.
	if revTop := mc.BuildAppMenu().ItemByID("menu.review"); revTop != nil {
		t.Fatalf("app menu must not include top-level menu.review even in Studio mode")
	}

	ctxMenu := mc.BuildContextMenu(studioCore)
	revTop := ctxMenu.ItemByID("ctx.review")
	if revTop == nil || len(revTop.Submenu) == 0 {
		t.Fatalf("expected ctx.review submenu in Studio context menu")
	}

	toggle := ctxMenu.ItemByID("ctx.review.toggleStudioMode")
	if toggle == nil || toggle.Accelerator != "CmdOrCtrl+Shift+P" || !toggle.IsChecked() {
		t.Fatalf("unexpected ctx.review.toggleStudioMode item: %+v", toggle)
	}
	toggle.Click(toggle, nil)
	if !toggledStudio {
		t.Fatalf("expected OnToggleStudioMode callback to fire")
	}

	wb := ctxMenu.ItemByID("ctx.review.openWorkbench")
	if wb == nil {
		t.Fatalf("missing ctx.review.openWorkbench")
	}
	wb.Click(wb, nil)
	if !openedWorkbench {
		t.Fatalf("expected OnOpenStudioWorkbench callback to fire")
	}

	// Verify all 5 color presets exist and active Display P3 is radio-checked.
	for _, preset := range []color.Preset{
		color.PresetRec709Gamma24,
		color.PresetRec709Gamma22,
		color.PresetAppleQuickTime196,
		color.PresetDisplayP3,
		color.PresetNativeHDR,
	} {
		it := ctxMenu.ItemByID("ctx.review.colorPreset." + string(preset))
		if it == nil || it.Type != mygo.MenuItemRadio {
			t.Fatalf("missing radio item for color preset %q", preset)
		}
		if preset == color.PresetDisplayP3 && !it.IsChecked() {
			t.Errorf("expected Display P3 preset checked")
		}
	}
	qtItem := ctxMenu.ItemByID("ctx.review.colorPreset." + string(color.PresetAppleQuickTime196))
	qtItem.Click(qtItem, nil)
	if gotPreset != string(color.PresetAppleQuickTime196) {
		t.Fatalf("expected preset %q, got %q", color.PresetAppleQuickTime196, gotPreset)
	}

	loadLUT := ctxMenu.ItemByID("ctx.review.loadLUT")
	loadLUT.Click(loadLUT, nil)
	if !loadedLUT {
		t.Fatalf("expected OnLoadReviewLUT callback to fire")
	}

	bypassLUT := ctxMenu.ItemByID("ctx.review.bypassLUT")
	bypassLUT.Click(bypassLUT, nil)
	if !toggledBypass {
		t.Fatalf("expected OnToggleReviewLUTBypass callback to fire")
	}

	// Verify all 8 aspect guides exist and 9:16 is checked.
	for _, aspect := range uireview.AllGuideAspects {
		it := ctxMenu.ItemByID("ctx.review.guide." + string(aspect))
		if it == nil || it.Type != mygo.MenuItemRadio {
			t.Fatalf("missing guide item %q", aspect)
		}
		if aspect == uireview.GuideAspect916 && !it.IsChecked() {
			t.Errorf("expected 9:16 guide checked")
		}
	}
	g239 := ctxMenu.ItemByID("ctx.review.guide.2.39:1")
	g239.Click(g239, nil)
	if gotGuide != "2.39:1" {
		t.Fatalf("expected guide 2.39:1, got %q", gotGuide)
	}

	compareItem := ctxMenu.ItemByID("ctx.review.compareFile")
	compareItem.Click(compareItem, nil)
	if !openedCompare {
		t.Fatalf("expected OnOpenCompareFile callback to fire")
	}

	scopesItem := ctxMenu.ItemByID("ctx.review.toggleScopes")
	if scopesItem == nil || !scopesItem.IsChecked() {
		t.Fatalf("expected ctx.review.toggleScopes checked when hdrScopesEnabled=true")
	}
	scopesItem.Click(scopesItem, nil)
	if !toggledScopes {
		t.Fatalf("expected OnToggleReviewScopes callback to fire")
	}

	metersItem := ctxMenu.ItemByID("ctx.review.toggleAudioMeters")
	metersItem.Click(metersItem, nil)
	if !toggledMeters {
		t.Fatalf("expected OnToggleReviewAudioMeters callback to fire")
	}

	// Verify all 6 NLE / Report export formats exist and fire OnExportReviewNLE.
	for _, fmtKey := range []uireview.ExportFormat{
		uireview.ExportFCPXML,
		uireview.ExportPremiereXML,
		uireview.ExportEDL,
		uireview.ExportResolveCSV,
		uireview.ExportOTIO,
		uireview.ExportHTMLReport,
	} {
		it := ctxMenu.ItemByID("ctx.review.export." + string(fmtKey))
		if it == nil {
			t.Fatalf("missing export menu item for %q", fmtKey)
		}
	}
	edlItem := ctxMenu.ItemByID("ctx.review.export.edl")
	edlItem.Click(edlItem, nil)
	if gotExportFormat != "edl" {
		t.Fatalf("expected export format edl, got %q", gotExportFormat)
	}
}

func TestBuildContextMenuIncludesReviewSubmenuOnlyInStudioMode(t *testing.T) {
	deps, core, _ := setupTestMenuDeps(t)
	deps.OnToggleStudioMode = func(*player.Core) {}

	mc := New(deps)

	// App menu must never contain menu.review.
	if it := mc.BuildAppMenu().ItemByID("menu.review"); it != nil {
		t.Fatalf("app menu must not include menu.review")
	}

	// Cinema mode (default): context menu must NOT contain ctx.review.
	cinemaCtx := mc.BuildContextMenu(core)
	if it := cinemaCtx.ItemByID("ctx.review"); it != nil {
		t.Fatalf("Cinema mode context menu must not include ctx.review")
	}

	// Studio mode: a core initialized with Studio review mode includes ctx.review submenu.
	_ = deps.Config.Set(config.KeyReviewMode, review.ModeStudio)
	studioCore := deps.Manager.NewPlayerCore()
	studioCtx := mc.BuildContextMenu(studioCore)
	if it := studioCtx.ItemByID("ctx.review"); it == nil || len(it.Submenu) == 0 {
		t.Fatalf("Studio mode context menu must include ctx.review submenu")
	}
}
