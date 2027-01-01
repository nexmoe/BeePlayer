package mainwin

import (
	"context"
	"slices"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/components"
	"github.com/nexmoe/BeePlayer/internal/ui/streaminfo"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const cinemaSourcePopoverDefaultW = float32(348)

type playbackSourceProvider interface {
	PlaybackSources() (choices []player.SourceChoice, selected, active string, switching bool)
	ProbePlaybackSources(context.Context, uint64, player.SourceReport, func(id, label string)) bool
	SwitchPlaybackSource(id string) error
	SwitchRecommendedSource(uint64, player.SourceChoice) error
	OSD(string) error
}

func (w *MainWindow) activeSourceProvider() playbackSourceProvider {
	if w.sourceProvider != nil {
		return w.sourceProvider
	}
	if w.core == nil {
		return nil
	}
	return w.core
}

func (w *MainWindow) playbackSourceState() (choices []player.SourceChoice, pinned, active string, switching bool) {
	p := w.activeSourceProvider()
	if p == nil {
		return nil, "", "", false
	}
	return p.PlaybackSources()
}

func formatOSCSourceTooltipStatus(choices []player.SourceChoice, pinned, active string, switching bool) string {
	if switching {
		return i18n.T("sidebar.sourceSwitching")
	}
	if pinned == "" {
		if active != "" {
			return active
		}
		return streaminfo.Smart()
	}
	for _, ch := range choices {
		if ch.ID == pinned {
			return ch.Label
		}
	}
	return streaminfo.Smart()
}

// renderCinemaSourceControl places the source selector next to the network rate
// when the active media exposes multiple sources. It opens a desktop popover or
// the shared mobile drawer.
func (w *MainWindow) renderCinemaSourceControl(layout ui.Reader[CinemaOSCLayout], stageWidth ui.Reader[float32]) {
	if w.activeSourceProvider() == nil || w.sourcePopoverOpen == nil {
		return
	}
	revision := ui.NewMemo(func() uint64 { return w.structSnapSig.Get().SourceRevision })
	hasMultiple := ui.NewMemo(func() bool {
		_ = revision.Get()
		choices, _, _, _ := w.playbackSourceState()
		return len(choices) >= 2
	})
	ui.Watch(hasMultiple.Get, func(on, _ bool) {
		if !on && w.sourcePopoverOpen.Peek() {
			w.sourcePopoverOpen.Set(false)
		}
	})

	ui.Show(hasMultiple.Get, func() {
		title := i18n.T("sidebar.switchSource")
		toggle := func() {
			if w.isMobileChromePeek() {
				mygo.Haptics.Selection()
			}
			w.FadeInControls()
			w.setExclusivePopover(w.sourcePopoverOpen, !w.sourcePopoverOpen.Peek())
		}
		disabled := func() bool {
			_ = revision.Get()
			_, _, _, switching := w.playbackSourceState()
			return switching
		}
		btn := ui.ButtonBase().
			FocusRing(false).
			Label(title).
			Tooltip(w.desktopControlTooltip(title, func() string {
				_ = revision.Get()
				choices, pinned, active, switching := w.playbackSourceState()
				return title + " · " + formatOSCSourceTooltipStatus(choices, pinned, active, switching)
			})).
			Disabled(disabled).
			Style(w.cinemaStreamButtonStyle(layout, w.sourcePopoverOpen.Get)).
			OnClick(toggle)
		w.registerTVControl(btn, cinemaIconButtonOpts{Label: title, OnClick: toggle, DisabledFunc: disabled})

		btn.Children(func() {
			ui.Text(func() string { return i18n.T("playbackSource.label") }).
				PassThrough(true).
				Role(ui.RoleNone).
				Label("OSC Playback Source Label").
				Style(s.SingleLine(true))
		})

		w.renderCinemaSourcePopover(btn, stageWidth)
	})
}

func (w *MainWindow) renderCinemaSourcePopover(anchor ui.Element, stageWidth ui.Reader[float32]) {
	ui.Show(func() bool { return !w.isMobileChrome() }, func() {
		ui.PopoverBase(anchor, w.sourcePopoverOpen, func(panel ui.Element) {
			w.renderPlaybackSourceContent(panel, false, false, func() float32 {
				width := cinemaSourcePopoverDefaultW
				if w.isBigScreen() {
					width = 530
				}
				return clampCinemaPopoverWidth(width, stageWidth.Get())
			}, nil)
		}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 12, EdgeMargin: cinemaPopoverEdgeMargin})
	})
}

// renderPlaybackSourceContent renders the shared playback source / route picker
// (Smart auto-selection + individual routes with live latency, throughput, size,
// and recommendation probes). Used identically in desktop Popover and mobile right drawer.
func (w *MainWindow) renderPlaybackSourceContent(panel ui.Element, embedded, touch bool, maxW, maxH func() float32) {
	if !embedded {
		components.StyleCinemaPopoverSurface(panel, components.CinemaPopoverRadius, w.useVideoGlass)
		panel.OnHover(w.setControlsHovered)
	}

	titleFS := float32(13)
	rowMinH := float32(44)
	rowPadV := float32(8)
	rowPadH := float32(10)
	tv := w.isBigScreenPeek()
	if tv {
		titleFS, rowMinH, rowPadV, rowPadH = 21, 64, 10, 14
	} else if touch {
		titleFS = 14.5
		rowMinH = 52
		rowPadV = 10
		rowPadH = 12
	}

	revision := ui.NewMemo(func() uint64 { return w.structSnapSig.Get().SourceRevision })
	colors := func() studio.Colors { return studio.DarkColors }

	panel.
		Label("Playback Source Popover").
		Style(s.Dynamic(func() s.Attr {
			if embedded {
				return s.Of(
					s.Width(s.Fill),
					s.Direction(s.Vertical),
					s.Padding(12, 10),
					s.Gap(6),
					s.Overflow(s.Clip),
				)
			}
			pw := cinemaSourcePopoverDefaultW
			if maxW != nil {
				if m := maxW(); m > 0 {
					pw = m
				}
			}
			return s.Of(
				s.Width(pw),
				s.MaxWidth(pw),
				s.Direction(s.Vertical),
				s.Padding(10, 8),
				s.Gap(6),
				s.Overflow(s.Clip),
			)
		})).
		Children(func() {
			// Header row
			ui.Row().
				Style(s.Of(
					s.Width(s.Fill),
					s.Padding(2, rowPadH, 4, rowPadH),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(8),
					s.NoShrink(true),
				)).
				Children(func() {
					ui.Text(i18n.T("sidebar.switchSource")).Style(s.Of(
						s.FontSize(titleFS),
						s.FontWeight(s.Semibold),
						s.TextColor(s.RGBA(255, 255, 255, 0.95)),
						s.SingleLine(true),
					))
				})

			// Hairline separator
			ui.Box().Style(s.Of(
				s.Width(s.Fill),
				s.Height(1),
				s.Background(s.RGBA(255, 255, 255, 0.08)),
				s.NoShrink(true),
			))

			ui.Dynamic(func() {
				rev := revision.Get()
				choices, pinned, active, switching := w.playbackSourceState()
				if len(choices) == 0 {
					return
				}

				view := ui.Current()
				ctx, cancel := context.WithCancel(context.Background())
				ui.OnCleanup(cancel)

				type measurement struct {
					metadata string
					size     model.StreamSize
					network  model.StreamNetworkSample
					pending  bool
				}
				rows := make(map[string]*ui.Signal[measurement], len(choices))
				for _, ch := range choices {
					rows[ch.ID] = ui.NewSignal(measurement{metadata: "…", pending: true})
				}
				recommended := ui.NewSignal[*player.SourceChoice](nil)

				post := func(fn func()) {
					if ctx.Err() != nil {
						return
					}
					view.Post(func() {
						if ctx.Err() == nil {
							fn()
						}
					})
				}
				report := func(id string, size model.StreamSize, sample model.StreamNetworkSample) {
					post(func() {
						if row := rows[id]; row != nil {
							row.Set(measurement{metadata: streaminfo.Size(size), size: size, network: sample})
						}
					})
				}
				recommend := func(id, label string) {
					post(func() {
						if rows[id] == nil || label == "" {
							recommended.Set(&player.SourceChoice{})
							return
						}
						recommended.Set(&player.SourceChoice{ID: id, Label: label})
					})
				}

				if p := w.activeSourceProvider(); p != nil && !p.ProbePlaybackSources(ctx, rev, report, recommend) {
					recommend("", "")
					for id := range rows {
						report(id, model.StreamSize{}, model.StreamNetworkSample{})
					}
				}

				busy := ui.NewSignal(switching)
				selectSource := func(id string, apply *player.SourceChoice) {
					if touch {
						mygo.Haptics.Selection()
					}
					if busy.Peek() {
						return
					}
					if id == pinned && apply == nil {
						w.sourcePopoverOpen.Set(false)
						return
					}
					// Close while the focused option still exists so the popover restores its anchor.
					w.sourcePopoverOpen.Set(false)
					busy.Set(true)
					if p := w.activeSourceProvider(); p != nil {
						var err error
						if apply != nil {
							err = p.SwitchRecommendedSource(rev, *apply)
						} else {
							err = p.SwitchPlaybackSource(id)
						}
						if err != nil {
							busy.Set(false)
							_ = p.OSD(i18n.T("sidebar.sourceSwitchFailed"))
						}
					}
				}

				renderOptionRow := func(id, label string, isSelected bool, body func()) {
					choose := func() { selectSource(id, nil) }
					btn := ui.ButtonBase().OnClick(choose)
					if tv {
						btn.Checked(isSelected).Style(tvMenuFocusRingStyle())
						w.tvMenuButton(btn, choose, isSelected)
					}
					btn.FocusRing(false).
						Label(label).
						Disabled(busy.Get).
						Style(s.Of(
							s.Width(s.Fill),
							s.MinHeight(rowMinH),
							s.Padding(rowPadV, rowPadH),
							s.Radius(10),
							s.Gap(10),
							s.Align(s.Center),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(s.RGBA(255, 255, 255, 0.10))),
							s.Pressed(s.Scale(0.985), s.Background(s.RGBA(255, 255, 255, 0.16))),
							ui.Animate(cinemaBtnTransition),
						)).
						Style(s.Dynamic(func() s.Attr {
							if isSelected {
								return s.Background(s.RGBA(255, 255, 255, 0.12))
							}
							return s.Background(s.Transparent)
						})).
						Children(func() {
							ui.Box().
								PassThrough(true).
								Style(s.Width(16), s.Height(16), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
								Children(func() {
									if isSelected {
										ui.Icon(theme.Icon("check")).
											PassThrough(true).
											Style(s.Width(14), s.Height(14), s.TextColor(s.RGB(255, 255, 255)))
									}
								})
							body()
						})
				}

				smartLabel := streaminfo.Smart()
				if pinned == "" && active != "" {
					smartLabel += " · " + active
				}

				sortedChoices := ui.NewMemoFunc(func() []player.SourceChoice {
					return streaminfo.SortBySmartScore(
						choices,
						nil,
						func(ch player.SourceChoice) streaminfo.SourceRankInput {
							if row := rows[ch.ID]; row != nil {
								m := row.Get()
								return streaminfo.SourceRankInput{
									Size:    m.size,
									Sample:  m.network,
									Pending: m.pending,
								}
							}
							return streaminfo.SourceRankInput{}
						},
					)
				}, slices.Equal[[]player.SourceChoice])

				ui.ScrollView().
					Label("Playback Sources List").
					Style(s.Dynamic(func() s.Attr {
						mh := float32(300)
						if tv {
							mh = 390
						}
						if maxH != nil {
							if v := maxH(); v > 120 {
								mh = max(float32(120), v-64)
							}
						}
						return s.Of(s.Width(s.Fill), s.MinHeight(0), s.MaxHeight(mh))
					})).
					Children(func() {
						ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(3), s.Align(s.Stretch))).Children(func() {
							switchNow := func() {
								ui.Show(func() bool {
									pick := recommended.Get()
									return pinned == "" && active != "" && pick != nil && pick.ID != "" && pick.Label != active && !busy.Get()
								}, func() {
									text := i18n.T("playbackSource.switchNow")
									choose := func() { selectSource("", recommended.Peek()) }
									btn := ui.ButtonBase().Label(text).OnClick(choose)
									tabHeight, buttonFont := float32(30), float32(12)
									if tv {
										tabHeight, buttonFont = 48, 18
										btn.FocusRing(false).Style(tvMenuFocusRingStyle())
										w.tvMenuButton(btn, choose, false)
									}
									btn.Style(
										s.NoShrink(true), s.MinHeight(tabHeight), s.Padding(5, 11), s.Radius(15),
										s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
										s.Background(colors().Brand.Alpha(0.18)),
										s.Hover(s.Background(colors().Brand.Alpha(0.28))),
										s.Pressed(s.Background(colors().Brand.Alpha(0.38))),
									).Children(func() {
										ui.Text(text).Style(s.FontSize(buttonFont), s.FontWeight(s.Semibold), s.TextColor(colors().Brand), s.SingleLine(true))
									})
								})
							}
							renderOptionRow("", smartLabel, pinned == "", func() {
								streaminfo.SmartRow(smartLabel, func() string {
									choice := recommended.Get()
									if choice == nil {
										return streaminfo.Testing()
									}
									if choice.Label == "" {
										return i18n.T("playbackSource.noRecommendation")
									}
									return i18n.Tf("playbackSource.recommendation", map[string]any{"source": choice.Label})
								}, colors)
								if !tv {
									switchNow()
								}
							})

							// A separate focus row keeps the recommendation reachable with Up/Down.
							if tv {
								switchNow()
							}
							ui.For(sortedChoices.Get, func(ch player.SourceChoice) string { return ch.ID }, func(ch player.SourceChoice) {
								rowSig := rows[ch.ID]
								renderOptionRow(ch.ID, ch.Label, pinned == ch.ID, func() {
									streaminfo.SourceRow(ch.Label, func() string {
										return rowSig.Get().metadata
									}, func() bool {
										rec := recommended.Get()
										return rec != nil && rec.ID == ch.ID
									}, colors)
									streaminfo.SourceNetwork(func() (model.StreamNetworkSample, bool) {
										m := rowSig.Get()
										return m.network, m.pending
									}, colors)
								})
							})
						})
					})
			})
		})
}
