package config

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/color"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
)

func TestReviewPreferences(t *testing.T) {
	t.Run("user opens an existing library without activating Studio", func(t *testing.T) {
		// Given no review overrides.
		cfg, err := OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		// When the player reads its workspace and preview settings.
		g, scopes := cfg.ReviewGuides(), cfg.ReviewScopes()
		// Then Cinema remains active, with no overlays or sidecar writes.
		if cfg.ReviewMode() != review.ModeCinema || !cfg.Bool(KeyReviewAutoSuggestStudio) ||
			cfg.ReviewColorPreset() != color.PresetRec709Gamma24 || cfg.ReviewColorRange() != color.RangeAuto ||
			cfg.ReviewTimecodeDisplay() != TimecodeSource || !cfg.Bool(KeyReviewAutoMatchLUT) ||
			cfg.Bool(KeyReviewSidecarAutoSave) || cfg.Bool(KeyHdrScopesEnabled) ||
			g != (ReviewGuides{Aspect: "none", Dimming: .5}) ||
			scopes.Layout != "corner" || scopes.Tap != "pre-lut" || scopes.Scale != "nits" || len(scopes.Composite) != 0 {
			t.Fatalf("unexpected review defaults: %+v %+v", g, scopes)
		}
	})
	t.Run("user reopens a Studio project with LUT bindings and ordered panels", func(t *testing.T) {
		// Given paths containing separators and two selected panels.
		file := filepath.Join(t.TempDir(), "preferences.json")
		cfg, err := OpenStore(file)
		if err != nil {
			t.Fatal(err)
		}
		path := "looks/a,b:709.cube"
		for k, v := range map[Key]any{
			KeyReviewMode: review.ModeStudio, KeyReviewLUTDirs: []string{"looks"}, KeyReviewFavoriteLUTs: []string{path},
			KeyReviewAutoMatchRules: map[lut.LogProfile]string{lut.SLog3: path},
			KeyReviewGuideAspect:    "9:16", KeyReviewGuideDimming: 0.75, KeyReviewGuideThirds: true,
			KeyReviewScopesComposite: []string{"parade", "waveform"}, KeyReviewScopesTap: "post-lut",
			KeyReviewScopesLayout: "canvas", KeyReviewScopesScale: "ire", KeyReviewTimecodeDisplay: TimecodeFrames,
		} {
			if err := cfg.Set(k, v); err != nil {
				t.Fatal(err)
			}
		}
		// When preferences are read back and a caller edits its copy.
		cfg, err = OpenStore(file)
		if err != nil {
			t.Fatal(err)
		}
		cfg.ReviewAutoMatchRules()[lut.SLog3] = "other"
		g, scopes := cfg.ReviewGuides(), cfg.ReviewScopes()
		// Then order, exact filenames and typed settings survive.
		if cfg.ReviewMode() != review.ModeStudio || cfg.ReviewTimecodeDisplay() != TimecodeFrames ||
			!slices.Equal(cfg.ReviewLUTDirs(), []string{"looks"}) || !slices.Equal(cfg.ReviewFavoriteLUTs(), []string{path}) ||
			cfg.ReviewAutoMatchRules()[lut.SLog3] != path || !g.Thirds || g.Aspect != "9:16" || g.Dimming != .75 ||
			scopes.Layout != "canvas" || scopes.Tap != "post-lut" || scopes.Scale != "ire" ||
			!slices.Equal(scopes.Composite, []string{"parade", "waveform"}) {
			t.Fatalf("lost settings: %+v %+v", g, scopes)
		}
	})
	t.Run("user can open preferences with invalid saved choices", func(t *testing.T) {
		// Given preferences from an incompatible build.
		cfg, err := OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []Key{KeyReviewColorPreset, KeyReviewMode, KeyReviewColorRange, KeyReviewGuideAspect, KeyReviewTimecodeDisplay, KeyReviewGuideDimming, KeyReviewScopesScale, KeyReviewScopesTap, KeyReviewScopesLayout, KeyReviewAutoMatchRules} {
			if err := cfg.Set(k, "unsupported"); err != nil {
				t.Fatal(err)
			}
		}
		// When reading them in a new player.
		g, scopes := cfg.ReviewGuides(), cfg.ReviewScopes()
		// Then unknown settings fall back without rewriting the file.
		if cfg.ReviewMode() != review.ModeCinema || cfg.ReviewColorPreset() != color.PresetRec709Gamma24 ||
			cfg.ReviewColorRange() != color.RangeAuto || g.Aspect != "none" || g.Dimming != .5 ||
			cfg.ReviewTimecodeDisplay() != TimecodeSource || scopes.Layout != "corner" || scopes.Tap != "pre-lut" ||
			scopes.Scale != "nits" || len(cfg.ReviewAutoMatchRules()) != 0 || cfg.String(KeyReviewMode) != "unsupported" {
			t.Fatalf("bad fallback: %+v %+v", g, scopes)
		}
	})
}
