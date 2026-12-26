package welcome

import (
	"context"
	"html"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func (w *WelcomeWindow) renderPluginDetail(parent context.Context, section DetailSection, colors func() studio.Colors) {
	win := w.Window()
	if win == nil || section.LoadHTML == nil {
		return
	}
	content := ui.NewSignal[*mygo.WebView](nil)
	ctx, cancel := context.WithCancel(parent)
	ui.OnCleanup(func() {
		cancel()
		if view := content.Peek(); view != nil {
			view.Destroy()
		}
	})
	go func() {
		data, err := section.LoadHTML(ctx)
		if err != nil {
			return
		}
		w.poster.post(func() {
			if ctx.Err() != nil || win.IsDestroyed() {
				return
			}
			view, err := win.NewWebView(mygo.WebViewOptions{Page: mygo.PageOptions{Untrusted: true}})
			if err != nil {
				return
			}
			// Detail pages have no application bridge or access to the host origin.
			const policy = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'; script-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">`
			frame := `<iframe title="` + html.EscapeString(section.Title) + `" sandbox="allow-scripts" style="position:fixed;inset:0;width:100%;height:100%;border:0" srcdoc="` +
				html.EscapeString(policy+string(data)) + `"></iframe>`
			view.Page().LoadHTML(frame, "")
			content.Set(view)
		})
	}()
	ui.Dynamic(func() {
		if view := content.Get(); view != nil {
			studio.StudioCard(section.Title, colors, s.Of(s.Padding(12, studio.CardPadX), s.Align(s.Stretch), s.Gap(8)), func() {
				ui.Text(section.Title).Style(
					s.Width(s.Fill),
					s.FontSize(13),
					s.FontWeight(s.Semibold),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
				ui.WebView(view).Style(s.Width(s.Fill), s.Height(240))
			})
		}
	})
}
