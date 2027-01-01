package sidebar

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

const (
	sidebarControlRadius float32 = 8
	sidebarTabItemPadX   float32 = 10
)

func sidebarContentInset(panelWidth float32) float32 {
	if panelWidth > 0 && panelWidth < chrome.CompactBreakpoint {
		return 12
	}
	return 16
}

func sidebarToolbarButtonStyle() s.Attr {
	tk := chrome.Cinema
	return s.Of(
		s.Radius(sidebarControlRadius),
		s.BorderWidth(1),
		s.BorderColor(tk.InputBorder),
		s.Background(tk.InputBg),
		s.TextColor(tk.TextSecondary),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		ui.Animate(chrome.ControlPress),
		s.Hover(s.Background(tk.InputHoverBg), s.BorderColor(tk.InputHoverBorder), s.TextColor(tk.TextPrimary)),
		s.Pressed(s.Scale(0.96), s.Background(tk.InputPressedBg)),
	)
}

// sidebarSearchStyle returns a unified bordered sidebar search-field style
// (36 DIP height, 8 DIP radius, 1 DIP low-contrast border, 12.5pt text).
func sidebarSearchStyle() s.Attr {
	tk := chrome.Cinema
	return s.Of(
		s.Height(36),
		s.MinHeight(36),
		s.Padding(4, 30, 4, 34),
		s.Radius(sidebarControlRadius),
		s.Background(tk.InputBg),
		s.BorderWidth(1),
		s.BorderColor(tk.InputBorder),
		s.TextColor(tk.TextPrimary),
		s.CaretColor(tk.TextPrimary),
		s.CaretWidth(1.5),
		s.PlaceholderColor(tk.TextMuted),
		s.SelectionColor(tk.Accent.Alpha(0.32)),
		s.FontSize(12.5),
		ui.Animate(chrome.ControlPress),
		s.Hover(s.Background(tk.InputHoverBg), s.BorderColor(tk.InputHoverBorder)),
		s.Focused(s.Background(tk.InputFocusBg), s.BorderColor(tk.InputHoverBorder)),
	)
}

// compactSidebarSearchStyle returns a compact 30px borderless capsule variant
// matching the Cinema Obsidian aesthetic in MiniPlayer mode.
func compactSidebarSearchStyle() s.Attr {
	tk := chrome.Cinema
	pillBg := s.RGBA(255, 255, 255, 0.065)
	pillHover := s.RGBA(255, 255, 255, 0.095)
	pillFocus := s.RGBA(255, 255, 255, 0.115)
	return s.Of(
		s.Height(30),
		s.MinHeight(30),
		s.Padding(4, 26, 4, 30),
		s.Radius(15),
		s.Background(pillBg),
		s.BorderWidth(0),
		s.TextColor(tk.TextPrimary),
		s.CaretColor(tk.TextPrimary),
		s.CaretWidth(1.5),
		s.PlaceholderColor(tk.TextMuted),
		s.SelectionColor(tk.Accent.Alpha(0.32)),
		s.FontSize(12),
		ui.Animate(chrome.ControlPress),
		s.Hover(s.Background(pillHover)),
		s.Focused(s.Background(pillFocus)),
	)
}

// renderSidebarSearchInput renders the docked sidebar bordered search input
// (left search icon, clear button when non-empty, Escape clears).
func renderSidebarSearchInput(query *ui.Signal[string], placeholder, label string, onChange func()) *ui.TextInputElement {
	return renderSearchInputStyled(query, placeholder, label, sidebarSearchStyle(), 11, 13.5, 7, onChange)
}

// renderPlaylistSearchInput renders the playlist search input (bordered in the
// docked sidebar, compact borderless capsule in MiniPlayer mode).
func renderPlaylistSearchInput(query *ui.Signal[string], placeholder, label string, compact bool, onChange func()) *ui.TextInputElement {
	if !compact {
		return renderSidebarSearchInput(query, placeholder, label, onChange)
	}
	return renderSearchInputStyled(query, placeholder, label, compactSidebarSearchStyle(), 10, 13, 6, onChange)
}

func renderSearchInputStyled(
	query *ui.Signal[string],
	placeholder, label string,
	fieldStyle s.Attr,
	iconLeft, iconSize, clearRight float32,
	onChange func(),
) *ui.TextInputElement {
	tk := chrome.Cinema
	inp := ui.TextInput(query).
		Search().
		Placeholder(placeholder).
		OnChange(func() {
			if onChange != nil {
				onChange()
			}
		}).
		OnTextKey(func(k ui.TextKey) bool {
			if k.Key != ui.KeyEscape || k.Mods != 0 || k.Text() == "" {
				return false
			}
			k.SetText("")
			if onChange != nil {
				onChange()
			}
			return true
		})
	inp.Label(label)
	inp.Style(
		s.Width(s.Fill),
		fieldStyle,
	)
	inp.Children(func() {
		ui.Box().
			Role(ui.RoleNone).
			PassThrough(true).
			Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Left(iconLeft),
				s.Width(16),
				s.Align(s.Center),
				s.Justify(s.Center),
			).
			Children(func() {
				ui.Icon(chrome.Icon("search")).Style(s.Width(iconSize), s.Height(iconSize), s.TextColor(tk.TextSecondary))
			})

		ui.Show(func() bool { return query.Get() != "" }, func() {
			ui.Box().
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Bottom(0),
					s.Right(clearRight),
					s.Justify(s.Center),
				).
				Children(func() {
					ui.ButtonBase().
						Label(i18n.T("sidebar.transcript.clearSearch")).
						OnClick(func() {
							query.Set("")
							if onChange != nil {
								onChange()
							}
							inp.Focus()
						}).
						Style(
							s.Width(18),
							s.Height(18),
							s.Radius(9),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.TextColor(tk.TextSecondary),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tk.MutedBg), s.TextColor(tk.TextPrimary)),
						).
						Children(func() {
							ui.Icon(chrome.Icon("x")).Style(s.Width(11), s.Height(11))
						})
				})
		})
	})
	return inp
}
