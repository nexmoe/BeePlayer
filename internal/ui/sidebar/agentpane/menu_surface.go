package agentpane

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

var (
	menuOpenMotion = &ui.Transition{
		Animation:    ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond}},
		ExitDuration: 120 * time.Millisecond, ExitEase: ui.EaseIn,
		Opacity: true, Pose: true, Width: true, Flip: true,
	}
	menuDrillMotion  = ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.CubicBezier(0.22, 1, 0.36, 1)}
	menuHeightMotion = &ui.Transition{Animation: menuDrillMotion, Height: true}
	menuPageMotion   = &ui.Transition{
		Animation: menuDrillMotion, ExitDuration: 130 * time.Millisecond, ExitEase: ui.EaseOut,
		Opacity: true, Pose: true,
	}
)

func (a *Workspace) menuMotion(motion *ui.Transition) s.Attr {
	return s.Dynamic(func() s.Attr {
		if disabled := a.host.DisableAnimations; disabled != nil && disabled.Get() {
			return ui.Animate(nil)
		}
		return ui.Animate(motion)
	})
}

// menuPanel puts one pane of glass behind the whole menu, including submenus.
// MyGo paints the background instead when reduced glass is enabled.
func (a *Workspace) menuPanel(panel ui.Element, side ui.Side) ui.Element {
	// Flip mirrors the animation when MyGo moves the menu across its anchor.
	offset := float32(6)
	if side == ui.SideBottom {
		offset = -offset
	}
	ctx := ui.Current()
	return panel.MaterialFunc(func() ui.Material {
		if !a.composerLiquidGlass() {
			return nil
		}
		// A neutral tint keeps secondary labels legible over video and artwork.
		tint := a.palette().PopupBg
		opacity := float32(0.32)
		// The player sidebar always uses light text, even in a light window.
		if a.host.Colors == nil && !ctx.Theme().Dark {
			opacity = 0.88
		}
		return theme.PopupGlassMaterial(tint.Alpha(opacity))
	}).Style(
		s.Radius(16), s.BorderWidth(0),
		a.menuMotion(menuOpenMotion),
		s.Enter(s.Opacity(0), s.Scale(0.94), s.Y(offset)),
		s.Exit(s.Opacity(0), s.Scale(0.97), s.Y(offset*0.65)),
		s.Dynamic(func() s.Attr {
			tk := a.palette()
			shadow := s.RGBA(0, 0, 0, 0.14)
			if tk.Dark {
				shadow = s.RGBA(0, 0, 0, 0.36)
			}
			return s.Of(s.Background(tk.PopupBg), s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: shadow}))
		}),
	)
}

// composerMenu keeps the glass anchored while the content changes height.
// The root travels to the left, and its submenus travel to the right on return.
func (a *Workspace) composerMenu(panel ui.Element, open *ui.Signal[bool], view *ui.Signal[string], render func(string)) {
	panel.Focusable().Style(s.Overflow(s.Clip)).
		OnKey(func(ev ui.KeyEvent) bool {
			switch ev.Key {
			case ui.KeyEscape:
				if view.Peek() != "root" {
					view.Set("root")
				} else {
					open.Set(false)
				}
				return true
			case ui.KeySpace, ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown:
				return true
			}
			return false
		}).
		Children(func() {
			ui.ZStack().Style(s.Width(s.Fill), s.Justify(s.Stretch), s.Overflow(s.Clip),
				a.menuMotion(menuHeightMotion),
				s.Dynamic(func() s.Attr {
					if panel.AttachedPlacement().Side == ui.SideTop {
						return s.Align(s.End)
					}
					return s.Align(s.Start)
				}),
			).Children(func() {
				first := true
				ui.DynamicOn(view.Get, func(page string) {
					dx := float32(24)
					if page == "root" {
						dx = -dx
					}
					body := ui.Column().Style(s.Width(s.Fill), a.menuMotion(menuPageMotion), s.Exit(s.Opacity(0), s.X(dx)))
					if !first {
						body.Style(s.Enter(s.Opacity(0), s.X(dx)))
					}
					first = false
					body.Children(func() {
						// Provider and capability refreshes only update the visible page.
						ui.Dynamic(func() { render(page) })
					})
				})
			})
		})
	ctx := ui.Current()
	ui.Watch(view.Get, func(_, _ string) {
		ctx.Post(func() {
			if open.Peek() && panel.Valid() {
				panel.Focus()
			}
		})
	})
}
