package studio

import (
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
)

// Switch renders BeePlayer's unified borderless tvOS / Cupertino pill switch
// backed by MyGo's ui.SwitchBase for full keyboard, focus, and ARIA switch semantics.
func Switch(on *ui.Signal[bool], label string, colors func() Colors) ui.Element {
	colors = ensureStudioColors(colors)
	if on == nil {
		on = ui.NewSignal(false)
	}

	sw := ui.SwitchBase(on).
		Style(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(10),
			s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			ui.Animate(RowTransition),
			s.Focused(s.Scale(1.04)),
		)
	if label != "" {
		sw.Label(label)
	}

	sw.Children(func() {
		// Pill track (44x26) with smoothly gliding 20x20 circular thumb.
		ui.Box().
			Role(ui.RoleNone).
			PassThrough(true).
			Style(
				s.Position(s.Relative),
				s.Width(44),
				s.Height(26),
				s.Radius(13),
				s.NoShrink(true),
				ui.Animate(RowTransition),
				s.Dynamic(func() s.Attr {
					sc := colors()
					if on.Get() {
						return s.Background(sc.Brand)
					}
					if sc.Dark {
						return s.Background(s.RGBA(255, 255, 255, 0.16))
					}
					return s.Background(s.RGBA(15, 23, 42, 0.14))
				}),
			).Children(func() {
			ui.Box().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Top(3),
					s.Left(0),
					s.Width(20),
					s.Height(20),
					s.Radius(10),
					s.Background(s.Hex("#FFFFFF")),
					s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, 0.24)}),
					ui.Animate(RowTransition),
					s.Dynamic(func() s.Attr {
						if on.Get() {
							return s.X(21)
						}
						return s.X(3)
					}),
				)
		})

		if label != "" {
			ui.Text(label).
				Role(ui.RoleNone).
				Style(
					s.FontSize(13.5),
					s.FontWeight(s.Medium),
					s.SingleLine(true),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
		}
	})

	return sw
}

// Checkbox renders BeePlayer's unified borderless tvOS rounded checkbox
// backed by MyGo's ui.CheckboxBase for full keyboard, focus, and ARIA checkbox semantics.
func Checkbox(checked *ui.Signal[bool], label string, colors func() Colors) ui.Element {
	colors = ensureStudioColors(colors)
	if checked == nil {
		checked = ui.NewSignal(false)
	}

	cb := ui.CheckboxBase(checked).
		Style(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Gap(9),
			s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			ui.Animate(RowTransition),
			s.Focused(s.Scale(1.03)),
		)
	if label != "" {
		cb.Label(label)
	}

	cb.Children(func() {
		ui.Box().
			Role(ui.RoleNone).
			PassThrough(true).
			Style(
				s.Width(20),
				s.Height(20),
				s.Radius(6),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
				ui.Animate(RowTransition),
				s.Dynamic(func() s.Attr {
					sc := colors()
					if checked.Get() {
						return s.Background(sc.Brand)
					}
					if sc.Dark {
						return s.Background(s.RGBA(255, 255, 255, 0.14))
					}
					return s.Background(s.RGBA(15, 23, 42, 0.10))
				}),
			).Children(func() {
			ui.Show(checked.Get, func() {
				themeLineIcon(colors, line.Check(), 13, 2.4, func(bool) s.Color { return s.Hex("#FFFFFF") })
			})
		})

		if label != "" {
			ui.Text(label).
				Role(ui.RoleNone).
				Style(
					s.FontSize(13.5),
					s.FontWeight(s.Medium),
					s.SingleLine(true),
					s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
				)
		}
	})

	return cb
}

// SegmentedElement wraps BeePlayer's unified borderless tvOS segmented control
// backed by MyGo's ui.SegmentedBase (Left/Right arrow focus navigation + ARIA radiogroup).
type SegmentedElement struct {
	group    ui.Element
	segments []ui.Element
}

// Label sets the accessible label of the segmented group.
func (el *SegmentedElement) Label(label string) *SegmentedElement {
	if el != nil {
		el.group.Label(label)
	}
	return el
}

// Style appends style overrides onto the outer segmented track.
func (el *SegmentedElement) Style(attrs ...s.Attr) *SegmentedElement {
	if el != nil {
		el.group.Style(attrs...)
	}
	return el
}

// Disabled disables the segmented group and all its choices.
func (el *SegmentedElement) Disabled(v any) *SegmentedElement {
	if el == nil {
		return nil
	}
	switch x := v.(type) {
	case bool:
		el.group.Disabled(x)
		for _, seg := range el.segments {
			seg.Disabled(x)
		}
	case func() bool:
		el.group.Disabled(x)
		for _, seg := range el.segments {
			seg.Disabled(x)
		}
	case *ui.Signal[bool]:
		if x != nil {
			el.group.Disabled(x)
			for _, seg := range el.segments {
				seg.Disabled(x)
			}
		}
	case *ui.Memo[bool]:
		if x != nil {
			el.group.Disabled(x)
			for _, seg := range el.segments {
				seg.Disabled(x)
			}
		}
	}
	return el
}

// OnChange fires when the user picks a segment.
func (el *SegmentedElement) OnChange(fn func()) *SegmentedElement {
	if el != nil {
		el.group.OnChange(fn)
	}
	return el
}

// Choice returns the i-th segment ui.Element for per-choice styling if needed.
func (el *SegmentedElement) Choice(i int) ui.Element {
	if el == nil || i < 0 || i >= len(el.segments) {
		return ui.Element{}
	}
	return el.segments[i]
}

// Segmented renders a borderless frosted capsule segmented control backed by ui.SegmentedBase.
func Segmented(selected *ui.Signal[int], labels []string, colors func() Colors) *SegmentedElement {
	colors = ensureStudioColors(colors)
	if selected == nil {
		selected = ui.NewSignal(0)
	}

	parts := ui.SegmentedBase(selected)
	segs := make([]ui.Element, 0, len(labels))

	parts.Group.
		Style(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Padding(3),
			s.Gap(2),
			s.Radius(18),
			s.BorderWidth(0),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				sc := colors()
				if sc.Dark {
					return s.Background(s.RGBA(255, 255, 255, 0.08))
				}
				return s.Background(s.RGBA(15, 23, 42, 0.055))
			}),
		).Children(func() {
		for idx, lbl := range labels {
			i := idx
			text := lbl
			seg := parts.Segment().
				Label(text).
				Style(
					s.Height(30),
					s.MinHeight(30),
					s.Padding(0, 14),
					s.Radius(15),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					ui.Animate(RowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						isSel := selected.Get() == i
						if isSel {
							if sc.Dark {
								return s.Of(
									s.Background(s.RGBA(255, 255, 255, 0.16)),
									s.TextColor(sc.TextPrimary),
									s.Shadow(s.BoxShadow{Y: 1, Blur: 4, Color: s.RGBA(0, 0, 0, 0.30)}),
									s.Focused(s.Background(s.RGBA(255, 255, 255, 0.22)), s.Scale(1.03)),
								)
							}
							return s.Of(
								s.Background(s.Hex("#FFFFFF")),
								s.TextColor(sc.TextPrimary),
								s.Shadow(s.BoxShadow{Y: 1, Blur: 4, Color: s.RGBA(15, 23, 42, 0.10)}),
								s.Focused(s.Scale(1.03)),
							)
						}
						return s.Of(
							s.Background(s.Transparent),
							s.TextColor(sc.TextSecondary),
							s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
							s.Focused(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary), s.Scale(1.03)),
						)
					}),
				)
			seg.Children(func() {
				ui.Text(text).
					Role(ui.RoleNone).
					Style(
						s.FontSize(13),
						s.SingleLine(true),
						s.Dynamic(func() s.Attr {
							if selected.Get() == i {
								return s.FontWeight(s.Semibold)
							}
							return s.FontWeight(s.Medium)
						}),
					)
			})
			segs = append(segs, seg)
		}
	})

	return &SegmentedElement{
		group:    parts.Group,
		segments: segs,
	}
}

// TabVariant selects the visual indicator style for studio.Tabs.
type TabVariant int

const (
	// TabUnderline renders borderless editorial typography with a spring-animated horizontal bottom bar.
	TabUnderline TabVariant = iota
	// TabPill renders a frosted capsule platter with a spring-animated sliding active pill.
	TabPill
)

// TabsElement wraps a unified tvOS tab bar backed by MyGo's ui.TabsBase
// (Left/Right/Home/End keyboard & remote focus navigation + ARIA tablist/tab).
type TabsElement struct {
	list ui.Element
}

// Label sets the accessible label of the tab list.
func (el *TabsElement) Label(label string) *TabsElement {
	if el != nil {
		el.list.Label(label)
	}
	return el
}

// Style appends style overrides to the tab list row.
func (el *TabsElement) Style(attrs ...s.Attr) *TabsElement {
	if el != nil {
		el.list.Style(attrs...)
	}
	return el
}

// OnChange fires when the user selects a different tab.
func (el *TabsElement) OnChange(fn func()) *TabsElement {
	if el != nil {
		el.list.OnChange(fn)
	}
	return el
}

var studioTabSpring = &ui.Transition{
	Animation: ui.Animation{
		Spring: ui.SpringOptions{
			Duration: 220 * time.Millisecond,
			Bounce:   0.06,
		},
		Oklab: true,
	},
}

type studioTabIndicatorMatch struct {
	id *byte
}

// Tabs renders a unified borderless tab bar backed by ui.TabsBase with a spring-animated
// sliding active indicator (either TabUnderline or TabPill).
func Tabs(selected *ui.Signal[int], labels []string, variant TabVariant, colors func() Colors) *TabsElement {
	colors = ensureStudioColors(colors)
	if selected == nil {
		selected = ui.NewSignal(0)
	}

	parts := ui.TabsBase(selected)
	tabEls := make([]ui.Element, len(labels))

	rowH := float32(40)
	if variant == TabPill {
		rowH = 38
	}

	list := parts.List
	if variant == TabPill {
		list.Style(
			s.Position(s.Relative),
			s.Direction(s.Horizontal),
			s.Height(rowH),
			s.Padding(3),
			s.Gap(2),
			s.Radius(19),
			s.BorderWidth(0),
			s.Align(s.Center),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				sc := colors()
				if sc.Dark {
					return s.Background(s.RGBA(255, 255, 255, 0.08))
				}
				return s.Background(s.RGBA(15, 23, 42, 0.055))
			}),
		)
	} else {
		list.Style(
			s.Position(s.Relative),
			s.Direction(s.Horizontal),
			s.Height(rowH),
			s.Gap(22),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.NoShrink(true),
		)
	}

	var barX, barW *ui.Animated
	var placed *ui.Signal[bool]
	var underlineTransition *ui.Transition
	if variant == TabPill {
		barX = ui.NewAnimated(float32(0), studioTabSpring.Animation)
		barW = ui.NewAnimated(float32(0), studioTabSpring.Animation)
		placed = ui.NewSignal(false)
	} else {
		underlineTransition = &ui.Transition{
			Animation: studioTabSpring.Animation,
			Match:     studioTabIndicatorMatch{id: new(byte)},
		}
	}

	syncIndicator := func(idx int, animate bool) {
		if variant != TabPill || !list.Valid() || idx < 0 || idx >= len(tabEls) {
			return
		}
		el := tabEls[idx]
		if !el.Valid() {
			return
		}
		sr, er := list.Bounds(), el.Bounds()
		if sr.W <= 0 || er.W <= 0 {
			return
		}
		relX := er.X - sr.X
		if relX < 0 {
			relX = 0
		}
		if animate && placed.Peek() {
			barX.Set(relX)
			barW.Set(er.W)
		} else {
			barX.Jump(relX)
			barW.Jump(er.W)
		}
		if !placed.Peek() {
			placed.Set(true)
		}
	}

	listSize := list.Size()
	var tabSizes []ui.Reader[ui.Size]
	revealTab := func(idx int) {
		if idx >= 0 && idx < len(tabEls) && tabEls[idx].Valid() {
			tabEls[idx].ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true})
		}
	}
	ui.Watch(listSize.Get, func(_, _ ui.Size) {
		cur := selected.Peek()
		if variant == TabPill {
			animate := placed.Peek() && ui.Untrack(func() bool { return !barX.Settled() || !barW.Settled() })
			syncIndicator(cur, animate)
		}
		revealTab(cur)
	})
	ui.Watch(selected.Get, func(cur, prev int) {
		if cur != prev {
			if variant == TabPill {
				syncIndicator(cur, true)
			}
			revealTab(cur)
		}
	})

	attachTabBarScrub(
		list,
		func() int { return len(tabEls) },
		func(idx int) (ui.Rect, bool) {
			if idx < 0 || idx >= len(tabEls) || !tabEls[idx].Valid() {
				return ui.Rect{}, false
			}
			return tabEls[idx].Bounds(), true
		},
		func() int { return selected.Peek() },
		func(idx int) {
			if idx >= 0 && idx < len(tabEls) && selected.Peek() != idx {
				selected.Set(idx)
			}
		},
		nil,
	)

	list.Children(func() {
		if variant == TabPill {
			ui.Show(placed.Get, func() {
				ui.Box().
					Role(ui.RoleNone).
					Label("Tab Active Pill").
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(3),
						s.Left(0),
						s.Height(32),
						s.Radius(16),
						s.ZIndex(0),
						s.Dynamic(func() s.Attr {
							sc := colors()
							return s.Of(
								s.X(barX.Get()),
								s.Width(barW.Get()),
								s.Background(sc.PrimaryBg),
								s.Shadow(s.BoxShadow{Y: 2, Blur: 8, Color: sc.Shadow}),
							)
						}),
					)
			})
		}

		for idx, lbl := range labels {
			i := idx
			text := lbl
			isActive := func() bool { return selected.Get() == i }
			tab := parts.Tab().Label(text)
			if variant == TabPill {
				tab.Style(
					s.Position(s.Relative),
					s.ZIndex(1),
					s.Height(32),
					s.MinHeight(32),
					s.Padding(0, 14),
					s.Radius(16),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					ui.Animate(NavTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						if isActive() {
							if !placed.Get() {
								return s.Of(s.Background(sc.PrimaryBg), s.TextColor(sc.PrimaryText))
							}
							return s.Of(s.Background(s.Transparent), s.TextColor(sc.PrimaryText))
						}
						return s.Of(
							s.Background(s.Transparent),
							s.TextColor(sc.TextSecondary),
							s.Hover(s.Background(sc.HoverBg), s.TextColor(sc.TextPrimary)),
							s.Focused(s.TextColor(sc.TextPrimary)),
						)
					}),
				)
			} else {
				tab.Style(
					s.Position(s.Relative),
					s.ZIndex(1),
					s.Height(rowH),
					s.MinHeight(rowH),
					s.Padding(0, 0, 2, 0),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.Background(s.Transparent),
					ui.Animate(NavTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						if isActive() {
							return s.TextColor(sc.TextPrimary)
						}
						return s.Of(
							s.TextColor(sc.TextSecondary),
							s.Hover(s.TextColor(sc.TextPrimary)),
							s.Focused(s.TextColor(sc.TextPrimary)),
						)
					}),
				)
			}
			tab.Children(func() {
				fs := float32(14.5)
				if variant == TabPill {
					fs = 13.5
				}
				ui.Text(text).
					Role(ui.RoleNone).
					Style(
						s.FontSize(fs),
						s.SingleLine(true),
						s.Dynamic(func() s.Attr {
							if isActive() {
								return s.FontWeight(s.Semibold)
							}
							return s.FontWeight(s.Medium)
						}),
					)
				if variant == TabUnderline {
					ui.Show(isActive, func() {
						ui.Box().
							Role(ui.RoleNone).
							Label("Tab Active Underline").
							PassThrough(true).
							Style(
								s.Position(s.Absolute),
								s.Left(0),
								s.Right(0),
								s.Bottom(1),
								s.Height(3),
								s.Radius(1.5),
								s.ZIndex(2),
								ui.Animate(underlineTransition),
								s.Dynamic(func() s.Attr { return s.Background(colors().TextPrimary) }),
							)
					})
				}
			})
			tabEls[i] = tab
			if variant == TabPill {
				tabSizes = append(tabSizes, tab.Size())
			}
		}
	})

	if variant == TabPill && len(tabSizes) > 0 {
		ui.Watch(func() float32 {
			var sum float32
			for _, sz := range tabSizes {
				s := sz.Get()
				sum += s.Width*1000 + s.Height
			}
			return sum
		}, func(_, _ float32) {
			syncIndicator(selected.Peek(), placed.Peek())
		})
	}

	return &TabsElement{list: list}
}

func readFloatValue[V ui.FloatValue](v V) float64 {
	switch x := any(v).(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case func() float64:
		if x == nil {
			return 0
		}
		return x()
	case *ui.Signal[float64]:
		if x == nil {
			return 0
		}
		return x.Get()
	case *ui.Memo[float64]:
		if x == nil {
			return 0
		}
		return x.Get()
	default:
		return 0
	}
}

// Slider renders BeePlayer's unified borderless tvOS pill-track slider backed by
// MyGo's ui.SliderBase (drag, click-to-seek, keyboard/remote step navigation, and ARIA slider).
func Slider[L, H ui.FloatValue](
	value *ui.Signal[float64],
	lo L,
	hi H,
	colors func() Colors,
	opts ...ui.SliderOptions,
) ui.Element {
	colors = ensureStudioColors(colors)
	if value == nil {
		value = ui.NewSignal(0.0)
	}

	sl := ui.SliderBase(value, lo, hi, opts...).
		Style(
			s.Height(26),
			s.MinHeight(26),
			s.Padding(0, 9),
			s.Cursor(s.CursorPointer),
		)

	sl.Draw(func(p *ui.Painter, r ui.Rect) {
		sc := colors()
		loV := ui.Untrack(func() float64 { return readFloatValue(lo) })
		hiV := ui.Untrack(func() float64 { return readFloatValue(hi) })
		cur := value.Peek()
		frac := 0.0
		if hiV > loV {
			frac = (cur - loV) / (hiV - loV)
		}
		if math.IsNaN(frac) || frac < 0 {
			frac = 0
		} else if frac > 1 {
			frac = 1
		}

		const padX float32 = 9
		const trackH float32 = 6
		trackW := r.W - padX*2
		if trackW < 4 {
			trackW = r.W
		}
		trackX := r.X + padX
		trackY := r.Y + (r.H-trackH)/2

		trackCol := s.RGBA(15, 23, 42, 0.12)
		if sc.Dark {
			trackCol = s.RGBA(255, 255, 255, 0.16)
		}
		if p.Disabled() {
			trackCol = trackCol.Alpha(0.45)
		}
		p.Fill(ui.Rect{X: trackX, Y: trackY, W: trackW, H: trackH}, trackCol, trackH/2)

		fillW := trackW * float32(frac)
		fillCol := sc.Brand
		if p.Disabled() {
			fillCol = fillCol.Alpha(0.45)
		}
		if fillW > 0 {
			p.Fill(ui.Rect{X: trackX, Y: trackY, W: max(fillW, trackH), H: trackH}, fillCol, trackH/2)
		}

		thumbD := float32(18)
		if p.Hovered() {
			thumbD = 20
		}
		cx := trackX + fillW
		cy := r.Y + r.H/2
		thumbR := ui.Rect{X: cx - thumbD/2, Y: cy - thumbD/2, W: thumbD, H: thumbD}
		// Subtle drop shadow under thumb.
		p.Fill(ui.Rect{X: thumbR.X, Y: thumbR.Y + 1.5, W: thumbR.W, H: thumbR.H}, s.RGBA(0, 0, 0, 0.24), thumbD/2)
		thumbCol := s.Hex("#FFFFFF")
		if p.Disabled() {
			thumbCol = s.RGBA(255, 255, 255, 0.65)
		}
		p.Fill(thumbR, thumbCol, thumbD/2)
	})

	ui.Effect(func() {
		_ = value.Get()
		_ = colors()
		sl.Repaint()
	})

	return sl
}

// Reserve room for the leading search and trailing clear icons even when a
// plugin removes all input padding.
func searchAppearance(sc Colors, height, fontSize, left float32) s.Attr {
	a := sc.Appearance
	return s.Of(
		a.Control("input", height, 12, height/2, fontSize),
		s.PaddingLeft(max(left, a.Padding("input", 12))),
		s.PaddingRight(max(30, a.Padding("input", 12))),
		ui.Animate(a.Transition(RowTransition)),
	)
}

// SearchInput renders BeePlayer's unified borderless frosted pill search field
// backed by MyGo's ui.TextInputBase, with leading search icon and auto clear button.
func SearchInput(value *ui.Signal[string], colors func() Colors) *ui.TextInputElement {
	colors = ensureStudioColors(colors)
	if value == nil {
		value = ui.NewSignal("")
	}

	inp := ui.TextInputBase(value).
		Search().
		OnTextKey(func(k ui.TextKey) bool {
			if k.Key != ui.KeyEscape || k.Mods != 0 || k.Text() == "" {
				return false
			}
			k.SetText("")
			return true
		})

	inp.Style(
		s.Height(38),
		s.MinHeight(38),
		s.Padding(4, 30, 4, 36),
		s.Radius(19),
		s.BorderWidth(0),
		s.FontSize(13.5),
		s.Dynamic(func() s.Attr {
			sc := colors()
			bg := s.RGBA(15, 23, 42, 0.055)
			hoverBg := s.RGBA(15, 23, 42, 0.09)
			focusBg := s.RGBA(15, 23, 42, 0.11)
			if sc.Dark {
				bg = s.RGBA(255, 255, 255, 0.08)
				hoverBg = s.RGBA(255, 255, 255, 0.13)
				focusBg = s.RGBA(255, 255, 255, 0.16)
			}
			if strings.TrimSpace(value.Get()) != "" {
				if sc.Dark {
					bg = sc.Brand.Alpha(0.14)
				} else {
					bg = sc.Brand.Alpha(0.10)
				}
			}
			return s.Of(
				s.Background(bg),
				s.TextColor(sc.TextPrimary),
				s.Hover(s.Background(hoverBg)),
				s.Focused(s.Background(focusBg)),
				searchAppearance(sc, 38, 13.5, 36),
			)
		}),
	)

	inp.Children(func() {
		ui.Box().
			Role(ui.RoleNone).
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Left(12),
				s.Width(16),
				s.Align(s.Center),
				s.Justify(s.Center),
			).Children(func() {
			themeLineIcon(colors, line.Search(), 14, 1.85, func(dark bool) s.Color {
				if strings.TrimSpace(value.Get()) != "" {
					return colors().Brand
				}
				return SubtleIconColor(dark)
			})
		})

		ui.Show(func() bool { return value.Get() != "" }, func() {
			ui.Box().Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Right(6),
				s.Justify(s.Center),
			).Children(func() {
				ui.ButtonBase().
					Label("Clear Search").
					OnClick(func() {
						value.Set("")
						inp.Focus()
					}).
					Style(
						s.Width(20),
						s.Height(20),
						s.Radius(10),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr { return s.Hover(s.Background(colors().HoverBg)) }),
					).Children(func() {
					themeLineIcon(colors, line.X(), 12, 1.85, SubtleIconColor)
				})
			})
		})
	})

	return inp
}

// ButtonVariant selects the visual hierarchy of studio.Button.
type ButtonVariant int

const (
	ButtonSecondary ButtonVariant = iota
	ButtonPrimary
	ButtonDanger
	ButtonDangerSolid
	ButtonGhost
)

// Button renders BeePlayer's unified borderless capsule action button backed by
// MyGo's ui.ButtonBase for full keyboard, tvOS focus, and ARIA button semantics.
func Button(label string, variant ButtonVariant, colors func() Colors, onClick func()) ui.Element {
	colors = ensureStudioColors(colors)
	var styleAttr s.Attr
	fontWeight := s.Medium
	switch variant {
	case ButtonPrimary:
		styleAttr = PrimaryBtnStyle(colors)
		fontWeight = s.Semibold
	case ButtonDanger:
		styleAttr = DangerBtnStyle(colors)
	case ButtonDangerSolid:
		styleAttr = DangerSolidBtnStyle(colors)
		fontWeight = s.Semibold
	case ButtonGhost:
		styleAttr = GhostBtnStyle(colors)
	default:
		styleAttr = SecondaryBtnStyle(colors)
	}

	btn := ui.ButtonBase().
		Label(label).
		Style(
			styleAttr,
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Gap(6),
		)
	if onClick != nil {
		btn.OnClick(onClick)
	}
	btn.Children(func() {
		ui.Text(label).
			Role(ui.RoleNone).
			Style(
				s.FontSize(13),
				s.FontWeight(fontWeight),
				s.Dynamic(func() s.Attr { return colors().Appearance.Typography(13) }),
				s.SingleLine(true),
			)
	})
	return btn
}

// IconButton renders a circular borderless frosted icon button backed by ui.ButtonBase
// (ideal for modal close buttons and compact toolbar controls).
func IconButton(label string, size float32, colors func() Colors, onClick func(), renderIcon func()) ui.Element {
	colors = ensureStudioColors(colors)
	if size <= 0 {
		size = 32
	}
	btn := ui.ButtonBase().
		Label(label).
		Style(
			s.Width(size),
			s.Height(size),
			s.Radius(size/2),
			s.BorderWidth(0),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			ui.Animate(RowTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				bg, hover, active := PillSurfaceColors(sc)
				return s.Of(
					s.Background(bg),
					s.TextColor(sc.TextSecondary),
					s.Hover(s.Background(hover), s.TextColor(sc.TextPrimary)),
					s.Pressed(s.Background(active), s.TextColor(sc.TextPrimary)),
					s.Focused(s.Background(hover), s.TextColor(sc.TextPrimary), s.Scale(1.06)),
					s.Disabled(s.Opacity(0.42)),
				)
			}),
		)
	if onClick != nil {
		btn.OnClick(onClick)
	}
	if renderIcon != nil {
		btn.Children(renderIcon)
	}
	return btn
}

// TextInput renders BeePlayer's unified borderless frosted text field backed by
// MyGo's ui.TextInputBase.
func TextInput(value *ui.Signal[string], colors func() Colors) *ui.TextInputElement {
	colors = ensureStudioColors(colors)
	if value == nil {
		value = ui.NewSignal("")
	}
	inp := ui.TextInputBase(value)
	inp.Style(InputStyle(colors))
	return inp
}
