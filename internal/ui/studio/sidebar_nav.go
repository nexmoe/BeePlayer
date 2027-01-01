package studio

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const sidebarNavRadius float32 = 9999

// NavListEntry pairs a sidebar row with its optional group heading.
type NavListEntry struct {
	Group string
	Row   NavRowOptions
}

// SidebarNavList layers two traveling highlights behind a scrollable sidebar's rows.
func SidebarNavList(entries []NavListEntry, colors func() Colors) []ui.Element {
	rows := make([]ui.Element, len(entries))
	hovered := ui.NewSignal(-1)
	hasHover := ui.NewSignal(false)
	focused := ui.NewSignal(-1)
	selected := func() int {
		for i, entry := range entries {
			if entry.Row.Selected != nil && entry.Row.Selected() {
				return i
			}
		}
		return -1
	}

	list := ui.Column().Style(s.Position(s.Relative), s.Width(s.Fill), s.Gap(2))
	size := list.Size()
	rowBounds := func(i int) ui.Rect {
		bounds := rows[i].LayoutBounds()
		bounds.Y -= list.LayoutBounds().Y
		return bounds
	}
	list.OnPointerMove(func(_, y float32) {
		nearest := -1
		dist := float32(0)
		for i := range rows {
			bounds := rowBounds(i)
			if bounds.H <= 0 {
				continue
			}
			// Keep the highlight moving through the spacing and group headings.
			d := max(bounds.Y-y, y-(bounds.Y+bounds.H), 0)
			if nearest < 0 || d < dist {
				nearest, dist = i, d
			}
		}
		if nearest >= 0 {
			hovered.Set(nearest)
			hasHover.Set(true)
		}
	}).OnHover(func(in bool) {
		if !in {
			hasHover.Set(false)
		}
	}).Children(func() {
		highlight := func(label string, target func() int, visible func() bool, transition *ui.Transition, isSelected bool) {
			ui.Show(func() bool { return size.Get().Height > 0 && visible() }, func() {
				ui.Box().Role(ui.RoleNone).Label(label).PassThrough(true).Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Left(0),
					s.Width(s.Fill),
					s.Radius(sidebarNavRadius),
					s.Dynamic(func() s.Attr { return ui.Animate(colors().Appearance.Transition(transition)) }),
					s.Enter(s.Opacity(0)),
					s.Exit(s.Opacity(0)),
					s.Dynamic(func() s.Attr {
						_ = size.Get()
						i := target()
						if i < 0 {
							return s.Attr{}
						}
						bounds := rowBounds(i)
						isBig := entries[i].Row.BigScreen != nil && entries[i].Row.BigScreen()
						// In Big Screen mode, avoid stacking the selected background pill underneath
						// the luminous frosted focus pill when the selected row itself holds focus.
						if isSelected && isBig && focused.Get() == i {
							return s.Of(
								s.Y(bounds.Y),
								s.Height(bounds.H),
								s.Background(s.Transparent),
								s.Opacity(0),
							)
						}
						sc := colors()
						return s.Of(
							s.Y(bounds.Y),
							s.Height(bounds.H),
							s.Radius(sc.Appearance.Radius("sidebar", bounds.H/2)),
							s.Background(sidebarNavHighlightColor(sc, entries[i].Row.Soft, isSelected)),
							s.Opacity(1),
						)
					}),
				)
			})
		}
		highlight("Settings Sidebar Selected Highlight", selected, func() bool { return selected() >= 0 }, SidebarSelectedTransition, true)
		highlight("Settings Sidebar Hover Highlight", hovered.Get, hasHover.Get, SidebarHoverTransition, false)

		lastGroup := ""
		for i, entry := range entries {
			if entry.Group != "" && entry.Group != lastGroup {
				SidebarGroupHeader(entry.Group, i == 0, colors, nil)
				lastGroup = entry.Group
			}
			idx := i
			rows[i] = sidebarNavRow(entry.Row, colors, func() bool {
				return hasHover.Get() && hovered.Get() == idx
			}, func(in bool) {
				if in {
					focused.Set(idx)
				} else if focused.Peek() == idx {
					focused.Set(-1)
				}
			}).Style(s.ZIndex(1))
		}
	})
	return rows
}

func sidebarNavHighlightColor(sc Colors, soft, selected bool) s.Color {
	if selected {
		if !soft {
			return sc.MutedBg
		}
		if sc.Dark {
			return s.RGBA(255, 255, 255, 0.12)
		}
		return s.Hex("#EFEFEF")
	}
	if !soft {
		return sc.HoverBg
	}
	if sc.Dark {
		return s.RGBA(255, 255, 255, 0.06)
	}
	return s.RGBA(0, 0, 0, 0.045)
}
