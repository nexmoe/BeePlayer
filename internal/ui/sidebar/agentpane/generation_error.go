// Adapted from Alma desktop-native/internal/app/{a1_main,ux_principles,ux33_usage_limit}.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package agentpane

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

type turnFailure struct {
	thread, retryID, title, headline, detail string
	partial                                  bool
}

func generationDiagnostic(run *harness.Run) (string, string) {
	raw := harness.SanitizeDiagnostic(run.Error)
	head, _, _ := strings.Cut(raw, "\n")
	if head == "" {
		head = i18n.T("sidebar.agent.failure.unknown")
	}
	if r := []rune(head); len(r) > 120 {
		head = strings.TrimSpace(string(r[:119])) + "…"
	}
	if run.ErrorCode == "empty_stream" {
		head = i18n.T("sidebar.agent.failure.empty")
	}
	var meta []string
	if run.ModelRef != "" {
		meta = append(meta, run.ModelRef)
	}
	// Older builds recorded "Internal error" as a network failure even
	// when the adapter supplied no evidence of a connection problem.
	if run.ErrorCode != "" && !(run.ErrorCode == "network_error" && strings.EqualFold(raw, "Internal error")) {
		meta = append(meta, run.ErrorCode)
	}
	detail := raw
	if len(meta) > 0 {
		detail = strings.TrimSpace(detail + "\n" + strings.Join(meta, " · "))
	}
	if detail == head {
		detail = ""
	}
	return head, detail
}

func (a *Workspace) updateGenerationFailure(run *harness.Run, branch []harness.Message, retryID string) {
	if run == nil || (run.Status != harness.RunError && run.Status != harness.RunInterrupted) {
		a.generationFailure.Set(nil)
		return
	}
	f := &turnFailure{thread: run.ThreadID, retryID: retryID, title: i18n.T("sidebar.agent.failure.title")}
	f.headline, f.detail = generationDiagnostic(run)
	if run.Status == harness.RunInterrupted {
		f.title = i18n.T("sidebar.agent.failure.interrupted")
	}
	if len(branch) > 0 {
		last := branch[len(branch)-1]
		switch {
		case last.Role == "assistant" && (last.ID == run.MessageID || last.ID == retryID):
			f.retryID = last.ID
			f.partial = strings.TrimSpace(last.Text) != "" || len(run.Tools) > 0
			for _, part := range last.Parts {
				if part.Type == harness.PartFile || part.Type == harness.PartToolCall || part.Type == harness.PartText && strings.TrimSpace(part.Text) != "" {
					f.partial = true
					break
				}
			}
		case last.Role == "user" && retryID == "" && run.ErrorCode == "empty_stream":
			f.retryID = last.ID
		}
	}
	a.generationFailure.Set(f)
}

// The banner lives above the input, independent of the message list. A
// failed turn may have no renderable parts, or no assistant row at all.
func (a *Workspace) renderGenerationFailure(tk chrome.Palette) {
	ctx := ui.Current()
	ui.DynamicOn(func() *turnFailure {
		f := a.generationFailure.Get()
		if f == nil || f.thread != a.activeThreadID.Get() {
			return nil
		}
		return f
	}, func(f *turnFailure) {
		if f == nil {
			return
		}
		open := ui.NewSignal(false)
		button := func(label string, fn func()) {
			ui.ButtonBase().Label(label).OnClick(fn).Style(s.Padding(4, 6), s.Radius(5), s.Cursor(s.CursorPointer), s.Hover(s.Background(tk.HoverBg))).Children(func() {
				ui.Text(label).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(tk.TextPrimary))
			})
		}
		ui.Column().Label("Agent Generation Error").Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(7, 10), s.Gap(4), s.Radius(10), s.Background(tk.PopupBg), s.BorderWidth(1), s.BorderColor(tk.Danger.Alpha(.4))).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Text(f.title).Style(s.Grow(1), s.FontSize(13), s.FontWeight(500), s.TextColor(tk.Danger))
				ui.ButtonBase().Label(i18n.T("sidebar.agent.dismissError")).OnClick(func() { a.generationFailure.Set(nil) }).Style(s.Width(22), s.Height(22), s.Align(s.Center), s.Justify(s.Center), s.Radius(5), s.Cursor(s.CursorPointer), s.Hover(s.Background(tk.HoverBg))).Children(func() {
					ui.Icon(chrome.Icon("x")).Style(s.Width(13), s.Height(13), s.TextColor(tk.TextSecondary))
				})
			})
			ui.Text(f.headline).Selectable().Style(s.Width(s.Fill), s.FontSize(12), s.MaxLines(3), s.Ellipsis("…"), s.TextColor(tk.TextPrimary))
			ui.Show(open.Get, func() {
				ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(96), s.Padding(6), s.Background(tk.Tint(.05)), s.Radius(6)).Children(func() {
					ui.Text(f.detail).Selectable().Style(s.Width(s.Fill), s.FontSize(11.5), s.TextColor(tk.TextSecondary))
				})
				button(i18n.T("sidebar.agent.failure.copy"), func() { ctx.WriteClipboard(f.detail) })
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
				if f.detail != "" {
					ui.DynamicOn(open.Get, func(expanded bool) {
						key := "sidebar.agent.failure.details"
						if expanded {
							key = "sidebar.agent.failure.hideDetails"
						}
						button(i18n.T(key), func() { open.Set(!expanded) })
					})
				}
				ui.Box().Style(s.Grow(1))
				if f.partial {
					label := i18n.T("sidebar.agent.failure.continue")
					button(label, func() { a.sendPrompt(label) })
				}
				if f.retryID != "" {
					button(i18n.T("common.retry"), func() { a.rerunMessage(f.retryID) })
				}
			})
		})
	})
}

// Alma retry_key.go. F5 preserves work that has already produced results.
// The explicit regenerate action always keeps its existing meaning.
func (a *Workspace) retryInterrupted() {
	tid := a.activeThreadID.Peek()
	if tid == "" || a.streamActive.Peek() || a.lastRetryKey.thread == tid && time.Since(a.lastRetryKey.at) < retryTurnGap {
		return
	}
	a.mu.RLock()
	run := a.latestRuns[tid]
	var last harness.Message
	if th := a.threads[tid]; th != nil {
		if path := harness.SelectedBranchMessages(th); len(path) > 0 {
			last = path[len(path)-1]
		}
	}
	a.mu.RUnlock()
	id, resume := retryTarget(tid, last, run, a.generationFailure.Peek())
	if id == "" {
		return
	}
	a.lastRetryKey = retryTurnState{thread: tid, at: time.Now()}
	if resume {
		a.sendPrompt(i18n.T("sidebar.agent.failure.continue"))
		return
	}
	a.rerunMessage(id)
}

func retryTarget(tid string, last harness.Message, run *harness.Run, failure *turnFailure) (id string, resume bool) {
	if last.ID == "" || run != nil && run.Status == harness.RunRunning {
		return "", false
	}
	if failure != nil && failure.thread == tid && failure.retryID != "" {
		return failure.retryID, last.Role == "assistant" && failure.retryID == last.ID && retryTurnDidWork(last)
	}
	if last.Role == "user" {
		return last.ID, false
	}
	if last.Role != "assistant" || run == nil || run.MessageID != last.ID {
		return "", false
	}
	switch run.Status {
	case harness.RunError, harness.RunAborted, harness.RunInterrupted:
		return last.ID, retryTurnDidWork(last)
	}
	return "", false
}

func retryTurnDidWork(last harness.Message) bool {
	for _, part := range last.Parts {
		if (part.Type == harness.PartToolResult || part.Type == harness.PartToolCall) && !part.IsError && (part.State == "output-available" || part.State == "completed" || part.State == string(harness.ToolBackground)) {
			return true
		}
	}
	return false
}

func (a *Workspace) renderRetryStatus(tk chrome.Palette) {
	ctx := ui.Current()
	type progress struct {
		retry      *harness.RetryStatus
		compacting bool
	}
	ui.DynamicOn(func() progress {
		if !a.streamActive.Get() {
			return progress{}
		}
		r := a.streamRun.Get()
		if r == nil || r.ThreadID != a.activeThreadID.Get() || r.Status != harness.RunRunning {
			return progress{}
		}
		return progress{r.Retry, r.Compacting}
	}, func(p progress) {
		if p.compacting {
			ui.Text(i18n.T("sidebar.agent.compacting")).Style(s.FontSize(12), s.TextColor(tk.TextSecondary))
			return
		}
		r := p.retry
		if r == nil {
			return
		}
		seconds := func() int { return max(0, int((time.Until(r.RetryAt)+time.Second-1)/time.Second)) }
		left := ui.NewSignal(seconds())
		var cancel func()
		var tick func()
		tick = func() {
			if left.Peek() > 0 {
				cancel = ctx.After(time.Second, func() { left.Set(seconds()); tick() })
			}
		}
		tick()
		ui.OnCleanup(func() {
			if cancel != nil {
				cancel()
			}
		})
		ui.Text(func() string {
			msg := r.Message
			if r.StatusCode > 0 {
				msg = fmt.Sprintf("HTTP %d · %s", r.StatusCode, msg)
			}
			key := "sidebar.agent.retrying"
			if left.Get() > 0 {
				key = "sidebar.agent.retryWait"
			}
			return i18n.Tf(key, map[string]any{"reason": msg, "attempt": r.Attempt, "max": r.MaxAttempts, "seconds": left.Get()})
		}).Style(s.FontSize(12), s.TextColor(tk.TextSecondary), s.Padding(5, 8))
	})
}
