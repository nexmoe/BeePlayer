package sidebar

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// renderAgentReplyActions renders VidBee's reply action bar beneath completed &
// revealed assistant replies: Copy (with 1.5s checkmark feedback), Share Card,
// More (⋯) popover (Rerun, Export Markdown, Export Print HTML/PDF), and Branch
// Switcher (< 1/N >).
func (c *Controller) renderAgentReplyActions(th harness.Thread, msg harness.Message, run *harness.Run) {
	tk := cinemaSidebarTokens
	a := c.agentShell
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

	siblings, siblingIdx := harness.SiblingVersions(&th, msg.ID)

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
				s.TextColor(tk.textSecondary),
				s.Cursor(s.CursorPointer),
				ui.Animate(controlPressTransition),
				s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
				s.Pressed(s.Scale(0.94)),
			)
		if onClick != nil {
			btn.OnClick(onClick)
		}
		return btn.Children(func() {
			ui.Icon(sbIcon(iconName)).Style(s.Width(13.5), s.Height(13.5))
		})
	}

	ui.Column().
		Label("Agent Reply Actions").
		Style(s.Width(s.Fill), s.Gap(4)).
		Children(func() {
			ui.Row().
				Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4), s.Padding(2, 0)).
				Children(func() {
					// Copy Markdown button with 1.5s checkmark feedback
					ui.ButtonBase().
						Label(agentT("sidebar.agent.actions.copy", "Copy")).
						Tooltip(agentT("sidebar.agent.actions.copy", "Copy")).
						Style(
							s.Width(26),
							s.Height(26),
							s.Radius(6),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(s.Transparent),
							s.Cursor(s.CursorPointer),
							ui.Animate(controlPressTransition),
							s.Hover(s.Background(tk.hoverBg)),
							s.Dynamic(func() s.Attr {
								if copied.Get() {
									return s.TextColor(s.Hex("#10B981"))
								}
								return s.TextColor(tk.textSecondary)
							}),
						).
						OnClick(func() {
							copyTextToClipboard(ctx, msg.Text)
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
									return sbIcon("check")
								}
								return sbIcon("copy")
							}).Style(s.Width(13.5), s.Height(13.5))
						})

					// Share Card PNG dialog button
					actionIconBtn(agentT("sidebar.agent.actions.shareCard", "Share card"), "share", func() {
						a.closeAllOverlays()
						a.shareDialogMsg.Set(msg)
						a.shareDialogOpen.Set(true)
					})

					// More (⋯) floating menu backed by studio.AttachMenu (ui.MenuBase)
					moreBtn := actionIconBtn(agentT("sidebar.agent.actions.more", "More actions"), "more-horizontal", nil)
					c.attachReplyMoreMenu(moreBtn, th, msg, run, moreOpen)

					// Branch Switcher (< 1/N >) when len(siblings) > 1
					if len(siblings) > 1 && siblingIdx >= 0 {
						ui.Row().
							Label("Branch Switcher").
							Style(s.Align(s.Center), s.Gap(2), s.Margin(0, 0, 0, 6)).
							Children(func() {
								prevDisabled := siblingIdx <= 0
								nextDisabled := siblingIdx >= len(siblings)-1
								ui.ButtonBase().
									Label(agentT("sidebar.agent.branch.previous", "Previous version")).
									Disabled(prevDisabled).
									Style(
										s.Width(22),
										s.Height(22),
										s.Radius(5),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Background(s.Transparent),
										s.TextColor(tk.textSecondary),
										s.Cursor(s.CursorPointer),
										s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
										s.Disabled(s.Opacity(0.35)),
									).
									OnClick(func() {
										if siblingIdx > 0 {
											a.switchBranch(siblings[siblingIdx-1].ID)
										}
									}).
									Children(func() {
										ui.Icon(sbIcon("chevron-left")).Style(s.Width(12), s.Height(12))
									})

								ui.Text(fmt.Sprintf("%d/%d", siblingIdx+1, len(siblings))).Style(
									s.FontSize(11.5),
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.TextColor(tk.textSecondary),
									s.Padding(0, 3),
									s.NoWrap(true),
								)

								ui.ButtonBase().
									Label(agentT("sidebar.agent.branch.next", "Next version")).
									Disabled(nextDisabled).
									Style(
										s.Width(22),
										s.Height(22),
										s.Radius(5),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Background(s.Transparent),
										s.TextColor(tk.textSecondary),
										s.Cursor(s.CursorPointer),
										s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
										s.Disabled(s.Opacity(0.35)),
									).
									OnClick(func() {
										if siblingIdx+1 < len(siblings) {
											a.switchBranch(siblings[siblingIdx+1].ID)
										}
									}).
									Children(func() {
										ui.Icon(sbIcon("chevron-right")).Style(s.Width(12), s.Height(12))
									})
							})
					}
				})
		})
}

func (c *Controller) attachReplyMoreMenu(
	trigger ui.Element,
	th harness.Thread,
	msg harness.Message,
	run *harness.Run,
	moreOpen *ui.Signal[bool],
) {
	tk := cinemaSidebarTokens
	a := c.agentShell
	title, sourceURL, thinkingLabel := c.replyExportMeta(th, msg, run)
	darkStudioColors := func() studio.Colors { return studio.DarkColors }

	studio.AttachMenu(trigger, moreOpen, "Reply More Menu", 210, darkStudioColors, func(m *studio.MenuBuilder) {
		addItem := func(label, iconName string, onClick func()) {
			m.Item(label, false, onClick, func() {
				ui.Icon(sbIcon(iconName)).Style(s.Width(14), s.Height(14), s.TextColor(tk.textSecondary), s.NoShrink(true))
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
		addItem(agentT("sidebar.agent.actions.rerun", "Rerun"), "rotate-cw", func() {
			a.rerunMessage(msg.ID)
		})
		addItem(agentT("sidebar.agent.actions.exportMarkdown", "Export Markdown"), "download", func() {
			md := agent.FormatMarkdownExport(title, sourceURL, thinkingLabel, msg.Text)
			a.saveBytesToFile(sanitizeExportFilename(title)+".md", []byte(md))
		})
		addItem(agentT("sidebar.agent.actions.exportPrintHTML", "Export Print HTML / PDF"), "export", func() {
			htmlDoc := agent.BuildPrintHTML(title, sourceURL, thinkingLabel, msg.Text, true)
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

func (c *Controller) replyExportMeta(th harness.Thread, msg harness.Message, run *harness.Run) (title, sourceURL, thinkingLabel string) {
	sn := c.snap.Peek()
	title = strings.TrimSpace(sn.Title)
	if title == "" {
		title = strings.TrimSpace(th.Title)
	}
	if title == "" {
		title = "BeePlayer"
	}
	sourceURL = sn.CurrentURL
	if msg.ThinkingMs > 0 {
		thinkingLabel = agentTf("sidebar.agent.activity.thoughtFor", "Thought for {duration}", map[string]any{
			"duration": fmt.Sprintf("%.1fs", float64(msg.ThinkingMs)/1000.0),
		})
	} else if run != nil && run.ModelRef != "" {
		thinkingLabel = run.ModelRef
	}
	return title, sourceURL, thinkingLabel
}

// renderAgentShareCardDialog renders the dark Share Card PNG preview dialog
// backed by studio.ModalDialog (ui.DialogBase) with Save PNG & Copy Image pills.
func (c *Controller) renderAgentShareCardDialog(panelWidth ui.Reader[float32]) {
	a := c.agentShell
	ctx := ui.Current()
	sidebarColors := func() studio.Colors { return studio.DarkColors }

	pngBytesSig := ui.NewSignalFunc[[]byte](nil, nil)
	bmpSig := ui.NewSignal[*ui.Bitmap](nil)
	errSig := ui.NewSignal("")
	copiedImg := ui.NewSignal(false)
	titleSig := ui.NewSignal("BeePlayer")

	var renderSeq uint64
	ui.Watch(a.shareDialogOpen.Get, func(open, prev bool) {
		if !open {
			return
		}
		renderSeq++
		seq := renderSeq
		pngBytesSig.Set(nil)
		bmpSig.Set(nil)
		errSig.Set("")
		copiedImg.Set(false)

		msg := a.shareDialogMsg.Peek()
		title, sourceURL, thinkingLabel := c.replyExportMeta(harness.Thread{Title: c.snap.Peek().Title}, msg, nil)
		titleSig.Set(title)

		go func() {
			raw, err := agent.RenderShareCardPNG(agent.ShareCardRequest{
				Title:         title,
				SourceURL:     sourceURL,
				ThinkingLabel: thinkingLabel,
				MarkdownBody:  msg.Text,
				Dark:          true,
				Width:         900,
			})
			if err != nil {
				c.dispatch(func() {
					if renderSeq == seq {
						errSig.Set(err.Error())
					}
				})
				return
			}
			bmp, decErr := ui.DecodeBitmap(raw)
			c.dispatch(func() {
				if renderSeq != seq {
					return
				}
				pngBytesSig.Set(raw)
				if decErr == nil && bmp != nil {
					bmpSig.Set(bmp)
				}
			})
		}()
	})

	studio.ModalDialog(a.shareDialogOpen, sidebarColors, studio.DialogOptions{
		Label:         "Agent Share Card Dialog",
		BackdropLabel: "Share Card Dialog Backdrop",
		Title:         agentT("sidebar.agent.share.title", "Share Card"),
		ShowClose:     true,
		CloseLabel:    agentT("sidebar.agent.share.close", "Close Share Card"),
		Width:           440,
		MaxHeight:       520,
		ScopeRightWidth: panelWidth,
		ScopeTopInset:   sidebarTabBarHeight,
		ScrollBody:      true,
		Body: func() {
			studio.DialogErrorBanner(errSig.Get, sidebarColors, "")
			ui.Show(func() bool { return errSig.Get() == "" }, func() {
				ui.Show(func() bool { return bmpSig.Get() != nil }, func() {
					ui.Image(func() ui.ImageSource { return bmpSig.Get() }).
						Fit(ui.Contain).
						Style(s.Width(s.Fill), s.MinHeight(200), s.Radius(12))
				}, func() {
					studio.SoftCard("", sidebarColors, s.Of(s.Height(180), s.Align(s.Center), s.Justify(s.Center)), func() {
						ui.Text(agentT("sidebar.agent.share.rendering", "Rendering preview…")).Style(
							s.FontSize(12.5),
							s.Dynamic(func() s.Attr { return s.TextColor(sidebarColors().TextSecondary) }),
						)
					})
				})
			})
		},
		Footer: func() {
			ui.ButtonBase().
				Label(agentT("sidebar.agent.share.copyImage", "Copy Image")).
				Disabled(func() bool { return len(pngBytesSig.Get()) == 0 }).
				Style(
					studio.SecondaryBtnStyle(sidebarColors),
					s.Direction(s.Horizontal),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Gap(6),
				).
				OnClick(func() {
					raw := pngBytesSig.Peek()
					if len(raw) == 0 {
						return
					}
					a.mu.RLock()
					fn := a.copyImageFn
					a.mu.RUnlock()
					if fn != nil {
						_ = fn(raw)
					} else if mygo.App.IsReady() {
						_ = mygo.Clipboard.WriteImage(raw)
					}
					copiedImg.Set(true)
					ctx.After(1500*time.Millisecond, func() { copiedImg.Set(false) })
				}).
				Children(func() {
					ui.Icon(func() *ui.SVG {
						if copiedImg.Get() {
							return sbIcon("check")
						}
						return sbIcon("copy")
					}).Style(s.Width(13), s.Height(13))
					ui.Text(func() string {
						if copiedImg.Get() {
							return agentT("sidebar.agent.table.copied", "Copied")
						}
						return agentT("sidebar.agent.share.copyImage", "Copy Image")
					}).Style(s.FontSize(13), s.FontWeight(s.Medium))
				})

			ui.ButtonBase().
				Label(agentT("sidebar.agent.share.savePNG", "Save PNG")).
				Disabled(func() bool { return len(pngBytesSig.Get()) == 0 }).
				Style(
					studio.PrimaryBtnStyle(sidebarColors),
					s.Direction(s.Horizontal),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Gap(6),
				).
				OnClick(func() {
					raw := pngBytesSig.Peek()
					if len(raw) == 0 {
						return
					}
					a.saveBytesToFile(sanitizeExportFilename(titleSig.Peek())+"-card.png", raw)
				}).
				Children(func() {
					ui.Icon(sbIcon("save")).Style(s.Width(13), s.Height(13))
					ui.Text(agentT("sidebar.agent.share.savePNG", "Save PNG")).Style(s.FontSize(13), s.FontWeight(s.Semibold))
				})
		},
	})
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
