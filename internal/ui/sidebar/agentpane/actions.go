package agentpane

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// renderReplyActions renders VidBee's reply action bar beneath completed &
// revealed assistant replies: Share Card, Copy (with 1.5s checkmark feedback),
// More (⋯) popover (Rerun, Export Markdown, Export Print HTML/PDF), and Branch
// Switcher (< 1/N >).
func (a *Workspace) renderReplyActions(th harness.Thread, msg harness.Message, run *harness.Run) {
	versions, idx := harness.SiblingVersions(&th, msg.ID)
	ids := make([]string, len(versions))
	for i := range versions {
		ids[i] = versions[i].ID
	}
	a.renderReplyActionBar(th, msg, run, ids, idx, func() harness.Thread { return th })
}
func (a *Workspace) renderReplyActionBar(th harness.Thread, msg harness.Message, run *harness.Run, siblings []string, siblingIdx int, snapshot func() harness.Thread) {
	tk := a.palette()
	ctx := ui.Current()

	copied := ui.NewSignal(false)
	var cancelCopied func()
	ui.OnCleanup(func() {
		if cancelCopied != nil {
			cancelCopied()
		}
	})

	moreOpen := ui.NewSignal(a.replyMoreMsgID.Peek() == msg.ID)
	ui.Watch(func() bool {
		return a.replyMoreMsgID.Get() == msg.ID
	}, func(open, _ bool) {
		if moreOpen.Peek() != open {
			moreOpen.Set(open)
		}
	})
	ui.Watch(moreOpen.Get, func(open, prev bool) {
		if open == prev {
			return
		}
		if !open && a.replyMoreMsgID.Peek() == msg.ID {
			a.replyMoreMsgID.Set("")
		} else if open && a.replyMoreMsgID.Peek() != msg.ID {
			a.replyMoreMsgID.Set(msg.ID)
		}
	})

	actionIconBtn := func(label, iconName string, onClick func()) ui.Element {
		btn := ui.ButtonBase().
			Label(label).
			Tooltip(label).
			Style(
				s.Width(26),
				s.Height(26),
				s.Radius(6),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Background(s.Transparent),
				s.TextColor(tk.TextSecondary),
				s.Cursor(s.CursorPointer),
				ui.Animate(chrome.ControlPress),
				s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
				s.Pressed(s.Scale(0.94)),
			)
		if onClick != nil {
			btn.OnClick(onClick)
		}
		return btn.Children(func() {
			ui.Icon(chrome.Icon(iconName)).Style(s.Width(13.5), s.Height(13.5))
		})
	}

	ui.Column().
		Label("Agent Reply Actions").
		Style(s.Width(s.Fill), s.Gap(4)).
		Children(func() {
			ui.Row().
				Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4), s.Padding(2, 0)).
				Children(func() {
					// Share Card PNG dialog button
					actionIconBtn(i18n.T("sidebar.agent.actions.shareCard"), "share", func() {
						a.closeAllOverlays()
						a.shareRequest = a.replyShareRequest(snapshot(), msg, run)
						a.shareDialogOpen.Set(true)
					}).Tooltip(i18n.T("sidebar.agent.share.title"))

					// Copy Markdown button with 1.5s checkmark feedback
					ui.ButtonBase().
						Label(i18n.T("sidebar.agent.actions.copy")).
						Tooltip(i18n.T("sidebar.agent.actions.copy")).
						Style(
							s.Width(26),
							s.Height(26),
							s.Radius(6),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(s.Transparent),
							s.Cursor(s.CursorPointer),
							ui.Animate(chrome.ControlPress),
							s.Hover(s.Background(tk.HoverBg)),
							s.Dynamic(func() s.Attr {
								if copied.Get() {
									return s.TextColor(s.Hex("#10B981"))
								}
								return s.TextColor(tk.TextSecondary)
							}),
						).
						OnClick(func() {
							chrome.CopyText(ctx, replyPlainText(msg, run))
							copied.Set(true)
							if cancelCopied != nil {
								cancelCopied()
							}
							cancelCopied = ctx.After(1500*time.Millisecond, func() {
								copied.Set(false)
							})
						}).
						Children(func() {
							ui.Icon(func() *ui.SVG {
								if copied.Get() {
									return chrome.Icon("check")
								}
								return chrome.Icon("copy")
							}).Style(s.Width(13.5), s.Height(13.5))
						})

					// More (⋯) floating menu backed by studio.AttachMenu (ui.MenuBase)
					moreBtn := actionIconBtn(i18n.T("sidebar.agent.actions.more"), "more-horizontal", nil)
					a.attachReplyMoreMenu(moreBtn, th, msg, run, moreOpen)

					// Branch Switcher (< 1/N >) when len(siblings) > 1
					if len(siblings) > 1 && siblingIdx >= 0 {
						ui.Row().
							Label("Branch Switcher").
							Style(s.Align(s.Center), s.Gap(2), s.Margin(0, 0, 0, 6)).
							Children(func() {
								prevDisabled := siblingIdx <= 0
								nextDisabled := siblingIdx >= len(siblings)-1
								ui.ButtonBase().
									Label(i18n.T("sidebar.agent.branch.previous")).
									Disabled(prevDisabled).
									Style(
										s.Width(22),
										s.Height(22),
										s.Radius(5),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Background(s.Transparent),
										s.TextColor(tk.TextSecondary),
										s.Cursor(s.CursorPointer),
										s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
										s.Disabled(s.Opacity(0.35)),
									).
									OnClick(func() {
										if siblingIdx > 0 {
											a.switchBranch(siblings[siblingIdx-1])
										}
									}).
									Children(func() {
										ui.Icon(chrome.Icon("chevron-left")).Style(s.Width(12), s.Height(12))
									})

								ui.Text(fmt.Sprintf("%d/%d", siblingIdx+1, len(siblings))).Style(
									s.FontSize(11.5),
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.TextColor(tk.TextSecondary),
									s.Padding(0, 3),
									s.NoWrap(true),
								)

								ui.ButtonBase().
									Label(i18n.T("sidebar.agent.branch.next")).
									Disabled(nextDisabled).
									Style(
										s.Width(22),
										s.Height(22),
										s.Radius(5),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Background(s.Transparent),
										s.TextColor(tk.TextSecondary),
										s.Cursor(s.CursorPointer),
										s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
										s.Disabled(s.Opacity(0.35)),
									).
									OnClick(func() {
										if siblingIdx+1 < len(siblings) {
											a.switchBranch(siblings[siblingIdx+1])
										}
									}).
									Children(func() {
										ui.Icon(chrome.Icon("chevron-right")).Style(s.Width(12), s.Height(12))
									})
							})
					}
				})
		})
}

func (a *Workspace) attachReplyMoreMenu(
	trigger ui.Element,
	th harness.Thread,
	msg harness.Message,
	run *harness.Run,
	moreOpen *ui.Signal[bool],
) {
	tk := a.palette()
	title, sourceURL, thinkingLabel := a.replyExportMeta(th, msg, run)
	studio.AttachMenu(trigger, moreOpen, "Reply More Menu", 210, a.studioColors, func(m *studio.MenuBuilder) {
		a.menuPanel(m.Panel, ui.SideTop)
		addItem := func(label, iconName string, onClick func()) {
			m.Item(label, false, onClick, func() {
				ui.Icon(chrome.Icon(iconName)).Style(s.Width(14), s.Height(14), s.TextColor(tk.TextSecondary), s.NoShrink(true))
				ui.Text(label).Role(ui.RoleNone).Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(13),
					s.FontWeight(s.Medium),
					s.TextAlign(s.Start),
					s.SingleLine(true),
					s.MaxLines(1),
					s.Ellipsis("…"),
				)
			})
		}
		addItem(i18n.T("sidebar.agent.actions.rerun"), "rotate-cw", func() {
			a.rerunMessage(msg.ID)
		})
		addItem(i18n.T("sidebar.agent.actions.exportMarkdown"), "download", func() {
			md := agent.FormatMarkdownExport(title, sourceURL, thinkingLabel, replyPlainText(msg, run))
			a.saveBytesToFile(sanitizeExportFilename(title)+".md", []byte(md))
		})
		addItem(i18n.T("sidebar.agent.actions.exportPrintHTML"), "export", func() {
			htmlDoc := agent.BuildPrintHTML(title, sourceURL, thinkingLabel, replyPlainText(msg, run), true)
			a.saveBytesToFile(sanitizeExportFilename(title)+".html", []byte(htmlDoc))
		})
	}, ui.Placement{
		Side:           ui.SideTop,
		Align:          s.Start,
		Offset:         6,
		EdgeMargin:     8,
		SwallowOutside: true,
	})
}

func (a *Workspace) replyExportMeta(th harness.Thread, msg harness.Message, run *harness.Run) (title, sourceURL, thinkingLabel string) {
	sn := a.host.Snapshot().Peek()
	title = strings.TrimSpace(sn.Title)
	if title == "" {
		title = strings.TrimSpace(th.Title)
	}
	if title == "" {
		title = "BeePlayer"
	}
	sourceURL = sn.CurrentURL
	if msg.ThinkingMs > 0 {
		thinkingLabel = i18n.Tf("sidebar.agent.activity.thoughtFor", map[string]any{
			"duration": fmt.Sprintf("%.1fs", float64(msg.ThinkingMs)/1000.0),
		})
	} else if run != nil && run.ModelRef != "" {
		thinkingLabel = run.ModelRef
	}
	return title, sourceURL, thinkingLabel
}

func sanitizeExportFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "beeplayer-export"
	}
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-", "*", "", "?", "", "\"", "", "<", "", ">", "", "|", "")
	clean := strings.TrimSpace(replacer.Replace(name))
	if clean == "" {
		return "beeplayer-export"
	}
	return clean
}

func (a *Workspace) saveBytesToFile(suggestedName string, data []byte) {
	a.mu.RLock()
	fn := a.saveFileFn
	a.mu.RUnlock()
	if fn != nil {
		_, _ = fn(suggestedName, data)
		return
	}
	if !mygo.App.IsReady() {
		return
	}
	title := i18n.T("sidebar.agent.export.saveTitle")
	go func() { _, _ = saveExport(title, suggestedName, data) }()
}

func saveExport(title, suggestedName string, data []byte) (string, error) {
	path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Title: title, DefaultPath: suggestedName})
	if err != nil || strings.TrimSpace(path) == "" {
		return "", err
	}
	return path, os.WriteFile(path, data, 0o600)
}

func (a *Workspace) saveArtifact(art agent.ArtifactRef) {
	if strings.TrimSpace(art.FilePath) == "" {
		return
	}
	data, err := os.ReadFile(art.FilePath)
	if err != nil {
		return
	}
	name := art.Name
	if name == "" {
		name = filepath.Base(art.FilePath)
	}
	a.saveBytesToFile(name, data)
}
