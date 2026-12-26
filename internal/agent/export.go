package agent

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/markdown/parser"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

var markdownEscape = strings.NewReplacer(
	"\\", "\\\\", "`", "\\`", "*", "\\*", "_", "\\_", "[", "\\[", "]", "\\]",
	"<", "\\<", ">", "\\>", "#", "\\#", "&", "&amp;", "~", "\\~",
)

func exportLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// FormatMarkdownExport builds a standalone Markdown document.
func FormatMarkdownExport(title, sourceURL, thinkingLabel, body string) string {
	var sections []string
	if title = exportLine(title); title != "" {
		sections = append(sections, "# "+markdownEscape.Replace(title))
	}
	if sourceURL = strings.TrimSpace(sourceURL); sourceURL != "" {
		if safeExportLink(sourceURL, false) && !strings.ContainsAny(sourceURL, "<> \t\r\n") {
			sections = append(sections, "Source: <"+sourceURL+">")
		} else {
			sections = append(sections, "Source: "+markdownEscape.Replace(exportLine(sourceURL)))
		}
	}
	if thinkingLabel = exportLine(thinkingLabel); thinkingLabel != "" {
		sections = append(sections, "*"+markdownEscape.Replace(thinkingLabel)+"*")
	}
	if body = strings.TrimSpace(body); body != "" {
		sections = append(sections, body)
	}
	if len(sections) == 0 {
		return ""
	}
	return strings.Join(sections, "\n\n") + "\n"
}

const printCSS = `
:root{color-scheme:light;--paper:#fff;--text:#22262d;--muted:#565e6c;--line:#d8dde5;--wash:#f1f3f7;--link:#1759a5}
:root.dark{color-scheme:dark;--paper:#181b22;--text:#eef0f5;--muted:#bec6d5;--line:#414856;--wash:#242934;--link:#9fc7ff}
@page{margin:17mm}
*{box-sizing:border-box}
html{background:var(--paper);color:var(--text);print-color-adjust:exact;-webkit-print-color-adjust:exact}
body{margin:0;font:11pt/1.55 system-ui,sans-serif;overflow-wrap:anywhere}
article{max-width:48rem;margin:auto}
header{border-bottom:1px solid var(--line);margin:0 0 1.4em;padding-bottom:.75em}
header p{color:var(--muted);margin:.3em 0}
h1,h2,h3,h4,h5,h6{line-height:1.2;break-after:avoid}
h1{font-size:24pt;margin:0 0 .5em}
a{color:var(--link)}
blockquote{margin:1em 0;border-inline-start:2px solid var(--line);padding-left:1em;color:var(--muted)}
pre,code{background:var(--wash);font-family:ui-monospace,monospace}
pre{border-radius:4px;padding:.8em;white-space:pre-wrap}
table{border-collapse:collapse;width:100%}
th,td{padding:.35em .6em;border-bottom:1px solid var(--line);text-align:start}
thead{display:table-header-group} tr,img{break-inside:avoid}
img{max-width:100%;max-height:220mm;object-fit:contain}
`

func safeExportLink(raw string, image bool) bool {
	raw = strings.TrimSpace(raw)
	if image {
		for _, prefix := range []string{"data:image/png;base64,", "data:image/jpeg;base64,", "data:image/gif;base64,", "data:image/webp;base64,"} {
			if strings.HasPrefix(strings.ToLower(raw), prefix) {
				return true
			}
		}
		return false
	}
	if strings.HasPrefix(raw, "#") {
		return true
	}
	if _, ok := ParseSeekURL(raw); ok {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return false
	}
	switch u.Scheme {
	case "http", "https":
		return u.Hostname() != ""
	case "mailto":
		return u.Opaque != ""
	}
	return false
}

// BuildPrintHTML renders Markdown as a self-contained document for WebView.PrintToPDF.
// Raster images can be supplied as data URLs.
func BuildPrintHTML(title, sourceURL, thinkingLabel, markdownBody string, dark bool) string {
	doc := parser.Parse(markdownBody)
	for i := 1; i < doc.Len(); i++ {
		if doc.Block(i).Kind == parser.HTMLBlock {
			// The HTML renderer escapes the content of code blocks.
			doc.Block(i).Kind = parser.CodeBlock
			continue
		}
		in := doc.Inlines(i)
		for j := range in {
			n := &in[j]
			switch n.Kind {
			case parser.HTML:
				n.Kind = parser.Text
			case parser.Link:
				if !safeExportLink(n.Dest, false) {
					n.Kind = parser.Text
					n.Text = parser.PlainText(in[j+1 : n.Next])
				}
			case parser.Image:
				if !safeExportLink(n.Dest, true) {
					n.Kind = parser.Text
					n.Text = parser.PlainText(in[j+1 : n.Next])
				}
			}
		}
	}

	class := "light"
	if dark {
		class = "dark"
	}
	title = strings.TrimSpace(title)
	pageTitle := title
	if pageTitle == "" {
		pageTitle = "BeePlayer"
	}
	var out strings.Builder
	fmt.Fprintf(&out, `<!doctype html><html class="%s"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'"><title>%s</title><style>%s</style></head><body><article>`,
		class, html.EscapeString(pageTitle), printCSS)
	sourceURL, thinkingLabel = strings.TrimSpace(sourceURL), strings.TrimSpace(thinkingLabel)
	if title != "" || sourceURL != "" || thinkingLabel != "" {
		out.WriteString("<header>")
		if title != "" {
			fmt.Fprintf(&out, "<h1>%s</h1>", html.EscapeString(title))
		}
		if sourceURL != "" {
			source := html.EscapeString(sourceURL)
			if safeExportLink(sourceURL, false) {
				fmt.Fprintf(&out, `<p>Source: <a href="%s">%s</a></p>`, source, source)
			} else {
				fmt.Fprintf(&out, "<p>Source: %s</p>", source)
			}
		}
		if thinkingLabel != "" {
			fmt.Fprintf(&out, "<p>%s</p>", html.EscapeString(thinkingLabel))
		}
		out.WriteString("</header>")
	}
	out.WriteString(doc.HTML())
	out.WriteString("</article></body></html>")
	return out.String()
}

// ShareCardRequest supplies the content and theme of a reply's share image.
// Width defaults to 1080 pixels. FontData optionally supplies a TrueType or
// OpenType font for scripts outside the embedded Go font's coverage.
type ShareCardRequest struct {
	Title         string
	SourceURL     string
	ThinkingLabel string
	MarkdownBody  string
	Dark          bool
	Width         int
	FontData      []byte
}

type cardLine struct {
	text string
	face font.Face
	ink  color.Color
	x, y int
}

// RenderShareCardPNG draws a wrapped, high-resolution share card using pure Go.
func RenderShareCardPNG(req ShareCardRequest) ([]byte, error) {
	width := req.Width
	if width == 0 {
		width = 1080
	}
	const maxPixels = 16 << 20
	if width < 240 || width > 2400 || len(req.MarkdownBody) > 2<<20 {
		return nil, errors.New("share card content or width exceeds supported bounds")
	}
	regularBytes, boldBytes := goregular.TTF, gobold.TTF
	if len(req.FontData) != 0 {
		regularBytes, boldBytes = req.FontData, req.FontData
	}
	regular, err := opentype.Parse(regularBytes)
	if err != nil {
		return nil, fmt.Errorf("parse share card font: %w", err)
	}
	bold, err := opentype.Parse(boldBytes)
	if err != nil {
		return nil, fmt.Errorf("parse share card heading font: %w", err)
	}
	scale := float64(width) / 1080
	newFace := func(f *opentype.Font, size float64) (font.Face, error) {
		return opentype.NewFace(f, &opentype.FaceOptions{Size: max(11, size*scale), DPI: 72, Hinting: font.HintingFull})
	}
	bodyFace, err := newFace(regular, 29)
	if err != nil {
		return nil, err
	}
	defer bodyFace.Close()
	headerFace, err := newFace(bold, 36)
	if err != nil {
		return nil, err
	}
	defer headerFace.Close()
	titleFace, err := newFace(bold, 52)
	if err != nil {
		return nil, err
	}
	defer titleFace.Close()
	metaFace, err := newFace(regular, 23)
	if err != nil {
		return nil, err
	}
	defer metaFace.Close()

	paper, ink, muted, accent := color.RGBA{249, 250, 253, 255}, color.RGBA{23, 30, 43, 255},
		color.RGBA{78, 91, 112, 255}, color.RGBA{49, 100, 223, 255}
	if req.Dark {
		paper, ink, muted, accent = color.RGBA{26, 30, 40, 255}, color.RGBA{242, 245, 249, 255},
			color.RGBA{184, 198, 221, 255}, color.RGBA{137, 183, 251, 255}
	}
	padding := max(16, int(64*scale))
	heightLimit := maxPixels / width
	y := padding
	var lines []cardLine
	add := func(text string, face font.Face, c color.Color, indent, gap int) {
		if strings.TrimSpace(text) == "" || y > heightLimit {
			return
		}
		metrics := face.Metrics()
		lineHeight := metrics.Height.Ceil() + max(2, int(8*scale))
		maxWidth := width - 2*padding - indent
		for logical := range strings.SplitSeq(text, "\n") {
			if logical == "" {
				y += lineHeight
			}
			for logical != "" && y <= heightLimit {
				line, rest := wrapCardLine(logical, face, maxWidth)
				lines = append(lines, cardLine{line, face, c, padding + indent, y + metrics.Ascent.Ceil()})
				logical = rest
				y += lineHeight
			}
			if y > heightLimit {
				break
			}
		}
		y += gap
	}

	add(strings.TrimSpace(req.Title), titleFace, ink, 0, padding/4)
	add(strings.TrimSpace(req.SourceURL), metaFace, muted, 0, padding/8)
	add(strings.TrimSpace(req.ThinkingLabel), metaFace, muted, 0, padding/4)

	doc := parser.Parse(req.MarkdownBody)
	for i := 1; i < doc.Len() && y <= heightLimit; i++ {
		block := doc.Block(i)
		switch block.Kind {
		case parser.Heading:
			add(parser.PlainText(doc.Inlines(i)), headerFace, ink, 0, padding/6)
		case parser.Paragraph:
			text := parser.PlainText(doc.Inlines(i))
			indent := 0
			if parent := doc.Block(block.Parent); parent.Kind == parser.Item {
				list := doc.Block(parent.Parent)
				indent = padding / 3
				if list.Ordered {
					n := list.Number
					for j := parent.Parent + 1; j < block.Parent; j = doc.Block(j).Next {
						n++
					}
					text = strconv.Itoa(n) + ". " + text
				} else {
					text = "• " + text
				}
			}
			add(text, bodyFace, ink, indent, padding/5)
		case parser.CodeBlock, parser.MathBlock:
			add(strings.TrimSuffix(doc.Lines(i), "\n"), metaFace, muted, padding/3, padding/4)
		case parser.TableRow:
			var cells []string
			for j := range doc.Children(i) {
				cells = append(cells, parser.PlainText(doc.Inlines(j)))
			}
			add(strings.Join(cells, "  |  "), bodyFace, ink, 0, padding/8)
		}
	}
	height := max(3*padding, y+padding)
	if height > heightLimit {
		return nil, errors.New("share card exceeds the maximum image size")
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), image.NewUniform(paper), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(0, 0, width, max(3, padding/8)), image.NewUniform(accent), image.Point{}, draw.Src)
	for _, line := range lines {
		d := font.Drawer{Dst: img, Src: image.NewUniform(line.ink), Face: line.face, Dot: fixed.P(line.x, line.y)}
		d.DrawString(line.text)
	}

	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, fmt.Errorf("encode share card: %w", err)
	}
	return out.Bytes(), nil
}

func wrapCardLine(text string, face font.Face, maxWidth int) (line, rest string) {
	var width fixed.Int26_6
	var previous rune
	lastSpace := -1
	for i, r := range text {
		next := width
		if i > 0 {
			next += face.Kern(previous, r)
		}
		advance, _ := face.GlyphAdvance(r)
		next += advance
		if next > fixed.I(maxWidth) {
			cut := i
			if lastSpace > 0 {
				cut = lastSpace
			} else if cut == 0 {
				_, cut = utf8.DecodeRuneInString(text)
			}
			return strings.TrimRightFunc(text[:cut], unicode.IsSpace), strings.TrimLeftFunc(text[cut:], unicode.IsSpace)
		}
		if unicode.IsSpace(r) {
			lastSpace = i
		}
		width = next
		previous = r
	}
	return text, ""
}
