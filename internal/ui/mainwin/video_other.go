//go:build !darwin || ios

package mainwin

import "github.com/egoist/mygo/ui"

func (w *MainWindow) renderStageVideo(c *ui.Context, stageSize ui.Reader[ui.Size]) {
	w.renderVideoPicture()
	w.renderStageUnderlay(c, stageSize, nil, w.goos == "windows")
}
