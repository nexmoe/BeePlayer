package agentpane

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

const (
	// Alma motion parity constants (mp_messages.go, chatview_list.go).
	mpFloatDur     = 450 * time.Millisecond
	mpSheenDur     = 900 * time.Millisecond
	mpSheenDelay   = 100 * time.Millisecond
	mpEntryWindow  = 4000 * time.Millisecond
	mpSheenOpacity = float32(0.55)
	mpThreadDur    = 120 * time.Millisecond
	cvBtnHoverDur  = 200 * time.Millisecond
	cvBtnFadeDur   = 180 * time.Millisecond
)

var (
	mpFloatCurve               = ui.CubicBezier(0.22, 1, 0.36, 1)
	mpCSSEaseOut               = ui.CubicBezier(0, 0, 0.58, 1)
	mpThreadCurve              = ui.CubicBezier(0.25, 0.1, 0.25, 1)
	cvScrollBtnHoverTransition = &ui.Transition{
		Animation: ui.Animation{
			Duration: cvBtnHoverDur,
			Ease:     ui.EaseOut,
		},
		Colors: true,
		Pose:   true,
	}
	cvScrollBtnFadeAnim = ui.Animation{
		Duration:  cvBtnFadeDur,
		Ease:      ui.EaseOut,
		NonMotion: true,
	}
)

// mpFloatIn ports Alma's userMessageFloatIn (mp_messages.go) at linear time
// fraction u ∈ [0, 1]: 0%→70% rises from (y +18, scale .95, opacity 0, shadow
// 0 24 36 .15) to (y -4, scale 1.02, opacity 1, shadow 0 16 24 .10), then
// 70%→100% settles to rest with shadow easing to 0.
func mpFloatIn(u float32) (op, y, sc, shY, shBlur, shA float32) {
	u = min(max(u, 0), 1)
	if u < 0.7 {
		e := mpFloatCurve(u / 0.7)
		return e, 18 + (-4-18)*e, 0.95 + (1.02-0.95)*e, 24 - 8*e, 36 - 12*e, 0.15 - 0.05*e
	}
	e := mpFloatCurve((u - 0.7) / 0.3)
	return 1, -4 * (1 - e), 1.02 - 0.02*e, 16 * (1 - e), 24 * (1 - e), 0.1 * (1 - e)
}

// mpSheen ports Alma's userMessageSheen (mp_messages.go) at linear time
// fraction u ∈ [0, 1]: x as a fraction of the bubble width (-1.2 → +1.4) and
// opacity (0 → .55 at 30% → 0 at 100%) on CSS ease-out.
func mpSheen(u float32) (x, op float32) {
	u = min(max(u, 0), 1)
	x = -1.2 + 2.6*mpCSSEaseOut(u)
	if u < 0.3 {
		return x, mpSheenOpacity * mpCSSEaseOut(u/0.3)
	}
	return x, mpSheenOpacity * (1 - mpCSSEaseOut((u-0.3)/0.7))
}

// The virtual list owns follow mode, including the user's wheel and scrollbar
// input. ScrollToEnd includes rows added by the same send or branch change.
func (a *Workspace) requestScrollToBottom() {
	a.stopActivityScroll()
	if a.chatList != nil {
		a.chatList.ScrollToEnd()
	} else if a.scrollState != nil {
		a.scrollState.ScrollTo(0, math.MaxFloat32)
	}
}

// Like Alma's per-thread ListState, keep the visible row and offset for a
// reader in history. A pinned chat always opens on the current tail, even
// if its last reply grew while the chat was hidden.
func (a *Workspace) trackChat(tid string, list *ui.ListElement[string, string]) {
	pos := a.readingPlaces[tid]
	if pos != nil {
		list.HoldPlace()
	} else {
		pos = ui.NewScrollState()
	}
	a.chatList, a.scrollState = list, pos
	list.TrackScroll(pos)
	a.trackActivityScroll(list)
	ui.OnCleanup(func() {
		if a.chatList == list {
			a.chatList = nil
		}
	})
	ui.Watch(func() bool {
		// Before the first measured frame AtEnd has no value yet.
		return list.AtEnd() || pos.MaxY() == 0
	}, func(end, _ bool) {
		a.stickToBottom.Set(end)
		if end {
			delete(a.readingPlaces, tid)
		} else {
			a.readingPlaces[tid] = pos
		}
	})
}

func (a *Workspace) claimUserEntry(msgID string) bool {
	if a == nil || msgID == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	t, ok := a.userEntryAt[msgID]
	if !ok {
		return false
	}
	delete(a.userEntryAt, msgID)
	return time.Since(t) <= mpEntryWindow
}

// Render mounts the active conversation and its composer in the tab body.
func (a *Workspace) Render(panelWidth ui.Reader[float32]) {
	if a.host.Colors != nil {
		ui.DynamicOn(a.isDark, func(bool) {
			a.renderPane(panelWidth)
		})
		return
	}
	a.renderPane(panelWidth)
}

func (a *Workspace) renderPane(panelWidth ui.Reader[float32]) {
	tk := chrome.WindowPalette(ui.Untrack(a.isDark))

	dockHeight := ui.NewSignal(float32(44))
	svHeight := ui.NewSignal(float32(0))
	// Use the list's actual insets for the live reply height cap as well
	// as the empty states, including a compact or floating composer.
	type insets struct{ top, side, bottom float32 }
	padding := ui.NewMemo(func() insets {
		p := insets{20, 22, max(float32(72), dockHeight.Get()+28)}
		if panelWidth != nil {
			if pw := panelWidth.Get(); pw > 0 && pw < chrome.CompactBreakpoint {
				p.top, p.side = 16, 14
			}
		}
		if inset := a.floatingTopInset(); inset > 0 {
			p.top = inset + 12
		}
		return p
	})
	viewport := ui.NewMemo(func() float32 {
		p := padding.Get()
		return max(0, svHeight.Get()-p.top-p.bottom)
	})

	// Automatically dismiss a missing-subtitle notice as soon as a text subtitle loads.
	subtitleStatus := ui.NewMemo(func() subtitleAvailability {
		return subtitleAvailabilityForTracks(a.host.Snapshot().Get().SubTracks)
	})
	ui.Watch(subtitleStatus.Get, func(status, _ subtitleAvailability) {
		if status == agentSubAvailable && a.composerErrorMissingSub.Peek() {
			a.clearComposerError()
		}
	})

	// Compute stable top-level viewport mode key so sending new messages in the
	// same thread keeps the virtual message list mounted without remaking prior rows.
	modeKeyMemo := ui.NewMemo(func() string {
		_ = a.branchRev.Get()
		_ = a.providersRev.Get()
		tabKey := a.selectedTab().Get()
		tid := a.activeThreadID.Get()
		initErr := a.initErr.Get()
		if initErr != "" {
			return "error:" + initErr
		}

		a.mu.RLock()
		var th harness.Thread
		if ptr := a.threads[tid]; ptr != nil {
			th = *ptr
			th.Messages = slices.Clone(ptr.Messages)
		}
		a.mu.RUnlock()

		branch := harness.SelectedBranchMessages(&th)
		hasProvider := a.hasEnabledProvider()
		scanning := a.scanningCLIs.Get()

		if !hasProvider && len(branch) == 0 {
			if scanning {
				return "scanning"
			}
			return "zero-config"
		}
		if len(branch) == 0 {
			if tabKey == overviewTabKey {
				return "empty:overview"
			}
			if strings.HasPrefix(tabKey, "agent:skill:") {
				return "empty:skill:" + strings.TrimPrefix(tabKey, "agent:skill:")
			}
			return "empty:chat"
		}
		if tabKey == overviewTabKey && !a.streamActive.Get() {
			if latestAssistant, ok := latestAssistantMessage(branch); ok {
				parsed := agent.ParseOverviewMarkdown(latestAssistant.Text)
				if agent.HasOverviewStructure(parsed) {
					return fmt.Sprintf("overview-structured:%s:%s:%d", tid, latestAssistant.ID, a.branchRev.Get())
				}
			}
		}
		return "messages:" + tid
	})

	// Mirrors VidBee AgentConversationLayout: full-height ScrollView with dynamic
	// bottom clearance behind a floating bottom composer dock & jump-to-bottom button.
	ui.Box().
		Label("Agent Workspace Pane").
		OnScroll(func(ev ui.ScrollEvent) bool {
			if ev.DY != 0 || ev.DX != 0 {
				a.stopActivityScroll()
			}
			return false
		}).
		ObserveInput(func(ev ui.InputEvent) {
			if ev.Kind == ui.InputPointerDown {
				a.stopActivityScroll()
			}
			if ev.Kind == ui.InputKeyDown {
				switch ev.Key {
				case ui.KeyF5:
					if ev.Mods == 0 && !ev.Repeat {
						a.retryInterrupted()
					}
				case ui.KeyPageUp, ui.KeyPageDown, ui.KeyHome, ui.KeyEnd:
					a.stopActivityScroll()
				}
			}
		}).
		Style(
			s.Position(s.Relative),
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Overflow(s.Clip),
		).
		Children(func() {
			// Full-height scrollable conversation / overview viewport.
			ui.DynamicOn(modeKeyMemo.Get, func(modeKey string) {
				chat := strings.HasPrefix(modeKey, "messages:")
				var sv ui.Element
				if chat {
					tid := strings.TrimPrefix(modeKey, "messages:")
					list := a.renderMessageBranch(tid, panelWidth, viewport)
					a.trackChat(tid, list)
					sv = list.Element
				} else {
					pos := ui.NewScrollState()
					a.scrollState = pos
					sv = ui.ScrollView().TrackScroll(pos)
					ui.Watch(func() bool { return pos.MaxY()-pos.Y() <= 1 }, func(end, _ bool) {
						a.stickToBottom.Set(end)
					})
				}
				sv.Label("Agent Messages Scroll").
					Style(
						s.Width(s.Fill),
						s.Height(s.Fill),
						s.Dynamic(func() s.Attr {
							p := padding.Get()
							return s.Padding(p.top, p.side, p.bottom, p.side)
						}),
					)
				// List owns its wheel handler and follows its tail until the user scrolls away.
				if !chat {
					sv.Children(func() {
						switch {
						case strings.HasPrefix(modeKey, "error:"):
							a.renderErrorBanner(strings.TrimPrefix(modeKey, "error:"))
						case modeKey == "scanning":
							ui.Dynamic(func() { a.renderScanningCLIsState(viewport) })
						case modeKey == "zero-config":
							ui.Dynamic(func() { a.renderZeroConfigState(viewport) })
						case modeKey == "empty:overview":
							a.renderOverviewEmptyState(viewport)
						case strings.HasPrefix(modeKey, "empty:skill:"):
							a.renderSkillEmptyState(strings.TrimPrefix(modeKey, "empty:skill:"), viewport)
						case modeKey == "empty:chat":
							a.renderChatEmptyState(viewport, subtitleStatus)
						case strings.HasPrefix(modeKey, "overview-structured:"):
							tid := a.activeThreadID.Peek()
							a.mu.RLock()
							var th harness.Thread
							if ptr := a.threads[tid]; ptr != nil {
								th = *ptr
								th.Messages = slices.Clone(ptr.Messages)
							}
							arts := slices.Clone(a.artifacts[tid])
							lastRun := a.latestRuns[tid]
							a.mu.RUnlock()
							branch := harness.SelectedBranchMessages(&th)
							if latestAssistant, ok := latestAssistantMessage(branch); ok {
								parsed := agent.ParseOverviewMarkdown(latestAssistant.Text)
								a.renderOverviewStructuredView(th, latestAssistant, parsed, lastRun, arts, panelWidth)
							}
						}
					})
				}
				svSize := sv.Size()
				ui.Watch(svSize.Get, func(sz, _ ui.Size) {
					if sz.Height > 0 && sz.Height != svHeight.Peek() {
						svHeight.Set(sz.Height)
					}
				})

			})
			// Floating Jump-to-bottom circular button (Alma cvScrollButtonInner):
			// 180ms smooth fade+scale entrance/exit, 200ms hover scale(1.1),
			// and 16px Alma thinking orb while streaming.
			showJump := ui.NewMemo(func() bool {
				return !a.stickToBottom.Get()
			})
			renderJumpButton := func(wrapAttrs ...s.Attr) {
				rowAttrs := []s.Attr{
					s.Position(s.Absolute),
					s.Left(0),
					s.Right(0),
					s.Justify(s.Center),
					s.Dynamic(func() s.Attr {
						return s.Bottom(dockHeight.Get() + 18)
					}),
				}
				rowAttrs = append(rowAttrs, wrapAttrs...)
				ui.Row().
					PassThrough(true).
					Style(rowAttrs...).
					Children(func() {
						btnAttrs := []s.Attr{
							s.Width(32),
							s.Height(32),
							s.Radius(16),
							s.TextColor(tk.TextPrimary),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Origin(0.5, 0.5),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								if !tk.Dark && a.composerLiquidGlass() && a.isMorphing() {
									return s.Of(
										s.Background(s.RGBA(255, 255, 255, 0.86)),
										s.BorderWidth(1),
										s.BorderColor(s.RGBA(0, 0, 0, 0.08)),
										s.Shadow(
											s.BoxShadow{Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.06)},
											s.BoxShadow{Y: 4, Blur: 12, Color: s.RGBA(0, 0, 0, 0.08)},
										),
										s.Hover(s.Scale(1.08)),
									)
								}
								if a.composerLiquidGlass() {
									if tk.Dark {
										return s.Of(
											s.Background(s.Transparent),
											s.BorderWidth(0),
											s.Shadow(s.BoxShadow{Y: 6, Blur: 16, Color: s.RGBA(0, 0, 0, 0.28)}),
											s.Hover(s.Scale(1.08)),
										)
									}
									return s.Of(
										s.Background(s.Transparent),
										s.BorderWidth(0),
										s.Shadow(
											s.BoxShadow{Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.08)},
											s.BoxShadow{Y: 4, Blur: 12, Color: s.RGBA(0, 0, 0, 0.08)},
										),
										s.Hover(s.Scale(1.08)),
									)
								}
								return s.Of(
									s.Background(tk.RaisedBg.Alpha(0.94)),
									s.BorderWidth(1),
									s.BorderColor(tk.Border),
									s.Shadow(s.BoxShadow{Y: 6, Blur: 16, Color: tk.PopupShadowColor()}),
									s.Hover(s.Background(tk.ComposerBg), s.Scale(1.1)),
								)
							}),
						}
						if !a.host.DisableAnimations.Peek() {
							btnAttrs = append(btnAttrs, ui.Animate(cvScrollBtnHoverTransition))
						}
						ui.ButtonBase().
							Label(i18n.T("sidebar.agent.jumpBottom")).
							Tooltip(i18n.T("sidebar.agent.jumpBottom")).
							MaterialFunc(func() ui.Material {
								if a.composerLiquidGlass() && (tk.Dark || !a.isMorphing()) {
									return glass.Glass{Style: glass.Regular, Interactive: true}
								}
								return nil
							}).
							Style(btnAttrs...).
							OnClick(func() {
								a.requestScrollToBottom()
							}).
							Children(func() {
								ui.Show(a.streamActive.Get, func() {
									renderAlmaLoadingOrb(almaOrbThinking, 16, tk.Dark, a.host.DisableAnimations.Peek())
								}, func() {
									ui.Icon(chrome.Icon("arrow-down")).Style(s.Width(15), s.Height(15))
								})
							})
					})
			}

			if a.host.DisableAnimations.Peek() {
				ui.Show(showJump.Get, func() {
					renderJumpButton()
				})
			} else {
				initShow := ui.Untrack(showJump.Get)
				initVal := float32(0)
				if initShow {
					initVal = 1
				}
				jumpMounted := ui.NewSignal(initShow)
				jumpProg := ui.NewAnimated(initVal, cvScrollBtnFadeAnim)
				ui.Watch(showJump.Get, func(vis, _ bool) {
					if vis {
						jumpMounted.Set(true)
						jumpProg.Animate(1, cvScrollBtnFadeAnim)
					} else {
						jumpProg.Animate(0, cvScrollBtnFadeAnim)
					}
				})
				ui.Watch(jumpProg.Settled, func(settled, _ bool) {
					if settled && !ui.Untrack(showJump.Get) && jumpProg.Peek() <= 0.005 {
						jumpMounted.Set(false)
					}
				})
				ui.Show(jumpMounted.Get, func() {
					renderJumpButton(
						ui.LiveOpacity(jumpProg),
						ui.LivePose(func() s.Transform {
							v := jumpProg.Get()
							return s.Transform{
								Y:       6 * (1 - v),
								Scale:   0.85 + 0.15*v,
								OriginX: s.Frac(0.5),
								OriginY: s.Frac(0.5),
							}
						}),
					)
				})
			}

			// Floating composer dock anchored at inset-x-3 bottom-3 (12px; 8px on narrow panels).
			dockEl := ui.Column().
				Label("Agent Composer Dock").
				Style(
					s.Position(s.Absolute),
					s.Gap(8),
					s.Dynamic(func() s.Attr {
						inset := float32(12)
						if panelWidth != nil {
							if pw := panelWidth.Get(); pw > 0 && pw < chrome.CompactBreakpoint {
								inset = 8
							}
						}
						return s.Of(s.Left(inset), s.Right(inset), s.Bottom(inset))
					}),
				)
			dockEl.Children(func() {
				a.renderRetryStatus(tk)
				a.renderGenerationFailure(tk)
				// Local composer validation (e.g. missing subtitles) stays separate.
				ui.Show(func() bool { return a.composerError.Get() != "" }, func() {
					ui.Row().
						Label("Agent Composer Error Banner").
						Style(
							s.Width(s.Fill),
							s.NoShrink(true),
							s.Padding(7, 12),
							s.Radius(12),
							s.Gap(8),
							s.Align(s.Center),
							s.Background(tk.PopupBg),
							s.BorderWidth(1),
							s.BorderColor(tk.Danger.Alpha(0.35)),
						).
						Children(func() {
							ui.Text(func() string { return a.composerError.Get() }).Style(
								s.Grow(1),
								s.FontSize(12),
								s.TextColor(tk.Danger),
							)
							ui.Show(func() bool {
								return a.composerErrorMissingSub.Get() && a.host.LoadSubtitles != nil
							}, func() {
								a.renderLoadSubtitleButton(tk)
							})
							ui.ButtonBase().
								Label(i18n.T("sidebar.agent.dismissError")).
								Style(
									s.Width(20),
									s.Height(20),
									s.Radius(4),
									s.NoShrink(true),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.TextColor(tk.TextSecondary),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(tk.HoverBg)),
								).
								OnClick(func() { a.clearComposerError() }).
								Children(func() {
									ui.Icon(chrome.Icon("x")).Style(s.Width(12), s.Height(12))
								})
						})
				})

				// VidBee Floating Chat Composer.
				a.renderChatComposer(panelWidth)
			})

			dockSize := dockEl.Size()
			ui.Watch(dockSize.Get, func(sz, _ ui.Size) {
				if sz.Height > 0 && sz.Height != dockHeight.Peek() {
					dockHeight.Set(sz.Height)
				}
			})
		})
}

func latestAssistantMessage(branch []harness.Message) (harness.Message, bool) {
	for i := len(branch) - 1; i >= 0; i-- {
		if branch[i].Role == "assistant" {
			return branch[i], true
		}
	}
	return harness.Message{}, false
}

func (a *Workspace) renderErrorBanner(msg string) {
	tk := a.palette()
	ui.Column().
		Style(s.Width(s.Fill), s.Padding(24, 16), s.Gap(10), s.Align(s.Center)).
		Children(func() {
			ui.Icon(chrome.Icon("circle-x")).Style(s.Width(28), s.Height(28), s.TextColor(tk.Danger))
			ui.Text(i18n.T("sidebar.agent.initError")).Style(
				s.FontSize(14),
				s.FontWeight(s.Semibold),
				s.TextColor(tk.TextPrimary),
			)
			ui.Text(msg).Style(
				s.FontSize(12.5),
				s.TextColor(tk.TextSecondary),
				s.TextAlign(s.Center),
			)
		})
}

func (a *Workspace) renderScanningCLIsState(minH ui.Reader[float32]) {
	tk := a.palette()
	ui.Column().
		Label("Agent Auto Discovering CLIs").
		Style(
			s.Width(s.Fill),
			s.Padding(32, 20),
			s.Gap(12),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				if minH != nil {
					if mh := minH.Get(); mh > 0 {
						return s.MinHeight(mh)
					}
				}
				return s.Of()
			}),
		).
		Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
				renderAlmaLoadingOrb(almaOrbThinking, 16, tk.Dark, a.host.DisableAnimations.Peek())
				ui.Text(i18n.T("sidebar.agent.detectingCLIs")).Style(
					s.FontSize(13.5),
					s.FontWeight(s.Medium),
					s.TextColor(tk.TextSecondary),
				)
			})
		})
}

func (a *Workspace) emptyStateColors() emptystate.Colors {
	tk := a.palette()
	return emptystate.Colors{Title: tk.TextPrimary, Description: tk.TextSecondary, Light: !tk.Dark}
}

func (a *Workspace) renderZeroConfigState(minH ui.Reader[float32]) {
	settingsLabel := i18n.T("sidebar.agent.openAISettings")
	description := i18n.T("sidebar.agent.zeroConfigDesc")
	if a.host.ChatScope != "" {
		description = i18n.T("sidebar.agent.chatSetupDesc")
	}

	scale := float32(0)
	if a.isBigScreen() {
		scale = 1.4
	} else if svc := a.service(); svc != nil && !svc.SupportsLocalCLIs() {
		scale = 1.3
	}

	var actions []emptystate.Action
	if a.host.OpenSettings != nil {
		actions = []emptystate.Action{{Label: settingsLabel, Primary: true, OnClick: a.host.OpenSettings}}
	}

	var bindAction func(btn ui.Element, label string, activate func())
	if a.host.BindTVControl != nil {
		bindAction = func(btn ui.Element, _ string, activate func()) {
			btn.Style(s.Dynamic(func() s.Attr {
				if !a.isBigScreen() {
					return s.Attr{}
				}
				tk := a.palette()
				ring := s.RGBA(255, 255, 255, 0.90)
				if !tk.Dark {
					ring = tk.Accent
				}
				return s.Of(
					s.BorderWidth(2),
					s.Focused(
						s.BorderColor(ring),
						s.Scale(1.04),
						s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, 0.45)}),
					),
				)
			}))
			a.bindTVControl("empty:settings", btn, true, activate)
		}
	}

	emptystate.Render(emptystate.Config{
		Colors:      a.emptyStateColors,
		Label:       "Agent Zero Config Empty State",
		Title:       i18n.T("sidebar.agent.zeroConfigTitle"),
		Description: description,
		BindAction:  bindAction,
		Actions:     actions,
		MinHeight:   minH,
		Scale:       scale,
	})
}

func (a *Workspace) renderSkillEmptyState(skillName string, minH ui.Reader[float32]) {
	label := skillDisplayLabel(skillName)
	desc := ""
	a.mu.RLock()
	for _, sk := range a.allSkills {
		if sk.Name == skillName {
			desc = sk.Description
			break
		}
	}
	a.mu.RUnlock()

	runLabel := i18n.Tf("sidebar.agent.runSkill", map[string]any{"skill": label})

	emptystate.Render(emptystate.Config{
		Colors:      a.emptyStateColors,
		Label:       "Agent Skill Empty State",
		Title:       label,
		Description: desc,
		Actions: []emptystate.Action{
			{
				Label:   runLabel,
				Primary: true,
				OnClick: func() {
					a.sendPrompt("$" + skillName)
				},
			},
		},
		MinHeight: minH,
	})
}

func (a *Workspace) renderChatEmptyState(minH ui.Reader[float32], subtitleStatus ui.Reader[subtitleAvailability]) {
	showSubtitleStatus := ui.NewMemo(a.showVideoSubtitleStatus)
	greeting := ui.NewMemoFunc(func() EmptyGreeting {
		if a.host.EmptyGreeting != nil && a.threadMatchesMedia(a.activeThreadID.Get()) {
			return a.host.EmptyGreeting()
		}
		return EmptyGreeting{}
	}, func(a, b EmptyGreeting) bool {
		return a.Title == b.Title && a.Description == b.Description && slices.Equal(a.Starters, b.Starters)
	})
	ui.Dynamic(func() {
		title, description := i18n.T("sidebar.agent.chatEmptyTitle"), i18n.T("sidebar.agent.chatEmptyDesc")
		matchesMedia := a.threadMatchesMedia(a.activeThreadID.Get())
		if a.host.ChatScope != "" {
			title, description = i18n.T("sidebar.agent.generalChatTitle"), i18n.T("sidebar.agent.generalChatDesc")
		} else if !matchesMedia {
			title, description = i18n.T("sidebar.agent.generalChatTitle"), ""
		}
		g := greeting.Get()
		if g.Title != "" {
			title = g.Title
		}
		if g.Description != "" {
			description = g.Description
		}
		showStatus := showSubtitleStatus.Get()
		var status subtitleAvailability
		var actions []emptystate.Action
		findSubtitleLabel := i18n.T("sidebar.agent.videoSubtitles.find")
		if showStatus {
			status = subtitleStatus.Get()
			if status != agentSubAvailable {
				description = i18n.T("sidebar.agent.videoSubtitles.guidance")
				canSearch := a.host.ShowOnlineSubtitleResults != nil
				if canSearch {
					description = i18n.T("sidebar.agent.videoSubtitles.searchGuidance")
					actions = append(actions, emptystate.Action{
						Label: findSubtitleLabel, Primary: true,
						OnClick: func() { a.sendPrompt(i18n.T("sidebar.agent.videoSubtitles.findPrompt")) },
					})
				}
				if a.host.LoadSubtitles != nil {
					actions = append(actions, emptystate.Action{
						Label: i18n.T("sidebar.agent.loadSubtitle"), Primary: !canSearch, OnClick: a.host.LoadSubtitles,
					})
				}
			}
		}
		starters := g.Starters
		tv := a.isBigScreen()
		scale := float32(0)
		if tv {
			scale = 1.12
		}
		var renderStarters func()
		if len(starters) > 0 {
			useGlass := func() bool {
				return a.useLiquidGlass() && (a.isDark() || !a.isMorphing())
			}
			renderStarters = func() {
				ui.Row().
					Label("Agent Starter Prompts").
					Style(
						s.Width(s.Fill),
						s.MaxWidth(460),
						s.Margin(4, 0, 0, 0),
						s.Gap(8),
						s.Wrap(true),
						s.Align(s.Center),
						s.Justify(s.Center),
					).
					Children(func() {
						for idx, prompt := range starters {
							p := prompt
							fontSize := float32(12.5)
							padV, padH := float32(7), float32(12)
							if tv {
								fontSize = 14.5
								padV, padH = 10, 16
							}
							action := func() { a.sendPrompt(p) }
							chip := ui.ButtonBase().
								FocusRing(false).
								Label(p).
								OnClick(action).
								MaterialFunc(func() ui.Material {
									if useGlass() {
										return glass.Glass{Interactive: true}
									}
									return nil
								}).
								Style(
									s.Padding(padV, padH),
									s.Radius(999),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Gap(6),
									s.Cursor(s.CursorPointer),
									ui.Animate(chrome.ControlPress),
									s.Dynamic(func() s.Attr {
										pal := a.palette()
										var base s.Attr
										if useGlass() {
											base = s.Of(a.glassHeaderButtonStyle(pal), s.BorderWidth(1), s.BorderColor(s.Transparent))
										} else {
											base = s.Of(
												s.Background(pal.Tint(0.06)),
												s.BorderWidth(1), s.BorderColor(pal.Tint(0.12)),
												s.TextColor(pal.TextPrimary),
												s.Hover(s.Background(pal.Tint(0.12)), s.BorderColor(pal.Tint(0.24))),
												s.Pressed(s.Scale(0.97)),
											)
										}
										if !a.isBigScreen() {
											return base
										}
										ring := s.RGBA(255, 255, 255, 0.90)
										if !pal.Dark {
											ring = pal.Accent
										}
										return s.Of(
											base,
											s.Focused(
												s.Background(pal.Accent.Alpha(0.22)),
												s.BorderWidth(2),
												s.BorderColor(ring),
												s.Scale(1.04),
												s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, 0.42)}),
											),
										)
									}),
								).
								Children(func() {
									ui.Text(p).Style(
										s.FontSize(fontSize),
										s.FontWeight(s.Medium),
										s.SingleLine(true),
										s.Ellipsis("…"),
									)
								})
							a.bindTVControl(fmt.Sprintf("starter:%d", idx), chip, len(actions) == 0 && idx == 0, action)
						}
					})
			}
		}
		emptystate.Render(emptystate.Config{
			Colors:      a.emptyStateColors,
			Label:       "Agent Chat Empty State",
			Title:       title,
			Description: description,
			Actions:     actions,
			MinHeight:   minH,
			Scale:       scale,
			BindAction: func(btn ui.Element, label string, activate func()) {
				key := "subtitle:load"
				if label == findSubtitleLabel {
					key = "subtitle:find"
				}
				a.bindTVControl(key, btn, actions[0].Label == label, activate)
			},
			Children: func() {
				if showStatus {
					a.renderVideoSubtitleStatus(status)
				}
				if renderStarters != nil {
					renderStarters()
				}
			},
		})
	})
}

// RenderOverlays displays the share preview at the window level.
func (a *Workspace) RenderOverlays() {
	a.renderShareCardDialog()
}
