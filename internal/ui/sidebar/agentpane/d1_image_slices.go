// Adapted from Alma desktop-native/internal/app/d1_image_slices.go (53ed35a2f).
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package agentpane

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/harness"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// Long images (ecab774a, src/components/ai-elements/image-slices.ts).
//
// A normal image fits in 2000×2000. A long one (a scrolling screenshot, a
// chat log) squeezed into that box came out a few dozen pixels wide, and no
// model could read it. A long image is sent as a run of ordinary-shaped
// slices instead, each at a readable width, overlapping a little so no line
// of text is cut in half.

// d1ImageSlice is one slice: a source rectangle and the size it is drawn at.
type d1ImageSlice struct {
	SX, SY, SW, SH float64
	Width, Height  int
}

const (
	// d1ImageBox is the most a whole image keeps, each way: what every
	// provider takes in a request with many images (Claude refuses one over
	// 2000 there). It was 1024, so a photo lost most of its pixels before a
	// model saw it, and an edit of it came back as small (Discord: midou).
	d1ImageBox    = 2000
	d1SliceBox    = 1024 // a slice's drawn short side
	d1SliceAspect = 2.5  // longer than this (long/short), an image is sliced
	d1SliceLong   = 1536 // a slice's drawn long side
	d1SliceOver   = 64   // drawn pixels each slice repeats from the one before
	d1SliceMax    = 8
	// d1SliceWhole: an image no longer than this goes whole. Its slices
	// would be two 1536s overlapping by most of their length: the same
	// picture twice (Discord: humorce, a screenshot of the composer sent as
	// two).
	d1SliceWhole = 2048
	// d1SliceWide is the same for an image wider than it is tall: whole, it
	// still keeps half its size, and a Retina screenshot as wide as the
	// screen reads well at half. Cut, a strip of a window went out as its
	// left and its right, two pictures of half a sentence each (Discord:
	// xiaoyumuxi).
	d1SliceWide = 2 * d1ImageBox
	// d1ImageBytes is the most one part weighs: Claude takes 5 MB of base64.
	d1ImageBytes = 3_700_000
)

// jsRound is Math.round.
func d1JSRound(v float64) int { return int(math.Floor(v + 0.5)) }

// d1PlanImageSlices is planImageSlices.
func d1PlanImageSlices(width, height int) []d1ImageSlice {
	w, h := float64(width), float64(height)
	long, short := math.Max(w, h), math.Min(w, h)
	if short <= 0 {
		return nil
	}
	vertical := h >= w
	whole := func(scale float64) []d1ImageSlice {
		return []d1ImageSlice{{SW: w, SH: h, Width: d1JSRound(w * scale), Height: d1JSRound(h * scale)}}
	}
	most := float64(d1SliceWhole)
	if !vertical {
		most = d1SliceWide
	}
	if fit := math.Min(1, d1ImageBox/long); long/short <= d1SliceAspect || long <= most {
		return whole(fit)
	}
	step := float64(d1SliceLong - d1SliceOver)
	scale := math.Min(1, d1SliceBox/short)
	if most := d1SliceLong + step*(d1SliceMax-1); long*scale > most {
		scale = most / long
	}
	drawnLong := long * scale
	if drawnLong <= d1SliceLong {
		return whole(scale)
	}
	count := int(math.Ceil((drawnLong - d1SliceOver) / step))
	drawnShort := d1JSRound(short * scale)
	out := make([]d1ImageSlice, 0, count)
	for i := 0; i < count; i++ {
		// Spread evenly, so every seam overlaps the same (at least the overlap).
		start := float64(i) * (drawnLong - d1SliceLong) / float64(count-1)
		from, span := start/scale, d1SliceLong/scale
		if vertical {
			out = append(out, d1ImageSlice{SY: from, SW: w, SH: span, Width: drawnShort, Height: d1SliceLong})
		} else {
			out = append(out, d1ImageSlice{SX: from, SW: span, SH: h, Width: d1SliceLong, Height: drawnShort})
		}
	}
	return out
}

// d1ImagePart is one compressed slice, ready to upload: JPEG, or PNG when
// it has transparent pixels.
type d1ImagePart struct {
	Data      []byte
	MediaType string
	Thumb     image.Image
}

// d1CompressSlices is compressAndUploadImage's canvas half: the image cut
// as planned, each part drawn at its size and encoded JPEG q90, with a
// 80px object-cover thumbnail for its chip.
func d1CompressSlices(data []byte) ([]d1ImagePart, error) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if o := exifOrientation(data); o > 1 {
		src = orient(cmpScale(src, src.Bounds().Dx(), src.Bounds().Dy()), o)
	}
	b := src.Bounds()
	slices := d1PlanImageSlices(b.Dx(), b.Dy())
	if len(slices) == 0 {
		return nil, fmt.Errorf("image has no size")
	}
	out := make([]d1ImagePart, 0, len(slices))
	for _, s := range slices {
		x0, y0 := b.Min.X+d1JSRound(s.SX), b.Min.Y+d1JSRound(s.SY)
		r := image.Rect(x0, y0, min(b.Max.X, x0+max(1, d1JSRound(s.SW))), min(b.Max.Y, y0+max(1, d1JSRound(s.SH))))
		var part image.Image = src
		if r != b {
			if si, ok := src.(interface {
				SubImage(image.Rectangle) image.Image
			}); ok {
				part = si.SubImage(r)
			}
		}
		nw, nh := max(1, s.Width), max(1, s.Height)
		scaled := cmpScale(part, nw, nh)
		enc, mt, err := d1EncodePart(scaled)
		for err == nil && len(enc) > d1ImageBytes && min(nw, nh) > 1 {
			// A transparent photo is a PNG of many megabytes: smaller, until
			// a provider takes it.
			nw, nh = max(1, nw*3/4), max(1, nh*3/4)
			scaled = cmpScale(part, nw, nh)
			enc, mt, err = d1EncodePart(scaled)
		}
		if err != nil {
			return nil, err
		}
		side := min(nw, nh)
		tx, ty := (nw-side)/2, (nh-side)/2
		thumb := cmpScale(scaled.SubImage(image.Rect(tx, ty, tx+side, ty+side)), min(80, side), min(80, side))
		out = append(out, d1ImagePart{Data: enc, MediaType: mt, Thumb: thumb})
	}
	return out, nil
}

// d1EncodePart is a drawn part as it is uploaded. JPEG has no alpha: a
// transparent PNG (a logo, a stamp, a sticker) came out black where it was
// clear (Discord: Percy), so it stays a PNG.
func d1EncodePart(img *image.RGBA) ([]byte, string, error) {
	var buf bytes.Buffer
	if d1HasAlpha(img) {
		err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&buf, img)
		return buf.Bytes(), "image/png", err
	}
	err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90})
	return buf.Bytes(), "image/jpeg", err
}

// d1SliceName is a long image's part name: "<base> (i of n).jpg", .png
// for a PNG part.
func d1SliceName(name string, i, n int, mediaType string) string {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	if base == "" {
		base = "image"
	}
	ext := "jpg"
	if mediaType == "image/png" {
		ext = "png"
	}
	return fmt.Sprintf("%s (%d of %d).%s", base, i+1, n, ext)
}

// d1HasAlpha: some pixel is not fully opaque.
func d1HasAlpha(img *image.RGBA) bool {
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 0xff {
			return true
		}
	}
	return false
}

func cmpScale(src image.Image, nw, nh int) *image.RGBA {
	b := src.Bounds()
	rgba, ok := src.(*image.RGBA)
	if !ok || rgba.Rect.Min != (image.Point{}) {
		rgba = image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(rgba, rgba.Rect, src, b.Min, draw.Src)
	}
	w, h := rgba.Rect.Dx(), rgba.Rect.Dy()
	if w == nw && h == nh {
		return rgba
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		sy0, sy1 := y*h/nh, max((y+1)*h/nh, y*h/nh+1)
		for x := 0; x < nw; x++ {
			sx0, sx1 := x*w/nw, max((x+1)*w/nw, x*w/nw+1)
			var r, g, bl, al, n uint32
			for sy := sy0; sy < sy1; sy++ {
				o := sy*rgba.Stride + sx0*4
				for sx := sx0; sx < sx1; sx++ {
					r += uint32(rgba.Pix[o])
					g += uint32(rgba.Pix[o+1])
					bl += uint32(rgba.Pix[o+2])
					al += uint32(rgba.Pix[o+3])
					o += 4
					n++
				}
			}
			d := y*dst.Stride + x*4
			dst.Pix[d], dst.Pix[d+1], dst.Pix[d+2], dst.Pix[d+3] = uint8(r/n), uint8(g/n), uint8(bl/n), uint8(al/n)
		}
	}
	return dst
}

// w4SliceRe reads d1SliceName's "<base> (i of n).jpg".
var w4SliceRe = regexp.MustCompile(`^(.*) \((\d+) of (\d+)\)\.(jpg|png)$`)

// w4GroupSlices folds a long image's parts back into the one chip the
// composer showed when it was pasted (cmpUploadParts): editing the message
// listed "image (1 of 2)" and "image (2 of 2)" as two images (Lifesign).
// The parts go out again as they came, in its place.
func w4GroupSlices(atts []harness.ImageAttachment) []harness.ImageAttachment {
	var out []harness.ImageAttachment
	for i := 0; i < len(atts); {
		m := w4SliceRe.FindStringSubmatch(atts[i].Name)
		n, _ := strconv.Atoi(safeIdx(m, 3))
		if m == nil || m[2] != "1" || n < 2 || n > len(atts)-i {
			out = append(out, atts[i])
			i++
			continue
		}
		whole := true
		for k := 1; k < n; k++ {
			if nm := atts[i+k].Name; nm != d1SliceName(m[1]+".x", k, n, "image/jpeg") && nm != d1SliceName(m[1]+".x", k, n, "image/png") {
				whole = false
				break
			}
		}
		if !whole {
			out = append(out, atts[i])
			i++
			continue
		}
		at := atts[i]
		at.Name = m[1]
		for k := 0; k < n; k++ {
			at.SliceIDs = append(at.SliceIDs, atts[i+k].ID)
		}
		out = append(out, at)
		i += n
	}
	return out
}

func safeIdx(m []string, i int) string {
	if i < len(m) {
		return m[i]
	}
	return ""
}

// Orientation from Alma third_party/mygo/ui/bitmap.go, Copyright (c) 2026 MyGo contributors (MIT).
func exifOrientation(jpg []byte) int {
	if len(jpg) < 4 || jpg[0] != 0xff || jpg[1] != 0xd8 {
		return 0
	}
	for i := 2; i+4 <= len(jpg); {
		if jpg[i] != 0xff {
			return 0
		}
		marker, size := jpg[i+1], int(binary.BigEndian.Uint16(jpg[i+2:]))
		if marker == 0xda || size < 2 || i+2+size > len(jpg) { // the image data starts
			return 0
		}
		seg := jpg[i+4 : i+2+size]
		if marker == 0xe1 && len(seg) > 14 && string(seg[:6]) == "Exif\x00\x00" {
			return tiffOrientation(seg[6:])
		}
		i += 2 + size
	}
	return 0
}

// tiffOrientation reads the Orientation tag of the first IFD of TIFF data.
func tiffOrientation(t []byte) int {
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 0
	}
	ifd := int(bo.Uint32(t[4:]))
	if ifd < 8 || ifd+2 > len(t) {
		return 0
	}
	n := int(bo.Uint16(t[ifd:]))
	for e := ifd + 2; e+12 <= len(t) && n > 0; e, n = e+12, n-1 {
		if bo.Uint16(t[e:]) == 0x0112 && bo.Uint16(t[e+2:]) == 3 { // Orientation, a SHORT
			if o := int(bo.Uint16(t[e+8:])); o >= 1 && o <= 8 {
				return o
			}
			return 0
		}
	}
	return 0
}

// orient turns and flips img as EXIF orientation o says it is to show.
func orient(img *image.RGBA, o int) *image.RGBA {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	out := make([]byte, 4*dw*dh)
	for y := range dh {
		for x := range dw {
			var sx, sy int
			switch o {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			default:
				sx, sy = x, y
			}
			copy(out[4*(y*dw+x):4*(y*dw+x)+4], img.Pix[4*(sy*w+sx):])
		}
	}
	return &image.RGBA{Pix: out, Stride: dw * 4, Rect: image.Rect(0, 0, dw, dh)}
}

func prepareImage(data []byte) ([]d1ImagePart, error) {
	if len(data) > composerImageMaxBytes {
		return nil, fmt.Errorf("image exceeds 10 MiB")
	}
	if !imgDecodable(data) {
		converted, err := osTranscodeJPEG(data)
		if err != nil {
			return nil, err
		}
		data = converted
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 64000000/cfg.Height {
		return nil, fmt.Errorf("invalid image or more than 64 megapixels")
	}
	return d1CompressSlices(data)
}

const composerImageMaxBytes = 10 << 20

func readComposerImage(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, composerImageMaxBytes+1))
	if len(data) > composerImageMaxBytes {
		return nil, fmt.Errorf("image exceeds 10 MiB")
	}
	return data, err
}
