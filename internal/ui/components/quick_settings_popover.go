package components

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	quickSettingsPopoverWidth = float32(272)
)

// QuickSettingsPage identifies the active drill-down level inside QuickSettingsPopover.
type QuickSettingsPage uint8

const (
	QuickSettingsPageRoot QuickSettingsPage = iota
	QuickSettingsPagePrimarySub
	QuickSettingsPageSecondarySub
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
	quickSettingsPageTransition = &ui.Transition{
		Animation: ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.CubicBezier(0.22, 1, 0.36, 1)},
		Opacity:   true,
		Pose:      true,
	}
)

// QuickSettingsPopoverProps configures the compact frosted macOS Quick Settings Popover
// anchored above the bottom control bar's Settings gear button, including cascading
// Primary and Secondary Subtitle submenus.
type QuickSettingsPopoverProps struct {
	Page           *ui.Signal[QuickSettingsPage]
	UseLiquidGlass func() bool
	Palette        func() theme.Palette
	OnHover        func(bool)
	MaxWidth       func() float32

	AudioSummary        func() string
	SubSummary          func() string // legacy alias for PrimarySubSummary
	PrimarySubSummary   func() string
	SecondarySubSummary func() string
	LoopFile            func() bool
	HWDecEnabled        func() bool
	ShortcutLabel       string // e.g. "⌘," on macOS or "Ctrl+," elsewhere

	// Live subtitle track lists & active selection state for cascading submenus.
	SubTracks        func() []model.Track
	SecondSubTracks  func() []model.Track
	SID              func() int
	SecondSID        func() int
	SubVisible       func() bool
	SecondSubVisible func() bool

	OnOpenVideo          func()
	OnOpenAudio          func()
	OnToggleLoop         func()
	OnToggleHWDec        func()
	OnOpenPreference     func()
	OnSelectPrimarySub   func(trackID int) // 0 disables primary subtitle
	OnSelectSecondarySub func(trackID int) // 0 disables secondary subtitle
	OnLoadExternalSub    func()
	OnSearchOnlineSub    func()
}

type quickSubTrackItem struct {
	ID    int
	Label string
	Badge string
}

func buildQuickSubTrackItems(tracks []model.Track) []quickSubTrackItem {
	if len(tracks) == 0 {
		return nil
	}
	items := make([]quickSubTrackItem, len(tracks))
	for i, tr := range tracks {
		items[i] = quickSubTrackItem{
			ID:    tr.ID,
			Label: formatQuickSubTrackTitle(tr),
			Badge: formatQuickSubTrackBadge(tr),
		}
	}
	return items
}

func formatQuickSubTrackTitle(tr model.Track) string {
	if title := strings.TrimSpace(tr.Title); title != "" {
		return title
	}
	if lang := strings.TrimSpace(tr.Lang); lang != "" {
		return strings.ToUpper(lang)
	}
	return fmt.Sprintf("Track %d", tr.ID)
}

func formatQuickSubTrackBadge(tr model.Track) string {
	title := strings.TrimSpace(tr.Title)
	lang := strings.TrimSpace(tr.Lang)
	if title == "" || lang == "" {
		return ""
	}
	return strings.ToUpper(lang)
}

// QuickSettingsPopoverContent populates a ui.PopoverBase panel with BeePlayer's
// cascading frosted macOS Quick Settings menu (Root + Primary/Secondary Subtitle submenus).
func QuickSettingsPopoverContent(panel ui.Element, props QuickSettingsPopoverProps) {
	StyleCinemaPopoverSurface(panel, CinemaPopoverRadius, props.UseLiquidGlass)

	if props.OnHover != nil {
		panel.OnHover(props.OnHover)
	}

	pageSig := props.Page
	if pageSig == nil {
		pageSig = ui.NewSignal(QuickSettingsPageRoot)
	}

	resolveAccent := func() s.Color {
		if props.Palette != nil {
			return props.Palette().Accent
		}
		return theme.Dark.Accent
	}

	primarySummaryFn := props.PrimarySubSummary
	if primarySummaryFn == nil {
		primarySummaryFn = props.SubSummary
	}

	// Memoize every snapshot-derived scalar so 10Hz Position ticks during playback
	// never invalidate or rebuild any popover subtree or row style.
	primarySummary := ui.NewMemo(func() string {
		if primarySummaryFn != nil {
			return primarySummaryFn()
		}
		return ""
	})
	secondarySummary := ui.NewMemo(func() string {
		if props.SecondarySubSummary != nil {
			return props.SecondarySubSummary()
		}
		return ""
	})
	audioSummary := ui.NewMemo(func() string {
		if props.AudioSummary != nil {
			return props.AudioSummary()
		}
		return ""
	})
	loopFile := ui.NewMemo(func() bool {
		if props.LoopFile != nil {
			return props.LoopFile()
		}
		return false
	})
	hwdecEnabled := ui.NewMemo(func() bool {
		if props.HWDecEnabled != nil {
			return props.HWDecEnabled()
		}
		return false
	})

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
					s.MinWidth(0),
					s.FontSize(12.5),
					s.FontWeight(s.Medium),
					s.TextColor(s.RGBA(255, 255, 255, 0.94)),
					s.SingleLine(true),
				))
				if detailFn != nil {
					ui.Text(detailFn).Style(s.Of(
						s.MaxWidth(84),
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

	actionRow := func(iconName, title string, onClick func()) {
		ui.ButtonBase().
			Label(title).
			Style(s.Of(
				s.Width(s.Fill),
				s.Height(32),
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
					s.TextColor(s.RGBA(255, 255, 255, 0.78)),
				))
				ui.Text(title).Style(s.Of(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(12.5),
					s.FontWeight(s.Medium),
					s.TextColor(s.RGBA(255, 255, 255, 0.92)),
					s.SingleLine(true),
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
					s.MinWidth(0),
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

	submenuHeader := func(title string) {
		ui.ButtonBase().
			Label("Back").
			Tooltip("Back to Quick Settings").
			Style(s.Of(
				s.Width(s.Fill),
				s.Height(34),
				s.Padding(0, 8),
				s.Radius(8),
				s.Gap(8),
				s.Align(s.Center),
				s.Background(s.Transparent),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11))),
				s.Pressed(s.Scale(0.985), s.Background(s.RGBA(255, 255, 255, 0.16))),
				ui.Animate(quickSettingsRowTransition),
			)).
			OnClick(func() { pageSig.Set(QuickSettingsPageRoot) }).
			Children(func() {
				ui.Icon(theme.Icon("chevron-left")).Style(s.Of(
					s.Width(14),
					s.Height(14),
					s.NoShrink(true),
					s.TextColor(s.RGBA(255, 255, 255, 0.80)),
				))
				ui.Text(title).Style(s.Of(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(13),
					s.FontWeight(s.Semibold),
					s.TextColor(s.RGBA(255, 255, 255, 0.96)),
					s.SingleLine(true),
				))
			})
	}

	renderSubtitleTrackRow := func(label, badge string, isActive func() bool, onClick func()) {
		ui.ButtonBase().
			Label(label).
			Style(s.Of(
				s.Width(s.Fill),
				s.Height(32),
				s.Padding(0, 10),
				s.Radius(8),
				s.Gap(8),
				s.Align(s.Center),
				s.Background(s.Transparent),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.RGBA(255, 255, 255, 0.11))),
				s.Pressed(s.Scale(0.985), s.Background(s.RGBA(255, 255, 255, 0.16))),
				ui.Animate(quickSettingsRowTransition),
			)).
			OnClick(onClick).
			Children(func() {
				ui.Box().Style(s.Of(
					s.Width(16),
					s.Height(16),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
				)).Children(func() {
					ui.Icon(theme.Icon("check")).Style(
						s.Width(14),
						s.Height(14),
						s.Dynamic(func() s.Attr {
							if isActive() {
								return s.Of(s.Opacity(1), s.TextColor(resolveAccent()))
							}
							return s.Of(s.Opacity(0), s.TextColor(s.Transparent))
						}),
					)
				})
				ui.Text(label).Style(s.Of(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(12.5),
					s.SingleLine(true),
					s.Dynamic(func() s.Attr {
						if isActive() {
							return s.Of(s.FontWeight(s.Semibold), s.TextColor(s.RGB(255, 255, 255)))
						}
						return s.Of(s.FontWeight(s.Regular), s.TextColor(s.RGBA(255, 255, 255, 0.88)))
					}),
				))
				if badge != "" {
					ui.Box().Style(s.Of(
						s.Padding(1, 5),
						s.Radius(4),
						s.Background(s.RGBA(255, 255, 255, 0.12)),
						s.NoShrink(true),
					)).Children(func() {
						ui.Text(badge).Style(s.Of(
							s.FontSize(10.5),
							s.FontWeight(s.Medium),
							s.TextColor(s.RGBA(255, 255, 255, 0.70)),
						))
					})
				}
			})
	}

	renderSubmenu := func(title string, tracksFn func() []model.Track, activeIDFn func() int, visibleFn func() bool, onSelect func(int), showActions bool) {
		// Decouple structural track list from high-frequency playback snapshot updates
		// (Position, Duration, CacheUsed) and from SID/SubVisible selection changes so
		// row buttons stay mounted continuously across playback ticks and clicks.
		trackItems := ui.NewMemoFunc(func() []quickSubTrackItem {
			if tracksFn == nil {
				return nil
			}
			return buildQuickSubTrackItems(tracksFn())
		}, slices.Equal[[]quickSubTrackItem])

		activeID := ui.NewMemo(func() int {
			if activeIDFn == nil {
				return 0
			}
			return activeIDFn()
		})
		visible := ui.NewMemo(func() bool {
			if visibleFn == nil {
				return true
			}
			return visibleFn()
		})

		ui.Column().
			Style(s.Of(
				s.Width(s.Fill),
				s.Gap(2),
				s.Align(s.Stretch),
				ui.Animate(quickSettingsPageTransition),
				s.Enter(s.Opacity(0), s.X(10)),
			)).
			Children(func() {
				submenuHeader(title)
				divider()

				ui.ScrollView().
					Label(title + " Tracks").
					Style(s.Of(s.Width(s.Fill), s.MaxHeight(220))).
					Children(func() {
						ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(2), s.Align(s.Stretch))).Children(func() {
							renderSubtitleTrackRow("Off", "", func() bool {
								return !visible.Get() || activeID.Get() <= 0
							}, func() {
								if onSelect != nil {
									onSelect(0)
								}
							})

							ui.Dynamic(func() {
								for _, item := range trackItems.Get() {
									it := item
									renderSubtitleTrackRow(
										it.Label,
										it.Badge,
										func() bool {
											return visible.Get() && activeID.Get() == it.ID
										},
										func() {
											if onSelect != nil {
												onSelect(it.ID)
											}
										},
									)
								}
							})
						})
					})

				if showActions && (props.OnLoadExternalSub != nil || props.OnSearchOnlineSub != nil) {
					divider()
					if props.OnLoadExternalSub != nil {
						actionRow("folder", "Load External Subtitle…", props.OnLoadExternalSub)
					}
					if props.OnSearchOnlineSub != nil {
						actionRow("search", "Search Online Subtitles…", props.OnSearchOnlineSub)
					}
				}
			})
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
			ui.Dynamic(func() {
				switch pageSig.Get() {
				case QuickSettingsPagePrimarySub:
					renderSubmenu(
						"Primary Subtitle",
						props.SubTracks,
						props.SID,
						props.SubVisible,
						props.OnSelectPrimarySub,
						true,
					)
				case QuickSettingsPageSecondarySub:
					tracksFn := func() []model.Track {
						if props.SecondSubTracks != nil {
							if list := props.SecondSubTracks(); len(list) > 0 {
								return list
							}
						}
						if props.SubTracks != nil {
							return props.SubTracks()
						}
						return nil
					}
					renderSubmenu(
						"Secondary Subtitle",
						tracksFn,
						props.SecondSID,
						props.SecondSubVisible,
						props.OnSelectSecondarySub,
						false,
					)
				default:
					ui.Column().
						Style(s.Of(
							s.Width(s.Fill),
							s.Gap(2),
							s.Align(s.Stretch),
							ui.Animate(quickSettingsPageTransition),
							s.Enter(s.Opacity(0), s.X(-8)),
						)).
						Children(func() {
							// Cascading Subtitle Submenus & Track Navigation
							navRow("cinema-subtitles", "Primary Subtitle", primarySummary.Get, func() {
								pageSig.Set(QuickSettingsPagePrimarySub)
							})
							navRow("cinema-subtitles", "Secondary Subtitle", secondarySummary.Get, func() {
								pageSig.Set(QuickSettingsPageSecondarySub)
							})
							navRow("video", "Video Settings", nil, props.OnOpenVideo)
							navRow("cinema-audio", "Audio Track", audioSummary.Get, props.OnOpenAudio)

							divider()

							// Compact inline macOS toggle switches
							toggleRow("loop", "Loop File", loopFile.Get, props.OnToggleLoop)
							toggleRow("cpu", "Hardware Decoding", hwdecEnabled.Get, props.OnToggleHWDec)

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
										s.MinWidth(0),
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
				}
			})
		})
}
