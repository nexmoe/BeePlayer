package agentpane

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

const toolbarFadeWidth float32 = 24

func toolbarButtonWidth(width float32) float32 {
	if width > 0 && width < 390 {
		return 32
	}
	return 36
}

// ToolbarInset reserves the skill switcher and its fade in the scrollable tab strip.
func (a *Workspace) ToolbarInset(width float32) float32 {
	if !a.Configured() {
		return 0
	}
	return toolbarFadeWidth + toolbarButtonWidth(width)
}

func toolbarButton(panelWidth ui.Reader[float32], label, iconName string, activeFn func() bool, onClick func()) ui.Element {
	tk := chrome.Cinema
	return ui.ButtonBase().
		Label(label).
		Tooltip(label).
		Style(
			s.Height(s.Fill),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			ui.Animate(chrome.ControlPress),
			s.Dynamic(func() s.Attr {
				btnW := toolbarButtonWidth(panelWidth.Get())
				if activeFn != nil && activeFn() {
					return s.Of(
						s.Width(btnW),
						s.Background(s.RGBA(255, 255, 255, 0.08)),
						s.TextColor(tk.TextPrimary),
					)
				}
				return s.Of(
					s.Width(btnW),
					s.Background(s.Transparent),
					s.TextColor(tk.TextSecondary),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08)), s.TextColor(tk.TextPrimary)),
				)
			}),
		).
		OnClick(onClick).
		Children(func() {
			ui.Icon(chrome.Icon(iconName)).Style(s.Width(16), s.Height(16), s.NoShrink(true))
		})
}

// RenderToolbar anchors the skills and tabs switcher to the right of the tab strip.
func (a *Workspace) RenderToolbar(panelWidth ui.Reader[float32], activeTab func() string, menuTabs func() []chrome.Tab) {
	tk := chrome.Cinema
	ctx := ui.Current()

	var (
		closeTimerCancel func()
		triggerHovered   bool
		panelHovered     bool
		openedByHover    bool
	)
	cancelCloseTimer := func() {
		if closeTimerCancel != nil {
			closeTimerCancel()
			closeTimerCancel = nil
		}
	}
	scheduleCloseTimer := func() {
		cancelCloseTimer()
		closeTimerCancel = ctx.After(160*time.Millisecond, func() {
			closeTimerCancel = nil
			if !triggerHovered && !panelHovered && a.skillMenuOpen.Peek() {
				a.skillMenuOpen.Set(false)
			}
		})
	}
	ui.OnCleanup(cancelCloseTimer)

	ui.Row().
		Label("Agent Tab Utility Bar").
		Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Bottom(0),
			s.Right(0),
			s.Height(s.Fill),
			s.Align(s.Stretch),
		).
		Children(func() {
			// 24px soft left fade gradient (pl-6 bg-gradient-to-l from-40% from-background to-transparent).
			ui.Box().
				PassThrough(true).
				Style(
					s.Width(toolbarFadeWidth),
					s.Height(s.Fill),
					s.NoShrink(true),
				).
				Draw(func(p *ui.Painter, r ui.Rect) {
					const steps = 10
					sw := r.W / float32(steps)
					for i := 0; i < steps; i++ {
						alpha := float32(i+1) / float32(steps)
						p.Fill(ui.Rect{
							X: r.X + float32(i)*sw,
							Y: r.Y,
							W: sw + 0.5,
							H: r.H,
						}, tk.PanelBg.Alpha(alpha), 0)
					}
				})

			ui.Row().
				Style(
					s.Height(s.Fill),
					s.NoShrink(true),
					s.Align(s.Stretch),
					s.Background(tk.PanelBg),
				).
				Children(func() {
					// ▾ Workspace Tabs / Skills Dropdown (shared 160ms hover-leave timer + click toggle)
					switcherBtn := toolbarButton(panelWidth, i18n.T("sidebar.agent.skillSwitcher"), "chevron-down", a.skillMenuOpen.Get, func() {
						cancelCloseTimer()
						if openedByHover && a.skillMenuOpen.Peek() {
							openedByHover = false
							return
						}
						openedByHover = false
						a.toggleSkillMenu()
					})
					switcherBtn.OnHover(func(inside bool) {
						triggerHovered = inside
						if inside {
							cancelCloseTimer()
							if !a.skillMenuOpen.Peek() {
								openedByHover = true
								a.openSkillMenu()
							}
							return
						}
						openedByHover = false
						if a.skillMenuOpen.Peek() {
							scheduleCloseTimer()
						}
					})

					ui.PopoverBase(switcherBtn, a.skillMenuOpen, func(panel ui.Element) {
						ui.OnCleanup(func() {
							panelHovered = false
							openedByHover = false
							cancelCloseTimer()
						})

						a.menuPanel(panel, ui.SideBottom).
							Label("Agent Skill Switcher Menu").
							Style(
								s.MaxHeight(320),
								s.Padding(6),
								s.Overflow(s.Clip),
								s.Dynamic(func() s.Attr {
									w := min(float32(256), max(float32(180), panelWidth.Get()-16))
									return s.Width(w)
								}),
							).
							OnHover(func(inside bool) {
								panelHovered = inside
								if inside {
									openedByHover = false
									cancelCloseTimer()
									return
								}
								if a.skillMenuOpen.Peek() {
									scheduleCloseTimer()
								}
							}).
							OnKey(func(ev ui.KeyEvent) bool {
								switch ev.Key {
								case ui.KeyEscape:
									cancelCloseTimer()
									a.skillMenuOpen.Set(false)
									return true
								case ui.KeySpace, ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown:
									return true
								}
								return false
							}).
							Children(func() {
								ui.ScrollView().
									Style(s.Width(s.Fill), s.MaxHeight(306)).
									Children(func() {
										ui.Column().
											Style(s.Width(s.Fill), s.Gap(2)).
											Children(func() {
												ui.Dynamic(func() {
													activeKey := activeTab()
													for _, row := range menuTabs() {
														renderSwitcherRow(row, row.Key == activeKey, func() {
															cancelCloseTimer()
															openedByHover = false
															a.skillMenuOpen.Set(false)
															row.Select()
														})
													}
												})
											})
									})
							})
					}, ui.Placement{
						Side:           ui.SideBottom,
						Align:          s.End,
						Offset:         4,
						EdgeMargin:     8,
						SwallowOutside: true,
					})
				})
		})
}

func renderSwitcherRow(row chrome.Tab, isActive bool, selectRow func()) {
	tk := chrome.Cinema
	if row.DividerBefore {
		ui.Box().Style(
			s.Width(s.Fill),
			s.Height(1),
			s.Margin(4, 6),
			s.Background(tk.Hairline),
		)
	}

	ui.ButtonBase().
		Label(row.Label).
		Style(
			s.Width(s.Fill),
			s.Height(32),
			s.Padding(0, 10),
			s.Gap(8),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Radius(6),
			s.Background(s.Transparent),
			s.TextColor(tk.TextPrimary),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08))),
		).
		OnClick(selectRow).
		Children(func() {
			ui.Text(row.Label).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(13.5),
				s.TextAlign(s.Start),
				s.SingleLine(true),
				s.MaxLines(1),
				s.Ellipsis("…"),
			)
			row.RenderStatus(false)
			if isActive {
				ui.Icon(chrome.Icon("check")).Style(
					s.Width(14),
					s.Height(14),
					s.TextColor(tk.TextPrimary),
					s.NoShrink(true),
				)
			}
		})
}
