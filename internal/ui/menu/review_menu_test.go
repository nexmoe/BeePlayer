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

func TestBuildAppMenuStudioReviewSubmenuAndCallbacks(t *testing.T) {
	deps, core, _ := setupTestMenuDeps(t)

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
	deps.OnToggleStudioMode = func(c *player.Core) { toggledStudio = c == core }
	deps.OnOpenStudioWorkbench = func() { openedWorkbench = true }
	deps.OnSetReviewColorPreset = func(c *player.Core, p string) {
		if c == core {
			gotPreset = p
		}
	}
	deps.OnLoadReviewLUT = func(c *player.Core) { loadedLUT = c == core }
	deps.OnToggleReviewLUTBypass = func(c *player.Core) { toggledBypass = c == core }
	deps.OnSetReviewGuide = func(c *player.Core, a string) {
		if c == core {
			gotGuide = a
		}
	}
	deps.OnToggleReviewScopes = func(c *player.Core) { toggledScopes = c == core }
	deps.OnToggleReviewAudioMeters = func(c *player.Core) { toggledMeters = c == core }
	deps.OnOpenCompareFile = func(c *player.Core) { openedCompare = c == core }
	deps.OnExportReviewNLE = func(c *player.Core, f string) {
		if c == core {
			gotExportFormat = f
		}
	}

	_ = deps.Config.Set(config.KeyReviewMode, review.ModeStudio)
	_ = deps.Config.Set(config.KeyReviewColorPreset, color.PresetDisplayP3)
	_ = deps.Config.Set(config.KeyReviewGuideAspect, "9:16")
	_ = deps.Config.Set(config.KeyHdrScopesEnabled, true)

	mc := New(deps)
	appMenu := mc.BuildAppMenu()

	revTop := appMenu.ItemByID("menu.review")
	if revTop == nil || len(revTop.Submenu) == 0 {
		t.Fatalf("expected menu.review submenu in app menu")
	}

	toggle := appMenu.ItemByID("review.toggleStudioMode")
	if toggle == nil || toggle.Accelerator != "CmdOrCtrl+Shift+P" || !toggle.IsChecked() {
		t.Fatalf("unexpected review.toggleStudioMode item: %+v", toggle)
	}
	toggle.Click(toggle, nil)
	if !toggledStudio {
		t.Fatalf("expected OnToggleStudioMode callback to fire")
	}

	wb := appMenu.ItemByID("review.openWorkbench")
	if wb == nil {
		t.Fatalf("missing review.openWorkbench")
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
		it := appMenu.ItemByID("review.colorPreset." + string(preset))
		if it == nil || it.Type != mygo.MenuItemRadio {
			t.Fatalf("missing radio item for color preset %q", preset)
		}
		if preset == color.PresetDisplayP3 && !it.IsChecked() {
			t.Errorf("expected Display P3 preset checked")
		}
	}
	qtItem := appMenu.ItemByID("review.colorPreset." + string(color.PresetAppleQuickTime196))
	qtItem.Click(qtItem, nil)
	if gotPreset != string(color.PresetAppleQuickTime196) {
		t.Fatalf("expected preset %q, got %q", color.PresetAppleQuickTime196, gotPreset)
	}

	loadLUT := appMenu.ItemByID("review.loadLUT")
	loadLUT.Click(loadLUT, nil)
	if !loadedLUT {
		t.Fatalf("expected OnLoadReviewLUT callback to fire")
	}

	bypassLUT := appMenu.ItemByID("review.bypassLUT")
	bypassLUT.Click(bypassLUT, nil)
	if !toggledBypass {
		t.Fatalf("expected OnToggleReviewLUTBypass callback to fire")
	}

	// Verify all 8 aspect guides exist and 9:16 is checked.
	for _, aspect := range uireview.AllGuideAspects {
		it := appMenu.ItemByID("review.guide." + string(aspect))
		if it == nil || it.Type != mygo.MenuItemRadio {
			t.Fatalf("missing guide item %q", aspect)
		}
		if aspect == uireview.GuideAspect916 && !it.IsChecked() {
			t.Errorf("expected 9:16 guide checked")
		}
	}
	g239 := appMenu.ItemByID("review.guide.2.39:1")
	g239.Click(g239, nil)
	if gotGuide != "2.39:1" {
		t.Fatalf("expected guide 2.39:1, got %q", gotGuide)
	}

	compareItem := appMenu.ItemByID("review.compareFile")
	compareItem.Click(compareItem, nil)
	if !openedCompare {
		t.Fatalf("expected OnOpenCompareFile callback to fire")
	}

	scopesItem := appMenu.ItemByID("review.toggleScopes")
	if scopesItem == nil || !scopesItem.IsChecked() {
		t.Fatalf("expected review.toggleScopes checked when hdrScopesEnabled=true")
	}
	scopesItem.Click(scopesItem, nil)
	if !toggledScopes {
		t.Fatalf("expected OnToggleReviewScopes callback to fire")
	}

	metersItem := appMenu.ItemByID("review.toggleAudioMeters")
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
		it := appMenu.ItemByID("review.export." + string(fmtKey))
		if it == nil {
			t.Fatalf("missing export menu item for %q", fmtKey)
		}
	}
	edlItem := appMenu.ItemByID("review.export.edl")
	edlItem.Click(edlItem, nil)
	if gotExportFormat != "edl" {
		t.Fatalf("expected export format edl, got %q", gotExportFormat)
	}
}

func TestBuildContextMenuIncludesReviewSubmenuOnlyInStudioMode(t *testing.T) {
	deps, core, _ := setupTestMenuDeps(t)
	deps.OnToggleStudioMode = func(*player.Core) {}

	mc := New(deps)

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
