package windows

import (
	"bytes"
	_ "embed"
	"image/png"
	"sync"

	"github.com/egoist/mygo/ui"
)

//go:embed assets/beeplayer.png
var brandBeePlayerPNG []byte

var (
	brandLogoOnce   sync.Once
	brandBeePlayerBm *ui.Bitmap
)

func brandBeePlayerBitmap() *ui.Bitmap {
	brandLogoOnce.Do(func() {
		img, err := png.Decode(bytes.NewReader(brandBeePlayerPNG))
		if err != nil {
			return
		}
		brandBeePlayerBm = ui.NewBitmap(img)
	})
	return brandBeePlayerBm
}
