// Adapted from Alma desktop-native/internal/app (messages_md_mermaid.go, messages_md_blocks.go).
// Copyright (c) 2025-2026 yetone (MIT License).
// Native mindmap renderer added for BeePlayer's VidBee create-mindmap skill.

package agentpane

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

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
