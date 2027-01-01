// Adapted from VidBee's AgentShareImageDialog (MIT). See internal/agent/LICENSE-VidBee.
package agentpane

import (
	"image"
	"runtime"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type sharePreview struct {
	card  *agent.ShareCard
	tiles []*ui.Bitmap
}

type shareDialog struct {
	ctx                         *ui.Context
	workspace                   *Workspace
	preview                     *ui.Signal[*sharePreview]
	failed                      *ui.Signal[bool]
	busy                        *ui.Signal[string]
	menu, split                 *ui.Signal[bool]
	count                       *ui.Signal[string]
	stem                        string
	closed                      bool
	download, native            ui.Element
	surface, ink, border, hover s.Color
}

func (a *Workspace) renderShareCardDialog() {
	ui.Watch(a.shareDialogOpen.Get, func(open, _ bool) {
		if !open {
			a.shareRequest = agent.ShareCardRequest{}
		}
	})
	ui.DialogBase(a.shareDialogOpen, func(backdrop, panel ui.Element) {
		req := a.shareRequest
		d := &shareDialog{
			ctx: ui.Current(), workspace: a, preview: ui.NewSignal[*sharePreview](nil),
			failed: ui.NewSignal(false), busy: ui.NewSignal(""),
			menu: ui.NewSignal(false), split: ui.NewSignal(false), count: ui.NewSignal(""),
			stem:    shareFileStem(req.Title),
			surface: s.Hex("#000000"), ink: s.Hex("#e7e9ea"), border: s.Hex("#292a2b"), hover: s.Hex("#525252"),
		}
		if a.host.ChatScope != "" && !d.ctx.Theme().Dark {
			d.surface, d.ink, d.border, d.hover = s.Hex("#ffffff"), s.Hex("#101418"), s.Hex("#dedcd6"), s.Hex("#e5e5e5")
		}
		a.dismissShareChild = func() bool {
			if d.split.Peek() {
				if d.busy.Peek() == "" {
					d.split.Set(false)
				}
				return true
			}
			if d.menu.Peek() {
				d.menu.Set(false)
				return true
			}
			return false
		}
		ui.OnCleanup(func() { d.closed = true; a.dismissShareChild = nil })
		backdrop.Label("Share Card Dialog Backdrop").Style(s.Background(s.RGBA(0, 0, 0, .5)))
		panel.Label("Agent Share Card Dialog").Description(i18n.T("sidebar.agent.share.title")).Style(
			s.Direction(s.Vertical), s.Align(s.Center), s.Gap(20),
			s.Width(d.width),
			ui.Animate(studio.DialogTransition), s.Enter(s.Scale(.95), s.Opacity(0)), s.Exit(s.Scale(.95), s.Opacity(0)),
		)
		d.renderPreview()
		d.renderActions()
		d.renderSplitOptions()
		// A new dialog owns its own worker. A stale result can never replace
		// the preview after a close, remount, or switch to another reply.
		d.ctx.Post(func() {
			if d.closed {
				return
			}
			req.Diagrams = shareDiagrams(req.MarkdownBody)
			go d.prepare(req)
		})
	})
}

func (d *shareDialog) prepare(req agent.ShareCardRequest) {
	card, err := agent.RenderShareCard(req)
	if err != nil {
		d.ctx.Post(func() {
			if !d.closed {
				d.failed.Set(true)
			}
		})
		return
	}
	preview := &sharePreview{card: card}
	// Keep long previews below GPU texture limits. The full PNG remains
	// one continuous image regardless of the display's scale or viewport.
	b := card.Image.Bounds()
	for y := 0; y < b.Dy(); y += 4096 {
		r := image.Rect(0, y, b.Dx(), min(y+4096, b.Dy()))
		preview.tiles = append(preview.tiles, ui.NewBitmap(card.Image.SubImage(r)))
	}
	d.ctx.Post(func() {
		if !d.closed {
			d.preview.Set(preview)
		}
	})
}

func (d *shareDialog) width() float32 {
	return max(1, min(agent.ShareCardWidth, d.ctx.Size().Get().Width-32))
}

func (d *shareDialog) renderPreview() {
	height := func() float32 {
		h := float32(220)
		if v := d.preview.Get(); v != nil {
			b := v.card.Image.Bounds()
			h = d.width() * float32(b.Dy()) / float32(b.Dx())
		}
		size := d.ctx.Size().Get()
		return max(1, min(h, size.Height*.9-60, size.Height-d.ctx.SafeArea().Get().Bottom-76))
	}
	ui.ScrollView().Label("Agent Share Image Preview").Style(
		s.Width(s.Fill), s.Height(height), s.Radius(8), s.NoShrink(true),
		s.Shadow(s.BoxShadow{Y: 24, Blur: 80, Color: s.RGBA(0, 0, 0, .45)}),
	).Children(func() {
		ui.Show(func() bool { return d.preview.Get() != nil }, func() {
			for _, tile := range d.preview.Peek().tiles {
				w, h := tile.Size()
				ui.Image(tile).Fit(ui.FillBox).Style(s.Width(s.Fill), s.NoShrink(true),
					s.Height(func() float32 { return d.width() * float32(h) / float32(w) }))
			}
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(height), s.Align(s.Center), s.Justify(s.Center), s.Gap(10),
				s.Background(d.surface), s.TextColor(d.ink), s.Padding(16), s.FontSize(14)).Children(func() {
				ui.Show(d.failed.Get, func() {
					ui.Text(i18n.T("sidebar.agent.share.renderFailed"))
				}, func() {
					ui.Spinner().Style(s.Width(20), s.Height(20))
					ui.Text(i18n.T("sidebar.agent.share.rendering"))
				})
			})
		})
	})
}

func (d *shareDialog) locked() bool { return d.preview.Get() == nil || d.busy.Get() != "" }

func (d *shareDialog) pill(label, action string, fn func()) ui.Element {
	button := ui.ButtonBase().Label(label).Disabled(d.locked).Style(
		s.Direction(s.Horizontal), s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(40), s.Radius(20),
		s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			if d.width() < 360 && runtime.GOOS == "darwin" {
				return s.Of(s.Gap(4), s.FontSize(12))
			}
			return s.Of(s.Gap(8), s.FontSize(14))
		}),
		s.Background(d.surface.Alpha(.95)), s.BorderWidth(1), s.BorderColor(d.border.Alpha(.7)), s.TextColor(d.ink),
		s.Shadow(s.BoxShadow{Y: 10, Blur: 15, Spread: -3, Color: s.RGBA(0, 0, 0, .18)}),
		ui.Animate(chrome.ControlPress), s.Hover(s.Background(d.hover)), s.Pressed(s.Scale(.97)),
	)
	if fn != nil {
		button.OnClick(fn)
	}
	return button.Children(func() {
		ui.Show(func() bool { return d.busy.Get() == action }, func() {
			ui.Spinner().Style(s.Width(16), s.Height(16))
		}, func() {
			ui.Show(func() bool { return d.width() >= 300 || runtime.GOOS != "darwin" }, func() {
				ui.Icon(chrome.Icon(action)).Style(s.Width(16), s.Height(16), s.NoShrink(true))
			})
		})
		ui.Text(label).Role(ui.RoleNone).Style(s.FontWeight(s.Medium), s.SingleLine(true), s.MinWidth(0))
	})
}

func (d *shareDialog) renderActions() {
	ui.Row().Label("Agent Share Actions").Style(s.Width(s.Fill), s.Gap(8), s.Height(40), s.NoShrink(true)).Children(func() {
		d.pill(i18n.T("sidebar.agent.share.copyImage"), "copy", func() { d.perform("copy", 0) })
		d.download = d.pill(i18n.T("sidebar.agent.share.download"), "download", nil)
		menu := d.download.MenuBase(d.menu)
		menu.Popup(func(panel ui.Element) {
			full, split := i18n.T("sidebar.agent.share.downloadFull"), i18n.T("sidebar.agent.share.downloadSplit")
			width := float32(128)
			for _, label := range []string{full, split} {
				width = max(width, d.ctx.ShapeText(label, s.FontSize(14), 0).Width+30)
			}
			d.workspace.menuPanel(panel, ui.SideTop).Label("Agent Share Download Menu").Style(
				s.Width(func() float32 { return min(width, d.width()) }), s.Padding(4), s.Gap(1))
			item := func(label string, click func()) {
				menu.Item().Label(label).OnClick(click).Style(
					s.Width(s.Fill), s.Padding(7, 9), s.Radius(12), s.TextColor(d.ink), s.Cursor(s.CursorPointer),
					s.Hover(s.Background(d.hover.Alpha(0.5))), s.Focused(s.Background(d.hover.Alpha(0.5))),
				).Children(func() {
					ui.Text(label).Role(ui.RoleNone).Style(s.FontSize(14), s.LineHeight(1.4))
				})
			}
			item(full, func() { d.perform("download", 0) })
			item(split, func() { d.split.Set(true) })
		}, ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: 5, EdgeMargin: 8, SwallowOutside: true})
		if runtime.GOOS == "darwin" {
			d.native = d.pill(i18n.T("sidebar.agent.share.native"), "share", func() { d.perform("share", 0) })
		}
	})
}

func shareImageCount(raw string) (int, bool) {
	if strings.TrimSpace(raw) == "" {
		return 0, true
	}
	count, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 53)
	return int(count), err == nil && count > 0 && uint64(int(count)) == count
}

func (d *shareDialog) renderSplitOptions() {
	ui.Watch(d.split.Get, func(open, prev bool) {
		if open || !prev {
			return
		}
		if d.busy.Peek() != "" {
			d.split.Set(true)
			return
		}
		d.ctx.Post(func() {
			if !d.closed {
				d.download.Focus()
			}
		})
	})
	ui.DialogBase(d.split, func(back, panel ui.Element) {
		busy := func() bool { return d.busy.Get() != "" }
		valid := func() bool { _, ok := shareImageCount(d.count.Get()); return ok }
		confirm := func() {
			if count, ok := shareImageCount(d.count.Peek()); ok {
				d.perform("split", count)
			}
		}
		back.Style(s.Background(s.RGBA(0, 0, 0, .5)), s.PaddingBottom(func() float32 { return max(0, d.ctx.SafeArea().Get().Bottom) }))
		panel.Label("Agent Share Split Options").Style(s.Width(func() float32 { return min(384, d.width()) }),
			s.MaxHeight(func() float32 { return max(1, d.ctx.Size().Get().Height-d.ctx.SafeArea().Get().Bottom-32) }),
			s.Overflow(s.Scroll), s.Padding(24), s.Gap(24), s.Radius(10), s.Background(d.surface),
			s.BorderWidth(1), s.BorderColor(d.border), s.TextColor(d.ink), studio.DialogMotion(),
			s.Shadow(s.BoxShadow{Y: 8, Blur: 30, Color: s.RGBA(0, 0, 0, .25)}))
		ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.NoShrink(true)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(8)).Children(func() {
				ui.Text(i18n.T("sidebar.agent.share.downloadSplit")).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.FontSize(18), s.FontWeight(s.Semibold), s.LineHeight(1.25))
				ui.ButtonBase().Label(i18n.T("common.close")).Disabled(busy).OnClick(func() { d.split.Set(false) }).
					Style(s.Width(22), s.Height(22), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.TextColor(d.ink.Alpha(.7)), s.Hover(s.TextColor(d.ink))).Children(func() {
					ui.Icon(chrome.Icon("x")).Style(s.Width(16), s.Height(16))
				})
			})
			ui.Text(i18n.T("sidebar.agent.share.splitHint")).Style(s.Width(s.Fill), s.FontSize(14), s.LineHeight(1.45), s.TextColor(d.ink.Alpha(.65)))
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.NoShrink(true)).Children(func() {
			label := i18n.T("sidebar.agent.share.splitCount")
			ui.Text(label).Style(s.FontSize(14), s.FontWeight(s.Medium))
			input := ui.TextInputBase(d.count).Placeholder(i18n.T("sidebar.agent.share.automatic")).OnSubmit(confirm)
			input.Label(label).Invalid(func() bool { return !valid() }).Disabled(busy).Style(s.Width(s.Fill), s.Height(36), s.Padding(0, 12), s.FontSize(14),
				s.Background(d.surface), s.TextColor(d.ink), s.CaretColor(d.ink), s.PlaceholderColor(d.ink.Alpha(.55)), s.Radius(7), s.BorderWidth(1),
				s.Dynamic(func() s.Attr {
					if !valid() {
						return s.BorderColor(s.Hex("#ef4444"))
					}
					return s.Of(s.BorderColor(d.border), s.Focused(s.BorderColor(d.ink.Alpha(.6))))
				}))
			input.Focus()
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.NoShrink(true), s.Justify(s.End)).Children(func() {
			base := s.Of(s.Height(36), s.Padding(0, 14), s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.FontSize(14), s.FontWeight(s.Medium))
			cancel := i18n.T("common.cancel")
			ui.ButtonBase().Label(cancel).Disabled(busy).Style(base, s.TextColor(d.ink), s.BorderWidth(1), s.BorderColor(d.border), s.Hover(s.Background(d.hover))).
				OnClick(func() { d.split.Set(false) }).Children(func() { ui.Text(cancel) })
			ui.ButtonBase().Label(i18n.T("sidebar.agent.share.download")).Disabled(func() bool { return busy() || !valid() }).
				Style(base, s.Direction(s.Horizontal), s.Gap(8), s.Background(d.ink), s.TextColor(d.surface), s.Hover(s.Opacity(.9))).
				OnClick(confirm).Children(func() {
				ui.Show(busy, func() { ui.Spinner().Style(s.Width(16), s.Height(16)) })
				ui.Text(i18n.T("sidebar.agent.share.download"))
			})
		})
	})
}

func (d *shareDialog) notice(text string, failed bool) {
	kind := "success"
	if failed {
		kind = "error"
	}
	d.ctx.AddToast(ui.Toast{ID: "agent-share", Title: text, Type: kind, Timeout: 2400 * time.Millisecond})
}
