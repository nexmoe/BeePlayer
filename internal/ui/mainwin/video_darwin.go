//go:build darwin && !ios

package mainwin

import (
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/render"
)

func (w *MainWindow) renderStageVideo(c *ui.Context, stageSize ui.Reader[ui.Size]) {
	w.renderVideoPicture()
	w.renderStageUnderlay(c, stageSize, func(window uintptr, notify func(bool)) (render.UnderlayHost, error) {
		return w.core.Engine.NewEDRUnderlay(window, notify)
	}, false)
}
