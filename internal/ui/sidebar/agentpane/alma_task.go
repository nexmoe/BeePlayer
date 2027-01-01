// Adapted from Alma desktop-native/internal/app/messages_tool_task.go and tkfold.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package agentpane

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func taskKey(msgID string, g agentMessageGroup) string {
	id := g.Part.ToolCallID
	if id == "" {
		id = fmt.Sprintf("index:%d", g.PartIndex)
	}
	return msgID + ":task:" + id
}

// tkfold.go: a manual fold wins over the default, including for later
// tasks whose headers have not been mounted yet.
func (st *replyUIState) taskOpen(msgID string, g agentMessageGroup, live bool) *ui.Signal[bool] {
	auto := len(g.Children) > 0 || live && agentPartStatus(g.Part) == harness.ToolRunning
	return st.toolRowOpen(taskKey(msgID, g), auto && !st.turnFolded(msgID).Peek())
}

func taskNeedsInput(g agentMessageGroup) bool {
	for _, child := range g.Children {
		if agentPartStatus(child) == harness.ToolPendingApproval {
			return true
		}
	}
	return false
}

// Preserve the Task's identity when the stream settles. Keep the transcript
// lazy and use the normal message renderer for child Markdown, thinking and tools.
func renderTask(state *replyUIState, msgID string, group ui.Reader[agentMessageGroup], arts ui.Reader[map[string]agent.ArtifactRef], live ui.Reader[bool], opts replyOptions) {
	tk := opts.palette()
	initial := ui.Untrack(group.Get)
	key := taskKey(msgID, initial)
	pinned := ui.NewMemo(func() bool { return taskNeedsInput(group.Get()) })
	open := state.taskOpen(msgID, initial, ui.Untrack(live.Get))
	shown := ui.NewMemo(func() bool { return pinned.Get() || open.Get() })
	pt := ui.NewMemoFunc(func() harness.Part { return group.Get().Part }, activityPartsEqual)
	status := ui.NewMemo(func() harness.ToolCallStatus { return agentPartStatus(pt.Get()) })
	title := ui.NewMemo(func() string {
		t := pt.Get()
		if desc := strings.TrimSpace(asString(asStringMap(t.Input)["description"])); desc != "" {
			return desc
		}
		return t.ToolName
	})
	ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Radius(8), s.Background(tk.Tint(.03)), s.Padding(4, 6)).Children(func() {
		header := ui.ButtonBase().Label(title.Get).Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.Gap(6), s.Padding(4, 5), s.Radius(4), s.Hover(s.Background(tk.HoverBg)))
		header.OnClick(func() {
			if pinned.Peek() {
				return
			}
			opts.beforeFold(header)
			open.Set(!open.Peek())
		}).Children(func() {
			ui.Show(func() bool { return status.Get() == harness.ToolBackground }, func() {
				// An old launch receipt on its own cannot confirm the child is
				// still running (e.g. after the app restarted).
				initial := ui.Untrack(pt.Get)
				var left time.Duration
				if initial.Timestamp != nil {
					left = time.Until(initial.Timestamp.Add(harness.BackgroundLaunchGrace))
				}
				fresh := ui.NewSignal(left > 0 && left <= harness.BackgroundLaunchGrace+time.Minute)
				if fresh.Peek() {
					ui.OnCleanup(ui.Current().After(left, func() { fresh.Set(false) }))
				}
				ui.Show(func() bool { return fresh.Get() || len(group.Get().Children) > 0 }, func() {
					renderToolStatusIconReactive(status, opts)
					ui.Text(i18n.T("sidebar.agent.backgroundTask")).Style(s.FontSize(12), s.TextColor(tk.TextMuted))
				}, func() {
					ui.Text(i18n.T("sidebar.agent.backgroundLaunch")).Style(s.FontSize(12), s.TextColor(tk.TextMuted))
				})
			}, func() { renderToolStatusIconReactive(status, opts) })
			ui.Text(title.Get).Style(s.FontSize(13), s.TextColor(tk.TextSecondary), s.MinWidth(0)).Unselectable()
			ui.Icon(agentIcon("chevron-down")).Style(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(tk.TextMuted), s.Dynamic(func() s.Attr {
				if shown.Get() {
					return s.Rotate(180)
				}
				return s.Rotate(0)
			}))
		})
		ui.Show(func() bool { return status.Get() == harness.ToolPendingApproval }, func() {
			renderInlineApprovalCard(state, ui.Untrack(pt.Get), opts)
		})
		renderAlmaCollapse(shown, opts.DisableAnim, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(2, 5), s.Gap(6)).Children(func() {
				ui.Show(func() bool { return len(group.Get().Children) > 0 }, func() {
					childLive := ui.NewMemo(func() bool { return live.Get() && status.Get() == harness.ToolRunning })
					msg := ui.NewMemoFunc(func() harness.Message {
						return harness.Message{ID: "acp:" + key, Role: "assistant", Parts: msgSubParts(group.Get().Children, childLive.Get())}
					}, nil)
					childOpts := opts
					childOpts.OnRevealed = nil
					renderStreamingAssistantMessageParts(state, msg, nil, nil, childLive, childOpts)
				})
				ui.Dynamic(func() {
					part := pt.Get()
					if part.Input != nil || part.Output != nil || part.ErrorText != "" {
						renderToolDetailBlock(part, opts)
					}
				})
				info := ui.NewMemoFunc(func() agentToolRowInfo { return formatAgentToolRow(pt.Get(), arts.Get()) }, toolRowInfoEqual)
				ui.Show(func() bool { return len(info.Get().ArtifactIDs) > 0 || len(info.Get().SeekSecs) > 0 }, func() { renderToolInlineExtrasReactive(state, info, arts, opts) })
			})
		})
	})
}
