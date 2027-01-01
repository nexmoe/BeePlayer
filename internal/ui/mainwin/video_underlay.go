package mainwin

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/render"
)

type stageUnderlayFallback func(window uintptr, notify func(bool)) (render.UnderlayHost, error)

func (w *MainWindow) setVideoUnderlayActive(active bool) { w.underlayActive.Set(active) }

func (w *MainWindow) renderStageUnderlay(c *ui.Context, stageSize ui.Reader[ui.Size], fallback stageUnderlayFallback, embed bool) {
	if w.core == nil || !mygo.App.IsReady() {
		return
	}
	ui.OnCleanup(platform.SetPlaybackWindow(w.Window()))
	mode := ui.NewSignal(readEnum(w.cfg, config.KeyRenderMode, config.RenderModeAuto))
	hdrEnabled := ui.NewSignal(w.cfg.Bool(config.KeyEnableHdrSupport))
	ui.OnCleanup(w.cfg.Subscribe(config.KeyRenderMode, func(config.Key, any) {
		c.Post(func() { mode.Set(readEnum(w.cfg, config.KeyRenderMode, config.RenderModeAuto)) })
	}))
	ui.OnCleanup(w.cfg.Subscribe(config.KeyEnableHdrSupport, func(config.Key, any) {
		c.Post(func() { hdrEnabled.Set(w.cfg.Bool(config.KeyEnableHdrSupport)) })
	}))
	ui.Show(func() bool {
		snap := w.structSnapSig.Get()
		if len(snap.VideoTracks) == 0 || (snap.State != model.StatePlaying && snap.State != model.StatePaused) ||
			w.pipStatusSig.Get() != platform.PIPNotInPIP || snap.InMiniPlayer {
			return false
		}
		// P5 still needs the GPU reshaping path when HDR output is off.
		return wantsVideoUnderlay(mode.Get(), snap.DoviProfile == 5 || hdrEnabled.Get() && snap.WantsHDR())
	}, func() {
		engine := w.core.Engine
		var host render.UnderlayHost
		alive, usingFallback := true, false
		visible := ui.NewSignal(false)
		allowed := ui.NewSignal(true)
		fill := s.Of(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0))
		hole := ui.Box().PassThrough(true).Style(fill)
		hole.Draw(func(p *ui.Painter, rect ui.Rect) {
			if allowed.Peek() && visible.Peek() && (!embed || usingFallback) {
				p.Hole(rect, [4]float32{})
			}
		})
		ui.Show(func() bool { return embed && allowed.Get() && visible.Get() && !usingFallback }, func() {
			if view, ok := host.(render.EmbeddedUnderlay); ok {
				ui.NativeView(view.PlatformView()).PassThrough(true).Style(fill)
			}
		})
		ui.Effect(func() {
			snap := w.structSnapSig.Get()
			allowed.Set(snap.DoviProfile != 5 || snap.VideoOutput.Range != "" && snap.VideoOutput.Range != "blocked")
			hole.Repaint()
		})
		setVisible := func(shown bool) {
			visible.Set(shown)
			w.setVideoUnderlayActive(shown)
			hole.Repaint()
		}
		layout := func() {
			stage, window := stageSize.Get(), c.Size().Get()
			scale := float64(c.Scale().Get())
			if host != nil && stage.Width > 0 && stage.Height > 0 {
				y := float64(max(float32(0), window.Height-stage.Height))
				host.Layout(0, y, float64(stage.Width), float64(stage.Height), float64(window.Height), scale)
			}
		}
		ui.Effect(layout)
		ui.Effect(func() {
			hdr := hdrEnabled.Get() && w.structSnapSig.Get().WantsHDR()
			if host != nil {
				host.SetHDR(hdr)
			}
		})
		startFallback := func(window uintptr) {
			if usingFallback || fallback == nil || !hdrEnabled.Peek() || !w.snapSig.Peek().WantsHDR() {
				return
			}
			usingFallback = true
			if host != nil {
				host.Close()
				host = nil
			}
			h, err := fallback(window, func(shown bool) {
				c.Post(func() {
					if alive && usingFallback {
						setVisible(shown)
					}
				})
			})
			if err != nil {
				return
			}
			host = h
			layout()
			host.SetHDR(true)
		}
		// The capability probe can communicate with native libraries and with
		// a Wayland compositor. Keep it off the window's event thread.
		c.Post(func() {
			win := w.Window()
			if !alive || win == nil || win.IsDestroyed() {
				return
			}
			window := win.NativeHandle()
			go func() {
				h, err := render.NewNativeUnderlay(engine, func(shown bool) {
					c.Post(func() {
						if !alive || usingFallback {
							return
						}
						setVisible(shown)
						if !shown {
							startFallback(window)
						}
					})
				})
				c.Post(func() {
					if !alive || win.IsDestroyed() {
						if h != nil {
							h.Close()
						}
						return
					}
					if err != nil {
						startFallback(window)
						return
					}
					host = h
					host.SetHDR(hdrEnabled.Peek() && w.snapSig.Peek().WantsHDR())
					if err := host.Attach(window); err != nil {
						host.Close()
						host = nil
						startFallback(window)
						return
					}
					layout()
				})
			}()
		})
		ui.OnCleanup(func() {
			alive = false
			w.setVideoUnderlayActive(false)
			if host != nil {
				host.Close()
			}
		})
	})
}

func wantsVideoUnderlay(mode config.RenderMode, hdr bool) bool {
	return mode == config.RenderModeNativeUnderlay || (mode == config.RenderModeAuto && hdr)
}
