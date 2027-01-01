// Surface: clicks on local paths in Agent replies, tables, and tool details.
package agentpane

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func TestAgentLocalReferences(t *testing.T) {
	// Given links to ordinary files and folders, including older replies without Markdown.
	dir := t.TempDir()
	for _, tc := range []struct{ name, body, visible, click, want string }{
		{"emphasized folder", "**See ./photos/**", "See ./photos/", "photos", "photos"},
		{"parentheses", "open (./photos/)", "open (./photos/)", "photos", "photos"},
		{"quoted code", "`\"./File Name.pdf\"`", "\"./File Name.pdf\"", "Name", "File Name.pdf"},
		{"quoted folder", "查看 “./My Notes/”", "查看 “./My Notes/”", "My Notes", "My Notes"},
		{"plain file", "导出到 ./out/片段.mov。", "导出到 ./out/片段.mov。", "片段", "out/片段.mov"},
		{"absolute folder", filepath.ToSlash(dir), filepath.ToSlash(dir), filepath.ToSlash(dir), "."},
		{"relative folder", "`output/captions`", "output/captions", "captions", "output/captions"},
		{"subtitle", "`notes.srt`", "notes.srt", "notes.srt", "notes.srt"},
		{"image link", "![截图](./images/picture.png)", "截图", "截图", "images/picture.png"},
		{"unnamed image", "![](./out/1.jpg)", "1.jpg", "1.jpg", "out/1.jpg"},
		{"no extension", "[日志](./output/trace)", "日志", "日志", "output/trace"},
		{"table folder", "| 结果 |\n|--|\n| [输出目录](./renders) |", "输出目录", "输出目录", "renders"},
		{"table paths", "| 结果 |\n|---|\n| [文档](readme) · [电影](clips/a.mp4) |", "文档 · 电影", "电影", "clips/a.mp4"},
		{"table code", "| 文件 |\n|---|\n| `output/` |", "output/", "output", "output"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The system file manager is the boundary. Do not activate the desktop in tests.
			var shown string
			opts := replyOptions{DisableAnim: true, FileDir: dir, OnRevealFile: func(path string) { shown = path }}
			tt := ui.NewTester(func() {
				renderResponseBody(newReplyUIState(), "reply", ui.NewSignal(tc.body), ui.NewSignal(true), nil, "", false, opts)
			}, 1000, 450)
			t.Cleanup(tt.Close)
			tt.Frame()
			// When the user clicks a path, only the selected item is revealed.
			clickProseSubstring(t, tt, tc.visible, tc.click, 14)
			if want := filepath.Join(dir, tc.want); shown != want {
				t.Fatalf("revealed %q, want %q", shown, want)
			}
		})
	}
}

func TestAgentPathsInToolResults(t *testing.T) {
	// Given a tool returning a directory without an extension and a literal path containing punctuation.
	dir := t.TempDir()
	file := filepath.Join(dir, "a #1 (100%).txt")
	var shown string
	opts := replyOptions{FileDir: dir, OnRevealFile: func(path string) { shown = path }}
	tt := ui.NewTester(func() {
		renderToolDetailBlock(harness.Part{Output: map[string]any{"directory": "exports", "path": file}}, opts)
	}, 1100, 400)
	t.Cleanup(tt.Close)
	tt.Frame()
	// When inspecting the tool output, either value can be revealed directly.
	clickProseSubstring(t, tt, "exports", "exp", 11.5)
	if shown != filepath.Join(dir, "exports") {
		t.Fatalf("directory %q", shown)
	}
	clickProseSubstring(t, tt, file, file[:3], 11.5)
	if shown != file {
		t.Fatalf("file %q", shown)
	}
	tt.SetSystemMenus(true)
	r, _ := tt.Find("exports")
	tt.RightClickAt(ui.Point{X: r.X + 8, Y: r.Y + r.H/2})
	tt.Frame()
	if err := tt.ChooseMenuItem(i18n.T("win.inspector.copyPath")); err != nil {
		t.Fatal(err)
	}
	if tt.Clipboard() != filepath.Join(dir, "exports") {
		t.Fatal(tt.Clipboard())
	}
}

func TestAgentPlainPathBoundaries(t *testing.T) {
	// Existing links, code examples, and URLs should never acquire a nested file link.
	md := "![remote](https://example.org/image.png) [./label](/tmp/target) https://example.com/a.txt\n\n`./a.txt`\n\n```sh\ncat /tmp/example\n```\n\n../elsewhere //remote/share 1/2"
	linkifyPaths := (replyOptions{FileDir: t.TempDir()}).linkifyPaths
	if got := linkifyPaths(md); got != md {
		t.Errorf("unexpected rewrite %q", got)
	}
	got := linkifyPaths("a ./one.txt, b ~/Movies/，c ./folder")
	if strings.Count(got, "](") != 3 || linkifyPaths(got) != got {
		t.Fatal(got)
	}
}

func TestAgentFileCardActions(t *testing.T) {
	// Given an export summary and an outstanding media settings request in one reply.
	dir := t.TempDir()
	var shown string
	var answer harness.UIResponse
	opts := replyOptions{FileDir: dir, OnRevealFile: func(p string) { shown = p }, OnUIRespond: func(_ string, r harness.UIResponse) { answer = r }}
	type obj = map[string]any
	pt := harness.Part{ToolName: "show_ui", ToolCallID: "export", Input: obj{"spec": obj{
		"type": "Stack", "title": "Export", "description": "See ./exports/",
		"children": []any{
			obj{"type": "InfoCard", "title": "Manifest", "description": "Read ./manifest.json", "items": []any{
				obj{"label": "Directory", "value": "finished"}, "./report.pdf",
			}},
			obj{"type": "AgentProgress", "progress": 75, "status": "Writing ./out/", "steps": []any{
				obj{"label": "./out/sound.wav", "done": true}, obj{"label": "./out/movie.mkv", "done": false},
			}},
			obj{"type": "MediaSettings", "description": "For ./out/movie.srt", "settings": []any{obj{"key": "subtitles", "label": "Subtitles", "value": true}}},
		},
	}}}
	tt := ui.NewTester(func() { renderStandaloneToolCard(newReplyUIState(), "msg", 0, pt, opts) }, 640, 900)
	t.Cleanup(tt.Close)
	tt.Frame()
	if !tt.HasText("75%") {
		t.Fatalf("missing export progress %q", tt.Texts())
	}
	// When the user inspects a folder, the manifest, and files named in the progress and settings cards.
	for _, tc := range []struct{ text, token, want string }{
		{"See ./exports/", "exports", "exports"},
		{"Read ./manifest.json", "manifest", "manifest.json"},
		{"finished", "fin", "finished"},
		{"• ./report.pdf", "report", "report.pdf"},
		{"Writing ./out/", "out", "out"},
		{"./out/sound.wav", "sound", "out/sound.wav"},
		{"./out/movie.mkv", "movie", "out/movie.mkv"},
		{"For ./out/movie.srt", "movie", "out/movie.srt"},
	} {
		shown = ""
		clickProseSubstring(t, tt, tc.text, tc.token, 12.5)
		if shown != filepath.Join(dir, tc.want) || answer.Action != "" {
			t.Fatalf("%s revealed %q, action %q", tc.text, shown, answer.Action)
		}
	}
	// Then only explicitly applying the settings answers the pending request.
	if err := tt.Click(i18n.T("sidebar.agent.ui.apply")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if answer.Action != "accept" || answer.RequestID != "export" {
		t.Fatalf("response %+v", answer)
	}
}

func TestAgentFileApproval(t *testing.T) {
	// Given a pending external request with both an input file and a target directory.
	dir := t.TempDir()
	var decision harness.ApprovalDecision
	var shown string
	opts := replyOptions{FileDir: dir, OnRevealFile: func(p string) { shown = p }, OnDecideTool: func(d harness.ApprovalDecision) { decision = d }}
	pt := harness.Part{ToolCallID: "transcode", ToolName: "mcp__media__transcode",
		Input:    map[string]any{"file": "source.mp4"},
		Approval: &harness.ApprovalRequest{Reason: "Write to ./edited/"}}
	tt := ui.NewTester(func() { renderInlineApprovalCard(newReplyUIState(), pt, opts) }, 580, 340)
	t.Cleanup(tt.Close)
	tt.Frame()
	// When inspecting a path inside the card, then approval must remain undecided.
	clickProseSubstring(t, tt, "Write to ./edited/", "edited", 12.5)
	if shown != filepath.Join(dir, "edited") {
		t.Fatal(shown)
	}
	clickProseSubstring(t, tt, "source.mp4", "source", 11.5)
	if shown != filepath.Join(dir, "source.mp4") || decision.Action != "" {
		t.Fatal(shown, decision)
	}
	if err := tt.Click(i18n.T("sidebar.agent.approval.deny")); err != nil {
		t.Fatal(err)
	}
	if decision.Action != harness.ApprovalDeny {
		t.Fatal(decision)
	}
}

func TestAgentMixedTableLinks(t *testing.T) {
	// Given local and non-file destinations in the same answer.
	dir := t.TempDir()
	md := "| Reference |\n| --- |\n| **[jump](beeplayer://seek?t=22)** |\n| [docs](https://example.org) |\n| [folder](./reports/) |\n| [blocked](javascript:bad) |\n| `literal` |"
	var pos float64
	var shown string
	opts := replyOptions{DisableAnim: true, FileDir: dir,
		OnSeek: func(v float64) { pos = v }, OnRevealFile: func(p string) { shown = p }}
	tt := ui.NewTester(func() {
		renderResponseBody(newReplyUIState(), "r", ui.NewSignal(md), ui.NewSignal(true), nil, "", false, opts)
	}, 800, 500)
	t.Cleanup(tt.Close)
	tt.Frame()
	// When following non-file links, only the seek and browser callbacks should fire.
	for _, label := range []string{"jump", "docs", "blocked", "literal"} {
		clickProseSubstring(t, tt, label, label, 13.5)
	}
	if opened := tt.OpenedURLs(); pos != 22 || len(opened) != 1 || opened[0] != "https://example.org" || shown != "" {
		t.Fatalf("seek %v, URLs %v, file %q", pos, opened, shown)
	}
	// Then the folder's context menu should reveal its absolute path.
	clickProseSubstring(t, tt, "folder", "folder", 13.5)
	if shown != filepath.Join(dir, "reports") {
		t.Fatal(shown)
	}
	shown = ""
	tt.SetSystemMenus(true)
	r, ok := tt.Find("folder")
	if !ok {
		t.Fatal(tt.Texts())
	}
	tt.RightClickAt(ui.Point{X: r.X + 16, Y: r.Y + r.H/2})
	tt.Frame()
	if err := tt.ChooseMenuItem(i18n.T("osd.revealInFileManager")); err != nil {
		t.Fatal(err)
	}
	if shown != filepath.Join(dir, "reports") {
		t.Fatal(shown)
	}
}

func TestAgentHistoricalFileCards(t *testing.T) {
	// Given previously saved cards with the older uiSpec and items formats.
	dir := t.TempDir()
	type obj = map[string]any
	summary := harness.Part{ToolName: "show_ui", Input: obj{"uiSpec": obj{
		"title": "Report", "description": "From ./legacy/ and ./source/.",
		"items": []any{obj{"label": "Docs", "value": "https://example.org"}, obj{"label": "Path", "value": "file://remote/share/movie"}},
	}}}
	stack := harness.Part{ToolName: "show_ui", Input: obj{"type": "Stack", "items": []any{
		obj{"type": "AgentProgress", "title": "Reading ./index", "description": "Scan ./records/", "progress": 0.5},
		obj{"type": "MediaSettings", "title": "Audio ./media/"},
	}}}
	var shown string
	opts := replyOptions{FileDir: dir, OnRevealFile: func(p string) { shown = p }}
	tt := ui.NewTester(func() {
		state := newReplyUIState()
		ui.Column().Children(func() {
			renderStandaloneToolCard(state, "m", 0, summary, opts)
			renderStandaloneToolCard(state, "m", 1, stack, opts)
		})
	}, 700, 850)
	t.Cleanup(tt.Close)
	tt.Frame()
	// When clicking a directory inside a sentence or a historical card's title.
	for _, tc := range []struct{ text, token string }{
		{"From ./legacy/ and ./source/.", "source"},
		{"Reading ./index", "index"},
		{"Scan ./records/", "records"},
		{"Audio ./media/", "media"},
	} {
		clickProseSubstring(t, tt, tc.text, tc.token, 12.5)
		if shown != filepath.Join(dir, tc.token) {
			t.Fatal(shown, tt.Texts())
		}
	}
	// Then remote file URIs remain inert and web destinations go to the browser.
	shown = ""
	clickProseSubstring(t, tt, "file://remote/share/movie", "remote", 12.5)
	clickProseSubstring(t, tt, "https://example.org", "example", 12.5)
	if urls := tt.OpenedURLs(); shown != "" || len(urls) != 1 || urls[0] != "https://example.org" {
		t.Fatal(shown, urls)
	}
}
