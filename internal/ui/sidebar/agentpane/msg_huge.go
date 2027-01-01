// Adapted from Alma desktop-native/internal/app. Copyright (c) 2025-2026 yetone.
// MIT, see THIRD_PARTY_LICENSES.md.
package agentpane

import (
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane/internal/markdown"
	"github.com/nexmoe/BeePlayer/internal/ui/streaminfo"
)

// msgRenderCap is the most of one text the chat lays out.
const msgRenderCap = 64 << 10

// msgCapText returns the start of s the chat lays out, and whether that is
// less than s: s itself up to msgRenderCap bytes, else its first
// msgRenderCap bytes cut after a line when one ends in the second half of
// them, and never inside a character.
func msgCapText(s string) (string, bool) {
	if len(s) <= msgRenderCap {
		return s, false
	}
	cut := msgRenderCap
	if i := strings.LastIndexByte(s[:cut], '\n'); i >= cut/2 {
		cut = i + 1
	}
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

// msgFullBlock is about the most of the text one row of the dialog lays out.
const msgFullBlock = 4 << 10

// msgFullBlocks cuts s into pieces of about max bytes that render alone as
// they would in the whole: at a blank line outside a code fence when there
// is one, else at a line's end (a fence then closed and reopened in the
// next piece), and a line longer than max at a character. Text outside
// code fences joins back to s.
func msgFullBlocks(s string, max int) []string {
	return msgBlocks(s, max, true)
}

// Raw tool output uses the same UTF-8 boundaries without adding fence markers.
func msgBlocks(s string, max int, markdown bool) []string {
	var out []string
	var cur strings.Builder
	fence, opener := "", "" // the open fence, and the line that opened it
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for len(s) > 0 {
		line := s
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			line = s[:i+1]
		}
		s = s[len(line):]
		t := strings.TrimLeft(line, " ")
		if f := msgFenceMark(t); markdown && f != "" {
			if fence == "" {
				fence, opener = f, strings.TrimRight(t, "\r\n")
			} else if strings.HasPrefix(t, fence) && strings.TrimSpace(strings.TrimLeft(t, fence[:1])) == "" {
				fence = ""
			}
		}
		inFence := fence != "" && msgFenceMark(t) == ""
		if len(line) > max && inFence && cur.Len() > 0 { // close the fence before the long line
			out = append(out, msgCloseFence(cur.String(), fence))
			cur.Reset()
		}
		for len(line) > max { // one line longer than a block: cut at a character
			flush()
			cut := max
			for cut > 0 && !utf8.RuneStart(line[cut]) {
				cut--
			}
			if inFence { // each piece a code block of its own
				out = append(out, opener+"\n"+line[:cut]+"\n"+fence+"\n")
			} else {
				out = append(out, line[:cut])
			}
			line = line[cut:]
			if len(line) <= max && inFence {
				cur.WriteString(opener + "\n")
			}
		}
		cur.WriteString(line)
		if cur.Len() >= max && fence == "" && strings.TrimSpace(line) == "" {
			flush()
		} else if cur.Len() >= 2*max && fence == "" {
			flush()
		} else if cur.Len() >= 4*max { // a fence too long to keep whole: close and reopen it
			out = append(out, msgCloseFence(cur.String(), fence))
			cur.Reset()
			cur.WriteString(opener + "\n")
		}
	}
	flush()
	return out
}

// msgCloseFence ends a piece cut inside a code block with its fence.
func msgCloseFence(head, fence string) string {
	if !strings.HasSuffix(head, "\n") {
		head += "\n"
	}
	return head + fence + "\n"
}

// msgFenceMark is the fence a line opens or closes (``` or ~~~, as long as
// it is), or "".
func msgFenceMark(t string) string {
	for _, ch := range []byte{'`', '~'} {
		n := 0
		for n < len(t) && t[n] == ch {
			n++
		}
		if n >= 3 {
			return t[:n]
		}
	}
	return ""
}

// msgFullDlgW is max-w-4xl: room for prose at its reading width.
const msgFullDlgW = 832

// Keep the preview independent of the original bytes used by Copy and Save.
// While a stream continues, a dialog displays the snapshot the user opened.
func msgHugeNote(full func() string, opts replyOptions) {
	tk := opts.palette()
	open := ui.NewSignal(false)
	ctx := ui.Current()
	var snapshot string
	ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Gap(9.75), s.Margin(6.5, 0, 0, 0)).Children(func() {
		ui.Text(func() string {
			text := full()
			shown, _ := msgCapText(text)
			return i18n.Tf("sidebar.agent.longMessage", map[string]any{"shown": streaminfo.Bytes(int64(len(shown))), "total": streaminfo.Bytes(int64(len(text)))})
		}).Style(s.FontSize(12), s.TextColor(tk.TextSecondary))
		ui.ButtonBase().Label(i18n.T("sidebar.agent.openFullText")).OnClick(func() {
			snapshot = full()
			open.Set(true)
		}).Style(s.Cursor(s.CursorPointer)).Children(func() {
			ui.Text(i18n.T("sidebar.agent.openFullText")).Style(s.FontSize(12), s.FontWeight(500), s.Underline(true), s.TextColor(tk.Accent))
		})
	})
	ui.DialogBase(open, func(back, panel ui.Element) {
		text := snapshot
		blocks := msgFullBlocks(text, msgFullBlock)
		idx := make([]int, len(blocks))
		for i := range idx {
			idx[i] = i
		}
		size := ctx.Size()
		back.Style(s.Background(s.RGBA(0, 0, 0, .46)))
		panel.Label(i18n.T("sidebar.agent.openFullText")).Style(s.Direction(s.Vertical), s.Background(tk.PopupBg), s.Radius(14), s.Overflow(s.Clip), s.Dynamic(func() s.Attr {
			sz := size.Get()
			return s.Of(s.Width(min(msgFullDlgW, sz.Width-24)), s.Height(sz.Height*.84))
		}))
		copied := ui.NewSignal(false)
		var cancel func()
		ui.OnCleanup(func() {
			if cancel != nil {
				cancel()
			}
			snapshot = ""
		})
		ui.Row().Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.Text(i18n.T("sidebar.agent.openFullText")).Style(s.FontSize(15), s.FontWeight(600), s.TextColor(tk.TextPrimary))
			ui.Text(streaminfo.Bytes(int64(len(text)))).Style(s.Grow(1), s.TextColor(tk.TextMuted), s.FontSize(12))
			ui.Button(func() string {
				if copied.Get() {
					return i18n.T("common.copied")
				}
				return i18n.T("common.copy")
			}).OnClick(func() {
				ctx.WriteClipboard(text)
				copied.Set(true)
				if cancel != nil {
					cancel()
				}
				cancel = ctx.After(1500*time.Millisecond, func() { copied.Set(false) })
			})
			if opts.OnSaveText != nil {
				ui.Button(i18n.T("sidebar.agent.export.saveTitle")).OnClick(func() { opts.OnSaveText(text) })
			}
			ui.Button(i18n.T("common.close")).OnClick(func() { open.Set(false) })
		})
		state := newReplyUIState()
		md := buildProseOptions(state, msgProseSize, opts)
		ui.List(idx, func(i int) int { return i }, func(i int, _ ui.ListRow) {
			source := agent.NormalizeMarkdownWithSeekLinks(opts.linkifyPaths(blocks[i]))
			ui.Column().Style(s.Width(s.Fill), s.Padding(0, 22.75, 13, 22.75)).Children(func() { markdown.View(source, md) })
		}).EstimatedRowHeight(650).Overscan(1).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
	})
}
