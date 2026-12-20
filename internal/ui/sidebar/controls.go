package sidebar

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sidebarSearchStyle returns a cohesive translucent pill search-field style
// that preserves MyGo SearchField's icon and clear-button insets.
func sidebarSearchStyle() s.Attr {
	tk := cinemaSidebarTokens
	return s.Of(
		s.MinHeight(28),
		s.Padding(5, 26, 5, 28),
		s.Radius(14),
		s.Background(tk.inputBg),
		s.BorderWidth(1),
		s.BorderColor(tk.inputBorder),
		s.TextColor(tk.textPrimary),
		s.FontSize(12),
		ui.Animate(controlPressTransition),
		s.Hover(s.Background(tk.inputHoverBg), s.BorderColor(tk.inputHoverBorder)),
		s.Focused(s.Background(tk.inputFocusBg), s.BorderColor(tk.accent)),
	)
}
