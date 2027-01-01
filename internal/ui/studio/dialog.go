package studio

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
)

// Shared Kubai Studio dialog, backdrop, and overlay transitions.
var (
	// DialogTransition drives modal dialog panel enter (200ms decelerating) and
	// brisk exit (130ms EaseIn) across opacity, pose, colors, and shadow.
	DialogTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 200 * time.Millisecond,
			Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
			Oklab:    true,
		},
		ExitDuration: 130 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Opacity:      true,
		Pose:         true,
		Colors:       true,
		Shadow:       true,
	}

	// DialogEnter defines the subtle lift, scale-up, and fade-in start state for dialogs.
	DialogEnter = s.Enter(s.Opacity(0), s.Scale(0.96), s.Y(10))

	// DialogExit defines the crisp settle-out end state for closing dialogs.
	DialogExit = s.Exit(s.Opacity(0), s.Scale(0.97), s.Y(6))

	// BackdropTransition fades modal and overlay scrims in and out in lockstep with panels.
	BackdropTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 180 * time.Millisecond,
			Ease:     ui.EaseOut,
		},
		ExitDuration: 130 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Opacity:      true,
	}

	// OverlayTransition animates drag-and-drop cards and inline reveal strips smoothly.
	OverlayTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: 180 * time.Millisecond,
			Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
		},
		ExitDuration: 130 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Opacity:      true,
		Pose:         true,
	}
)

// DialogMotion returns the reusable style attribute bundle attaching DialogTransition,
// DialogEnter, and DialogExit to any modal dialog panel.
func DialogMotion() s.Attr {
	return s.Of(
		ui.Animate(DialogTransition),
		DialogEnter,
		DialogExit,
	)
}

// OverlayMotion returns the reusable style attribute bundle for floating overlays
// and inline revealed panels with smooth opacity and subtle scale/lift motion.
func OverlayMotion() s.Attr {
	return s.Of(
		ui.Animate(OverlayTransition),
		s.Enter(s.Opacity(0), s.Scale(0.97), s.Y(6)),
		s.Exit(s.Opacity(0), s.Scale(0.98), s.Y(4)),
	)
}

// DialogScrimColor returns the adaptive modal backdrop scrim color.
func DialogScrimColor(dark bool) s.Color {
	if dark {
		return s.RGBA(0, 0, 0, 0.62)
	}
	return s.RGBA(15, 23, 42, 0.38)
}

// DialogSurfaceColors returns the elevated borderless dialog panel fill and shadow
// so dialogs float distinctly above both the canvas and soft tonal cards.
func DialogSurfaceColors(sc Colors) (bg, shadow s.Color) {
	if sc.Dark {
		return s.Hex("#1C1C1E"), s.RGBA(0, 0, 0, 0.56)
	}
	return s.Hex("#FFFFFF"), s.RGBA(15, 23, 42, 0.18)
}

// ClampedDialogWidth clamps a preferred desktop modal width to the current viewport
// with comfortable horizontal margin so dialogs never overflow on compact/narrow windows.
func ClampedDialogWidth(preferred float32) float32 {
	if preferred <= 0 {
		preferred = 440
	}
	c := ui.Current()
	if c == nil {
		return preferred
	}
	vw := c.Size().Get().Width
	if vw <= 0 {
		return preferred
	}
	maxW := vw - 24
	if maxW < preferred {
		if maxW < 240 {
			return max(vw-16, 200)
		}
		return maxW
	}
	return preferred
}

// ClampedDialogMaxHeight clamps a preferred desktop modal max-height to the viewport.
func ClampedDialogMaxHeight(preferred float32) float32 {
	if preferred <= 0 {
		return 0
	}
	c := ui.Current()
	if c == nil {
		return preferred
	}
	vh := c.Size().Get().Height
	if vh <= 0 {
		return preferred
	}
	maxH := vh - 32
	if maxH < preferred {
		if maxH < 240 {
			return max(vh-16, 200)
		}
		return maxH
	}
	return preferred
}

// Dialog renders BeePlayer's base borderless modal dialog backed by MyGo's ui.DialogBase
// with adaptive scrim fade, elevated 20px-radius floating surface, smooth enter/exit
// transitions, Escape & outside-click dismissal, and keyboard focus trapping.
//
// Callers receive panel inside fn to configure Label, Width, MaxHeight, Padding,
// Gap, and children; panel.Style(...) merges over the base surface and preserves
// DialogMotion(). For structured dialogs with header/body/footer chrome, prefer ModalDialog.
func Dialog(open *ui.Signal[bool], colors func() Colors, fn func(panel ui.Element)) {
	colors = ensureStudioColors(colors)
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(
			s.Align(s.Center),
			s.Justify(s.Center),
			ui.Animate(BackdropTransition),
			s.Enter(s.Opacity(0)),
			s.Exit(s.Opacity(0)),
			s.Dynamic(func() s.Attr {
				pad := float32(24)
				if c := ui.Current(); c != nil {
					if vw := c.Size().Get().Width; vw > 0 && vw < 520 {
						pad = 12
					}
				}
				return s.Of(
					s.Padding(pad),
					s.Background(DialogScrimColor(colors().Dark)),
				)
			}),
		)
		panel.Style(
			s.Direction(s.Vertical),
			s.Align(s.Stretch),
			s.Radius(20),
			s.BorderWidth(0),
			s.Overflow(s.Clip),
			DialogMotion(),
			s.Dynamic(func() s.Attr {
				sc := colors()
				bg, shadow := DialogSurfaceColors(sc)
				return s.Of(
					s.Background(bg),
					s.TextColor(sc.TextPrimary),
					s.Shadow(s.BoxShadow{Y: 22, Blur: 52, Color: shadow}),
				)
			}),
		)
		if fn != nil {
			fn(panel)
		}
	})
}

// DialogOptions configures ModalDialog, BeePlayer's standardized project-wide modal dialog
// built on ui.DialogBase, ui.ButtonBase, and borderless tvOS/Cupertino spacing.
type DialogOptions struct {
	Label          string        // Accessible label for the dialog panel
	BackdropLabel  string        // Optional accessible label for the scrim backdrop
	Title          string        // Static title text
	TitleFn        func() string // Reactive title text (takes precedence over Title)
	Subtitle       string        // Optional static subtitle below the title
	SubtitleFn     func() string // Optional reactive subtitle below the title
	Leading        func()        // Optional icon/mark placed before the title
	HeaderTrailing func()        // Optional trailing element (e.g. badge/keycap preview) before close button
	ShowClose      bool          // Renders a 32x32 circular frosted close button in the top-right header
	CloseLabel     string        // Accessible label for the close button (defaults to "Close")
	OnClose        func()        // Custom close callback (defaults to open.Set(false))
	Width          float32       // Preferred desktop width (auto-clamped to viewport; defaults to 440)
	MaxHeight      float32       // Optional preferred max-height (auto-clamped to viewport; 0 = unconstrained)
	ScrollBody     bool          // Wraps Body inside a flexible ui.ScrollView when true
	BodyLabel      string        // Optional accessible label on the Body/ScrollView container
	BodyGap        float32       // Vertical gap between Body children (defaults to 14)
	HeaderExtra    func()        // Optional pinned strip directly beneath the header (e.g. search bar)
	Body           func()        // Main dialog body content
	FooterLeading  func()        // Optional left-aligned footer controls (e.g. checkbox or remove button)
	Footer         func()        // Right-aligned footer action buttons (studio.Button pills)
	// ScopeRightWidth optionally confines the dialog backdrop and centering box to a
	// right-docked pane of the given width (e.g. the player's AI sidebar), leaving
	// the live video stage on the left unobstructed while keeping ui.DialogBase focus trapping.
	ScopeRightWidth ui.Reader[float32]
	ScopeTopInset   float32
}

// ModalDialog renders a structured, borderless, responsive BeePlayer modal dialog
// backed by MyGo's ui.DialogBase with unified typography, circular close button,
// airy padding, optional scrollable body, and full-pill footer actions.
func ModalDialog(open *ui.Signal[bool], colors func() Colors, opts DialogOptions) {
	colors = ensureStudioColors(colors)
	closeAction := opts.OnClose
	if closeAction == nil && open != nil {
		closeAction = func() { open.Set(false) }
	}
	closeLabel := opts.CloseLabel
	if closeLabel == "" {
		closeLabel = "Close"
	}
	bodyGap := opts.BodyGap
	if bodyGap <= 0 {
		bodyGap = 14
	}
	width := opts.Width
	if width <= 0 {
		width = 440
	}

	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		if opts.BackdropLabel != "" {
			backdrop.Label(opts.BackdropLabel)
		}
		backdrop.Style(
			s.Align(s.Center),
			s.Justify(s.Center),
			ui.Animate(BackdropTransition),
			s.Enter(s.Opacity(0)),
			s.Exit(s.Opacity(0)),
			s.Dynamic(func() s.Attr {
				var vw float32
				if c := ui.Current(); c != nil {
					vw = c.Size().Get().Width
				}
				pad := float32(24)
				if opts.ScopeRightWidth != nil {
					pw := opts.ScopeRightWidth.Get()
					pad = 16
					if pw > 0 && pw < 380 {
						pad = 12
					}
					left := float32(0)
					if vw > 0 && pw > 0 && vw > pw {
						left = vw - pw
					}
					return s.Of(
						s.Padding(opts.ScopeTopInset+pad, pad, pad, left+pad),
						s.Background(DialogScrimColor(colors().Dark)),
					)
				}
				if vw > 0 && vw < 520 {
					pad = 12
				}
				return s.Of(
					s.Padding(pad),
					s.Background(DialogScrimColor(colors().Dark)),
				)
			}),
		)

		if opts.Label != "" {
			panel.Label(opts.Label)
		}
		panel.Style(
			s.Direction(s.Vertical),
			s.Align(s.Stretch),
			s.Radius(20),
			s.BorderWidth(0),
			s.Overflow(s.Clip),
			DialogMotion(),
			s.Dynamic(func() s.Attr {
				sc := colors()
				bg, shadow := DialogSurfaceColors(sc)
				w := ClampedDialogWidth(width)
				if opts.ScopeRightWidth != nil {
					if pw := opts.ScopeRightWidth.Get(); pw > 0 {
						maxW := pw - 24
						if maxW < 200 {
							maxW = max(pw-16, 180)
						}
						if w > maxW {
							w = maxW
						}
					}
				}
				attrs := []s.Attr{
					s.Width(w),
					s.Background(bg),
					s.TextColor(sc.TextPrimary),
					s.Shadow(s.BoxShadow{Y: 22, Blur: 52, Color: shadow}),
				}
				if opts.MaxHeight > 0 {
					attrs = append(attrs, s.MaxHeight(ClampedDialogMaxHeight(opts.MaxHeight)))
				}
				return s.Of(attrs...)
			}),
		)

		hasHeader := opts.Title != "" || opts.TitleFn != nil || opts.Leading != nil || opts.HeaderTrailing != nil || opts.ShowClose
		if hasHeader {
			bottomPad := float32(14)
			if opts.HeaderExtra != nil {
				bottomPad = 12
			}
			ui.Row().Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Padding(22, 24, bottomPad, 24),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(12),
			).Children(func() {
				if opts.Leading != nil {
					opts.Leading()
				}
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(3)).Children(func() {
					if opts.TitleFn != nil {
						ui.Text(opts.TitleFn).Style(
							s.Width(s.Fill),
							s.FontSize(17),
							s.FontWeight(s.Bold),
							s.LetterSpacing(-0.3),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
						)
					} else if opts.Title != "" {
						ui.Text(opts.Title).Style(
							s.Width(s.Fill),
							s.FontSize(17),
							s.FontWeight(s.Bold),
							s.LetterSpacing(-0.3),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
						)
					}
					if opts.SubtitleFn != nil {
						ui.Show(func() bool { return opts.SubtitleFn() != "" }, func() {
							ui.Text(opts.SubtitleFn).Style(
								s.Width(s.Fill),
								s.FontSize(12.5),
								s.LineHeight(1.45),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
							)
						})
					} else if opts.Subtitle != "" {
						ui.Text(opts.Subtitle).Style(
							s.Width(s.Fill),
							s.FontSize(12.5),
							s.LineHeight(1.45),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
						)
					}
				})
				if opts.HeaderTrailing != nil {
					opts.HeaderTrailing()
				}
				if opts.ShowClose && closeAction != nil {
					IconButton(closeLabel, 30, colors, closeAction, func() {
						LineIconView(line.X(), 14, 1.9, MutedIconColor)
					})
				}
			})
		}

		if opts.HeaderExtra != nil {
			ui.Box().Style(
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Padding(0, 24, 14, 24),
			).Children(opts.HeaderExtra)
		}

		if opts.Body != nil {
			bodyPadTop := float32(2)
			if !hasHeader {
				bodyPadTop = 22
			}
			bodyPadBottom := float32(20)
			if opts.Footer != nil || opts.FooterLeading != nil {
				bodyPadBottom = 16
			}
			if opts.ScrollBody {
				sv := ui.ScrollView().Style(
					s.Grow(1),
					s.MinHeight(0),
					s.Width(s.Fill),
					s.Align(s.Stretch),
					s.Padding(bodyPadTop, 24, bodyPadBottom, 24),
					s.Gap(bodyGap),
				)
				if opts.BodyLabel != "" {
					sv.Label(opts.BodyLabel)
				}
				sv.Children(opts.Body)
			} else {
				col := ui.Column().Style(
					s.Width(s.Fill),
					s.Align(s.Stretch),
					s.Padding(bodyPadTop, 24, bodyPadBottom, 24),
					s.Gap(bodyGap),
				)
				if opts.BodyLabel != "" {
					col.Label(opts.BodyLabel)
				}
				col.Children(opts.Body)
			}
		}

		if opts.Footer != nil || opts.FooterLeading != nil {
			footerStyle := []s.Attr{
				s.Width(s.Fill),
				s.NoShrink(true),
				s.Padding(12, 24, 22, 24),
				s.Align(s.Center),
				s.Justify(s.End),
				s.Gap(10),
				s.Dynamic(func() s.Attr {
					var attrs []s.Attr
					if c := ui.Current(); c != nil {
						if vw := c.Size().Get().Width; vw > 0 && vw < 520 {
							attrs = append(attrs, s.Wrap(true))
						}
					}
					if opts.ScrollBody {
						sc := colors()
						div := s.RGBA(0, 0, 0, 0.055)
						if sc.Dark {
							div = s.RGBA(255, 255, 255, 0.06)
						}
						attrs = append(attrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(div))
					}
					return s.Of(attrs...)
				}),
			}
			ui.Row().Style(footerStyle...).Children(func() {
				if opts.FooterLeading != nil {
					opts.FooterLeading()
					ui.Box().Style(s.Grow(1))
				}
				if opts.Footer != nil {
					opts.Footer()
				}
			})
		}
	})
}

// ConfirmDialogOptions configures ConfirmDialog for standard confirmation/destructive prompts.
type ConfirmDialogOptions struct {
	Label         string
	BackdropLabel string
	Title         string
	TitleFn       func() string
	Description   string
	Body          func()
	CancelText    string
	CancelLabel   string
	ConfirmText   string
	ConfirmLabel  string
	Danger        bool
	ShowClose     bool
	CloseLabel    string
	Width           float32
	ScopeRightWidth ui.Reader[float32]
	ScopeTopInset   float32
	OnCancel        func()
	OnConfirm       func()
}

// ConfirmDialog renders a standardized confirmation dialog backed by ModalDialog (ui.DialogBase)
// with borderless full-pill Cancel and Confirm/Delete buttons.
func ConfirmDialog(open *ui.Signal[bool], colors func() Colors, opts ConfirmDialogOptions) {
	cancelAction := opts.OnCancel
	if cancelAction == nil && open != nil {
		cancelAction = func() { open.Set(false) }
	}
	cancelText := opts.CancelText
	if cancelText == "" {
		cancelText = "Cancel"
	}
	confirmText := opts.ConfirmText
	if confirmText == "" {
		confirmText = "Confirm"
	}
	variant := ButtonPrimary
	if opts.Danger {
		variant = ButtonDangerSolid
	}
	width := opts.Width
	if width <= 0 {
		width = 420
	}

	ModalDialog(open, colors, DialogOptions{
		Label:         opts.Label,
		BackdropLabel: opts.BackdropLabel,
		Title:         opts.Title,
		TitleFn:       opts.TitleFn,
		ShowClose:       opts.ShowClose,
		CloseLabel:      opts.CloseLabel,
		OnClose:         cancelAction,
		Width:           width,
		ScopeRightWidth: opts.ScopeRightWidth,
		ScopeTopInset:   opts.ScopeTopInset,
		Body: func() {
			if opts.Description != "" {
				ui.Text(opts.Description).Style(
					s.Width(s.Fill),
					s.FontSize(13),
					s.LineHeight(1.5),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
				)
			}
			if opts.Body != nil {
				opts.Body()
			}
		},
		Footer: func() {
			cancelBtn := Button(cancelText, ButtonSecondary, colors, cancelAction)
			if opts.CancelLabel != "" {
				cancelBtn.Label(opts.CancelLabel)
			}
			confirmBtn := Button(confirmText, variant, colors, opts.OnConfirm)
			if opts.ConfirmLabel != "" {
				confirmBtn.Label(opts.ConfirmLabel)
			}
		},
	})
}

// DialogErrorBanner renders a calm borderless danger-tinted alert banner inside dialogs.
func DialogErrorBanner(msg func() string, colors func() Colors, label string) {
	colors = ensureStudioColors(colors)
	if msg == nil {
		return
	}
	ui.Show(func() bool { return msg() != "" }, func() {
		row := ui.Row().
			Style(
				s.Width(s.Fill),
				s.Padding(10, 14),
				s.Radius(12),
				s.BorderWidth(0),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Dynamic(func() s.Attr {
					return s.Background(colors().Danger.Alpha(0.12))
				}),
			)
		if label != "" {
			row.Label(label)
		}
		row.Children(func() {
			ui.Text(msg).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(12.5),
				s.FontWeight(s.Medium),
				s.LineHeight(1.4),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(colors().Danger) }),
			)
		})
	})
}
