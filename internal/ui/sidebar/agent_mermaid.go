// Adapted from Alma desktop-native/internal/app (messages_md_mermaid.go, messages_md_blocks.go).
// Copyright (c) 2025-2026 yetone (MIT License).
// Native mindmap renderer added for BeePlayer's VidBee create-mindmap skill.

package sidebar

import (
	"fmt"
	"hash/fnv"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// ---- Mermaid State & Palette ----

type agentMermaidBlockState struct {
	zoom     *ui.Signal[float32]
	panX     *ui.Signal[float32]
	panY     *ui.Signal[float32]
	copied   *ui.Signal[bool]
	dragging *ui.Signal[bool]
	lastCode string
	lastDiag *merDiagram
}

func (st *AgentReplyUIState) mermaidBlockState(key string) *agentMermaidBlockState {
	if st == nil {
		return &agentMermaidBlockState{
			zoom:     ui.NewSignal[float32](1),
			panX:     ui.NewSignal[float32](0),
			panY:     ui.NewSignal[float32](0),
			copied:   ui.NewSignal(false),
			dragging: ui.NewSignal(false),
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	mb, ok := st.mermaidBlocks[key]
	if !ok {
		mb = &agentMermaidBlockState{
			zoom:     ui.NewSignal[float32](1),
			panX:     ui.NewSignal[float32](0),
			panY:     ui.NewSignal[float32](0),
			copied:   ui.NewSignal(false),
			dragging: ui.NewSignal(false),
		}
		st.mermaidBlocks[key] = mb
	}
	return mb
}

type merDiagram struct {
	w, h float32
	draw func(p *ui.Painter, x, y float32)
}

type merColors struct {
	fg, muted, line, arrow, fill, stroke, bg, accent s.Color
}

func merCinemaPalette() merColors {
	tk := cinemaSidebarTokens
	return merColors{
		fg:     tk.textPrimary,
		muted:  tk.textSecondary,
		line:   tk.textPrimary.Alpha(0.45),
		arrow:  tk.accent,
		fill:   s.RGBA(255, 255, 255, 0.045),
		stroke: tk.border,
		bg:     s.Hex("#0E0E12"),
		accent: tk.accent,
	}
}

var mindmapBranchColors = []s.Color{
	s.Hex("#60A5FA"), // blue
	s.Hex("#34D399"), // emerald
	s.Hex("#FBBF24"), // amber
	s.Hex("#A78BFA"), // violet
	s.Hex("#FB7185"), // rose
	s.Hex("#22D3EE"), // cyan
}

// ---- Shaped Text Helper (MyGo v1.0.0-beta.15) ----

type merText struct {
	lines  []*ui.TextLayout
	w, h   float32
	size   float32
	lineH  float32
	rawTxt string
}

func merShape(str string, size float32, weight s.Weight) merText {
	return merShapeWrapped(str, size, weight, 0)
}

func merShapeWrapped(str string, size float32, weight s.Weight, maxW float32) merText {
	str = strings.NewReplacer("<br/>", "\n", "<br />", "\n", "<br>", "\n", "\\n", "\n").Replace(str)
	t := merText{size: size, lineH: size * 1.3, rawTxt: str}
	attrs := s.Of(s.FontSize(size), s.FontWeight(weight), s.LineHeight(1.3))
	parts := strings.Split(str, "\n")
	for _, l := range parts {
		trimmed := strings.TrimSpace(l)
		if trimmed == "" {
			trimmed = " "
		}
		lay := ui.ShapeText(trimmed, attrs, maxW)
		if lay == nil {
			continue
		}
		t.lines = append(t.lines, lay)
		if lay.Width > t.w {
			t.w = lay.Width
		}
		lh := lay.Height
		if lh <= 0 {
			lh = t.lineH
		}
		t.h += lh
	}
	if t.h <= 0 {
		t.h = t.lineH
	}
	return t
}

func (t merText) drawCentered(p *ui.Painter, cx, cy float32, col s.Color) {
	y := cy - t.h/2
	for _, lay := range t.lines {
		p.Text(lay, cx-lay.Width/2, y, col)
		lh := lay.Height
		if lh <= 0 {
			lh = t.lineH
		}
		y += lh
	}
}

func (t merText) drawLeft(p *ui.Painter, x, cy float32, col s.Color) {
	y := cy - t.h/2
	for _, lay := range t.lines {
		p.Text(lay, x, y, col)
		lh := lay.Height
		if lh <= 0 {
			lh = t.lineH
		}
		y += lh
	}
}

func merArrowHead(p *ui.Painter, x, y, dx, dy float32, col s.Color) {
	l := float32(math.Hypot(float64(dx), float64(dy)))
	if l == 0 {
		return
	}
	ux, uy := dx/l, dy/l
	bx, by := x-ux*8, y-uy*8
	var pa ui.Path
	pa.MoveTo(x, y).LineTo(bx-uy*2.8, by+ux*2.8).LineTo(bx+uy*2.8, by-ux*2.8).Close()
	p.FillPath(&pa, col)
}

func merUnquote(str string) string {
	str = strings.TrimSpace(str)
	if len(str) >= 2 && str[0] == '"' && str[len(str)-1] == '"' {
		str = str[1 : len(str)-1]
	}
	return strings.ReplaceAll(str, "#quot;", "\"")
}

// ---- Top-Level Mermaid Parser Dispatcher ----

func parseAgentMermaid(src string, col merColors) (*merDiagram, bool) {
	lines := merLines(src)
	if len(lines) == 0 {
		return nil, false
	}
	head := strings.Fields(lines[0])
	if len(head) == 0 {
		return nil, false
	}
	switch head[0] {
	case "graph", "flowchart":
		dir := "TD"
		if len(head) > 1 {
			dir = strings.ToUpper(head[1])
		}
		return merFlowchart(lines[1:], dir, col)
	case "sequenceDiagram":
		return merSequence(lines[1:], col)
	case "stateDiagram", "stateDiagram-v2":
		return merStateDiagram(lines[1:], col)
	case "classDiagram":
		return merClassDiagram(lines[1:], col)
	case "erDiagram":
		return merERDiagram(lines[1:], col)
	case "xychart-beta", "xychart":
		return merXYChart(lines[1:], col)
	case "mindmap":
		return merMindmap(src, col)
	default:
		return nil, false
	}
}

func merLines(src string) []string {
	var out []string
	inFront := false
	for i, l := range strings.Split(src, "\n") {
		t := strings.TrimSpace(l)
		if i == 0 && t == "---" {
			inFront = true
			continue
		}
		if inFront {
			if t == "---" {
				inFront = false
			}
			continue
		}
		if t == "" || strings.HasPrefix(t, "%%") {
			continue
		}
		for _, seg := range strings.Split(t, ";") {
			if seg = strings.TrimSpace(seg); seg != "" {
				out = append(out, seg)
			}
		}
	}
	return out
}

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

// ---- Sequence Diagram ----

type merActor struct {
	id    string
	text  merText
	actor bool
	x, w  float32
}

type merSeqItem struct {
	kind     string
	from, to *merActor
	text     merText
	dotted   bool
	head     string
	notePos  string
	label    string
}

func merSequence(lines []string, col merColors) (*merDiagram, bool) {
	actors := map[string]*merActor{}
	var order []*merActor
	actor := func(id string) *merActor {
		id = strings.TrimSpace(id)
		if a := actors[id]; a != nil {
			return a
		}
		a := &merActor{id: id, text: merShape(id, 12.5, 500)}
		actors[id] = a
		order = append(order, a)
		return a
	}
	var items []merSeqItem
	arrows := []struct {
		op     string
		dotted bool
		head   string
	}{
		{"<<-->>", true, "arrow"}, {"<<->>", false, "arrow"},
		{"-->>", true, "arrow"}, {"->>", false, "arrow"},
		{"--x", true, "cross"}, {"-x", false, "cross"},
		{"--)", true, "async"}, {"-)", false, "async"},
		{"-->", true, "open"}, {"->", false, "open"},
	}
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) == 0 {
			continue
		}
		switch kw := f[0]; kw {
		case "participant", "actor":
			rest := strings.TrimSpace(strings.TrimPrefix(l, kw))
			id, alias, has := strings.Cut(rest, " as ")
			a := actor(id)
			a.actor = kw == "actor"
			if has {
				a.text = merShape(strings.TrimSpace(alias), 12.5, 500)
			}
			continue
		case "autonumber", "activate", "deactivate", "title", "box", "create", "destroy", "links", "link", "rect":
			continue
		case "loop", "alt", "opt", "par", "critical", "break", "else", "and", "option":
			label := strings.TrimSpace(strings.TrimPrefix(l, kw))
			k := "open"
			if kw == "else" || kw == "and" || kw == "option" {
				k = "else"
			}
			items = append(items, merSeqItem{kind: k, label: kw, text: merShape(label, 11, 400)})
			continue
		case "end":
			items = append(items, merSeqItem{kind: "end"})
			continue
		}
		if strings.HasPrefix(strings.ToLower(f[0]), "note") {
			rest := strings.TrimSpace(l[4:])
			head, text, ok := strings.Cut(rest, ":")
			if !ok {
				return nil, false
			}
			hf := strings.Fields(head)
			if len(hf) < 2 {
				return nil, false
			}
			pos := strings.ToLower(hf[0])
			who := strings.Join(hf[1:], " ")
			if pos != "over" && len(hf) >= 3 {
				who = strings.Join(hf[2:], " ")
			}
			parts := strings.Split(who, ",")
			it := merSeqItem{kind: "note", notePos: pos, from: actor(parts[0]), text: merShape(strings.TrimSpace(text), 11, 400)}
			it.to = it.from
			if len(parts) > 1 {
				it.to = actor(parts[1])
			}
			items = append(items, it)
			continue
		}
		head, text, _ := strings.Cut(l, ":")
		found := false
		for _, ar := range arrows {
			i := strings.Index(head, ar.op)
			if i < 0 {
				continue
			}
			from := strings.TrimSpace(head[:i])
			to := strings.TrimLeft(strings.TrimSpace(head[i+len(ar.op):]), "+-")
			if from == "" || to == "" {
				return nil, false
			}
			items = append(items, merSeqItem{
				kind: "msg", from: actor(from), to: actor(to),
				text: merShape(strings.TrimSpace(text), 11, 400), dotted: ar.dotted, head: ar.head,
			})
			found = true
			break
		}
		if !found {
			return nil, false
		}
	}
	if len(order) == 0 {
		return nil, false
	}
	for _, a := range order {
		a.w = max(a.text.w+32, 84)
	}
	idx := map[*merActor]int{}
	for i, a := range order {
		idx[a] = i
	}
	gaps := make([]float32, len(order))
	for i := range gaps {
		gaps[i] = 44
	}
	for _, it := range items {
		if it.kind != "msg" || it.from == it.to {
			continue
		}
		i, j := idx[it.from], idx[it.to]
		if i > j {
			i, j = j, i
		}
		need := it.text.w + 24
		span := float32(0)
		for k := i; k < j; k++ {
			span += order[k].w/2 + order[k+1].w/2 + gaps[k]
		}
		if need > span {
			gaps[i] += need - span
		}
	}
	x := float32(16)
	for i, a := range order {
		a.x = x + a.w/2
		x += a.w + gaps[i]
	}
	w := x - gaps[len(order)-1] + 16
	const boxH float32 = 34
	y := float32(boxH + 26)
	type placed struct {
		it     merSeqItem
		y, h   float32
		x0, x1 float32
	}
	var ps []placed
	type frame struct {
		y     float32
		label string
		text  merText
		elses []float32
		etext []merText
	}
	var frames []frame
	type frameBox struct {
		x0, x1, y0, y1 float32
		label          string
		text           merText
		elses          []float32
		etext          []merText
	}
	var boxes []frameBox
	for _, it := range items {
		switch it.kind {
		case "open":
			frames = append(frames, frame{y: y - 8, label: it.label, text: it.text})
			y += 22
		case "else":
			if n := len(frames); n > 0 {
				frames[n-1].elses = append(frames[n-1].elses, y-4)
				frames[n-1].etext = append(frames[n-1].etext, it.text)
			}
			y += 20
		case "end":
			if n := len(frames); n > 0 {
				fr := frames[n-1]
				frames = frames[:n-1]
				boxes = append(boxes, frameBox{x0: 8, x1: w - 8, y0: fr.y, y1: y, label: fr.label, text: fr.text, elses: fr.elses, etext: fr.etext})
				y += 12
			}
		case "msg":
			h := it.text.h + 16
			if it.from == it.to {
				h += 20
			}
			ps = append(ps, placed{it: it, y: y + it.text.h + 6, h: h})
			y += h + 6
		case "note":
			h := it.text.h + 14
			x0, x1 := it.from.x, it.to.x
			if x0 > x1 {
				x0, x1 = x1, x0
			}
			nw := max(it.text.w+20, 76)
			switch it.notePos {
			case "right":
				x0, x1 = it.from.x+10, it.from.x+10+nw
			case "left":
				x0, x1 = it.from.x-10-nw, it.from.x-10
			default:
				x0, x1 = min(x0-it.from.w/2+10, (x0+x1)/2-nw/2), max(x1+it.to.w/2-10, (x0+x1)/2+nw/2)
			}
			ps = append(ps, placed{it: it, y: y, h: h, x0: x0, x1: x1})
			if x1+16 > w {
				w = x1 + 16
			}
			y += h + 10
		}
	}
	for _, fr := range frames {
		boxes = append(boxes, frameBox{x0: 8, x1: w - 8, y0: fr.y, y1: y, label: fr.label, text: fr.text})
	}
	bottom := y + 10
	h := bottom + boxH + 12
	return &merDiagram{
		w: w,
		h: h,
		draw: func(p *ui.Painter, x0, y0 float32) {
			yTop := y0 + 6
			for _, a := range order {
				var pa ui.Path
				pa.MoveTo(x0+a.x, yTop+boxH).LineTo(x0+a.x, yTop+bottom).Dash(0, 4, 4)
				p.StrokePath(&pa, 1, col.line)
				for _, by := range []float32{0, bottom} {
					r := ui.Rect{X: x0 + a.x - a.w/2, Y: yTop + by, W: a.w, H: boxH}
					p.Fill(r, col.fill, 5)
					p.Border(r, col.stroke, 1, 5)
					a.text.drawCentered(p, x0+a.x, yTop+by+boxH/2, col.fg)
				}
			}
			for _, b := range boxes {
				r := ui.Rect{X: x0 + b.x0, Y: yTop + b.y0, W: b.x1 - b.x0, H: b.y1 - b.y0}
				p.Border(r, col.stroke, 1, 4)
				tag := merShape(b.label, 10.5, 600)
				tr := ui.Rect{X: r.X, Y: r.Y, W: tag.w + 12, H: 18}
				p.Fill(tr, col.fill, 3)
				p.Border(tr, col.stroke, 1, 3)
				tag.drawCentered(p, tr.X+tr.W/2, tr.Y+9, col.fg)
				if b.text.w > 0 {
					b.text.drawCentered(p, r.X+tr.W+8+b.text.w/2, r.Y+9, col.muted)
				}
				for i, ey := range b.elses {
					var pa ui.Path
					pa.MoveTo(r.X, yTop+ey).LineTo(r.X+r.W, yTop+ey).Dash(0, 3, 3)
					p.StrokePath(&pa, 1, col.stroke)
					if i < len(b.etext) && b.etext[i].w > 0 {
						b.etext[i].drawCentered(p, r.X+r.W/2, yTop+ey+9, col.muted)
					}
				}
			}
			for _, pl := range ps {
				it := pl.it
				if it.kind == "note" {
					r := ui.Rect{X: x0 + pl.x0, Y: yTop + pl.y, W: pl.x1 - pl.x0, H: pl.h}
					p.Fill(r, col.accent.Alpha(0.10), 4)
					p.Border(r, col.stroke, 1, 4)
					it.text.drawCentered(p, r.X+r.W/2, r.Y+r.H/2, col.fg)
					continue
				}
				ax, bx := x0+it.from.x, x0+it.to.x
				ly := yTop + pl.y
				var pa ui.Path
				if it.from == it.to {
					pa.MoveTo(ax, ly).LineTo(ax+28, ly).LineTo(ax+28, ly+18).LineTo(ax+1, ly+18)
				} else {
					pa.MoveTo(ax, ly).LineTo(bx, ly)
				}
				if it.dotted {
					pa.Dash(0, 4, 3)
				}
				p.StrokePath(&pa, 1.1, col.line)
				tx, ty, dx := bx, ly, bx-ax
				if it.from == it.to {
					tx, ty, dx = ax, ly+18, -1
				}
				switch it.head {
				case "arrow":
					merArrowHead(p, tx, ty, dx, 0, col.arrow)
				case "cross":
					sz := float32(4)
					cx := tx - sign32(dx)*6
					p.Line(cx-sz, ty-sz, cx+sz, ty+sz, 1.25, col.arrow)
					p.Line(cx-sz, ty+sz, cx+sz, ty-sz, 1.25, col.arrow)
				case "async":
					var ah ui.Path
					ah.MoveTo(tx-sign32(dx)*8, ty-5).LineTo(tx, ty)
					p.StrokePath(&ah, 1.1, col.arrow)
				}
				mid := (ax + bx) / 2
				if it.from == it.to {
					mid = ax + 14 + it.text.w/2
				}
				it.text.drawCentered(p, mid, ly-5-it.text.h/2, col.fg)
			}
		},
	}, true
}

func sign32(v float32) float32 {
	if v < 0 {
		return -1
	}
	return 1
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

// ---- XY Chart (xychart-beta) ----

type merXYSeries struct {
	kind   string // "bar" or "line"
	values []float64
}

func merXYChart(lines []string, col merColors) (*merDiagram, bool) {
	var title string
	var xLabels []string
	var yLabel string
	var yMin, yMax float64
	hasYRange := false
	var series []merXYSeries

	parseList := func(raw string) []string {
		lo := strings.IndexByte(raw, '[')
		hi := strings.LastIndexByte(raw, ']')
		if lo < 0 || hi <= lo {
			return nil
		}
		parts := strings.Split(raw[lo+1:hi], ",")
		var out []string
		for _, p := range parts {
			if s := merUnquote(p); s != "" {
				out = append(out, s)
			}
		}
		return out
	}

	for _, l := range lines {
		t := strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(t, "title "):
			title = merUnquote(strings.TrimPrefix(t, "title "))
		case strings.HasPrefix(t, "x-axis"):
			xLabels = parseList(t)
		case strings.HasPrefix(t, "y-axis"):
			rest := strings.TrimSpace(strings.TrimPrefix(t, "y-axis"))
			if strings.HasPrefix(rest, "\"") {
				if end := strings.IndexByte(rest[1:], '"'); end >= 0 {
					yLabel = rest[1 : 1+end]
					rest = strings.TrimSpace(rest[2+end:])
				}
			}
			if a, b, ok := strings.Cut(rest, "-->"); ok {
				if v0, err0 := strconv.ParseFloat(strings.TrimSpace(a), 64); err0 == nil {
					if v1, err1 := strconv.ParseFloat(strings.TrimSpace(b), 64); err1 == nil && v1 > v0 {
						yMin, yMax, hasYRange = v0, v1, true
					}
				}
			}
		case strings.HasPrefix(t, "bar "), strings.HasPrefix(t, "line "):
			kind := "bar"
			if strings.HasPrefix(t, "line ") {
				kind = "line"
			}
			rawVals := parseList(t)
			var vals []float64
			for _, rv := range rawVals {
				if f, err := strconv.ParseFloat(rv, 64); err == nil {
					vals = append(vals, f)
				}
			}
			if len(vals) > 0 {
				series = append(series, merXYSeries{kind: kind, values: vals})
			}
		}
	}
	if len(series) == 0 {
		return nil, false
	}
	maxN := len(xLabels)
	minV, maxV := math.Inf(1), math.Inf(-1)
	for _, sr := range series {
		if len(sr.values) > maxN {
			maxN = len(sr.values)
		}
		for _, v := range sr.values {
			minV = math.Min(minV, v)
			maxV = math.Max(maxV, v)
		}
	}
	if !hasYRange {
		yMin = math.Min(0, minV)
		yMax = maxV * 1.15
		if yMax <= yMin {
			yMax = yMin + 10
		}
	}
	if maxN == 0 {
		return nil, false
	}
	const (
		padL  float32 = 54
		padR  float32 = 24
		padT  float32 = 40
		padB  float32 = 38
		plotH float32 = 170
	)
	plotW := max(float32(maxN)*52, 260)
	w := padL + plotW + padR
	h := padT + plotH + padB

	var titleText merText
	if title != "" {
		titleText = merShape(title, 13, 600)
	}
	var yLabelText merText
	if yLabel != "" {
		yLabelText = merShape(yLabel, 10.5, 400)
	}

	return &merDiagram{
		w: w,
		h: h,
		draw: func(p *ui.Painter, x0, y0 float32) {
			if title != "" {
				titleText.drawCentered(p, x0+w/2, y0+18, col.fg)
			}
			if yLabel != "" {
				yLabelText.drawLeft(p, x0+8, y0+padT-12, col.muted)
			}
			px0, py0 := x0+padL, y0+padT
			// Horizontal gridlines & Y ticks.
			const ticks = 4
			for ti := 0; ti <= ticks; ti++ {
				frac := float32(ti) / float32(ticks)
				yy := py0 + plotH - frac*plotH
				p.Line(px0, yy, px0+plotW, yy, 1, col.stroke.Alpha(0.5))
				val := yMin + (yMax-yMin)*float64(frac)
				lbl := merShape(strconv.FormatFloat(val, 'f', 0, 64), 10.5, 400)
				lbl.drawLeft(p, x0+padL-lbl.w-8, yy, col.muted)
			}
			// Axes.
			p.Line(px0, py0, px0, py0+plotH, 1.2, col.line)
			p.Line(px0, py0+plotH, px0+plotW, py0+plotH, 1.2, col.line)

			step := plotW / float32(maxN)
			for i := 0; i < maxN; i++ {
				cx := px0 + step*(float32(i)+0.5)
				if i < len(xLabels) {
					xl := merShape(xLabels[i], 10.5, 400)
					xl.drawCentered(p, cx, py0+plotH+16, col.muted)
				}
			}

			valToY := func(v float64) float32 {
				frac := (v - yMin) / (yMax - yMin)
				frac = math.Max(0, math.Min(1, frac))
				return py0 + plotH - float32(frac)*plotH
			}
			for si, sr := range series {
				scol := mindmapBranchColors[si%len(mindmapBranchColors)]
				if sr.kind == "bar" {
					bw := min(step*0.55, 32)
					for i, v := range sr.values {
						cx := px0 + step*(float32(i)+0.5)
						top := valToY(v)
						barH := max(py0+plotH-top, 2)
						p.Fill(ui.Rect{X: cx - bw/2, Y: top, W: bw, H: barH}, scol.Alpha(0.75), 3)
					}
				} else {
					var pa ui.Path
					for i, v := range sr.values {
						cx := px0 + step*(float32(i)+0.5)
						cy := valToY(v)
						if i == 0 {
							pa.MoveTo(cx, cy)
						} else {
							pa.LineTo(cx, cy)
						}
					}
					p.StrokePath(&pa, 2, scol)
					for i, v := range sr.values {
						cx := px0 + step*(float32(i)+0.5)
						cy := valToY(v)
						p.Fill(ui.Rect{X: cx - 3.5, Y: cy - 3.5, W: 7, H: 7}, scol, 3.5)
					}
				}
			}
		},
	}, true
}

// ---- Native Mindmap Renderer (for VidBee create-mindmap skill) ----

type mindmapNode struct {
	label    string
	depth    int
	branch   int // branch index (0..N-1) assigned to top-level children and inherited
	side     int // -1 = left, +1 = right, 0 = root
	text     merText
	w, h     float32
	subH     float32 // vertical span of this subtree
	x, y     float32 // center coordinates
	children []*mindmapNode
}

func cleanMindmapLabel(raw string) string {
	t := strings.TrimSpace(raw)
	// Strip optional leading Mermaid node ID before shape brackets, e.g. `root((Main Topic))` or `id[Label]`.
	pairs := [][2]string{
		{"(((", ")))"}, {"((", "))"}, {"))", "(("}, {"{{", "}}"}, {"([", "])"},
		{"[", "]"}, {"(", ")"}, {")", "("},
	}
	for _, pr := range pairs {
		if strings.HasSuffix(t, pr[1]) {
			if idx := strings.Index(t, pr[0]); idx >= 0 {
				prefix := strings.TrimSpace(t[:idx])
				// Only strip prefix if it looks like a plain identifier (no spaces).
				if prefix == "" || !strings.ContainsAny(prefix, " \t") {
					inner := t[idx+len(pr[0]) : len(t)-len(pr[1])]
					return merUnquote(inner)
				}
			}
		}
	}
	return merUnquote(t)
}

func countIndent(line string) int {
	n := 0
	for i := 0; i < len(line); i++ {
		if line[i] == ' ' {
			n++
		} else if line[i] == '\t' {
			n += 2
		} else {
			break
		}
	}
	return n
}

func merMindmap(src string, col merColors) (*merDiagram, bool) {
	type stackEntry struct {
		indent int
		node   *mindmapNode
	}
	var root *mindmapNode
	var stack []stackEntry
	started := false

	for _, rawLine := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "%%") {
			continue
		}
		if !started {
			if strings.Fields(trimmed)[0] == "mindmap" {
				started = true
				continue
			}
			return nil, false
		}
		if strings.HasPrefix(trimmed, "::icon(") || strings.HasPrefix(trimmed, "::: ") || strings.HasPrefix(trimmed, ":::") {
			continue
		}
		indent := countIndent(rawLine)
		label := cleanMindmapLabel(trimmed)
		if label == "" {
			continue
		}
		if root == nil {
			root = &mindmapNode{label: label, depth: 0, branch: -1, side: 0}
			stack = []stackEntry{{indent: indent, node: root}}
			continue
		}
		for len(stack) > 1 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		parent := stack[len(stack)-1].node
		child := &mindmapNode{
			label: label,
			depth: parent.depth + 1,
		}
		parent.children = append(parent.children, child)
		stack = append(stack, stackEntry{indent: indent, node: child})
	}

	if root == nil {
		return nil, false
	}

	// Assign branch colors and balanced left/right sides.
	var leftBranches, rightBranches []*mindmapNode
	if len(root.children) == 1 {
		rightBranches = root.children
	} else {
		half := (len(root.children) + 1) / 2
		rightBranches = root.children[:half]
		leftBranches = root.children[half:]
	}

	var assignBranch func(n *mindmapNode, branchIdx, side int)
	assignBranch = func(n *mindmapNode, branchIdx, side int) {
		n.branch = branchIdx
		n.side = side
		for _, ch := range n.children {
			assignBranch(ch, branchIdx, side)
		}
	}
	for i, ch := range rightBranches {
		assignBranch(ch, i, 1)
	}
	for i, ch := range leftBranches {
		assignBranch(ch, len(rightBranches)+i, -1)
	}

	// Measure nodes with automatic line wrapping for compact leaf nodes.
	const (
		hGapRoot   float32 = 44
		hGapBranch float32 = 34
		vGapNode   float32 = 12
		vGapBranch float32 = 18
	)
	var measure func(n *mindmapNode)
	measure = func(n *mindmapNode) {
		switch n.depth {
		case 0:
			n.text = merShapeWrapped(n.label, 14, 600, 180)
			n.w = max(n.text.w+34, 96)
			n.h = max(n.text.h+20, 40)
		case 1:
			n.text = merShapeWrapped(n.label, 12.5, 600, 170)
			n.w = max(n.text.w+26, 76)
			n.h = max(n.text.h+16, 32)
		default:
			n.text = merShapeWrapped(n.label, 11.5, 400, 180)
			n.w = max(n.text.w+22, 64)
			n.h = max(n.text.h+12, 26)
		}
		if len(n.children) == 0 {
			n.subH = n.h
			return
		}
		var sum float32
		for i, ch := range n.children {
			measure(ch)
			if i > 0 {
				sum += vGapNode
			}
			sum += ch.subH
		}
		n.subH = max(n.h, sum)
	}
	measure(root)

	sideHeight := func(branches []*mindmapNode) float32 {
		var total float32
		for i, b := range branches {
			if i > 0 {
				total += vGapBranch
			}
			total += b.subH
		}
		return total
	}
	leftH := sideHeight(leftBranches)
	rightH := sideHeight(rightBranches)
	totalH := max(root.h, max(leftH, rightH))

	// Place subtree recursively outward from parent edge.
	var placeSubtree func(n *mindmapNode, edgeX, topY float32, side int)
	placeSubtree = func(n *mindmapNode, edgeX, topY float32, side int) {
		n.y = topY + n.subH/2
		if side > 0 {
			n.x = edgeX + n.w/2
		} else {
			n.x = edgeX - n.w/2
		}
		if len(n.children) == 0 {
			return
		}
		var kidsTotal float32
		for i, ch := range n.children {
			if i > 0 {
				kidsTotal += vGapNode
			}
			kidsTotal += ch.subH
		}
		cy := n.y - kidsTotal/2
		nextEdge := n.x + float32(side)*(n.w/2+hGapBranch)
		for _, ch := range n.children {
			placeSubtree(ch, nextEdge, cy, side)
			cy += ch.subH + vGapNode
		}
	}

	root.x, root.y = 0, totalH/2
	if len(rightBranches) > 0 {
		cy := root.y - rightH/2
		for _, b := range rightBranches {
			placeSubtree(b, root.x+root.w/2+hGapRoot, cy, 1)
			cy += b.subH + vGapBranch
		}
	}
	if len(leftBranches) > 0 {
		cy := root.y - leftH/2
		for _, b := range leftBranches {
			placeSubtree(b, root.x-root.w/2-hGapRoot, cy, -1)
			cy += b.subH + vGapBranch
		}
	}

	// Compute bounding box and normalize to positive coordinates with padding.
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
	var walkBounds func(n *mindmapNode)
	walkBounds = func(n *mindmapNode) {
		minX = min(minX, n.x-n.w/2)
		maxX = max(maxX, n.x+n.w/2)
		minY = min(minY, n.y-n.h/2)
		maxY = max(maxY, n.y+n.h/2)
		for _, ch := range n.children {
			walkBounds(ch)
		}
	}
	walkBounds(root)

	const pad float32 = 24
	shiftX := pad - minX
	shiftY := pad - minY
	var shiftNodes func(n *mindmapNode)
	shiftNodes = func(n *mindmapNode) {
		n.x += shiftX
		n.y += shiftY
		for _, ch := range n.children {
			shiftNodes(ch)
		}
	}
	shiftNodes(root)

	diagW := max(maxX-minX+2*pad, 140)
	diagH := max(maxY-minY+2*pad, 80)

	return &merDiagram{
		w: diagW,
		h: diagH,
		draw: func(p *ui.Painter, x0, y0 float32) {
			// Pass 1: smooth cubic Bezier connectors colored by branch.
			var drawEdges func(n *mindmapNode)
			drawEdges = func(n *mindmapNode) {
				for _, ch := range n.children {
					bcol := mindmapBranchColors[max(0, ch.branch)%len(mindmapBranchColors)]
					side := float32(ch.side)
					if side == 0 {
						side = 1
					}
					sx := x0 + n.x + side*(n.w/2)
					sy := y0 + n.y
					tx := x0 + ch.x - side*(ch.w/2)
					ty := y0 + ch.y
					midX := (sx + tx) / 2
					var pa ui.Path
					pa.MoveTo(sx, sy).CubeTo(midX, sy, midX, ty, tx, ty)
					strokeW := float32(1.4)
					alpha := float32(0.55)
					if n.depth == 0 {
						strokeW = 2.0
						alpha = 0.72
					}
					p.StrokePath(&pa, strokeW, bcol.Alpha(alpha))
					drawEdges(ch)
				}
			}
			drawEdges(root)

			// Pass 2: nodes on top of connectors.
			var drawNodes func(n *mindmapNode)
			drawNodes = func(n *mindmapNode) {
				cx, cy := x0+n.x, y0+n.y
				r := ui.Rect{X: cx - n.w/2, Y: cy - n.h/2, W: n.w, H: n.h}
				switch n.depth {
				case 0:
					// Root center pill.
					rad := n.h / 2
					p.Fill(r, col.accent.Alpha(0.22), rad)
					p.Border(r, col.accent, 1.5, rad)
					n.text.drawCentered(p, cx, cy, col.fg)
				case 1:
					// Colored branch pill.
					bcol := mindmapBranchColors[max(0, n.branch)%len(mindmapBranchColors)]
					p.Fill(r, bcol.Alpha(0.16), 9)
					p.Border(r, bcol.Alpha(0.62), 1.2, 9)
					n.text.drawCentered(p, cx, cy, col.fg)
				default:
					// Leaf / sub-branch chip.
					bcol := mindmapBranchColors[max(0, n.branch)%len(mindmapBranchColors)]
					p.Fill(r, s.RGBA(255, 255, 255, 0.045), 7)
					p.Border(r, bcol.Alpha(0.32), 1, 7)
					n.text.drawCentered(p, cx, cy, col.fg.Alpha(0.92))
				}
				for _, ch := range n.children {
					drawNodes(ch)
				}
			}
			drawNodes(root)
		},
	}, true
}

// ---- Interactive Mermaid Block View (Pan, Zoom 25%–400%, Reset, Copy) ----

func mermaidBlockKey(b *markdown.CodeBlockView) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(strconv.Itoa(b.SourceLine())))
	return "mer:" + strconv.FormatUint(h.Sum64(), 36)
}

func renderAgentMermaidBlock(state *AgentReplyUIState, b *markdown.CodeBlockView, opts AgentReplyOptions) {
	tk := cinemaSidebarTokens
	ctx := ui.Current()
	col := merCinemaPalette()
	mb := state.mermaidBlockState(mermaidBlockKey(b))

	hovered := ui.NewSignal(false)
	var cancelCopy func()
	ui.OnCleanup(func() {
		if cancelCopy != nil {
			cancelCopy()
		}
	})

	// Parse reactively: fallback to highlighted code while streaming (b.Open())
	// or when syntax is invalid/unparseable.
	parsedMemo := ui.NewMemoFunc(func() *merDiagram {
		if b.Open() {
			return nil
		}
		code := b.Code()
		if code == mb.lastCode && mb.lastDiag != nil {
			return mb.lastDiag
		}
		diag, ok := parseAgentMermaid(code, col)
		if !ok {
			return nil
		}
		mb.lastCode = code
		mb.lastDiag = diag
		return diag
	}, func(a, b *merDiagram) bool { return a == b })

	ui.Show(func() bool { return parsedMemo.Get() != nil }, func() {
		var dragActive bool
		var lastX, lastY float32

		box := ui.Box().
			Role(ui.RoleGroup).
			Label(agentT("sidebar.agent.mermaid.label", "Mermaid diagram")).
			OnHover(func(in bool) { hovered.Set(in) }).
			OnPointer(func(ev ui.PointerEvent) {
				switch ev.Kind {
				case ui.PointerPress:
					if ev.Button == 0 {
						dragActive = true
						lastX, lastY = ev.X, ev.Y
						mb.dragging.Set(true)
					}
				case ui.PointerMove:
					if dragActive {
						dx := ev.X - lastX
						dy := ev.Y - lastY
						lastX, lastY = ev.X, ev.Y
						mb.panX.Set(mb.panX.Peek() + dx)
						mb.panY.Set(mb.panY.Peek() + dy)
					}
				case ui.PointerRelease, ui.PointerCancel:
					if dragActive {
						dragActive = false
						mb.dragging.Set(false)
					}
				}
			}).
			OnScroll(func(ev ui.ScrollEvent) bool {
				if ev.Mods&(ui.Ctrl|ui.Cmd) == 0 {
					return false
				}
				_, dy := ev.Distance()
				if dy == 0 {
					return false
				}
				cur := mb.zoom.Peek()
				step := float32(0.25)
				if dy > 0 {
					cur = max(0.25, cur-step)
				} else {
					cur = min(4.0, cur+step)
				}
				mb.zoom.Set(cur)
				return true
			}).
			Style(s.Dynamic(func() s.Attr {
				cur := s.CursorGrab
				if mb.dragging.Get() {
					cur = s.CursorGrabbing
				}
				return s.Of(
					s.Width(s.Fill),
					s.MinHeight(140),
					s.Margin(6, 0),
					s.Radius(12),
					s.Background(col.bg),
					s.BorderWidth(1),
					s.BorderColor(tk.border),
					s.Overflow(s.Clip),
					s.Position(s.Relative),
					s.Cursor(cur),
				)
			}))

		box.Children(func() {
			// Canvas drawing surface.
			canvas := ui.Box().
				Label(agentT("sidebar.agent.mermaid.canvas", "Mermaid canvas")).
				Style(s.Dynamic(func() s.Attr {
					diag := parsedMemo.Get()
					h := float32(180)
					if diag != nil {
						h = max(140, min(diag.h+32, 360))
					}
					return s.Of(s.Width(s.Fill), s.Height(h))
				}))

			// Repaint canvas cleanly whenever zoom or pan changes.
			ui.Watch(func() [3]float32 {
				return [3]float32{mb.zoom.Get(), mb.panX.Get(), mb.panY.Get()}
			}, func(_, _ [3]float32) {
				canvas.Repaint()
			})

			canvas.Draw(func(p *ui.Painter, r ui.Rect) {
				diag := parsedMemo.Peek()
				if diag == nil || diag.w <= 0 || diag.h <= 0 {
					return
				}
				zoom := mb.zoom.Peek()
				panX := mb.panX.Peek()
				panY := mb.panY.Peek()

				fitX := (r.W - 24) / diag.w
				fitY := (r.H - 24) / diag.h
				fit := min(1.0, min(fitX, fitY))
				if fit <= 0.05 {
					fit = 0.05
				}
				scale := fit * zoom
				cx, cy := r.X+r.W/2, r.Y+r.H/2
				mat := ui.Scaling(scale, scale).Around(cx, cy).Then(ui.Translation(panX, panY))
				p.Clip(r, 12, func() {
					p.Transform(mat, func() {
						diag.draw(p, cx-diag.w/2, cy-diag.h/2)
					})
				})
			})

			// Hover-revealed floating toolbar: Zoom Out / 100% / Zoom In / Reset / Copy.
			bar := ui.Row().Style(s.Dynamic(func() s.Attr {
				op := float32(0)
				if hovered.Get() || mb.copied.Get() || mb.zoom.Get() != 1 || mb.panX.Get() != 0 || mb.panY.Get() != 0 {
					op = 1
				}
				return s.Of(
					s.Position(s.Absolute),
					s.Top(8),
					s.Right(8),
					s.Gap(2),
					s.Padding(3, 5),
					s.Radius(8),
					s.Background(tk.popupBg.Alpha(0.92)),
					s.BorderWidth(1),
					s.BorderColor(tk.border),
					s.Align(s.Center),
					s.Opacity(op),
				)
			}))
			bar.Children(func() {
				const minZ, maxZ float32 = 0.25, 4.0

				renderMerToolBtn(
					"zoom-out",
					agentT("sidebar.agent.mermaid.zoomOut", "Zoom out"),
					func() bool { return mb.zoom.Get() <= minZ },
					func() { mb.zoom.Set(max(minZ, mb.zoom.Peek()-0.25)) },
				)

				ui.Text(func() string {
					return fmt.Sprintf("%d%%", int(math.Round(float64(mb.zoom.Get()*100))))
				}).Style(
					s.MinWidth(38),
					s.FontSize(11.5),
					s.TextAlign(s.Center),
					s.TextColor(tk.textSecondary),
				).Unselectable()

				renderMerToolBtn(
					"zoom-in",
					agentT("sidebar.agent.mermaid.zoomIn", "Zoom in"),
					func() bool { return mb.zoom.Get() >= maxZ },
					func() { mb.zoom.Set(min(maxZ, mb.zoom.Peek()+0.25)) },
				)

				renderMerToolBtn(
					"reset",
					agentT("sidebar.agent.mermaid.reset", "Reset view"),
					func() bool { return mb.zoom.Get() == 1 && mb.panX.Get() == 0 && mb.panY.Get() == 0 },
					func() {
						mb.zoom.Set(1)
						mb.panX.Set(0)
						mb.panY.Set(0)
					},
				)

				ui.Box().Style(s.Width(1), s.Height(14), s.Margin(0, 2), s.Background(tk.hairline))

				copyBtn := ui.ButtonBase().
					Label(agentT("sidebar.agent.mermaid.copySource", "Copy Mermaid source")).
					OnClick(func() {
						if ctx != nil {
							ctx.WriteClipboard(strings.TrimSuffix(ui.Untrack(b.Code), "\n"))
							mb.copied.Set(true)
							if cancelCopy != nil {
								cancelCopy()
							}
							cancelCopy = ctx.After(2*time.Second, func() { mb.copied.Set(false) })
						}
					}).
					Style(
						s.Width(22),
						s.Height(22),
						s.Radius(4),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.TextColor(tk.textSecondary),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
					)
				copyBtn.Children(func() {
					ui.Show(mb.copied, func() {
						ui.Icon(agentIcon("check")).Style(s.Width(12), s.Height(12), s.TextColor(s.Hex("#34D399")))
					}, func() {
						ui.Icon(agentIcon("copy")).Style(s.Width(12), s.Height(12))
					})
				})
			})
		})
	}, func() {
		// Graceful fallback to highlighted source code while streaming or on invalid syntax.
		renderAgentCodeBlock(b)
	})
}

func renderMerToolBtn(iconName, label string, disabledFn func() bool, onClick func()) {
	tk := cinemaSidebarTokens
	btn := ui.ButtonBase().
		Label(label).
		Tooltip(label).
		Disabled(disabledFn).
		OnClick(func() {
			if !ui.Untrack(disabledFn) {
				onClick()
			}
		}).
		Style(
			s.Width(22),
			s.Height(22),
			s.Radius(4),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.TextColor(tk.textSecondary),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
			s.Disabled(s.Opacity(0.35)),
		)
	btn.Children(func() {
		ui.Icon(agentIcon(iconName)).Style(s.Width(12), s.Height(12))
	})
}
