// Package components provides reusable native MyGo widgets for BeePlayer.
package components

import (
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// IconButtonOptions configures an icon button.
type IconButtonOptions struct {
	// Icon provides a static SVG icon (e.g. theme.Icon("play")).
	Icon *ui.SVG
	// IconFunc dynamically selects an SVG icon; takes precedence over Icon when set.
	IconFunc func() *ui.SVG
	// Label is the accessible name for the button (also used as fallback tooltip).
	Label string
	// Tooltip is an explicit static tooltip string.
	Tooltip string
	// TooltipFunc dynamically computes the tooltip text.
	TooltipFunc func() string
	// Size is the button width/height in DIPs (defaults to 24).
	Size float32
	// SizeFunc dynamically returns the button width/height in DIPs.
	SizeFunc func() float32
	// IconSize is the rendered SVG width/height in DIPs (defaults to ~64% of Size).
	IconSize float32
	// IconSizeFunc dynamically returns the SVG icon size in DIPs.
	IconSizeFunc func() float32
	// Radius overrides the button corner radius (defaults to 6, or full pill if Glass is true).
	Radius float32
	// HitSlop expands the clickable hit area around small toolbar buttons.
	HitSlop float32
	// Borderless keeps background completely transparent even when active.
	Borderless bool
	// Active highlights the button with the theme accent color.
	Active bool
	// ActiveFunc dynamically determines whether the button is in its active state.
	ActiveFunc func() bool
	// Glass renders the button with interactive Liquid Glass / frosted pill material.
	Glass bool
	// UseLiquidGlass toggles Liquid Glass vs frosted Blur when Glass is true.
	UseLiquidGlass func() bool
	// Palette resolves semantic colors (defaults to theme.Dark).
	Palette func() theme.Palette
	// Disabled disables interaction when returning true.
	Disabled func() bool
	// OnClick is called when the button is activated.
	OnClick func()
	// OnLongPress is called when the button is held down.
	OnLongPress func()
}

var iconBtnTransition = &ui.Transition{
	Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut},
}

func resolvePalette(fn func() theme.Palette) theme.Palette {
	if fn != nil {
		return fn()
	}
	return theme.Dark
}

func isDarkPalette(pal theme.Palette) bool {
	return pal.WindowBg.R < 128
}

func resolveLiquidGlass(fn func() bool) bool {
	if fn != nil {
		return fn()
	}
	return true
}

// IconButton creates a crisp vector icon button with hover/pressed highlight,
// active accent state, tooltip, and optional Liquid Glass pill material.
func IconButton(opts IconButtonOptions) ui.Element {
	sizeOf := func() float32 {
		if opts.SizeFunc != nil {
			if sz := opts.SizeFunc(); sz > 0 {
				return sz
			}
		}
		if opts.Size > 0 {
			return opts.Size
		}
		return 24
	}
	iconSizeOf := func() float32 {
		if opts.IconSizeFunc != nil {
			if sz := opts.IconSizeFunc(); sz > 0 {
				return sz
			}
		}
		if opts.IconSize > 0 {
			return opts.IconSize
		}
		return max(12, sizeOf()*0.64)
	}
	activeOf := func() bool {
		if opts.ActiveFunc != nil {
			return opts.ActiveFunc()
		}
		return opts.Active
	}

	btn := ui.ButtonBase().
		Label(opts.Label).
		Style(s.Of(
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				return ui.Animate(resolvePalette(opts.Palette).Appearance.Transition(iconBtnTransition))
			}),
		)).
		Style(s.Dynamic(func() s.Attr {
			pal := resolvePalette(opts.Palette)
			dark := isDarkPalette(pal)
			sz := sizeOf()
			active := activeOf()
			rad := opts.Radius
			if rad <= 0 {
				if opts.Glass {
					rad = sz / 2
				} else {
					rad = 6
				}
			}

			fg := pal.TextPrimary
			bg := s.Transparent
			hoverBg := s.RGBA(255, 255, 255, 0.11)
			pressedBg := s.RGBA(255, 255, 255, 0.18)
			if !dark {
				hoverBg = s.RGBA(0, 0, 0, 0.08)
				pressedBg = s.RGBA(0, 0, 0, 0.14)
			}
			if active {
				fg = pal.TextPrimary
				if !opts.Borderless && !opts.Glass {
					bg = pal.ControlBg
				}
			}

			attrs := []s.Attr{
				s.Width(sz),
				s.Height(sz),
				s.Radius(min(sz/2, pal.Appearance.Radius("button", rad))),
				s.TextColor(pal.Appearance.Foreground("button", fg)),
				s.Hover(s.Background(hoverBg)),
				s.Pressed(s.Background(pressedBg), s.Scale(0.94)),
			}
			if !opts.Glass || pal.Appearance.Material == "solid" {
				if opts.Glass {
					bg = pal.SurfaceBg
				}
				attrs = append(attrs, s.Background(pal.Appearance.Background("button", bg)))
			}
			if opts.HitSlop > 0 {
				attrs = append(attrs, s.HitSlop(opts.HitSlop))
			}
			return s.Of(attrs...)
		}))

	if opts.Glass {
		btn.MaterialFunc(func() ui.Material {
			pal := resolvePalette(opts.Palette)
			dark := isDarkPalette(pal)
			if pal.Appearance.Material != "" && pal.Appearance.Material != "auto" {
				return theme.StyledMaterial(pal.Appearance, nil, pal.GlassTint)
			}
			if resolveLiquidGlass(opts.UseLiquidGlass) {
				tint := s.RGBA(24, 24, 28, 0.42)
				if !dark {
					tint = s.RGBA(245, 245, 248, 0.52)
				}
				if activeOf() {
					if dark {
						tint = s.RGBA(255, 255, 255, 0.20)
					} else {
						tint = s.RGBA(0, 0, 0, 0.14)
					}
				}
				return glass.Glass{
					Native:      true,
					Style:       glass.Regular,
					Tint:        tint,
					Clarity:     0.15,
					Interactive: true,
				}
			}
			return glass.Blur{Radius: 16}
		})
	}

	if opts.TooltipFunc != nil {
		btn.Tooltip(opts.TooltipFunc)
	} else if opts.Tooltip != "" {
		btn.Tooltip(opts.Tooltip)
	} else if opts.Label != "" {
		btn.Tooltip(opts.Label)
	}

	if opts.Disabled != nil {
		btn.Disabled(opts.Disabled)
	}
	if opts.OnClick != nil {
		btn.OnClick(opts.OnClick)
	}
	if opts.OnLongPress != nil {
		btn.OnLongPress(opts.OnLongPress)
	}

	btn.Children(func() {
		iconStyle := s.Dynamic(func() s.Attr {
			isz := min(sizeOf(), resolvePalette(opts.Palette).Appearance.IconSize(iconSizeOf()))
			return s.Of(s.Width(isz), s.Height(isz))
		})
		if opts.IconFunc != nil {
			ui.Icon(opts.IconFunc).Style(iconStyle)
		} else {
			svg := opts.Icon
			if svg == nil {
				svg = theme.Icon("circle")
			}
			ui.Icon(svg).Style(iconStyle)
		}
	})

	return btn
}
