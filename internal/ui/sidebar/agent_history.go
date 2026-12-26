package sidebar

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

type historyDateBucket struct {
	Key     string
	Kind    string // "today" | "yesterday" | "weekday" | "date"
	Label   string
	Threads []harness.ThreadSummary
}

func startOfLocalDay(t time.Time) time.Time {
	lt := t.Local()
	return time.Date(lt.Year(), lt.Month(), lt.Day(), 0, 0, 0, 0, lt.Location())
}

func formatLocalizedWeekday(wd time.Weekday, locale string) string {
	switch {
	case strings.HasPrefix(locale, "zh"):
		names := [...]string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"}
		return names[wd]
	case strings.HasPrefix(locale, "ja"):
		names := [...]string{"日曜日", "月曜日", "火曜日", "水曜日", "木曜日", "金曜日", "土曜日"}
		return names[wd]
	case strings.HasPrefix(locale, "ko"):
		names := [...]string{"일요일", "월요일", "화요일", "수요일", "목요일", "금요일", "토요일"}
		return names[wd]
	default:
		return wd.String()
	}
}

func formatLocalizedMediumDate(t time.Time, locale string) string {
	lt := t.Local()
	switch {
	case strings.HasPrefix(locale, "zh"), strings.HasPrefix(locale, "ja"):
		return fmt.Sprintf("%d年%d月%d日", lt.Year(), int(lt.Month()), lt.Day())
	case strings.HasPrefix(locale, "ko"):
		return fmt.Sprintf("%d년 %d월 %d일", lt.Year(), int(lt.Month()), lt.Day())
	default:
		return lt.Format("Jan 2, 2006")
	}
}

func threadEffectiveTimestamp(th harness.ThreadSummary) time.Time {
	if !th.UpdatedAt.IsZero() {
		return th.UpdatedAt
	}
	return th.CreatedAt
}

// groupThreadsByDate mirrors VidBee's groupAgentHistory (agent-history.ts):
// sorts newest-first by UpdatedAt (fallback CreatedAt) and groups by local
// calendar day into Today, Yesterday, localized weekday (<7 days), and
// localized calendar date (>=7 days).
func groupThreadsByDate(threads []harness.ThreadSummary, now time.Time) []historyDateBucket {
	return groupThreadsByDateLocale(threads, now, i18n.Locale())
}

func groupThreadsByDateLocale(threads []harness.ThreadSummary, now time.Time, locale string) []historyDateBucket {
	if len(threads) == 0 {
		return nil
	}
	sorted := slices.Clone(threads)
	sort.SliceStable(sorted, func(i, j int) bool {
		return threadEffectiveTimestamp(sorted[i]).After(threadEffectiveTimestamp(sorted[j]))
	})

	today := startOfLocalDay(now)
	indexByKey := make(map[string]int, 8)
	out := make([]historyDateBucket, 0, 8)

	for _, th := range sorted {
		ts := threadEffectiveTimestamp(th)
		start := startOfLocalDay(ts)
		diff := int(math.Round(today.Sub(start).Hours() / 24))

		var key, kind, label string
		switch {
		case diff <= 0:
			key = "today"
			kind = "today"
			label = agentT("sidebar.agent.history.today", "Today")
		case diff == 1:
			key = "yesterday"
			kind = "yesterday"
			label = agentT("sidebar.agent.history.yesterday", "Yesterday")
		case diff < 7:
			key = "weekday:" + start.Format("2006-01-02")
			kind = "weekday"
			label = formatLocalizedWeekday(start.Weekday(), locale)
		default:
			key = "date:" + start.Format("2006-01-02")
			kind = "date"
			label = formatLocalizedMediumDate(start, locale)
		}

		idx, ok := indexByKey[key]
		if !ok {
			idx = len(out)
			indexByKey[key] = idx
			out = append(out, historyDateBucket{
				Key:   key,
				Kind:  kind,
				Label: label,
			})
		}
		out[idx].Threads = append(out[idx].Threads, th)
	}
	return out
}

// agentHistoryDisplayTitle mirrors VidBee's agentHistoryDisplayTitle (agent-history.ts):
// free chats show their title (or "New chat"), skill threads show "<SkillLabel> · <Title>"
// (or "<SkillLabel>" if title is empty or matches the skill label).
func agentHistoryDisplayTitle(th harness.ThreadSummary) string {
	title := strings.TrimSpace(th.Title)
	if th.FreeChat {
		if title != "" {
			return title
		}
		return agentT("sidebar.agent.newChat", "New chat")
	}
	promptLabel := skillDisplayLabel(th.PromptID)
	if title == "" || strings.EqualFold(title, promptLabel) || strings.EqualFold(title, th.PromptID) {
		if promptLabel != "" {
			return promptLabel
		}
		return agentT("sidebar.agent.newChat", "New chat")
	}
	if promptLabel != "" {
		return promptLabel + " · " + title
	}
	return title
}

func (a *agentShellState) isThreadRunningTracked(threadID string) bool {
	_ = a.statusRev.Get()
	a.mu.RLock()
	defer a.mu.RUnlock()
	if r := a.latestRuns[threadID]; r != nil && r.Status == harness.RunRunning {
		return true
	}
	if key, ok := a.threadToTab[threadID]; ok {
		if st := a.tabStatuses[key]; st != nil && st.running {
			return true
		}
	}
	return false
}

// renderAgentHistorySheet renders VidBee's full-height right slide-over Sheet
// (TranscriptPromptHistory.tsx + AgentHistoryList): scrim backdrop, clean header
// without a search bar, date-grouped borderless rounded-2xl rows with ⋯ menu,
// and centered modal Rename & Delete confirmation dialogs.
func (c *Controller) renderAgentHistorySheet(panelWidth ui.Reader[float32]) {
	tk := cinemaSidebarTokens
	a := c.agentShell

	menuThread := ui.NewSignalFunc[*harness.ThreadSummary](nil, nil)
	menuTopY := ui.NewSignal(float32(76))
	pendingRename := ui.NewSignalFunc[*harness.ThreadSummary](nil, nil)
	renameDraft := ui.NewSignal("")
	pendingDelete := ui.NewSignalFunc[*harness.ThreadSummary](nil, nil)

	var drawerEl ui.Element

	commitRename := func() {
		target := pendingRename.Peek()
		if target == nil {
			return
		}
		nextTitle := strings.TrimSpace(renameDraft.Peek())
		if nextTitle == "" {
			return
		}
		pendingRename.Set(nil)
		if svc := a.service(); svc != nil {
			_ = svc.RenameThread(context.Background(), target.ID, nextTitle)
		}
	}

	commitDelete := func() {
		target := pendingDelete.Peek()
		if target == nil {
			return
		}
		pendingDelete.Set(nil)
		if svc := a.service(); svc != nil {
			_ = svc.DeleteThread(context.Background(), target.ID)
		}
	}

	// Full-height overlay root covering the entire sidebar (Top:0..Bottom:0).
	ui.Box().
		Label("Agent History Overlay").
		Focusable().
		Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Right(0),
			s.Bottom(0),
			s.Left(0),
			s.Overflow(s.Clip),
		).
		OnKey(func(ev ui.KeyEvent) bool {
			switch ev.Key {
			case ui.KeyEscape:
				if pendingDelete.Peek() != nil {
					pendingDelete.Set(nil)
					return true
				}
				if pendingRename.Peek() != nil {
					pendingRename.Set(nil)
					return true
				}
				if menuThread.Peek() != nil {
					menuThread.Set(nil)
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
			// Dim scrim backdrop — clicking outside the right drawer closes the sheet.
			ui.Box().
				Label("Agent History Backdrop").
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Right(0),
					s.Bottom(0),
					s.Left(0),
					s.Background(s.RGBA(0, 0, 0, 0.45)),
				).
				OnPointer(func(ev ui.PointerEvent) {
					if ev.Kind == ui.PointerPress {
						menuThread.Set(nil)
						a.historyOpen.Set(false)
					}
				})

			// Right-side full-height Sheet panel (sm:max-w-sm = min(sidebarWidth, 384)).
			drawerEl = ui.Column().
				Label("Agent History Sheet").
				Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Right(0),
					s.Bottom(0),
					s.Background(tk.panelBg),
					s.BorderWidth(0, 0, 0, 1),
					s.BorderColor(tk.hairline),
					s.Overflow(s.Clip),
					s.Dynamic(func() s.Attr {
						w := min(panelWidth.Get(), float32(384))
						if w <= 0 {
							w = 384
						}
						return s.Width(w)
					}),
				).
				OnPointer(func(ev ui.PointerEvent) {
					// Absorb pointer events inside the drawer so scrim doesn't close it.
				})

			drawerEl.Children(func() {
				// SheetHeader: Title + × close button, NO search input bar!
				ui.Row().
					Label("Agent History Header").
					Style(
						s.Width(s.Fill),
						s.NoShrink(true),
						s.Padding(12, 16),
						s.BorderWidth(0, 0, 1, 0),
						s.BorderColor(tk.hairline),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
					).
					Children(func() {
						ui.Text(agentT("sidebar.agent.history", "History")).Style(
							s.FontSize(16),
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
								menuThread.Set(nil)
								a.historyOpen.Set(false)
							}).
							Children(func() {
								ui.Icon(sbIcon("x")).Style(s.Width(15), s.Height(15))
							})
					})

				// Date-grouped AgentHistoryList (px-2 pb-4).
				ui.ScrollView().
					Label("Agent History List").
					Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(0, 8, 16, 8)).
					Children(func() {
						ui.Dynamic(func() {
							_ = a.historyRev.Get()

							a.mu.RLock()
							all := slices.Clone(a.allThreads)
							a.mu.RUnlock()

							if len(all) == 0 {
								ui.Box().
									Style(s.Width(s.Fill), s.Padding(32, 12), s.Align(s.Center), s.Justify(s.Center)).
									Children(func() {
										ui.Text(agentT("sidebar.agent.history.empty", "No conversations yet")).Style(
											s.FontSize(14),
											s.TextColor(tk.textSecondary),
											s.TextAlign(s.Center),
										)
									})
								return
							}

							buckets := groupThreadsByDate(all, time.Now())
							ui.Column().Style(s.Width(s.Fill)).Children(func() {
								for bIdx, b := range buckets {
									bucket := b
									isFirst := bIdx == 0
									headingPad := s.Padding(24, 12, 8, 12)
									if isFirst {
										headingPad = s.Padding(12, 12, 8, 12)
									}
									ui.Text(bucket.Label).Style(
										headingPad,
										s.FontSize(14),
										s.FontWeight(s.Semibold),
										s.TextColor(tk.textSecondary),
									)
									for _, item := range bucket.Threads {
										th := item
										c.renderHistoryThreadRow(th, drawerEl, menuThread, menuTopY)
									}
								}
							})
						})
					})

				// Floating ⋯ row dropdown menu anchored right-aligned inside the drawer.
				ui.Show(func() bool { return menuThread.Get() != nil }, func() {
					// Transparent click-away overlay inside drawer.
					ui.Box().
						Style(
							s.Position(s.Absolute),
							s.Top(0),
							s.Right(0),
							s.Bottom(0),
							s.Left(0),
						).
						OnPointer(func(ev ui.PointerEvent) {
							if ev.Kind == ui.PointerPress {
								menuThread.Set(nil)
							}
						})

					ui.Column().
						Label("History Row Menu").
						Style(
							s.Position(s.Absolute),
							s.Right(16),
							s.Width(152),
							s.Padding(4),
							s.Radius(8),
							s.Background(s.Hex("#18181B")),
							s.BorderWidth(1),
							s.BorderColor(tk.popupBorder),
							s.Shadow(s.BoxShadow{Y: 6, Blur: 20, Color: s.RGBA(0, 0, 0, 0.55)}),
							s.Gap(2),
							s.Dynamic(func() s.Attr {
								return s.Top(menuTopY.Get())
							}),
						).
						Children(func() {
							ui.Dynamic(func() {
								target := menuThread.Get()
								if target == nil {
									return
								}
								thCopy := *target
								// Rename is ONLY shown on free-chat threads (matching VidBee canRename={item.promptId === 'chat'}).
								if thCopy.FreeChat {
									ui.ButtonBase().
										Label(agentT("sidebar.agent.history.rename", "Rename")).
										Style(
											s.Width(s.Fill),
											s.Height(32),
											s.Padding(0, 10),
											s.Radius(6),
											s.Align(s.Center),
											s.Justify(s.Start),
											s.Background(s.Transparent),
											s.TextColor(tk.textPrimary),
											s.Cursor(s.CursorPointer),
											s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08))),
										).
										OnClick(func() {
											menuThread.Set(nil)
											renameDraft.Set(strings.TrimSpace(thCopy.Title))
											pendingRename.Set(&thCopy)
										}).
										Children(func() {
											ui.Text(agentT("sidebar.agent.history.rename", "Rename")).Style(s.FontSize(13.5))
										})
								}
								ui.ButtonBase().
									Label(agentT("sidebar.agent.history.delete", "Delete")).
									Style(
										s.Width(s.Fill),
										s.Height(32),
										s.Padding(0, 10),
										s.Radius(6),
										s.Align(s.Center),
										s.Justify(s.Start),
										s.Background(s.Transparent),
										s.TextColor(tk.danger),
										s.Cursor(s.CursorPointer),
										s.Hover(s.Background(tk.danger.Alpha(0.14))),
									).
									OnClick(func() {
										menuThread.Set(nil)
										pendingDelete.Set(&thCopy)
									}).
									Children(func() {
										ui.Text(agentT("sidebar.agent.history.delete", "Delete")).Style(s.FontSize(13.5))
									})
							})
						})
				})
			})

			// Centered Rename Conversation Modal Dialog (TranscriptPromptHistory.tsx).
			ui.Show(func() bool { return pendingRename.Get() != nil }, func() {
				ui.Box().
					Label("Rename Conversation Backdrop").
					Style(
						s.Position(s.Absolute),
						s.Top(0),
						s.Right(0),
						s.Bottom(0),
						s.Left(0),
						s.Padding(16),
						s.Background(s.RGBA(0, 0, 0, 0.55)),
						s.Align(s.Center),
						s.Justify(s.Center),
					).
					OnPointer(func(ev ui.PointerEvent) {
						if ev.Kind == ui.PointerPress {
							pendingRename.Set(nil)
						}
					}).
					Children(func() {
						ui.Column().
							Label("Rename Conversation Dialog").
							Style(
								s.Width(s.Fill),
								s.MaxWidth(340),
								s.Padding(20),
								s.Radius(12),
								s.Background(s.Hex("#18181B")),
								s.BorderWidth(1),
								s.BorderColor(tk.popupBorder),
								s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.65)}),
								s.Gap(14),
							).
							OnPointer(func(ev ui.PointerEvent) {
								// Absorb clicks inside dialog card.
							}).
							Children(func() {
								ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
									ui.Text(agentT("sidebar.agent.history.renameTitle", "Rename conversation")).Style(
										s.FontSize(16),
										s.FontWeight(s.Semibold),
										s.TextColor(tk.textPrimary),
									)
									ui.Text(agentT("sidebar.agent.history.renameDesc", "Choose a new title for this conversation.")).Style(
										s.FontSize(13),
										s.LineHeight(1.45),
										s.TextColor(tk.textSecondary),
									)
								})

								inp := ui.TextInput(renameDraft).
									MaxLength(80).
									Placeholder(agentT("sidebar.agent.history.renamePlaceholder", "Conversation title…")).
									OnSubmit(commitRename)
								inp.Label("Rename thread input")
								inp.Style(
									s.Width(s.Fill),
									s.Height(36),
									s.Padding(0, 10),
									s.Radius(8),
									s.Background(s.RGBA(255, 255, 255, 0.04)),
									s.BorderWidth(1),
									s.BorderColor(tk.inputBorder),
									s.TextColor(tk.textPrimary),
									s.FontSize(13.5),
								)

								ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
									ui.ButtonBase().
										Label(agentT("sidebar.agent.cancel", "Cancel")).
										Style(
											s.Height(34),
											s.Padding(0, 14),
											s.Radius(8),
											s.Background(s.Transparent),
											s.BorderWidth(1),
											s.BorderColor(tk.border),
											s.TextColor(tk.textPrimary),
											s.Align(s.Center),
											s.Justify(s.Center),
											s.Cursor(s.CursorPointer),
											s.Hover(s.Background(tk.hoverBg)),
										).
										OnClick(func() { pendingRename.Set(nil) }).
										Children(func() {
											ui.Text(agentT("sidebar.agent.cancel", "Cancel")).Style(s.FontSize(13), s.FontWeight(s.Medium))
										})

									ui.ButtonBase().
										Label(agentT("sidebar.agent.history.saveRename", "Save")).
										Disabled(func() bool { return strings.TrimSpace(renameDraft.Get()) == "" }).
										Style(
											s.Height(34),
											s.Padding(0, 14),
											s.Radius(8),
											s.Background(s.Hex("#FAFAFA")),
											s.TextColor(s.Hex("#111113")),
											s.Align(s.Center),
											s.Justify(s.Center),
											s.Cursor(s.CursorPointer),
											s.Hover(s.Background(s.Hex("#E4E4E7"))),
											s.Disabled(s.Opacity(0.45)),
										).
										OnClick(commitRename).
										Children(func() {
											ui.Text(agentT("sidebar.agent.history.saveRename", "Save")).Style(s.FontSize(13), s.FontWeight(s.Medium))
										})
								})
							})
					})
			})

			// Centered Delete Confirm Modal Dialog (TranscriptPromptHistory.tsx).
			ui.Show(func() bool { return pendingDelete.Get() != nil }, func() {
				ui.Box().
					Label("Delete Conversation Backdrop").
					Style(
						s.Position(s.Absolute),
						s.Top(0),
						s.Right(0),
						s.Bottom(0),
						s.Left(0),
						s.Padding(16),
						s.Background(s.RGBA(0, 0, 0, 0.55)),
						s.Align(s.Center),
						s.Justify(s.Center),
					).
					OnPointer(func(ev ui.PointerEvent) {
						if ev.Kind == ui.PointerPress {
							pendingDelete.Set(nil)
						}
					}).
					Children(func() {
						ui.Column().
							Label("Delete Conversation Dialog").
							Style(
								s.Width(s.Fill),
								s.MaxWidth(340),
								s.Padding(20),
								s.Radius(12),
								s.Background(s.Hex("#18181B")),
								s.BorderWidth(1),
								s.BorderColor(tk.popupBorder),
								s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.65)}),
								s.Gap(16),
							).
							OnPointer(func(ev ui.PointerEvent) {
								// Absorb clicks inside dialog card.
							}).
							Children(func() {
								ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
									ui.Text(agentT("sidebar.agent.history.deleteTitle", "Delete conversation?")).Style(
										s.FontSize(16),
										s.FontWeight(s.Semibold),
										s.TextColor(tk.textPrimary),
									)
									ui.Text(agentT("sidebar.agent.history.deleteDesc", "This conversation and its messages will be permanently deleted.")).Style(
										s.FontSize(13),
										s.LineHeight(1.45),
										s.TextColor(tk.textSecondary),
									)
								})

								ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
									ui.ButtonBase().
										Label(agentT("sidebar.agent.cancel", "Cancel")).
										Style(
											s.Height(34),
											s.Padding(0, 14),
											s.Radius(8),
											s.Background(s.Transparent),
											s.BorderWidth(1),
											s.BorderColor(tk.border),
											s.TextColor(tk.textPrimary),
											s.Align(s.Center),
											s.Justify(s.Center),
											s.Cursor(s.CursorPointer),
											s.Hover(s.Background(tk.hoverBg)),
										).
										OnClick(func() { pendingDelete.Set(nil) }).
										Children(func() {
											ui.Text(agentT("sidebar.agent.cancel", "Cancel")).Style(s.FontSize(13), s.FontWeight(s.Medium))
										})

									ui.ButtonBase().
										Label(agentT("sidebar.agent.history.confirmDelete", "Delete")).
										Style(
											s.Height(34),
											s.Padding(0, 14),
											s.Radius(8),
											s.Background(tk.danger),
											s.TextColor(s.RGB(255, 255, 255)),
											s.Align(s.Center),
											s.Justify(s.Center),
											s.Cursor(s.CursorPointer),
											s.Hover(s.Background(tk.danger.Alpha(0.88))),
										).
										OnClick(commitDelete).
										Children(func() {
											ui.Text(agentT("sidebar.agent.history.delete", "Delete")).Style(s.FontSize(13), s.FontWeight(s.Medium))
										})
								})
							})
					})
			})
		})
}

func (c *Controller) renderHistoryThreadRow(
	th harness.ThreadSummary,
	drawerEl ui.Element,
	menuThread *ui.Signal[*harness.ThreadSummary],
	menuTopY *ui.Signal[float32],
) {
	tk := cinemaSidebarTokens
	a := c.agentShell
	displayTitle := agentHistoryDisplayTitle(th)
	thCopy := th

	ui.Row().
		Label("History item " + displayTitle).
		Style(
			s.Width(s.Fill),
			s.Radius(16),
			s.Padding(12, 12),
			s.Gap(4),
			s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				if a.activeThreadID.Get() == thCopy.ID {
					return s.Background(s.RGBA(255, 255, 255, 0.10))
				}
				return s.Of(
					s.Background(s.Transparent),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.05))),
				)
			}),
		).
		Children(func() {
			// Borderless title button — NO leading icon!
			ui.ButtonBase().
				Label("Open history " + displayTitle).
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.Justify(s.Start),
					s.Align(s.Center),
					s.Background(s.Transparent),
					s.Cursor(s.CursorPointer),
				).
				OnClick(func() {
					menuThread.Set(nil)
					a.historyOpen.Set(false)
					if thCopy.FreeChat {
						c.OpenAgentFreeChat(thCopy.ID)
					} else {
						c.OpenAgentSkill(thCopy.PromptID)
					}
				}).
				Children(func() {
					ui.Text(displayTitle).Style(
						s.Width(s.Fill),
						s.FontSize(15),
						s.FontWeight(s.Regular),
						s.LineHeight(1.375),
						s.TextColor(tk.textPrimary),
						s.TextAlign(s.Start),
						s.MaxLines(2),
						s.Ellipsis("…"),
					)
				})

			// Running indicator dot (8x8) right next to title when running.
			ui.Show(func() bool { return a.isThreadRunningTracked(thCopy.ID) }, func() {
				ui.Box().
					Label("History running " + thCopy.ID).
					Style(
						s.Width(8),
						s.Height(8),
						s.Radius(4),
						s.NoShrink(true),
						s.Background(tk.accent),
					)
			})

			// Right ⋯ trigger button (32x32).
			var moreBtn ui.Element
			moreBtn = ui.ButtonBase().
				Label("More actions " + displayTitle).
				Tooltip(agentT("sidebar.agent.history.more", "More actions")).
				Style(
					s.Width(32),
					s.Height(32),
					s.Radius(6),
					s.NoShrink(true),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Background(s.Transparent),
					s.TextColor(tk.textSecondary),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08)), s.TextColor(tk.textPrimary)),
				).
				OnClick(func() {
					if cur := menuThread.Peek(); cur != nil && cur.ID == thCopy.ID {
						menuThread.Set(nil)
						return
					}
					top := float32(76)
					if moreBtn.Valid() && drawerEl.Valid() {
						br := moreBtn.Bounds()
						dr := drawerEl.Bounds()
						top = br.Y - dr.Y + br.H + 4
						if dr.H > 0 && top+88 > dr.H {
							top = max(float32(56), br.Y-dr.Y-84)
						}
					}
					menuTopY.Set(top)
					cp := thCopy
					menuThread.Set(&cp)
				}).
				Children(func() {
					ui.Icon(sbIcon("more-horizontal")).Style(s.Width(16), s.Height(16))
				})
		})
}
