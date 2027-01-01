package agentpane

import (
	"math"
	"slices"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// ChatTitle tracks the active chat, including renames made in history.
func (a *Workspace) ChatTitle() string {
	_ = a.tabsRev.Get()
	id := a.activeThreadID.Get()
	a.mu.RLock()
	defer a.mu.RUnlock()
	if thread := a.threads[id]; thread != nil {
		return agentHistoryDisplayTitle(harness.ThreadSummary{Title: thread.Title, FreeChat: thread.FreeChat, PromptID: thread.PromptID})
	}
	return i18n.T("sidebar.agent.newChat")
}

// glassHeaderButtonStyle keeps each floating header button clean so native
// glass.Glass{Interactive: true} owns the refraction, rim lighting, and press
// response directly, adding only subtle light-mode edge separation over white.
func (a *Workspace) glassHeaderButtonStyle(tk chrome.Palette) s.Attr {
	if tk.Dark {
		return s.Of(
			s.Background(s.Transparent),
			s.BorderWidth(0),
			s.TextColor(tk.TextPrimary),
		)
	}
	return s.Of(
		s.Background(s.Transparent),
		s.BorderWidth(0),
		s.TextColor(tk.TextPrimary),
		s.Shadow(
			s.BoxShadow{Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.08)},
			s.BoxShadow{Y: 2, Blur: 6, Color: s.RGBA(0, 0, 0, 0.06)},
		),
	)
}

func (a *Workspace) windowButton(tvKey, label, icon string, iconSize float32, click func()) {
	if iconSize <= 0 {
		iconSize = 14.5
	}
	btn := ui.ButtonBase().Label(label).Tooltip(label).OnClick(click).
		MaterialFunc(func() ui.Material {
			if a.useLiquidGlass() {
				return glass.Glass{Interactive: true}
			}
			return nil
		}).
		Style(
			s.NoShrink(true),
			s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				tk := a.palette()
				var base s.Attr
				if a.useLiquidGlass() {
					base = s.Of(
						s.Width(34), s.Height(34), s.Radius(17),
						a.glassHeaderButtonStyle(tk),
					)
				} else {
					base = s.Of(
						s.Width(30), s.Height(30), s.Radius(15),
						s.Background(s.Transparent),
						s.TextColor(tk.TextSecondary),
						s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
						s.Pressed(s.Background(tk.MutedBg), s.TextColor(tk.TextPrimary), s.Scale(0.93)),
					)
				}
				if !a.isBigScreen() {
					return base
				}
				ring := s.RGBA(255, 255, 255, 0.90)
				if !tk.Dark {
					ring = tk.Accent
				}
				return s.Of(
					base,
					s.Width(40), s.Height(40), s.Radius(20), s.BorderWidth(2), s.BorderColor(s.Transparent),
					s.Focused(s.Background(tk.Accent.Alpha(0.24)), s.TextColor(tk.TextPrimary), s.BorderColor(ring), s.Scale(1.06)),
				)
			}),
		)
	btn.Children(func() {
		ui.Icon(chrome.Icon(icon)).Style(s.Width(iconSize), s.Height(iconSize))
	})
	if tvKey != "" {
		a.bindTVControl(tvKey, btn, false, click)
	}
}

// RenderChatHeader returns the space between the chat and window controls
// so the host can make it a drag handle without intercepting button presses.
func (a *Workspace) RenderChatHeader(size ui.Reader[ui.Size], expanded ui.Reader[bool], setExpanded func(bool), minimize, dismiss func()) ui.Element {
	var handle ui.Element
	floating := a.host.FloatingHeaderTopInset != nil

	headerRow := ui.Row()
	if floating {
		headerRow.PassThrough(true)
	}
	headerRow.Style(
		s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center),
		s.Dynamic(func() s.Attr {
			pos := s.Attr{}
			if floating {
				pos = s.Of(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.ZIndex(6))
			}
			if a.useLiquidGlass() || floating {
				h := float32(56)
				if a.isBigScreen() {
					h = 62
				}
				return s.Of(pos, s.Height(h), s.Padding(12, chatHeaderHorizontalInset, 4, chatHeaderHorizontalInset), s.BorderWidth(0))
			}
			h := float32(50)
			if a.isBigScreen() {
				h = 56
			}
			return s.Of(pos, s.Height(h), s.Padding(0, 12), s.BorderWidth(0, 0, 1, 0), s.BorderColor(a.palette().Hairline))
		}),
	).Children(func() {
		// Left cluster: history switcher pill + adjacent circular new-chat button.
		leftCluster := ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0))
		if floating {
			leftCluster.PassThrough(true)
		}
		leftCluster.Children(func() {
			label := i18n.T("sidebar.agent.history")
			title := ui.ButtonBase().Label(label).Tooltip(i18n.T("sidebar.agent.chatHistory")).OnClick(a.toggleChatHistory).
				MaterialFunc(func() ui.Material {
					if a.useLiquidGlass() {
						return glass.Glass{Interactive: true}
					}
					return nil
				}).
				Style(
					s.MinWidth(0), s.Gap(5),
					s.Align(s.Center), s.Cursor(s.CursorPointer),
					ui.Animate(studio.RowTransition),
					s.Dynamic(func() s.Attr {
						tk := a.palette()
						maxW := min(300, max(40, size.Get().Width-204))
						var base s.Attr
						if a.useLiquidGlass() {
							base = s.Of(
								s.Height(34), s.Radius(17), s.Padding(0, 11, 0, 12),
								s.MaxWidth(maxW),
								a.glassHeaderButtonStyle(tk),
							)
						} else {
							bg := s.Transparent
							if a.historyOpen.Get() {
								bg = tk.MutedBg
							}
							base = s.Of(
								s.Height(32), s.Radius(16), s.Padding(0, 10, 0, 11),
								s.MaxWidth(maxW),
								s.Background(bg),
								s.Hover(s.Background(tk.HoverBg)),
								s.Pressed(s.Background(tk.MutedBg), s.Scale(0.97)),
							)
						}
						if !a.isBigScreen() {
							return base
						}
						ring := s.RGBA(255, 255, 255, 0.90)
						if !tk.Dark {
							ring = tk.Accent
						}
						return s.Of(base, s.Height(38), s.Radius(19), s.BorderWidth(2), s.BorderColor(s.Transparent),
							s.Focused(s.Background(tk.Accent.Alpha(0.24)), s.BorderColor(ring)))
					}),
				).
				Children(func() {
					ui.Text(a.ChatTitle).Style(s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
						s.FontSize(14), s.FontWeight(s.Semibold),
						s.Dynamic(func() s.Attr { return s.TextColor(a.palette().TextPrimary) }))
					ui.Icon(chrome.Icon("chevron-down")).Style(
						s.Width(13), s.Height(13), s.NoShrink(true),
						ui.Animate(studio.ChevronRotateTransition),
						s.Dynamic(func() s.Attr {
							rot := float32(0)
							if a.historyOpen.Get() {
								rot = 180
							}
							return s.Of(s.TextColor(a.palette().TextSecondary), s.Rotate(rot))
						}),
					)
				})
			a.bindTVControl("header:history", title, false, a.toggleChatHistory)
			a.renderChatHistory(title, size)
			a.windowButton("header:new-chat", i18n.T("sidebar.agent.startChat"), "plus", 15, a.NewChat)
		})

		handle = ui.Box().Label("Agent Window Drag Handle").Style(s.Height(s.Fill), s.Grow(1), s.MinWidth(0))

		// Right cluster: native Liquid Glass / Kubai Studio circular window controls.
		rightCluster := ui.Row().Style(
			s.Align(s.Center), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				if a.useLiquidGlass() {
					return s.Gap(6)
				}
				return s.Gap(2)
			}),
		)
		if floating {
			rightCluster.PassThrough(true)
		}
		rightCluster.Children(func() {
			ui.Show(func() bool { return !a.isBigScreen() }, func() {
				ui.Show(expanded.Get, func() {
					a.windowButton("", i18n.T("window.restore"), "shrink-vertical", 14.5, func() { setExpanded(false) })
				}, func() {
					a.windowButton("", i18n.T("window.maximize"), "expand-vertical", 14.5, func() { setExpanded(true) })
				})
				a.windowButton("", i18n.T("window.minimize"), "minus", 14, minimize)
			})
			a.windowButton("header:close", i18n.T("common.close"), "x", 14.5, dismiss)
		})
	})
	return handle
}

const (
	chatHeaderHorizontalInset = 14
	chatHistoryRowHeight      = 40
	chatHistoryRowGap         = 2
)

var (
	chatHistoryTitleText = s.Of(s.FontSize(14), s.SingleLine(true))
	chatHistoryMetaText  = s.Of(s.FontSize(12), s.FontFeatures("tnum"), s.SingleLine(true))
)

func (a *Workspace) renderChatHistory(anchor ui.Element, size ui.Reader[ui.Size]) {
	actions := a.historyDialogs()
	const edgeMargin = 12
	availableWidth := ui.NewMemo(func() float32 { return max(0, size.Get().Width-2*chatHeaderHorizontalInset) })
	ui.PopoverBase(anchor, a.historyOpen, func(panel ui.Element) {
		ctx := ui.Current()
		threads := ui.NewMemoFunc(func() []harness.ThreadSummary {
			_ = a.historyRev.Get()
			a.mu.RLock()
			defer a.mu.RUnlock()
			return slices.Clone(a.historyThreads)
		}, slices.Equal)
		contentWidth := ui.NewMemo(func() float32 {
			width := float32(256)
			const rowSpacing = 52 // Panel and row padding, scrollbar gutter and running indicator.
			for _, th := range threads.Get() {
				title := ctx.ShapeText(agentHistoryDisplayTitle(th), chatHistoryTitleText, 0)
				meta := ctx.ShapeText(chatHistoryMetadata(th), chatHistoryMetaText, 0)
				width = max(width, max(title.Width, meta.Width)+rowSpacing)
			}
			return float32(math.Ceil(float64(width)))
		})
		a.menuPanel(panel, ui.SideBottom).Label("Agent Chat History").
			Style(
				s.Direction(s.Vertical), s.Padding(6), s.Overflow(s.Clip),
				s.Width(func() float32 { return min(contentWidth.Get(), availableWidth.Get()) }),
			).Children(func() {
			ui.Text(i18n.T("sidebar.agent.chatHistory")).Style(
				s.FontWeight(s.Semibold), s.FontSize(12), s.Padding(6, 10, 6, 10), s.NoShrink(true),
				s.Dynamic(func() s.Attr { return s.TextColor(a.palette().TextSecondary) }),
			)
			ui.Dynamic(func() {
				_ = a.isDark()
				tk := a.palette()
				list := threads.Get()
				if len(list) == 0 {
					ui.Text(i18n.T("sidebar.agent.history.empty")).Style(
						s.FontSize(13), s.Padding(12, 10), s.TextColor(tk.TextSecondary),
					)
					return
				}
				listHeight := float32(len(list)*chatHistoryRowHeight + (len(list)-1)*chatHistoryRowGap)
				ui.List(list, func(th harness.ThreadSummary) string { return th.ID },
					func(th harness.ThreadSummary, _ ui.ListRow) {
						ui.Dynamic(func() { a.renderHistoryThreadRow(th, actions) })
					}).
					RowHeight(chatHistoryRowHeight+chatHistoryRowGap).
					Style(s.Width(s.Fill), s.MinHeight(0), s.Padding(0, 8, 0, 0), s.Height(func() float32 {
						return min(listHeight, 420, max(chatHistoryRowHeight, size.Get().Height-100))
					}))
			})
		})
	}, ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 6, EdgeMargin: edgeMargin})
}
