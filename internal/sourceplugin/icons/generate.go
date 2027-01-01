//go:build ignore

// Run with go run generate.go from this directory.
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
		{"../bundles/cast/icon", kubai.Cast(), "#367CFF"},
		{"../bundles/danmaku/icon", kubai.Subtitles(), "#E14F85"},
		{"../bundles/skip-intro/icon", kubai.History(), "#0BA68F"},
		{"local", kubai.Folder(), "#F97316"},
		{"s3", kubai.CloudUpload(), "#F59E0B"},
		{"smb", kubai.Server(), "#5393FF"},
		{"webdav", kubai.Globe(), "#06B6D4"},
		{"nfs", kubai.HardDrive(), "#64748B"},
		{"sftp", kubai.Shield(), "#22C55E"},
		{"ftp", kubai.Network(), "#8B5CF6"},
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

	// Trim each SVG's own padding before centering the visible glyph.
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
