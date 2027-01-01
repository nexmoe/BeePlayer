// Adapted from Alma desktop-native/internal/app (messages_md_mermaid.go, messages_md_blocks.go).
// Copyright (c) 2025-2026 yetone (MIT License).
// Native mindmap renderer added for BeePlayer's VidBee create-mindmap skill.

package agentpane

import (
	"fmt"
	"hash/fnv"
	"math"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane/internal/markdown"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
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

func (st *replyUIState) mermaidBlockState(key string) *agentMermaidBlockState {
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
	return merPalette(chrome.Cinema)
}

func merPalette(tk chrome.Palette) merColors {
	return merColors{
		fg:     tk.TextPrimary,
		muted:  tk.TextSecondary,
		line:   tk.TextPrimary.Alpha(0.45),
		arrow:  tk.Accent,
		fill:   tk.Tint(0.045),
		stroke: tk.Border,
		bg:     tk.InsetBg,
		accent: tk.Accent,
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

// ---- Interactive Mermaid Block View (Pan, Zoom 25%–400%, Reset, Copy) ----

func mermaidBlockKey(b *markdown.CodeBlockView) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(strconv.Itoa(b.SourceLine())))
	return "mer:" + strconv.FormatUint(h.Sum64(), 36)
}

func renderMermaidBlock(state *replyUIState, b *markdown.CodeBlockView, opts replyOptions) {
	tk := opts.palette()
	ctx := ui.Current()
	col := merPalette(tk)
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
			Label(i18n.T("sidebar.agent.mermaid.label")).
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
					s.BorderColor(tk.Border),
					s.Overflow(s.Clip),
					s.Position(s.Relative),
					s.Cursor(cur),
				)
			}))

		box.Children(func() {
			// Canvas drawing surface.
			canvas := ui.Box().
				Label(i18n.T("sidebar.agent.mermaid.canvas")).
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
					s.Background(tk.PopupBg.Alpha(0.92)),
					s.BorderWidth(1),
					s.BorderColor(tk.Border),
					s.Align(s.Center),
					s.Opacity(op),
				)
			}))
			bar.Children(func() {
				const minZ, maxZ float32 = 0.25, 4.0

				renderMerToolBtn(
					tk,
					"zoom-out",
					i18n.T("sidebar.agent.mermaid.zoomOut"),
					func() bool { return mb.zoom.Get() <= minZ },
					func() { mb.zoom.Set(max(minZ, mb.zoom.Peek()-0.25)) },
				)

				ui.Text(func() string {
					return fmt.Sprintf("%d%%", int(math.Round(float64(mb.zoom.Get()*100))))
				}).Style(
					s.MinWidth(38),
					s.FontSize(11.5),
					s.TextAlign(s.Center),
					s.TextColor(tk.TextSecondary),
				).Unselectable()

				renderMerToolBtn(
					tk,
					"zoom-in",
					i18n.T("sidebar.agent.mermaid.zoomIn"),
					func() bool { return mb.zoom.Get() >= maxZ },
					func() { mb.zoom.Set(min(maxZ, mb.zoom.Peek()+0.25)) },
				)

				renderMerToolBtn(
					tk,
					"reset",
					i18n.T("sidebar.agent.mermaid.reset"),
					func() bool { return mb.zoom.Get() == 1 && mb.panX.Get() == 0 && mb.panY.Get() == 0 },
					func() {
						mb.zoom.Set(1)
						mb.panX.Set(0)
						mb.panY.Set(0)
					},
				)

				ui.Box().Style(s.Width(1), s.Height(14), s.Margin(0, 2), s.Background(tk.Hairline))

				copyBtn := ui.ButtonBase().
					Label(i18n.T("sidebar.agent.mermaid.copySource")).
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
						s.TextColor(tk.TextSecondary),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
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
		renderCodeBlock(b)
	})
}

func renderMerToolBtn(tk chrome.Palette, iconName, label string, disabledFn func() bool, onClick func()) {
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
			s.TextColor(tk.TextSecondary),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
			s.Disabled(s.Opacity(0.35)),
		)
	btn.Children(func() {
		ui.Icon(agentIcon(iconName)).Style(s.Width(12), s.Height(12))
	})
}
