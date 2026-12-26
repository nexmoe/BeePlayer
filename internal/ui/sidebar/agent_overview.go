package sidebar

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
)

func (c *Controller) renderAgentOverviewEmptyState() {
	tk := cinemaSidebarTokens
	a := c.agentShell
	genLabel := agentT("sidebar.agent.overview.generate", "Generate Overview")

	ui.Column().
		Label("Agent Overview Empty State").
		Style(
			s.Width(s.Fill),
			s.Padding(36, 20),
			s.Gap(10),
			s.Align(s.Center),
			s.Justify(s.Center),
		).
		Children(func() {
			ui.Box().
				Style(
					s.Width(48),
					s.Height(48),
					s.Radius(24),
					s.Background(tk.accent.Alpha(0.14)),
					s.BorderWidth(1),
					s.BorderColor(tk.accent.Alpha(0.32)),
					s.Align(s.Center),
					s.Justify(s.Center),
				).
				Children(func() {
					ui.Icon(sbIcon("sparkles")).Style(s.Width(22), s.Height(22), s.TextColor(tk.accent))
				})
			ui.Text(agentT("sidebar.agent.overview.emptyTitle", "Video Overview")).Style(
				s.FontSize(15),
				s.FontWeight(s.Semibold),
				s.TextColor(tk.textPrimary),
			)
			ui.Text(agentT("sidebar.agent.overview.emptyDesc", "Generate timestamped chapters, key takeaways, and clickable quotes synced to video playback.")).Style(
				s.FontSize(13),
				s.LineHeight(1.55),
				s.TextColor(tk.textSecondary),
				s.TextAlign(s.Center),
				s.MaxWidth(310),
			)
			ui.ButtonBase().
				Label(genLabel).
				Style(
					s.Margin(8, 0, 0, 0),
					s.Height(36),
					s.Padding(0, 18),
					s.Radius(10),
					s.Background(tk.accent),
					s.TextColor(tk.accentText),
					s.Gap(6),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(tk.accent.Alpha(0.90))),
				).
				OnClick(func() {
					a.sendPrompt("$overview")
				}).
				Children(func() {
					ui.Icon(sbIcon("sparkles")).Style(s.Width(15), s.Height(15))
					ui.Text(genLabel).Style(s.FontSize(13.5), s.FontWeight(s.Medium))
				})
		})
}

// renderAgentOverviewStructuredView renders VidBee's playback-synced structured
// Overview (Overview vs Markdown segmented toggle + Regenerate, takeaway,
// playback-synced chapter progress cards, and clickable key quote cards).
func (c *Controller) renderAgentOverviewStructuredView(
	th harness.Thread,
	msg harness.Message,
	parsed agent.ParsedOverview,
	lastRun *harness.Run,
	arts []agent.ArtifactRef,
	panelWidth ui.Reader[float32],
) {
	tk := cinemaSidebarTokens
	a := c.agentShell
	replyState := a.replyUIState(th.ID)
	opts := c.buildAgentReplyOptions(panelWidth, th.ID)

	ui.Column().
		Label("Agent Overview Structured View").
		Style(s.Width(s.Fill), s.Gap(12)).
		Children(func() {
			// Compact header: segmented [Overview | Markdown] + Regenerate button.
			ui.Row().
				Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).
				Children(func() {
					ui.Row().
						Style(
							s.Padding(2),
							s.Radius(8),
							s.Background(s.RGBA(255, 255, 255, 0.06)),
							s.BorderWidth(1),
							s.BorderColor(tk.hairline),
							s.Gap(2),
						).
						Children(func() {
							segBtn := func(label string, raw bool) {
								ui.ButtonBase().
									Label(label).
									Style(
										s.Height(24),
										s.Padding(0, 10),
										s.Radius(6),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Cursor(s.CursorPointer),
										s.Dynamic(func() s.Attr {
											if a.overviewRawMode.Get() == raw {
												return s.Of(
													s.Background(s.RGBA(255, 255, 255, 0.14)),
													s.TextColor(tk.textPrimary),
												)
											}
											return s.Of(
												s.Background(s.Transparent),
												s.TextColor(tk.textSecondary),
												s.Hover(s.TextColor(tk.textPrimary)),
											)
										}),
									).
									OnClick(func() {
										a.overviewRawMode.Set(raw)
									}).
									Children(func() {
										ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Medium))
									})
							}
							segBtn(agentT("sidebar.agent.overview.modeStructured", "Overview"), false)
							segBtn(agentT("sidebar.agent.overview.modeMarkdown", "Markdown"), true)
						})

					regenLabel := agentT("sidebar.agent.overview.regenerate", "Regenerate")
					ui.ButtonBase().
						Label(regenLabel).
						Tooltip(regenLabel).
						Style(
							s.Height(28),
							s.Padding(0, 10),
							s.Radius(7),
							s.Gap(5),
							s.Align(s.Center),
							s.Background(s.Transparent),
							s.BorderWidth(1),
							s.BorderColor(tk.hairline),
							s.TextColor(tk.textSecondary),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
						).
						OnClick(func() {
							a.rerunMessage(msg.ID)
						}).
						Children(func() {
							ui.Icon(sbIcon("rotate-cw")).Style(s.Width(13), s.Height(13))
							ui.Text(regenLabel).Style(s.FontSize(12), s.FontWeight(s.Medium))
						})
				})

			ui.Show(a.overviewRawMode.Get, func() {
				// Raw Alma Prose Markdown mode.
				renderAssistantMessageParts(replyState, msg, lastRun, arts, false, opts)
			}, func() {
				// Structured Overview mode.
				ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
					if strings.TrimSpace(parsed.Takeaway) != "" {
						ui.Text(parsed.Takeaway).Style(
							s.FontSize(16),
							s.FontWeight(s.Semibold),
							s.LineHeight(1.4),
							s.TextColor(tk.textPrimary),
						)
					}

					// Playback-synced Chapters list.
					if len(parsed.Chapters) > 0 {
						playheadMemo := ui.NewMemo(func() agent.OverviewPlayhead {
							curSec, durSec := a.currentPlaybackTimeTracked()
							return agent.ComputeOverviewPlayhead(parsed.Chapters, curSec, durSec)
						})

						ui.Column().
							Label("Overview Chapters").
							Style(s.Width(s.Fill), s.Gap(8)).
							Children(func() {
								ui.Text(agentT("sidebar.agent.overview.chapters", "Chapters")).Style(
									s.FontSize(11.5),
									s.FontWeight(s.Semibold),
									s.TextColor(tk.textMuted),
								)
								for i, ch := range parsed.Chapters {
									idx := i
									chapter := ch
									c.renderOverviewChapterCard(idx, chapter, playheadMemo)
								}
							})
					}

					// Key Quotes cards.
					if len(parsed.Quotes) > 0 {
						ui.Column().
							Label("Overview Quotes").
							Style(s.Width(s.Fill), s.Gap(8)).
							Children(func() {
								ui.Text(agentT("sidebar.agent.overview.quotes", "Key Quotes")).Style(
									s.FontSize(11.5),
									s.FontWeight(s.Semibold),
									s.TextColor(tk.textMuted),
								)
								for _, q := range parsed.Quotes {
									quote := q
									c.renderOverviewQuoteCard(quote)
								}
							})
					}
				})
			})

			// Reply actions bar (Copy, Share Card, More, Branch switcher).
			c.renderAgentReplyActions(th, msg, lastRun)
		})
}

func (c *Controller) renderOverviewChapterCard(
	idx int,
	ch agent.OverviewChapter,
	playheadMemo ui.Reader[agent.OverviewPlayhead],
) {
	tk := cinemaSidebarTokens
	a := c.agentShell
	isActive := func() bool {
		return playheadMemo.Get().Index == idx
	}

	ui.ButtonBase().
		Label(fmt.Sprintf("Chapter %s %s", ch.Clock, ch.Title)).
		Style(
			s.Position(s.Relative),
			s.Width(s.Fill),
			s.Padding(10, 12, 12, 12),
			s.Radius(10),
			s.BorderWidth(1),
			s.Overflow(s.Clip),
			s.Cursor(s.CursorPointer),
			ui.Animate(rowHoverTransition),
			s.Dynamic(func() s.Attr {
				if isActive() {
					return s.Of(
						s.Background(tk.accent.Alpha(0.11)),
						s.BorderColor(tk.accent.Alpha(0.55)),
					)
				}
				return s.Of(
					s.Background(s.RGBA(255, 255, 255, 0.03)),
					s.BorderColor(tk.hairline),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.06)), s.BorderColor(tk.border)),
				)
			}),
		).
		OnClick(func() {
			a.seekSeconds(ch.Seconds)
		}).
		Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Box().
						Style(
							s.Padding(2, 6),
							s.Radius(5),
							s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								if isActive() {
									return s.Background(tk.accent.Alpha(0.24))
								}
								return s.Background(s.RGBA(255, 255, 255, 0.07))
							}),
						).
						Children(func() {
							ui.Text(ch.Clock).Style(
								s.FontSize(11.5),
								s.FontWeight(s.Semibold),
								s.FontFeatures("tnum"),
								s.Dynamic(func() s.Attr {
									if isActive() {
										return s.TextColor(tk.accent)
									}
									return s.TextColor(tk.textSecondary)
								}),
							)
						})

					ui.Text(ch.Title).Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(13.5),
						s.FontWeight(s.Semibold),
						s.TextColor(tk.textPrimary),
					)
				})
				if strings.TrimSpace(ch.Summary) != "" {
					ui.Text(ch.Summary).Style(
						s.Width(s.Fill),
						s.FontSize(12.5),
						s.LineHeight(1.5),
						s.TextColor(tk.textSecondary),
					)
				}
			})

			// Smooth horizontal playback progress bar across bottom edge of the active chapter card.
			progressEl := ui.Box().
				Label(fmt.Sprintf("Chapter Progress %d", idx)).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Left(0),
					s.Right(0),
					s.Bottom(0),
					s.Height(3),
				)
			progressEl.Draw(func(p *ui.Painter, r ui.Rect) {
				ph := ui.Untrack(playheadMemo.Get)
				if ph.Index != idx || ph.Progress <= 0 {
					return
				}
				frac := float32(ph.Progress)
				if frac > 1 {
					frac = 1
				}
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H}, tk.accent.Alpha(0.18), 0)
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * frac, H: r.H}, tk.accent, 0)
			})
			ui.Effect(func() {
				_ = playheadMemo.Get()
				progressEl.Repaint()
			})
		})
}

func (c *Controller) renderOverviewQuoteCard(q agent.OverviewQuote) {
	tk := cinemaSidebarTokens
	a := c.agentShell

	ui.Column().
		Label("Quote " + q.Clock).
		Style(
			s.Width(s.Fill),
			s.Padding(10, 12),
			s.Radius(10),
			s.Background(s.RGBA(255, 255, 255, 0.03)),
			s.BorderWidth(1),
			s.BorderColor(tk.hairline),
			s.Gap(8),
		).
		Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
				ui.Icon(sbIcon("quote")).Style(s.Width(14), s.Height(14), s.TextColor(tk.accent.Alpha(0.75)), s.NoShrink(true), s.Margin(2, 0, 0, 0))
				ui.Text(q.Quote).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(13),
					s.LineHeight(1.55),
					s.TextColor(tk.textPrimary.Alpha(0.92)),
				)
			})
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
				chipLabel := fmt.Sprintf("[%s ↗]", q.Clock)
				ui.ButtonBase().
					Label("Seek quote "+q.Clock).
					Tooltip(fmt.Sprintf("Seek to %s", q.Clock)).
					Style(
						s.Height(22),
						s.Padding(0, 8),
						s.Radius(999),
						s.Background(tk.accent.Alpha(0.14)),
						s.BorderWidth(1),
						s.BorderColor(tk.accent.Alpha(0.32)),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(tk.accent.Alpha(0.24))),
					).
					OnClick(func() {
						a.seekSeconds(q.Seconds)
					}).
					Children(func() {
						ui.Text(chipLabel).Style(
							s.FontSize(11),
							s.FontWeight(s.Medium),
							s.FontFeatures("tnum"),
							s.TextColor(tk.accent),
						)
					})
			})
		})
}
