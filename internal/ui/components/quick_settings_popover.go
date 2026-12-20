package components

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	quickSettingsPopoverWidth = float32(256)
)

var (
	quickSettingsRowTransition = &ui.Transition{
		Animation: ui.Animation{Duration: 115 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
		Pose:      true,
	}
	quickSettingsSwitchTransition = &ui.Transition{
		Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
		Pose:      true,
	}
)

// QuickSettingsPopoverProps configures the compact frosted macOS Quick Settings Popover
// anchored above the bottom control bar's Settings gear button.
type QuickSettingsPopoverProps struct {
	UseLiquidGlass func() bool
	Palette        func() theme.Palette
	OnHover        func(bool)
	MaxWidth       func() float32

	SpeedLabel    func() string
	AudioSummary  func() string
	SubSummary    func() string
	LoopFile      func() bool
	AlwaysOnTop   func() bool
	HWDecEnabled  func() bool
	PIPActive     func() bool
	ShortcutLabel string // e.g. "⌘," on macOS or "Ctrl+," elsewhere

	OnOpenVideo      func()
	OnOpenAudio      func()
	OnOpenSubtitles  func()
	OnOpenSpeed      func()
	OnToggleLoop     func()
	OnToggleOnTop    func()
	OnToggleHWDec    func()
	OnTogglePIP      func()
	OnOpenPreference func()
}

// QuickSettingsPopoverContent populates a ui.PopoverBase panel with BeePlayer's
// compact frosted macOS Quick Settings menu.
func QuickSettingsPopoverContent(panel ui.Element, props QuickSettingsPopoverProps) {
	StyleCinemaPopoverSurface(panel, CinemaPopoverRadius, props.UseLiquidGlass)

	if props.OnHover != nil {
		panel.OnHover(props.OnHover)
	}

	resolveAccent := func() s.Color {
		if props.Palette != nil {
			return props.Palette().Accent
		}
		return theme.Dark.Accent
	}

	navRow := func(iconName, title string, detailFn func() string, onClick func()) {
		ui.ButtonBase().
			Label(title).
			Style(s.Of(
				s.Width(s.Fill),
				s.Height(34),
				s.Padding(0, 10),
				s.Radius(8),
				s.Gap(9),
				s.Align(s.Center),
				s.Background(s.Transparent),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11))),
				s.Pressed(s.Scale(0.985), s.Background(s.RGBA(255, 255, 255, 0.16))),
				ui.Animate(quickSettingsRowTransition),
			)).
			OnClick(onClick).
			Children(func() {
				ui.Icon(theme.Icon(iconName)).Style(s.Of(
					s.Width(15),
					s.Height(15),
					s.NoShrink(true),
					s.TextColor(s.RGBA(255, 255, 255, 0.84)),
				))
				ui.Text(title).Style(s.Of(
					s.Grow(1),
					s.FontSize(12.5),
					s.FontWeight(s.Medium),
					s.TextColor(s.RGBA(255, 255, 255, 0.94)),
					s.SingleLine(true),
				))
				if detailFn != nil {
					ui.Text(detailFn).Style(s.Of(
						s.MaxWidth(92),
						s.FontSize(11.5),
						s.TextColor(s.RGBA(255, 255, 255, 0.56)),
						s.SingleLine(true),
						s.TextAlign(s.End),
					))
				}
				ui.Icon(theme.Icon("chevron-right")).Style(s.Of(
					s.Width(12),
					s.Height(12),
					s.NoShrink(true),
					s.TextColor(s.RGBA(255, 255, 255, 0.48)),
				))
			})
	}

	toggleRow := func(iconName, title string, activeFn func() bool, onToggle func()) {
		ui.ButtonBase().
			Label(title).
			Role(ui.RoleSwitch).
			Style(s.Of(
				s.Width(s.Fill),
				s.Height(34),
				s.Padding(0, 10),
				s.Radius(8),
				s.Gap(9),
				s.Align(s.Center),
				s.Background(s.Transparent),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11))),
				s.Pressed(s.Scale(0.985), s.Background(s.RGBA(255, 255, 255, 0.16))),
				ui.Animate(quickSettingsRowTransition),
			)).
			OnClick(onToggle).
			Children(func() {
				ui.Icon(theme.Icon(iconName)).Style(s.Of(
					s.Width(15),
					s.Height(15),
					s.NoShrink(true),
					s.TextColor(s.RGBA(255, 255, 255, 0.84)),
				))
				ui.Text(title).Style(s.Of(
					s.Grow(1),
					s.FontSize(12.5),
					s.FontWeight(s.Medium),
					s.TextColor(s.RGBA(255, 255, 255, 0.94)),
					s.SingleLine(true),
				))

				// Compact macOS capsule switch (32x18)
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Relative),
						s.Width(32),
						s.Height(18),
						s.Radius(9),
						s.NoShrink(true),
						ui.Animate(quickSettingsSwitchTransition),
						s.Dynamic(func() s.Attr {
							if activeFn != nil && activeFn() {
								return s.Background(resolveAccent())
							}
							return s.Background(s.RGBA(255, 255, 255, 0.22))
						}),
					).
					Children(func() {
						ui.Box().
							PassThrough(true).
							Style(
								s.Position(s.Absolute),
								s.Top(2),
								s.Left(2),
								s.Width(14),
								s.Height(14),
								s.Radius(7),
								s.Background(s.RGB(255, 255, 255)),
								s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.32)}),
								ui.Animate(quickSettingsSwitchTransition),
								s.Dynamic(func() s.Attr {
									if activeFn != nil && activeFn() {
										return s.X(14)
									}
									return s.X(0)
								}),
							)
					})
			})
	}

	divider := func() {
		ui.Box().Style(s.Of(
			s.Width(s.Fill),
			s.Height(1),
			s.Margin(5, 8),
			s.Background(s.RGBA(255, 255, 255, 0.10)),
		))
	}

	shortcut := props.ShortcutLabel
	if shortcut == "" {
		shortcut = "⌘,"
	}

	panel.
		Label("Quick Settings Popover").
		Style(s.Dynamic(func() s.Attr {
			w := quickSettingsPopoverWidth
			if props.MaxWidth != nil {
				if mw := props.MaxWidth(); mw > 0 && mw < w {
					w = mw
				}
			}
			return s.Of(
				s.Width(w),
				s.Padding(8, 6),
				s.Align(s.Stretch),
			)
		})).
		Children(func() {
			ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(2), s.Align(s.Stretch))).Children(func() {
				// Quick jump rows to Sidebar tabs & Speed Popover
				navRow("video", "Video Settings", nil, props.OnOpenVideo)
				navRow("cinema-audio", "Audio Track", props.AudioSummary, props.OnOpenAudio)
				navRow("cinema-subtitles", "Subtitles", props.SubSummary, props.OnOpenSubtitles)
				navRow("speed", "Playback Speed", props.SpeedLabel, props.OnOpenSpeed)

				divider()

				// Compact inline macOS toggle switches
				toggleRow("loop", "Loop File", props.LoopFile, props.OnToggleLoop)
				toggleRow("pin", "Always on Top", props.AlwaysOnTop, props.OnToggleOnTop)
				toggleRow("cpu", "Hardware Decoding", props.HWDecEnabled, props.OnToggleHWDec)
				if props.OnTogglePIP != nil {
					toggleRow("cinema-pip", "Picture in Picture", props.PIPActive, props.OnTogglePIP)
				}

				divider()

				// Full Preferences window action
				ui.ButtonBase().
					Label("Preferences…").
					Style(s.Of(
						s.Width(s.Fill),
						s.Height(34),
						s.Padding(0, 10),
						s.Radius(8),
						s.Gap(9),
						s.Align(s.Center),
						s.Background(s.Transparent),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11))),
						s.Pressed(s.Scale(0.985), s.Background(s.RGBA(255, 255, 255, 0.16))),
						ui.Animate(quickSettingsRowTransition),
					)).
					OnClick(props.OnOpenPreference).
					Children(func() {
						ui.Icon(theme.Icon("cinema-settings")).Style(s.Of(
							s.Width(15),
							s.Height(15),
							s.NoShrink(true),
							s.TextColor(s.RGBA(255, 255, 255, 0.84)),
						))
						ui.Text("Preferences…").Style(s.Of(
							s.Grow(1),
							s.FontSize(12.5),
							s.FontWeight(s.Medium),
							s.TextColor(s.RGBA(255, 255, 255, 0.94)),
							s.SingleLine(true),
						))
						ui.Text(shortcut).Style(s.Of(
							s.FontSize(11.5),
							s.TextColor(s.RGBA(255, 255, 255, 0.46)),
							s.NoWrap(true),
						))
					})
			})
		})
}
