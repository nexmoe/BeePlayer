package platform

import (
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"

	imagedraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

func TestLiveText(t *testing.T) {
	t.Run("user selects readable text in the top half of a screenshot", func(t *testing.T) {
		// Given a screenshot with high-contrast text near the top.
		extras := NewPlatformExtras()
		if !extras.SupportsLiveText() {
			t.Skip("Apple Vision text recognition is unavailable")
		}
		small := image.NewRGBA(image.Rect(0, 0, 170, 70))
		draw.Draw(small, small.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		d := font.Drawer{Dst: small, Src: image.NewUniform(color.Black), Face: basicfont.Face7x13, Dot: fixed.P(12, 22)}
		d.DrawString("BEEPLAYER VIDEO")
		large := image.NewRGBA(image.Rect(0, 0, 850, 350))
		imagedraw.NearestNeighbor.Scale(large, large.Bounds(), small, small.Bounds(), draw.Src, nil)
		// When the user requests Live Text for the screenshot.
		regions, err := extras.RecognizeText(large.Pix, 850, 350)
		if err != nil {
			t.Fatal(err)
		}
		// Then Vision returns the text and a normalized top-left bounding box.
		for _, r := range regions {
			if strings.Contains(strings.ToUpper(r.Text), "VIDEO") &&
				r.X >= 0 && r.Y > 0 && r.Y+r.Height < 0.5 && r.Width > 0 && r.Height > 0 &&
				r.X+r.Width <= 1 && r.Confidence >= 0 && r.Confidence <= 1 {
				return
			}
		}
		t.Fatalf("recognized regions %+v", regions)
	})
}
