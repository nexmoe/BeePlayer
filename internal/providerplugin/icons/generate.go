//go:build ignore

// Run with `go run generate.go` from this directory to regenerate the Kubai
// icons for subtitle services that have no high-resolution official app icon.
package main

import (
	"image"
	"image/color"
	"image/png"
	"log"
	"os"

	"github.com/egoist/mygo/style"
	"github.com/kubai087/kubai-icons/packages/mygo/kubai"
	"golang.org/x/image/draw"
)

func main() {
	for _, spec := range []struct {
		name   string
		icon   *kubai.Icon
		accent string
	}{
		{"assrt", kubai.Subtitles(), "#DC2626"},
		{"subf2m", kubai.Download(), "#0EA5E9"},
		{"subvault", kubai.Layers(), "#6366F1"},
	} {
		img := render(spec.icon, style.Hex(spec.accent))
		f, err := os.Create(spec.name + ".png")
		if err != nil {
			log.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			log.Fatal(err)
		}
		if err := f.Close(); err != nil {
			log.Fatal(err)
		}
	}
}

func render(icon *kubai.Icon, accent style.Color) image.Image {
	const size, width = 256, 148
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	bg := color.NRGBA{accent.R, accent.G, accent.B, 31}
	draw.Draw(dst, dst.Bounds(), image.NewUniform(bg), image.Point{}, draw.Src)

	src := icon.SVG(kubai.Options{Color: accent, Variant: kubai.Color}, false).Image(512, 512, nil)
	var bounds image.Rectangle
	for y := range src.Bounds().Dy() {
		for x := range src.Bounds().Dx() {
			if src.RGBAAt(x, y).A > 0 {
				bounds = bounds.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if bounds.Empty() {
		log.Fatalf("empty icon %s", icon.Name())
	}
	height := (bounds.Dy()*width + bounds.Dx()/2) / bounds.Dx()
	offset := image.Pt((size-width)/2, (size-height)/2)
	draw.CatmullRom.Scale(dst, image.Rect(0, 0, width, height).Add(offset), src, bounds, draw.Over, nil)
	return dst
}
