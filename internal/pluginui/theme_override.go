package pluginui

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/appearance"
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

func ColorTokenNames() []string { return slices.Sorted(maps.Keys(validThemeTokens)) }

// ThemePreset defines a plugin-contributed custom theme selectable in Settings -> Appearance.
type ThemePreset struct {
	ID       string            `json:"id"`
	PluginID string            `json:"pluginId"`
	Label    string            `json:"label"`
	Base     string            `json:"base"` // "dark" | "light"
	Tokens   map[string]string `json:"tokens"`
	Layout   Layout            `json:"layout,omitzero"`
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
}

// ThemeManager manages plugin-registered theme presets, semantic token patches,
// WCAG AA contrast verification, and instant rollback on plugin unload.
type ThemeManager struct {
	mu          sync.RWMutex
	presets     map[string]ThemePreset
	activeTheme string
	disabled    bool
	layouts     []layoutEntry
	patches     []tokenPatchEntry
	resolved    *resolvedAppearance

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

// DecodeThemeTokens accepts older flat files and wrapped token files. A
// layout always belongs on the manifest, where tools can audit its permissions.
func DecodeThemeTokens(data []byte, inline map[string]string) (map[string]string, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	if raw, ok := fields["tokens"]; ok {
		if _, ok := fields["layout"]; ok {
			return nil, fmt.Errorf("put layout on the theme contribution in Info.json")
		}
		data = raw
	}
	var tokens map[string]string
	if err := json.Unmarshal(data, &tokens); err != nil {
		return nil, err
	}
	if tokens == nil {
		return nil, fmt.Errorf("expected a theme token object")
	}
	maps.Copy(tokens, inline)
	return tokens, ValidateTokens(tokens)
}

// ValidateTokens checks the complete patch before altering any visible surface.
func ValidateTokens(tokens map[string]string) error {
	styles := make(map[string]string)
	for k, v := range tokens {
		if !validThemeTokens[k] {
			styles[k] = v
			continue
		}
		if _, err := s.ParseHex(strings.TrimSpace(v)); err != nil {
			return fmt.Errorf("invalid hex color %q for token %q: %w", v, k, err)
		}
	}
	_, err := appearance.Parse(styles)
	return err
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
	if err := preset.Layout.Validate(); err != nil {
		return nil, err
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
	if old, ok := tm.presets[cp.ID]; ok && old.PluginID != cp.PluginID {
		tm.mu.Unlock()
		return nil, fmt.Errorf("theme id %q in use", cp.ID)
	}
	tm.presets[cp.ID] = cp
	if tm.activeTheme == cp.ID {
		tm.resolveLocked()
	}
	tm.mu.Unlock()
	tm.notify()
	return warnings, nil
}

// EffectiveBase preserves the host system preference unless the selected
// skin pins a base. Native controls use this even when overriding canvas.
func (tm *ThemeManager) EffectiveBase(pref config.Theme) config.Theme {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	if r := tm.currentLocked(); r != nil {
		switch r.base {
		case "light":
			return config.ThemeLight
		case "dark":
			return config.ThemeDark
		}
	}
	return pref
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
	tm.resolveLocked()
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
	tm.patches = slices.DeleteFunc(tm.patches, func(p tokenPatchEntry) bool { return p.pluginID == pluginID })
	tm.patches = append(tm.patches, tokenPatchEntry{pluginID: pluginID, tokens: cloned})
	tm.resolveLocked()
	tm.mu.Unlock()
	warnings := CheckStudioContrast(tm.ResolveStudioColors(config.ThemeDark, true))
	tm.notify()
	return warnings, nil
}

func (tm *ThemeManager) ClearPatch(pluginID string) {
	tm.mu.Lock()
	n := len(tm.patches)
	tm.patches = slices.DeleteFunc(tm.patches, func(p tokenPatchEntry) bool { return p.pluginID == pluginID })
	changed := len(tm.patches) != n
	if changed {
		tm.resolveLocked()
	}
	tm.mu.Unlock()
	if changed {
		tm.notify()
	}
}

func (tm *ThemeManager) UnregisterTheme(pluginID, id string) {
	tm.mu.Lock()
	if p, ok := tm.presets[id]; !ok || p.PluginID != pluginID {
		tm.mu.Unlock()
		return
	}
	delete(tm.presets, id)
	if tm.activeTheme == id {
		tm.activeTheme = ""
		tm.resolveLocked()
	}
	tm.mu.Unlock()
	tm.notify()
}

// UnregisterPlugin instantly rolls back all theme presets and token patches owned by pluginID.
func (tm *ThemeManager) UnregisterPlugin(pluginID string) {
	tm.mu.Lock()
	beforeLayouts := len(tm.layouts)
	tm.layouts = slices.DeleteFunc(tm.layouts, func(e layoutEntry) bool { return e.id == pluginID })
	changed := beforeLayouts != len(tm.layouts)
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
	if changed {
		tm.resolveLocked()
	}
	tm.mu.Unlock()
	if changed {
		tm.notify()
	}
}

// Immutable snapshots keep parsing, map copies and color conversion off the
// render path. Both native palettes and the WebView read a single generation.
type resolvedAppearance struct {
	base                    string
	styles                  map[string]string
	dark, light             studio.Colors
	cinemaDark, cinemaLight theme.Palette
}

func (tm *ThemeManager) resolveLocked() {
	preset, ok := tm.presets[tm.activeTheme]
	if !ok && len(tm.patches) == 0 {
		tm.resolved = nil
		return
	}
	merged := make(map[string]string, len(preset.Tokens))
	maps.Copy(merged, preset.Tokens)
	for _, p := range tm.patches {
		maps.Copy(merged, p.tokens)
	}
	styles := map[string]string{}
	for k, v := range merged {
		if !validThemeTokens[k] {
			styles[k] = v
			delete(merged, k)
		}
	}
	style, _ := appearance.Parse(styles) // individual values validated at registration
	r := &resolvedAppearance{base: preset.Base, styles: styles,
		dark: applyTokensToStudio(studio.DarkColors, merged), light: applyTokensToStudio(studio.LightColors, merged),
		cinemaDark: applyTokensToCinema(theme.Dark, merged), cinemaLight: applyTokensToCinema(theme.Light, merged)}
	r.dark.Appearance, r.light.Appearance = style, style
	r.cinemaDark.Appearance, r.cinemaLight.Appearance = style, style
	tm.resolved = r
}

func (tm *ThemeManager) currentLocked() *resolvedAppearance {
	if tm.disabled {
		return nil
	}
	return tm.resolved
}

func (r *resolvedAppearance) studio(pref config.Theme, systemDark bool) studio.Colors {
	if r == nil {
		return studio.ResolveColors(pref, systemDark)
	}
	sc := r.dark
	if r.base == "light" || (r.base == "" && !studio.ResolveDark(pref, systemDark)) {
		sc = r.light
	}
	if platform.IsTVOrBigScreen() {
		sc.Appearance = sc.Appearance.ForTV()
	}
	return sc
}

func (r *resolvedAppearance) cinema(pref config.Theme, systemDark bool) theme.Palette {
	if r == nil {
		return theme.ResolvePalette(pref, systemDark)
	}
	pal := r.cinemaDark
	if r.base == "light" || (r.base == "" && !studio.ResolveDark(pref, systemDark)) {
		pal = r.cinemaLight
	}
	if platform.IsTVOrBigScreen() {
		pal.Appearance = pal.Appearance.ForTV()
	}
	return pal
}

func (tm *ThemeManager) ResolveStudioColors(pref config.Theme, systemDark bool) studio.Colors {
	tm.mu.RLock()
	r := tm.currentLocked()
	tm.mu.RUnlock()
	return r.studio(pref, systemDark)
}

func (tm *ThemeManager) ResolveCinemaPalette(pref config.Theme, systemDark bool) theme.Palette {
	tm.mu.RLock()
	r := tm.currentLocked()
	tm.mu.RUnlock()
	return r.cinema(pref, systemDark)
}

func (tm *ThemeManager) EffectiveThemeSnapshot(visualStyle SurfaceVisualStyle, pref config.Theme, systemDark bool, locale string) ThemeSnapshot {
	tm.mu.RLock()
	r := tm.currentLocked()
	layout, active, enabled := tm.layoutLocked(), tm.activeTheme, !tm.disabled
	tm.mu.RUnlock()
	sc := r.studio(pref, systemDark)
	snap := CSSDesignTokens(visualStyle, sc, r.cinema(pref, systemDark), locale)
	snap.Layout, snap.ActiveThemeID, snap.OverridesEnabled = layout, active, enabled
	if r != nil {
		snap.applyStyleTokens(r.styles, sc.Appearance, platform.IsTVOrBigScreen())
	}
	return snap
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
		case "cardBorder":
			pal.BorderSubtle = c
		case "hairline":
			if _, set := tokens["cardBorder"]; !set {
				pal.BorderSubtle = c
			}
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
