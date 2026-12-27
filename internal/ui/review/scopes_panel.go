package review

import (
	"fmt"
	"slices"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/extman"
)

// ScopeDescriptor maps an extman.HDRScopeMode to human-readable labels for the Scopes Panel.
type ScopeDescriptor struct {
	Mode  extman.HDRScopeMode
	Label string
	Short string
	Hint  string
}

// AllScopeDescriptors lists all ABI v2 GPU scopes in pro monitoring order.
var AllScopeDescriptors = []ScopeDescriptor{
	{Mode: extman.HDRScopeWaveform, Label: "Luma Waveform", Short: "Waveform", Hint: "IRE / Nits luminance"},
	{Mode: extman.HDRScopeParade, Label: "RGB Parade", Short: "Parade", Hint: "R/G/B channel balance"},
	{Mode: extman.HDRScopeVectorscope, Label: "Vectorscope (I-Line)", Short: "Vector", Hint: "Chroma & skin-tone line"},
	{Mode: extman.HDRScopeHistogram, Label: "Histogram", Short: "Histo", Hint: "RGB distribution & clip"},
	{Mode: extman.HDRScopeFalseColor, Label: "False Color", Short: "False Col", Hint: "Exposure & IRE/Nits zones"},
	{Mode: extman.HDRScopeGamut, Label: "CIE 1931 xy", Short: "CIE xy", Hint: "Gamut triangle coverage"},
	{Mode: extman.HDRScopeLuminance, Label: "Luminance", Short: "Luma Bar", Hint: "Peak / avg nits bar"},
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
	if list, ok := opts.Scopes.([]extman.HDRScopeMode); ok && len(list) > 0 {
		return list
	}
	return []extman.HDRScopeMode{opts.Mode}
}

// RenderScopesControlPanel renders the Dark Cinema Pro Scopes control panel supporting:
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
			s.Padding(12),
			s.Radius(10),
			s.BorderWidth(1),
			s.Background(DarkHUD.SurfaceObsidian),
			s.BorderColor(DarkHUD.BorderSubtle),
			s.Shadow(s.BoxShadow{Y: 10, Blur: 26, Color: DarkHUD.Shadow}),
			s.Gap(10),
		).Children(func() {
		// Header row: Title + Active pill + Pop-out button
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(6)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Box().Style(
					s.Width(7), s.Height(7), s.Radius(3.5),
					s.Dynamic(func() s.Attr {
						if state.Get().ScopesActive {
							return s.Background(DarkHUD.AccentGreen)
						}
						return s.Background(DarkHUD.TextMuted)
					}),
				)
				ui.Text("GPU SCOPES").Style(
					s.FontSize(10.5),
					s.FontWeight(s.Bold),
					s.LetterSpacing(0.7),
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
							return "ON"
						}
						return "OFF"
					}).Style(MonoMetricStyle(10, DarkHUD.TextPrimary), s.FontWeight(s.Bold))
				})

				if actions.OnPopOutScopes != nil {
					ui.ButtonBase().
						Label("Scopes Pop Out").
						OnClick(actions.OnPopOutScopes).
						Style(HUDPillStyle(false, DarkHUD.AccentCyan), s.Height(22), s.Padding(0, 7)).
						Children(func() { ui.Text("Pop Out").Style(s.FontSize(10.5), s.FontWeight(s.Medium)) })
				}
			})
		})

		// Scope mode selector grid (single or composite multi-select)
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text("SCOPES (MULTI-SELECT)").Style(s.FontSize(9.5), s.FontWeight(s.Bold), s.LetterSpacing(0.6), s.TextColor(DarkHUD.TextMuted))
				ui.Text(func() string {
					st := state.Get()
					modes := EffectiveScopeModes(st.ScopesOptions, st.ScopesModes)
					return fmt.Sprintf("%d active", len(modes))
				}).Style(MonoMetricStyle(10, DarkHUD.AccentCyan))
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
							return s.Of(HUDPillStyle(active, DarkHUD.AccentGreen), s.Height(25), s.Padding(0, 8))
						})).Children(func() {
						ui.Text(d.Label).Style(s.FontSize(11), s.FontWeight(s.Medium))
					})
				}
			})
		})

		// Scale toggle: IRE vs Nits
		scopeSegmentRow("SCALE", func() {
			scopeSegBtn("Scope Scale IRE", "IRE (0–100)", func() bool {
				return state.Get().ScopesOptions.FalseColorScale == extman.FalseColorIRE
			}, func() {
				applyScopes(func(opts *extman.HDRScopesOptions, _ *[]extman.HDRScopeMode) {
					opts.FalseColorScale = extman.FalseColorIRE
				})
			})
			scopeSegBtn("Scope Scale Nits", "Nits (HDR)", func() bool {
				return state.Get().ScopesOptions.FalseColorScale == extman.FalseColorNits
			}, func() {
				applyScopes(func(opts *extman.HDRScopesOptions, _ *[]extman.HDRScopeMode) {
					opts.FalseColorScale = extman.FalseColorNits
				})
			})
		})

		// Signal Tap toggle: Pre-LUT vs Post-LUT
		scopeSegmentRow("SIGNAL TAP", func() {
			scopeSegBtn("Scope Tap Pre-LUT", "Pre-LUT (Log)", func() bool {
				return state.Get().ScopesOptions.Tap == extman.ScopeTapPreLUT
			}, func() {
				applyScopes(func(opts *extman.HDRScopesOptions, _ *[]extman.HDRScopeMode) {
					opts.Tap = extman.ScopeTapPreLUT
				})
			})
			scopeSegBtn("Scope Tap Post-LUT", "Post-LUT (Out)", func() bool {
				return state.Get().ScopesOptions.Tap == extman.ScopeTapPostLUT
			}, func() {
				applyScopes(func(opts *extman.HDRScopesOptions, _ *[]extman.HDRScopeMode) {
					opts.Tap = extman.ScopeTapPostLUT
				})
			})
		})

		// Layout toggle: Corner HUD vs Full Canvas
		scopeSegmentRow("LAYOUT", func() {
			scopeSegBtn("Scope Layout Corner HUD", "Corner HUD", func() bool {
				return state.Get().ScopesOptions.Layout == extman.ScopeLayoutCornerHUD
			}, func() {
				applyScopes(func(opts *extman.HDRScopesOptions, _ *[]extman.HDRScopeMode) {
					opts.Layout = extman.ScopeLayoutCornerHUD
				})
			})
			scopeSegBtn("Scope Layout Full Canvas", "Full Canvas", func() bool {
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
		ui.Text(title).Style(s.FontSize(9.5), s.FontWeight(s.Bold), s.LetterSpacing(0.6), s.TextColor(DarkHUD.TextMuted))
		ui.Row().Style(s.Width(s.Fill), s.Gap(4)).Children(buttons)
	})
}

func scopeSegBtn(ariaLabel, text string, activeFn func() bool, onClick func()) {
	ui.ButtonBase().
		Label(ariaLabel).
		OnClick(onClick).
		Style(s.Dynamic(func() s.Attr {
			active := activeFn != nil && activeFn()
			return s.Of(HUDPillStyle(active, DarkHUD.AccentCyan), s.Grow(1), s.Height(24))
		})).Children(func() {
		ui.Text(text).Style(s.FontSize(11), s.FontWeight(s.Medium))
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
		s.Background(DarkHUD.SurfaceObsidian),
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
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:     "BeePlayer Scopes",
		Width:     320,
		Height:    420,
		MinWidth:  304,
		MinHeight: 360,
		StateKey:  "beeplayer.review.scopes",
		Content:   ui.View(w.RenderView),
	})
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
