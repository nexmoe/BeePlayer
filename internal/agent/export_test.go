package agent

import (
	"bytes"
	"image/png"
	"io/fs"
	"strings"
	"testing"
)

func TestEmbeddedSkills(t *testing.T) {
	fsys := EmbeddedSkillsFS()
	for _, name := range []string{"overview", "generate-faq", "create-mindmap", "bullet-points", "extract-statistics", "improve-grammar", "paraphrase-content", "translate", "article-rewrite", "video-story"} {
		data, err := fs.ReadFile(fsys, name+"/SKILL.md")
		if err != nil || !bytes.Contains(data, []byte("name: "+name+"\n")) {
			t.Errorf("embedded skill %s is missing or invalid: %v", name, err)
		}
	}
	refs, err := fs.Glob(fsys, "translate/references/*.txt")
	if err != nil || len(refs) != 12 {
		t.Fatalf("translation references = %v, %v", refs, err)
	}
	if _, err := fs.Stat(fsys, "translate/assets/VideoLingo-LICENSE"); err != nil {
		t.Fatal(err)
	}
	names := DefaultSidebarSkillNames()
	if strings.Join(names, ",") != "overview,generate-faq,create-mindmap" {
		t.Fatalf("sidebar defaults = %v", names)
	}
	names[0] = ""
	if DefaultSidebarSkillNames()[0] != "overview" {
		t.Fatal("modifying a return value changed later defaults")
	}
	for _, tc := range []struct{ locale, want string }{
		{"es-MX", "Español"}, {"zh-tw", "繁體中文"}, {"zh_Hant_HK", "繁體中文"}, {"zh-CN", "中文"},
		{"pt_BR", "Português"}, {"ja", "日本語"}, {"unsupported", "English"}, {"", "English"},
	} {
		if got := ResolvePromptUILanguage("Use {{uiLanguage}} / {{uiLanguage}}", tc.locale); got != "Use "+tc.want+" / "+tc.want {
			t.Errorf("%q resolved to %q", tc.locale, got)
		}
	}
}

func TestTranscriptRequirementDetection(t *testing.T) {
	for _, skill := range []string{"overview", "generate-faq", "create-mindmap", "bullet-points", "extract-statistics", "improve-grammar", "paraphrase-content", "translate", "article-rewrite", "video-story"} {
		if !SkillRequiresTranscript(skill) {
			t.Errorf("expected SkillRequiresTranscript(%q) = true", skill)
		}
		if !PromptRequiresTranscript("$" + skill) {
			t.Errorf("expected PromptRequiresTranscript($%s) = true", skill)
		}
	}
	if SkillRequiresTranscript("custom-visual-tool") {
		t.Errorf("unexpected SkillRequiresTranscript(custom-visual-tool) = true")
	}
	for _, prompt := range []string{
		"@transcript summarize",
		"please check @transcript，谢谢",
		"Run $overview for this video",
		"  $TRANSLATE to Chinese",
	} {
		if !PromptRequiresTranscript(prompt) {
			t.Errorf("expected PromptRequiresTranscript(%q) = true", prompt)
		}
	}
	for _, prompt := range []string{
		"",
		"Seek to 01:30",
		"Capture a frame at 10s",
		"What is the resolution of @video?",
		"Check @chapters please",
		"email@transcript.example.com",
		"price is $100",
	} {
		if PromptRequiresTranscript(prompt) {
			t.Errorf("expected PromptRequiresTranscript(%q) = false", prompt)
		}
	}
}

func TestFormatMarkdownExport(t *testing.T) {
	got := FormatMarkdownExport("Episode *one*", "https://example.test/v", "Thought for 3 seconds", "## Summary\n\nWhat happened.")
	want := "# Episode \\*one\\*\n\nSource: <https://example.test/v>\n\n*Thought for 3 seconds*\n\n## Summary\n\nWhat happened.\n"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if got := FormatMarkdownExport("", "", "", " Body "); got != "Body\n" {
		t.Fatalf("body-only export %q", got)
	}
}

func TestBuildPrintHTML(t *testing.T) {
	md := "## Summary\n\n**A reply** with [source](https://example.test/v) and `code`.\n\n| A | B |\n| -- | -- |\n| 1 | 2 |\n\n<script>alert(1)</script>\n\nInline <img onerror=\"alert(1)\"> [bad](javascript:alert(1)) ![missing](artifact://gone)\n\n![frame](data:image/png;base64,ZmFrZQ==)"
	got := BuildPrintHTML("A <clip>", "https://example.test/v?x=1&y=2", "Thought & replied", md, true)
	for _, want := range []string{
		"<!doctype html>", `class="dark"`, "<title>A &lt;clip&gt;</title>", "<h1>A &lt;clip&gt;</h1>",
		`href="https://example.test/v?x=1&amp;y=2"`, "Thought &amp; replied", "<h2>Summary</h2>",
		"<strong>A reply</strong>", "<code>code</code>", "<table>", "&lt;script&gt;alert(1)&lt;/script&gt;",
		"&lt;img", "missing", `src="data:image/png;base64,ZmFrZQ=="`, "</article></body></html>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	for _, unsafe := range []string{"<script>", "<img onerror", `href="javascript:`, `src="artifact:`} {
		if strings.Contains(got, unsafe) {
			t.Errorf("unsafe HTML %q", unsafe)
		}
	}
	if light := BuildPrintHTML("", "", "", "Only text", false); !strings.Contains(light, `class="light"`) || strings.Contains(light, "<header>") {
		t.Errorf("light export = %s", light)
	}
}

func TestRenderShareCardPNG(t *testing.T) {
	brief := ShareCardRequest{Title: "An overview", SourceURL: "https://example.test/source", ThinkingLabel: "Thought for 3 seconds", MarkdownBody: "**First point.**", Width: 540}
	base, err := RenderShareCardPNG(brief)
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := png.Decode(bytes.NewReader(base))
	if err != nil {
		t.Fatal(err)
	}
	long := brief
	long.MarkdownBody += "\n\n## Details\n\n" + strings.Repeat("A sentence that wraps onto multiple lines. ", 30)
	long.Dark = true
	data, err := RenderShareCardPNG(long)
	if err != nil {
		t.Fatal(err)
	}
	im, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if im.Bounds().Dx() != 540 || im.Bounds().Dy() <= baseline.Bounds().Dy() {
		t.Fatalf("card bounds = %v, brief = %v", im.Bounds(), baseline.Bounds())
	}
	bg := im.At(0, 20)
	var ink bool
	for y := 20; y < im.Bounds().Dy() && !ink; y++ {
		for x := 0; x < im.Bounds().Dx(); x++ {
			if im.At(x, y) != bg {
				ink = true
				break
			}
		}
	}
	if !ink || bg == baseline.At(0, 20) {
		t.Fatal("card should contain visible text and the dark theme")
	}
	if _, err := RenderShareCardPNG(ShareCardRequest{Width: 5000}); err == nil {
		t.Fatal("accepted excessive width")
	}
}
