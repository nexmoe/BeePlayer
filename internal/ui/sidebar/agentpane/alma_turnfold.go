// Adapted from Alma desktop-native/internal/app/turnfold.go and tkfold.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package agentpane

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

var tfChevronsDownUp = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m7 20 5-5 5 5"></path><path d="m7 4 5 5 5-5"></path></svg>`))
var tfChevronsUpDown = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m7 15 5 5 5-5"></path><path d="m7 9 5-5 5 5"></path></svg>`))

// A hidden detail row never makes the toolbar say "Collapse all". Pending
// approvals have to stay visible even when their turn is folded.
type turnFold struct {
	open        *ui.Signal[bool]
	folded      *ui.Signal[bool]
	segment     *agentSegmentState
	top, pinned bool
}

func (st *replyUIState) turnFolded(msgID string) *ui.Signal[bool] {
	return st.toolRowOpen(msgID+":folded", false)
}

func turnFoldOf(out []turnFold, st *replyUIState, msgID string, groups []agentMessageGroup, live, top bool) []turnFold {
	for gi, g := range groups {
		switch g.Kind {
		case agentGroupActivity:
			key := fmt.Sprintf("%s:%d", msgID, g.SegIndex)
			pinned := latestPendingApproval(g) != ""
			thinking := len(g.Phases) == 1 && g.Phases[0].Kind == agentPhaseThinking
			seg := st.segmentState(key, pinned || live && gi == len(groups)-1 && thinking)
			out = append(out, turnFold{open: seg.open, folded: st.turnFolded(msgID), segment: seg, top: top, pinned: pinned})
			for pi, ph := range g.Phases {
				if ph.Kind == agentPhaseThinking {
					continue
				}
				for _, it := range ph.Items {
					rowKey := toolRowKey(msgID, key, toolItemKey(key, pi, it))
					out = append(out, turnFold{open: st.toolRowOpen(rowKey, ux25ToolDefaultOpen("auto", it.Part.ToolName))})
				}
			}
		case agentGroupTask:
			key := taskKey(msgID, g)
			out = append(out, turnFold{open: st.taskOpen(msgID, g, live), folded: st.turnFolded(msgID), top: top, pinned: taskNeedsInput(g)})
			if len(g.Children) > 0 {
				childLive := live && agentPartStatus(g.Part) == harness.ToolRunning
				out = turnFoldOf(out, st, "acp:"+key, deriveMessageGroups(msgSubParts(g.Children, childLive)), childLive, false)
			}
		}
	}
	return out
}

func turnFoldAnyOpen(fs []turnFold) bool {
	for _, f := range fs {
		if f.top && !f.pinned && f.open.Get() {
			return true
		}
	}
	return false
}

func turnFoldSet(fs []turnFold, open bool) {
	for _, f := range fs {
		if f.folded != nil && f.folded.Peek() == open {
			f.folded.Set(!open)
		}
		if f.segment != nil {
			f.segment.userToggled = open || !f.pinned
			f.segment.filterPhase.Set("")
		}
		f.open.Set(open || (f.pinned && f.segment != nil))
	}
}

func (a *Workspace) turnFoldButton(st *replyUIState, branch ui.Reader[*messageBranch], row ui.ListRow, opts replyOptions) {
	tk := opts.palette()
	fs := ui.NewMemoFunc(func() []turnFold {
		v := branch.Get()
		idx := row.Index()
		if idx < 0 || idx >= len(v.ids) {
			return nil
		}
		var folds []turnFold
		for _, id := range v.ids[idx+1:] {
			m := v.thread.Messages[v.positions[id]]
			if m.Role == "user" {
				break
			}
			if m.Role != "assistant" {
				continue
			}
			var run *harness.Run
			live := false
			if a.streamMsgID.Get() == id {
				live = a.streamActive.Get()
				m = a.streamMsg.Get()
				run = a.streamRun.Get()
			}
			if m.Thinking != "" || slices.ContainsFunc(m.Parts, func(p harness.Part) bool {
				return p.Type == harness.PartToolCall || p.Type == harness.PartReasoning || p.Type == harness.PartToolResult
			}) {
				folds = turnFoldOf(folds, st, id, presentationGroups(m, run, live), live, true)
			}
		}
		return folds
	}, slices.Equal)
	ui.Show(func() bool { return len(fs.Get()) > 0 }, func() {
		open := ui.NewMemo(func() bool { return turnFoldAnyOpen(fs.Get()) })
		label := func() string {
			if open.Get() {
				return i18n.T("sidebar.agent.activity.collapseAll")
			}
			return i18n.T("sidebar.agent.activity.expandAll")
		}
		btn := ui.ButtonBase().Label(label).Style(s.Height(22.75), s.Radius(5), s.Padding(0, 7), s.Gap(4), s.Align(s.Center), s.Hover(s.Background(tk.HoverBg)))
		btn.OnClick(func() {
			opts.beforeFold(btn)
			if opts.turnFoldRev != nil {
				opts.turnFoldRev.Set(opts.turnFoldRev.Peek() + 1)
			}
			turnFoldSet(fs.Peek(), !open.Peek())
		}).Children(func() {
			ui.DynamicOn(open.Get, func(expanded bool) {
				icon := tfChevronsUpDown
				if expanded {
					icon = tfChevronsDownUp
				}
				ui.Icon(icon).Style(s.Width(13), s.Height(13), s.TextColor(tk.TextMuted))
			})
			ui.Text(label).Style(s.FontSize(11), s.LineHeight(1.4), s.TextColor(tk.TextMuted), s.NoWrap(true)).Unselectable()
		})
	})
}
