// Derived from MyGo v1.0.0-beta.15 and Alma’s MyGo Markdown patches. See LICENSE and THIRD_PARTY_LICENSES.md.
package markdown

import (
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/nexmoe/BeePlayer/internal/agent/markdownparser"
)

// tableState keeps a table's column widths, which only grow while the
// table is being written, so that its columns do not jump as its cells
// fill, and the widths of its cells' text, by the cells' rows.
type tableState struct {
	widths, mins *ui.Signal[[]float32]
	cells        map[*blockRow]cellWidth
	// buf is where a sync measures the widths.
	buf []float32
}

// cellWidth is the width of a cell's text as it was at a revision.
type cellWidth struct {
	rev            uint32
	end            int
	width, minimum float32
}

// syncTable makes a table's rows and cells follow it, and its columns'
// widths their cells': as wide as their widest, up to
// Theme.TableMaxColumn, beyond which they wrap.
func (st *viewState) syncTable(r *blockRow, j int, base spanStyle) {
	d := st.doc
	th := &st.th
	b := d.Block(j)
	ts := r.tab
	if ts == nil {
		ts = &tableState{mins: ui.NewSignalFunc[[]float32](nil, slices.Equal), widths: ui.NewSignalFunc[[]float32](nil, slices.Equal), cells: map[*blockRow]cellWidth{}}
		r.tab = ts
	}
	cols := len(b.Align)
	padX := th.em(th.TableCellPadding[0])
	maxW := th.em(th.TableMaxColumn)
	// The widths are measured in the table's buffer, and become the
	// columns' only as they change.
	widths := slices.Grow(ts.buf[:0], cols)[:cols]
	clear(widths)
	mins := make([]float32, cols)
	// A table that ends the document stays open once written.
	writing := b.Open && d.Streaming()
	if writing {
		copy(widths, ts.widths.Peek())
	}
	ts.buf = widths
	rows := st.kidsOf(r)
	for k := j + 1; k < b.Next; k = d.Block(k).Next {
		row := st.rowOf(r, k)
		if row.number == nil {
			row.number = ui.NewSignal(0)
		}
		row.number.Set(rows.n)
		rb := d.Block(k)
		s := base
		s.size = 14
		if rb.Header {
			s.size = 13
			s.weight = th.StrongWeight
			s.color = th.Muted
		}
		cells := st.kidsOf(row)
		for cell := k + 1; cell < rb.Next && cells.n < cols; cell = d.Block(cell).Next {
			cr := st.rowOf(row, cell)
			if cr.number == nil {
				cr.number, cr.plain = ui.NewSignal(0), ui.NewSignal("")
			}
			cr.number.Set(cells.n)
			built := st.syncPara(cr, cell, s)
			cb := d.Block(cell)
			cw, ok := ts.cells[cr]
			if !ok || built && (cw.rev != cb.Revision() || cw.end != cb.End || cb.Healed() || !cr.para.fading) {
				// As wide as what the cell shows: its spans, code in its
				// own font, and its objects.
				cw = cellWidth{rev: cb.Revision(), end: cb.End}
				cw.width, cw.minimum = st.measure(&cr.para, s)
				ts.cells[cr] = cw
			}
			k := cells.n
			widths[k] = max(widths[k], min(cw.width, maxW)+2*padX+1)
			mins[k] = max(mins[k], min(min(cw.width, cw.minimum)+2*padX+1, widths[k]))
			cells.add(cr)
		}
		st.setKids(row, &cells)
		rows.add(row)
	}
	st.setKids(r, &rows)
	for cr := range ts.cells {
		if cr.pass != st.pass {
			delete(ts.cells, cr)
		}
	}
	ts.mins.Set(mins)
	if !slices.Equal(widths, ts.widths.Peek()) {
		ts.widths.Set(slices.Clone(widths))
	}
}

// measure returns the intrinsic and min-content widths. Alma measures the
// latter by wrapping at one pixel without splitting unbreakable words.
func (st *viewState) measure(p *para, s spanStyle) (float32, float32) {
	th := &st.th
	spans := p.spans
	if len(p.objects) > 0 {
		// An object is as wide as it draws.
		spans = slices.Clone(spans)
		for _, pc := range p.pieces {
			if pc.obj > 0 {
				spans[pc.end-1].ObjectWidth = p.objects[pc.obj-1].w
			}
		}
	}
	attrs := style.Of(style.Font(th.Font), style.FontSize(s.size), style.FontWeight(s.weight))
	natural := st.c.ShapeRichText(spans, attrs, 0).Width
	least := ui.ShapeRichTextWith(spans, attrs, ui.TextShape{Width: 1, NoBreakWords: true}).Width
	return natural, least
}

// Adapted from Alma third_party/mygo/ui/markdown/table.go. The grid
// shrinks to fit down to each column's longest word, then scrolls.
func (st *viewState) table(r *blockRow) {
	th, ts := &st.th, r.tab
	padX, padY := th.em(th.TableCellPadding[0]), th.em(th.TableCellPadding[1])
	body := func() {
		sc := ui.Column().Style(style.Width(style.Fill), style.Overflow(style.ScrollX), style.Align(style.Start))
		size := sc.Size()
		widths := ui.NewMemoFunc(func() []float32 {
			widths := ts.widths.Get()
			w := size.Get().Width
			var sum float32
			for _, v := range widths {
				sum += v
			}
			if w <= 0 || sum <= w {
				return widths
			}
			mins := ts.mins.Get()
			if len(mins) != len(widths) {
				return widths
			}
			fit := slices.Clone(widths)
			// Distribute remaining space in proportion to intrinsic widths.
			fixed := make([]bool, len(widths))
			for left := w; sum > left && sum > 0; {
				changed := false
				ratio := left / sum
				for i, v := range widths {
					if !fixed[i] && v*ratio < mins[i] {
						fixed[i] = true
						fit[i] = mins[i]
						sum -= v
						left -= mins[i]
						changed = true
					}
				}
				if !changed {
					for i, v := range widths {
						if !fixed[i] {
							fit[i] = max(mins[i], v*ratio)
						}
					}
					break
				}
			}
			return fit
		}, slices.Equal)
		sc.Children(func() {
			ui.Column().Style(style.NoShrink(true)).Role(ui.RoleTable).Children(func() {
				ui.For(kidsSignal(r), rowKey, func(row *blockRow) {
					header := row.key.header
					ui.Row().Role(ui.RoleRow).Style(style.Dynamic(func() style.Attr {
						edge := th.TableBorder.Alpha(.5)
						if row.number.Get() == 1 {
							edge = th.TableBorder
						}
						top := float32(1)
						if header {
							top = 0
						}
						return style.Of(style.Align(style.Stretch), style.BorderWidth(top, 0, 0, 0), style.BorderColor(edge))
					})).Children(func() {
						ui.For(kidsSignal(row), rowKey, func(cell *blockRow) {
							role, sz := ui.RoleCell, float32(14)
							if header {
								role, sz = ui.RoleColumnHeader, 13
							}
							ui.Column().Role(role).Style(style.Dynamic(func() style.Attr {
								w := float32(0)
								if k, ws := cell.number.Get(), widths.Get(); k < len(ws) {
									w = ws[k]
								}
								return style.Of(style.Width(w), style.NoShrink(true), style.Padding(padY, padX))
							})).Children(func() {
								align := style.Start
								switch cell.key.align {
								case parser.AlignCenter:
									align = style.Center
								case parser.AlignRight:
									align = style.End
								}
								st.text(cell, style.Of(style.TextAlign(align), style.FontSize(sz), style.LineHeight(1.55)))
							})
						})
					})
				})
			})
		})
	}
	if st.o.Table != nil {
		st.o.Table(st.doc, r.i, body)
	} else {
		body()
	}
}

// spansText returns the text of spans.
func spansText(spans []ui.Span) string {
	n := 0
	for _, s := range spans {
		n += len(s.Text)
	}
	b := make([]byte, 0, n)
	for _, s := range spans {
		b = append(b, s.Text...)
	}
	return string(b)
}
