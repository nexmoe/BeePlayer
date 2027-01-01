package review

import (
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

// ScopeDescriptor maps an extman.HDRScopeMode to human-readable labels for the Scopes Panel.
type ScopeDescriptor struct {
	Mode    extman.HDRScopeMode
	Label   string
	I18nKey string
	Short   string
	Hint    string
}

// AllScopeDescriptors lists all ABI v2 GPU scopes in pro monitoring order.
var AllScopeDescriptors = []ScopeDescriptor{
	{Mode: extman.HDRScopeWaveform, Label: "Luma Waveform", I18nKey: "review.scopes.waveform", Short: "Waveform", Hint: "IRE / Nits luminance"},
	{Mode: extman.HDRScopeParade, Label: "RGB Parade", I18nKey: "review.scopes.parade", Short: "Parade", Hint: "R/G/B channel balance"},
	{Mode: extman.HDRScopeVectorscope, Label: "Vectorscope (I-Line)", I18nKey: "review.scopes.vectorscope", Short: "Vector", Hint: "Chroma & skin-tone line"},
	{Mode: extman.HDRScopeHistogram, Label: "Histogram", I18nKey: "review.scopes.histogram", Short: "Histo", Hint: "RGB distribution & clip"},
	{Mode: extman.HDRScopeFalseColor, Label: "False Color", I18nKey: "review.scopes.falseColor", Short: "False Col", Hint: "Exposure & IRE/Nits zones"},
	{Mode: extman.HDRScopeGamut, Label: "CIE 1931 xy", I18nKey: "review.scopes.gamut", Short: "CIE xy", Hint: "Gamut triangle coverage"},
	{Mode: extman.HDRScopeLuminance, Label: "Luminance", I18nKey: "review.scopes.luminance", Short: "Luma Bar", Hint: "Peak / avg nits bar"},
}

// ToggleScopeMode adds or removes mode in a composite scope list, always retaining at least one active mode.
func ToggleScopeMode(current []extman.HDRScopeMode, mode extman.HDRScopeMode) []extman.HDRScopeMode {
	if slices.Contains(current, mode) {
		if len(current) <= 1 {
			return slices.Clone(current)
		}
		out := make([]extman.HDRScopeMode, 0, len(current)-1)
		for _, m := range current {
			if m != mode {
				out = append(out, m)
			}
		}
		return out
	}
	return append(slices.Clone(current), mode)
}

// EffectiveScopeModes returns the active slice of scope modes from HDRScopesOptions and explicit slice.
func EffectiveScopeModes(opts extman.HDRScopesOptions, explicit []extman.HDRScopeMode) []extman.HDRScopeMode {
	if len(explicit) > 0 {
		return explicit
	}
	if len(opts.Scopes) > 0 {
		return opts.Scopes
	}
	return []extman.HDRScopeMode{opts.Mode}
}

// RenderScopesControlPanel renders the calibrated Dark-Room GPU Scopes control panel supporting:
//   - Single or composite scope toggles (Waveform, Parade, Vectorscope, Histogram, False Color, CIE 1931 xy, Luminance)
//   - Scale toggle (IRE vs Nits)
//   - Signal tap toggle (Pre-LUT vs Post-LUT)
//   - Layout toggle (Corner HUD vs Full Canvas)
//   - Optional standalone pop-out button.
func RenderScopesControlPanel(state ui.Reader[HUDState], actions HUDActions) {
	if state == nil {
		return
	}

	applyScopes := func(mutate func(opts *extman.HDRScopesOptions, modes *[]extman.HDRScopeMode)) {
		if actions.OnUpdateScopes == nil {
			return
		}
		st := ui.Untrack(state.Get)
		opts := st.ScopesOptions
		modes := slices.Clone(EffectiveScopeModes(opts, st.ScopesModes))
		mutate(&opts, &modes)
		if len(modes) == 0 {
			modes = []extman.HDRScopeMode{extman.HDRScopeWaveform}
		}
		opts.Mode = modes[0]
		opts.Scopes = modes
		actions.OnUpdateScopes(opts, modes)
	}

	ui.Column().
		Label("Studio Scopes Panel").
		Style(
			s.Width(288),
			s.Padding(11),
			s.Radius(9),
			s.BorderWidth(1),
			s.Background(DarkHUD.SurfaceObsidian),
			s.BorderColor(DarkHUD.BorderSubtle),
			s.Shadow(s.BoxShadow{Y: 10, Blur: 28, Color: DarkHUD.Shadow}),
			s.Gap(10),
		).Children(func() {
		// Header row: Icon + Title + Active pill + Pop-out button
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Box().Style(
					s.Width(6), s.Height(6), s.Radius(3),
					s.Dynamic(func() s.Attr {
						if state.Get().ScopesActive {
							return s.Background(DarkHUD.AccentGreen)
						}
						return s.Background(DarkHUD.TextMuted)
					}),
				)
				revIcon("scopes", 13.5, DarkHUD.TextSecondary)
				ui.Text(strings.ToUpper(revT("review.scopes.title", "Video scopes"))).Style(
					s.FontSize(10),
					s.FontWeight(s.Bold),
					s.LetterSpacing(0.8),
					s.TextColor(DarkHUD.TextPrimary),
				)
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
				ui.ButtonBase().
					Label("Scopes Active Toggle").
					OnClick(func() {
						if actions.OnToggleScopes != nil {
							actions.OnToggleScopes()
						}
					}).
					Style(s.Dynamic(func() s.Attr {
						return s.Of(HUDPillStyle(state.Get().ScopesActive, DarkHUD.AccentGreen), s.Height(22), s.Padding(0, 8))
					})).Children(func() {
					ui.Text(func() string {
						if state.Get().ScopesActive {
							return strings.ToUpper(i18n.T("common.on"))
						}
						return strings.ToUpper(i18n.T("common.off"))
					}).Style(MonoMetricStyle(9.5, DarkHUD.TextPrimary), s.FontWeight(s.Bold))
				})

				if actions.OnPopOutScopes != nil {
					ui.ButtonBase().
						Label("Scopes Pop Out").
						Tooltip(revT("review.scopes.popOut", "Open in separate window")).
						OnClick(actions.OnPopOutScopes).
						Style(HUDNeutralPillStyle(false), s.Height(22), s.Width(24), s.Padding(0)).
						Children(func() { revIconInherit("popout", 12.5) })
				}
			})
		})

		// Scope mode selector grid (single or composite multi-select)
		ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text(strings.ToUpper(revT("review.scopes.composite", "Multiple scopes"))).Style(
					s.FontSize(9.5), s.FontWeight(s.Bold), s.LetterSpacing(0.7), s.TextColor(DarkHUD.TextMuted),
				)
				ui.Text(func() string {
					st := state.Get()
					modes := EffectiveScopeModes(st.ScopesOptions, st.ScopesModes)
					return i18n.Tf("review.scopes.activeCount", map[string]any{"count": len(modes)})
				}).Style(MonoMetricStyle(10, DarkHUD.TextSecondary))
			})

			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(4)).Children(func() {
				for _, desc := range AllScopeDescriptors {
					d := desc
					ui.ButtonBase().
						Label("Scope Mode " + d.Label).
						Tooltip(d.Hint).
						OnClick(func() {
							applyScopes(func(opts *extman.HDRScopesOptions, modes *[]extman.HDRScopeMode) {
								*modes = ToggleScopeMode(*modes, d.Mode)
							})
						}).
						Style(s.Dynamic(func() s.Attr {
							st := state.Get()
							modes := EffectiveScopeModes(st.ScopesOptions, st.ScopesModes)
							active := slices.Contains(modes, d.Mode)
							return s.Of(HUDPillStyle(active, s.Color{}), s.Height(24), s.Padding(0, 8))
						})).Children(func() {
						ui.Text(revT(d.I18nKey, d.Label)).Style(s.FontSize(11), s.FontWeight(s.Medium))
					})
				}
			})
		})

		// Scale toggle: IRE vs Nits
		scopeSegmentRow(strings.ToUpper(revT("review.scopes.scale", "Scale")), func() {
			scopeSegBtn("Scope Scale IRE", revT("review.scopes.ire", "IRE")+" (0–100)", func() bool {
				return state.Get().ScopesOptions.FalseColorScale == extman.FalseColorIRE
			}, func() {
				applyScopes(func(opts *extman.HDRScopesOptions, _ *[]extman.HDRScopeMode) {
					opts.FalseColorScale = extman.FalseColorIRE
				})
			})
			scopeSegBtn("Scope Scale Nits", revT("review.scopes.nits", "Nits")+" (HDR)", func() bool {
				return state.Get().ScopesOptions.FalseColorScale == extman.FalseColorNits
			}, func() {
				applyScopes(func(opts *extman.HDRScopesOptions, _ *[]extman.HDRScopeMode) {
					opts.FalseColorScale = extman.FalseColorNits
				})
			})
		})

		// Signal Tap toggle: Pre-LUT vs Post-LUT
		scopeSegmentRow(strings.ToUpper(revT("review.scopes.tap", "Sample signal")), func() {
			scopeSegBtn("Scope Tap Pre-LUT", revT("review.scopes.preLUT", "Before LUT"), func() bool {
				return state.Get().ScopesOptions.Tap == extman.ScopeTapPreLUT
			}, func() {
				applyScopes(func(opts *extman.HDRScopesOptions, _ *[]extman.HDRScopeMode) {
					opts.Tap = extman.ScopeTapPreLUT
				})
			})
			scopeSegBtn("Scope Tap Post-LUT", revT("review.scopes.postLUT", "After LUT"), func() bool {
				return state.Get().ScopesOptions.Tap == extman.ScopeTapPostLUT
			}, func() {
				applyScopes(func(opts *extman.HDRScopesOptions, _ *[]extman.HDRScopeMode) {
					opts.Tap = extman.ScopeTapPostLUT
				})
			})
		})

		// Layout toggle: Corner HUD vs Full Canvas
		scopeSegmentRow(strings.ToUpper(revT("review.scopes.layout", "Scope layout")), func() {
			scopeSegBtn("Scope Layout Corner HUD", revT("review.scopes.corner", "Corner overlay"), func() bool {
				return state.Get().ScopesOptions.Layout == extman.ScopeLayoutCornerHUD
			}, func() {
				applyScopes(func(opts *extman.HDRScopesOptions, _ *[]extman.HDRScopeMode) {
					opts.Layout = extman.ScopeLayoutCornerHUD
				})
			})
			scopeSegBtn("Scope Layout Full Canvas", revT("review.scopes.canvas", "Full canvas"), func() bool {
				return state.Get().ScopesOptions.Layout == extman.ScopeLayoutFullCanvas
			}, func() {
				applyScopes(func(opts *extman.HDRScopesOptions, _ *[]extman.HDRScopeMode) {
					opts.Layout = extman.ScopeLayoutFullCanvas
				})
			})
		})
	})
}

func scopeSegmentRow(title string, buttons func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Text(title).Style(s.FontSize(9.5), s.FontWeight(s.Bold), s.LetterSpacing(0.7), s.TextColor(DarkHUD.TextMuted))
		ui.Row().
			Style(
				s.Width(s.Fill),
				s.Padding(2),
				s.Radius(6),
				s.Background(DarkHUD.WellBg),
				s.BorderWidth(1),
				s.BorderColor(DarkHUD.BorderHairline),
				s.Gap(2),
			).Children(buttons)
	})
}

func scopeSegBtn(ariaLabel, text string, activeFn func() bool, onClick func()) {
	ui.ButtonBase().
		Label(ariaLabel).
		OnClick(onClick).
		Style(s.Dynamic(func() s.Attr {
			active := activeFn != nil && activeFn()
			return s.Of(HUDNeutralPillStyle(active), s.Grow(1), s.Height(22), s.Radius(4))
		})).Children(func() {
		ui.Text(text).Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"))
	})
}

// ScopesWindow manages an optional standalone floating Pro Scopes window built with MyGo.
// Its RenderView method can also be mounted directly inside ui.NewTester for headless testing.
type ScopesWindow struct {
	mu      sync.Mutex
	win     *mygo.Window
	state   ui.Reader[HUDState]
	actions HUDActions
}

// NewScopesWindow creates a floating Pro Scopes window controller bound to state & actions.
func NewScopesWindow(state ui.Reader[HUDState], actions HUDActions) *ScopesWindow {
	return &ScopesWindow{
		state:   state,
		actions: actions,
	}
}

// IsOpen reports whether the floating scopes window is currently open.
func (w *ScopesWindow) IsOpen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win != nil && !w.win.IsDestroyed()
}

// RenderView renders the standalone floating scopes window content.
func (w *ScopesWindow) RenderView() {
	ui.Themed(ReviewDarkTheme).Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(DarkHUD.CanvasBase),
		s.Padding(12),
		s.Align(s.Stretch),
		s.Direction(s.Vertical),
		s.Gap(10),
	).Children(func() {
		RenderScopesControlPanel(w.state, w.actions)
	})
}

// Show opens or raises the standalone floating Scopes window.
func (w *ScopesWindow) Show() *mygo.Window {
	w.mu.Lock()
	if w.win != nil && !w.win.IsDestroyed() {
		win := w.win
		w.mu.Unlock()
		win.Show()
		win.Focus()
		return win
	}
	w.mu.Unlock()

	win := mygo.NewWindow(mygo.WindowOptions{
		Title:     i18n.T("review.scopes.window"),
		Width:     320,
		Height:    420,
		MinWidth:  304,
		MinHeight: 360,
		StateKey:  "beeplayer.review.scopes",
		Content:   ui.View(w.RenderView),
	})
	w.mu.Lock()
	w.win = win
	w.mu.Unlock()

	win.OnClosed(func() {
		w.mu.Lock()
		if w.win == win {
			w.win = nil
		}
		w.mu.Unlock()
	})
	return win
}

// Hide closes the standalone floating Scopes window if open.
func (w *ScopesWindow) Hide() {
	w.mu.Lock()
	win := w.win
	w.win = nil
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Close()
	}
}
