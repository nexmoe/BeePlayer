package plugincmd

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/jpeg"

	"github.com/nexmoe/BeePlayer/internal/plugin"
	"golang.org/x/image/draw"
)

// Project the default locale and compact previews alongside the normalized
// manifest. Never substitute catalog data for paths in the reviewed package.
func addReleasePresentation(r *plugin.StoreRelease, preview *plugin.PackagePreview) error {
	view := preview.Presentation("")
	r.Description, r.Notes = view.Description, view.Changelog
	for i := 0; i < view.ScreenshotCount; i++ {
		img := view.Screenshot(i)
		if img == nil {
			return fmt.Errorf("invalid screenshot %q", preview.Manifest.Screenshots[i])
		}
		uri, err := previewURI(img)
		if err != nil {
			return err
		}
		r.Screenshots = append(r.Screenshots, uri)
	}
	return nil
}

// Limit each catalog preview to 256 KiB of JSON, including the base64
// expansion. Originals are only needed after the package is downloaded.
func previewURI(img image.Image) (string, error) {
	const prefix = "data:image/jpeg;base64,"
	src := img.Bounds()
	longest := max(src.Dx(), src.Dy())
	for side := min(longest, 1280); side > 0; side = side * 3 / 4 {
		dst := image.NewRGBA(image.Rect(0, 0, max(1, src.Dx()*side/longest), max(1, src.Dy()*side/longest)))
		draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, src, draw.Over, nil)
		var b bytes.Buffer
		if err := jpeg.Encode(&b, dst, &jpeg.Options{Quality: 87}); err != nil {
			return "", err
		}
		if base64.StdEncoding.EncodedLen(b.Len())+len(prefix) <= 256<<10 {
			return prefix + base64.StdEncoding.EncodeToString(b.Bytes()), nil
		}
	}
	return "", fmt.Errorf("screenshot cannot fit the catalog preview limit")
}
