// Adapted from Alma desktop-native/internal/app. Copyright (c) 2025-2026 yetone.
// MIT, see THIRD_PARTY_LICENSES.md.
// messages_tool.go, w6_diff.go, w6_tooloutput.go and mainpane.go.
package agentpane

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane/internal/markdown"
	"github.com/nexmoe/BeePlayer/internal/ui/streaminfo"
)

// msgDiffShaped reports whether an Edit or Write input is the text-replace
// kind a diff can show (tool.tsx isEditToolInput / isWriteToolInput). The
// hashline Edit ({path, edits: [{op, pos, lines}]}, Settings → Chat →
// Hashline edit mode) names lines by tag and carries no old text: as a
// diff it drew nothing, and its row, open from the start, seemed not to
// answer a click. Like Electron, it shows its arguments and result.
// A call still streaming in has no keys yet and stays a diff.
func msgDiffShaped(in map[string]any) bool {
	for _, k := range []string{"file_path", "old_string", "new_string", "content"} {
		if _, ok := in[k]; ok {
			return true
		}
	}
	_, edits := in["edits"]
	_, path := in["path"]
	return !edits && !path
}
func msgJoin(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "\n" + b
}

// ---- the diff ----

type msgDiffLine struct {
	op   byte // ' ', '-', '+'
	old  int
	new  int
	text string
}

// msgLineDiff is a line LCS diff, old and new lines numbered apart.
func msgLineDiff(a, b string) []msgDiffLine {
	var x, y []string
	if a != "" {
		x = strings.Split(a, "\n")
	}
	if b != "" {
		y = strings.Split(b, "\n")
	}
	n, m := len(x), len(y)
	if n*m > 4_000_000 {
		// Too big to align: all out, all in.
		var out []msgDiffLine
		for i, s := range x {
			out = append(out, msgDiffLine{op: '-', old: i + 1, text: s})
		}
		for j, s := range y {
			out = append(out, msgDiffLine{op: '+', new: j + 1, text: s})
		}
		return out
	}
	t := make([][]int32, n+1)
	for i := range t {
		t[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if x[i] == y[j] {
				t[i][j] = t[i+1][j+1] + 1
			} else {
				t[i][j] = max(t[i+1][j], t[i][j+1])
			}
		}
	}
	var out []msgDiffLine
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && x[i] == y[j]:
			out = append(out, msgDiffLine{op: ' ', old: i + 1, new: j + 1, text: x[i]})
			i++
			j++
		case j < m && (i == n || t[i][j+1] > t[i+1][j]):
			out = append(out, msgDiffLine{op: '+', new: j + 1, text: y[j]})
			j++
		default:
			out = append(out, msgDiffLine{op: '-', old: i + 1, text: x[i]})
			i++
		}
	}
	return out
}

// ---- Arguments and Result ----

var msgCodeLikeKey = map[string]bool{"code": true, "script": true, "source": true, "content": true, "sql": true, "query": true,
	"patch": true, "diff": true, "body": true, "html": true, "css": true, "svg": true, "markdown": true, "md": true, "template": true, "prompt": true}

func msgArgLanguage(key, hint string) string {
	switch k := strings.ToLower(key); k {
	case "code", "script", "source":
		if hint != "" {
			return hint
		}
		return "typescript"
	case "sql", "query":
		return "sql"
	case "patch", "diff":
		return "diff"
	case "html", "css", "markdown":
		return k
	case "svg":
		return "xml"
	case "md":
		return "markdown"
	}
	if hint != "" {
		return hint
	}
	return "plaintext"
}

// msgBashMax is how much of a command's output its card lays out: the
// end, where a build or test run says how it went. Laying out megabytes
// of log as one text took seconds a frame and hundreds of MB.
const msgBashMax = 64 << 10

// msgBashTail is out's last msgBashMax bytes from a line start, and how
// many bytes came before them.
func msgBashTail(out string) (string, int) {
	if len(out) <= msgBashMax {
		return out, 0
	}
	i := len(out) - msgBashMax
	if j := strings.IndexByte(out[i:], '\n'); j >= 0 && j < 4096 {
		i += j + 1
	} else {
		for i < len(out) && !utf8.RuneStart(out[i]) {
			i++
		}
	}
	return out[i:], i
}

// w6DiffExt is getLanguageFromPath's map, by the part after the last dot:
// anything else is 'text' (wrapped, unhighlighted).
var w6DiffExt = map[string]string{
	"js": "js", "jsx": "js", "ts": "ts", "tsx": "ts", "py": "py", "rb": "rb", "go": "go", "rs": "rs",
	"java": "java", "kt": "kt", "swift": "swift", "c": "c", "cpp": "cpp", "h": "c", "hpp": "cpp",
	"cs": "cs", "php": "php", "html": "html", "css": "css", "scss": "css", "sass": "css", "less": "css",
	"json": "json", "yaml": "yaml", "yml": "yaml", "xml": "xml", "md": "markdown", "sql": "sql",
	"sh": "sh", "bash": "sh", "zsh": "sh", "ps1": "ps1", "dockerfile": "Dockerfile", "toml": "toml",
	"ini": "toml", "vim": "vim", "lua": "lua", "r": "r", "scala": "scala", "clj": "clj", "ex": "ex",
	"exs": "ex", "erl": "erl", "hs": "hs", "ml": "ml", "fs": "fs", "graphql": "graphql", "gql": "graphql",
	"vue": "vue", "svelte": "svelte",
}

type w6DiffLine struct {
	op   byte // ' ', '-', '+'
	num  int
	text string
}

// w6DiffLines is EditToolDiff's line walk over a line diff: removals
// before additions in each change, both counters from start, an
// unchanged line numbered by the old file.
func w6DiffLines(old, nw string, start int) ([]w6DiffLine, int) {
	raw := msgLineDiff(strings.TrimSuffix(old, "\n"), strings.TrimSuffix(nw, "\n"))
	out := make([]w6DiffLine, 0, len(raw))
	o, n, maxCols := start, start, 0
	for i := 0; i < len(raw); {
		if raw[i].op == ' ' {
			out = append(out, w6DiffLine{' ', o, raw[i].text})
			o++
			n++
			i++
			continue
		}
		j := i
		for j < len(raw) && raw[j].op != ' ' {
			j++
		}
		for k := i; k < j; k++ {
			if raw[k].op == '-' {
				out = append(out, w6DiffLine{'-', o, raw[k].text})
				o++
			}
		}
		for k := i; k < j; k++ {
			if raw[k].op == '+' {
				out = append(out, w6DiffLine{'+', n, raw[k].text})
				n++
			}
		}
		i = j
	}
	for _, l := range out {
		maxCols = max(maxCols, len([]rune(artExpandTabs(l.text))))
	}
	return out, maxCols
}

const artCodeTab = 8

func artExpandTabs(s string) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	var b strings.Builder
	col := 0
	for _, r := range s {
		if r == '\t' {
			n := artCodeTab - col%artCodeTab
			b.WriteString(strings.Repeat(" ", n))
			col += n
			continue
		}
		b.WriteRune(r)
		col++
	}
	return b.String()
}

type toolACPDiff struct {
	Path    string `json:"path"`
	OldText string `json:"oldText"`
	NewText string `json:"newText"`
}

func toolACPDiffsOf(out json.RawMessage) []toolACPDiff {
	type item struct {
		Type string `json:"type"`
		toolACPDiff
	}
	var list []item
	if json.Unmarshal(out, &list) != nil {
		var one item
		if json.Unmarshal(out, &one) != nil {
			return nil
		}
		list = []item{one}
	}
	var r []toolACPDiff
	for _, it := range list {
		if it.Type == "diff" && it.NewText != "" {
			r = append(r, it.toolACPDiff)
		}
	}
	return r
}

const (
	w6LargeOutput     = 8_000  // LARGE_OUTPUT_CHAR_THRESHOLD
	w6VeryLargeOutput = 50_000 // VERY_LARGE_OUTPUT_THRESHOLD
	w6OutputPreview   = 2_000  // PREVIEW_LENGTH
)

// w6Prefix is s's first n bytes, cut on a rune boundary.
func w6Prefix(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := n
	for i > 0 && i < len(s) && s[i]&0xC0 == 0x80 {
		i--
	}
	return s[:i]
}

// Prefer the specialized view only when the input has its contract.
// In particular hashline edits have line tags instead of old and new text.
func msgToolDetail(pt harness.Part, opts replyOptions) bool {
	in := asStringMap(pt.Input)
	switch strings.ToLower(pt.ToolName) {
	case "bash", "shell", "run_command", "terminal", "exec", "run_script":
		cmd, _ := in["command"].(string)
		out, plain := pt.Output.(string)
		if !plain {
			obj := asStringMap(pt.Output)
			out = msgJoin(asString(obj["stdout"]), asString(obj["stderr"]))
			if pt.Output != nil && out == "" {
				out = asString(obj["output"])
				if out == "" {
					return false
				}
			}
		}
		if cmd == "" && out == "" {
			return false
		}
		msgBashBare(cmd, out, pt.ErrorText, opts)
		return true
	case "edit", "write":
		if !msgDiffShaped(in) {
			return false
		}
		path := asString(in["file_path"])
		if path == "" {
			path = asString(in["path"])
		}
		old, ok1 := in["old_string"].(string)
		nw, ok2 := in["new_string"].(string)
		if strings.EqualFold(pt.ToolName, "Write") {
			old, ok1 = "", true
			nw, ok2 = in["content"].(string)
		}
		if !ok1 || !ok2 {
			return false
		}
		start := 1
		if n, ok := asFloat(asStringMap(pt.Output)["start_line"]); ok && n > 0 {
			start = int(n)
		}
		w6EditBlock(path, old, nw, start, opts)
		if pt.ErrorText != "" {
			opts.pathText(pt.ErrorText).Style(s.TextColor(opts.palette().Danger))
		}
		return true
	}
	return false
}

func msgBashBare(cmd, out, errText string, opts replyOptions) {
	tk := opts.palette()
	mono := func(text string, color s.Color) {
		opts.pathText(text).Style(s.Font("monospace"), s.FontSize(11.5), s.LineHeight(1.5), s.TextColor(color))
	}
	ui.Column().Selectable().Style(s.Width(s.Fill), s.Margin(3.25, 0), s.Radius(8), s.BorderWidth(1), s.BorderColor(tk.Border.Alpha(.6)), s.Background(tk.Tint(.03)), s.Overflow(s.Clip)).Children(func() {
		if cmd != "" {
			ui.Column().Style(s.Padding(6.5, 9.75)).Children(func() { mono("$ "+cmd, tk.TextPrimary.Alpha(.9)) })
		}
		if out != "" {
			shown, cut := msgBashTail(out)
			ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(234), s.BorderWidth(1, 0, 0, 0), s.BorderColor(tk.Hairline), s.Padding(6.5, 9.75)).Children(func() {
				if cut > 0 {
					mono(i18n.Tf("sidebar.agent.omittedOutput", map[string]any{"size": streaminfo.Bytes(int64(cut))}), tk.TextMuted)
				}
				mono(shown, tk.TextSecondary)
			})
		}
		if errText != "" {
			ui.Column().Style(s.Padding(6.5, 9.75)).Children(func() { mono(errText, tk.Danger) })
		}
	})
}

func w6EditBlock(path, old, nw string, start int, opts replyOptions) {
	tk := opts.palette()
	lines, cols := w6DiffLines(old, nw, start)
	lang := w6DiffExt[strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))]
	wrap := (lang == "" || lang == "markdown") && len(lines) <= 400
	ui.Column().Style(s.Width(s.Fill), s.Padding(3.25, 0), s.Gap(3.25)).Children(func() {
		if path != "" {
			opts.payloadText("path", path, 0).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(tk.TextMuted))
		}
		if len(lines) == 0 {
			return
		}
		const rowH = 18
		const gutter = 45.5
		row := func(l w6DiffLine) {
			bg, fg, mark := s.Transparent, tk.TextMuted, ""
			switch l.op {
			case '-':
				bg, fg, mark = s.Hex("#b17d78").Alpha(.15), tk.Danger, "-"
			case '+':
				bg, fg, mark = s.Hex("#87ae8d").Alpha(.15), almaSageGreen, "+"
			}
			ui.Row().Style(s.Width(s.Fill), s.MinHeight(rowH), s.Background(bg), s.Font("monospace"), s.FontSize(11.5), s.LineHeight(rowH/11.5), s.Align(s.Start)).Children(func() {
				ui.Row().Unselectable().Style(s.Width(gutter), s.NoShrink(true), s.Background(tk.Tint(.04)), s.Justify(s.End), s.Padding(0, 6.5), s.Gap(4), s.TextColor(fg)).Children(func() {
					ui.Text(fmt.Sprint(l.num))
					ui.Text(mark)
				})
				ui.Spans(almaHighlightSpans(artExpandTabs(l.text), lang, tk.Dark)).Style(s.NoWrap(!wrap), s.Grow(1), s.MinWidth(0)).Selectable()
			})
		}
		box := s.Of(s.Width(s.Fill), s.Radius(8), s.BorderWidth(1), s.BorderColor(tk.Hairline), s.Background(tk.Tint(.04)))
		if wrap {
			ui.ScrollView().Style(box, s.MaxHeight(20*rowH)).Children(func() {
				for _, l := range lines {
					row(l)
				}
			})
			return
		}
		size := ui.Current().ShapeText("0", s.Of(s.Font("monospace"), s.FontSize(11.5)), 0).Width
		ids := make([]int, len(lines))
		for i := range ids {
			ids[i] = i
		}
		ui.Column().Style(box, s.Overflow(s.ScrollX)).Children(func() {
			ui.List(ids, func(i int) int { return i }, func(i int, _ ui.ListRow) { row(lines[i]) }).RowHeight(rowH).
				Style(s.Width(s.Fill), s.MinWidth(float32(cols)*size+gutter+8), s.Height(float32(min(len(lines), 20))*rowH))
		})
	})
}

func toolOutput(pt harness.Part, opts replyOptions) {
	out := formatPayloadValue(pt.Output)
	if strings.Contains(out, `"diff"`) {
		if changes := toolACPDiffsOf([]byte(out)); len(changes) > 0 {
			for _, change := range changes {
				w6EditBlock(change.Path, change.OldText, change.NewText, 1, opts)
			}
			return
		}
	}
	if strings.EqualFold(pt.ToolName, "skill") {
		if text, ok := pt.Output.(string); ok {
			size := ui.Current().Size()
			ui.ScrollView().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr { return s.MaxHeight(size.Get().Height * .6) })).Children(func() {
				state := newReplyUIState()
				shown, cut := msgCapText(text)
				markdown.View(opts.linkifyPaths(shown), buildProseOptions(state, 12, opts))
				if cut {
					msgHugeNote(func() string { return text }, opts)
				}
			})
			return
		}
	}
	if len(out) > w6LargeOutput {
		w6LargeResult(out, opts)
		return
	}
	// Keep file references and URLs directly accessible on flat tool outputs.
	for k, v := range asStringMap(pt.Output) {
		str, ok := v.(string)
		if ok && (isPathKey(k) || ui.SafeToOpen(str) || pathToken.MatchString(str)) {
			renderStructuredPayload(pt.Output, opts)
			return
		}
	}
	if _, ok := pt.Output.(string); ok && (pathToken.MatchString(out) || ui.SafeToOpen(out)) {
		opts.payloadText("", out, 0)
		return
	}
	msgCodeBox(out, "json", opts)
}

func msgCodeBox(text, lang string, opts replyOptions) {
	shown, cut := msgCapText(text)
	ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(260), s.Padding(9.75), s.Background(opts.palette().Tint(.04)), s.Radius(6)).Children(func() {
		ui.Spans(almaHighlightSpans(shown, lang, opts.palette().Dark)).Style(s.Font("monospace"), s.FontSize(11.5), s.LineHeight(1.625))
	})
	if cut {
		msgHugeNote(func() string { return text }, opts)
	}
}

func w6LargeResult(text string, opts replyOptions) {
	full := ui.NewSignal(false)
	size := ui.Current().Size()
	tk := opts.palette()
	output := ui.Column().Style(s.Width(s.Fill), s.Gap(6.5))
	output.Children(func() {
		ui.Show(full, func() {
			blocks := msgBlocks(text, msgFullBlock, false)
			ids := make([]int, len(blocks))
			for i := range ids {
				ids[i] = i
			}
			ui.List(ids, func(i int) int { return i }, func(i int, _ ui.ListRow) {
				opts.pathText(blocks[i]).Style(s.Font("monospace"), s.FontSize(11.5), s.LineHeight(1.625), s.Width(s.Fill))
			}).EstimatedRowHeight(400).Style(s.Width(s.Fill), s.Dynamic(func() s.Attr { return s.Height(size.Get().Height * .6) }))
		}, func() {
			h := float32(156)
			if len(text) > w6VeryLargeOutput {
				h = 104
			}
			ui.Column().Style(s.MaxHeight(h), s.Overflow(s.Clip)).Children(func() {
				opts.pathText(w6Prefix(text, w6OutputPreview)).Style(s.Font("monospace"), s.FontSize(11.5), s.LineHeight(1.625))
			})
		})
		ui.Row().Style(s.Align(s.Center), s.Wrap(true), s.Width(s.Fill), s.Justify(s.SpaceBetween)).Children(func() {
			col := tk.TextMuted
			if len(text) > w6VeryLargeOutput {
				col = s.Hex("#b28a71")
			}
			ui.Text(streaminfo.Bytes(int64(len(text)))).Style(s.FontSize(11.5), s.TextColor(col))
			ui.Button(func() string {
				if full.Get() {
					return i18n.T("sidebar.agent.hideOutput")
				}
				if len(text) > w6VeryLargeOutput {
					return i18n.T("sidebar.agent.showLargeOutput")
				}
				return i18n.T("sidebar.agent.showOutput")
			}).OnClick(func() {
				opts.beforeFold(output)
				full.Set(!full.Peek())
			})
		})
	})
}
