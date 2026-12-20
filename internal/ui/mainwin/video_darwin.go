//go:build darwin

package mainwin

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/render"
)

func (w *MainWindow) renderStageVideo(c *ui.Context, stageSize ui.Reader[ui.Size]) {
	w.renderVideoPicture()
	if w.core == nil || !mygo.App.IsReady() {
		return
	}

	enabled := ui.NewSignal(w.cfg.Bool(config.KeyEnableHdrSupport))
	ui.OnCleanup(w.cfg.Subscribe(config.KeyEnableHdrSupport, func(config.Key, any) {
		c.Post(func() { enabled.Set(w.cfg.Bool(config.KeyEnableHdrSupport)) })
	}))
	ui.Show(func() bool {
		return enabled.Get() && w.snapSig.Get().VideoHDR && w.pipStatusSig.Get() == platform.PIPNotInPIP
	}, func() {
		engine := w.core.Engine
		visible := ui.NewSignal(false)
		underlay := ui.Box().PassThrough(true).
			Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0))
		underlay.Draw(func(p *ui.Painter, rect ui.Rect) {
			if visible.Peek() {
				p.Hole(rect, [4]float32{})
			}
		})

		var output *render.EDROutput
		alive := true
		layout := func() {
			stage, window := stageSize.Get(), c.Size().Get()
			scale := float64(c.Scale().Get())
			if output != nil && stage.Width > 0 && stage.Height > 0 {
				top := float64(max(float32(0), window.Height-stage.Height))
				output.Layout(0, top, float64(stage.Width), float64(stage.Height), float64(window.Height), scale)
			}
		}
		ui.Effect(layout)
		c.Post(func() {
			win := w.Window()
			if !alive || win == nil || win.IsDestroyed() {
				return
			}
			var err error
			output, err = engine.NewEDROutput(win.NativeHandle(), func(shown bool) {
				c.Post(func() {
					if alive {
						visible.Set(shown)
						underlay.Repaint()
					}
				})
			})
			if err != nil {
				logger.Logf(logger.General, logger.LevelDebug, "video EDR unavailable: %v", err)
				return
			}
			layout()
			engine.SetHDR(true)
		})
		ui.OnCleanup(func() {
			alive = false
			if output != nil {
				engine.SetHDR(false)
				output.Close()
				engine.SetViewportSize(0, 0, 1)
			}
		})
	})
}
