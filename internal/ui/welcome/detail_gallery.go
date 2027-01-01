package welcome

import (
	"context"
	"fmt"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// Keep the current season's entire gallery available even when only the first
// page of thumbnails is mounted. Only the selected image needs a large bitmap.
type detailGallery struct {
	open  *ui.Signal[bool]
	index *ui.Signal[int]
	keys  []string
}

func (g *detailGallery) show(keys []string, index int) {
	g.keys = keys
	g.index.Set(index)
	g.open.Set(true)
}

func (g *detailGallery) move(delta int) {
	n := len(g.keys)
	if n > 1 {
		g.index.Set((g.index.Peek() + delta + n) % n)
	}
}

func (g *detailGallery) handleRemote(a gamepad.Action) {
	switch a {
	case gamepad.ActionLeft, gamepad.ActionPrevTab:
		g.move(-1)
	case gamepad.ActionRight, gamepad.ActionNextTab:
		g.move(1)
	case gamepad.ActionBack, gamepad.ActionConfirm:
		g.open.Set(false)
	}
}

func (w *WelcomeWindow) renderDetailGallery(ctx context.Context) {
	g := &w.gallery
	ui.DialogBase(g.open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(s.RGBA(0, 0, 0, .94)), s.Dynamic(func() s.Attr {
			safe := viewportSafeArea()
			return s.Padding(safe.Top+14, safe.Right+12, safe.Bottom+14, safe.Left+12)
		}))
		panel.Label(i18n.T("welcome.detail.stills")).Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Direction(s.Vertical), s.Gap(12),
		).OnKey(func(ev ui.KeyEvent) bool {
			if ev.Mods != 0 {
				return false
			}
			if w.isBigScreenPeek() {
				var a gamepad.Action
				switch ev.Key {
				case ui.KeyLeft:
					a = gamepad.ActionLeft
				case ui.KeyRight:
					a = gamepad.ActionRight
				case ui.KeyEscape:
					a = gamepad.ActionBack
				default:
					return false
				}
				return w.dispatchTVInput(gamepad.Event{Action: a, Device: w.InputDevice(), Pressed: true, Repeat: ev.Repeat}, true)
			}
			switch ev.Key {
			case ui.KeyLeft:
				g.move(-1)
			case ui.KeyRight:
				g.move(1)
			default:
				return false
			}
			return true
		})
		closePreview := func() { g.open.Set(false) }
		white := s.Hex("#FFFFFF")
		ui.Box().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Position(s.Relative), s.Align(s.Center), s.Justify(s.Center)).
			OnClick(closePreview).Children(func() {
			ui.Dynamic(func() {
				index := g.index.Get()
				slot := w.loadHeroArtwork(ctx, g.keys[index], true)
				ui.Show(func() bool { return slot.Get().Ready() }, func() {
					ui.Image(func() ui.ImageSource { return slot.Get().bmp }).Fit(ui.Contain).
						Label(fmt.Sprintf("%s %d", i18n.T("welcome.detail.stills"), index+1)).
						Style(s.Position(s.Absolute), s.Insets(0))
				}, func() {
					ui.Show(func() bool { return slot.Get().Loading() }, func() {
						artworkSpinner(32)
					}, func() {
						ui.Text(i18n.T("osc.preview.unavailable")).Style(s.TextColor(white), s.FontSize(16))
					})
				})
			})
		})
		button := func(label, icon string, action func()) ui.Element {
			b := ui.ButtonBase().Label(label).OnClick(action).
				MaterialFunc(func() ui.Material {
					if w.isReducedGlass() {
						return nil
					}
					return glass.Glass{
						Style:       glass.Regular,
						Tint:        s.RGBA(18, 20, 26, 0.42),
						Interactive: true,
					}
				})
			// A tooltip layer can intercept Back before it reaches the gallery.
			if !w.isBigScreenPeek() {
				b.Tooltip(label)
			}
			b.Style(
				s.Width(46), s.Height(46), s.Radius(23), s.Cursor(s.CursorPointer),
				s.Align(s.Center), s.Justify(s.Center), ui.Animate(studio.RowTransition),
				s.Dynamic(func() s.Attr {
					if w.isReducedGlass() {
						return s.Of(
							s.Background(white.Alpha(.12)),
							s.Hover(s.Background(white.Alpha(.22))),
						)
					}
					return s.Of(
						s.Background(s.Transparent),
						s.BorderWidth(0),
					)
				}),
			)
			b.Children(func() { welcomeLineIcon(icon, 21, 2, func(bool) s.Color { return white }) })
			return b
		}
		ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Gap(12)).Children(func() {
			if len(g.keys) > 1 {
				button(i18n.T("welcome.detail.prevStill"), "chevron-left", func() { g.move(-1) })
				ui.Text(func() string { return fmt.Sprintf("%d / %d", g.index.Get()+1, len(g.keys)) }).
					Style(s.MinWidth(68), s.TextAlign(s.Center), s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(white))
				button(i18n.T("welcome.detail.nextStill"), "chevron-right", func() { g.move(1) })
			}
			button(i18n.T("common.close"), "x", closePreview).AutoFocus()
		})
	})
}
