package welcome

import (
	"context"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func (w *WelcomeWindow) renderPluginDetail(parent context.Context, section DetailSection, colors func() studio.Colors) {
	surfID := firstNonEmptyStr(section.SurfaceID, section.ID)

	// Mode A: Native SDUI (SurfaceStyleStudio)
	if section.Mode == string(pluginui.SurfaceModeSDUI) || (section.Mode == "" && section.LoadHTML == nil) {
		if surf, ok := w.resolveSDUISurface(section.PluginID, surfID, section.ID); ok {
			studio.StudioCard(section.Title, colors, s.Of(s.Padding(12, studio.CardPadX), s.Align(s.Stretch), s.Gap(8)), func() {
				if section.Title != "" {
					ui.Text(section.Title).Style(
						s.Width(s.Fill),
						s.FontSize(13),
						s.FontWeight(s.Semibold),
						s.TextAlign(s.Start),
						s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
					)
				}
				pluginui.RenderSDUI(surf, w.sduiRenderContext(colors, section.PluginID, surf.SurfaceID, nil))
			})
			return
		}
		if section.LoadHTML == nil {
			return
		}
	}

	// Mode B: Unified sandboxed WebViewSurfaceHost (window.beeplayer, live CSS tokens, AutoHeight)
	// Also handles legacy DetailSection.LoadHTML with full backward compatibility.
	host := w.resolveWebViewHost(section.PluginID, surfID, section.Entry)
	initialH := float32(240)
	if host != nil && host.State().AutoHeight > 0 {
		initialH = pluginui.ClampAutoHeight(host.State().AutoHeight)
	}
	heightSig := ui.NewSignal(initialH)
	loadedSig := ui.NewSignal(section.LoadHTML == nil)

	createdLocally := false
	if host == nil {
		createdLocally = true
		host = pluginui.NewWebViewSurfaceHost(pluginui.SurfaceHostOptions{
			PluginID:     section.PluginID,
			SurfaceID:    surfID,
			VisualStyle:  pluginui.SurfaceStyleStudio,
			InitialTheme: w.effectiveThemeSnapshot(w.readThemePref(), true, pluginui.SurfaceStyleStudio),
			OnAutoHeight: func(px float32) {
				w.poster.post(func() {
					heightSig.Set(pluginui.ClampAutoHeight(px))
				})
			},
			OnNavigate: func(route string) {
				w.poster.post(func() {
					w.NavigatePluginRoute(route)
				})
			},
			OnMessage: func(name string, data any) {
				w.emitPluginAction(section.PluginID, surfID, name, map[string]any{"data": data})
			},
		})
		if pool := w.pluginSurfaces(); pool != nil && section.PluginID != "" && surfID != "" {
			pool.Register(host)
			createdLocally = false
		}
	}

	ctx, cancel := context.WithCancel(parent)
	var nativeWV *mygo.WebView
	ui.OnCleanup(func() {
		cancel()
		if pool := w.pluginSurfaces(); pool != nil && host.PluginID != "" && host.SurfaceID != "" {
			pool.MarkHidden(host.PluginID, host.SurfaceID)
		}
		if nativeWV != nil && !nativeWV.IsDestroyed() {
			nativeWV.Destroy()
		}
		if createdLocally {
			host.Dispose()
		}
	})

	if pool := w.pluginSurfaces(); pool != nil && host.PluginID != "" && host.SurfaceID != "" {
		_ = pool.MarkVisible(host.PluginID, host.SurfaceID)
	}

	ui.Effect(func() {
		host.SetTheme(w.currentThemeSnapshot(colors, pluginui.SurfaceStyleStudio))
	})

	if section.LoadHTML != nil {
		go func() {
			data, err := section.LoadHTML(ctx)
			if err != nil || ctx.Err() != nil {
				return
			}
			host.SetSimpleContent("", string(data))
			w.poster.post(func() {
				if ctx.Err() != nil {
					return
				}
				if win := w.Window(); win != nil && !win.IsDestroyed() && nativeWV == nil && !host.State().Mounted {
					if view, err := win.NewWebView(mygo.WebViewOptions{
						Page: mygo.PageOptions{
							Untrusted:     true,
							PreloadScript: host.PreloadScript(),
						},
					}); err == nil {
						nativeWV = view
						host.BindNativeHandle(&welcomeWebViewHandle{wv: view})
						view.Page().LoadHTML(host.RenderedHTML(), "")
					}
				}
				loadedSig.Set(true)
			})
		}()
	} else if win := w.Window(); win != nil && !win.IsDestroyed() && !host.State().Mounted {
		_ = host.MountInWindow(win)
	}

	ui.Dynamic(func() {
		_ = w.dataRev.Get()
		_ = w.pluginRev.Get()
		if !loadedSig.Get() {
			return
		}
		h := heightSig.Get()
		if ah := host.State().AutoHeight; ah > 0 {
			h = pluginui.ClampAutoHeight(ah)
		}
		studio.StudioCard(section.Title, colors, s.Of(s.Padding(12, studio.CardPadX), s.Align(s.Stretch), s.Gap(8)), func() {
			if section.Title != "" {
				ui.Text(section.Title).Style(
					s.Width(s.Fill),
					s.FontSize(13),
					s.FontWeight(s.Semibold),
					s.TextAlign(s.Start),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
			}
			var wv ui.NativeWebView = &ui.TestWebView{}
			if nativeWV != nil && !nativeWV.IsDestroyed() {
				wv = nativeWV
			}
			ui.WebView(wv).
				Label("Plugin Detail WebView " + firstNonEmptyStr(section.Title, surfID)).
				Style(s.Width(s.Fill), s.Height(h))
		})
	})
}
