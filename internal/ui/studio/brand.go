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

//go:embed assets/logo-mark.png
var brandLogoMarkPNG []byte

//go:embed assets/app-icon.png
var brandAppIconPNG []byte

//go:embed assets/vidbee.png
var companionVidBeePNG []byte

//go:embed assets/lmspeed.png
var companionLMSpeedPNG []byte

const brandWordmarkAspect float32 = 2480.0 / 448.0

var (
	brandWordmarkLightOnce sync.Once
	brandWordmarkLightBmp  *ui.Bitmap

	brandWordmarkDarkOnce sync.Once
	brandWordmarkDarkBmp  *ui.Bitmap

	brandLogoMarkOnce sync.Once
	brandLogoMarkBmp  *ui.Bitmap

	brandAppIconOnce sync.Once
	brandAppIconBmp  *ui.Bitmap

	companionVidBeeOnce sync.Once
	companionVidBeeBmp  *ui.Bitmap

	companionLMSpeedOnce sync.Once
	companionLMSpeedBmp  *ui.Bitmap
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

// BrandLogoMarkBitmap returns the lazily decoded standalone BeePlayer honey-gold
// bee-striped Play mark bitmap (transparent background, crisp on both light and dark).
func BrandLogoMarkBitmap() *ui.Bitmap {
	brandLogoMarkOnce.Do(func() {
		brandLogoMarkBmp = decodeBrandWordmark(brandLogoMarkPNG)
	})
	return brandLogoMarkBmp
}

// BrandLogoMark renders the standalone BeePlayer icon mark at size×size DIPs.
func BrandLogoMark(size float32) ui.Element {
	if size <= 0 {
		size = 40
	}
	return ui.Image(BrandLogoMarkBitmap()).
		Fit(ui.Contain).
		Label("BeePlayer Brand Logo").
		Style(
			s.Width(size),
			s.Height(size),
			s.NoShrink(true),
		)
}

// BrandAppIconBitmap returns the lazily decoded rounded-square BeePlayer app icon bitmap.
func BrandAppIconBitmap() *ui.Bitmap {
	brandAppIconOnce.Do(func() {
		brandAppIconBmp = decodeBrandWordmark(brandAppIconPNG)
	})
	return brandAppIconBmp
}

// CompanionVidBeeBitmap returns the lazily decoded VidBee companion app icon bitmap.
func CompanionVidBeeBitmap() *ui.Bitmap {
	companionVidBeeOnce.Do(func() {
		companionVidBeeBmp = decodeBrandWordmark(companionVidBeePNG)
	})
	return companionVidBeeBmp
}

// CompanionLMSpeedBitmap returns the lazily decoded LMSpeed companion app icon bitmap.
func CompanionLMSpeedBitmap() *ui.Bitmap {
	companionLMSpeedOnce.Do(func() {
		companionLMSpeedBmp = decodeBrandWordmark(companionLMSpeedPNG)
	})
	return companionLMSpeedBmp
}
