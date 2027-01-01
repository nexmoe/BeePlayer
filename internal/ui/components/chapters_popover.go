package components

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

const (
	chaptersPopoverWidth         = float32(300)
	chaptersPopoverRadius        = float32(14)
	chaptersPopoverMaxListHeight = float32(300)
	chaptersListPadX             = float32(6)
	chaptersRowPadX              = float32(10)
	chaptersIconSlot             = float32(16)
	chaptersRowGap               = float32(9)
)

var (
	chaptersRowTransition = &ui.Transition{
		Animation: ui.Animation{Duration: 115 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
		Pose:      true,
	}
	chaptersActiveBarTransition = &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{
				Duration: 180 * time.Millisecond,
				Bounce:   0,
			},
		},
		Colors:  true,
		Pose:    true,
		Opacity: true,
	}
)

// ChaptersPopoverProps configures BeePlayer's dark frosted-glass Chapters Popover
// anchored above the bottom Cinema playback control bar.
type ChaptersPopoverProps struct {
	Chapters            func() []model.Chapter
	CurrentChapterIndex func() int
	Position            func() float64
	UseLiquidGlass      func() bool
	Palette             func() theme.Palette
	OnHover             func(bool)
	MaxWidth            func() float32
	MaxHeight           func() float32
	Embedded            bool // hosted inside an existing mobile right-side glass drawer (skip outer surface)
	Touch               bool // use touch-friendly chapter row heights
	OnSelectChapter     func(index int)
	TVButton            func(ui.Element, func(), bool)
}

func formatChapterTitle(ch model.Chapter) string {
	if title := strings.TrimSpace(ch.Title); title != "" {
		return title
	}
	return i18n.Tf("player.chapterNumber", map[string]any{"index": ch.Index + 1})
}

// ResolveActiveChapterIndex determines the active chapter's Index from the playback
// position (via ChapterAtTime) with fallback to fallbackIdx when no chapter matches pos.
func ResolveActiveChapterIndex(chapters []model.Chapter, pos float64, hasPos bool, fallbackIdx int) int {
	if len(chapters) == 0 {
		return -1
	}
	if hasPos {
		if ch, ok := ChapterAtTime(chapters, pos); ok {
			return ch.Index
		}
	}
	if fallbackIdx >= 0 {
		for _, ch := range chapters {
			if ch.Index == fallbackIdx {
				return ch.Index
			}
		}
	}
	return -1
}

// ChaptersPopoverContent populates a ui.PopoverBase panel with BeePlayer's cohesive
// dark-cinema Chapters list. Structural rows are memoized independently of playback
// Position ticks so active highlight updates never rebuild buttons or swallow clicks.
func ChaptersPopoverContent(panel ui.Element, props ChaptersPopoverProps) {
	if !props.Embedded {
		StyleCinemaPopoverSurface(panel, chaptersPopoverRadius, props.UseLiquidGlass)
	}

	if props.OnHover != nil {
		panel.OnHover(props.OnHover)
	}

	resolveAccent := func() s.Color {
		if props.Palette != nil {
			if acc := props.Palette().Accent; acc.A > 0 {
				return acc
			}
		}
		return theme.Dark.Accent
	}

	// Decouple structural chapter rows from 10Hz playback Position ticks.
	chaptersMemo := ui.NewMemoFunc(func() []model.Chapter {
		if props.Chapters == nil {
			return nil
		}
		chs := props.Chapters()
		if len(chs) == 0 {
			return nil
		}
		return slices.Clone(chs)
	}, slices.Equal[[]model.Chapter])

	hasChapters := ui.NewMemo(func() bool {
		return len(chaptersMemo.Get()) > 0
	})

	activeIndex := ui.NewMemo(func() int {
		chs := chaptersMemo.Get()
		if len(chs) == 0 {
			return -1
		}
		var pos float64
		hasPos := false
		if props.Position != nil {
			pos = props.Position()
			hasPos = true
		}
		fallbackIdx := -1
		if props.CurrentChapterIndex != nil {
			fallbackIdx = props.CurrentChapterIndex()
		}
		return ResolveActiveChapterIndex(chs, pos, hasPos, fallbackIdx)
	})

	headerCount := ui.NewMemo(func() string {
		chs := chaptersMemo.Get()
		if len(chs) == 0 {
			return ""
		}
		cur := activeIndex.Get()
		for i, ch := range chs {
			if ch.Index == cur {
				return fmt.Sprintf("%d / %d", i+1, len(chs))
			}
		}
		return fmt.Sprintf("%d", len(chs))
	})

	rowMinH := float32(36)
	rowFontSize := float32(12.5)
	tsFontSize := float32(11.5)
	if props.TVButton != nil {
		rowMinH, rowFontSize, tsFontSize = 52, 20, 17
	} else if props.Touch {
		rowMinH = 46
		rowFontSize = 14
		tsFontSize = 12.5
	}

	panel.
		Label("Chapters Popover").
		Style(s.Dynamic(func() s.Attr {
			if props.Embedded {
				return s.Of(
					s.Width(s.Fill),
					s.Align(s.Stretch),
					s.Overflow(s.Clip),
				)
			}
			w := chaptersPopoverWidth
			if props.TVButton != nil {
				w = 460
			}
			if props.MaxWidth != nil {
				if mw := props.MaxWidth(); mw > 0 && mw < w {
					w = mw
				}
			}
			return s.Of(
				s.Width(w),
				s.MaxWidth(w),
				s.Align(s.Stretch),
				s.Overflow(s.Clip),
			)
		})).
		Children(func() {
			ui.Column().
				Style(s.Of(s.Width(s.Fill), s.Align(s.Stretch))).
				Children(func() {
					// Header: "Chapters" on left, tabular index/count pill on right
					// Uses identical left/right rail (listPadX + rowPadX = 16px), 16x16 icon slot,
					// and 9px gap as chapter rows so header and row text align on the exact same X rail.
					ui.Row().
						Style(s.Of(
							s.Width(s.Fill),
							s.Padding(11, chaptersListPadX+chaptersRowPadX, 9, chaptersListPadX+chaptersRowPadX),
							s.Align(s.Center),
							s.Justify(s.SpaceBetween),
							s.Gap(8),
							s.NoShrink(true),
						)).
						Children(func() {
							ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(chaptersRowGap), s.MinWidth(0))).Children(func() {
								ui.Box().Style(s.Of(
									s.Width(chaptersIconSlot),
									s.Height(chaptersIconSlot),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.NoShrink(true),
								)).Children(func() {
									ui.Icon(theme.Icon("chapters")).Style(s.Of(
										s.Width(14),
										s.Height(14),
										s.NoShrink(true),
										s.TextColor(s.RGBA(255, 255, 255, 0.78)),
									))
								})
								ui.Text(i18n.T("osc.chapters")).Style(s.Of(
									s.FontSize(13),
									s.FontWeight(s.Semibold),
									s.TextColor(s.RGBA(255, 255, 255, 0.95)),
									s.SingleLine(true),
								))
							})

							ui.Show(hasChapters.Get, func() {
								ui.Box().
									Style(s.Of(
										s.Padding(2, 7),
										s.Radius(999),
										s.Background(s.RGBA(255, 255, 255, 0.08)),
										s.NoShrink(true),
									)).
									Children(func() {
										ui.Text(headerCount.Get).Style(s.Of(
											s.FontSize(11),
											s.FontWeight(s.Medium),
											s.FontFeatures("tnum"),
											s.TextColor(s.RGBA(255, 255, 255, 0.62)),
											s.NoWrap(true),
										))
									})
							})
						})

					// Crisp 1px hairline separator
					ui.Box().Style(s.Of(
						s.Width(s.Fill),
						s.Height(1),
						s.Background(s.RGBA(255, 255, 255, 0.08)),
						s.NoShrink(true),
					))

					// Scrollable chapter list or centered empty state
					ui.Show(hasChapters.Get, func() {
						ui.ScrollView().
							Label("Chapters List").
							Style(s.Dynamic(func() s.Attr {
								maxH := chaptersPopoverMaxListHeight
								if props.MaxHeight != nil {
									if mh := props.MaxHeight(); mh > 100 {
										maxH = max(float32(100), mh-48)
									}
								}
								return s.Of(
									s.Width(s.Fill),
									s.MaxHeight(maxH),
									s.MinHeight(0),
								)
							})).
							Children(func() {
								ui.Column().
									Style(s.Of(
										s.Width(s.Fill),
										s.Padding(6, chaptersListPadX),
										s.Gap(2),
										s.Align(s.Stretch),
									)).
									Children(func() {
										ui.Dynamic(func() {
											for _, ch := range chaptersMemo.Get() {
												chapter := ch
												title := formatChapterTitle(chapter)
												ts := model.FormatVideoTime(chapter.Time, false)
												isActive := func() bool {
													return activeIndex.Get() == chapter.Index
												}

												selectChapter := func() {
													if props.OnSelectChapter != nil {
														props.OnSelectChapter(chapter.Index)
													}
												}
												btn := ui.ButtonBase().OnClick(selectChapter)
												if props.TVButton != nil {
													props.TVButton(btn, selectChapter, ui.Untrack(isActive))
													btn.FocusRing(false).Style(s.Focused(s.Background(s.RGBA(255, 255, 255, .22)), s.BorderWidth(3), s.BorderColor(s.Hex("#FFFFFF"))))
												}
												btn.
													Label(title).
													Style(s.Of(
														s.Width(s.Fill),
														s.MinHeight(rowMinH),
														s.Padding(7, chaptersRowPadX),
														s.Radius(8),
														s.Gap(chaptersRowGap),
														s.Align(s.Center),
														s.Background(s.Transparent),
														s.Cursor(s.CursorPointer),
														s.Hover(s.Background(s.RGBA(255, 255, 255, 0.09))),
														s.Pressed(s.Scale(0.99), s.Background(s.RGBA(255, 255, 255, 0.14))),
														ui.Animate(chaptersRowTransition),
														s.Dynamic(func() s.Attr {
															if isActive() {
																acc := resolveAccent()
																return s.Of(
																	s.Background(acc.Alpha(0.18)),
																	s.Hover(s.Background(acc.Alpha(0.24))),
																)
															}
															return s.Attr{}
														}),
													)).
													Children(func() {
														// Fixed 16x16 leading slot centering the 3px×14px Brand Blue (#5393FF) active pill
														// on the exact same vertical centerline as the header icon.
														ui.Box().
															PassThrough(true).
															Style(s.Of(
																s.Width(chaptersIconSlot),
																s.Height(chaptersIconSlot),
																s.Align(s.Center),
																s.Justify(s.Center),
																s.NoShrink(true),
															)).
															Children(func() {
																ui.Box().
																	PassThrough(true).
																	Style(
																		s.Width(3),
																		s.Height(14),
																		s.Radius(1.5),
																		s.NoShrink(true),
																		ui.Animate(chaptersActiveBarTransition),
																		s.Dynamic(func() s.Attr {
																			if isActive() {
																				return s.Of(
																					s.Background(resolveAccent()),
																					s.ScaleY(1),
																					s.Opacity(1),
																				)
																			}
																			return s.Of(
																				s.Background(s.Transparent),
																				s.ScaleY(0.35),
																				s.Opacity(0),
																			)
																		}),
																	)
															})

														// Chapter title
														ui.Text(title).Style(s.Of(
															s.Grow(1),
															s.MinWidth(0),
															s.FontSize(rowFontSize),
															s.SingleLine(true),
															s.Ellipsis("…"),
															s.Dynamic(func() s.Attr {
																if isActive() {
																	return s.Of(
																		s.FontWeight(s.Semibold),
																		s.TextColor(s.RGB(255, 255, 255)),
																	)
																}
																return s.Of(
																	s.FontWeight(s.Regular),
																	s.TextColor(s.RGBA(255, 255, 255, 0.88)),
																)
															}),
														))

														// Right-aligned tabular start timestamp
														ui.Text(ts).Style(s.Of(
															s.FontSize(tsFontSize),
															s.FontFeatures("tnum"),
															s.NoShrink(true),
															s.NoWrap(true),
															s.TextAlign(s.End),
															s.Dynamic(func() s.Attr {
																if isActive() {
																	return s.TextColor(s.RGBA(255, 255, 255, 0.72))
																}
																return s.TextColor(s.RGBA(255, 255, 255, 0.50))
															}),
														))
													})
											}
										})
									})
							})
					}, func() {
						ui.Column().
							Style(s.Of(
								s.Width(s.Fill),
								s.Padding(24, 14),
								s.Align(s.Center),
								s.Justify(s.Center),
							)).
							Children(func() {
								ui.Text(i18n.T("player.noChapters")).Style(s.Of(
									s.FontSize(12.5),
									s.TextColor(s.RGBA(255, 255, 255, 0.50)),
									s.NoWrap(true),
								))
							})
					})
				})
		})
}
