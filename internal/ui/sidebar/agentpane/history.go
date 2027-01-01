package agentpane

import (
	"context"
	"path"
	"strings"
	"time"

	mygoi18n "github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func threadEffectiveTimestamp(th harness.ThreadSummary) time.Time {
	if !th.UpdatedAt.IsZero() {
		return th.UpdatedAt
	}
	return th.CreatedAt
}

func agentHistoryDisplayTitle(th harness.ThreadSummary) string {
	title := strings.TrimSpace(th.Title)
	if th.FreeChat {
		if title != "" {
			return title
		}
		return i18n.T("sidebar.agent.newChat")
	}
	promptLabel := skillDisplayLabel(th.PromptID)
	if title == "" || strings.EqualFold(title, promptLabel) || strings.EqualFold(title, th.PromptID) {
		if promptLabel != "" {
			return promptLabel
		}
		return i18n.T("sidebar.agent.newChat")
	}
	if promptLabel != "" {
		return promptLabel + " · " + title
	}
	return title
}

func chatHistoryMetadata(th harness.ThreadSummary) string {
	date := mygoi18n.FormatDate(i18n.Locale(), threadEffectiveTimestamp(th).Local(), mygoi18n.DateOptions{Skeleton: "yMd"})
	return chatHistorySource(th) + " · " + date
}

func chatHistorySource(th harness.ThreadSummary) string {
	origin := th.Origin
	if IsVideoHistoryOrigin(origin, th.MediaKey) {
		if origin.Title != "" {
			return origin.Title
		}
		location := strings.ReplaceAll(th.MediaKey, "\\", "/")
		local := strings.HasPrefix(location, "/") || (len(location) > 2 && location[1:3] == ":/")
		if local {
			if name := path.Base(location); name != "." && name != "/" {
				return name
			}
		}
		return i18n.T("sidebar.agent.history.unknownVideo")
	}
	page := i18n.T("sidebar.agent.history.unknownPage")
	switch origin.Page {
	case "home":
		page = i18n.T("welcome.nav.home")
	case "library":
		page = i18n.T("welcome.nav.allMedia")
	case "movies":
		page = i18n.T("welcome.nav.movies")
	case "series":
		page = i18n.T("welcome.nav.series")
	case "videos":
		page = i18n.T("welcome.nav.videos")
	case "detail":
		page = i18n.T("welcome.detail.title")
	case "me":
		page = i18n.T("welcome.nav.me")
	case "recents":
		page = i18n.T("welcome.nav.recents")
	case "favorites":
		page = i18n.T("welcome.nav.favorites")
	case "downloads":
		page = i18n.T("welcome.nav.downloads")
	case "sources", "source-browser":
		page = i18n.T("welcome.group.sources")
	case "settings":
		page = strings.TrimRight(i18n.T("welcome.footer.settings"), "…")
	case "ai-settings":
		page = i18n.T("settings.ai.title")
	case "about":
		page = i18n.T("welcome.footer.about")
	case "studio":
		page = i18n.T("review.mode.studio")
	case "plugin":
		page = i18n.T("sidebar.plugins")
	}
	if origin.Title != "" {
		return origin.Title + " · " + page
	}
	return page
}

func IsVideoHistoryOrigin(origin harness.ThreadOrigin, mediaKey string) bool {
	return origin.Page == "player" || (origin.Page == "" && mediaKey != "" && mediaKey != HomeChatScope)
}

func historyOriginMenuLabel(th harness.ThreadSummary) string {
	if IsVideoHistoryOrigin(th.Origin, th.MediaKey) {
		if th.MediaKey != "" {
			return i18n.T("sidebar.agent.history.openVideo")
		}
		return ""
	}
	switch th.Origin.Page {
	case "":
		return ""
	case "detail", "source-browser", "plugin":
		if th.Origin.Target == "" {
			return ""
		}
	}
	return i18n.T("sidebar.agent.history.openPage")
}

func (a *Workspace) isThreadRunningTracked(threadID string) bool {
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

type historyActions struct {
	rename, remove func(harness.ThreadSummary)
}

func (a *Workspace) historyDialogs() historyActions {
	pendingRename := ui.NewSignalFunc[*harness.ThreadSummary](nil, nil)
	renameOpen := ui.NewSignal(false)
	renameDraft := ui.NewSignal("")
	pendingDelete := ui.NewSignalFunc[*harness.ThreadSummary](nil, nil)
	deleteOpen := ui.NewSignal(false)
	sidebarColors := a.studioColors

	ui.Watch(renameOpen.Get, func(open, _ bool) {
		if !open {
			pendingRename.Set(nil)
		}
	})
	ui.Watch(deleteOpen.Get, func(open, _ bool) {
		if !open {
			pendingDelete.Set(nil)
		}
	})

	openRenameDialog := func(th harness.ThreadSummary) {
		cp := th
		renameDraft.Set(strings.TrimSpace(cp.Title))
		pendingRename.Set(&cp)
		renameOpen.Set(true)
	}
	openDeleteDialog := func(th harness.ThreadSummary) {
		cp := th
		pendingDelete.Set(&cp)
		deleteOpen.Set(true)
	}

	commitRename := func() {
		target := pendingRename.Peek()
		if target == nil {
			return
		}
		nextTitle := strings.TrimSpace(renameDraft.Peek())
		if nextTitle == "" {
			return
		}
		renameOpen.Set(false)
		pendingRename.Set(nil)
		if svc := a.service(); svc != nil {
			if err := svc.RenameThread(context.Background(), target.ID, nextTitle); err == nil {
				a.updateThreadTitle(target.ID, nextTitle)
			}
		}
	}

	commitDelete := func() {
		target := pendingDelete.Peek()
		if target == nil {
			return
		}
		deleteOpen.Set(false)
		pendingDelete.Set(nil)
		if svc := a.service(); svc != nil {
			_ = svc.DeleteThread(context.Background(), target.ID)
		}
	}

	// Centered Rename Conversation Modal Dialog (unified studio.ModalDialog on ui.DialogBase).
	studio.ModalDialog(renameOpen, sidebarColors, studio.DialogOptions{
		Label:         "Rename Conversation Dialog",
		BackdropLabel: "Rename Conversation Backdrop",
		Title:         i18n.T("sidebar.agent.history.renameTitle"),
		Subtitle:      i18n.T("sidebar.agent.history.renameDesc"),
		ShowClose:     true,
		Width:         360,
		Body: func() {
			inp := studio.TextInput(renameDraft, sidebarColors).
				MaxLength(160).
				Placeholder(i18n.T("sidebar.agent.history.renamePlaceholder")).
				OnSubmit(commitRename)
			inp.Label("Rename thread input")
			inp.Style(s.Width(s.Fill))
		},
		Footer: func() {
			studio.Button(i18n.T("sidebar.agent.cancel"), studio.ButtonSecondary, sidebarColors, func() {
				renameOpen.Set(false)
			})
			studio.Button(i18n.T("sidebar.agent.history.saveRename"), studio.ButtonPrimary, sidebarColors, commitRename).
				Disabled(func() bool { return strings.TrimSpace(renameDraft.Get()) == "" })
		},
	})

	// Centered Delete Confirm Modal Dialog (unified studio.ConfirmDialog on ui.DialogBase).
	studio.ConfirmDialog(deleteOpen, sidebarColors, studio.ConfirmDialogOptions{
		Label:         "Delete Conversation Dialog",
		BackdropLabel: "Delete Conversation Backdrop",
		Title:         i18n.T("sidebar.agent.history.deleteTitle"),
		Description:   i18n.T("sidebar.agent.history.deleteDesc"),
		ShowClose:     true,
		Width:         360,
		CancelText:    i18n.T("sidebar.agent.cancel"),
		ConfirmText:   i18n.T("sidebar.agent.history.delete"),
		ConfirmLabel:  i18n.T("sidebar.agent.history.confirmDelete"),
		Danger:        true,
		OnCancel:      func() { deleteOpen.Set(false) },
		OnConfirm:     commitDelete,
	})
	return historyActions{rename: openRenameDialog, remove: openDeleteDialog}
}

func (a *Workspace) renderHistoryThreadRow(
	th harness.ThreadSummary,
	actions historyActions,
) {
	tk := a.palette()
	displayTitle := agentHistoryDisplayTitle(th)

	ui.Row().
		Label("History item "+displayTitle).
		ContextMenu(func(m *ui.Menu) {
			if open, label := a.host.OpenHistoryOrigin, historyOriginMenuLabel(th); open != nil && label != "" {
				m.Item(label).OnClick(func() {
					a.historyOpen.Set(false)
					if err := open(th.Origin, th.MediaKey); err != nil {
						a.setComposerError(err.Error(), false)
					}
				})
				m.Separator()
			}
			if th.FreeChat {
				m.Item(i18n.T("sidebar.agent.history.rename")).OnClick(func() { actions.rename(th) })
			}
			m.Item(i18n.T("sidebar.agent.history.delete")).Danger().OnClick(func() { actions.remove(th) })
		}).
		Style(
			s.Width(s.Fill),
			s.Radius(10), s.Height(chatHistoryRowHeight), s.Padding(0, 10),
			s.Gap(4),
			s.Align(s.Center),
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				cur := a.palette()
				if a.activeThreadID.Get() == th.ID {
					return s.Background(cur.Tint(0.09))
				}
				return s.Of(
					s.Background(s.Transparent),
					s.Hover(s.Background(cur.HoverBg)),
				)
			}),
		).
		Children(func() {
			btn := ui.ButtonBase().
				Label("Open history "+displayTitle).
				Tooltip(chatHistoryMetadata(th)).
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.Justify(s.Start),
					s.Align(s.Center),
					s.Background(s.Transparent),
					s.Cursor(s.CursorPointer),
				).
				OnClick(func() {
					a.historyOpen.Set(false)
					a.OpenChat(th.ID)
				})
			btn.Style(s.Height(s.Fill)).Children(func() {
				ui.Column().Style(s.MinWidth(0), s.Grow(1), s.Align(s.Stretch)).Children(func() {
					ui.Text(displayTitle).Style(chatHistoryTitleText, s.TextAlign(s.Start),
						s.TextColor(tk.TextPrimary), s.Ellipsis("…"))
					ui.Text(chatHistoryMetadata(th)).Style(chatHistoryMetaText, s.TextColor(tk.TextSecondary), s.Ellipsis("…"))
				})
			})

			// Running indicator dot (8x8) right next to title when running.
			ui.Show(func() bool { return a.isThreadRunningTracked(th.ID) }, func() {
				ui.Box().
					Label("History running "+th.ID).
					Style(
						s.Width(8),
						s.Height(8),
						s.Radius(4),
						s.NoShrink(true),
						s.Background(tk.Accent),
					)
			})
		})
}
