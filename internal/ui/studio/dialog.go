package studio

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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

// DialogScrimColor returns the adaptive Kubai Studio modal backdrop scrim color.
func DialogScrimColor(dark bool) s.Color {
	if dark {
		return s.RGBA(0, 0, 0, 0.56)
	}
	return s.RGBA(0, 0, 0, 0.42)
}

// Dialog renders a Kubai Studio modal dialog backed by MyGo's ui.DialogBase with
// adaptive scrim fade, elevated Kubai card surface, smooth enter/exit transitions,
// Escape & outside-click dismissal, and keyboard focus trapping.
//
// Callers receive panel inside fn to configure Label, Width, MaxHeight, Padding,
// Gap, and children; panel.Style(...) merges over the Kubai surface and preserves
// DialogMotion().
func Dialog(open *ui.Signal[bool], colors func() Colors, fn func(panel ui.Element)) {
	if colors == nil {
		colors = func() Colors { return DarkColors }
	}
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(
			s.Padding(24),
			s.Align(s.Center),
			s.Justify(s.Center),
			ui.Animate(BackdropTransition),
			s.Enter(s.Opacity(0)),
			s.Exit(s.Opacity(0)),
			s.Dynamic(func() s.Attr {
				return s.Background(DialogScrimColor(colors().Dark))
			}),
		)
		panel.Style(
			s.Direction(s.Vertical),
			s.Align(s.Stretch),
			s.Radius(14),
			s.BorderWidth(1),
			s.Overflow(s.Clip),
			DialogMotion(),
			s.Dynamic(func() s.Attr {
				sc := colors()
				return s.Of(
					s.Background(sc.CardBg),
					s.BorderColor(sc.CardBorder),
					s.TextColor(sc.TextPrimary),
					s.Shadow(s.BoxShadow{Y: 16, Blur: 40, Color: sc.Shadow}),
				)
			}),
		)
		if fn != nil {
			fn(panel)
		}
	})
}
