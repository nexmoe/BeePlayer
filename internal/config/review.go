package config

import (
	"slices"

	"github.com/nexmoe/BeePlayer/internal/review"
	"github.com/nexmoe/BeePlayer/internal/review/color"
	"github.com/nexmoe/BeePlayer/internal/review/lut"
)

// TimecodeDisplay selects the Studio HUD clock.
type TimecodeDisplay string

const (
	TimecodeSource  TimecodeDisplay = "source"
	TimecodeElapsed TimecodeDisplay = "elapsed"
	TimecodeFrames  TimecodeDisplay = "frames"
)

type ReviewGuides struct {
	Aspect                                   string
	Dimming                                  float64
	SafeAction, SafeTitle, Thirds, Crosshair bool
}

// ReviewScopes stores ordered panel names independently of the shader ABI.
type ReviewScopes struct {
	Layout, Tap, Scale string
	Composite          []string
}

// Unknown or malformed overrides should not leak into rendering controls.
func reviewChoice[T comparable](s *Store, key Key, allowed ...T) T {
	v := readValue[T](s, key)
	if slices.Contains(allowed, v) {
		return v
	}
	return readValue[T](nil, key)
}

func (s *Store) ReviewMode() review.WorkspaceMode {
	return reviewChoice(s, KeyReviewMode, review.ModeCinema, review.ModeStudio)
}

func (s *Store) ReviewColorPreset() color.Preset {
	return reviewChoice(s, KeyReviewColorPreset, color.PresetRec709Gamma24, color.PresetRec709Gamma22,
		color.PresetAppleQuickTime196, color.PresetDisplayP3, color.PresetNativeHDR)
}

func (s *Store) ReviewColorRange() color.RangeOverride {
	return reviewChoice(s, KeyReviewColorRange, color.RangeAuto, color.RangeFull, color.RangeLimited)
}

func (s *Store) ReviewTimecodeDisplay() TimecodeDisplay {
	return reviewChoice(s, KeyReviewTimecodeDisplay, TimecodeSource, TimecodeElapsed, TimecodeFrames)
}

func (s *Store) ReviewGuides() ReviewGuides {
	return ReviewGuides{
		Aspect:     reviewChoice(s, KeyReviewGuideAspect, "none", "2.39:1", "2.00:1", "1.85:1", "16:9", "4:3", "1:1", "9:16"),
		Dimming:    reviewChoice(s, KeyReviewGuideDimming, .25, .5, .75, 1.0),
		SafeAction: s.Bool(KeyReviewGuideSafeAction),
		SafeTitle:  s.Bool(KeyReviewGuideSafeTitle),
		Thirds:     s.Bool(KeyReviewGuideThirds),
		Crosshair:  s.Bool(KeyReviewGuideCrosshair),
	}
}

func (s *Store) ReviewScopes() ReviewScopes {
	return ReviewScopes{
		Layout:    reviewChoice(s, KeyReviewScopesLayout, "corner", "canvas"),
		Tap:       reviewChoice(s, KeyReviewScopesTap, "pre-lut", "post-lut"),
		Scale:     reviewChoice(s, KeyReviewScopesScale, "nits", "ire"),
		Composite: s.Strings(KeyReviewScopesComposite),
	}
}

func (s *Store) ReviewLUTDirs() []string      { return s.Strings(KeyReviewLUTDirs) }
func (s *Store) ReviewFavoriteLUTs() []string { return s.Strings(KeyReviewFavoriteLUTs) }

func (s *Store) ReviewAutoMatchRules() map[lut.LogProfile]string {
	var rules map[lut.LogProfile]string
	if s.JSON(KeyReviewAutoMatchRules, &rules) != nil || rules == nil {
		return map[lut.LogProfile]string{}
	}
	return rules
}
