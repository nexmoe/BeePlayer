package agentpane

import (
	"math"
	"regexp"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent/markdownparser"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func (a *Workspace) replyShareRequest(th harness.Thread, msg harness.Message, run *harness.Run) agent.ShareCardRequest {
	sn := a.host.Snapshot().Peek()
	req := agent.ShareCardRequest{
		Title: ContextText(sn.DisplayTitle(true), 256), Cover: sn.Artwork,
		MarkdownBody: replyPlainText(msg, run), RunID: msg.RunID, Dark: true, LogoPNG: studio.BrandAppIconPNG(),
	}
	if req.RunID == "" && run != nil && run.MessageID == msg.ID {
		req.RunID = run.ID
	}
	// Use display metadata only. Playback locations may be signed URLs,
	// private network locations or local filenames with directory paths.
	artist, album := ContextText(sn.Artist, 120), ContextText(sn.Album, 120)
	req.SourceByline = artist
	if album != "" && !strings.EqualFold(album, artist) && !strings.EqualFold(album, req.Title) {
		if artist != "" {
			req.SourceByline += " · "
		}
		req.SourceByline += album
	}
	if msg.ThinkingMs > 0 {
		seconds := max(1, int(math.Round(float64(msg.ThinkingMs)/1000)))
		var units []string
		if seconds >= 60 {
			units = append(units, i18n.Tf("sidebar.agent.share.minutes", map[string]any{"count": seconds / 60}))
		}
		if seconds%60 != 0 {
			units = append(units, i18n.Tf("sidebar.agent.share.seconds", map[string]any{"count": seconds % 60}))
		}
		req.ThinkingLabel = i18n.Tf("sidebar.agent.share.thoughtFor", map[string]any{"duration": strings.Join(units, " ")})
		req.ThinkingIcon = agentIcon("brain")
	}
	for _, parent := range th.Messages {
		if msg.ParentID == "" || parent.ID != msg.ParentID || parent.Role != "user" {
			continue
		}
		text := strings.TrimSpace(parent.Text)
		// Older clients appended local file data directly to the question.
		if strings.HasPrefix(text, "[Attached file: ") {
			text = ""
		} else if prefix, _, ok := strings.Cut(text, "\n\n[Attached file: "); ok {
			text = prefix
		}
		autoPrompt := !th.FreeChat && th.PromptID != "" &&
			(text == th.PromptID || text == "$"+th.PromptID || text == skillDisplayLabel(th.PromptID))
		if text != "" && !autoPrompt {
			req.UserPrompt = a.sharePromptSpans(text)
		}
		break
	}
	a.mu.RLock()
	req.Artifacts = slices.DeleteFunc(slices.Clone(a.artifacts[th.ID]), func(art agent.ArtifactRef) bool { return art.RunID == "" || art.RunID != req.RunID })
	a.mu.RUnlock()
	// Avoid sharing local file locations even if the assistant repeats one.
	for _, m := range th.Messages {
		if m.Role != "user" {
			continue
		}
		for _, file := range messageFiles(m) {
			req.MarkdownBody = strings.ReplaceAll(req.MarkdownBody, file.Path, file.Name)
		}
	}
	return req
}

var shareMention = regexp.MustCompile("[$@][a-zA-Z0-9_-]+")

func (a *Workspace) sharePromptSpans(text string) []ui.Span {
	labels := map[string]string{}
	for _, option := range a.filteredMentionOptions("") {
		labels[option.InsertToken] = option.Label
	}
	var spans []ui.Span
	prev := 0
	for _, pos := range shareMention.FindAllStringIndex(text, -1) {
		label, ok := labels[text[pos[0]:pos[1]]]
		if !ok {
			continue
		}
		if prev < pos[0] {
			spans = append(spans, ui.Span{Text: text[prev:pos[0]]})
		}
		spans = append(spans, ui.Span{Text: label, Style: s.Of(s.Background(s.RGBA(255, 255, 255, .14)), s.Radius(5), s.Padding(1, 5), s.FontWeight(s.Medium))})
		prev = pos[1]
	}
	if prev < len(text) {
		spans = append(spans, ui.Span{Text: text[prev:]})
	}
	return spans
}

// The conversation's diagram renderer shapes text with the window font
// system. Snapshot diagrams on the UI thread before dispatching the poster.
func shareDiagrams(text string) map[string]*ui.Bitmap {
	if !strings.Contains(text, "mermaid") {
		return nil
	}
	doc := parser.Parse(text)
	out := map[string]*ui.Bitmap{}
	for i := 1; i < doc.Len(); i++ {
		if b := doc.Block(i); b.Kind != parser.CodeBlock || b.Language() != "mermaid" {
			continue
		}
		code := strings.TrimSuffix(doc.Lines(i), "\n")
		if out[code] != nil {
			continue
		}
		white := s.Hex("#ffffff")
		palette := merColors{fg: white, muted: white.Alpha(.7), line: white.Alpha(.7), arrow: white,
			fill: white.Alpha(.1), stroke: white.Alpha(.4), bg: s.RGBA(0, 0, 0, .35), accent: white}
		d, ok := parseAgentMermaid(code, palette)
		if !ok || d == nil || d.w <= 0 || d.h <= 0 {
			continue
		}
		const width = agent.ShareCardWidth - 64
		scale := min(float32(width)/d.w, float32(2*width)/d.h)
		w, h := int(math.Ceil(float64(d.w*scale))), int(math.Ceil(float64(d.h*scale)))
		img := ui.Render(func() {
			theme := ui.DarkTheme()
			theme.Background = s.Transparent
			ui.Current().SetTheme(theme)
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
				p.Transform(ui.Scaling(scale, scale), func() { d.draw(p, 0, 0) })
			})
		}, w, h, 2)
		out[code] = ui.NewBitmap(img)
	}
	return out
}

// Alma n3aPlainText, using presentation groups to keep consecutive deltas
// together while preserving a paragraph break across tools.
func replyPlainText(msg harness.Message, run *harness.Run) string {
	var prose []string
	for _, g := range presentationGroups(msg, run, false) {
		if g.Kind == agentGroupText && g.Part.ParentToolCallID == "" && g.Part.Text != "" {
			prose = append(prose, g.Part.Text)
		}
	}
	if len(prose) == 0 {
		return msg.Text
	}
	return strings.Join(prose, "\n\n")
}
