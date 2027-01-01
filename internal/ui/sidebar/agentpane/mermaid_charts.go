// Adapted from Alma desktop-native/internal/app (messages_md_mermaid.go, messages_md_blocks.go).
// Copyright (c) 2025-2026 yetone (MIT License).
// Native mindmap renderer added for BeePlayer's VidBee create-mindmap skill.

package agentpane

import (
	"math"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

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
