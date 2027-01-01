package pluginui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync/atomic"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/ui/appearance"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// SurfaceVisualStyle selects whether SDUI adapts to Kubai Studio (Welcome/Settings)
// or Dark Cinema (MainWindow/Sidebar/MiniPlayer/Inspector).
type SurfaceVisualStyle string

const (
	SurfaceStyleStudio SurfaceVisualStyle = "studio"
	SurfaceStyleCinema SurfaceVisualStyle = "cinema"
)

// ActionEvent is dispatched whenever a user interacts with an SDUI control.
type ActionEvent struct {
	PluginID  string         `json:"pluginId"`
	SurfaceID string         `json:"surfaceId"`
	Action    string         `json:"action"`
	Payload   map[string]any `json:"payload,omitempty"`
	TraceID   string         `json:"traceId"`
}

// RenderContext supplies theme tokens, callbacks, and asset resolvers to RenderSDUI.
type RenderContext struct {
	VisualStyle   SurfaceVisualStyle
	StudioColors  func() studio.Colors
	CinemaPalette func() theme.Palette
	Dark          func() bool
	OnAction      func(ActionEvent)
	OnError       func(err error, pluginID, surfaceID string)
	ImageLoader   func(src string) ui.ImageSource
	IconResolver  func(name string) *ui.SVG
	FilePicker    func(opts map[string]any) ([]string, error)
}

var actionTraceSeq atomic.Uint64

func nextTraceID() string {
	return fmt.Sprintf("tr_ui_%06d", actionTraceSeq.Add(1))
}

func (ctx *RenderContext) studioColors() studio.Colors {
	if ctx.StudioColors != nil {
		return ctx.StudioColors()
	}
	if ctx.Dark != nil && !ctx.Dark() {
		return studio.LightColors
	}
	return studio.DarkColors
}

func (ctx *RenderContext) cinemaPalette() theme.Palette {
	if ctx.CinemaPalette != nil {
		return ctx.CinemaPalette()
	}
	if ctx.Dark != nil && !ctx.Dark() {
		return theme.Light
	}
	return theme.Dark
}

func (ctx *RenderContext) isCinema() bool {
	return ctx.VisualStyle == SurfaceStyleCinema
}

func (ctx *RenderContext) appearance() appearance.Style {
	if ctx.isCinema() {
		return ctx.cinemaPalette().Appearance
	}
	return ctx.studioColors().Appearance
}

func (ctx *RenderContext) icon(name string, size float32) ui.Element {
	return ui.Icon(func() *ui.SVG { return ctx.resolveIcon(name) }).Style(s.Dynamic(func() s.Attr {
		n := ctx.appearance().IconSize(size)
		return s.Of(s.Width(n), s.Height(n))
	}))
}

func (ctx *RenderContext) resolveIcon(name string) *ui.SVG {
	if ctx.IconResolver != nil {
		if svg := ctx.IconResolver(name); svg != nil {
			return svg
		}
	}
	style := ctx.appearance()
	if name == "" || theme.HasIcon(name) {
		return theme.StyledIcon(name, style)
	}
	if ic := lookupExtraLineIcon(name); ic != nil {
		variant := line.Outline
		if style.IconStyle == "filled" {
			variant = line.Fill
		}
		return ic.SVG(line.Options{
			Variant:     variant,
			StrokeWidth: theme.LineStrokeWidth,
		}, false)
	}
	return theme.StyledIcon(name, style)
}

func lookupExtraLineIcon(name string) *line.Icon {
	switch strings.ToLower(name) {
	case "sparkles", "sparkle":
		return line.Sparkles()
	case "message-square", "danmaku", "chat":
		return line.MessageSquare()
	case "refresh", "reload":
		return line.RotateCw()
	case "sync":
		return line.Sync()
	case "download":
		return line.Download()
	case "export", "upload":
		return line.Export()
	case "import":
		return line.Import()
	case "bookmark", "heart", "favorite":
		return line.Bookmark()
	case "sliders", "filter":
		return line.Sliders()
	case "eye":
		return line.Eye()
	case "external-link":
		return line.ExternalLink()
	case "link":
		return line.Link()
	case "file", "file-code", "code":
		return line.FileCode()
	case "monitor", "tv":
		return line.Monitor()
	case "plug":
		return line.Plug()
	case "layers":
		return line.Layers()
	case "languages", "translate":
		return line.Languages()
	case "save":
		return line.Save()
	case "share":
		return line.Share2()
	case "sun":
		return line.Sun()
	case "moon":
		return line.Moon()
	case "wifi":
		return line.Wifi()
	case "server":
		return line.Server()
	case "history":
		return line.History()
	case "copy":
		return line.Copy()
	case "circle-check":
		return line.CircleCheck()
	case "equalizer":
		return line.Equalizer()
	default:
		return nil
	}
}

// RenderSDUI mounts a reactive MyGo UI view for surface, wrapped in a Go panic Error Boundary.
// Every state change committed to surface automatically triggers an incremental MyGo re-render.
func RenderSDUI(surface *SDUISurface, ctx RenderContext) {
	if surface == nil {
		renderErrorBoundaryBadge(ctx, "", "", fmt.Errorf("nil SDUI surface"))
		return
	}
	if ctx.VisualStyle == "" {
		ctx.VisualStyle = SurfaceStyleStudio
	}
	ui.Dynamic(func() {
		// Subscribe reactively to surface version signal.
		_ = surface.VersionSignal().Get()
		tree := surface.renderTree()
		if tree == nil {
			return
		}
		renderNodeWithBoundary(surface, tree, "root", ctx)
	})
}

// RenderSDUINode renders a standalone SDUINode (e.g., for Stage HUD corners) inside an Error Boundary.
func RenderSDUINode(pluginID, surfaceID string, node *SDUINode, ctx RenderContext) {
	if node == nil {
		return
	}
	if ctx.VisualStyle == "" {
		ctx.VisualStyle = SurfaceStyleStudio
	}
	surf := newSDUISurface(pluginID, surfaceID)
	renderNodeWithBoundary(surf, node, "root", ctx)
}

func renderNodeWithBoundary(surface *SDUISurface, node *SDUINode, path string, ctx RenderContext) {
	renderWithCards(surface, node, path, ctx, nil)
}

// Mount media cards with their shared styles before constructing the
// widget-specific callbacks and color bindings for other components.
func renderWithCards(surface *SDUISurface, node *SDUINode, path string, ctx RenderContext, cards *mediaCardGroup) {
	defer func() {
		if r := recover(); r != nil {
			err := fmt.Errorf("SDUI render panic in %s/%s (%s): %v", surface.PluginID, surface.SurfaceID, path, r)
			surface.RecordError(err)
			if ctx.OnError != nil {
				ctx.OnError(err, surface.PluginID, surface.SurfaceID)
			}
			renderErrorBoundaryBadge(ctx, surface.PluginID, surface.SurfaceID, err)
		}
	}()
	if node == nil {
		return
	}
	// Intentional panic test hook for Error Boundary testing.
	if p, ok := node.Props["__panic"].(string); ok && p != "" {
		panic(p)
	}
	if node.Type == "posterCard" || node.Type == "wideCard" {
		if cards == nil {
			cards = &mediaCardGroup{}
		}
		cards.render(surface, node, ctx, parseNodeStyle(node.Style))
		return
	}
	renderSDUINode(surface, node, path, ctx)
}

func renderErrorBoundaryBadge(ctx RenderContext, pluginID, surfaceID string, err error) {
	label := "Plugin UI Error"
	if pluginID != "" {
		label = "Plugin UI Error: " + pluginID
	}
	tip := ""
	if err != nil {
		tip = err.Error()
	}
	ui.Row().
		Label("SDUI Error Boundary").
		Tooltip(tip).
		Style(
			s.Padding(6, 10),
			s.Radius(8),
			s.BorderWidth(1),
			s.Gap(6),
			s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				if ctx.isCinema() {
					pal := ctx.cinemaPalette()
					return s.Of(
						s.Background(pal.Danger.Alpha(0.16)),
						s.BorderColor(pal.Danger.Alpha(0.45)),
						s.TextColor(pal.TextPrimary),
					)
				}
				sc := ctx.studioColors()
				return s.Of(
					s.Background(sc.Danger.Alpha(0.10)),
					s.BorderColor(sc.Danger.Alpha(0.35)),
					s.TextColor(sc.Danger),
				)
			}),
		).Children(func() {
		ctx.icon("info", 14).Style(s.NoShrink(true))
		ui.Text(label).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.SingleLine(true))
	})
}

func emitAction(surface *SDUISurface, ctx RenderContext, spec any, extra map[string]any) {
	if ctx.OnAction == nil || spec == nil {
		return
	}
	var action string
	payload := make(map[string]any)
	switch v := spec.(type) {
	case string:
		action = v
	case map[string]any:
		if a, ok := v["action"].(string); ok {
			action = a
		}
		for k, val := range v {
			if k != "action" {
				payload[k] = cloneValue(val)
			}
		}
	default:
		return
	}
	for k, val := range extra {
		payload[k] = cloneValue(val)
	}
	if action == "" {
		return
	}
	ctx.OnAction(ActionEvent{
		PluginID:  surface.PluginID,
		SurfaceID: surface.SurfaceID,
		Action:    action,
		Payload:   payload,
		TraceID:   nextTraceID(),
	})
}

func nodeStateKey(surface *SDUISurface, node *SDUINode, path string) string {
	if node.Key != "" {
		return surface.SurfaceID + "::key::" + node.Key
	}
	return surface.SurfaceID + "::path::" + path
}

func renderSDUINode(surface *SDUISurface, node *SDUINode, path string, ctx RenderContext) {
	styleAttr := parseNodeStyle(node.Style)
	colorsFn := ctx.studioColors

	switch node.Type {
	// ======================== Layout ========================
	case "row":
		attrs := []s.Attr{
			s.Align(parseAlign(strProp(node, "align"), s.Center)),
			s.Justify(parseJustify(strProp(node, "justify"), s.Start)),
		}
		if g, ok := numProp(node, "gap"); ok {
			attrs = append(attrs, s.Gap(float32(g)))
		}
		if boolProp(node, "wrap") {
			attrs = append(attrs, s.Wrap(true))
		}
		if pad, ok := numProp(node, "padding"); ok {
			attrs = append(attrs, s.Padding(float32(pad)))
		}
		attrs = append(attrs, styleAttr)
		el := ui.Row().Style(attrs...)
		applyNodeLabel(el, node)
		el.Children(func() { renderChildren(surface, node, path, ctx) })

	case "column":
		attrs := []s.Attr{
			s.Align(parseAlign(strProp(node, "align"), s.Stretch)),
			s.Justify(parseJustify(strProp(node, "justify"), s.Start)),
		}
		if g, ok := numProp(node, "gap"); ok {
			attrs = append(attrs, s.Gap(float32(g)))
		}
		if pad, ok := numProp(node, "padding"); ok {
			attrs = append(attrs, s.Padding(float32(pad)))
		}
		attrs = append(attrs, styleAttr)
		el := ui.Column().Style(attrs...)
		applyNodeLabel(el, node)
		el.Children(func() { renderChildren(surface, node, path, ctx) })

	case "grid":
		gap := float32(12)
		if g, ok := numProp(node, "gap"); ok {
			gap = float32(g)
		}
		var tracks s.TrackList
		if cols, ok := numProp(node, "columns"); ok && int(cols) > 0 {
			tracks = s.Repeat(int(cols), s.Fr(1))
		} else {
			minW := float32(156)
			if mw, ok := numProp(node, "minColWidth"); ok && mw > 0 {
				minW = float32(mw)
			}
			tracks = s.RepeatAutoFill(s.Fr(1).Min(minW))
		}
		el := ui.Box().Style(
			s.Width(s.Fill),
			s.Columns(tracks),
			s.Dynamic(func() s.Attr { return s.Gap(ctx.appearance().Spacing(gap)) }),
			styleAttr,
		)
		applyNodeLabel(el, node)
		el.Children(func() { renderChildren(surface, node, path, ctx) })

	case "card":
		pad := float32(16)
		if p, ok := numProp(node, "padding"); ok {
			pad = float32(p)
		}
		title := strProp(node, "title")
		subtitle := strProp(node, "subtitle")
		onClick := node.Props["onClick"]
		body := func() {
			if title != "" || subtitle != "" {
				ui.Column().Style(s.Gap(2), s.MarginBottom(8)).Children(func() {
					if title != "" {
						ui.Text(title).Style(
							s.FontSize(14),
							s.FontWeight(s.Semibold),
							s.Dynamic(func() s.Attr {
								a := ctx.appearance()
								return s.Of(s.TextColor(a.Foreground("card", primaryTextColor(ctx))), a.Typography(14))
							}),
						)
					}
					if subtitle != "" {
						ui.Text(subtitle).Style(
							s.FontSize(12),
							s.Dynamic(func() s.Attr {
								a := ctx.appearance()
								return s.Of(s.TextColor(a.Foreground("card", secondaryTextColor(ctx))), a.Typography(12))
							}),
						)
					}
				})
			}
			renderChildren(surface, node, path, ctx)
		}

		var cardEl ui.Element
		if ctx.isCinema() {
			cardEl = ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(pad),
				s.Radius(12),
				s.BorderWidth(1),
				s.Dynamic(func() s.Attr {
					pal := ctx.cinemaPalette()
					return s.Of(
						s.Background(pal.SurfaceBg.Alpha(0.84)),
						s.BorderColor(pal.BorderSubtle),
						s.Padding(pal.Appearance.Padding("card", pad)),
						pal.Appearance.Frame("card", 12),
					)
				}),
				styleAttr,
			).Children(body)
		} else {
			cardEl = studio.StudioCard(node.Key, colorsFn, s.Of(s.Dynamic(func() s.Attr {
				return s.Padding(colorsFn().Appearance.Padding("card", pad))
			}), styleAttr), body)
		}
		if onClick != nil {
			cardEl.Style(s.Cursor(s.CursorPointer)).OnClick(func() {
				emitAction(surface, ctx, onClick, nil)
			})
		}

	case "section":
		gap := float32(10)
		if g, ok := numProp(node, "gap"); ok {
			gap = float32(g)
		}
		title := strProp(node, "title")
		subtitle := strProp(node, "subtitle")
		el := ui.Column().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr { return s.Gap(ctx.appearance().Spacing(gap)) }), styleAttr)
		applyNodeLabel(el, node)
		el.Children(func() {
			if title != "" {
				ui.Column().Style(s.Gap(2)).Children(func() {
					ui.Text(title).Style(
						s.FontSize(15),
						s.FontWeight(s.Semibold),
						s.Dynamic(func() s.Attr { return s.TextColor(primaryTextColor(ctx)) }),
					)
					if subtitle != "" {
						ui.Text(subtitle).Style(
							s.FontSize(12),
							s.Dynamic(func() s.Attr { return s.TextColor(secondaryTextColor(ctx)) }),
						)
					}
				})
			}
			renderChildren(surface, node, path, ctx)
		})

	case "scroll":
		attrs := []s.Attr{s.Width(s.Fill), s.MinHeight(0), styleAttr}
		if mh, ok := numProp(node, "maxHeight"); ok && mh > 0 {
			attrs = append(attrs, s.MaxHeight(float32(mh)))
		}
		el := ui.ScrollView().Style(attrs...)
		applyNodeLabel(el, node)
		el.Children(func() {
			if strProp(node, "direction") == "horizontal" {
				ui.Row().Style(s.Gap(10)).Children(func() { renderChildren(surface, node, path, ctx) })
			} else {
				ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() { renderChildren(surface, node, path, ctx) })
			}
		})

	case "split":
		initSize := float32(220)
		if sz, ok := numProp(node, "size"); ok && sz > 0 {
			initSize = float32(sz)
		}
		sig := surface.getOrCreateState(nodeStateKey(surface, node, path), func() any {
			return ui.NewSignal(initSize)
		}).(*ui.Signal[float32])
		first := func() {
			if len(node.Children) > 0 {
				renderNodeWithBoundary(surface, node.Children[0], path+".0", ctx)
			}
		}
		second := func() {
			if len(node.Children) > 1 {
				renderNodeWithBoundary(surface, node.Children[1], path+".1", ctx)
			}
		}
		var sp *ui.SplitElement
		if strProp(node, "direction") == "vertical" {
			sp = ui.SplitVertical(sig, first, second)
		} else {
			sp = ui.Split(sig, first, second)
		}
		sp.Style(s.Width(s.Fill), s.Height(s.Fill), styleAttr)

	case "tabs":
		tabLabels := stringSliceProp(node, "tabs")
		if len(tabLabels) == 0 {
			for i := range node.Children {
				tabLabels = append(tabLabels, fmt.Sprintf("Tab %d", i+1))
			}
		}
		initIdx := 0
		if v, ok := numProp(node, "active"); ok {
			initIdx = int(v)
		}
		sig := surface.getOrCreateState(nodeStateKey(surface, node, path), func() any {
			return ui.NewSignal(initIdx)
		}).(*ui.Signal[int])
		onChange := node.Props["onChange"]
		ui.Column().Style(s.Width(s.Fill), s.Gap(10), styleAttr).Children(func() {
			if len(tabLabels) > 0 {
				t := studio.Tabs(sig, tabLabels, studio.TabUnderline, ctx.studioColors)
				if onChange != nil {
					t.OnChange(func() {
						emitAction(surface, ctx, onChange, map[string]any{"active": sig.Peek()})
					})
				}
			}
			if len(node.Children) > 0 {
				panels := make([]func(), len(node.Children))
				for i, ch := range node.Children {
					child := ch
					cPath := fmt.Sprintf("%s.%d", path, i)
					panels[i] = func() { renderNodeWithBoundary(surface, child, cPath, ctx) }
				}
				ui.TabPanels(sig, panels...)
			}
		})

	case "accordion":
		title := strProp(node, "title")
		initOpen := boolProp(node, "open")
		sig := surface.getOrCreateState(nodeStateKey(surface, node, path), func() any {
			return ui.NewSignal(initOpen)
		}).(*ui.Signal[bool])
		ui.Collapsible(title, sig, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Padding(8, 0)).Children(func() {
				renderChildren(surface, node, path, ctx)
			})
		}).Style(s.Width(s.Fill), styleAttr)

	case "spacer":
		if sz, ok := numProp(node, "size"); ok && sz > 0 {
			ui.Box().Style(s.Width(float32(sz)), s.Height(float32(sz)), s.NoShrink(true), styleAttr)
		} else {
			ui.Spacer().Style(styleAttr)
		}

	case "divider":
		if strProp(node, "direction") == "vertical" {
			ui.Box().Style(
				s.Width(1),
				s.Height(s.Fill),
				s.Dynamic(func() s.Attr { return s.Background(hairlineColor(ctx)) }),
				styleAttr,
			)
		} else {
			ui.Box().Style(
				s.Width(s.Fill),
				s.Height(1),
				s.Dynamic(func() s.Attr { return s.Background(hairlineColor(ctx)) }),
				styleAttr,
			)
		}

	case "empty":
		cfg := emptystate.Config{
			Title:       strProp(node, "title"),
			Description: strProp(node, "subtitle"),
			Compact:     true,
			Style:       styleAttr,
			Colors: func() emptystate.Colors {
				return emptystate.Colors{Title: primaryTextColor(ctx), Description: secondaryTextColor(ctx)}
			},
		}
		if name := strProp(node, "icon"); name != "" {
			cfg.Icon = ctx.resolveIcon(name)
		}
		if len(node.Children) > 0 {
			cfg.Children = func() { renderChildren(surface, node, path, ctx) }
		}
		emptystate.Render(cfg)

	// ======================== Typography & Media ========================
	case "text":
		txt := firstNonEmpty(strProp(node, "text"), strProp(node, "value"))
		tone := strProp(node, "tone")
		size := float32(13)
		if sz, ok := numProp(node, "size"); ok && sz > 0 {
			size = float32(sz)
		}
		attrs := []s.Attr{
			s.FontSize(size),
			s.FontWeight(parseWeight(strProp(node, "weight"), s.Regular)),
			s.Dynamic(func() s.Attr { return s.Of(s.TextColor(toneTextColor(ctx, tone)), ctx.appearance().Typography(size)) }),
		}
		if boolProp(node, "singleLine") {
			attrs = append(attrs, s.SingleLine(true), s.Ellipsis("…"))
		}
		attrs = append(attrs, styleAttr)
		el := ui.Text(txt).Style(attrs...)
		if boolProp(node, "selectable") {
			el.Selectable()
		}
		applyNodeLabel(el, node)

	case "heading":
		txt := firstNonEmpty(strProp(node, "text"), strProp(node, "value"))
		level := 2
		if lv, ok := numProp(node, "level"); ok && lv >= 1 && lv <= 4 {
			level = int(lv)
		}
		fontSize := float32(16)
		switch level {
		case 1:
			fontSize = 22
		case 2:
			fontSize = 18
		case 3:
			fontSize = 15
		case 4:
			fontSize = 13.5
		}
		tone := strProp(node, "tone")
		el := ui.Text(txt).Role(ui.RoleHeading).Style(
			s.FontSize(fontSize),
			s.FontWeight(s.Semibold),
			s.LetterSpacing(-0.2),
			s.Dynamic(func() s.Attr {
				return s.Of(s.TextColor(toneTextColor(ctx, tone)), ctx.appearance().Typography(fontSize))
			}),
			styleAttr,
		)
		applyNodeLabel(el, node)

	case "badge":
		txt := firstNonEmpty(strProp(node, "text"), strProp(node, "label"))
		tone := strProp(node, "tone")
		if ctx.isCinema() {
			ui.Box().Style(
				s.Height(22),
				s.Padding(0, 8),
				s.Radius(999),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					col := toneTextColor(ctx, tone)
					return s.Of(s.Background(col.Alpha(0.18)), s.TextColor(col))
				}),
				styleAttr,
			).Children(func() {
				ui.Text(txt).Style(s.FontSize(11), s.FontWeight(s.Medium), s.SingleLine(true))
			})
		} else {
			ui.Box().Style(studio.BadgeStyle(colorsFn, tone), styleAttr).Children(func() {
				ui.Text(txt).Style(s.SingleLine(true))
			})
		}

	case "tag":
		txt := firstNonEmpty(strProp(node, "text"), strProp(node, "label"))
		tone := strProp(node, "tone")
		onClick := node.Props["onClick"]
		el := ui.Box().Style(
			s.Height(22),
			s.Padding(0, 8),
			s.Radius(6),
			s.BorderWidth(1),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				if ctx.isCinema() {
					pal := ctx.cinemaPalette()
					return s.Of(s.Background(pal.ControlBg), s.BorderColor(pal.BorderSubtle), s.TextColor(toneTextColor(ctx, tone)))
				}
				sc := colorsFn()
				return s.Of(s.Background(sc.MutedBg), s.BorderColor(sc.CardBorder), s.TextColor(toneTextColor(ctx, tone)))
			}),
			styleAttr,
		).Children(func() {
			ui.Text(txt).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.SingleLine(true))
		})
		if onClick != nil {
			el.Style(s.Cursor(s.CursorPointer)).OnClick(func() { emitAction(surface, ctx, onClick, nil) })
		}

	case "icon":
		name := strProp(node, "name")
		size := float32(16)
		if sz, ok := numProp(node, "size"); ok && sz > 0 {
			size = float32(sz)
		}
		tone := strProp(node, "tone")
		ctx.icon(name, size).Style(
			s.NoShrink(true),
			s.Dynamic(func() s.Attr { return s.TextColor(toneTextColor(ctx, tone)) }),
			styleAttr,
		)

	case "image":
		src := strProp(node, "src")
		alt := strProp(node, "alt")
		w := float32(120)
		h := float32(80)
		if v, ok := numProp(node, "width"); ok && v > 0 {
			w = float32(v)
		}
		if v, ok := numProp(node, "height"); ok && v > 0 {
			h = float32(v)
		}
		rad := float32(8)
		if v, ok := numProp(node, "radius"); ok && v >= 0 {
			rad = float32(v)
		}
		var imgSrc ui.ImageSource
		if ctx.ImageLoader != nil && src != "" {
			imgSrc = ctx.ImageLoader(src)
		}
		if imgSrc != nil {
			srcCopy := imgSrc
			el := ui.Image(func() ui.ImageSource { return srcCopy }).Style(s.Width(w), s.Height(h), s.Radius(rad), s.Overflow(s.Clip), styleAttr)
			if alt != "" {
				el.Label(alt)
			}
		} else {
			ui.Box().Label(firstNonEmpty(alt, "Image Placeholder")).Style(
				s.Width(w),
				s.Height(h),
				s.Radius(rad),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					if ctx.isCinema() {
						pal := ctx.cinemaPalette()
						return s.Of(s.Background(pal.ControlBg), s.TextColor(pal.TextMuted))
					}
					sc := colorsFn()
					return s.Of(s.Background(sc.MutedBg), s.TextColor(sc.TextMuted))
				}),
				styleAttr,
			).Children(func() {
				ctx.icon("video", 18)
			})
		}

	case "avatar":
		name := strProp(node, "name")
		size := float32(32)
		if sz, ok := numProp(node, "size"); ok && sz > 0 {
			size = float32(sz)
		}
		ui.Avatar(name, nil).Style(s.Width(size), s.Height(size), styleAttr)

	case "markdown":
		content := firstNonEmpty(strProp(node, "text"), strProp(node, "content"))
		markdown.View(content, nil).Style(s.Width(s.Fill), styleAttr)

	case "code":
		content := firstNonEmpty(strProp(node, "text"), strProp(node, "code"))
		inline := boolProp(node, "inline")
		padV, padH := float32(10), float32(12)
		if inline {
			padV, padH = 2, 6
		}
		ui.Box().Style(
			s.Padding(padV, padH),
			s.Radius(6),
			s.BorderWidth(1),
			s.Dynamic(func() s.Attr {
				if ctx.isCinema() {
					pal := ctx.cinemaPalette()
					return s.Of(s.Background(pal.ElevatedBg), s.BorderColor(pal.BorderSubtle))
				}
				sc := colorsFn()
				return s.Of(s.Background(sc.WellBg), s.BorderColor(sc.WellBorder))
			}),
			styleAttr,
		).Children(func() {
			ui.Text(content).Selectable().Style(
				s.Font("monospace"),
				s.FontSize(12),
				s.Dynamic(func() s.Attr { return s.TextColor(primaryTextColor(ctx)) }),
			)
		})

	case "kv":
		label := firstNonEmpty(strProp(node, "label"), strProp(node, "key"))
		value := strProp(node, "value")
		tone := strProp(node, "tone")
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(12),
			s.Padding(4, 0),
			styleAttr,
		).Children(func() {
			ui.Text(label).Style(
				s.FontSize(12.5),
				s.Dynamic(func() s.Attr { return s.TextColor(secondaryTextColor(ctx)) }),
			)
			ui.Text(value).Style(
				s.FontSize(12.5),
				s.FontWeight(s.Medium),
				s.FontFeatures("tnum"),
				s.Dynamic(func() s.Attr { return s.TextColor(toneTextColor(ctx, tone)) }),
			)
		})

	case "stat":
		label := strProp(node, "label")
		value := strProp(node, "value")
		delta := strProp(node, "delta")
		tone := strProp(node, "tone")
		ui.Column().Style(s.Gap(2), styleAttr).Children(func() {
			if label != "" {
				ui.Text(label).Style(
					s.FontSize(11.5),
					s.Dynamic(func() s.Attr { return s.TextColor(secondaryTextColor(ctx)) }),
				)
			}
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(value).Style(
					s.FontSize(20),
					s.FontWeight(s.Semibold),
					s.FontFeatures("tnum"),
					s.Dynamic(func() s.Attr { return s.TextColor(primaryTextColor(ctx)) }),
				)
				if delta != "" {
					ui.Text(delta).Style(
						s.FontSize(11.5),
						s.FontWeight(s.Medium),
						s.Dynamic(func() s.Attr { return s.TextColor(toneTextColor(ctx, tone)) }),
					)
				}
			})
		})

	// ======================== Controls & Forms ========================
	case "button":
		label := firstNonEmpty(strProp(node, "label"), strProp(node, "text"))
		iconName := strProp(node, "icon")
		variant := strProp(node, "variant")
		disabled := boolProp(node, "disabled")
		tooltip := strProp(node, "tooltip")
		onClick := node.Props["onClick"]

		btn := ui.ButtonBase().
			Label(label).
			Disabled(disabled).
			Style(buttonStyleAttr(ctx, variant), s.Gap(6), s.Align(s.Center), s.Justify(s.Center), styleAttr)
		if tooltip != "" {
			btn.Tooltip(tooltip)
		}
		if onClick != nil {
			btn.OnClick(func() { emitAction(surface, ctx, onClick, nil) })
		}
		btn.Children(func() {
			if iconName != "" {
				ctx.icon(iconName, 14).Style(s.NoShrink(true))
			}
			if label != "" {
				ui.Text(label).Style(s.SingleLine(true))
			}
		})

	case "iconButton":
		iconName := strProp(node, "icon")
		label := firstNonEmpty(strProp(node, "label"), iconName)
		tooltip := strProp(node, "tooltip")
		active := boolProp(node, "active")
		disabled := boolProp(node, "disabled")
		size := float32(28)
		if sz, ok := numProp(node, "size"); ok && sz > 0 {
			size = float32(sz)
		}
		onClick := node.Props["onClick"]

		btn := ui.ButtonBase().
			Label(label).
			Disabled(disabled).
			Style(
				s.Width(size),
				s.Height(size),
				s.Radius(8),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					if ctx.isCinema() {
						pal := ctx.cinemaPalette()
						if active {
							return s.Of(s.Background(pal.Accent.Alpha(0.24)), s.TextColor(pal.Accent))
						}
						return s.Of(
							s.Background(s.Transparent),
							s.TextColor(pal.TextPrimary),
							s.Hover(s.Background(pal.ControlHoverBg)),
						)
					}
					sc := colorsFn()
					if active {
						return s.Of(s.Background(sc.Brand.Alpha(0.14)), s.TextColor(sc.Brand))
					}
					return s.Of(
						s.Background(s.Transparent),
						s.TextColor(sc.TextSecondary),
						s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
					)
				}),
				styleAttr,
			)
		if tooltip != "" {
			btn.Tooltip(tooltip)
		}
		if onClick != nil {
			btn.OnClick(func() { emitAction(surface, ctx, onClick, nil) })
		}
		btn.Children(func() {
			iconSz := max(float32(12), size*0.58)
			ctx.icon(iconName, iconSz)
		})

	case "toggle":
		label := strProp(node, "label")
		initVal := boolProp(node, "checked") || boolProp(node, "value")
		sig := surface.getOrCreateState(nodeStateKey(surface, node, path), func() any {
			return ui.NewSignal(initVal)
		}).(*ui.Signal[bool])
		onChange := node.Props["onChange"]
		sw := studio.Switch(sig, label, ctx.studioColors).Disabled(boolProp(node, "disabled")).Style(styleAttr)
		if onChange != nil {
			sw.OnChange(func() {
				emitAction(surface, ctx, onChange, map[string]any{"checked": sig.Peek(), "value": sig.Peek()})
			})
		}

	case "checkbox":
		label := strProp(node, "label")
		initVal := boolProp(node, "checked") || boolProp(node, "value")
		sig := surface.getOrCreateState(nodeStateKey(surface, node, path), func() any {
			return ui.NewSignal(initVal)
		}).(*ui.Signal[bool])
		onChange := node.Props["onChange"]
		cb := studio.Checkbox(sig, label, ctx.studioColors).Disabled(boolProp(node, "disabled")).Style(styleAttr)
		if onChange != nil {
			cb.OnChange(func() {
				emitAction(surface, ctx, onChange, map[string]any{"checked": sig.Peek(), "value": sig.Peek()})
			})
		}

	case "radioGroup":
		opts := parseOptionItems(node.Props["options"])
		initVal := strProp(node, "value")
		if initVal == "" && len(opts) > 0 {
			initVal = opts[0].Value
		}
		sig := surface.getOrCreateState(nodeStateKey(surface, node, path), func() any {
			return ui.NewSignal(initVal)
		}).(*ui.Signal[string])
		onChange := node.Props["onChange"]
		dir := s.Vertical
		if strProp(node, "direction") == "horizontal" {
			dir = s.Horizontal
		}
		ui.RadioGroup(func() {
			for _, o := range opts {
				opt := o
				rb := ui.Radio(sig, opt.Value, opt.Label)
				if onChange != nil {
					rb.OnChange(func() {
						emitAction(surface, ctx, onChange, map[string]any{"value": sig.Peek()})
					})
				}
			}
		}).Style(s.Direction(dir), s.Gap(8), styleAttr)

	case "select":
		opts := parseOptionItems(node.Props["options"])
		values := make([]string, len(opts))
		labels := make(map[string]string, len(opts))
		for i, o := range opts {
			values[i] = o.Value
			labels[o.Value] = o.Label
		}
		initVal := strProp(node, "value")
		if initVal == "" && len(values) > 0 {
			initVal = values[0]
		}
		sig := surface.getOrCreateState(nodeStateKey(surface, node, path), func() any {
			return ui.NewSignal(initVal)
		}).(*ui.Signal[string])
		onChange := node.Props["onChange"]
		sel := studio.SelectNamed(sig, values, func(v string) string {
			if l, ok := labels[v]; ok && l != "" {
				return l
			}
			return v
		}, ctx.studioColors).Disabled(boolProp(node, "disabled")).Style(styleAttr)
		if l := strProp(node, "label"); l != "" {
			sel.Label(l)
		}
		if onChange != nil {
			sel.OnChange(func() {
				emitAction(surface, ctx, onChange, map[string]any{"value": sig.Peek()})
			})
		}

	case "segmented":
		opts := parseOptionItems(node.Props["options"])
		labels := make([]string, len(opts))
		for i, o := range opts {
			labels[i] = o.Label
		}
		initIdx := 0
		if iv, ok := numProp(node, "value"); ok {
			initIdx = int(iv)
		} else if sv := strProp(node, "value"); sv != "" {
			for i, o := range opts {
				if o.Value == sv || o.Label == sv {
					initIdx = i
					break
				}
			}
		}
		sig := surface.getOrCreateState(nodeStateKey(surface, node, path), func() any {
			return ui.NewSignal(initIdx)
		}).(*ui.Signal[int])
		onChange := node.Props["onChange"]
		if len(labels) > 0 {
			seg := studio.Segmented(sig, labels, ctx.studioColors).Style(styleAttr)
			if onChange != nil {
				seg.OnChange(func() {
					idx := sig.Peek()
					val := ""
					if idx >= 0 && idx < len(opts) {
						val = opts[idx].Value
					}
					emitAction(surface, ctx, onChange, map[string]any{"index": idx, "value": val})
				})
			}
		}

	case "input":
		initVal := strProp(node, "value")
		sig := surface.getOrCreateState(nodeStateKey(surface, node, path), func() any {
			return ui.NewSignal(initVal)
		}).(*ui.Signal[string])
		inp := ui.TextInput(sig).
			Placeholder(strProp(node, "placeholder"))
		if boolProp(node, "password") {
			inp.Password(true)
		}
		if onChange := node.Props["onChange"]; onChange != nil {
			inp.OnChange(func() { emitAction(surface, ctx, onChange, map[string]any{"value": sig.Peek()}) })
		}
		if onSubmit := node.Props["onSubmit"]; onSubmit != nil {
			inp.OnSubmit(func() { emitAction(surface, ctx, onSubmit, map[string]any{"value": sig.Peek()}) })
		}
		inp.Disabled(boolProp(node, "disabled")).
			Style(inputStyleAttr(ctx), s.Width(s.Fill), styleAttr)
		if l := strProp(node, "label"); l != "" {
			inp.Label(l)
		}

	case "textarea":
		initVal := strProp(node, "value")
		sig := surface.getOrCreateState(nodeStateKey(surface, node, path), func() any {
			return ui.NewSignal(initVal)
		}).(*ui.Signal[string])
		rows := 4
		if r, ok := numProp(node, "rows"); ok && r >= 1 {
			rows = int(r)
		}
		ta := ui.TextArea(sig).
			Placeholder(strProp(node, "placeholder")).
			Lines(rows, rows*2).
			Style(
				s.Width(s.Fill),
				s.Padding(8, 10),
				s.Radius(8),
				s.BorderWidth(1),
				s.FontSize(12.5),
				s.Dynamic(func() s.Attr {
					if ctx.isCinema() {
						pal := ctx.cinemaPalette()
						return s.Of(s.Background(pal.ControlBg), s.BorderColor(pal.BorderSubtle), s.TextColor(pal.TextPrimary))
					}
					sc := colorsFn()
					return s.Of(s.Background(sc.WellBg), s.BorderColor(sc.WellBorder), s.TextColor(sc.TextPrimary))
				}),
				styleAttr,
			)
		if l := strProp(node, "label"); l != "" {
			ta.Label(l)
		}
		if onChange := node.Props["onChange"]; onChange != nil {
			ta.OnChange(func() { emitAction(surface, ctx, onChange, map[string]any{"value": sig.Peek()}) })
		}

	case "slider":
		minV := 0.0
		maxV := 100.0
		step := 0.0
		val := 0.0
		if v, ok := numProp(node, "min"); ok {
			minV = v
		}
		if v, ok := numProp(node, "max"); ok {
			maxV = v
		}
		if v, ok := numProp(node, "step"); ok {
			step = v
		}
		if v, ok := numProp(node, "value"); ok {
			val = v
		}
		sig := surface.getOrCreateState(nodeStateKey(surface, node, path), func() any {
			return ui.NewSignal(val)
		}).(*ui.Signal[float64])
		var sl ui.Element
		if step > 0 {
			sl = studio.Slider(sig, minV, maxV, ctx.studioColors, ui.SliderOptions{Step: step})
		} else {
			sl = studio.Slider(sig, minV, maxV, ctx.studioColors)
		}
		sl.Style(s.Width(s.Fill), styleAttr)
		if l := strProp(node, "label"); l != "" {
			sl.Label(l)
		}
		if onChange := node.Props["onChange"]; onChange != nil {
			sl.OnChange(func() { emitAction(surface, ctx, onChange, map[string]any{"value": sig.Peek()}) })
		}

	case "numberInput":
		minV := -1e9
		maxV := 1e9
		step := 1.0
		val := 0.0
		if v, ok := numProp(node, "min"); ok {
			minV = v
		}
		if v, ok := numProp(node, "max"); ok {
			maxV = v
		}
		if v, ok := numProp(node, "step"); ok && v > 0 {
			step = v
		}
		if v, ok := numProp(node, "value"); ok {
			val = v
		}
		sig := surface.getOrCreateState(nodeStateKey(surface, node, path), func() any {
			return ui.NewSignal(val)
		}).(*ui.Signal[float64])
		ni := ui.NumberInput(sig, minV, maxV, step).Style(styleAttr)
		if l := strProp(node, "label"); l != "" {
			ni.Label(l)
		}
		if onChange := node.Props["onChange"]; onChange != nil {
			ni.OnChange(func() { emitAction(surface, ctx, onChange, map[string]any{"value": sig.Peek()}) })
		}

	case "searchInput":
		initVal := strProp(node, "value")
		sig := surface.getOrCreateState(nodeStateKey(surface, node, path), func() any {
			return ui.NewSignal(initVal)
		}).(*ui.Signal[string])
		inp := ui.TextInput(sig).
			Search().
			Placeholder(firstNonEmpty(strProp(node, "placeholder"), "Search"))
		if onChange := node.Props["onChange"]; onChange != nil {
			inp.OnChange(func() { emitAction(surface, ctx, onChange, map[string]any{"value": sig.Peek()}) })
		}
		if onSubmit := node.Props["onSubmit"]; onSubmit != nil {
			inp.OnSubmit(func() { emitAction(surface, ctx, onSubmit, map[string]any{"value": sig.Peek()}) })
		}
		inp.Style(inputStyleAttr(ctx), s.Width(s.Fill), styleAttr)
		if l := strProp(node, "label"); l != "" {
			inp.Label(l)
		}

	case "colorPicker":
		initCol := s.Hex("#5393FF")
		if raw := strProp(node, "value"); raw != "" {
			if c, err := s.ParseHex(raw); err == nil {
				initCol = c
			}
		}
		sig := surface.getOrCreateState(nodeStateKey(surface, node, path), func() any {
			return ui.NewSignal(initCol)
		}).(*ui.Signal[s.Color])
		cp := ui.ColorWell(sig).Style(styleAttr)
		if l := strProp(node, "label"); l != "" {
			cp.Label(l)
		}
		if onChange := node.Props["onChange"]; onChange != nil {
			cp.OnChange(func() {
				c := sig.Peek()
				emitAction(surface, ctx, onChange, map[string]any{
					"value": fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B),
				})
			})
		}

	case "filePicker":
		initVal := strProp(node, "value")
		sig := surface.getOrCreateState(nodeStateKey(surface, node, path), func() any {
			return ui.NewSignal(initVal)
		}).(*ui.Signal[string])
		placeholder := firstNonEmpty(strProp(node, "placeholder"), "No file selected")
		onChange := node.Props["onChange"]
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), styleAttr).Children(func() {
			ui.Text(func() string {
				if v := sig.Get(); v != "" {
					return v
				}
				return placeholder
			}).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(12.5),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.Dynamic(func() s.Attr { return s.TextColor(secondaryTextColor(ctx)) }),
			)
			ui.ButtonBase().
				Label(firstNonEmpty(strProp(node, "label"), "Choose…")).
				Style(buttonStyleAttr(ctx, "secondary")).
				OnClick(func() {
					if ctx.FilePicker != nil {
						paths, err := ctx.FilePicker(map[string]any{
							"directory": boolProp(node, "directory"),
							"multiple":  boolProp(node, "multiple"),
						})
						if err == nil && len(paths) > 0 {
							sig.Set(paths[0])
							emitAction(surface, ctx, onChange, map[string]any{"path": paths[0], "paths": paths})
						}
					} else {
						emitAction(surface, ctx, onChange, map[string]any{"browse": true})
					}
				}).Children(func() {
				ui.Text(firstNonEmpty(strProp(node, "label"), "Choose…"))
			})
		})

	case "form":
		gap := float32(12)
		if g, ok := numProp(node, "gap"); ok {
			gap = float32(g)
		}
		ui.Form(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(gap)).Children(func() {
				renderChildren(surface, node, path, ctx)
			})
		}).Style(s.Width(s.Fill), styleAttr)

	// ======================== Media-Specific ========================
	case "episodeRow":
		title := strProp(node, "title")
		subtitle := strProp(node, "subtitle")
		dur := strProp(node, "duration")
		active := boolProp(node, "active")
		numText := ""
		if v, ok := node.Props["number"]; ok && v != nil {
			numText = fmt.Sprint(v)
		}
		onClick := node.Props["onClick"]
		row := ui.ButtonBase().
			Label(firstNonEmpty(title, "Episode")).
			Style(
				s.Width(s.Fill),
				s.Padding(8, 12),
				s.Radius(8),
				s.Align(s.Center),
				s.Gap(10),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					if ctx.isCinema() {
						pal := ctx.cinemaPalette()
						bg := s.Transparent
						if active {
							bg = pal.Accent.Alpha(0.18)
						}
						return s.Of(s.Background(bg), s.Hover(s.Background(pal.ControlHoverBg)))
					}
					sc := colorsFn()
					bg := s.Transparent
					if active {
						bg = sc.MutedBg
					}
					return s.Of(s.Background(bg), s.Hover(s.Background(sc.HoverBg)))
				}),
				styleAttr,
			)
		if onClick != nil {
			row.OnClick(func() { emitAction(surface, ctx, onClick, map[string]any{"title": title, "number": numText}) })
		}
		row.Children(func() {
			if numText != "" {
				ui.Text(numText).Style(
					s.Width(28),
					s.FontSize(12),
					s.FontWeight(s.Semibold),
					s.FontFeatures("tnum"),
					s.Dynamic(func() s.Attr { return s.TextColor(secondaryTextColor(ctx)) }),
				)
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(title).Style(
					s.FontSize(13),
					s.FontWeight(s.Medium),
					s.SingleLine(true),
					s.Ellipsis("…"),
					s.Dynamic(func() s.Attr { return s.TextColor(primaryTextColor(ctx)) }),
				)
				if subtitle != "" {
					ui.Text(subtitle).Style(
						s.FontSize(11.5),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.Dynamic(func() s.Attr { return s.TextColor(secondaryTextColor(ctx)) }),
					)
				}
			})
			if dur != "" {
				ui.Text(dur).Style(
					s.FontSize(11.5),
					s.FontFeatures("tnum"),
					s.Dynamic(func() s.Attr { return s.TextColor(mutedTextColor(ctx)) }),
				)
			}
		})

	case "mediaSpecs":
		specs := stringSliceProp(node, "specs")
		ui.Row().Style(s.Gap(6), s.Wrap(true), s.Align(s.Center), styleAttr).Children(func() {
			for _, sp := range specs {
				ui.Box().Style(
					s.Padding(2, 6),
					s.Radius(5),
					s.BorderWidth(1),
					s.Dynamic(func() s.Attr {
						if ctx.isCinema() {
							pal := ctx.cinemaPalette()
							return s.Of(s.Background(pal.ControlBg), s.BorderColor(pal.BorderSubtle), s.TextColor(pal.TextSecondary))
						}
						sc := colorsFn()
						return s.Of(s.Background(sc.MutedBg), s.BorderColor(sc.CardBorder), s.TextColor(sc.TextSecondary))
					}),
				).Children(func() {
					ui.Text(sp).Style(s.FontSize(10.5), s.FontWeight(s.Semibold), s.FontFeatures("tnum"))
				})
			}
		})

	case "timePill":
		sec, _ := numProp(node, "time")
		label := firstNonEmpty(strProp(node, "label"), formatTimePill(sec))
		onClick := node.Props["onClick"]
		btn := ui.ButtonBase().
			Label(label).
			Style(
				s.Height(22),
				s.Padding(0, 8),
				s.Radius(999),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					return s.Of(
						s.Background(theme.BrandBlue.Alpha(0.16)),
						s.TextColor(theme.BrandBlue),
						s.Hover(s.Background(theme.BrandBlue.Alpha(0.24))),
					)
				}),
				styleAttr,
			)
		if onClick != nil {
			btn.OnClick(func() { emitAction(surface, ctx, onClick, map[string]any{"time": sec}) })
		}
		btn.Children(func() {
			ui.Text(label).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.FontFeatures("tnum"))
		})

	case "progressBar":
		val, _ := numProp(node, "value")
		val = max(0, min(1, val))
		h := float32(6)
		if hv, ok := numProp(node, "height"); ok && hv > 0 {
			h = float32(hv)
		}
		tone := strProp(node, "tone")
		ui.Box().Style(
			s.Width(s.Fill),
			s.Height(h),
			s.Radius(h/2),
			s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				if ctx.isCinema() {
					return s.Background(ctx.cinemaPalette().SliderTrack)
				}
				return s.Background(colorsFn().MutedBg)
			}),
			styleAttr,
		).Children(func() {
			ui.Box().Style(
				s.Width(s.Percent(float32(val*100))),
				s.Height(h),
				s.Radius(h/2),
				s.Dynamic(func() s.Attr {
					if tone == "" {
						return s.Background(theme.BrandBlue)
					}
					return s.Background(toneTextColor(ctx, tone))
				}),
			)
		})

	case "trackPicker":
		tracks := parseOptionItems(node.Props["tracks"])
		initVal := strProp(node, "selected")
		sig := surface.getOrCreateState(nodeStateKey(surface, node, path), func() any {
			return ui.NewSignal(initVal)
		}).(*ui.Signal[string])
		onChange := node.Props["onChange"]
		ui.Column().Style(s.Width(s.Fill), s.Gap(4), styleAttr).Children(func() {
			if lbl := strProp(node, "label"); lbl != "" {
				ui.Text(lbl).Style(
					s.FontSize(12),
					s.FontWeight(s.Semibold),
					s.Dynamic(func() s.Attr { return s.TextColor(secondaryTextColor(ctx)) }),
				)
			}
			for _, tr := range tracks {
				track := tr
				ui.ButtonBase().
					Label(track.Label).
					Style(
						s.Width(s.Fill),
						s.Padding(6, 10),
						s.Radius(7),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr {
							selected := sig.Get() == track.Value
							if ctx.isCinema() {
								pal := ctx.cinemaPalette()
								if selected {
									return s.Of(s.Background(pal.Accent.Alpha(0.20)), s.TextColor(pal.TextPrimary))
								}
								return s.Of(s.Background(s.Transparent), s.TextColor(pal.TextSecondary), s.Hover(s.Background(pal.ControlHoverBg)))
							}
							sc := colorsFn()
							if selected {
								return s.Of(s.Background(sc.MutedBg), s.TextColor(sc.TextPrimary))
							}
							return s.Of(s.Background(s.Transparent), s.TextColor(sc.TextSecondary), s.Hover(s.Background(sc.HoverBg)))
						}),
					).
					OnClick(func() {
						sig.Set(track.Value)
						emitAction(surface, ctx, onChange, map[string]any{"selected": track.Value})
					}).
					Children(func() {
						ui.Text(track.Label).Style(s.FontSize(12.5), s.SingleLine(true))
						ui.Show(func() bool { return sig.Get() == track.Value }, func() {
							ctx.icon("check", 14)
						})
					})
			}
		})

	// ======================== Data & Feedback ========================
	case "list":
		gap := float32(6)
		if g, ok := numProp(node, "gap"); ok {
			gap = float32(g)
		}
		attrs := []s.Attr{s.Width(s.Fill), s.MinHeight(0), styleAttr}
		if mh, ok := numProp(node, "maxHeight"); ok && mh > 0 {
			attrs = append(attrs, s.MaxHeight(float32(mh)))
		}
		if len(node.Children) > 0 {
			ui.ScrollView().Style(attrs...).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(gap)).Children(func() {
					renderChildren(surface, node, path, ctx)
				})
			})
		} else {
			items := parseOptionItems(node.Props["items"])
			onSelect := node.Props["onSelect"]
			ui.ScrollView().Style(attrs...).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(gap)).Children(func() {
					for i, item := range items {
						it := item
						idx := i
						btn := ui.ButtonBase().
							Label(it.Label).
							Style(
								s.Width(s.Fill),
								s.Padding(6, 10),
								s.Radius(7),
								s.Justify(s.Start),
								s.Cursor(s.CursorPointer),
								s.Dynamic(func() s.Attr {
									if ctx.isCinema() {
										pal := ctx.cinemaPalette()
										return s.Of(s.TextColor(pal.TextPrimary), s.Hover(s.Background(pal.ControlHoverBg)))
									}
									sc := colorsFn()
									return s.Of(s.TextColor(sc.TextPrimary), s.Hover(s.Background(sc.HoverBg)))
								}),
							)
						if onSelect != nil {
							btn.OnClick(func() {
								emitAction(surface, ctx, onSelect, map[string]any{"index": idx, "value": it.Value, "label": it.Label})
							})
						}
						btn.Children(func() {
							ui.Text(it.Label).Style(s.FontSize(12.5), s.SingleLine(true))
						})
					}
				})
			})
		}

	case "table":
		cols := stringSliceProp(node, "columns")
		rows := parseTableRows(node.Props["rows"])
		onRowClick := node.Props["onRowClick"]
		ui.Column().Style(
			s.Width(s.Fill),
			s.Radius(10),
			s.BorderWidth(1),
			s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				if ctx.isCinema() {
					pal := ctx.cinemaPalette()
					return s.Of(s.Background(pal.SurfaceBg), s.BorderColor(pal.BorderSubtle))
				}
				sc := colorsFn()
				return s.Of(s.Background(sc.CardBg), s.BorderColor(sc.CardBorder))
			}),
			styleAttr,
		).Children(func() {
			if len(cols) > 0 {
				ui.Row().Style(
					s.Width(s.Fill),
					s.Padding(8, 12),
					s.Gap(10),
					s.Dynamic(func() s.Attr {
						if ctx.isCinema() {
							pal := ctx.cinemaPalette()
							return s.Of(s.Background(pal.ElevatedBg), s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.BorderSubtle))
						}
						sc := colorsFn()
						return s.Of(s.Background(sc.MutedBg), s.BorderWidth(0, 0, 1, 0), s.BorderColor(sc.Hairline))
					}),
				).Children(func() {
					for _, col := range cols {
						ui.Text(col).Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontSize(11.5),
							s.FontWeight(s.Semibold),
							s.SingleLine(true),
							s.Dynamic(func() s.Attr { return s.TextColor(secondaryTextColor(ctx)) }),
						)
					}
				})
			}
			for rIdx, r := range rows {
				rowIdx := rIdx
				cells := r
				rowEl := ui.Row().Style(
					s.Width(s.Fill),
					s.Padding(7, 12),
					s.Gap(10),
					s.Dynamic(func() s.Attr {
						return s.Of(s.BorderWidth(0, 0, 1, 0), s.BorderColor(hairlineColor(ctx)))
					}),
				)
				if onRowClick != nil {
					rowEl.Style(s.Cursor(s.CursorPointer)).OnClick(func() {
						emitAction(surface, ctx, onRowClick, map[string]any{"rowIndex": rowIdx, "cells": cells})
					})
				}
				rowEl.Children(func() {
					for _, cell := range cells {
						ui.Text(cell).Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontSize(12.5),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.Dynamic(func() s.Attr { return s.TextColor(primaryTextColor(ctx)) }),
						)
					}
				})
			}
		})

	case "banner":
		title := strProp(node, "title")
		msg := strProp(node, "message")
		tone := firstNonEmpty(strProp(node, "tone"), "brand")
		iconName := firstNonEmpty(strProp(node, "icon"), "info")
		ui.Row().Style(
			s.Width(s.Fill),
			s.Padding(10, 12),
			s.Radius(10),
			s.BorderWidth(1),
			s.Gap(10),
			s.Align(s.Start),
			s.Dynamic(func() s.Attr {
				c := toneTextColor(ctx, tone)
				return s.Of(
					s.Background(c.Alpha(0.10)),
					s.BorderColor(c.Alpha(0.30)),
					s.TextColor(c),
				)
			}),
			styleAttr,
		).Children(func() {
			ctx.icon(iconName, 16).Style(s.NoShrink(true))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				if title != "" {
					ui.Text(title).Style(
						s.FontSize(13),
						s.FontWeight(s.Semibold),
						s.Dynamic(func() s.Attr { return s.TextColor(primaryTextColor(ctx)) }),
					)
				}
				if msg != "" {
					ui.Text(msg).Style(
						s.FontSize(12),
						s.Dynamic(func() s.Attr { return s.TextColor(secondaryTextColor(ctx)) }),
					)
				}
				renderChildren(surface, node, path, ctx)
			})
		})

	case "progress":
		val, hasVal := numProp(node, "value")
		label := strProp(node, "label")
		indeterminate := boolProp(node, "indeterminate") || !hasVal
		ui.Row().Style(s.Align(s.Center), s.Gap(8), styleAttr).Children(func() {
			if indeterminate {
				ui.Spinner()
			} else {
				ui.ProgressBar(max(0, min(1, val))).Style(s.Grow(1))
			}
			if label != "" {
				ui.Text(label).Style(
					s.FontSize(12),
					s.Dynamic(func() s.Attr { return s.TextColor(secondaryTextColor(ctx)) }),
				)
			}
		})

	case "skeleton":
		w := float32(120)
		h := float32(16)
		rad := float32(6)
		if v, ok := numProp(node, "width"); ok && v > 0 {
			w = float32(v)
		}
		if v, ok := numProp(node, "height"); ok && v > 0 {
			h = float32(v)
		}
		if v, ok := numProp(node, "radius"); ok && v >= 0 {
			rad = float32(v)
		}
		ui.Box().Style(
			s.Width(w),
			s.Height(h),
			s.Radius(rad),
			s.Dynamic(func() s.Attr {
				if ctx.isCinema() {
					return s.Background(ctx.cinemaPalette().ControlBg)
				}
				return s.Background(colorsFn().MutedBg)
			}),
			styleAttr,
		)

	case "popoverTrigger":
		label := firstNonEmpty(strProp(node, "label"), "Open")
		iconName := strProp(node, "icon")
		variant := firstNonEmpty(strProp(node, "variant"), "secondary")
		initOpen := boolProp(node, "open")
		openSig := surface.getOrCreateState(nodeStateKey(surface, node, path), func() any {
			return ui.NewSignal(initOpen)
		}).(*ui.Signal[bool])
		trigger := ui.ButtonBase().
			Label(label).
			Style(buttonStyleAttr(ctx, variant), s.Gap(6), s.Align(s.Center), styleAttr).
			OnClick(func() { openSig.Set(!openSig.Peek()) }).
			Children(func() {
				if iconName != "" {
					ctx.icon(iconName, 14)
				}
				ui.Text(label)
			})
		ui.Popover(trigger, openSig, func(panel ui.Element) {
			studio.StylePopoverPanel(panel, ctx.studioColors, 0).Style(s.Padding(12), s.MinWidth(180))
			ui.Column().Style(s.Gap(8)).Children(func() {
				renderChildren(surface, node, path, ctx)
			})
		})

	case "contextMenu":
		items := parseOptionItems(node.Props["items"])
		onSelect := node.Props["onSelect"]
		el := ui.Box().Style(styleAttr).Children(func() {
			renderChildren(surface, node, path, ctx)
		})
		if len(items) > 0 {
			el.ContextMenu(func(m *ui.Menu) {
				for _, item := range items {
					it := item
					m.Item(it.Label).OnClick(func() {
						emitAction(surface, ctx, onSelect, map[string]any{"value": it.Value, "label": it.Label})
					})
				}
			})
		}

	default:
		// Defensive fallback if an unvalidated tree is rendered directly.
		renderErrorBoundaryBadge(ctx, surface.PluginID, surface.SurfaceID, fmt.Errorf("unsupported SDUI component %q", node.Type))
	}
}

// Sibling cards use the same palette. One watcher updates their existing
// elements without remounting controls, reloading images or losing focus.
type mediaCardColors struct {
	background, border, title, subtitle s.Color
	style                               appearance.Style
}

type mediaCardElements struct {
	card, frame, title, subtitle ui.Element
	padding, gap                 float32
}

func (el mediaCardElements) apply(c, prev mediaCardColors) {
	a := c.style
	el.frame.Style(s.Background(a.Background("poster", c.background)), s.BorderColor(c.border))
	el.title.Style(s.TextColor(a.Foreground("poster", c.title)))
	el.subtitle.Style(s.TextColor(a.Foreground("poster", c.subtitle)))
	if a == prev.style {
		return
	}
	// Restore every overridden attribute when the skin is disabled. One
	// watcher updates the group, including cards that keep keyboard focus.
	el.card.Style(s.Padding(a.Padding("poster", el.padding)), s.Gap(a.Spacing(el.gap)))
	el.frame.Style(s.Radius(a.Radius("poster", 10)))
	el.title.Style(s.Font(a.FontFamily), s.FontSize(a.FontSize(13)), s.FontWeight(s.Medium), a.Typography(0))
	el.subtitle.Style(s.Font(a.FontFamily), s.FontSize(a.FontSize(11.5)), s.FontWeight(s.Regular), a.Typography(0))
}

type mediaCardGroup struct {
	colors   mediaCardColors
	elements []mediaCardElements
}

var (
	mediaCardStyle          = s.Of(s.Direction(s.Vertical), s.Width(s.Fill), s.Gap(6), s.Cursor(s.CursorPointer))
	mediaFrameStyle         = s.Of(s.Width(s.Fill), s.Radius(10), s.Overflow(s.Clip), s.BorderWidth(1))
	mediaTitleStyle         = s.Of(s.FontSize(13), s.FontWeight(s.Medium), s.SingleLine(true), s.Ellipsis("…"))
	mediaSubtitleStyle      = s.Of(s.FontSize(11.5), s.SingleLine(true), s.Ellipsis("…"))
	mediaProgressTrackStyle = s.Of(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.Height(3), s.Background(s.RGBA(255, 255, 255, 0.25)))
)

func (g *mediaCardGroup) render(surface *SDUISurface, node *SDUINode, ctx RenderContext, styleAttr s.Attr) {
	if len(g.elements) == 0 {
		ui.Watch(func() mediaCardColors {
			if ctx.isCinema() {
				p := ctx.cinemaPalette()
				return mediaCardColors{p.ElevatedBg, p.BorderSubtle, p.TextPrimary, p.TextSecondary, p.Appearance}
			}
			sc := ctx.studioColors()
			return mediaCardColors{sc.MutedBg, sc.CardBorder, sc.TextPrimary, sc.TextSecondary, sc.Appearance}
		}, func(c, prev mediaCardColors) {
			g.colors = c
			for _, el := range g.elements {
				el.apply(c, prev)
			}
		})
	}
	height, label := float32(210), "Poster Card"
	wide := node.Type == "wideCard"
	if wide {
		height, label = 136, "Wide Card"
	}
	title := strProp(node, "title")
	card := ui.ButtonBase().Label(firstNonEmpty(title, label)).Style(mediaCardStyle, styleAttr)
	if onClick := node.Props["onClick"]; onClick != nil {
		card.OnClick(func() { emitAction(surface, ctx, onClick, map[string]any{"title": title}) })
	}
	el := mediaCardElements{card: card, gap: 6}
	if pad, ok := toFloat64(node.Style["padding"]); ok {
		el.padding = float32(pad)
	}
	if gap, ok := toFloat64(node.Style["gap"]); ok {
		el.gap = float32(gap)
	}
	card.Children(func() {
		el.frame = ui.Box().Style(mediaFrameStyle, s.Height(height))
		el.frame.Children(func() {
			if src := strProp(node, "image"); src != "" && ctx.ImageLoader != nil {
				if img := ctx.ImageLoader(src); img != nil {
					ui.Image(func() ui.ImageSource { return img }).Style(s.Width(s.Fill), s.Height(s.Fill))
				}
			}
			if wide {
				if dur := strProp(node, "durationText"); dur != "" {
					ui.Box().Style(s.Position(s.Absolute), s.Right(8), s.Bottom(8), s.Padding(2, 6), s.Radius(5), s.Background(s.RGBA(0, 0, 0, 0.72))).Children(func() {
						ui.Text(dur).Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(s.RGB(255, 255, 255)))
					})
				}
			} else if badges := stringSliceProp(node, "badges"); len(badges) > 0 {
				ui.Row().Style(s.Position(s.Absolute), s.Top(8), s.Left(8), s.Gap(4)).Children(func() {
					for _, badge := range badges {
						ui.Box().Style(s.Padding(2, 6), s.Radius(6), s.Background(s.RGBA(0, 0, 0, 0.72))).Children(func() {
							ui.Text(badge).Style(s.FontSize(10.5), s.FontWeight(s.Semibold), s.TextColor(s.RGB(255, 255, 255)))
						})
					}
				})
			}
			if progress, ok := numProp(node, "progress"); ok && progress > 0 {
				clamped := max(0, min(1, progress))
				ui.Box().Style(mediaProgressTrackStyle).Children(func() {
					ui.Box().Style(s.Width(s.Percent(float32(clamped*100))), s.Height(3), s.Background(theme.BrandBlue))
				})
			}
		})
		if title != "" {
			el.title = ui.Text(title).Style(mediaTitleStyle)
		}
		if subtitle := strProp(node, "subtitle"); subtitle != "" {
			el.subtitle = ui.Text(subtitle).Style(mediaSubtitleStyle)
		}
	})
	el.apply(g.colors, mediaCardColors{})
	g.elements = append(g.elements, el)
}

func renderChildren(surface *SDUISurface, node *SDUINode, path string, ctx RenderContext) {
	var cards *mediaCardGroup
	for i, ch := range node.Children {
		if ch == nil {
			continue
		}
		if cards == nil && (ch.Type == "posterCard" || ch.Type == "wideCard") {
			cards = &mediaCardGroup{elements: make([]mediaCardElements, 0, len(node.Children)-i)}
		}
		key := ch.Key
		if key == "" {
			key = strconv.Itoa(i)
		}
		renderWithCards(surface, ch, path+"."+key, ctx, cards)
	}
}

func applyNodeLabel(el ui.Element, node *SDUINode) {
	if node.Key != "" {
		el.Label(node.Key)
	}
}

func primaryTextColor(ctx RenderContext) s.Color {
	if ctx.isCinema() {
		return ctx.cinemaPalette().TextPrimary
	}
	return ctx.studioColors().TextPrimary
}

func secondaryTextColor(ctx RenderContext) s.Color {
	if ctx.isCinema() {
		return ctx.cinemaPalette().TextSecondary
	}
	return ctx.studioColors().TextSecondary
}

func mutedTextColor(ctx RenderContext) s.Color {
	if ctx.isCinema() {
		return ctx.cinemaPalette().TextMuted
	}
	return ctx.studioColors().TextMuted
}

func hairlineColor(ctx RenderContext) s.Color {
	if ctx.isCinema() {
		return ctx.cinemaPalette().BorderSubtle
	}
	return ctx.studioColors().Hairline
}

func toneTextColor(ctx RenderContext, tone string) s.Color {
	if ctx.isCinema() {
		pal := ctx.cinemaPalette()
		switch tone {
		case "secondary":
			return pal.TextSecondary
		case "muted":
			return pal.TextMuted
		case "brand":
			return pal.Accent
		case "positive":
			return studio.DarkColors.Positive
		case "warning":
			return studio.DarkColors.Warning
		case "danger":
			return pal.Danger
		default:
			return pal.TextPrimary
		}
	}
	sc := ctx.studioColors()
	switch tone {
	case "secondary":
		return sc.TextSecondary
	case "muted":
		return sc.TextMuted
	case "brand":
		return sc.Brand
	case "positive":
		return sc.Positive
	case "warning":
		return sc.Warning
	case "danger":
		return sc.Danger
	default:
		return sc.TextPrimary
	}
}

func buttonStyleAttr(ctx RenderContext, variant string) s.Attr {
	if ctx.isCinema() {
		return s.Of(
			s.Height(28),
			s.Padding(0, 12),
			s.Radius(8),
			s.BorderWidth(1),
			s.FontSize(12.5),
			s.FontWeight(s.Medium),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				pal := ctx.cinemaPalette()
				switch variant {
				case "primary":
					return s.Of(
						s.Background(pal.Accent),
						s.BorderColor(pal.Accent),
						s.TextColor(pal.AccentText),
						s.Hover(s.Background(theme.BrandBlueLight)),
						pal.Appearance.Control("button", 28, 12, 8, 12.5),
					)
				case "danger":
					return s.Of(
						s.Background(pal.Danger.Alpha(0.16)),
						s.BorderColor(pal.Danger.Alpha(0.45)),
						s.TextColor(pal.Danger),
					)
				case "ghost":
					return s.Of(
						s.Background(s.Transparent),
						s.BorderColor(s.Transparent),
						s.TextColor(pal.TextPrimary),
						s.Hover(s.Background(pal.ControlHoverBg)),
						pal.Appearance.Control("button", 28, 12, 8, 12.5),
					)
				default:
					return s.Of(
						s.Background(pal.ControlBg),
						s.BorderColor(pal.BorderSubtle),
						s.TextColor(pal.TextPrimary),
						s.Hover(s.Background(pal.ControlHoverBg)),
						pal.Appearance.Control("button", 28, 12, 8, 12.5),
					)
				}
			}),
		)
	}
	colorsFn := ctx.studioColors
	switch variant {
	case "primary":
		return studio.PrimaryBtnStyle(colorsFn)
	case "danger":
		return studio.DangerBtnStyle(colorsFn)
	case "pill":
		return studio.PillBtnStyle(colorsFn, nil)
	case "ghost":
		return s.Of(
			s.Height(30),
			s.Padding(0, 10),
			s.Radius(8),
			s.FontSize(12.5),
			s.FontWeight(s.Medium),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				sc := colorsFn()
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(sc.TextSecondary),
					s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
					sc.Appearance.Control("button", 30, 10, 8, 12.5),
				)
			}),
		)
	default:
		return studio.SecondaryBtnStyle(colorsFn)
	}
}

func inputStyleAttr(ctx RenderContext) s.Attr {
	if ctx.isCinema() {
		return s.Of(
			s.Height(28),
			s.Padding(4, 10),
			s.Radius(8),
			s.BorderWidth(1),
			s.FontSize(12.5),
			s.Dynamic(func() s.Attr {
				pal := ctx.cinemaPalette()
				return s.Of(
					s.Background(pal.ControlBg),
					s.BorderColor(pal.BorderSubtle),
					s.TextColor(pal.TextPrimary),
					s.Focused(s.BorderColor(pal.Accent)),
					pal.Appearance.Control("input", 28, 10, 8, 12.5),
				)
			}),
		)
	}
	return studio.InputStyle(ctx.studioColors)
}

func selectStyleAttr(ctx RenderContext) s.Attr {
	if ctx.isCinema() {
		return s.Of(
			s.Height(28),
			s.Padding(0, 10),
			s.Radius(8),
			s.BorderWidth(1),
			s.FontSize(12.5),
			s.Dynamic(func() s.Attr {
				pal := ctx.cinemaPalette()
				return s.Of(
					s.Background(pal.ControlBg),
					s.BorderColor(pal.BorderSubtle),
					s.TextColor(pal.TextPrimary),
					pal.Appearance.Control("input", 28, 10, 8, 12.5),
				)
			}),
		)
	}
	return studio.SelectStyle(ctx.studioColors)
}

func parseNodeStyle(st map[string]any) s.Attr {
	if len(st) == 0 {
		return s.Of()
	}
	var storage [12]s.Attr
	attrs := storage[:0]
	if v, ok := st["width"]; ok {
		if l, ok := parseLength(v); ok {
			attrs = append(attrs, s.Width(l))
		}
	}
	if v, ok := st["height"]; ok {
		if l, ok := parseLength(v); ok {
			attrs = append(attrs, s.Height(l))
		}
	}
	if v, ok := toFloat64(st["minWidth"]); ok {
		attrs = append(attrs, s.MinWidth(float32(v)))
	}
	if v, ok := toFloat64(st["maxWidth"]); ok {
		attrs = append(attrs, s.MaxWidth(float32(v)))
	}
	if v, ok := toFloat64(st["minHeight"]); ok {
		attrs = append(attrs, s.MinHeight(float32(v)))
	}
	if v, ok := toFloat64(st["maxHeight"]); ok {
		attrs = append(attrs, s.MaxHeight(float32(v)))
	}
	if v, ok := toFloat64(st["grow"]); ok {
		attrs = append(attrs, s.Grow(float32(v)))
	}
	if v, ok := toFloat64(st["padding"]); ok {
		attrs = append(attrs, s.Padding(float32(v)))
	}
	if v, ok := toFloat64(st["margin"]); ok {
		attrs = append(attrs, s.Margin(float32(v)))
	}
	if v, ok := toFloat64(st["radius"]); ok {
		attrs = append(attrs, s.Radius(float32(v)))
	}
	if v, ok := toFloat64(st["opacity"]); ok {
		attrs = append(attrs, s.Opacity(float32(max(0, min(1, v)))))
	}
	if v, ok := toFloat64(st["gap"]); ok {
		attrs = append(attrs, s.Gap(float32(v)))
	}
	return s.Of(attrs...)
}

func parseLength(v any) (s.Length, bool) {
	if sv, ok := v.(string); ok {
		if sv == "fill" || sv == "100%" {
			return s.Fill, true
		}
		return 0, false
	}
	if f, ok := toFloat64(v); ok {
		return s.Px(float32(f)), true
	}
	return 0, false
}

func parseAlign(v string, fallback s.Alignment) s.Alignment {
	switch v {
	case "start":
		return s.Start
	case "center":
		return s.Center
	case "end":
		return s.End
	case "stretch":
		return s.Stretch
	default:
		return fallback
	}
}

func parseJustify(v string, fallback s.Alignment) s.Alignment {
	switch v {
	case "start":
		return s.Start
	case "center":
		return s.Center
	case "end":
		return s.End
	case "between":
		return s.SpaceBetween
	case "around":
		return s.SpaceAround
	case "evenly":
		return s.SpaceEvenly
	default:
		return fallback
	}
}

func parseWeight(v string, fallback s.Weight) s.Weight {
	switch v {
	case "regular":
		return s.Regular
	case "medium":
		return s.Medium
	case "semibold":
		return s.Semibold
	case "bold":
		return s.Bold
	default:
		return fallback
	}
}

func strProp(n *SDUINode, key string) string {
	if n == nil || n.Props == nil {
		return ""
	}
	if v, ok := n.Props[key].(string); ok {
		return v
	}
	return ""
}

func boolProp(n *SDUINode, key string) bool {
	if n == nil || n.Props == nil {
		return false
	}
	if v, ok := n.Props[key].(bool); ok {
		return v
	}
	return false
}

func numProp(n *SDUINode, key string) (float64, bool) {
	if n == nil || n.Props == nil {
		return 0, false
	}
	return toFloat64(n.Props[key])
}

func stringSliceProp(n *SDUINode, key string) []string {
	if n == nil || n.Props == nil {
		return nil
	}
	switch v := n.Props[key].(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if item != nil {
				out = append(out, fmt.Sprint(item))
			}
		}
		return out
	default:
		return nil
	}
}

type optionItem struct {
	Value string
	Label string
}

func parseOptionItems(raw any) []optionItem {
	switch v := raw.(type) {
	case []string:
		out := make([]optionItem, len(v))
		for i, item := range v {
			out[i] = optionItem{Value: item, Label: item}
		}
		return out
	case []map[string]any:
		out := make([]optionItem, 0, len(v))
		for _, m := range v {
			val := fmt.Sprint(m["value"])
			lbl := fmt.Sprint(m["label"])
			if lbl == "<nil>" || lbl == "" {
				lbl = val
			}
			if val == "<nil>" || val == "" {
				val = lbl
			}
			out = append(out, optionItem{Value: val, Label: lbl})
		}
		return out
	case []any:
		out := make([]optionItem, 0, len(v))
		for _, item := range v {
			switch x := item.(type) {
			case string:
				out = append(out, optionItem{Value: x, Label: x})
			case map[string]any:
				val := ""
				if mv, ok := x["value"]; ok && mv != nil {
					val = fmt.Sprint(mv)
				}
				lbl := ""
				if ml, ok := x["label"]; ok && ml != nil {
					lbl = fmt.Sprint(ml)
				}
				if lbl == "" {
					lbl = val
				}
				if val == "" {
					val = lbl
				}
				out = append(out, optionItem{Value: val, Label: lbl})
			}
		}
		return out
	default:
		return nil
	}
}

func parseTableRows(raw any) [][]string {
	var out [][]string
	switch v := raw.(type) {
	case [][]string:
		return v
	case []any:
		for _, r := range v {
			switch rv := r.(type) {
			case []string:
				out = append(out, rv)
			case []any:
				row := make([]string, len(rv))
				for i, c := range rv {
					if c != nil {
						row[i] = fmt.Sprint(c)
					}
				}
				out = append(out, row)
			}
		}
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func formatTimePill(sec float64) string {
	if sec < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
		sec = 0
	}
	total := int(math.Floor(sec))
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}
