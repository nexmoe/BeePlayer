package sidebar

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

// sidebarSearchStyle returns a VidBee-aligned flat bordered search-field style
// matching TranscriptCaptionsPane's h-9 rounded-md border bg-background pl-8 text-sm input.
func sidebarSearchStyle() s.Attr {
	tk := cinemaSidebarTokens
	return s.Of(
		s.Height(36),
		s.MinHeight(36),
		s.Padding(6, 28, 6, 32),
		s.Radius(6),
		s.Background(tk.inputBg),
		s.BorderWidth(1),
		s.BorderColor(tk.inputBorder),
		s.TextColor(tk.textPrimary),
		s.CaretColor(tk.textPrimary),
		s.CaretWidth(1.5),
		s.PlaceholderColor(tk.textMuted),
		s.SelectionColor(tk.accent.Alpha(0.32)),
		s.FontSize(14),
		ui.Animate(controlPressTransition),
		s.Hover(s.Background(tk.inputHoverBg), s.BorderColor(tk.inputHoverBorder)),
		s.Focused(s.Background(tk.inputFocusBg), s.BorderColor(tk.accent)),
	)
}

// compactSidebarSearchStyle returns a compact 32px variant of sidebarSearchStyle
// preserving exact visual parity with the Transcript tab's search input.
func compactSidebarSearchStyle() s.Attr {
	tk := cinemaSidebarTokens
	return s.Of(
		s.Height(32),
		s.MinHeight(32),
		s.Padding(4, 26, 4, 28),
		s.Radius(6),
		s.Background(tk.inputBg),
		s.BorderWidth(1),
		s.BorderColor(tk.inputBorder),
		s.TextColor(tk.textPrimary),
		s.CaretColor(tk.textPrimary),
		s.CaretWidth(1.5),
		s.PlaceholderColor(tk.textMuted),
		s.SelectionColor(tk.accent.Alpha(0.32)),
		s.FontSize(13),
		ui.Animate(controlPressTransition),
		s.Hover(s.Background(tk.inputHoverBg), s.BorderColor(tk.inputHoverBorder)),
		s.Focused(s.Background(tk.inputFocusBg), s.BorderColor(tk.accent)),
	)
}

// renderSidebarSearchInput renders a crisp flat bordered search input matching VidBee's
// video detail sidebar (left search icon, clear button when non-empty, Escape clears).
func renderSidebarSearchInput(query *ui.Signal[string], placeholder, label string, onChange func()) *ui.TextInputElement {
	return renderSearchInputStyled(query, placeholder, label, sidebarSearchStyle(), 10, 14, 8, onChange)
}

// renderPlaylistSearchInput renders the playlist search input matching the Transcript
// tab's search input styling (36px in the docked sidebar, 32px in compact MiniPlayer mode).
func renderPlaylistSearchInput(query *ui.Signal[string], placeholder, label string, compact bool, onChange func()) *ui.TextInputElement {
	if !compact {
		return renderSidebarSearchInput(query, placeholder, label, onChange)
	}
	return renderSearchInputStyled(query, placeholder, label, compactSidebarSearchStyle(), 9, 13, 6, onChange)
}

func renderSearchInputStyled(
	query *ui.Signal[string],
	placeholder, label string,
	fieldStyle s.Attr,
	iconLeft, iconSize, clearRight float32,
	onChange func(),
) *ui.TextInputElement {
	tk := cinemaSidebarTokens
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
				ui.Icon(sbIcon("search")).Style(s.Width(iconSize), s.Height(iconSize), s.TextColor(tk.textSecondary))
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
							s.TextColor(tk.textSecondary),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tk.mutedBg), s.TextColor(tk.textPrimary)),
						).
						Children(func() {
							ui.Icon(sbIcon("x")).Style(s.Width(11), s.Height(11))
						})
				})
		})
	})
	return inp
}
