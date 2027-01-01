// Poster layout and cover color adapted from VidBee (MIT). See LICENSE-VidBee.
package agent

import (
	"bytes"
	"errors"
	"fmt"
	"hash/fnv"
	"image"
	"image/png"
	"math"
	"net/url"
	"os"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent/markdownparser"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Use the same logical dimensions for preview, full PNG and numbered pages.
const (
	ShareCardWidth = 540
	cardInset      = 32
	cardBody       = ShareCardWidth - 2*cardInset
	cardPadding    = 36
	cardZoom       = 1.4
	cardMaxPixels  = 32 << 20
)

// ShareCardRequest is a snapshot of a single reply, including only the user
// turn that led to it. Width is the output pixel width. Auto uses 2x, or
// 1x for replies that would exceed the image budget at 2x.
type ShareCardRequest struct {
	Title, SourceByline, SourceURL string
	ThinkingLabel, MarkdownBody    string
	UserPrompt                     []ui.Span
	Cover, LogoPNG                 []byte
	ThinkingIcon                   *ui.SVG
	Diagrams                       map[string]*ui.Bitmap
	Artifacts                      []ArtifactRef
	RunID                          string
	Dark                           bool
	Width                          int
	FontData                       []byte
}

// ShareCard keeps the exact pixels previewed and the measured page breaks.
// The PNG is only encoded when first copied, saved or shared.
type ShareCard struct {
	Image              *image.RGBA
	safe, preferred    []int
	footerTop, padding int
	encode             func() ([]byte, error)
}

func (c *ShareCard) PNG() ([]byte, error) { return c.encode() }

func RenderShareCardPNG(req ShareCardRequest) ([]byte, error) {
	card, err := RenderShareCard(req)
	if err != nil {
		return nil, err
	}
	return card.PNG()
}

type sharePart struct {
	doc     *parser.Document
	photo   *ui.Bitmap
	caption string
}

// Decode only artwork and owned artifacts. Markdown URLs never trigger reads.
func sharePicture(raw []byte, maxWidth int) image.Image {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > cardMaxPixels/cfg.Height {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	if cfg.Width <= maxWidth && cfg.Height <= 2*maxWidth {
		return img
	}
	scale := min(float64(maxWidth)/float64(cfg.Width), float64(maxWidth*2)/float64(cfg.Height))
	out := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(cfg.Width)*scale)), max(1, int(float64(cfg.Height)*scale))))
	draw.ApproxBiLinear.Scale(out, out.Bounds(), img, img.Bounds(), draw.Src, nil)
	return out
}

func shareArtwork(path string, width int) *ui.Bitmap {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 32<<20 {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if img := sharePicture(raw, width); img != nil {
		return ui.NewBitmap(img)
	}
	return nil
}

func shareParts(req ShareCardRequest) []sharePart {
	var parts []sharePart
	photos := make(map[string]*ui.Bitmap)
	for _, part := range SplitResponseMedia(req.MarkdownBody, req.Artifacts, req.RunID, req.RunID != "") {
		if art := part.Artifact; art != nil {
			caption := strings.TrimSpace(part.Caption)
			if caption == "" {
				caption = art.Name
			}
			clock := func(t float64) string { return fmt.Sprintf("%d:%02d", int(t)/60, int(t)%60) }
			caption = strings.TrimSpace(caption + "  " + clock(art.StartSec))
			if art.EndSec > art.StartSec {
				caption += "–" + clock(art.EndSec)
			}
			path := art.PosterPath
			if path == "" && art.Kind == "image" {
				path = art.FilePath
			}
			if _, seen := photos[path]; !seen && path != "" {
				photos[path] = shareArtwork(path, req.Width)
			}
			parts = append(parts, sharePart{caption: caption, photo: photos[path]})
		} else if text := strings.TrimSpace(part.Text); text != "" {
			parts = append(parts, sharePart{doc: parser.Parse(text)})
		}
	}
	return parts
}

// VidBee samples 16x16 pixels, ignoring transparent padding and capping
// luminance at 38% so that white text remains legible.
func shareFill(cover image.Image) s.Color {
	wash := s.Hex("#d09468")
	if cover == nil {
		return wash
	}
	tile := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	draw.BiLinear.Scale(tile, tile.Bounds(), cover, cover.Bounds(), draw.Src, nil)
	var r, g, b, n float64
	for i := 0; i < len(tile.Pix); i += 4 {
		if tile.Pix[i+3] < 16 {
			continue
		}
		r += float64(tile.Pix[i])
		g += float64(tile.Pix[i+1])
		b += float64(tile.Pix[i+2])
		n++
	}
	if n == 0 {
		return wash
	}
	k := min(1/n, 255*.38/(.2126*r+.7152*g+.0722*b))
	return s.RGB(uint8(math.Round(r*k)), uint8(math.Round(g*k)), uint8(math.Round(b*k)))
}

type cardPainter struct {
	*ui.Painter
	req             ShareCardRequest
	cover, logo     *ui.Bitmap
	fill, ink       s.Color
	font            string
	parts           []sharePart
	y               float32
	safe, preferred []float32
}

// RenderShareCard uses MyGo's isolated text system so font fallback, CJK
// shaping and line wrapping work on the render worker as in the chat.
func RenderShareCard(req ShareCardRequest) (*ShareCard, error) {
	autoWidth := req.Width == 0
	if autoWidth {
		req.Width = 2 * ShareCardWidth
	}
	if req.Width < 240 || req.Width > 2400 || len(req.MarkdownBody) > 2<<20 {
		return nil, errors.New("share card content or width exceeds supported bounds")
	}
	c := cardPainter{req: req, ink: s.Hex("#ffffff")}
	if len(req.FontData) > 0 {
		h := fnv.New64a()
		_, _ = h.Write(req.FontData)
		c.font = fmt.Sprintf("share-%x", h.Sum64())
		if err := ui.RegisterFont(req.FontData, c.font); err != nil {
			return nil, err
		}
	}
	cover := sharePicture(req.Cover, ShareCardWidth)
	c.fill = shareFill(cover)
	if cover != nil {
		c.cover = ui.NewBitmap(cover)
	} else if !req.Dark {
		c.fill = s.Hex("#f9fafd")
		c.ink = s.Hex("#171e2b")
	}
	if len(req.LogoPNG) > 0 {
		c.logo, _ = ui.DecodeBitmap(req.LogoPNG)
	}
	if c.req.SourceByline == "" {
		if u, err := url.Parse(req.SourceURL); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
			c.req.SourceByline = strings.TrimPrefix(u.Hostname(), "www.")
		}
	}
	c.parts = shareParts(req)
	scale := float32(req.Width) / ShareCardWidth
	// The first pass measures the same text on a clipped surface before
	// allocating the full image. Both passes use logical card coordinates.
	var height int
	ui.RenderDraw(4, 4, scale, func(p *ui.Painter, _ ui.Rect) {
		measure := c
		measure.Painter = p
		measure.content()
		height = int(math.Ceil(float64(measure.y + 32 + 20 + 28 + cardPadding)))
	})
	// The preview and the split exporter need the full content. Keep the
	// same logical layout and reduce only pixel density for long answers.
	width := req.Width
	if autoWidth && height > cardMaxPixels/(4*ShareCardWidth) {
		width = ShareCardWidth
		scale = 1
	}
	if height <= 0 || math.Ceil(float64(height)*float64(scale)) > float64(cardMaxPixels/width) {
		return nil, errors.New("share card exceeds the maximum image size")
	}
	img := ui.RenderDraw(ShareCardWidth, height, scale, func(p *ui.Painter, box ui.Rect) {
		c.Painter = p
		p.Fill(box, c.fill, 0)
		c.content()
		c.footer()
	})
	px := func(y float32) int { return int(math.Round(float64(y * scale))) }
	breaks := func(gaps []float32) []int {
		var result []int
		for _, y := range gaps {
			if v := px(y); v > 0 && v < px(c.y) && (len(result) == 0 || v > result[len(result)-1]) {
				result = append(result, v)
			}
		}
		return result
	}
	return &ShareCard{Image: img, footerTop: px(c.y), padding: px(cardPadding), safe: breaks(c.safe), preferred: breaks(c.preferred),
		encode: sync.OnceValues(func() ([]byte, error) {
			var buf bytes.Buffer
			err := png.Encode(&buf, img)
			return buf.Bytes(), err
		}),
	}, nil
}

func (c *cardPainter) style(size, leading float32, weight s.Weight) s.Attr {
	return s.Of(s.Font(c.font), s.FontSize(size), s.LineHeight(leading), s.FontWeight(weight))
}

func (c *cardPainter) gap(space float32) {
	y := c.y + space/2
	c.safe = append(c.safe, y)
	c.preferred = append(c.preferred, y)
	c.y += space
}

func (c *cardPainter) lines(l *ui.TextLayout, top float32) {
	for i, line := range l.Lines {
		if i > 0 {
			c.safe = append(c.safe, top+line.Y)
		}
	}
}

func (c *cardPainter) content() {
	c.y = cardPadding
	if c.cover != nil || c.req.Title != "" || c.req.SourceByline != "" {
		c.header()
		c.gap(32)
	}
	if len(c.req.UserPrompt) > 0 {
		const padX, padY = 16 * cardZoom, 8 * cardZoom
		l := c.ShapeRichText(c.req.UserPrompt, c.style(14*cardZoom, 1.625, s.Regular), cardBody*.8-2*padX)
		w, h := l.Width+2*padX, l.Height+2*padY
		x := ShareCardWidth - cardInset - w
		c.Fill(ui.Rect{X: x, Y: c.y, W: w, H: h}, c.ink.Alpha(.14), min(h/2, 24*cardZoom))
		c.TextSpans(l, c.req.UserPrompt, x+padX, c.y+padY, c.ink.Alpha(.9))
		c.lines(l, c.y+padY)
		c.y += h
		c.gap(24 * cardZoom)
	}
	if label := c.req.ThinkingLabel; label != "" {
		const size = 14 * cardZoom
		x := float32(cardInset)
		ink := c.ink.Alpha(.7)
		if c.req.ThinkingIcon != nil {
			c.Icon(c.req.ThinkingIcon, ui.Rect{X: x, Y: c.y + size*.1875, W: size, H: size}, ink)
			x += size + 6*cardZoom
		}
		l := c.ShapeText(label, c.style(size, 1.375, s.Regular), ShareCardWidth-cardInset-x)
		c.Text(l, x, c.y, ink)
		c.y += l.Height + 16*cardZoom
	}
	keepNext := false
	for i, part := range c.parts {
		if keepNext {
			c.y += 16 * cardZoom
			keepNext = false
		} else if i > 0 {
			c.gap(16 * cardZoom)
		}
		if part.doc != nil {
			keepNext = c.markdown(part.doc)
			continue
		}
		if part.photo != nil {
			c.picture(part.photo)
			c.y += 8 * cardZoom
		}
		if part.caption != "" {
			l := c.ShapeText(part.caption, c.style(12*cardZoom, 1.5, s.Regular), cardBody)
			c.Text(l, cardInset, c.y, c.ink.Alpha(.55))
			c.y += l.Height
		}
	}
}

func (c *cardPainter) picture(b *ui.Bitmap) {
	w, h := b.Size()
	scale := min(float32(cardBody)/float32(w), float32(cardBody*2)/float32(h))
	r := ui.Rect{W: float32(w) * scale, H: float32(h) * scale, Y: c.y}
	r.X = (ShareCardWidth - r.W) / 2
	c.Clip(r, 3, func() { c.Image(b, r, ui.Contain) })
	c.y += r.H
}

func (c *cardPainter) header() {
	x := float32(cardInset)
	var cover ui.Rect
	if c.cover != nil {
		w, h := c.cover.Size()
		cover = ui.Rect{X: x, W: min(240, 72*float32(w)/float32(h)), H: 72}
		x += cover.W + 20
	}
	width := ShareCardWidth - cardInset - x
	var title, byline *ui.TextLayout
	var th, bh float32
	if text := exportLine(c.req.Title); text != "" {
		title = c.ShapeText(text, s.Of(c.style(18, 1.375, s.Semibold), s.MaxLines(2), s.Ellipsis("…")), width)
		th = title.Height
	}
	if text := exportLine(c.req.SourceByline); text != "" {
		byline = c.ShapeText(text, s.Of(c.style(13, 1.375, s.Regular), s.MaxLines(1), s.Ellipsis("…")), width)
		bh = byline.Height
		if th > 0 {
			th += 4
		}
	}
	height := max(cover.H, th+bh)
	if c.cover != nil {
		cover.Y = c.y + (height-cover.H)/2
		c.Shadow(cover, 3, 0, 1, 3, 0, s.RGBA(0, 0, 0, .12))
		c.Clip(cover, 3, func() {
			c.Fill(cover, s.RGBA(0, 0, 0, .2), 0)
			c.Image(c.cover, cover, ui.Contain)
		})
	}
	top := c.y + (height-th-bh)/2
	if title != nil {
		c.Text(title, x, top, c.ink)
	}
	if byline != nil {
		c.Text(byline, x, top+th, c.ink.Alpha(.65))
	}
	c.y += height
}

func (c *cardPainter) footer() {
	y := c.y + 32
	c.Fill(ui.Rect{X: (ShareCardWidth - 48) / 2, Y: y, W: 48, H: 1}, c.ink.Alpha(.3), 0)
	y += 20
	prefix := c.ShapeText("Made with", c.style(20, 1, s.Regular), 0)
	name := c.ShapeText("BeePlayer", c.style(20, 1, s.Semibold), 0)
	gap := float32(8)
	if c.logo != nil {
		gap += 28 + 8
	}
	x := (ShareCardWidth - prefix.Width - gap - name.Width) / 2
	c.Text(prefix, x, y+(28-prefix.Height)/2, c.ink.Alpha(.65))
	if c.logo != nil {
		r := ui.Rect{X: x + prefix.Width + 8, Y: y, W: 28, H: 28}
		c.Clip(r, 4, func() { c.Image(c.logo, r, ui.Contain) })
	}
	c.Text(name, x+prefix.Width+gap, y+(28-name.Height)/2, c.ink.Alpha(.85))
}
