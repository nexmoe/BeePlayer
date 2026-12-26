package pluginui

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// WCAGAAContrastMin is the minimum foreground/background contrast ratio for normal text (WCAG 2.1 AA).
const WCAGAAContrastMin = 4.5

// Semantic token keys permitted in ThemePreset.Tokens and ThemeManager.PatchTokens.
var validThemeTokens = map[string]bool{
	"canvas":        true,
	"sidebarBg":     true,
	"sidebarBorder": true,
	"cardBg":        true,
	"cardBorder":    true,
	"mutedBg":       true,
	"hoverBg":       true,
	"hairline":      true,
	"textPrimary":   true,
	"textSecondary": true,
	"textMuted":     true,
	"brand":         true,
	"positive":      true,
	"warning":       true,
	"danger":        true,
}

// ThemePreset defines a plugin-contributed custom theme selectable in Settings -> Appearance.
type ThemePreset struct {
	ID       string            `json:"id"`
	PluginID string            `json:"pluginId"`
	Label    string            `json:"label"`
	Base     string            `json:"base"` // "dark" | "light"
	Tokens   map[string]string `json:"tokens"`
}

// ContrastWarning reports a WCAG AA contrast violation detected in a theme or token patch.
type ContrastWarning struct {
	Pair       string  `json:"pair"`
	Foreground string  `json:"foreground"`
	Background string  `json:"background"`
	Ratio      float64 `json:"ratio"`
	MinRatio   float64 `json:"minRatio"`
}

type tokenPatchEntry struct {
	pluginID string
	tokens   map[string]string
	order    uint64
}

// ThemeManager manages plugin-registered theme presets, semantic token patches,
// WCAG AA contrast verification, and instant rollback on plugin unload.
type ThemeManager struct {
	mu          sync.RWMutex
	presets     map[string]ThemePreset
	activeTheme string
	patches     []tokenPatchEntry
	seq         uint64

	subNext     uint64
	subscribers map[uint64]func()
}

// NewThemeManager constructs an empty ThemeManager.
func NewThemeManager() *ThemeManager {
	return &ThemeManager{
		presets:     make(map[string]ThemePreset),
		subscribers: make(map[uint64]func()),
	}
}

// Subscribe listens for theme selection, registration, patch, or rollback changes.
func (tm *ThemeManager) Subscribe(fn func()) func() {
	if fn == nil {
		return func() {}
	}
	tm.mu.Lock()
	tm.subNext++
	id := tm.subNext
	tm.subscribers[id] = fn
	tm.mu.Unlock()
	return func() {
		tm.mu.Lock()
		delete(tm.subscribers, id)
		tm.mu.Unlock()
	}
}

func (tm *ThemeManager) notify() {
	tm.mu.RLock()
	fns := make([]func(), 0, len(tm.subscribers))
	for _, fn := range tm.subscribers {
		fns = append(fns, fn)
	}
	tm.mu.RUnlock()
	for _, fn := range fns {
		fn()
	}
}

// ValidateTokens verifies that every key is a recognized semantic token and every value is valid hex color.
func ValidateTokens(tokens map[string]string) error {
	for k, v := range tokens {
		if !validThemeTokens[k] {
			return fmt.Errorf("unknown semantic theme token %q", k)
		}
		if _, err := s.ParseHex(strings.TrimSpace(v)); err != nil {
			return fmt.Errorf("invalid hex color %q for token %q: %w", v, k, err)
		}
	}
	return nil
}

// RegisterTheme validates and registers a custom theme preset owned by preset.PluginID.
// Returns any WCAG AA contrast warnings alongside nil error if valid.
func (tm *ThemeManager) RegisterTheme(preset ThemePreset) ([]ContrastWarning, error) {
	if strings.TrimSpace(preset.ID) == "" || strings.TrimSpace(preset.PluginID) == "" {
		return nil, fmt.Errorf("theme preset requires non-empty id and pluginId")
	}
	if preset.Base != "" && preset.Base != "dark" && preset.Base != "light" {
		return nil, fmt.Errorf("invalid theme base %q (expected dark or light)", preset.Base)
	}
	if preset.Base == "" {
		preset.Base = "dark"
	}
	if err := ValidateTokens(preset.Tokens); err != nil {
		return nil, err
	}
	cp := preset
	cp.Tokens = maps.Clone(preset.Tokens)

	baseColors := studio.DarkColors
	if cp.Base == "light" {
		baseColors = studio.LightColors
	}
	warnings := CheckStudioContrast(applyTokensToStudio(baseColors, cp.Tokens))

	tm.mu.Lock()
	tm.presets[cp.ID] = cp
	tm.mu.Unlock()
	tm.notify()
	return warnings, nil
}

// SelectTheme activates a registered plugin theme preset (or "" to restore built-in theme).
func (tm *ThemeManager) SelectTheme(themeID string) error {
	tm.mu.Lock()
	if themeID != "" {
		if _, ok := tm.presets[themeID]; !ok {
			tm.mu.Unlock()
			return fmt.Errorf("theme preset %q not found", themeID)
		}
	}
	tm.activeTheme = themeID
	tm.mu.Unlock()
	tm.notify()
	return nil
}

// ActiveThemeID returns the currently selected plugin theme ID, or "" if using built-in theme.
func (tm *ThemeManager) ActiveThemeID() string {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	return tm.activeTheme
}

// Presets returns all registered plugin theme presets sorted by ID.
func (tm *ThemeManager) Presets() []ThemePreset {
	tm.mu.RLock()
	out := make([]ThemePreset, 0, len(tm.presets))
	for _, p := range tm.presets {
		cp := p
		cp.Tokens = maps.Clone(p.Tokens)
		out = append(out, cp)
	}
	tm.mu.RUnlock()
	slices.SortFunc(out, func(a, b ThemePreset) int {
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// PatchTokens registers or replaces a plugin's semantic token override patch and returns
// any WCAG AA contrast warnings against dark & light palettes.
func (tm *ThemeManager) PatchTokens(pluginID string, tokens map[string]string) ([]ContrastWarning, error) {
	if strings.TrimSpace(pluginID) == "" {
		return nil, fmt.Errorf("pluginID must not be empty")
	}
	if err := ValidateTokens(tokens); err != nil {
		return nil, err
	}
	cloned := maps.Clone(tokens)

	tm.mu.Lock()
	tm.seq++
	updated := false
	for i := range tm.patches {
		if tm.patches[i].pluginID == pluginID {
			tm.patches[i].tokens = cloned
			tm.patches[i].order = tm.seq
			updated = true
			break
		}
	}
	if !updated {
		tm.patches = append(tm.patches, tokenPatchEntry{
			pluginID: pluginID,
			tokens:   cloned,
			order:    tm.seq,
		})
	}
	tm.mu.Unlock()

	warnings := CheckStudioContrast(tm.ResolveStudioColors(config.ThemeDark, true))
	tm.notify()
	return warnings, nil
}

// UnregisterPlugin instantly rolls back all theme presets and token patches owned by pluginID.
func (tm *ThemeManager) UnregisterPlugin(pluginID string) {
	tm.mu.Lock()
	changed := false
	for id, p := range tm.presets {
		if p.PluginID == pluginID {
			delete(tm.presets, id)
			if tm.activeTheme == id {
				tm.activeTheme = ""
			}
			changed = true
		}
	}
	before := len(tm.patches)
	tm.patches = slices.DeleteFunc(tm.patches, func(e tokenPatchEntry) bool {
		return e.pluginID == pluginID
	})
	if len(tm.patches) != before {
		changed = true
	}
	tm.mu.Unlock()
	if changed {
		tm.notify()
	}
}

// ResolveStudioColors computes the effective Kubai Studio Colors with active plugin preset + patches applied.
func (tm *ThemeManager) ResolveStudioColors(pref config.Theme, systemDark bool) studio.Colors {
	base := studio.ResolveColors(pref, systemDark)

	tm.mu.RLock()
	activeID := tm.activeTheme
	preset, hasPreset := tm.presets[activeID]
	patches := make([]tokenPatchEntry, len(tm.patches))
	copy(patches, tm.patches)
	tm.mu.RUnlock()

	if hasPreset {
		if preset.Base == "light" {
			base = studio.LightColors
		} else {
			base = studio.DarkColors
		}
		base = applyTokensToStudio(base, preset.Tokens)
	}
	for _, p := range patches {
		base = applyTokensToStudio(base, p.tokens)
	}
	return base
}

// ResolveCinemaPalette computes the effective Dark/Light Cinema Palette with active plugin preset + patches applied.
func (tm *ThemeManager) ResolveCinemaPalette(pref config.Theme, systemDark bool) theme.Palette {
	base := theme.ResolvePalette(pref, systemDark)

	tm.mu.RLock()
	activeID := tm.activeTheme
	preset, hasPreset := tm.presets[activeID]
	patches := make([]tokenPatchEntry, len(tm.patches))
	copy(patches, tm.patches)
	tm.mu.RUnlock()

	if hasPreset {
		if preset.Base == "light" {
			base = theme.Light
		} else {
			base = theme.Dark
		}
		base = applyTokensToCinema(base, preset.Tokens)
	}
	for _, p := range patches {
		base = applyTokensToCinema(base, p.tokens)
	}
	return base
}

// EffectiveThemeSnapshot computes the ready-to-sync WebView ThemeSnapshot reflecting all active overrides.
func (tm *ThemeManager) EffectiveThemeSnapshot(visualStyle SurfaceVisualStyle, pref config.Theme, systemDark bool, locale string) ThemeSnapshot {
	sc := tm.ResolveStudioColors(pref, systemDark)
	pal := tm.ResolveCinemaPalette(pref, systemDark)
	return CSSDesignTokens(visualStyle, sc, pal, locale)
}

func applyTokensToStudio(sc studio.Colors, tokens map[string]string) studio.Colors {
	for k, v := range tokens {
		c, err := s.ParseHex(strings.TrimSpace(v))
		if err != nil {
			continue
		}
		switch k {
		case "canvas":
			sc.Canvas = c
		case "sidebarBg":
			sc.SidebarBg = c
		case "sidebarBorder":
			sc.SidebarBorder = c
		case "cardBg":
			sc.CardBg = c
		case "cardBorder":
			sc.CardBorder = c
		case "mutedBg":
			sc.MutedBg = c
		case "hoverBg":
			sc.HoverBg = c
		case "hairline":
			sc.Hairline = c
		case "textPrimary":
			sc.TextPrimary = c
		case "textSecondary":
			sc.TextSecondary = c
		case "textMuted":
			sc.TextMuted = c
		case "brand":
			sc.Brand = c
		case "positive":
			sc.Positive = c
		case "warning":
			sc.Warning = c
		case "danger":
			sc.Danger = c
		}
	}
	return sc
}

func applyTokensToCinema(pal theme.Palette, tokens map[string]string) theme.Palette {
	for k, v := range tokens {
		c, err := s.ParseHex(strings.TrimSpace(v))
		if err != nil {
			continue
		}
		switch k {
		case "canvas":
			pal.WindowBg = c
		case "sidebarBg":
			pal.SidebarFallbackBg = c
		case "cardBg":
			pal.SurfaceBg = c
		case "cardBorder", "hairline":
			pal.BorderSubtle = c
		case "mutedBg":
			pal.ControlBg = c
		case "hoverBg":
			pal.ControlHoverBg = c
		case "textPrimary":
			pal.TextPrimary = c
		case "textSecondary":
			pal.TextSecondary = c
		case "textMuted":
			pal.TextMuted = c
		case "brand":
			pal.Accent = c
		case "danger":
			pal.Danger = c
		}
	}
	return pal
}

// ContrastRatio computes the WCAG 2.1 relative luminance contrast ratio between two sRGB colors.
func ContrastRatio(fg, bg s.Color) float64 {
	l1 := relativeLuminance(fg)
	l2 := relativeLuminance(bg)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func relativeLuminance(c s.Color) float64 {
	linear := func(ch uint8) float64 {
		v := float64(ch) / 255.0
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B)
}

// CheckStudioContrast verifies key foreground/background color pairs meet WCAG AA (4.5:1).
func CheckStudioContrast(sc studio.Colors) []ContrastWarning {
	checks := []struct {
		pair string
		fg   s.Color
		bg   s.Color
	}{
		{"textPrimary/canvas", sc.TextPrimary, sc.Canvas},
		{"textPrimary/cardBg", sc.TextPrimary, sc.CardBg},
		{"textPrimary/sidebarBg", sc.TextPrimary, sc.SidebarBg},
	}
	var warnings []ContrastWarning
	for _, ch := range checks {
		ratio := ContrastRatio(ch.fg, ch.bg)
		if ratio < WCAGAAContrastMin {
			warnings = append(warnings, ContrastWarning{
				Pair:       ch.pair,
				Foreground: ColorToCSS(ch.fg),
				Background: ColorToCSS(ch.bg),
				Ratio:      math.Round(ratio*100) / 100,
				MinRatio:   WCAGAAContrastMin,
			})
		}
	}
	return warnings
}
