// Surface: assistant Markdown and the desktop file manager boundary.
package agentpane

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane/internal/markdown"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/internal/sidebartest"
)

func TestAgentMediaLinkClick(t *testing.T) {
	want := model.MediaLink{Query: "人生切割术"}
	var opened model.MediaLink
	a := New(Host{
		ChatScope:         "home",
		DisableAnimations: ui.NewSignal(true),
		OpenMediaLink:     func(link model.MediaLink) error { opened = link; return nil },
	})
	t.Cleanup(a.Close)
	opts := a.buildReplyOptions(ui.NewSignal(float32(740)), "")
	text := ui.NewSignal("[在 BeePlayer 搜索](" + want.URL() + ")")
	tt := ui.NewTester(func() {
		renderResponseBody(newReplyUIState(), "media-link", text, ui.NewSignal(true), nil, "", false, opts)
	}, 740, 360)
	t.Cleanup(tt.Close)
	tt.Advance(time.Second)
	if opened != (model.MediaLink{}) {
		t.Fatal("rendering a media link navigated before a click")
	}
	clickProseSubstring(t, tt, "在 BeePlayer 搜索", "在 BeePlayer 搜索", 14)
	if opened != want {
		t.Fatalf("opened %+v, want %+v", opened, want)
	}
	md := buildProseOptions(newReplyUIState(), 14, opts)
	if md.OnLink("beeplayer://open?url=https://example.org") || md.OnLink("beeplayer://search?q=A&q=B") {
		t.Fatal("reply accepted an unsupported or invalid navigation link")
	}
}

func TestAgentFileLinks(t *testing.T) {
	// Given an old relative link and a source folder produced in this conversation.
	svc := sidebartest.NewService(t, false)
	a := New(Host{ChatScope: "home", DisableAnimations: ui.NewSignal(true)})
	a.svc = svc
	t.Cleanup(a.Close)
	th, err := svc.CreateThread(t.Context(), "home", "Plugins")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(filepath.Dir(svc.ArtifactsDir), "sandbox", th.ID)
	folder := filepath.Join(dir, "movie dice")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(dir, "movie-dice.beeplugin")
	if err := os.WriteFile(pkg, []byte("archive"), 0600); err != nil {
		t.Fatal(err)
	}
	opts := a.buildReplyOptions(ui.NewSignal(float32(740)), th.ID)
	// Capture at the desktop boundary so the test never opens a real Finder window.
	var revealed string
	reveal := opts.OnRevealFile
	opts.OnRevealFile = func(path string) { revealed = path }
	text := ui.NewSignal("[安装包](./movie-dice.beeplugin)")
	done := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		renderResponseBody(newReplyUIState(), "demo", text, done, nil, "", false, opts)
	}, 740, 360)
	t.Cleanup(tt.Close)
	tt.Frame()
	done.Set(true)
	tt.Advance(time.Second)
	// When the user hovers over the streamed link and clicks it.
	r, ok := tt.Find("安装包")
	if !ok {
		t.Fatal(tt.Texts())
	}
	tt.MoveTo(ui.Point{X: r.X + 8, Y: r.Y + r.H/2})
	tt.Advance(time.Second)
	// Then both the tooltip and the file manager action use this exact absolute path.
	if !tt.HasText(pkg) {
		t.Errorf("missing absolute path in %q", tt.Texts())
	}
	clickProseSubstring(t, tt, "安装包", "安装包", 14)
	if revealed != pkg || !filepath.IsAbs(revealed) {
		t.Fatalf("revealed %q, want %q", revealed, pkg)
	}
	tt.SetSystemMenus(true)
	tt.RightClickAt(ui.Point{X: r.X + 8, Y: r.Y + r.H/2})
	tt.Frame()
	if err := tt.ChooseMenuItem(i18n.T("win.inspector.copyPath")); err != nil {
		t.Fatal(err)
	}
	if tt.Clipboard() != pkg {
		t.Fatalf("copied %q, want %q", tt.Clipboard(), pkg)
	}
	text.Set("[插件源码](movie%20dice/)")
	tt.Frame()
	clickProseSubstring(t, tt, "插件源码", "插件源码", 14)
	if revealed != folder {
		t.Fatalf("folder %q", revealed)
	}
	if _, err := os.Stat(pkg); err != nil {
		t.Fatalf("reading a link cleared the conversation's files: %v", err)
	}
	// A removed file should report its absolute path rather than silently doing nothing.
	if err := os.Remove(pkg); err != nil {
		t.Fatal(err)
	}
	reveal(pkg)
	if !strings.Contains(a.composerError.Peek(), pkg) {
		t.Fatalf("missing file error %q", a.composerError.Peek())
	}
}

func TestAgentFileLinkTargets(t *testing.T) {
	// Destination parsing also applies to thinking and messages loaded from history.
	dir := t.TempDir()
	path := filepath.Join(dir, "影片 #1.txt")
	uri := (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
	if runtime.GOOS == "windows" {
		uri = "file:///" + strings.TrimPrefix(uri, "file://")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	var revealed string
	opts := replyOptions{FileDir: dir, OnRevealFile: func(p string) { revealed = p }}
	for _, md := range []*markdown.Options{buildProseOptions(newReplyUIState(), 14, opts), buildThinkOptions(newReplyUIState(), opts)} {
		// Inline code paths should keep literal # and % characters.
		literal := filepath.Join(dir, "100% #1.txt")
		code, ok := md.CodeLink(literal)
		if !ok || !md.OnLink(code) || revealed != literal {
			t.Fatalf("inline path resolved to %q", revealed)
		}
		for _, input := range []string{"name", "./tool --help", "https://example.com"} {
			if _, ok := md.CodeLink(input); ok {
				t.Errorf("not a code path: %q", input)
			}
		}
		for dest, want := range map[string]string{
			uri + "?raw=1#L27":                      path,
			"./%E5%BD%B1%E7%89%87%20%231.txt:12:3":  path,
			filepath.Join(dir, "readme.md") + "#L3": filepath.Join(dir, "readme.md"),
			"archive.beeplugin":                     filepath.Join(dir, "archive.beeplugin"),
			"~/Downloads/a.zip":                     filepath.Join(home, "Downloads", "a.zip"),
			"file:///tmp/report%2520test.txt":       filepath.FromSlash("/tmp/report%20test.txt"),
		} {
			if runtime.GOOS == "windows" && strings.HasPrefix(dest, "file:///tmp/") {
				continue
			}
			revealed = ""
			if !md.OnLink(dest) || revealed != want {
				t.Errorf("%s revealed %q, want %q", dest, revealed, want)
			}
		}
		for _, dest := range []string{"https://example.com/a.zip", "mailto:name@example.org", "#header", "artifact://img", "../other/file.zip", "%2e%2e/other/file.zip", "file://remote/share/movie", "//server/share/file", `\\server\share\file`, "file:///tmp/%00bad", "javascript:bad()", "tel:1234", "file:relative", "./%zz"} {
			revealed = ""
			if md.OnLink(dest) || revealed != "" {
				t.Errorf("unexpected file handling for %q", dest)
			}
		}
	}
}
