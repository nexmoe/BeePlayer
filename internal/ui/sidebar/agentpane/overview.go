package agentpane

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

func (a *Workspace) renderOverviewEmptyState(minH ui.Reader[float32]) {
	genLabel := i18n.T("sidebar.agent.overview.generate")

	emptystate.Render(emptystate.Config{
		Colors:      a.emptyStateColors,
		Label:       "Agent Overview Empty State",
		Title:       i18n.T("sidebar.agent.overview.emptyTitle"),
		Description: i18n.T("sidebar.agent.overview.emptyDesc"),
		Actions: []emptystate.Action{
			{
				Label:   genLabel,
				Primary: true,
				OnClick: func() {
					a.sendPrompt("$overview")
				},
			},
		},
		MinHeight: minH,
	})
}

// renderOverviewStructuredView renders VidBee's playback-synced structured
// Overview matching agent-overview.tsx: clean 15px takeaway paragraph, borderless
// chapter rows with full-row translucent accent scaleX(progress) fill, and
// border-l-2 quote cards.
func (a *Workspace) renderOverviewStructuredView(
	th harness.Thread,
	msg harness.Message,
	parsed agent.ParsedOverview,
	lastRun *harness.Run,
	arts []agent.ArtifactRef,
	panelWidth ui.Reader[float32],
) {
	tk := a.palette()
	replyState := a.replyUIState(th.ID)
	opts := a.buildReplyOptions(panelWidth, th.ID)

	ui.Column().
		Label("Agent Overview Structured View").
		Style(s.Width(s.Fill), s.Gap(16)).
		Children(func() {
			// Compact header: segmented [Overview | Markdown] + Regenerate button.
			ui.Row().
				Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).
				Children(func() {
					ui.Row().
						Style(
							s.Padding(2),
							s.Radius(8),
							s.Background(tk.Tint(0.06)),
							s.BorderWidth(1),
							s.BorderColor(tk.Hairline),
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
													s.Background(tk.Tint(0.14)),
													s.TextColor(tk.TextPrimary),
												)
											}
											return s.Of(
												s.Background(s.Transparent),
												s.TextColor(tk.TextSecondary),
												s.Hover(s.TextColor(tk.TextPrimary)),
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
							segBtn(i18n.T("sidebar.agent.overview.modeStructured"), false)
							segBtn(i18n.T("sidebar.agent.overview.modeMarkdown"), true)
						})

					regenLabel := i18n.T("sidebar.agent.overview.regenerate")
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
							s.BorderColor(tk.Hairline),
							s.TextColor(tk.TextSecondary),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
						).
						OnClick(func() {
							a.rerunMessage(msg.ID)
						}).
						Children(func() {
							ui.Icon(chrome.Icon("rotate-cw")).Style(s.Width(13), s.Height(13))
							ui.Text(regenLabel).Style(s.FontSize(12), s.FontWeight(s.Medium))
						})
				})

			ui.Show(a.overviewRawMode.Get, func() {
				// Raw Alma Prose Markdown mode.
				renderAssistantMessageParts(replyState, msg, lastRun, arts, false, opts)
			}, func() {
				// Structured Overview mode matching agent-overview.tsx (gap-5 = 20px).
				ui.Column().Style(s.Width(s.Fill), s.Gap(20)).Children(func() {
					if strings.TrimSpace(parsed.Takeaway) != "" {
						ui.Text(parsed.Takeaway).Style(
							s.FontSize(15),
							s.FontWeight(s.Regular),
							s.LineHeight(1.625),
							s.TextColor(tk.TextPrimary),
						)
					}

					// Playback-synced Chapters section (gap-1.5 = 6px).
					if len(parsed.Chapters) > 0 {
						playheadMemo := ui.NewMemo(func() agent.OverviewPlayhead {
							curSec, durSec := a.currentPlaybackTimeTracked()
							return agent.ComputeOverviewPlayhead(parsed.Chapters, curSec, durSec)
						})

						ui.Column().
							Label("Overview Chapters").
							Style(s.Width(s.Fill), s.Gap(6)).
							Children(func() {
								ui.Text(i18n.T("sidebar.agent.overview.chapters")).Style(
									s.FontSize(12),
									s.FontWeight(s.Medium),
									s.TextColor(tk.TextSecondary),
								)
								ui.Column().Style(s.Width(s.Fill)).Children(func() {
									for i, ch := range parsed.Chapters {
										idx := i
										chapter := ch
										a.renderOverviewChapterCard(idx, chapter, playheadMemo)
									}
								})
							})
					}

					// Key Quotes section (gap-2 = 8px).
					if len(parsed.Quotes) > 0 {
						ui.Column().
							Label("Overview Quotes").
							Style(s.Width(s.Fill), s.Gap(8)).
							Children(func() {
								ui.Text(i18n.T("sidebar.agent.overview.quotes")).Style(
									s.FontSize(12),
									s.FontWeight(s.Medium),
									s.TextColor(tk.TextSecondary),
								)
								ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
									for _, q := range parsed.Quotes {
										quote := q
										a.renderOverviewQuoteCard(quote)
									}
								})
							})
					}
				})
			})

			// Reply actions bar (Copy, Share Card, More, Branch switcher).
			a.renderReplyActions(th, msg, lastRun)
		})
}

func (a *Workspace) renderOverviewChapterCard(
	idx int,
	ch agent.OverviewChapter,
	playheadMemo ui.Reader[agent.OverviewPlayhead],
) {
	tk := a.palette()
	isActive := func() bool {
		return playheadMemo.Get().Index == idx
	}

	ui.ButtonBase().
		Label(fmt.Sprintf("Chapter %s %s", ch.Clock, ch.Title)).
		Tooltip(i18n.Tf("sidebar.transcript.seekAt", map[string]any{"time": ch.Clock})).
		Style(
			s.Position(s.Relative),
			s.Width(s.Fill),
			s.Padding(8, 8),
			s.Radius(6),
			s.Overflow(s.Clip),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				if isActive() {
					return s.Background(tk.Tint(0.06))
				}
				return s.Of(
					s.Background(s.Transparent),
					s.Hover(s.Background(tk.Tint(0.07))),
					s.Pressed(s.Background(tk.Tint(0.11))),
				)
			}),
		).
		OnClick(func() {
			a.seekSeconds(ch.Seconds)
		}).
		Children(func() {
			// Full-row translucent accent progress fill behind content (bg-primary/10 scaleX(progress)).
			progressEl := ui.Box().
				Label(fmt.Sprintf("Chapter Progress %d", idx)).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Right(0),
					s.Bottom(0),
					s.Left(0),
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
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * frac, H: r.H}, tk.Accent.Alpha(0.12), 0)
			})
			ui.Effect(func() {
				_ = playheadMemo.Get()
				progressEl.Repaint()
			})

			ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(12)).Children(func() {
				ui.Text(ch.Clock).Style(
					s.Margin(2, 0, 0, 0),
					s.NoShrink(true),
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.TextColor(tk.Accent),
				)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(ch.Title).Style(
						s.Width(s.Fill),
						s.FontSize(14),
						s.FontWeight(s.Medium),
						s.TextColor(tk.TextPrimary),
					)
					if strings.TrimSpace(ch.Summary) != "" {
						ui.Text(ch.Summary).Style(
							s.Width(s.Fill),
							s.FontSize(12),
							s.LineHeight(1.6),
							s.TextColor(tk.TextSecondary),
						)
					}
				})
			})
		})
}

func (a *Workspace) renderOverviewQuoteCard(q agent.OverviewQuote) {
	tk := a.palette()

	ui.ButtonBase().
		Label("Seek quote "+q.Clock).
		Tooltip(i18n.Tf("sidebar.transcript.seekAt", map[string]any{"time": q.Clock})).
		Style(
			s.Width(s.Fill),
			s.Padding(10, 12),
			s.Radius(6),
			s.BorderWidth(0, 0, 0, 2),
			s.BorderColor(tk.Accent.Alpha(0.50)),
			s.Background(tk.Tint(0.05)),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(tk.Tint(0.09))),
			s.Pressed(s.Background(tk.Tint(0.12))),
		).
		OnClick(func() {
			a.seekSeconds(q.Seconds)
		}).
		Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(8)).Children(func() {
				ui.Text(q.Quote).Style(
					s.Width(s.Fill),
					s.FontSize(14),
					s.LineHeight(1.625),
					s.TextColor(tk.TextPrimary),
				)
				ui.Text(q.Clock).Style(
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.TextColor(tk.Accent),
				)
			})
		})
}
