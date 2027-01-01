// Adapted from Alma desktop-native/internal/app (messages_md_mermaid.go, messages_md_blocks.go).
// Copyright (c) 2025-2026 yetone (MIT License).
// Native mindmap renderer added for BeePlayer's VidBee create-mindmap skill.

package agentpane

import (
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

// ---- Flowchart / Graph ----

type merNode struct {
	id, shape string
	text      merText
	w, h      float32
	layer     int
	order     float32
	x, y      float32
	defined   bool
	// Optional compartment rows for classDiagram / erDiagram
	titleText merText
	rows      []merText
	kind      string // "", "start", "end", "class", "er"
}

type merEdge struct {
	from, to      *merNode
	label         merText
	hasLabel      bool
	dotted, thick bool
	head, tail    bool
	lane          float32
}

type merFlow struct {
	nodes map[string]*merNode
	list  []*merNode
	edges []*merEdge
}

func (f *merFlow) node(id string) *merNode {
	if n := f.nodes[id]; n != nil {
		return n
	}
	n := &merNode{id: id, shape: "rect"}
	f.nodes[id] = n
	f.list = append(f.list, n)
	return n
}

func merIDRune(r byte) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r >= 0x80
}

var merShapes = []struct{ open, close, shape string }{
	{"(((", ")))", "circle"}, {"((", "))", "circle"}, {"([", "])", "stadium"}, {"[[", "]]", "subroutine"},
	{"[(", ")]", "cylinder"}, {"{{", "}}", "hexagon"}, {"[/", "/]", "rect"}, {"[\\", "\\]", "rect"},
	{"[/", "\\]", "rect"}, {"[\\", "/]", "rect"}, {"[", "]", "rect"}, {"(", ")", "round"}, {"{", "}", "diamond"}, {">", "]", "flag"},
}

func (f *merFlow) parseNode(src string, i int) (*merNode, int, bool) {
	j := i
	for j < len(src) && merIDRune(src[j]) {
		j++
	}
	for j < len(src) && src[j] == '-' && j+1 < len(src) && merIDRune(src[j+1]) {
		j++
		for j < len(src) && merIDRune(src[j]) {
			j++
		}
	}
	if j == i {
		return nil, i, false
	}
	n := f.node(src[i:j])
	for _, sh := range merShapes {
		if !strings.HasPrefix(src[j:], sh.open) {
			continue
		}
		rest := src[j+len(sh.open):]
		end := -1
		if strings.HasPrefix(strings.TrimSpace(rest), "\"") {
			q := strings.IndexByte(rest, '"')
			if k := strings.IndexByte(rest[q+1:], '"'); k >= 0 {
				if e := strings.Index(rest[q+1+k+1:], sh.close); e >= 0 {
					end = q + 1 + k + 1 + e
				}
			}
		} else {
			end = strings.Index(rest, sh.close)
		}
		if end < 0 {
			return nil, i, false
		}
		n.text = merShape(merUnquote(rest[:end]), 12.5, 500)
		n.shape, n.defined = sh.shape, true
		j += len(sh.open) + end + len(sh.close)
		break
	}
	if strings.HasPrefix(src[j:], ":::") {
		j += 3
		for j < len(src) && merIDRune(src[j]) {
			j++
		}
	}
	return n, j, true
}

func merSkipSpace(src string, i int) int {
	for i < len(src) && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	return i
}

func (f *merFlow) parseLink(src string, i int) (*merEdge, int, bool) {
	e := &merEdge{}
	j := i
	if j < len(src) && (src[j] == '<' || src[j] == 'x' || src[j] == 'o') && j+1 < len(src) && (src[j+1] == '-' || src[j+1] == '=') {
		e.tail = src[j] == '<'
		j++
	}
	k := j
	for k < len(src) && (src[k] == '-' || src[k] == '=' || src[k] == '.') {
		k++
	}
	run := src[j:k]
	if len(run) < 2 && !(len(run) == 1 && k < len(src) && src[k] == '>') {
		return nil, i, false
	}
	if k < len(src) && (src[k] == '>' || src[k] == 'x' || src[k] == 'o') && (k+1 >= len(src) || !merIDRune(src[k+1]) || src[k] == '>') {
		e.head = true
		k++
	} else if k < len(src) && src[k] == ' ' && (run == "--" || run == "==" || run == "-.") {
		rest := src[k:]
		best, bl := -1, 0
		for _, op := range []string{"-->", "---", "==>", "===", ".->", ".-"} {
			if p := strings.Index(rest, op); p >= 0 && (best < 0 || p < best) {
				best, bl = p, len(op)
			}
		}
		if best < 0 {
			return nil, i, false
		}
		e.label, e.hasLabel = merShape(merUnquote(rest[:best]), 11, 400), true
		end := k + best + bl
		for end < len(src) && (src[end] == '-' || src[end] == '=' || src[end] == '.') {
			end++
		}
		op := src[k+best : end]
		if end < len(src) && src[end] == '>' {
			end++
			op += ">"
		}
		e.head = strings.HasSuffix(op, ">")
		run += op
		k = end
	}
	e.dotted, e.thick = strings.Contains(run, "."), strings.Contains(run, "=")
	k = merSkipSpace(src, k)
	if k < len(src) && src[k] == '|' {
		end := strings.IndexByte(src[k+1:], '|')
		if end < 0 {
			return nil, i, false
		}
		e.label, e.hasLabel = merShape(merUnquote(src[k+1:k+1+end]), 11, 400), true
		k += end + 2
	}
	return e, k, true
}

func merFlowchart(lines []string, dir string, col merColors) (*merDiagram, bool) {
	f := &merFlow{nodes: map[string]*merNode{}}
	for _, l := range lines {
		fields := strings.Fields(l)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "classDef", "class", "style", "linkStyle", "click", "direction", "end", "accTitle", "accDescr", "subgraph":
			continue
		}
		i := 0
		var prev []*merNode
		for i < len(l) {
			i = merSkipSpace(l, i)
			var group []*merNode
			for {
				n, j, ok := f.parseNode(l, i)
				if !ok {
					return nil, false
				}
				group = append(group, n)
				i = merSkipSpace(l, j)
				if i < len(l) && l[i] == '&' {
					i = merSkipSpace(l, i+1)
					continue
				}
				break
			}
			if prev != nil {
				e := f.edges[len(f.edges)-1]
				f.edges = f.edges[:len(f.edges)-1]
				for _, a := range prev {
					for _, b := range group {
						ne := *e
						ne.from, ne.to = a, b
						f.edges = append(f.edges, &ne)
					}
				}
			}
			if i >= len(l) {
				break
			}
			e, j, ok := f.parseLink(l, i)
			if !ok {
				return nil, false
			}
			f.edges = append(f.edges, e)
			prev = group
			i = j
			if merSkipSpace(l, i) >= len(l) {
				return nil, false
			}
		}
	}
	if len(f.list) == 0 {
		return nil, false
	}
	return layoutAndBuildFlow(f, dir, col), true
}

func layoutAndBuildFlow(f *merFlow, dir string, col merColors) *merDiagram {
	for _, n := range f.list {
		if n.kind == "start" || n.kind == "end" {
			n.w, n.h = 18, 18
			continue
		}
		if n.kind == "class" || n.kind == "er" {
			w := max(n.titleText.w+28, 110)
			h := n.titleText.h + 16
			if len(n.rows) > 0 {
				h += 6
				for _, r := range n.rows {
					w = max(w, r.w+24)
					h += r.h + 4
				}
				h += 6
			}
			n.w, n.h = w, h
			continue
		}
		if !n.defined {
			n.text = merShape(n.id, 12.5, 500)
		}
		n.w, n.h = max(n.text.w+34, 60), max(n.text.h+18, 34)
		switch n.shape {
		case "diamond":
			sz := max(n.text.w, n.text.h) + 32
			n.w, n.h = sz*1.25, sz*0.85
		case "circle":
			d := max(n.text.w, n.text.h) + 24
			n.w, n.h = d, d
		case "hexagon":
			n.w += 20
		case "cylinder":
			n.h += 10
		}
	}

	horiz := dir == "LR" || dir == "RL"
	merLayers(f)
	maxLayer := 0
	for _, n := range f.list {
		if n.layer > maxLayer {
			maxLayer = n.layer
		}
	}
	layers := make([][]*merNode, maxLayer+1)
	for _, n := range f.list {
		layers[n.layer] = append(layers[n.layer], n)
	}
	merOrder(f, layers)

	along := func(n *merNode) float32 {
		if horiz {
			return n.w
		}
		return n.h
	}
	across := func(n *merNode) float32 {
		if horiz {
			return n.h
		}
		return n.w
	}

	gapAfter := make([]float32, len(layers))
	for i := range gapAfter {
		gapAfter[i] = 44
	}
	for _, e := range f.edges {
		if e.hasLabel && e.to.layer > e.from.layer {
			l := e.label.h + 18
			if horiz {
				l = e.label.w + 26
			}
			if l > gapAfter[e.from.layer] {
				gapAfter[e.from.layer] = l
			}
		}
	}

	var pos, spanAcross float32
	widths := make([]float32, len(layers))
	for i, ls := range layers {
		var thick, wsum float32
		for k, n := range ls {
			thick = max(thick, along(n))
			if k > 0 {
				wsum += 26
			}
			wsum += across(n)
		}
		widths[i] = wsum
		spanAcross = max(spanAcross, wsum)
		for _, n := range ls {
			if horiz {
				n.x = pos + thick/2
			} else {
				n.y = pos + thick/2
			}
		}
		pos += thick + gapAfter[i]
	}
	spanAlong := pos - gapAfter[len(layers)-1]
	for i, ls := range layers {
		cur := (spanAcross - widths[i]) / 2
		for _, n := range ls {
			if horiz {
				n.y = cur + n.h/2
				cur += n.h + 26
			} else {
				n.x = cur + n.w/2
				cur += n.w + 26
			}
		}
	}

	w, h := spanAcross, spanAlong
	if horiz {
		w, h = spanAlong, spanAcross
	}

	var extra float32
	for _, e := range f.edges {
		if e.to.layer <= e.from.layer && e.to != e.from {
			extra = max(extra, 24)
			if e.hasLabel {
				extra = max(extra, 10+e.label.w/2)
			}
		}
		if e.to.layer <= e.from.layer+1 {
			continue
		}
		lane, blocked := float32(0), false
		for _, n := range f.list {
			if n.layer <= e.from.layer || n.layer >= e.to.layer {
				continue
			}
			if horiz {
				lane = max(lane, n.y+n.h/2)
				blocked = blocked || (n.y-n.h/2 < max(e.from.y, e.to.y) && n.y+n.h/2 > min(e.from.y, e.to.y))
			} else {
				lane = max(lane, n.x+n.w/2)
				blocked = blocked || (n.x-n.w/2 < max(e.from.x, e.to.x) && n.x+n.w/2 > min(e.from.x, e.to.x))
			}
		}
		if blocked {
			if horiz {
				lane = max(lane, e.from.y+e.from.h/2, e.to.y+e.to.h/2)
			} else {
				lane = max(lane, e.from.x+e.from.w/2, e.to.x+e.to.w/2)
			}
			e.lane = lane + 18
			extra = max(extra, e.lane+8-spanAcross)
		}
	}
	if horiz {
		h += extra
	} else {
		w += extra
	}
	if dir == "BT" || dir == "RL" {
		for _, n := range f.list {
			if horiz {
				n.x = w - n.x
			} else {
				n.y = h - n.y
			}
		}
	}

	const pad float32 = 22
	w, h = max(w+2*pad, 80), max(h+2*pad, 60)
	for _, n := range f.list {
		n.x += pad
		n.y += pad
	}
	for _, e := range f.edges {
		if e.lane > 0 {
			e.lane += pad
		}
	}

	return &merDiagram{
		w: w,
		h: h,
		draw: func(p *ui.Painter, x0, y0 float32) {
			for _, e := range f.edges {
				merDrawEdge(p, x0, y0, e, horiz, dir, w-pad, h-pad, col)
			}
			for _, n := range f.list {
				merDrawNode(p, x0+n.x, y0+n.y, n, col)
			}
		},
	}
}

func merLayers(f *merFlow) {
	state := map[*merNode]int{}
	back := map[*merEdge]bool{}
	out := map[*merNode][]*merEdge{}
	for _, e := range f.edges {
		out[e.from] = append(out[e.from], e)
	}
	var visit func(n *merNode)
	visit = func(n *merNode) {
		state[n] = 1
		for _, e := range out[n] {
			switch state[e.to] {
			case 0:
				visit(e.to)
			case 1:
				back[e] = true
			}
		}
		state[n] = 2
	}
	for _, n := range f.list {
		if state[n] == 0 {
			visit(n)
		}
	}
	for range f.list {
		changed := false
		for _, e := range f.edges {
			if back[e] || e.from == e.to {
				continue
			}
			if e.to.layer < e.from.layer+1 {
				e.to.layer = e.from.layer + 1
				changed = true
			}
		}
		if !changed {
			break
		}
	}
}

func merOrder(f *merFlow, layers [][]*merNode) {
	for _, ls := range layers {
		for i, n := range ls {
			n.order = float32(i)
		}
	}
	for pass := 0; pass < 4; pass++ {
		for li := 1; li < len(layers); li++ {
			for _, n := range layers[li] {
				var sum float32
				cnt := 0
				for _, e := range f.edges {
					if e.to == n && e.from.layer == li-1 {
						sum += e.from.order
						cnt++
					}
				}
				if cnt > 0 {
					n.order = sum / float32(cnt)
				}
			}
			sort.SliceStable(layers[li], func(a, b int) bool { return layers[li][a].order < layers[li][b].order })
			for i, n := range layers[li] {
				n.order = float32(i)
			}
		}
	}
}

func merDrawNode(p *ui.Painter, cx, cy float32, n *merNode, col merColors) {
	if n.kind == "start" {
		p.Fill(ui.Rect{X: cx - 7, Y: cy - 7, W: 14, H: 14}, col.accent, 7)
		return
	}
	if n.kind == "end" {
		p.Border(ui.Rect{X: cx - 9, Y: cy - 9, W: 18, H: 18}, col.accent, 1.5, 9)
		p.Fill(ui.Rect{X: cx - 5, Y: cy - 5, W: 10, H: 10}, col.accent, 5)
		return
	}
	r := ui.Rect{X: cx - n.w/2, Y: cy - n.h/2, W: n.w, H: n.h}
	if n.kind == "class" || n.kind == "er" {
		p.Fill(r, col.fill, 6)
		p.Border(r, col.stroke, 1, 6)
		headH := n.titleText.h + 16
		p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: headH}, col.accent.Alpha(0.12), 6)
		n.titleText.drawCentered(p, cx, r.Y+headH/2, col.fg)
		if len(n.rows) > 0 {
			p.Line(r.X, r.Y+headH, r.X+r.W, r.Y+headH, 1, col.stroke)
			y := r.Y + headH + 6
			for _, row := range n.rows {
				row.drawLeft(p, r.X+12, y+row.h/2, col.muted)
				y += row.h + 4
			}
		}
		return
	}

	switch n.shape {
	case "round":
		p.Fill(r, col.fill, 7)
		p.Border(r, col.stroke, 1, 7)
	case "stadium":
		p.Fill(r, col.fill, n.h/2)
		p.Border(r, col.stroke, 1, n.h/2)
	case "circle":
		p.Fill(r, col.fill, n.w/2)
		p.Border(r, col.stroke, 1, n.w/2)
	case "diamond", "hexagon", "flag":
		var pa ui.Path
		switch n.shape {
		case "diamond":
			pa.MoveTo(cx, r.Y).LineTo(r.X+r.W, cy).LineTo(cx, r.Y+r.H).LineTo(r.X, cy).Close()
		case "hexagon":
			pa.MoveTo(r.X+12, r.Y).LineTo(r.X+r.W-12, r.Y).LineTo(r.X+r.W, cy).LineTo(r.X+r.W-12, r.Y+r.H).LineTo(r.X+12, r.Y+r.H).LineTo(r.X, cy).Close()
		default:
			pa.MoveTo(r.X, r.Y).LineTo(r.X+r.W, r.Y).LineTo(r.X+r.W, r.Y+r.H).LineTo(r.X, r.Y+r.H).LineTo(r.X+12, cy).Close()
		}
		p.FillPath(&pa, col.fill)
		p.StrokePath(&pa, 1, col.stroke)
	case "cylinder":
		p.Fill(r, col.fill, 0)
		var pa ui.Path
		ry := float32(6)
		pa.MoveTo(r.X, r.Y+ry).LineTo(r.X, r.Y+r.H-ry).CubeTo(r.X, r.Y+r.H+ry/3, r.X+r.W, r.Y+r.H+ry/3, r.X+r.W, r.Y+r.H-ry).LineTo(r.X+r.W, r.Y+ry)
		p.StrokePath(&pa, 1, col.stroke)
		var top ui.Path
		top.MoveTo(r.X, r.Y+ry).CubeTo(r.X, r.Y-ry/3, r.X+r.W, r.Y-ry/3, r.X+r.W, r.Y+ry).CubeTo(r.X+r.W, r.Y+ry*2.3, r.X, r.Y+ry*2.3, r.X, r.Y+ry)
		p.StrokePath(&top, 1, col.stroke)
	case "subroutine":
		p.Fill(r, col.fill, 3)
		p.Border(r, col.stroke, 1, 3)
		p.Line(r.X+6, r.Y, r.X+6, r.Y+r.H, 0.75, col.stroke)
		p.Line(r.X+r.W-6, r.Y, r.X+r.W-6, r.Y+r.H, 0.75, col.stroke)
	default:
		p.Fill(r, col.fill, 4)
		p.Border(r, col.stroke, 1, 4)
	}
	n.text.drawCentered(p, cx, cy, col.fg)
}

func merDrawEdge(p *ui.Painter, x0, y0 float32, e *merEdge, horiz bool, dir string, w, h float32, col merColors) {
	a, b := e.from, e.to
	width := float32(1.1)
	if e.thick {
		width = 2.0
	}
	var pts []float32
	rev := dir == "BT" || dir == "RL"
	sign := float32(1)
	if rev {
		sign = -1
	}
	switch {
	case a == b:
		if horiz {
			pts = []float32{a.x + a.w/4, a.y - a.h/2, a.x + a.w/4, a.y - a.h/2 - 16, a.x - a.w/4, a.y - a.h/2 - 16, a.x - a.w/4, a.y - a.h/2}
		} else {
			pts = []float32{a.x + a.w/2, a.y - a.h/4, a.x + a.w/2 + 16, a.y - a.h/4, a.x + a.w/2 + 16, a.y + a.h/4, a.x + a.w/2, a.y + a.h/4}
		}
	case b.layer <= a.layer:
		if horiz {
			side := h + 8
			pts = []float32{a.x, a.y + a.h/2, a.x, side, b.x, side, b.x, b.y + b.h/2}
		} else {
			side := w + 8
			pts = []float32{a.x + a.w/2, a.y, side, a.y, side, b.y, b.x + b.w/2, b.y}
		}
	case e.lane > 0 && horiz:
		pts = []float32{a.x, a.y + a.h/2, a.x, e.lane, b.x, e.lane, b.x, b.y + b.h/2}
	case e.lane > 0:
		pts = []float32{a.x + a.w/2, a.y, e.lane, a.y, e.lane, b.y, b.x + b.w/2, b.y}
	case horiz:
		sx, tx := a.x+sign*a.w/2, b.x-sign*b.w/2
		mx := tx - sign*22
		if b.layer == a.layer+1 {
			mx = (sx + tx) / 2
		}
		pts = []float32{sx, a.y, mx, a.y, mx, b.y, tx, b.y}
	default:
		sy, ty := a.y+sign*a.h/2, b.y-sign*b.h/2
		my := ty - sign*22
		if b.layer == a.layer+1 {
			my = (sy + ty) / 2
		}
		pts = []float32{a.x, sy, a.x, my, b.x, my, b.x, ty}
	}

	var pl []ui.Point
	for i := 0; i+1 < len(pts); i += 2 {
		pt := ui.Point{X: x0 + pts[i], Y: y0 + pts[i+1]}
		if n := len(pl); n > 0 && pl[n-1] == pt {
			continue
		}
		pl = append(pl, pt)
	}
	if len(pl) < 2 {
		return
	}
	var pa ui.Path
	pa.MoveTo(pl[0].X, pl[0].Y)
	for _, q := range pl[1:] {
		pa.LineTo(q.X, q.Y)
	}
	if e.dotted {
		pa.Dash(0, 4, 3)
	}
	p.StrokePath(&pa, width, col.line)
	if e.head {
		n := len(pl)
		merArrowHead(p, pl[n-1].X, pl[n-1].Y, pl[n-1].X-pl[n-2].X, pl[n-1].Y-pl[n-2].Y, col.arrow)
	}
	if e.tail {
		merArrowHead(p, pl[0].X, pl[0].Y, pl[0].X-pl[1].X, pl[0].Y-pl[1].Y, col.arrow)
	}
	if e.hasLabel {
		m := len(pl) / 2
		lx, ly := (pl[m-1].X+pl[m].X)/2, (pl[m-1].Y+pl[m].Y)/2
		box := ui.Rect{X: lx - e.label.w/2 - 5, Y: ly - e.label.h/2 - 2, W: e.label.w + 10, H: e.label.h + 4}
		p.Fill(box, col.bg, 4)
		e.label.drawCentered(p, lx, ly, col.muted)
	}
}

// ---- State Diagram ----

func merStateDiagram(lines []string, col merColors) (*merDiagram, bool) {
	f := &merFlow{nodes: map[string]*merNode{}}
	dir := "TD"
	endSeq := 0
	stateNode := func(id string, isTarget bool) *merNode {
		id = strings.TrimSpace(id)
		if id == "[*]" {
			if isTarget {
				endSeq++
				n := f.node("__end_" + strconv.Itoa(endSeq))
				n.kind, n.defined = "end", true
				return n
			}
			n := f.node("__start__")
			n.kind, n.defined = "start", true
			return n
		}
		n := f.node(id)
		if !n.defined {
			n.shape = "round"
			n.text = merShape(id, 12.5, 500)
			n.defined = true
		}
		return n
	}

	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || t == "{" || t == "}" || strings.HasPrefix(t, "note ") {
			continue
		}
		if strings.HasPrefix(t, "direction ") {
			dir = strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(t, "direction ")))
			continue
		}
		if strings.HasPrefix(t, "state ") {
			rest := strings.TrimSpace(strings.TrimPrefix(t, "state "))
			rest = strings.TrimSuffix(rest, "{")
			if desc, id, ok := strings.Cut(rest, " as "); ok {
				n := stateNode(id, false)
				n.text = merShape(merUnquote(desc), 12.5, 500)
			} else if id := strings.TrimSpace(rest); id != "" {
				stateNode(id, false)
			}
			continue
		}
		if idx := strings.Index(t, "-->"); idx > 0 {
			lhs := strings.TrimSpace(t[:idx])
			rhsFull := strings.TrimSpace(t[idx+3:])
			rhs, lbl, hasLbl := strings.Cut(rhsFull, ":")
			rhs = strings.TrimSpace(rhs)
			if lhs == "" || rhs == "" {
				return nil, false
			}
			e := &merEdge{
				from: stateNode(lhs, false),
				to:   stateNode(rhs, true),
				head: true,
			}
			if hasLbl && strings.TrimSpace(lbl) != "" {
				e.label = merShape(strings.TrimSpace(lbl), 11, 400)
				e.hasLabel = true
			}
			f.edges = append(f.edges, e)
			continue
		}
		if lhs, desc, ok := strings.Cut(t, ":"); ok && !strings.Contains(lhs, " ") {
			n := stateNode(lhs, false)
			n.text = merShape(strings.TrimSpace(desc), 12.5, 500)
			continue
		}
	}
	if len(f.list) == 0 {
		return nil, false
	}
	return layoutAndBuildFlow(f, dir, col), true
}

// ---- Class Diagram ----

func merClassDiagram(lines []string, col merColors) (*merDiagram, bool) {
	f := &merFlow{nodes: map[string]*merNode{}}
	classNode := func(id string) *merNode {
		id = strings.TrimSpace(id)
		n := f.node(id)
		if n.kind == "" {
			n.kind = "class"
			n.titleText = merShape(id, 12.5, 600)
			n.defined = true
		}
		return n
	}

	var curClass *merNode
	relOps := []string{"<|--", "--|>", "*--", "--*", "o--", "--o", "<..", "..>", "-->", "<--", "..", "--"}
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "direction ") || strings.HasPrefix(t, "note ") {
			continue
		}
		if t == "}" {
			curClass = nil
			continue
		}
		if curClass != nil {
			curClass.rows = append(curClass.rows, merShape(t, 11, 400))
			continue
		}
		if strings.HasPrefix(t, "class ") {
			rest := strings.TrimSpace(strings.TrimPrefix(t, "class "))
			openBrace := strings.HasSuffix(rest, "{")
			name := strings.TrimSpace(strings.TrimSuffix(rest, "{"))
			if idx := strings.IndexByte(name, ' '); idx > 0 {
				name = name[:idx]
			}
			if name != "" {
				n := classNode(name)
				if openBrace {
					curClass = n
				}
			}
			continue
		}
		matchedRel := false
		for _, op := range relOps {
			if idx := strings.Index(t, op); idx > 0 {
				lhs := strings.Fields(t[:idx])
				rhsFull := strings.TrimSpace(t[idx+len(op):])
				rhsPart, lbl, hasLbl := strings.Cut(rhsFull, ":")
				rhs := strings.Fields(rhsPart)
				if len(lhs) > 0 && len(rhs) > 0 {
					e := &merEdge{
						from:   classNode(lhs[0]),
						to:     classNode(rhs[len(rhs)-1]),
						dotted: strings.Contains(op, "."),
						head:   strings.Contains(op, ">") || op == "--|>",
						tail:   strings.Contains(op, "<") || op == "<|--",
					}
					if hasLbl && strings.TrimSpace(lbl) != "" {
						e.label = merShape(strings.TrimSpace(lbl), 11, 400)
						e.hasLabel = true
					}
					f.edges = append(f.edges, e)
					matchedRel = true
				}
				break
			}
		}
		if matchedRel {
			continue
		}
		if lhs, member, ok := strings.Cut(t, ":"); ok && !strings.Contains(strings.TrimSpace(lhs), " ") {
			n := classNode(lhs)
			if m := strings.TrimSpace(member); m != "" {
				n.rows = append(n.rows, merShape(m, 11, 400))
			}
		}
	}
	if len(f.list) == 0 {
		return nil, false
	}
	return layoutAndBuildFlow(f, "TD", col), true
}

// ---- ER Diagram ----

func merERDiagram(lines []string, col merColors) (*merDiagram, bool) {
	f := &merFlow{nodes: map[string]*merNode{}}
	erNode := func(id string) *merNode {
		id = strings.TrimSpace(id)
		n := f.node(id)
		if n.kind == "" {
			n.kind = "er"
			n.titleText = merShape(id, 12.5, 600)
			n.defined = true
		}
		return n
	}

	var curEntity *merNode
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if t == "}" {
			curEntity = nil
			continue
		}
		if curEntity != nil {
			curEntity.rows = append(curEntity.rows, merShape(t, 11, 400))
			continue
		}
		if strings.HasSuffix(t, "{") {
			name := strings.TrimSpace(strings.TrimSuffix(t, "{"))
			if name != "" {
				curEntity = erNode(name)
			}
			continue
		}
		relPart, lbl, hasLbl := strings.Cut(t, ":")
		fields := strings.Fields(relPart)
		if len(fields) >= 3 && (strings.Contains(fields[1], "--") || strings.Contains(fields[1], "..")) {
			e := &merEdge{
				from:   erNode(fields[0]),
				to:     erNode(fields[2]),
				dotted: strings.Contains(fields[1], ".."),
				head:   strings.Contains(fields[1], "{") || strings.Contains(fields[1], "|"),
			}
			if hasLbl && strings.TrimSpace(lbl) != "" {
				e.label = merShape(merUnquote(lbl), 11, 400)
				e.hasLabel = true
			}
			f.edges = append(f.edges, e)
		}
	}
	if len(f.list) == 0 {
		return nil, false
	}
	return layoutAndBuildFlow(f, "LR", col), true
}
