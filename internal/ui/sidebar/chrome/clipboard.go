package chrome

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func CopyText(ctx *ui.Context, text string) {
	if text == "" {
		return
	}
	if ctx != nil {
		ctx.WriteClipboard(text)
		return
	}
	if mygo.App.IsReady() {
		mygo.Clipboard.WriteText(text)
	}
}
