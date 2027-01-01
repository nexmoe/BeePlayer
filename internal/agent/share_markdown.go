package agent

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent/markdownparser"
)

// Use the transcript's 15px prose at 140%, with inline formatting retained
// in the same layout that supplies the safe line breaks.
func (c *cardPainter) spans(in []parser.Inline) []ui.Span {
	var out []ui.Span
	var visit func(int, int, s.Attr)
	visit = func(start, end int, style s.Attr) {
		for i := start; i < end; i = in[i].Next {
			n := in[i]
			text, attr := n.Text, style
			switch n.Kind {
			case parser.Emphasis:
				attr = s.Of(style, s.Italic(true))
			case parser.Strong:
				attr = s.Of(style, s.FontWeight(s.Bold))
			case parser.Strikethrough:
				attr = s.Of(style, s.Strikethrough(true))
			case parser.Link:
				attr = s.Of(style, s.Underline(true))
			case parser.Code, parser.Math:
				attr = s.Of(style, s.Font("monospace"), s.FontSize(13*cardZoom), s.Background(c.ink.Alpha(.14)), s.Padding(1, 4), s.Radius(4))
			case parser.SoftBreak:
				text = " "
			case parser.LineBreak:
				text = "\n"
			}
			if n.Next > i+1 {
				visit(i+1, n.Next, attr)
			} else if text != "" {
				out = append(out, ui.Span{Text: text, Style: attr})
			}
		}
	}
	visit(0, len(in), s.Of())
	return out
}

// A trailing heading stays attached to the next media part.
func (c *cardPainter) markdown(doc *parser.Document) (endsWithHeading bool) {
	const body = 15 * cardZoom
	numbers := map[int]int{}
	var previous *parser.Block
	var after float32
	for i := 1; i < doc.Len(); i++ {
		b := doc.Block(i)
		parent := doc.Block(b.Parent)
		gap := after
		after = 16 * cardZoom
		switch b.Kind {
		case parser.Paragraph, parser.Heading, parser.TableRow, parser.CodeBlock, parser.MathBlock, parser.HTMLBlock, parser.ThematicBreak:
		default:
			after = gap
			continue
		}
		if b.Kind == parser.Heading {
			if previous != nil {
				gap = max(gap, []float32{0, 32, 28, 24, 20, 20, 20}[b.Level]*cardZoom)
			}
			after = []float32{0, 12, 10, 8, 8, 8, 8}[b.Level] * cardZoom
		}
		if previous != nil {
			switch {
			case previous.Kind == parser.Heading:
				c.y += gap // Keep the heading with the following line.
			case b.Kind == parser.TableRow && previous.Kind == parser.TableRow && previous.Parent == b.Parent:
				c.safe = append(c.safe, c.y)
			case parent.Kind == parser.Item && doc.Block(previous.Parent).Kind == parser.Item:
				c.gap(.3 * body)
			default:
				c.gap(gap)
			}
		}
		previous = b
		switch b.Kind {
		case parser.Paragraph, parser.Heading:
			base := c.style(body, 1.75, s.Regular)
			if b.Kind == parser.Heading {
				size := []float32{0, 20, 18, 16, 15, 15, 15}[b.Level] * cardZoom
				line := float32(24 * cardZoom)
				if b.Level < 3 {
					line = 28 * cardZoom
				}
				base = s.Of(c.style(size, line/size, s.Semibold), s.LetterSpacing(-.01*size))
			}
			x := float32(cardInset)
			quoted := false
			for j := b.Parent; j > 0; j = doc.Block(j).Parent {
				switch doc.Block(j).Kind {
				case parser.Quote:
					quoted = true
					x += body
				case parser.List:
					if doc.Block(j).Ordered {
						x += 1.6 * body
					} else {
						x += body
					}
				}
			}
			x = min(x, ShareCardWidth-cardInset-120)
			spans := c.spans(doc.Inlines(i))
			l := c.ShapeRichText(spans, base, ShareCardWidth-cardInset-x)
			ink := c.ink
			if quoted {
				c.Fill(ui.Rect{X: cardInset, Y: c.y, W: 3, H: l.Height}, ink.Alpha(.35), 1)
				ink = ink.Alpha(.8)
			}
			if parent.Kind == parser.Item && i == b.Parent+1 {
				list := doc.Block(parent.Parent)
				if list.Ordered || parent.Task != parser.NoTask {
					marker := fmt.Sprintf("%d.", list.Number+numbers[parent.Parent])
					numbers[parent.Parent]++
					if parent.Task == parser.Checked {
						marker = "☑"
					} else if parent.Task == parser.Unchecked {
						marker = "☐"
					}
					label := c.ShapeText(marker, base, 0)
					c.Text(label, x-label.Width-5, c.y, ink)
				} else {
					d := float32(.35 * body)
					c.Fill(ui.Rect{X: x - body, Y: c.y + (1.75*body-d)/2, W: d, H: d}, ink, d/2)
				}
			}
			c.TextSpans(l, spans, x, c.y, ink)
			if b.Kind != parser.Heading {
				c.lines(l, c.y)
			}
			c.y += l.Height
		case parser.ThematicBreak:
			c.Fill(ui.Rect{X: cardInset, Y: c.y, W: cardBody, H: 1}, c.ink.Alpha(.25), 0)
			c.y++
		case parser.CodeBlock, parser.MathBlock, parser.HTMLBlock:
			code := strings.TrimSuffix(doc.Lines(i), "\n")
			if diagram := c.req.Diagrams[code]; b.Language() == "mermaid" && diagram != nil {
				c.picture(diagram)
				continue
			}
			const pad = 12 * cardZoom
			l := c.ShapeText(code, s.Of(s.Font("monospace"), s.FontSize(13*cardZoom), s.LineHeight(1.6)), cardBody-2*pad)
			c.Fill(ui.Rect{X: cardInset, Y: c.y, W: cardBody, H: l.Height + 2*pad}, s.RGBA(0, 0, 0, .22), 8)
			c.Text(l, cardInset+pad, c.y+pad, c.ink)
			c.lines(l, c.y+pad)
			c.y += l.Height + 2*pad
		case parser.TableRow:
			c.tableRow(doc, i)
		}
	}
	return previous != nil && previous.Kind == parser.Heading
}

func (c *cardPainter) tableRow(doc *parser.Document, i int) {
	header := doc.Block(i).Header
	weight := s.Regular
	if header {
		weight = s.Semibold
	}
	var cells [][]ui.Span
	for j := range doc.Children(i) {
		cells = append(cells, c.spans(doc.Inlines(j)))
	}
	// A very wide table would leave less than one glyph per column.
	// Wrap its columns in groups instead of clipping the right edge.
	for len(cells) > 0 {
		n := min(len(cells), 8)
		col := float32(cardBody) / float32(n)
		var height float32
		layouts := make([]*ui.TextLayout, n)
		for j, spans := range cells[:n] {
			l := c.ShapeRichText(spans, c.style(13*cardZoom, 1.5, weight), col-20)
			height = max(height, l.Height+16)
			layouts[j] = l
		}
		if header {
			c.Fill(ui.Rect{X: cardInset, Y: c.y, W: cardBody, H: height}, s.RGBA(0, 0, 0, .18), 0)
		}
		for j, l := range layouts {
			c.TextSpans(l, cells[j], cardInset+float32(j)*col+10, c.y+8, c.ink)
		}
		c.y += height
		c.Fill(ui.Rect{X: cardInset, Y: c.y - 1, W: cardBody, H: 1}, c.ink.Alpha(.2), 0)
		cells = cells[n:]
	}
}
