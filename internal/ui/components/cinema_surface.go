package components

import (
	"runtime"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// CinemaSurfaceKind selects the optical weight of a dark-cinema Liquid Glass surface.
type CinemaSurfaceKind uint8

const (
	// CinemaSurfaceHUD is used for compact floating notifications, badges, and status pills
	// (OSD toasts, HDR badge, temp speed capsule, touch HUD, double-tap seek, buffer pill).
	CinemaSurfaceHUD CinemaSurfaceKind = iota
	// CinemaSurfaceControl is used for interactive floating buttons and capsules over video
	// (mobile titlebar circles, center transport, unlock capsule, skip segment pill).
	CinemaSurfaceControl
	// CinemaSurfaceSheet is used for larger floating popovers, bottom sheets, and side drawers.
	CinemaSurfaceSheet
)

// CinemaSurfaceOptions configures MyGo's built-in Liquid Glass (plugins/glass) with
// iOS-native optical tuning and clean borderless fallbacks for every platform.
type CinemaSurfaceOptions struct {
	Kind           CinemaSurfaceKind
	Radius         float32
	RadiusFunc     func() float32 // optional dynamic radius (overrides Radius when returning > 0)
	Radii          [4]float32     // optional per-corner radii; overrides Radius when any corner > 0
	UseLiquidGlass func() bool
	IOS            func() bool // optional platform check; defaults to runtime.GOOS == "ios"
	Active         func() bool
	Accent         func() s.Color
	Tint           s.Color // optional explicit tint override
	FallbackBg     s.Color // optional explicit fallback fill when Liquid Glass is unavailable
	SampleWindow   bool    // sample the MyGo scene behind an in-window popover
	DimFactor      func() float32
	TopSheen       bool // subtle inner top sheen for larger popovers/cards
	Shadow         *s.BoxShadow
}

// CinemaGlassButtonOptions configures a reusable borderless Liquid Glass button
// (circle or stadium pill) for player overlays across iOS and desktop/Android.
type CinemaGlassButtonOptions struct {
	Label          string
	Tooltip        string
	TooltipFunc    func() string
	Icon           *ui.SVG
	IconFunc       func() *ui.SVG
	IconSize       float32
	IconSizeFunc   func() float32
	Width          float32
	Height         float32
	MinWidth       float32
	SizeFunc       func() (w, h, hitSlop float32)
	PaddingV       float32
	PaddingH       float32
	Radius         float32 // <= 0 defaults to pill (h / 2)
	HitSlop        float32
	UseLiquidGlass func() bool
	IOS            func() bool
	Active         func() bool
	Disabled       func() bool
	Accent         func() s.Color
	Tint           s.Color
	FallbackBg     s.Color
	DimFactor      func() float32
	OnClick        func()
	Children       func() // optional custom content; overrides Icon/IconFunc when set
}

var (
	cinemaControlTransition = &ui.Transition{
		Animation: ui.Animation{Duration: 130 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
		Pose:      true,
	}

	// Soft elevation shadows tuned for borderless surfaces over dark or bright video.
	CinemaHUDShadow     = s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, 0.34)}
	CinemaControlShadow = s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.30)}
	CinemaSheetShadow   = s.BoxShadow{Y: 8, Blur: 26, Color: s.RGBA(0, 0, 0, 0.46)}

	// Pure borderless Liquid Glass tints — no CSS BorderWidth needed because MyGo's
	// glass.Glass shader already renders Apple's squircle bezel refraction & hairline rim.
	cinemaHUDGlassTint          = s.RGBA(16, 16, 20, 0.74)
	cinemaHUDGlassTintIOS       = s.RGBA(16, 16, 20, 0.64)
	cinemaHUDFallbackFill       = s.RGBA(18, 18, 22, 0.84)
	cinemaControlGlassTint      = s.RGBA(20, 20, 26, 0.44)
	cinemaControlGlassTintIOS   = s.RGBA(18, 18, 24, 0.34)
	cinemaControlFallbackFill   = s.RGBA(18, 18, 24, 0.62)
	cinemaSheetGlassTint        = s.RGBA(18, 20, 26, 0.64)
	cinemaSheetGlassTintIOS     = s.RGBA(18, 20, 26, 0.56)
	cinemaSheetFallbackFill     = s.RGBA(20, 22, 28, 0.90)
	cinemaSheetTopSheenGradient = ui.LinearGradient{
		Angle: 180,
		Stops: []ui.GradientStop{
			{Color: s.RGBA(255, 255, 255, 0.055), At: 0},
			{Color: s.Transparent, At: 1},
		},
	}
)

func resolveIOS(fn func() bool) bool {
	if fn != nil {
		return fn()
	}
	return runtime.GOOS == "ios"
}

func resolveDimFactor(fn func() float32) float32 {
	if fn == nil {
		return 1
	}
	v := fn()
	if v <= 0 {
		return 1
	}
	if v > 1 {
		return 1
	}
	return v
}

func scaleColorAlpha(c s.Color, factor float32) s.Color {
	if factor >= 0.999 {
		return c
	}
	return c.Alpha((float32(c.A) / 255.0) * factor)
}

func resolveAccentColor(fn func() s.Color) s.Color {
	if fn != nil {
		if c := fn(); c.A > 0 {
			return c
		}
	}
	return theme.BrandBlue
}

func resolveSurfaceRadii(opts CinemaSurfaceOptions, r ui.Rect) [4]float32 {
	if opts.Radii[0] > 0 || opts.Radii[1] > 0 || opts.Radii[2] > 0 || opts.Radii[3] > 0 {
		return opts.Radii
	}
	rad := opts.Radius
	if opts.RadiusFunc != nil {
		if dyn := opts.RadiusFunc(); dyn > 0 {
			rad = dyn
		}
	}
	if rad <= 0 || rad >= 900 {
		rad = min(r.W, r.H) / 2
	}
	return [4]float32{rad, rad, rad, rad}
}

// ResolveCinemaGlassMaterial builds the platform-adapted MyGo Liquid Glass or Blur material.
// On iOS, floating video controls use glass.Clear with Interactive UIKit touch-press glow;
// HUD pills and sheets use glass.Regular with dark cinema tinting for guaranteed legibility
// over bright and dark frames alike. When Liquid Glass is disabled (e.g. native video underlay
// paint holes), it gracefully falls back to glass.Blur.
func ResolveCinemaGlassMaterial(opts CinemaSurfaceOptions) ui.Material {
	useGlass := resolveLiquidGlass(opts.UseLiquidGlass)
	ios := resolveIOS(opts.IOS)
	active := opts.Active != nil && opts.Active()
	dim := resolveDimFactor(opts.DimFactor)

	if !useGlass {
		radius := float32(18)
		if opts.Kind == CinemaSurfaceControl {
			radius = 14
		} else if opts.Kind == CinemaSurfaceSheet {
			radius = 22
		}
		return glass.Blur{Radius: radius}
	}

	style := glass.Regular
	clarity := float32(0.14)
	tint := opts.Tint

	switch opts.Kind {
	case CinemaSurfaceControl:
		if ios {
			// Clear Liquid Glass lets live video refract cleanly through floating iOS buttons
			// while Interactive enables UIKit's finger-press glow & spring lift.
			style = glass.Clear
			clarity = 0.08
			if tint.A == 0 {
				tint = cinemaControlGlassTintIOS
			}
			if active {
				tint = s.RGBA(255, 255, 255, 0.16)
			}
		} else {
			style = glass.Regular
			clarity = 0.16
			if tint.A == 0 {
				tint = cinemaControlGlassTint
			}
			if active {
				tint = s.RGBA(255, 255, 255, 0.20)
			}
		}
	case CinemaSurfaceSheet:
		style = glass.Regular
		clarity = 0.22
		if tint.A == 0 {
			if ios {
				tint = cinemaSheetGlassTintIOS
			} else {
				tint = cinemaSheetGlassTint
			}
		}
	default: // CinemaSurfaceHUD
		style = glass.Regular
		clarity = 0.12
		if tint.A == 0 {
			if ios {
				tint = cinemaHUDGlassTintIOS
			} else {
				tint = cinemaHUDGlassTint
			}
		}
	}

	tint = scaleColorAlpha(tint, dim)

	if opts.SampleWindow {
		return theme.PopupGlassMaterial(tint)
	}
	return glass.Glass{
		Native:      true,
		Style:       style,
		Tint:        tint,
		Clarity:     clarity,
		Interactive: true,
	}
}

func resolveCinemaFallbackFill(opts CinemaSurfaceOptions) s.Color {
	dim := resolveDimFactor(opts.DimFactor)
	if opts.Active != nil && opts.Active() && opts.Kind == CinemaSurfaceControl {
		return scaleColorAlpha(s.RGBA(255, 255, 255, 0.20), dim)
	}
	if opts.FallbackBg.A > 0 {
		return scaleColorAlpha(opts.FallbackBg, dim)
	}
	switch opts.Kind {
	case CinemaSurfaceControl:
		return scaleColorAlpha(cinemaControlFallbackFill, dim)
	case CinemaSurfaceSheet:
		return scaleColorAlpha(cinemaSheetFallbackFill, dim)
	default:
		return scaleColorAlpha(cinemaHUDFallbackFill, dim)
	}
}

// ApplyCinemaGlassSurface equips el with MyGo's native Liquid Glass material,
// borderless silhouette, subtle shadow, and automatic non-glass fallback rendering.
// Importantly, when Liquid Glass is active, no opaque background or 1px border is
// painted on top, letting MyGo's Metal/HLSL/GLSL glass shader render true refraction
// and specular rim lighting cleanly.
func ApplyCinemaGlassSurface(el ui.Element, opts CinemaSurfaceOptions) ui.Element {
	el.MaterialFunc(func() ui.Material {
		return ResolveCinemaGlassMaterial(opts)
	})

	if opts.Shadow != nil {
		el.Style(s.Shadow(*opts.Shadow))
	} else {
		switch opts.Kind {
		case CinemaSurfaceControl:
			el.Style(s.Shadow(CinemaControlShadow))
		case CinemaSurfaceSheet:
			el.Style(s.Shadow(CinemaSheetShadow))
		default:
			el.Style(s.Shadow(CinemaHUDShadow))
		}
	}

	el.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		useGlass := ui.Untrack(func() bool { return resolveLiquidGlass(opts.UseLiquidGlass) })
		radii := resolveSurfaceRadii(opts, r)
		if !useGlass {
			fill := ui.Untrack(func() s.Color { return resolveCinemaFallbackFill(opts) })
			p.FillRadii(r, radii, fill)
		}
		if opts.TopSheen {
			sheenH := min(float32(30), r.H*0.32)
			if sheenH > 2 {
				rad := max(radii[0], radii[1])
				p.Clip(r, rad, func() {
					p.FillGradient(
						ui.Rect{X: r.X, Y: r.Y, W: r.W, H: sheenH},
						cinemaSheetTopSheenGradient,
						0,
					)
				})
			}
		}
	})

	return el
}

// CinemaGlassButton renders a borderless interactive Liquid Glass circle or capsule button
// for floating player controls (mobile titlebar actions, center transport, unlock button, etc.).
func CinemaGlassButton(opts CinemaGlassButtonOptions) ui.Element {
	resolveGeom := func() (w, h, hitSlop float32) {
		if opts.SizeFunc != nil {
			return opts.SizeFunc()
		}
		w, h = opts.Width, opts.Height
		if h <= 0 {
			h = 44
		}
		if w <= 0 && opts.MinWidth <= 0 {
			w = h
		}
		return w, h, opts.HitSlop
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
		return 18
	}

	btn := ui.ButtonBase().
		FocusRing(false).
		Label(opts.Label).
		Style(s.Of(
			s.NoShrink(true),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Pressed(s.Scale(0.93)),
			ui.Animate(cinemaControlTransition),
		)).
		Style(s.Dynamic(func() s.Attr {
			w, h, hitSlop := resolveGeom()
			rad := opts.Radius
			if rad <= 0 {
				rad = h / 2
			}
			active := opts.Active != nil && opts.Active()
			disabled := opts.Disabled != nil && opts.Disabled()
			fg := s.RGBA(255, 255, 255, 0.94)
			if active {
				fg = s.RGB(255, 255, 255)
			}
			attrs := []s.Attr{
				s.Height(h),
				s.Radius(rad),
				s.TextColor(fg),
			}
			if w > 0 {
				attrs = append(attrs, s.Width(w))
			}
			if opts.MinWidth > 0 {
				attrs = append(attrs, s.MinWidth(opts.MinWidth))
			}
			if opts.PaddingV > 0 || opts.PaddingH > 0 {
				attrs = append(attrs, s.Padding(opts.PaddingV, opts.PaddingH))
			}
			if hitSlop > 0 {
				attrs = append(attrs, s.HitSlop(hitSlop))
			}
			if disabled {
				attrs = append(attrs, s.Opacity(0.45), s.Cursor(s.CursorDefault))
			} else if !resolveLiquidGlass(opts.UseLiquidGlass) {
				attrs = append(attrs,
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14))),
					s.Pressed(s.Scale(0.93), s.Background(s.RGBA(255, 255, 255, 0.20))),
				)
			}
			return s.Of(attrs...)
		}))

	ApplyCinemaGlassSurface(btn, CinemaSurfaceOptions{
		Kind:           CinemaSurfaceControl,
		Radius:         opts.Radius,
		UseLiquidGlass: opts.UseLiquidGlass,
		IOS:            opts.IOS,
		Active:         opts.Active,
		Accent:         opts.Accent,
		Tint:           opts.Tint,
		FallbackBg:     opts.FallbackBg,
		DimFactor:      opts.DimFactor,
	})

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

	btn.Children(func() {
		if opts.Children != nil {
			opts.Children()
			return
		}
		iconStyle := s.Dynamic(func() s.Attr {
			isz := iconSizeOf()
			return s.Of(s.Width(isz), s.Height(isz), s.NoShrink(true))
		})
		if opts.IconFunc != nil {
			ui.Icon(opts.IconFunc).PassThrough(true).Style(iconStyle)
		} else if opts.Icon != nil {
			ui.Icon(opts.Icon).PassThrough(true).Style(iconStyle)
		}
	})

	return btn
}
