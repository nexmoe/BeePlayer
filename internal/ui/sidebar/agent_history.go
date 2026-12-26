package sidebar

import (
	"context"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
)

type historyDateBucket struct {
	Key     string
	Label   string
	Threads []harness.ThreadSummary
}

// groupThreadsByDate groups thread summaries into VidBee's four history buckets:
// Today, Yesterday, Previous 7 Days, and Earlier.
func groupThreadsByDate(threads []harness.ThreadSummary, now time.Time) []historyDateBucket {
	if len(threads) == 0 {
		return nil
	}
	localNow := now.Local()
	startToday := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, localNow.Location())
	startYesterday := startToday.AddDate(0, 0, -1)
	startPrev7 := startToday.AddDate(0, 0, -7)

	buckets := []historyDateBucket{
		{Key: "today", Label: agentT("sidebar.agent.history.today", "Today")},
		{Key: "yesterday", Label: agentT("sidebar.agent.history.yesterday", "Yesterday")},
		{Key: "prev7", Label: agentT("sidebar.agent.history.previous7Days", "Previous 7 Days")},
		{Key: "earlier", Label: agentT("sidebar.agent.history.earlier", "Earlier")},
	}

	for _, th := range threads {
		ts := th.UpdatedAt
		if ts.IsZero() {
			ts = th.CreatedAt
		}
		localTS := ts.Local()
		switch {
		case !localTS.Before(startToday):
			buckets[0].Threads = append(buckets[0].Threads, th)
		case !localTS.Before(startYesterday):
			buckets[1].Threads = append(buckets[1].Threads, th)
		case !localTS.Before(startPrev7):
			buckets[2].Threads = append(buckets[2].Threads, th)
		default:
			buckets[3].Threads = append(buckets[3].Threads, th)
		}
	}

	out := make([]historyDateBucket, 0, len(buckets))
	for _, b := range buckets {
		if len(b.Threads) > 0 {
			out = append(out, b)
		}
	}
	return out
}

// renderAgentHistorySheet renders VidBee's opaque dark date-grouped History Sheet
// strictly inside the Sidebar bounds with search, click-to-open, inline rename,
// and two-step confirm delete.
func (c *Controller) renderAgentHistorySheet() {
	tk := cinemaSidebarTokens
	a := c.agentShell

	searchQuery := ui.NewSignal("")
	renamingID := ui.NewSignal("")
	renameDraft := ui.NewSignal("")
	confirmDeleteID := ui.NewSignal("")

	ui.Column().
		Label("Agent History Sheet").
		Focusable().
		Style(
			s.Position(s.Absolute),
			s.Top(sidebarTabBarHeight),
			s.Right(0),
			s.Bottom(0),
			s.Left(0),
			s.Background(s.Hex("#111216")),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(tk.hairline),
			s.Overflow(s.Clip),
		).
		OnKey(func(ev ui.KeyEvent) bool {
			switch ev.Key {
			case ui.KeyEscape:
				if renamingID.Peek() != "" {
					renamingID.Set("")
					return true
				}
				if confirmDeleteID.Peek() != "" {
					confirmDeleteID.Set("")
					return true
				}
				a.historyOpen.Set(false)
				return true
			case ui.KeySpace, ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown:
				return true
			}
			return false
		}).
		Children(func() {
			// Header row: Title + Close button
			ui.Row().
				Style(
					s.Width(s.Fill),
					s.NoShrink(true),
					s.Padding(12, 14, 8, 14),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
				).
				Children(func() {
					ui.Text(agentT("sidebar.agent.history", "History")).Style(
						s.FontSize(14.5),
						s.FontWeight(s.Semibold),
						s.TextColor(tk.textPrimary),
					)
					ui.ButtonBase().
						Label(agentT("sidebar.agent.history.close", "Close History")).
						Style(
							s.Width(28),
							s.Height(28),
							s.Radius(6),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(s.Transparent),
							s.TextColor(tk.textSecondary),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
						).
						OnClick(func() {
							a.historyOpen.Set(false)
						}).
						Children(func() {
							ui.Icon(sbIcon("x")).Style(s.Width(14), s.Height(14))
						})
				})

			// Search filter input
			ui.Box().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(0, 14, 10, 14)).Children(func() {
				renderSearchInputStyled(
					searchQuery,
					agentT("sidebar.agent.history.searchPlaceholder", "Search conversations…"),
					agentT("sidebar.agent.history.searchLabel", "Search history"),
					compactSidebarSearchStyle(),
					9, 13, 6,
					nil,
				)
			})

			// Date-grouped thread list
			ui.ScrollView().
				Label("Agent History List").
				Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(4, 12, 16, 12)).
				Children(func() {
					ui.Dynamic(func() {
						_ = a.historyRev.Get()
						q := strings.ToLower(strings.TrimSpace(searchQuery.Get()))

						a.mu.RLock()
						all := slices.Clone(a.allThreads)
						a.mu.RUnlock()

						filtered := make([]harness.ThreadSummary, 0, len(all))
						for _, th := range all {
							title := threadSummaryDisplayTitle(th)
							if q != "" &&
								!strings.Contains(strings.ToLower(title), q) &&
								!strings.Contains(strings.ToLower(th.PromptID), q) {
								continue
							}
							filtered = append(filtered, th)
						}

						if len(filtered) == 0 {
							ui.Column().
								Style(s.Width(s.Fill), s.Padding(32, 16), s.Align(s.Center), s.Gap(6)).
								Children(func() {
									ui.Icon(sbIcon("history")).Style(s.Width(24), s.Height(24), s.TextColor(tk.textMuted))
									ui.Text(agentT("sidebar.agent.history.empty", "No conversations yet")).Style(
										s.FontSize(13),
										s.TextColor(tk.textSecondary),
									)
								})
							return
						}

						buckets := groupThreadsByDate(filtered, time.Now())
						ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
							for _, b := range buckets {
								bucket := b
								ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
									ui.Text(bucket.Label).Style(
										s.Padding(2, 6),
										s.FontSize(11.5),
										s.FontWeight(s.Semibold),
										s.TextColor(tk.textMuted),
									)
									for _, item := range bucket.Threads {
										th := item
										c.renderHistoryThreadRow(th, renamingID, renameDraft, confirmDeleteID)
									}
								})
							}
						})
					})
				})
		})
}

func threadSummaryDisplayTitle(th harness.ThreadSummary) string {
	if t := strings.TrimSpace(th.Title); t != "" {
		return t
	}
	if !th.FreeChat && th.PromptID != "" {
		return skillDisplayLabel(th.PromptID)
	}
	return agentT("sidebar.agent.newChat", "New chat")
}

func (c *Controller) renderHistoryThreadRow(
	th harness.ThreadSummary,
	renamingID *ui.Signal[string],
	renameDraft *ui.Signal[string],
	confirmDeleteID *ui.Signal[string],
) {
	tk := cinemaSidebarTokens
	a := c.agentShell
	title := threadSummaryDisplayTitle(th)
	iconName := "chat"
	if !th.FreeChat {
		iconName = skillIconName(th.PromptID)
	}

	commitRename := func() {
		nextTitle := strings.TrimSpace(renameDraft.Peek())
		renamingID.Set("")
		if nextTitle == "" || nextTitle == title {
			return
		}
		if svc := a.service(); svc != nil {
			_ = svc.RenameThread(context.Background(), th.ID, nextTitle)
		}
	}

	commitDelete := func() {
		confirmDeleteID.Set("")
		if svc := a.service(); svc != nil {
			_ = svc.DeleteThread(context.Background(), th.ID)
		}
	}

	ui.Box().
		Style(
			s.Width(s.Fill),
			s.Radius(8),
			s.Padding(6, 8),
			s.Dynamic(func() s.Attr {
				if a.activeThreadID.Get() == th.ID {
					return s.Background(tk.accent.Alpha(0.12))
				}
				return s.Of(
					s.Background(s.Transparent),
					s.Hover(s.Background(tk.hoverBg)),
				)
			}),
		).
		Children(func() {
			ui.Show(func() bool { return renamingID.Get() == th.ID }, func() {
				// Inline rename editor.
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
					inp := ui.TextInput(renameDraft).
						Placeholder(agentT("sidebar.agent.history.renamePlaceholder", "Thread title…")).
						OnSubmit(commitRename)
					inp.Label("Rename thread input")
					inp.Style(
						s.Grow(1),
						s.MinWidth(0),
						s.Height(28),
						s.Padding(0, 8),
						s.Radius(6),
						s.Background(tk.inputBg),
						s.BorderWidth(1),
						s.BorderColor(tk.accent),
						s.TextColor(tk.textPrimary),
						s.FontSize(12.5),
					)
					ui.ButtonBase().
						Label(agentT("sidebar.agent.history.saveRename", "Save")).
						Style(
							s.Height(26),
							s.Padding(0, 8),
							s.Radius(5),
							s.Background(tk.accent),
							s.TextColor(tk.accentText),
							s.Align(s.Center),
							s.Cursor(s.CursorPointer),
						).
						OnClick(commitRename).
						Children(func() {
							ui.Text(agentT("sidebar.agent.history.saveRename", "Save")).Style(s.FontSize(11.5), s.FontWeight(s.Medium))
						})
					ui.ButtonBase().
						Label(agentT("sidebar.agent.cancel", "Cancel")).
						Style(
							s.Height(26),
							s.Padding(0, 7),
							s.Radius(5),
							s.Background(s.Transparent),
							s.TextColor(tk.textSecondary),
							s.Align(s.Center),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tk.hoverBg)),
						).
						OnClick(func() { renamingID.Set("") }).
						Children(func() {
							ui.Text(agentT("sidebar.agent.cancel", "Cancel")).Style(s.FontSize(11.5))
						})
				})
			}, func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
					// Clickable title area opens thread.
					ui.ButtonBase().
						Label("Open history " + title).
						Style(
							s.Grow(1),
							s.MinWidth(0),
							s.Gap(8),
							s.Align(s.Center),
							s.Background(s.Transparent),
							s.Cursor(s.CursorPointer),
						).
						OnClick(func() {
							a.historyOpen.Set(false)
							if th.FreeChat {
								c.OpenAgentFreeChat(th.ID)
							} else {
								c.OpenAgentSkill(th.PromptID)
							}
						}).
						Children(func() {
							ui.Icon(sbIcon(iconName)).Style(s.Width(14), s.Height(14), s.TextColor(tk.textSecondary), s.NoShrink(true))
							ui.Text(title).Style(
								s.Grow(1),
								s.MinWidth(0),
								s.FontSize(13),
								s.FontWeight(s.Medium),
								s.TextColor(tk.textPrimary),
								s.MaxLines(1),
								s.Ellipsis("…"),
							)
						})

					// Inline confirm-delete vs normal Rename/Delete icons.
					ui.Show(func() bool { return confirmDeleteID.Get() == th.ID }, func() {
						ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(4)).Children(func() {
							ui.ButtonBase().
								Label(agentT("sidebar.agent.history.confirmDelete", "Confirm")).
								Style(
									s.Height(24),
									s.Padding(0, 8),
									s.Radius(5),
									s.Background(tk.danger),
									s.TextColor(s.RGB(255, 255, 255)),
									s.Align(s.Center),
									s.Cursor(s.CursorPointer),
								).
								OnClick(commitDelete).
								Children(func() {
									ui.Text(agentT("sidebar.agent.history.confirmDelete", "Confirm")).Style(s.FontSize(11.5), s.FontWeight(s.Medium))
								})
							ui.ButtonBase().
								Label(agentT("sidebar.agent.cancel", "Cancel")).
								Style(
									s.Height(24),
									s.Padding(0, 7),
									s.Radius(5),
									s.Background(s.RGBA(255, 255, 255, 0.08)),
									s.TextColor(tk.textPrimary),
									s.Align(s.Center),
									s.Cursor(s.CursorPointer),
								).
								OnClick(func() { confirmDeleteID.Set("") }).
								Children(func() {
									ui.Text(agentT("sidebar.agent.cancel", "Cancel")).Style(s.FontSize(11.5))
								})
						})
					}, func() {
						ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(2)).Children(func() {
							ui.ButtonBase().
								Label("Rename " + title).
								Tooltip(agentT("sidebar.agent.history.rename", "Rename")).
								Style(
									s.Width(24),
									s.Height(24),
									s.Radius(5),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Background(s.Transparent),
									s.TextColor(tk.textMuted),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
								).
								OnClick(func() {
									confirmDeleteID.Set("")
									renameDraft.Set(title)
									renamingID.Set(th.ID)
								}).
								Children(func() {
									ui.Icon(sbIcon("pencil")).Style(s.Width(12), s.Height(12))
								})

							ui.ButtonBase().
								Label("Delete " + title).
								Tooltip(agentT("sidebar.agent.history.delete", "Delete")).
								Style(
									s.Width(24),
									s.Height(24),
									s.Radius(5),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Background(s.Transparent),
									s.TextColor(tk.textMuted),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(tk.danger.Alpha(0.16)), s.TextColor(tk.danger)),
								).
								OnClick(func() {
									renamingID.Set("")
									confirmDeleteID.Set(th.ID)
								}).
								Children(func() {
									ui.Icon(sbIcon("trash")).Style(s.Width(12), s.Height(12))
								})
						})
					})
				})
			})
		})
}
