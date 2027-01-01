package studio

import (
	"bytes"
	_ "embed"
	"image"
	"image/png"
	"math"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

//go:embed assets/wordmark-light.png
var brandWordmarkLightPNG []byte

//go:embed assets/wordmark-dark.png
var brandWordmarkDarkPNG []byte

//go:embed assets/lettering-light.png
var brandLetteringLightPNG []byte

//go:embed assets/lettering-dark.png
var brandLetteringDarkPNG []byte

//go:embed assets/logo-mark.png
var brandLogoMarkPNG []byte

//go:embed assets/app-icon.png
var brandAppIconPNG []byte

//go:embed assets/vidbee.png
var companionVidBeePNG []byte

//go:embed assets/lmspeed.png
var companionLMSpeedPNG []byte

const (
	brandWordmarkAspect       float32 = 2480.0 / 448.0
	brandLetteringAspect      float32 = 2032.0 / 448.0
	brandLetteringMaskW               = 508
	brandLetteringMaskH               = 112
	brandLetteringShadowPad           = 36
	brandLetteringShadowSigma         = 10.0
)

var (
	brandWordmarkLightOnce sync.Once
	brandWordmarkLightBmp  *ui.Bitmap

	brandWordmarkDarkOnce sync.Once
	brandWordmarkDarkBmp  *ui.Bitmap

	brandLetteringLightOnce sync.Once
	brandLetteringLightBmp  *ui.Bitmap

	brandLetteringDarkOnce sync.Once
	brandLetteringDarkBmp  *ui.Bitmap

	brandLetteringShadowOnce sync.Once
	brandLetteringShadowBmp  *ui.Bitmap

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

// BrandLetteringBitmap returns the lazily decoded light or dark BeePlayer text-only
// wordmark bitmap.
func BrandLetteringBitmap(dark bool) *ui.Bitmap {
	if dark {
		brandLetteringDarkOnce.Do(func() {
			brandLetteringDarkBmp = decodeBrandWordmark(brandLetteringDarkPNG)
		})
		return brandLetteringDarkBmp
	}
	brandLetteringLightOnce.Do(func() {
		brandLetteringLightBmp = decodeBrandWordmark(brandLetteringLightPNG)
	})
	return brandLetteringLightBmp
}

// BrandLettering renders the adaptive BeePlayer text-only wordmark image that switches
// between light and dark artwork whenever the active Kubai Studio color theme changes.
func BrandLettering(colors func() Colors, height float32) ui.Element {
	if colors == nil {
		colors = func() Colors { return DarkColors }
	}
	if height <= 0 {
		height = 24
	}
	return ui.Image(func() ui.ImageSource {
		return BrandLetteringBitmap(colors().Dark)
	}).
		Fit(ui.Contain).
		Label("BeePlayer Brand Lettering").
		Style(
			s.Height(height),
			s.Width(height*brandLetteringAspect),
			s.NoShrink(true),
		)
}

// BrandLetteringShadowBitmap returns a lazily generated blurred silhouette bitmap
// matching the BeePlayer text wordmark geometry (with brandLetteringShadowPad padding
// around a 508×112 mask) for tintable drop shadows over busy backdrops.
func BrandLetteringShadowBitmap() *ui.Bitmap {
	brandLetteringShadowOnce.Do(func() {
		brandLetteringShadowBmp = buildBrandLetteringShadow(brandLetteringDarkPNG)
	})
	return brandLetteringShadowBmp
}

func buildBrandLetteringShadow(data []byte) *ui.Bitmap {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW <= 0 || srcH <= 0 {
		return nil
	}

	const (
		maskW = brandLetteringMaskW
		maskH = brandLetteringMaskH
		pad   = brandLetteringShadowPad
	)
	w := maskW + 2*pad
	h := maskH + 2*pad
	bufA := make([]float64, w*h)
	bufB := make([]float64, w*h)

	scaleX := srcW / maskW
	scaleY := srcH / maskH
	if scaleX < 1 {
		scaleX = 1
	}
	if scaleY < 1 {
		scaleY = 1
	}
	sampleAlpha := func(sx, sy int) float64 {
		switch m := img.(type) {
		case *image.NRGBA:
			return float64(m.NRGBAAt(b.Min.X+sx, b.Min.Y+sy).A) / 255.0
		case *image.RGBA:
			return float64(m.RGBAAt(b.Min.X+sx, b.Min.Y+sy).A) / 255.0
		default:
			_, _, _, a := img.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
			return float64(a) / 65535.0
		}
	}

	invSamples := 1.0 / float64(scaleX*scaleY)
	for y := 0; y < maskH; y++ {
		sy0 := y * srcH / maskH
		for x := 0; x < maskW; x++ {
			sx0 := x * srcW / maskW
			var sum float64
			for dy := 0; dy < scaleY; dy++ {
				sy := min(srcH-1, sy0+dy)
				for dx := 0; dx < scaleX; dx++ {
					sx := min(srcW-1, sx0+dx)
					sum += sampleAlpha(sx, sy)
				}
			}
			bufA[(y+pad)*w+(x+pad)] = sum * invSamples
		}
	}

	rad := int(math.Ceil(3.0 * brandLetteringShadowSigma))
	kernel := make([]float64, 2*rad+1)
	var ksum float64
	invTwoSigma2 := 1.0 / (2.0 * brandLetteringShadowSigma * brandLetteringShadowSigma)
	for i := -rad; i <= rad; i++ {
		wt := math.Exp(-float64(i*i) * invTwoSigma2)
		kernel[i+rad] = wt
		ksum += wt
	}
	for i := range kernel {
		kernel[i] /= ksum
	}

	// Horizontal blur pass: bufA -> bufB
	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			var acc float64
			for k := -rad; k <= rad; k++ {
				xx := x + k
				if xx >= 0 && xx < w {
					acc += bufA[row+xx] * kernel[k+rad]
				}
			}
			bufB[row+x] = acc
		}
	}
	// Vertical blur pass: bufB -> bufA
	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			var acc float64
			for k := -rad; k <= rad; k++ {
				yy := y + k
				if yy >= 0 && yy < h {
					acc += bufB[yy*w+x] * kernel[k+rad]
				}
			}
			bufA[row+x] = acc
		}
	}

	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for i, v := range bufA {
		if v <= 0 {
			continue
		}
		if v > 1 {
			v = 1
		}
		a := uint8(math.Round(v * 255.0))
		off := i * 4
		out.Pix[off+0] = a
		out.Pix[off+1] = a
		out.Pix[off+2] = a
		out.Pix[off+3] = a
	}
	return ui.NewBitmap(out)
}

// BrandLetteringWithShadow renders BrandLettering with a soft glyph-shaped drop shadow
// whenever shadow() returns true (e.g. when floating over the Home immersive hero and feed).
func BrandLetteringWithShadow(colors func() Colors, height float32, shadow func() bool) ui.Element {
	if colors == nil {
		colors = func() Colors { return DarkColors }
	}
	if height <= 0 {
		height = 24
	}
	if shadow == nil {
		return BrandLettering(colors, height)
	}
	return ui.Box().
		Role(ui.RoleNone).
		Style(
			s.Position(s.Relative),
			s.Height(height),
			s.Width(height*brandLetteringAspect),
			s.NoShrink(true),
		).Children(func() {
		ui.Dynamic(func() {
			if !shadow() {
				return
			}
			dark := colors().Dark
			bmp := BrandLetteringShadowBitmap()
			if bmp == nil {
				return
			}
			ui.Box().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(s.Position(s.Absolute), s.Insets(0)).
				Draw(func(p *ui.Painter, r ui.Rect) {
					padDip := float32(brandLetteringShadowPad) * r.H / float32(brandLetteringMaskH)
					offsetY := r.H * 0.055
					if dark {
						p.ImageRegion(bmp, ui.Rect{}, ui.Rect{
							X: r.X - padDip,
							Y: r.Y - padDip + offsetY,
							W: r.W + 2*padDip,
							H: r.H + 2*padDip,
						}, ui.ImageOptions{Tint: s.RGBA(0, 0, 0, 0.58)})
						p.ImageRegion(bmp, ui.Rect{}, ui.Rect{
							X: r.X - padDip,
							Y: r.Y - padDip,
							W: r.W + 2*padDip,
							H: r.H + 2*padDip,
						}, ui.ImageOptions{Tint: s.RGBA(0, 0, 0, 0.30)})
						return
					}
					p.ImageRegion(bmp, ui.Rect{}, ui.Rect{
						X: r.X - padDip,
						Y: r.Y - padDip,
						W: r.W + 2*padDip,
						H: r.H + 2*padDip,
					}, ui.ImageOptions{Tint: s.RGBA(255, 255, 255, 0.72)})
					p.ImageRegion(bmp, ui.Rect{}, ui.Rect{
						X: r.X - padDip,
						Y: r.Y - padDip + offsetY,
						W: r.W + 2*padDip,
						H: r.H + 2*padDip,
					}, ui.ImageOptions{Tint: s.RGBA(15, 23, 42, 0.12)})
				})
		})
		BrandLettering(colors, height)
	})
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

// BrandAppIconPNG provides the embedded icon for offscreen exports. Each
// worker decodes its own bitmap so it never shares the window's texture cache.
func BrandAppIconPNG() []byte { return brandAppIconPNG }

// BrandAppIconBitmap returns the lazily decoded rounded-square BeePlayer app icon bitmap.
func BrandAppIconBitmap() *ui.Bitmap {
	brandAppIconOnce.Do(func() {
		brandAppIconBmp = decodeBrandWordmark(brandAppIconPNG)
	})
	return brandAppIconBmp
}

// BrandAppIcon renders the rounded-square BeePlayer app icon at size×size DIPs.
func BrandAppIcon(size float32) ui.Element {
	if size <= 0 {
		size = 40
	}
	return ui.Image(BrandAppIconBitmap()).
		Fit(ui.Contain).
		Label("BeePlayer Brand Logo").
		Style(
			s.Width(size),
			s.Height(size),
			s.NoShrink(true),
		)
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
