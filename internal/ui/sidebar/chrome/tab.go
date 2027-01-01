package chrome

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Tab describes a destination in the tab strip or its overflow menu.
// Status reads the live dot color independently of the tab list so that
// streaming updates do not rebuild the strip or interrupt its underline.
type Tab struct {
	Key           string
	Label         string
	DividerBefore bool
	Badge         string
	Select        func()
	Close         func()
	Status        func() (s.Color, bool)
}

func (t Tab) RenderStatus(overlay bool) {
	if t.Status == nil {
		return
	}
	ui.Show(func() bool {
		_, visible := t.Status()
		return visible
	}, func() {
		dot := ui.Box().Label("Tab status "+t.Key).Style(
			s.NoShrink(true),
			s.Width(6),
			s.Height(6),
			s.Radius(3),
			s.Dynamic(func() s.Attr {
				color, _ := t.Status()
				return s.Background(color)
			}),
		)
		if overlay {
			dot.PassThrough(true).Style(
				s.Position(s.Absolute),
				s.Top(-1),
				s.Right(-8),
			)
		}
	})
}
