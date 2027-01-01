package settings

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/color"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
)

func TestReviewSettings(t *testing.T) {
	t.Run("user can find every Studio preference and reopen their saved defaults", func(t *testing.T) {
		// Given a clean store and the same page shown by the desktop app.
		file := filepath.Join(t.TempDir(), "preferences.json")
		cfg, err := config.OpenStore(file)
		if err != nil {
			t.Fatal(err)
		}
		plugins, err := plugin.DiscoverManager(t.TempDir(), plugin.InstanceOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sourceplugin.Store().InstallBundled(t.Context(), plugin.StudioID, plugins); err != nil {
			t.Fatal(err)
		}
		w := New(SettingsDeps{Config: cfg, Plugins: plugins})
		_, pages, _ := w.ensurePagesLocale()
		page := pages[PageReview]
		if page == nil || page.Group != pluginSettingsGroup(i18n.Locale()) {
			t.Fatal("Studio page should be under Plugin Settings")
		}
		entries := NewSearchIndex([]*Page{page}).Entries()
		indexed := map[config.Key]string{}
		for _, e := range entries {
			if e.PageID != "review" || e.Title == "" || strings.HasPrefix(e.Title, "review.") || indexed[e.PrefKey] != "" {
				t.Fatalf("invalid or duplicate Studio control: %+v", e)
			}
			indexed[e.PrefKey] = e.Title
		}
		for k := range config.Defaults() {
			if strings.HasPrefix(string(k), "review") && indexed[k] == "" {
				t.Errorf("missing %s", k)
			}
		}
		if hits := w.Search("reviewMode"); len(hits) != 1 || hits[0].PageID != PageReview {
			t.Fatalf("duplicate or missing review page: %v", hits)
		}
		// Refreshing installed extensions rebuilds the settings index.
		w.Plugins().RefreshInstalled()
		if hits := w.Search("reviewMode"); len(hits) != 1 || hits[0].PageID != PageReview {
			t.Fatalf("Studio page lost on refresh: %v", hits)
		}
		w.SelectPage(PageReview)
		tt := ui.NewTester(w.View(), 1120, 2400)
		defer tt.Close()
		tt.Frame()
		for key, label := range indexed {
			if _, found := tt.Find(label); !found {
				t.Errorf("missing rendered control for %s (%s)", key, label)
			}
			if _, found := tt.Find("Row Icon " + label); found {
				t.Errorf("plugin settings item %q must not render a row icon", label)
			}
		}
		// When changing each type of preference through the rendered controls.
		click := func(label string) {
			t.Helper()
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		selectValue := func(key config.Key, value string) {
			t.Helper()
			click(indexed[key])
			click(value)
		}
		selectValue(config.KeyReviewMode, i18n.T("review.mode.studio"))
		click(indexed[config.KeyReviewAutoSuggestStudio])
		selectValue(config.KeyReviewTimecodeDisplay, i18n.T("review.timecode.frames"))
		selectValue(config.KeyReviewColorPreset, i18n.T("review.color.displayP3"))
		selectValue(config.KeyReviewColorRange, i18n.T("review.color.rangeFull"))
		click(indexed[config.KeyReviewAutoMatchLUT])
		click(i18n.T("review.settings.addLUTDir"))
		dir := "/Media/Looks, 2026"
		path := dir + "/Neutral.cube"
		for _, field := range []struct {
			key   config.Key
			value string
		}{
			{config.KeyReviewLUTDirs, dir}, {config.KeyReviewFavoriteLUTs, path},
		} {
			click(indexed[field.key])
			tt.Type(field.value)
			tt.Frame()
		}
		click(indexed[config.KeyReviewAutoMatchRules])
		tt.Frame()
		click(indexed[config.KeyReviewAutoMatchRules] + " Input")
		tt.Type(path)
		tt.Frame()
		click(i18n.T("common.close"))
		tt.Frame()
		selectValue(config.KeyReviewGuideAspect, "9:16")
		selectValue(config.KeyReviewGuideDimming, "75%")
		for _, key := range []config.Key{config.KeyReviewGuideSafeAction, config.KeyReviewGuideSafeTitle, config.KeyReviewGuideThirds, config.KeyReviewGuideCrosshair, config.KeyReviewSidecarAutoSave} {
			click(indexed[key])
		}
		selectValue(config.KeyReviewScopesLayout, i18n.T("review.scopes.canvas"))
		selectValue(config.KeyReviewScopesTap, i18n.T("review.scopes.postLUT"))
		selectValue(config.KeyReviewScopesScale, i18n.T("review.scopes.ire"))
		click(i18n.T("review.scopes.waveform"))
		click(i18n.T("review.scopes.histogram"))
		click(i18n.T("review.scopes.histogram"))
		click(i18n.T("review.scopes.vectorscope"))
		// Then typed preferences, ordered scopes and exact paths survive restarting.
		saved, err := config.OpenStore(file)
		if err != nil {
			t.Fatal(err)
		}
		if saved.ReviewMode() != review.ModeStudio || saved.Bool(config.KeyReviewAutoSuggestStudio) || saved.ReviewTimecodeDisplay() != config.TimecodeFrames {
			t.Fatal("workspace changes did not persist")
		}
		if saved.ReviewColorPreset() != color.PresetDisplayP3 || saved.ReviewColorRange() != color.RangeFull || saved.Bool(config.KeyReviewAutoMatchLUT) {
			t.Fatal("color defaults did not persist")
		}
		if !slices.Equal(saved.ReviewLUTDirs(), []string{dir}) || !slices.Equal(saved.ReviewFavoriteLUTs(), []string{path}) || saved.ReviewAutoMatchRules()[lut.SLog3] != path {
			t.Fatal(saved.ReviewLUTDirs(), saved.ReviewFavoriteLUTs(), saved.ReviewAutoMatchRules())
		}
		if g := saved.ReviewGuides(); g.Aspect != "9:16" || g.Dimming != .75 || !g.SafeAction || !g.SafeTitle || !g.Thirds || !g.Crosshair || !saved.Bool(config.KeyReviewSidecarAutoSave) {
			t.Fatal(g)
		}
		if sc := saved.ReviewScopes(); sc.Layout != "canvas" || sc.Tap != "post-lut" || sc.Scale != "ire" || !slices.Equal(sc.Composite, []string{"waveform", "vectorscope"}) {
			t.Fatal(sc)
		}
	})
}
