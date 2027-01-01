package sidebar

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

// The tab strip and switcher share order, labels and navigation. Only the
// switcher includes unpinned skills and groups all plugin entries together.
func (c *Controller) sidebarTabs(menu, showPlugins, showMarkers bool) []chrome.Tab {
	tabs := make([]chrome.Tab, 0, 12)
	builtin := func(tab beeui.SidebarTab, label string) chrome.Tab {
		return chrome.Tab{
			Key: string(tab), Label: label,
			Select: func() { c.Show(tab) },
		}
	}
	dockedAgentTab := func(tab chrome.Tab) chrome.Tab {
		selectTab := tab.Select
		tab.Select = func() {
			if ui.Untrack(c.floatingAgent.Visible) {
				c.floatingAgent.Hide(ui.Rect{}, false, false)
			}
			selectTab()
		}
		return tab
	}
	enabled := c.workspace.Configured()
	tabs = append(tabs, builtin(beeui.SidebarTranscript, i18n.T("sidebar.transcript")))
	if enabled {
		tabs = append(tabs, dockedAgentTab(c.workspace.OverviewTab()))
	}
	tabs = append(tabs, builtin(beeui.SidebarPlaylist, i18n.T("sidebar.playlist")))
	if enabled {
		for _, tab := range c.workspace.Tabs(menu) {
			tabs = append(tabs, dockedAgentTab(tab))
		}
	}

	pluginTabs := c.resolveTopLevelPluginTabsTracked()
	for i, mut := range pluginTabs {
		key := mut.PluginID + ":" + mut.ID
		title := mut.Surface.Title
		if title == "" {
			title = mut.ID
		}
		tab := chrome.Tab{
			Key: "plugin:" + key, Label: title,
			DividerBefore: i == 0, Badge: mut.Surface.Badge,
			Select: func() { c.ShowPluginTab(key) },
		}
		if !menu {
			if closable, _ := mut.Surface.Meta["closable"].(bool); closable {
				tab.Close = func() { c.closePluginTab(key) }
			}
			if color, ok := pluginTabStatus(mut.Surface.Meta["statusDot"]); ok {
				tab.Status = func() (s.Color, bool) { return color, true }
			}
		}
		tabs = append(tabs, tab)
	}
	if showMarkers {
		tabs = append(tabs, chrome.Tab{
			Key: reviewMarkersTabKey, Label: reviewMarkersTabLabel(),
			DividerBefore: len(pluginTabs) == 0, Select: c.ShowReviewMarkersTab,
		})
	}
	if showPlugins {
		tab := builtin(beeui.SidebarPlugins, i18n.T("sidebar.plugins"))
		tab.DividerBefore = !menu || (len(pluginTabs) == 0 && !showMarkers)
		tabs = append(tabs, tab)
	}
	return tabs
}

func pluginTabStatus(value any) (s.Color, bool) {
	if raw, ok := value.(string); ok && raw != "" {
		if color, err := s.ParseHex(raw); err == nil {
			return color, true
		}
		return chrome.Cinema.Accent, true
	}
	show, _ := value.(bool)
	return chrome.Cinema.Accent, show
}

// renderTopTabBar renders VidBee's video-detail underline tab bar flush at the top
// of the sidebar: unified text tabs for the core group (Transcript, Overview, Playlist)
// followed by skill/chat/plugin tabs with a crisp 2px bottom accent underline flush
// with the hairline border.
func (c *Controller) renderTopTabBar(titleBar ui.Reader[ui.TitleBar], panelWidth ui.Reader[float32], isOverlay ui.Reader[bool]) {
	tk := chrome.Cinema
	belowHeader := c.belowHeader.Load()
	bar := ui.Row().
		Label("Sidebar Tab Bar")
	if belowHeader {
		bar.Style(
			s.Width(s.Fill),
			s.Height(chrome.TabBarHeight),
			s.NoShrink(true),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(tk.Hairline),
			s.Align(s.Stretch),
		)
	} else {
		bar.DragWindow().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(tk.Hairline),
			s.Align(s.Stretch),
			s.Dynamic(func() s.Attr {
				tb := titleBar.Get()
				h := max(chrome.TabBarHeight, tb.Height)
				return s.Of(
					s.Height(h),
					s.Padding(0, max(float32(0), tb.Right), 0, 0),
				)
			}),
		)
	}
	bar.Children(func() {
		hasPluginsTab := ui.NewMemo(func() bool {
			_ = c.webViewRev.Get()
			return len(c.sidebarPluginsSorted()) > 0 || c.trailingGroup.Get() == GroupPlugins
		})
		hasReviewMarkersTab := ui.NewMemo(c.hasReviewMarkersTabTracked)
		toolbarInset := ui.NewMemo(func() float32 { return c.workspace.ToolbarInset(panelWidth.Get()) })
		ctx := ui.Current()
		tabEls := make(map[string]ui.Element, 12)
		tabLabelEls := make(map[string]ui.Element, 12)

		underlineLeft := ui.NewAnimated(0, vidbeeTabUnderlineAnim)
		underlineEnd := ui.NewAnimated(0, vidbeeTabUnderlineAnim)
		placed := false
		targetLeft := float32(-1)
		targetEnd := float32(-1)
		pendingSync := false
		pendingAnimate := false
		var cancelSyncTimer func()
		ui.OnCleanup(func() {
			if cancelSyncTimer != nil {
				cancelSyncTimer()
				cancelSyncTimer = nil
			}
		})

		scrollState := ui.NewScrollState()
		var scrollEl ui.Element
		var tabsTrackEl ui.Element

		abs32 := func(v float32) float32 {
			if v < 0 {
				return -v
			}
			return v
		}

		syncUnderline := func(animate bool) bool {
			if !tabsTrackEl.Valid() {
				return false
			}
			active := ui.Untrack(c.currentActiveTabKeyTracked)
			el, ok := tabLabelEls[active]
			if !ok || !el.Valid() {
				return false
			}
			trackRect := tabsTrackEl.Bounds()
			tabRect := el.Bounds()
			if trackRect.W <= 0 || tabRect.W <= 0 || tabRect.X < trackRect.X-1 {
				return false
			}
			nextLeft := max(float32(0), tabRect.X-trackRect.X)
			nextEnd := nextLeft + tabRect.W
			if placed && abs32(nextLeft-targetLeft) < 0.5 && abs32(nextEnd-targetEnd) < 0.5 {
				return true
			}
			targetLeft = nextLeft
			targetEnd = nextEnd
			shouldAnimate := animate && placed && !c.disableAnimations.Peek()
			placed = true
			if shouldAnimate {
				underlineLeft.Animate(nextLeft, vidbeeTabUnderlineAnim)
				underlineEnd.Animate(nextEnd, vidbeeTabUnderlineAnim)
			} else {
				underlineLeft.Jump(nextLeft)
				underlineEnd.Jump(nextEnd)
			}
			return true
		}

		scrollTabIntoView := func(key string) {
			if !scrollEl.Valid() || !tabsTrackEl.Valid() {
				return
			}
			el, ok := tabEls[key]
			if !ok || !el.Valid() {
				return
			}
			viewRect := scrollEl.Bounds()
			tabRect := el.Bounds()
			if viewRect.W <= 0 || tabRect.W <= 0 {
				return
			}
			rightReserve := toolbarInset.Peek()
			leftPad := max(float32(0), sidebarContentInset(panelWidth.Peek())-sidebarTabItemPadX)
			visibleLeft := viewRect.X + leftPad
			visibleRight := viewRect.X + viewRect.W - rightReserve
			if visibleRight <= visibleLeft {
				visibleRight = viewRect.X + viewRect.W
			}
			curX := ui.Untrack(scrollState.X)
			maxX := ui.Untrack(scrollState.MaxX)
			var nextX float32
			needScroll := false
			if tabRect.X < visibleLeft {
				nextX = max(float32(0), curX-(visibleLeft-tabRect.X))
				needScroll = true
			} else if tabRect.X+tabRect.W > visibleRight {
				nextX = min(maxX, curX+(tabRect.X+tabRect.W-visibleRight))
				needScroll = true
			}
			if needScroll {
				if c.disableAnimations.Peek() {
					scrollState.ScrollTo(nextX, 0)
				} else {
					scrollState.ScrollTo(nextX, 0, vidbeeTabUnderlineAnim)
				}
			}
		}

		var scheduleDeferredSyncAttempt func(animate bool, delay time.Duration, retriesLeft int)
		scheduleDeferredSyncAttempt = func(animate bool, delay time.Duration, retriesLeft int) {
			pendingSync = true
			if animate {
				pendingAnimate = true
			}
			if cancelSyncTimer != nil {
				cancelSyncTimer()
			}
			cancelSyncTimer = ctx.After(delay, func() {
				cancelSyncTimer = nil
				if !pendingSync {
					return
				}
				anim := pendingAnimate
				pendingSync = false
				pendingAnimate = false
				if syncUnderline(anim) {
					scrollTabIntoView(ui.Untrack(c.currentActiveTabKeyTracked))
					return
				}
				if retriesLeft > 0 {
					scheduleDeferredSyncAttempt(anim, 16*time.Millisecond, retriesLeft-1)
				}
			})
		}
		scheduleDeferredSync := func(animate bool) {
			scheduleDeferredSyncAttempt(animate, time.Millisecond, 4)
		}

		// Relative wrapper housing the horizontal scroll viewport and absolute right utility bar.
		ui.Box().
			Style(
				s.Position(s.Relative),
				s.Grow(1),
				s.MinWidth(0),
				s.Height(s.Fill),
				s.Overflow(s.Clip),
			).
			Children(func() {
				// Outer horizontal scroll viewport (separate from inner content track so underline is scroll-invariant).
				scrollEl = ui.Row().
					Label("Sidebar Tab Scroll").
					TrackScroll(scrollState).
					Scrollbars(false).
					Style(
						s.Width(s.Fill),
						s.Height(s.Fill),
						s.Overflow(s.ScrollX),
						s.Align(s.Stretch),
					)

				scrollEl.Children(func() {
					// Inner non-shrinking content track owning all tab items AND the sliding underline.
					tabsTrackEl = ui.Row().
						Label("Sidebar Tab Track").
						Style(
							s.Position(s.Relative),
							s.Height(s.Fill),
							s.NoShrink(true),
							s.Align(s.Stretch),
							s.Dynamic(func() s.Attr {
								leftPad := max(float32(0), sidebarContentInset(panelWidth.Get())-sidebarTabItemPadX)
								if inset := toolbarInset.Get(); inset > 0 {
									return s.Padding(0, inset, 0, leftPad)
								}
								return s.Padding(0, 8, 0, leftPad)
							}),
						)

					// Snap underline on initial layout and on track/sidebar resize (always Jump, never Animate).
					trackSize := tabsTrackEl.Size()
					ui.Watch(trackSize.Get, func(_, _ ui.Size) {
						if pendingSync {
							anim := pendingAnimate
							pendingSync = false
							pendingAnimate = false
							if cancelSyncTimer != nil {
								cancelSyncTimer()
								cancelSyncTimer = nil
							}
							if syncUnderline(anim) {
								scrollTabIntoView(ui.Untrack(c.currentActiveTabKeyTracked))
							}
							return
						}
						syncUnderline(false)
					})
					scrollSize := scrollEl.Size()
					ui.Watch(scrollSize.Get, func(_, _ ui.Size) {
						syncUnderline(false)
					})

					// Glide underline smoothly over 200ms cubic-bezier(0.77, 0, 0.175, 1) when switching tabs.
					activeTab := ui.NewMemo(c.currentActiveTabKeyTracked)
					ui.Watch(activeTab.Get, func(cur, prev string) {
						if cur == prev {
							return
						}
						if !placed && tabsTrackEl.Valid() {
							if prevEl, ok := tabLabelEls[prev]; ok && prevEl.Valid() {
								tr, pb := tabsTrackEl.Bounds(), prevEl.Bounds()
								if tr.W > 0 && pb.W > 0 && pb.X >= tr.X-1 {
									pLeft := max(float32(0), pb.X-tr.X)
									pEnd := pLeft + pb.W
									targetLeft = pLeft
									targetEnd = pEnd
									underlineLeft.Jump(pLeft)
									underlineEnd.Jump(pEnd)
									placed = true
								}
							}
						}
						if syncUnderline(true) {
							pendingSync = false
							pendingAnimate = false
							scrollTabIntoView(cur)
							return
						}
						scheduleDeferredSync(true)
					})

					tabsTrackEl.Children(func() {
						ui.Dynamic(func() {
							clear(tabEls)
							clear(tabLabelEls)
							for _, item := range c.sidebarTabs(false, hasPluginsTab.Get(), hasReviewMarkersTab.Get()) {
								tabEl, labelEl := c.renderUnderlineTabItem(item)
								tabEls[item.Key] = tabEl
								tabLabelEls[item.Key] = labelEl
							}
							// Re-sync underline cleanly after dynamic rebuild without registering per-tab watchers.
							if placed && !pendingSync {
								scheduleDeferredSync(false)
							}
						})

						// Single continuous 2px bottom underline bar inside tabsTrackEl (scroll-invariant VidBee TabUnderline).
						underlineEl := ui.Box().
							Label("Sidebar Tab Underline").
							PassThrough(true).
							Style(
								s.Position(s.Absolute),
								s.Left(0),
								s.Right(0),
								s.Bottom(0),
								s.Height(2),
							)
						underlineEl.Draw(func(p *ui.Painter, r ui.Rect) {
							left := ui.Untrack(underlineLeft.Get)
							end := ui.Untrack(underlineEnd.Get)
							if !placed && end-left <= 0.5 {
								active := ui.Untrack(c.currentActiveTabKeyTracked)
								if el, ok := tabLabelEls[active]; ok && el.Valid() && tabsTrackEl.Valid() {
									tr, tb := tabsTrackEl.Bounds(), el.Bounds()
									if tr.W > 0 && tb.W > 0 && tb.X >= tr.X-1 {
										left = max(float32(0), tb.X-tr.X)
										end = left + tb.W
									}
								}
							}
							if left < 0 {
								left = 0
							}
							if w := end - left; w > 0.5 {
								p.Fill(ui.Rect{X: r.X + left, Y: r.Y, W: w, H: r.H}, tk.Accent, 0)
							}
						})
						ui.Effect(func() {
							_ = underlineLeft.Get()
							_ = underlineEnd.Get()
							underlineEl.Repaint()
						})
					})
				})

				ui.Show(c.workspace.Configured, func() {
					c.workspace.RenderToolbar(panelWidth, c.currentActiveTabKeyTracked, func() []chrome.Tab {
						return c.sidebarTabs(true, hasPluginsTab.Get(), hasReviewMarkersTab.Get())
					})
				})
			})

		// Clean overlay close button shown on narrow mobile widths (< 480 DIP) where the
		// drawer covers the viewport and the left protruding collapse handle is hidden.
		ui.Show(func() bool {
			return isOverlay != nil && isOverlay.Get()
		}, func() {
			ui.ButtonBase().
				Label(i18n.T("sidebar.close")).
				Tooltip(i18n.T("sidebar.close")).
				Style(
					s.Width(36),
					s.Height(s.Fill),
					s.NoShrink(true),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.BorderWidth(0, 0, 0, 1),
					s.BorderColor(tk.Hairline),
					s.Background(tk.PanelBg),
					s.TextColor(tk.TextSecondary),
					s.Cursor(s.CursorPointer),
					ui.Animate(chrome.ControlPress),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08)), s.TextColor(tk.TextPrimary)),
				).
				OnClick(func() {
					c.HideAll()
				}).
				Children(func() {
					ui.Icon(chrome.Icon("x")).Style(s.Width(15), s.Height(15), s.NoShrink(true))
				})
		})
	})
}

func (c *Controller) renderUnderlineTabItem(t chrome.Tab) (ui.Element, ui.Element) {
	tk := chrome.Cinema
	label := t.Label
	if t.DividerBefore {
		ui.Box().
			Style(
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Margin(0, 6),
				s.NoShrink(true),
			).
			Children(func() {
				ui.Box().Style(
					s.Width(1),
					s.Height(14),
					s.Background(tk.Border),
				)
			})
	}

	hasClose := t.Close != nil
	btnSizeAttr := s.Padding(0, sidebarTabItemPadX)
	if hasClose {
		if t.Status != nil {
			btnSizeAttr = s.Padding(0, 32, 0, sidebarTabItemPadX)
		} else {
			btnSizeAttr = s.Padding(0, 26, 0, sidebarTabItemPadX)
		}
	}

	var labelEl ui.Element
	tabEl := ui.Box().
		Style(
			s.Position(s.Relative),
			s.Height(s.Fill),
			s.NoShrink(true),
			s.Align(s.Stretch),
		).
		Children(func() {
			ui.ButtonBase().
				Label(label).
				Tooltip(label).
				Style(
					s.Height(s.Fill),
					btnSizeAttr,
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Background(s.Transparent),
					s.Cursor(s.CursorPointer),
					ui.Animate(tabLabelTransition),
					s.Dynamic(func() s.Attr {
						if c.currentActiveTabKeyTracked() == t.Key {
							return s.TextColor(tk.TextPrimary)
						}
						return s.Of(
							s.TextColor(tk.TextSecondary),
							s.Hover(s.TextColor(tk.TextPrimary)),
						)
					}),
				).
				OnClick(t.Select).
				Children(func() {
					ui.Row().
						Style(
							s.Position(s.Relative),
							s.Align(s.Center),
							s.Gap(6),
						).
						Children(func() {
							labelEl = ui.Text(label).Style(
								s.MaxWidth(160),
								s.FontSize(13.5),
								s.FontWeight(s.Medium),
								s.SingleLine(true),
								s.MaxLines(1),
								s.Ellipsis("…"),
							)
							if t.Badge != "" {
								ui.Box().Style(
									s.Padding(1, 5),
									s.Radius(999),
									s.NoShrink(true),
									s.Background(tk.Accent.Alpha(0.20)),
								).Children(func() {
									ui.Text(t.Badge).Style(
										s.FontSize(10),
										s.FontWeight(s.Semibold),
										s.TextColor(tk.TextPrimary),
										s.NoWrap(true),
									)
								})
							}
							t.RenderStatus(true)
						})
				})
			if hasClose {
				ui.Box().
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(0),
						s.Bottom(0),
						s.Right(2),
						s.Align(s.Center),
						s.Justify(s.Center),
					).
					Children(func() {
						ui.ButtonBase().
							Label("Close "+label).
							Tooltip(i18n.Tf("sidebar.closeNamed", map[string]any{"name": label})).
							Style(
								s.Width(20),
								s.Height(20),
								s.Radius(4),
								s.NoShrink(true),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Background(s.Transparent),
								s.TextColor(tk.TextSecondary),
								s.Cursor(s.CursorPointer),
								s.Hover(s.Background(s.RGBA(255, 255, 255, 0.10)), s.TextColor(tk.TextPrimary)),
							).
							OnClick(t.Close).
							Children(func() {
								ui.Icon(chrome.Icon("x")).Style(s.Width(12), s.Height(12))
							})
					})
			}
		})
	return tabEl, labelEl
}
