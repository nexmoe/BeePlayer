// Adapted from Alma desktop-native/internal/app (messages_activity.go, messages_tool.go,
// w5_activity.go, w5_reasoning.go, w6_approvals.go, messages_row.go).
// Copyright (c) 2025-2026 yetone (MIT License).

package agentpane

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane/internal/markdown"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

// ---- Alma Empty Streaming Placeholder, w5ActOrb & msgWorkedDivider ----

const (
	almaActOrbDelay = 800 * time.Millisecond
	almaActOrbFade  = 300 * time.Millisecond
)

var (
	almaOrbFade = ui.Animation{Duration: almaActOrbFade, Ease: ui.CubicBezier(0.4, 0, 0.2, 1)}
	// Alma msgCollapse (messages_activity.go): soft spring height fold +
	// asymmetric opacity fade (200ms open / 130ms close) + -3px reveal slide.
	almaCollapseSpring = ui.Animation{
		Spring: ui.SpringOptions{
			Stiffness: 260,
			Damping:   26,
			Precision: 0.004,
		},
	}
	almaCollapseEaseOut      = ui.CubicBezier(0.23, 1, 0.32, 1)
	almaCollapseOpenOpacity  = ui.Animation{Duration: 200 * time.Millisecond, Ease: almaCollapseEaseOut, NonMotion: true}
	almaCollapseCloseOpacity = ui.Animation{Duration: 130 * time.Millisecond, Ease: almaCollapseEaseOut, NonMotion: true}
)

// renderAlmaCollapse ports Alma's msgCollapse (messages_activity.go):
// soft spring height fold, 200ms open / 130ms close EaseOut opacity fade,
// -3px vertical reveal nudge, first-render snap to initial state, and clean
// unmount once settled closed.
func renderAlmaCollapse(openReader ui.Reader[bool], disableAnim bool, body func()) {
	if disableAnim {
		ui.Show(openReader.Get, body)
		return
	}

	initOpen := ui.Untrack(openReader.Get)
	initVal := float32(0)
	if initOpen {
		initVal = 1
	}

	mounted := ui.NewSignal(initOpen)
	measuredH := ui.NewSignal(float32(0))
	prog := ui.NewAnimated(initVal, almaCollapseSpring)
	opac := ui.NewAnimated(initVal, almaCollapseOpenOpacity)

	ui.Watch(openReader.Get, func(open, _ bool) {
		if open {
			mounted.Set(true)
			prog.Animate(1, almaCollapseSpring)
			opac.Animate(1, almaCollapseOpenOpacity)
		} else {
			prog.Animate(0, almaCollapseSpring)
			opac.Animate(0, almaCollapseCloseOpacity)
		}
	})

	ui.Watch(prog.Settled, func(settled, _ bool) {
		if settled && !ui.Untrack(openReader.Get) && prog.Peek() <= 0.006 {
			mounted.Set(false)
		}
	})

	ui.Show(mounted.Get, func() {
		ui.Column().
			Label("Alma Collapse Region").
			Style(
				s.Width(s.Fill),
				s.Overflow(s.Clip),
				ui.LiveOpacity(opac),
				s.Dynamic(func() s.Attr {
					v := prog.Get()
					settled := prog.Settled()
					if settled && v >= 0.995 && openReader.Get() {
						// Fully settled open: auto height so dynamic children grow freely.
						return s.Of()
					}
					h := measuredH.Get()
					if h <= 0 {
						if openReader.Get() && v >= 0.995 {
							return s.Of()
						}
						return s.Height(0)
					}
					return s.Height(max(0, h*v))
				}),
			).
			Children(func() {
				inner := ui.Column().
					Style(
						s.Width(s.Fill),
						s.NoShrink(true),
						ui.LivePose(func() s.Transform {
							v := prog.Get()
							if v >= 0.999 {
								return s.Transform{}
							}
							return s.Transform{Y: -3 * (1 - v)}
						}),
					)
				inner.Children(body)
				innerSize := inner.Size()
				ui.Watch(innerSize.Get, func(sz, _ ui.Size) {
					if sz.Height > 0 && sz.Height != measuredH.Peek() {
						measuredH.Set(sz.Height)
					}
				})
			})
	})
}

func renderEmptyStreamingThinking(state *replyUIState, msgID string, runReader ui.Reader[*harness.Run], opts replyOptions) {
	label := i18n.T("sidebar.agent.phase.thinking") + "..."
	renderAlmaTypingIndicator(state, msgID, runReader, almaOrbThinking, label, opts)
}

// Alma w5_activity.go keeps this row in the live segment while the phase
// changes. A tool finishing and the next one starting change opacity only.
// Restarting the delay or removing the row on every call shakes a pinned list.
func renderAlmaFollowingThreadRow(live, phaseRunning ui.Reader[bool], opts replyOptions) {
	tk := opts.palette()
	label := i18n.T("sidebar.agent.activity.followingThread")
	ui.Show(live.Get, func() {
		ctx := ui.Current()
		quiet := func() bool { return phaseRunning == nil || !phaseRunning.Get() }
		row := ui.Row().PassThrough(true).Style(s.Width(s.Fill), s.Height(26), s.Padding(0, 6.5),
			s.Gap(8.125), s.Align(s.Center), s.Justify(s.Start))
		visible := quiet
		if !opts.DisableAnim && ctx != nil {
			appear := ui.NewAnimated(float32(0), ui.Animation{Duration: almaActOrbFade, Ease: ui.EaseOut})
			ui.OnCleanup(ctx.After(almaActOrbDelay, func() { appear.Set(1) }))
			fade := ui.NewAnimated(float32(1), almaOrbFade)
			if phaseRunning != nil {
				ui.Watch(phaseRunning.Get, func(running, _ bool) {
					if running {
						fade.Set(0)
					} else {
						fade.Set(1)
					}
				})
			}
			opacity := ui.NewMemo(func() float32 { return appear.Get() * fade.Get() })
			row.Style(ui.LiveOpacity(opacity))
			visible = func() bool { return opacity.Get() > 0 }
		}
		// Keep the space, but let the spinner and shimmer sleep while invisible.
		row.Children(func() {
			ui.Show(visible, func() {
				renderAlmaLoadingOrb(almaOrbFollowing, 20*0.8125, tk.Dark, opts.DisableAnim)
				renderAlmaShimmerText(label, 13, 500, tk.TextPrimary, opts.DisableAnim)
			})
		})
	})
}

// messageHasTools reports whether a derived message used at least one tool call.
func messageHasTools(groups []agentMessageGroup) bool {
	for _, g := range groups {
		if g.Kind == agentGroupStandaloneTool || g.Kind == agentGroupTask {
			return true
		}
		if g.Kind == agentGroupActivity {
			for _, ph := range g.Phases {
				if ph.Kind != agentPhaseThinking && len(ph.Items) > 0 {
					return true
				}
			}
		}
	}
	return false
}

// computeWorkedForDuration ports Alma's Worked for wall-clock calculation from
// messages_activity.go for completed tool-using turns (>= 1s).
func computeWorkedForDuration(msg harness.Message, run *harness.Run, groups []agentMessageGroup, streaming bool) string {
	if streaming || !messageHasTools(groups) {
		return ""
	}
	var dur time.Duration
	if run != nil {
		if !run.CreatedAt.IsZero() && !run.UpdatedAt.IsZero() && run.UpdatedAt.After(run.CreatedAt) {
			dur = run.UpdatedAt.Sub(run.CreatedAt)
		}
		var usageMs float64
		if run.Usage.TTFTMs > 0 {
			usageMs += float64(run.Usage.TTFTMs)
		}
		if run.Usage.OutputTokens > 0 && run.Usage.TokensPerSecond > 0 {
			usageMs += (float64(run.Usage.OutputTokens) / run.Usage.TokensPerSecond) * 1000
		}
		if ud := time.Duration(math.Round(usageMs)) * time.Millisecond; ud > dur {
			dur = ud
		}
	}
	if dur < time.Second && msg.ThinkingMs >= 1000 {
		dur = time.Duration(msg.ThinkingMs) * time.Millisecond
	}
	if dur < time.Second {
		return ""
	}
	sec := max(1, int(math.Round(dur.Seconds())))
	return formatLiveElapsed(time.Duration(sec) * time.Second)
}

// agentWorkedAt ports Alma's msgWorkedAt: returns the group index before which
// the Worked for divider is placed (before the closing text answer, or at
// len(groups) when the reply ended on a tool, or -1 for none).
func agentWorkedAt(groups []agentMessageGroup, workedFor string, streaming bool) int {
	if streaming || workedFor == "" {
		return -1
	}
	n := len(groups)
	if n > 1 && groups[n-1].Kind == agentGroupText {
		return n - 1
	}
	return n
}

// renderAlmaWorkedDivider ports Alma's msgWorkedDivider verbatim:
// ──── Worked for 12s ──── (hairline + muted 11.5px text + hairline).
func renderAlmaWorkedDivider(dur string, tk chrome.Palette) {
	if dur == "" {
		return
	}
	label := i18n.Tf("sidebar.agent.workedFor", map[string]any{"duration": dur})
	rule := tk.Border.Alpha(0.6)
	ui.Row().
		Label("Worked divider").
		Style(
			s.Width(s.Fill),
			s.Margin(10, 0),
			s.Gap(10),
			s.Align(s.Center),
		).
		Children(func() {
			ui.Box().Style(s.Grow(1), s.Height(1), s.Background(rule))
			ui.Text(label).Style(
				s.FontSize(11.5),
				s.LineHeight(1.4),
				s.TextColor(tk.TextSecondary),
				s.NoShrink(true),
			).Unselectable()
			ui.Box().Style(s.Grow(1), s.Height(1), s.Background(rule))
		})
}

// ---- Alma ActivitySegment Foldable Rail ----

func renderActivitySegment(
	state *replyUIState,
	msgID string,
	g agentMessageGroup,
	thinkingMs int64,
	artifacts map[string]agent.ArtifactRef,
	liveSig ui.Reader[bool],
	opts replyOptions,
) {
	if len(g.Phases) == 0 {
		return
	}
	groupSig := ui.NewSignalFunc(g, activityGroupEqual)
	thinkMsSig := ui.NewSignal(thinkingMs)
	artsSig := ui.NewSignalFunc(artifacts, nil)
	renderReactiveActivitySegment(state, msgID, groupSig, thinkMsSig, artsSig, liveSig, opts, liveSig)
}

type agentPhaseSlot struct {
	Idx  int
	Kind agentPhaseKind
}

func phaseSlotKey(ps agentPhaseSlot) string {
	return fmt.Sprintf("%d:%s", ps.Idx, ps.Kind)
}

func renderReactiveActivitySegment(
	state *replyUIState,
	msgID string,
	groupReader ui.Reader[agentMessageGroup],
	thinkingMsReader ui.Reader[int64],
	artifactsReader ui.Reader[map[string]agent.ArtifactRef],
	liveReader ui.Reader[bool],
	opts replyOptions,
	turnReader ui.Reader[bool],
) {
	tk := opts.palette()
	ctx := ui.Current()
	initGroup := ui.Untrack(groupReader.Get)
	if len(initGroup.Phases) == 0 {
		return
	}
	// Use the same activity index before and after the streaming view unmounts.
	segKey := fmt.Sprintf("%s:%d", msgID, initGroup.SegIndex)
	isLiveMemo := ui.NewMemo(func() bool {
		return liveReader != nil && liveReader.Get()
	})
	allThinkingMemo := ui.NewMemo(func() bool {
		phases := groupReader.Get().Phases
		return len(phases) == 1 && phases[0].Kind == agentPhaseThinking
	})
	held := ui.NewMemo(func() bool {
		if allThinkingMemo.Get() || turnReader == nil {
			return isLiveMemo.Get()
		}
		return turnReader.Get()
	})
	initiallyOpen := latestPendingApproval(initGroup) != "" || held.Peek()
	seg := state.segmentState(segKey, initiallyOpen)

	var collapseCancel func()
	var tickCancel func()
	cancelTimers := func() {
		if collapseCancel != nil {
			collapseCancel()
			collapseCancel = nil
		}
		if tickCancel != nil {
			tickCancel()
			tickCancel = nil
		}
	}
	ui.OnCleanup(cancelTimers)

	var scheduleTick func()
	scheduleTick = func() {
		if ctx == nil || tickCancel != nil {
			return
		}
		tickCancel = ctx.After(time.Second, func() {
			tickCancel = nil
			if seg.liveStart.IsZero() {
				return
			}
			sec := max(0, int(ctx.Now().Sub(seg.liveStart).Seconds()))
			seg.elapsedSec.Set(sec)
			if seg.wasLive {
				scheduleTick()
			}
		})
	}

	type segWatchState struct {
		live, allThinking, held bool
		pending                 string
	}
	ui.Watch(func() segWatchState {
		return segWatchState{
			live:        isLiveMemo.Get(),
			held:        held.Get(),
			allThinking: allThinkingMemo.Get(),
			pending:     latestPendingApproval(groupReader.Get()),
		}
	}, func(cur, prev segWatchState) {
		if cur.live {
			if seg.liveStart.IsZero() {
				now := time.Now()
				if ctx != nil {
					now = ctx.Now()
				}
				seg.liveStart = state.liveStartTime(msgID, now)
			}
			scheduleTick()
		} else {
			if tickCancel != nil {
				tickCancel()
				tickCancel = nil
			}
			if seg.wasLive && !seg.liveStart.IsZero() && ctx != nil {
				seg.finalDur = ctx.Now().Sub(seg.liveStart)
				seg.elapsedSec.Set(max(1, int(math.Round(seg.finalDur.Seconds()))))
			}
		}

		seg.wasLive = cur.live
		if collapseCancel != nil {
			collapseCancel()
			collapseCancel = nil
		}
		// Show a newly requested decision even if the user previously folded
		// the list or filtered out its phase. Restore the fold after review.
		if cur.pending != "" {
			if cur.pending != prev.pending {
				seg.filterPhase.Set("")
				if !seg.open.Peek() {
					seg.userToggled = false
					seg.open.Set(true)
				}
			}
			return
		}
		if seg.userToggled {
			return
		}
		// Alma w5ActHeld holds tools until turn end. A reasoning-only
		// segment folds when the first answer arrives.
		if cur.held {
			seg.open.Set(true)
		} else if cur.allThinking && prev.live && !opts.DisableAnim && ctx != nil {
			collapseCancel = ctx.After(time.Second, func() {
				collapseCancel = nil
				if !seg.userToggled {
					seg.open.Set(false)
				}
			})
		} else {
			seg.open.Set(false)
		}
	})

	phaseCountMemo := ui.NewMemo(func() int {
		return len(groupReader.Get().Phases)
	})
	liveActiveMemo := ui.NewMemo(func() bool {
		if !isLiveMemo.Get() {
			return false
		}
		return !activityGroupSettled(groupReader.Get())
	})
	showFollowingOrbMemo := ui.NewMemo(func() bool {
		if !isLiveMemo.Get() {
			return false
		}
		// A running Task has its own progress indicator (Alma w5ActTaskRunning).
		for _, ph := range groupReader.Get().Phases {
			for _, it := range ph.Items {
				if it.Part.ToolName == "Task" && agentPartStatus(it.Part) == harness.ToolRunning {
					return false
				}
			}
		}
		return true
	})
	activeIconMemo := ui.NewMemo(func() string {
		g := groupReader.Get()
		if len(g.Phases) == 0 {
			return "wrench"
		}
		if isLiveMemo.Get() {
			if f := seg.filterPhase.Get(); f != "" && seg.open.Get() {
				return phaseIconName(agentPhaseKind(f))
			}
			return phaseIconName(g.Phases[len(g.Phases)-1].Kind)
		}
		if allThinkingMemo.Get() {
			return "brain"
		}
		return "wrench"
	})
	liveLabelMemo := ui.NewMemoFunc(func() [2]string {
		g := groupReader.Get()
		if len(g.Phases) == 0 {
			return [2]string{}
		}
		idx := len(g.Phases) - 1
		if f := seg.filterPhase.Get(); f != "" && seg.open.Get() {
			for i, ph := range g.Phases {
				if string(ph.Kind) == f {
					idx = i
				}
			}
		}
		var arts map[string]agent.ArtifactRef
		if artifactsReader != nil {
			arts = artifactsReader.Get()
		}
		verb, rest := phaseLiveHeaderParts(g.Phases[idx], arts)
		return [2]string{verb, rest}
	}, func(a, b [2]string) bool { return a == b })

	completedSummaryMemo := ui.NewMemo(func() string {
		g := groupReader.Get()
		var tms int64
		if thinkingMsReader != nil {
			tms = thinkingMsReader.Get()
		}
		_ = seg.elapsedSec.Get()
		return summarizeSegmentCompleted(g, seg.finalDur, tms)
	})

	phaseSlotsMemo := ui.NewMemoFunc(func() []agentPhaseSlot {
		g := groupReader.Get()
		out := make([]agentPhaseSlot, len(g.Phases))
		for i, ph := range g.Phases {
			out[i] = agentPhaseSlot{Idx: i, Kind: ph.Kind}
		}
		return out
	}, slices.Equal)

	var header ui.Element
	toggleRail := func() {
		opts.beforeFold(header)
		seg.userToggled = true
		if collapseCancel != nil {
			collapseCancel()
			collapseCancel = nil
		}
		next := !seg.open.Peek()
		seg.open.Set(next)
		if !next {
			seg.filterPhase.Set("")
		}
	}

	hdrHovered := ui.NewSignal(false)

	ui.Column().Style(
		s.Width(s.Fill),
		s.Gap(2),
		s.Margin(2, 0, 4, 0),
	).Children(func() {
		// Alma msgActivity header: Height(26), Gap(6.5), Align(Center), Justify(Start),
		// Padding(0, 6.5), Radius(6), hover tk.HoverBg.
		header = ui.Row().
			OnHover(func(in bool) { hdrHovered.Set(in) }).
			Style(
				s.Width(s.Fill),
				s.Height(26),
				s.Gap(6.5),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Padding(0, 6.5),
				s.Radius(6),
				s.Hover(s.Background(tk.HoverBg)),
				ui.Animate(chrome.RowHover),
			)
		header.Children(func() {
			// Compact left-aligned clickable button wrapping icon + label + rotating
			// chevron so clicking anywhere on the header reliably toggles the rail.
			summaryBtn := ui.ButtonBase().
				Label(func() string {
					if seg.open.Get() {
						return i18n.T("sidebar.agent.activity.collapse")
					}
					return i18n.T("sidebar.agent.activity.expand")
				}).
				OnClick(toggleRail).
				Style(
					s.Gap(6.5),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.MinWidth(0),
					s.NoShrink(false),
					s.Shrink(1),
					s.Cursor(s.CursorPointer),
				)
			summaryBtn.Children(func() {
				// Single 12.5x12.5 muted phase icon on the left.
				ui.DynamicOn(activeIconMemo.Get, func(iconName string) {
					ui.Icon(agentIcon(iconName)).Label("Activity icon").Style(
						s.Width(12.5),
						s.Height(12.5),
						s.NoShrink(true),
						s.TextColor(tk.TextSecondary.Alpha(0.8)),
					)
				})

				ui.Show(isLiveMemo, func() {
					renderAlmaShimmerPhaseLabel(liveLabelMemo, liveActiveMemo, tk.TextPrimary, tk.TextSecondary, opts.DisableAnim)

					ui.Show(func() bool { return liveActiveMemo.Get() && seg.elapsedSec.Get() >= 1 }, func() {
						ui.Text(func() string {
							return formatLiveElapsed(time.Duration(seg.elapsedSec.Get()) * time.Second)
						}).Style(
							s.FontSize(13),
							s.TextColor(tk.TextSecondary.Alpha(0.8)),
							s.FontFeatures("tnum"),
							s.NoWrap(true),
							s.NoShrink(true),
						).Unselectable()
					})
				}, func() {
					ui.Text(completedSummaryMemo.Get).Style(s.Dynamic(func() s.Attr {
						col := tk.TextSecondary
						if hdrHovered.Get() || seg.open.Get() {
							col = tk.TextPrimary
						}
						return s.Of(
							s.FontSize(13),
							s.FontWeight(500),
							s.TextColor(col),
							s.MaxLines(1),
							s.Ellipsis("…"),
							s.NoShrink(false),
							s.Shrink(1),
							s.MinWidth(0),
						)
					})).Unselectable()
				})

				// 11.5x11.5 rotating chevron clearly signaling expandability.
				ui.Icon(agentIcon("chevron-down")).Style(s.Dynamic(func() s.Attr {
					rot := float32(0)
					if seg.open.Get() {
						rot = 180
					}
					alpha := float32(0.45)
					if seg.open.Get() || hdrHovered.Get() {
						alpha = 0.85
					}
					return s.Of(
						s.Width(11.5),
						s.Height(11.5),
						s.NoShrink(true),
						s.TextColor(tk.TextSecondary.Alpha(alpha)),
						s.Rotate(rot),
						ui.Animate(chrome.ControlPress),
					)
				}))
			})

			// Optional compact 19.5x19.5 timeline toggle icon button when len(phases) > 1 && railOpen.
			ui.Show(func() bool {
				return !allThinkingMemo.Get() && phaseCountMemo.Get() > 1 && seg.open.Get()
			}, func() {
				timelineTip := i18n.T("sidebar.agent.tool.timelineView")
				ui.ButtonBase().
					Label(timelineTip).
					Tooltip(timelineTip).
					OnClick(func() {
						opts.beforeFold(header)
						seg.userToggled = true
						if seg.filterPhase.Peek() == "" {
							g := ui.Untrack(func() agentMessageGroup { return groupReader.Get() })
							if len(g.Phases) > 0 {
								seg.filterPhase.Set(string(g.Phases[len(g.Phases)-1].Kind))
							}
						} else {
							seg.filterPhase.Set("")
						}
					}).
					Style(s.Dynamic(func() s.Attr {
						bg := s.Transparent
						fg := tk.TextSecondary.Alpha(0.7)
						if seg.filterPhase.Get() == "" {
							bg = tk.MutedBg
							fg = tk.TextPrimary
						}
						return s.Of(
							s.Width(19.5),
							s.Height(19.5),
							s.NoShrink(true),
							s.Radius(4),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(bg),
							s.TextColor(fg),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
						)
					})).
					Children(func() {
						ui.Icon(agentIcon("list-tree")).Style(s.Width(11.5), s.Height(11.5))
					})
			})

			// Trailing transparent spacer button so clicking remaining empty row space toggles cleanly.
			ui.ButtonBase().
				OnClick(toggleRail).
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.NoShrink(false),
					s.Height(s.Fill),
					s.Justify(s.Start),
					s.Cursor(s.CursorPointer),
				)
		})

		// Foldable vertical rail under header (verbatim Alma messages_activity.go):
		// Margin(0, 0, 0, 9.75) + BorderWidth(0, 0, 0, 1) + BorderColor(tk.Border.Alpha(0.7)) + Padding(5, 0, 3.25, 13), Gap(5).
		renderAlmaCollapse(seg.open, opts.DisableAnim, func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Margin(0, 0, 0, 9.75),
				s.BorderWidth(0, 0, 0, 1),
				s.BorderColor(tk.Border.Alpha(0.7)),
				s.Padding(5, 0, 3.25, 13),
				s.Gap(5),
			).Children(func() {
				ui.For(phaseSlotsMemo, phaseSlotKey, func(ps agentPhaseSlot) {
					phaseIdx := ps.Idx
					phaseKind := ps.Kind
					phaseMemo := ui.NewMemoFunc(func() agentPhaseCluster {
						g := groupReader.Get()
						if phaseIdx < 0 || phaseIdx >= len(g.Phases) {
							return agentPhaseCluster{}
						}
						return g.Phases[phaseIdx]
					}, func(a, b agentPhaseCluster) bool {
						return activityGroupEqual(agentMessageGroup{Phases: []agentPhaseCluster{a}}, agentMessageGroup{Phases: []agentPhaseCluster{b}})
					})

					ui.Show(func() bool {
						f := seg.filterPhase.Get()
						return f == "" || f == string(phaseKind)
					}, func() {
						if phaseKind == agentPhaseThinking {
							thinkKey := fmt.Sprintf("%s:think:%d", segKey, phaseIdx)
							renderLiveThinkingPhaseBody(state, thinkKey, phaseMemo, isLiveMemo, opts)
							renderReactiveImageFilePart(state, func() harness.Part {
								if p := groupReader.Get().Preview; p != nil {
									return *p
								}
								return harness.Part{}
							}, artifactsReader, opts)
						} else {
							renderLiveToolPhaseBody(state, msgID, segKey, phaseIdx, phaseMemo, artifactsReader, opts)
						}
					})
				})
			})
		})

		// Alma w5ActOrb: "Following the thread" gap row under a live segment
		// while the last phase has settled and the model works on the next step.
		renderAlmaFollowingThreadRow(showFollowingOrbMemo, liveActiveMemo, opts)
	})
}

func combineThinkingText(ph agentPhaseCluster) (text string, done bool) {
	var chunks []string
	allDone := len(ph.Items) > 0
	for _, it := range ph.Items {
		if t := strings.TrimSpace(it.Part.Text); t != "" {
			chunks = append(chunks, t)
		}
		if it.Part.State != "done" {
			allDone = false
		}
	}
	return strings.Join(chunks, "\n\n"), allDone
}

func renderLiveThinkingPhaseBody(
	state *replyUIState,
	thinkKey string,
	phaseReader ui.Reader[agentPhaseCluster],
	isLiveReader ui.Reader[bool],
	opts replyOptions,
) {
	tk := opts.palette()
	initPhase := ui.Untrack(func() agentPhaseCluster { return phaseReader.Get() })
	initText, initPartDone := combineThinkingText(initPhase)
	initLive := isLiveReader != nil && ui.Untrack(func() bool { return isLiveReader.Get() })
	initDone := !initLive || initPartDone
	sp := state.streamPartState(thinkKey, initText, initDone)

	type thinkSnap struct {
		text string
		done bool
	}
	ui.Watch(func() thinkSnap {
		ph := phaseReader.Get()
		txt, partDone := combineThinkingText(ph)
		live := isLiveReader != nil && isLiveReader.Get()
		return thinkSnap{text: txt, done: !live || partDone}
	}, func(cur, _ thinkSnap) {
		if sp.textSig.Peek() != cur.text {
			sp.textSig.Set(cur.text)
		}
		if sp.doneSig.Peek() != cur.done {
			sp.doneSig.Set(cur.done)
		}
	})

	thinkOpts := buildThinkOptions(state, opts)
	linked := ui.NewMemo(func() string { shown, _ := msgCapText(sp.textSig.Get()); return opts.linkifyPaths(shown) })
	ui.Show(func() bool { return strings.TrimSpace(sp.textSig.Get()) != "" }, func() {
		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(2, 0),
			s.TextColor(tk.TextSecondary),
		).Children(func() {
			// Match Alma messages_activity.go:978: stream while live & unfinished,
			// render full markdown.View immediately when expanded after completion.
			if initDone {
				markdown.View(linked.Get, thinkOpts)
			} else {
				markdown.Stream(linked, sp.doneSig, thinkOpts)
			}
			ui.Show(func() bool { return len(sp.textSig.Get()) > msgRenderCap }, func() { msgHugeNote(sp.textSig.Get, opts) })
		})
	})
}

// ---- Compaction Divider Row ----

func renderCompactionDivider(state *replyUIState, msgID string, partIdx int, pt harness.Part, opts replyOptions) {
	tk := opts.palette()
	openSig := state.compactionOpen(fmt.Sprintf("%s:compact:%d", msgID, partIdx))
	summaryText := strings.TrimSpace(pt.Text)
	if pt.Checkpoint != nil {
		if pt.Checkpoint.Summary != "" {
			summaryText = pt.Checkpoint.Summary
		} else if summaryText == "" && pt.Checkpoint.Goal != "" {
			summaryText = pt.Checkpoint.Goal
		}
	}
	hasDetails := summaryText != "" || (pt.Checkpoint != nil && (pt.Checkpoint.Goal != "" || pt.Checkpoint.WorkingNotes != "" || len(pt.Checkpoint.CoveredTimeRanges) > 0))

	ui.Column().Style(s.Width(s.Fill), s.Margin(8, 0), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Box().Style(s.Grow(1), s.Height(1), s.Background(tk.Hairline))

			title := i18n.T("sidebar.agent.compaction.title")
			pill := ui.ButtonBase().
				Label(title).
				Style(
					s.Height(24),
					s.Padding(0, 10),
					s.Radius(999),
					s.Background(tk.Tint(0.05)),
					s.BorderWidth(1),
					s.BorderColor(tk.Hairline),
					s.Align(s.Center),
					s.Gap(5),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(tk.Tint(0.09))),
				)
			pill.OnClick(func() {
				if hasDetails {
					opts.beforeFold(pill)
					openSig.Set(!openSig.Peek())
				}
			})
			pill.Children(func() {
				ui.Icon(agentIcon("compact")).Style(s.Width(11), s.Height(11), s.TextColor(tk.Accent))
				ui.Text(title).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(tk.TextSecondary)).Unselectable()
				if hasDetails {
					ui.Icon(agentIcon("chevron-down")).Style(s.Dynamic(func() s.Attr {
						rot := float32(0)
						if openSig.Get() {
							rot = 180
						}
						attrs := []s.Attr{s.Width(11), s.Height(11), s.TextColor(tk.TextMuted), s.Rotate(rot)}
						if !opts.DisableAnim {
							attrs = append(attrs, ui.Animate(chrome.ControlPress))
						}
						return s.Of(attrs...)
					}))
				}
			})

			ui.Box().Style(s.Grow(1), s.Height(1), s.Background(tk.Hairline))
		})

		if hasDetails {
			renderAlmaCollapse(openSig, opts.DisableAnim, func() {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(10, 12),
					s.Radius(8),
					s.Background(tk.Tint(0.03)),
					s.BorderWidth(1),
					s.BorderColor(tk.Hairline),
					s.Gap(6),
				).Children(func() {
					if pt.Checkpoint != nil && pt.Checkpoint.Goal != "" {
						ui.Text(pt.Checkpoint.Goal).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(tk.TextPrimary))
					}
					if summaryText != "" {
						ui.Text(summaryText).Style(s.FontSize(12.5), s.LineHeight(1.5), s.TextColor(tk.TextPrimary.Alpha(0.84))).Selectable()
					}
					if pt.Checkpoint != nil && len(pt.Checkpoint.CoveredTimeRanges) > 0 {
						ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
							for _, tr := range pt.Checkpoint.CoveredTimeRanges {
								start := tr.StartSec
								lbl := fmt.Sprintf("%s–%s", formatAgentClock(tr.StartSec), formatAgentClock(tr.EndSec))
								if tr.Label != "" {
									lbl += " " + tr.Label
								}
								ui.ButtonBase().
									Label("Jump to "+lbl).
									OnClick(func() {
										if opts.OnSeek != nil {
											opts.OnSeek(start)
										}
									}).
									Style(
										s.Padding(2, 7),
										s.Radius(999),
										s.Background(tk.HoverBg),
										s.TextColor(tk.Accent),
										s.FontSize(11.5),
										s.Cursor(s.CursorPointer),
									).
									Children(func() { ui.Text(lbl).Unselectable() })
							}
						})
					}
					if pt.Checkpoint != nil && pt.Checkpoint.WorkingNotes != "" {
						ui.Text(pt.Checkpoint.WorkingNotes).Style(s.FontSize(12), s.TextColor(tk.TextSecondary)).Selectable()
					}
				})
			})
		}
	})
}
