//go:build !darwin

package mainwin

import "github.com/egoist/mygo/ui"

func (w *MainWindow) renderStageVideo(_ *ui.Context, _ ui.Reader[ui.Size]) {
	w.renderVideoPicture()
}
