package studio

import (
	"bytes"
	_ "embed"
	"image/png"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

//go:embed assets/wordmark-light.png
var brandWordmarkLightPNG []byte

//go:embed assets/wordmark-dark.png
var brandWordmarkDarkPNG []byte

const brandWordmarkAspect float32 = 2480.0 / 448.0

var (
	brandWordmarkLightOnce sync.Once
	brandWordmarkLightBmp  *ui.Bitmap

	brandWordmarkDarkOnce sync.Once
	brandWordmarkDarkBmp  *ui.Bitmap
)

func decodeBrandWordmark(data []byte) *ui.Bitmap {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return ui.NewBitmap(img)
}

// BrandWordmarkBitmap returns the lazily decoded light or dark BeePlayer brand wordmark bitmap.
func BrandWordmarkBitmap(dark bool) *ui.Bitmap {
	if dark {
		brandWordmarkDarkOnce.Do(func() {
			brandWordmarkDarkBmp = decodeBrandWordmark(brandWordmarkDarkPNG)
		})
		return brandWordmarkDarkBmp
	}
	brandWordmarkLightOnce.Do(func() {
		brandWordmarkLightBmp = decodeBrandWordmark(brandWordmarkLightPNG)
	})
	return brandWordmarkLightBmp
}

// BrandWordmark renders the adaptive BeePlayer wordmark image that automatically switches
// between light and dark artwork whenever the active Kubai Studio color theme changes.
func BrandWordmark(colors func() Colors, height float32) ui.Element {
	if colors == nil {
		colors = func() Colors { return DarkColors }
	}
	if height <= 0 {
		height = 24
	}
	return ui.Image(func() ui.ImageSource {
		return BrandWordmarkBitmap(colors().Dark)
	}).
		Fit(ui.Contain).
		Label("BeePlayer Brand Logo").
		Style(
			s.Height(height),
			s.Width(height*brandWordmarkAspect),
			s.NoShrink(true),
		)
}
