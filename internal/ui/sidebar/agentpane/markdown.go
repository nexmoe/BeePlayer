// Adapted from Alma desktop-native/internal/app (messages_markdown.go, messages_row.go).
// Copyright (c) 2025-2026 yetone (MIT License).

package agentpane

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/syntax"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/agent/markdownparser"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane/internal/markdown"
)

// ---- Artifact Async Bitmap Cache ----

type agentArtifactImageState struct {
	once   sync.Once
	path   *ui.Signal[string]
	bitmap *ui.Signal[*ui.Bitmap]
}

func (st *replyUIState) loadArtifactBitmap(path string) *ui.Signal[*ui.Bitmap] {
	return st.cachedBitmap(strings.TrimSpace(path), nil).bitmap
}

func (st *replyUIState) messageBitmap(att harness.ImageAttachment, arts map[string]agent.ArtifactRef) *agentArtifactImageState {
	var names []string
	if len(att.SliceIDs) > 1 && len(att.SliceIDs) <= joinMost {
		for _, id := range att.SliceIDs {
			part := arts[id]
			if part.FilePath == "" || filepath.Dir(part.FilePath) != filepath.Dir(att.FilePath) || part.Width != att.Width || part.Height != att.Height || part.Width > joinShort || part.Height > joinShort {
				names = nil
				break
			}
			names = append(names, filepath.Base(part.FilePath))
		}
	}
	if len(att.SliceIDs) > 1 && len(names) == 0 {
		return nil
	}
	return st.cachedBitmap(att.FilePath, names)
}

func (st *replyUIState) cachedBitmap(path string, parts []string) *agentArtifactImageState {
	if path == "" {
		return &agentArtifactImageState{bitmap: ui.NewSignal[*ui.Bitmap](nil), path: ui.NewSignal("")}
	}
	key := path
	if len(parts) > 1 {
		key += "\x00" + strings.Join(parts, ",")
	}
	st.mu.Lock()
	entry, ok := st.artifactImages[key]
	if !ok {
		entry = &agentArtifactImageState{
			bitmap: ui.NewSignal[*ui.Bitmap](nil), path: ui.NewSignal(path),
		}
		st.artifactImages[key] = entry
	}
	st.mu.Unlock()

	entry.once.Do(func() {
		ctx := ui.Current()
		go func() {
			resolved, bmp := decodeMessageBitmap(path, parts)
			ctx.Post(func() { entry.path.Set(resolved); entry.bitmap.Set(bmp) })
		}()
	})
	return entry
}

// An empty path signals that the bubble should show the individual slices.
func decodeMessageBitmap(path string, parts []string) (string, *ui.Bitmap) {
	if len(parts) > 1 {
		root := filepath.Dir(path)
		rel, err := joinedFile(root, parts)
		if err != nil {
			return "", nil
		}
		path = filepath.Join(root, rel)
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return "", nil
	}
	bmp, err := ui.DecodeBitmap(data)
	if err != nil || bmp == nil {
		return "", nil
	}
	return path, bmp
}

type agentStreamPartState struct {
	textSig *ui.Signal[string]
	doneSig *ui.Signal[bool]
}

func (st *replyUIState) streamPartState(key, initialText string, initialDone bool) *agentStreamPartState {
	st.mu.Lock()
	defer st.mu.Unlock()
	sp, ok := st.streamParts[key]
	if !ok {
		sp = &agentStreamPartState{
			textSig: ui.NewSignal(initialText),
			doneSig: ui.NewSignal(initialDone),
		}
		st.streamParts[key] = sp
	}
	return sp
}

// ---- Alma Calm-Article Prose Theme & Options ----

// buildCodeColors constructs Alma's low-chroma syntax palette for ui/syntax
// code highlighting in dark or light mode.
func buildCodeColors(dark bool) *markdown.CodeColors {
	if !dark {
		cc := &markdown.CodeColors{
			Text: s.Hex("#24292F"),
		}
		set := func(hex string, kinds ...syntax.TokenKind) {
			col := s.Hex(hex)
			for _, k := range kinds {
				cc.Tokens[k] = markdown.TokenStyle{Color: col}
			}
		}
		set("#24292F", syntax.TokenText, syntax.TokenType, syntax.TokenVariable, syntax.TokenProperty,
			syntax.TokenOperator, syntax.TokenPunctuation, syntax.TokenAttribute)
		set("#5A4FCF", syntax.TokenKeyword, syntax.TokenFunction, syntax.TokenTag, syntax.TokenMeta)
		set("#2E7D32", syntax.TokenString, syntax.TokenEscape, syntax.TokenRegexp, syntax.TokenInserted)
		set("#9A6700", syntax.TokenNumber, syntax.TokenConstant)
		set("#6E7781", syntax.TokenComment)
		set("#CF222E", syntax.TokenDeleted, syntax.TokenInvalid)
		set("#0969DA", syntax.TokenHeading, syntax.TokenLink, syntax.TokenCode)
		cc.Tokens[syntax.TokenHeading].Bold = true
		cc.Tokens[syntax.TokenStrong].Bold = true
		cc.Tokens[syntax.TokenEmphasis].Italic = true
		return cc
	}
	cc := &markdown.CodeColors{
		Text: s.Hex("#D6D6D6"),
	}
	set := func(hex string, kinds ...syntax.TokenKind) {
		col := s.Hex(hex)
		for _, k := range kinds {
			cc.Tokens[k] = markdown.TokenStyle{Color: col}
		}
	}
	set("#D6D6D6", syntax.TokenText, syntax.TokenType, syntax.TokenVariable, syntax.TokenProperty,
		syntax.TokenOperator, syntax.TokenPunctuation, syntax.TokenAttribute)
	set("#A7AADE", syntax.TokenKeyword, syntax.TokenFunction, syntax.TokenTag, syntax.TokenMeta)
	set("#9DBF98", syntax.TokenString, syntax.TokenEscape, syntax.TokenRegexp, syntax.TokenInserted)
	set("#CFAE74", syntax.TokenNumber, syntax.TokenConstant)
	set("#999999", syntax.TokenComment)
	set("#E08E8B", syntax.TokenDeleted, syntax.TokenInvalid)
	set("#79C0FF", syntax.TokenHeading, syntax.TokenLink, syntax.TokenCode)
	cc.Tokens[syntax.TokenHeading].Bold = true
	cc.Tokens[syntax.TokenStrong].Bold = true
	cc.Tokens[syntax.TokenEmphasis].Italic = true
	return cc
}

// Alma messages_markdown.go uses one prose size at every width.
const msgProseSize = 15

var msgWordFadeEase = ui.CubicBezier(.23, 1, .32, 1)

// buildProseOptions configures MyGo ui/markdown.Options with Alma's
// Calm-Article Prose typography mapped onto chrome.Cinema.
func buildProseOptions(state *replyUIState, fontSize float32, opts replyOptions) *markdown.Options {
	if fontSize <= 0 {
		fontSize = msgProseSize
	}
	tk := opts.palette()
	th := &markdown.Theme{
		InsideMarkers:       true,
		FontSize:            fontSize,
		CodeFont:            "monospace",
		LineHeight:          1.7,
		CodeLineHeight:      1.6,
		Text:                tk.TextPrimary.Alpha(0.86),
		Muted:               tk.TextSecondary,
		Link:                tk.Accent,
		Strong:              tk.TextPrimary,
		StrongWeight:        600,
		LinkWeight:          500,
		Code:                tk.TextPrimary.Alpha(0.90),
		CodeBackground:      tk.Tint(0.08),
		CodeSize:            13.0 / fontSize,
		InlineCodeSize:      0.88,
		InlineCodeMargin:    0.125,
		InlineCodePadding:   0.25,
		BlockSpacing:        0.85,
		ItemSpacing:         0.15,
		ListIndent:          1.55,
		QuoteBar:            tk.TextSecondary.Alpha(0.25),
		QuoteText:           tk.TextSecondary,
		QuoteBarWidth:       2,
		Rule:                tk.Border.Alpha(0.6),
		CodeBlockBackground: tk.TextPrimary.Alpha(0.05),
		CodeBlockBorder:     s.Transparent,
		CodeBlockRadius:     almaCodeRadius,
		CodeBlockPadding:    14.0 / fontSize,
		CodeColors:          buildCodeColors(tk.Dark),
		TableBorder:         tk.Border,
		TableHeader:         s.Transparent,
		TableStripe:         s.Transparent,
		TableCellPadding:    [2]float32{10.0 / fontSize, 8.0 / fontSize},
		TableMaxColumn:      30,
		Mark:                s.RGBA(250, 204, 21, 0.28),
		Checkbox:            tk.Accent,
	}

	headSizes := [6]float32{1.3, 1.15, 1.05, 1.05, 1.05, 1.05}
	for i := range th.Headings {
		th.Headings[i] = markdown.HeadingStyle{
			Size:   headSizes[i],
			Weight: 600,
			Color:  tk.TextPrimary,
			Top:    1.7,
			Bottom: 0.4,
		}
	}

	reveal := &markdown.Reveal{
		Unit: markdown.ByWord, FrameRate: 120,
		CatchUp: 180 * time.Millisecond,
		Fade:    320 * time.Millisecond,
		Ease:    msgWordFadeEase,
	}
	if opts.DisableAnim {
		reveal = &markdown.Reveal{
			Unit: markdown.AtOnce,
			Fade: -1,
		}
	}

	md := &markdown.Options{
		Theme:              th,
		Extensions:         parser.Default,
		PreserveLineBreaks: true,
		Reveal:             reveal,
		LinkColor: func(dest string) (markdown.Color, bool) {
			if _, ok := agent.ParseSeekURL(dest); ok {
				return tk.Accent, true
			}
			return s.Color{}, false
		},
		CodeBlock: func(b *markdown.CodeBlockView) {
			renderAlmaCodeBlock(b, opts)
		},
		Code: map[string]func(b *markdown.CodeBlockView){
			"mermaid": func(b *markdown.CodeBlockView) {
				renderMermaidBlock(state, b, opts)
			},
		},
		Table:      func(d *parser.Document, i int, body func()) { renderTableBlock(d, i, body, opts) },
		InlineMath: msgInlineMath(tk.TextPrimary),
		Math:       func(tex string) { msgMathBlock(ui.Current(), tex, 13, tk.TextPrimary, tk.TextMuted, "monospace") },
	}
	return withReplyLinks(md, opts)
}

func buildThinkOptions(state *replyUIState, opts replyOptions) *markdown.Options {
	tk := opts.palette()
	th := &markdown.Theme{
		InsideMarkers:       true,
		FontSize:            12.5,
		CodeFont:            "monospace",
		LineHeight:          18.2 / 12.5,
		CodeLineHeight:      1.5,
		Text:                tk.TextSecondary,
		Muted:               tk.TextMuted,
		Link:                tk.Accent,
		Strong:              tk.TextPrimary.Alpha(0.85),
		StrongWeight:        600,
		Code:                tk.TextPrimary.Alpha(0.85),
		CodeBackground:      tk.Tint(0.06),
		CodeSize:            0.9,
		InlineCodeSize:      0.9,
		BlockSpacing:        3.25 / 12.5,
		ItemSpacing:         0.18,
		QuoteBar:            tk.Hairline,
		QuoteText:           tk.TextMuted,
		QuoteBarWidth:       2,
		CodeBlockBackground: tk.Tint(0.03),
		CodeBlockBorder:     tk.Hairline,
		CodeBlockRadius:     6,
		CodeBlockPadding:    0.65,
		CodeColors:          buildCodeColors(tk.Dark),
	}
	for i := range th.Headings {
		th.Headings[i] = markdown.HeadingStyle{
			Size:   1.05,
			Weight: 600,
			Color:  tk.TextPrimary.Alpha(0.88),
			Top:    0.8,
			Bottom: 0.25,
		}
	}
	reveal := &markdown.Reveal{
		Unit: markdown.ByWord, FrameRate: 120,
		CatchUp: 180 * time.Millisecond,
		Fade:    320 * time.Millisecond,
		Ease:    msgWordFadeEase,
	}
	if opts.DisableAnim {
		reveal = &markdown.Reveal{
			Unit: markdown.AtOnce,
			Fade: -1,
		}
	}
	md := &markdown.Options{InlineMath: msgInlineMath(tk.TextSecondary),
		Math:               func(tex string) { msgMathBlock(ui.Current(), tex, 12.5, tk.TextSecondary, tk.TextMuted, "monospace") },
		Theme:              th,
		Extensions:         parser.Default,
		PreserveLineBreaks: true,
		Reveal:             reveal,
	}
	return withReplyLinks(md, opts)
}

// renderCodeBlock delegates to Alma's soft single-surface w5CodeBlock.
func renderCodeBlock(b *markdown.CodeBlockView) {
	renderAlmaCodeBlock(b, replyOptions{})
}

// ---- Borderless Alma Table with Hover Copy & CSV Toolbar ----

func tableCSV(d *parser.Document, i int) string {
	var buf strings.Builder
	w := csv.NewWriter(&buf)
	for r := i + 1; r < d.Block(i).Next; r = d.Block(r).Next {
		var row []string
		for c := r + 1; c < d.Block(r).Next; c = d.Block(c).Next {
			row = append(row, strings.TrimSpace(parser.PlainText(d.Inlines(c))))
		}
		_ = w.Write(row)
	}
	w.Flush()
	return buf.String()
}
func renderTableBlock(d *parser.Document, i int, body func(), opts replyOptions) {
	tk := opts.palette()
	ctx := ui.Current()
	hovered := ui.NewSignal(false)
	copiedMD := ui.NewSignal(false)
	copiedCSV := ui.NewSignal(false)

	var cancelMD, cancelCSV func()
	ui.OnCleanup(func() {
		if cancelMD != nil {
			cancelMD()
		}
		if cancelCSV != nil {
			cancelCSV()
		}
	})

	wrapper := ui.Box().
		Role(ui.RoleTable).
		Label(i18n.T("sidebar.agent.table.label")).
		OnHover(func(in bool) { hovered.Set(in) }).
		Style(
			s.Width(s.Fill),
			s.Margin(6, 0),
			s.Position(s.Relative),
		)
	wrapper.Children(func() {
		body()
		// Hover-revealed floating top-right toolbar: Copy Markdown & CSV.
		toolbar := ui.Row().Style(s.Dynamic(func() s.Attr {
			op := float32(0)
			if hovered.Get() || copiedMD.Get() || copiedCSV.Get() {
				op = 1
			}
			return s.Of(
				s.Position(s.Absolute),
				s.Top(2),
				s.Right(2),
				s.Gap(3),
				s.Padding(2, 4),
				s.Radius(6),
				s.Background(tk.PopupBg.Alpha(0.95)),
				s.BorderWidth(1),
				s.BorderColor(tk.Border),
				s.Align(s.Center),
				s.Opacity(op),
			)
		}))
		toolbar.Children(func() {
			copyLabel := i18n.T("sidebar.agent.table.copy")
			ui.ButtonBase().
				Label(i18n.T("sidebar.agent.table.copyMarkdown")).
				OnClick(func() {
					if ctx != nil {
						block := d.Block(i)
						ctx.WriteClipboard(strings.TrimRight(d.Source()[block.Start:block.End], "\n"))
						copiedMD.Set(true)
						if cancelMD != nil {
							cancelMD()
						}
						cancelMD = ctx.After(2*time.Second, func() { copiedMD.Set(false) })
					}
				}).
				Style(
					s.Height(22),
					s.Padding(0, 6),
					s.Radius(4),
					s.Gap(4),
					s.Align(s.Center),
					s.Cursor(s.CursorPointer),
					s.TextColor(tk.TextSecondary),
					s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
				).
				Children(func() {
					ui.Show(copiedMD, func() {
						ui.Icon(agentIcon("check")).Style(s.Width(11), s.Height(11), s.TextColor(almaSageGreen))
					}, func() {
						ui.Icon(agentIcon("copy")).Style(s.Width(11), s.Height(11))
					})
					ui.Text(func() string {
						if copiedMD.Get() {
							return i18n.T("sidebar.agent.table.copied")
						}
						return copyLabel
					}).Style(s.FontSize(11)).Unselectable()
				})

			csvLabel := i18n.T("sidebar.agent.table.csv")
			ui.ButtonBase().
				Label(i18n.T("sidebar.agent.table.exportCSV")).
				OnClick(func() {
					csvData := tableCSV(d, i)
					if opts.OnSaveTableCSV != nil {
						opts.OnSaveTableCSV(csvData)
					} else if ctx != nil {
						ctx.WriteClipboard(csvData)
					}
					if ctx != nil {
						copiedCSV.Set(true)
						if cancelCSV != nil {
							cancelCSV()
						}
						cancelCSV = ctx.After(2*time.Second, func() { copiedCSV.Set(false) })
					}
				}).
				Style(
					s.Height(22),
					s.Padding(0, 6),
					s.Radius(4),
					s.Gap(4),
					s.Align(s.Center),
					s.Cursor(s.CursorPointer),
					s.TextColor(tk.TextSecondary),
					s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
				).
				Children(func() {
					ui.Icon(agentIcon("download")).Style(s.Width(11), s.Height(11))
					ui.Text(csvLabel).Style(s.FontSize(11)).Unselectable()
				})
		})
	})
}

// ---- Artifact Attachment Card ----

// renderArtifactCard renders an inline or standalone artifact://<id>
// attachment (FFmpeg captured frame or exported clip poster) with caption,
// clickable timestamp seek pill, and Save/Export button.
func renderArtifactCard(
	state *replyUIState,
	artifact agent.ArtifactRef,
	caption string,
	opts replyOptions,
) {
	tk := opts.palette()
	imgPath := artifact.PosterPath
	if imgPath == "" {
		imgPath = artifact.FilePath
	}
	bmpSig := state.loadArtifactBitmap(imgPath)

	title := strings.TrimSpace(caption)
	if title == "" {
		title = strings.TrimSpace(artifact.Name)
	}
	if title == "" {
		if artifact.Kind == "video" {
			title = i18n.T("sidebar.agent.artifact.clip")
		} else {
			title = i18n.T("sidebar.agent.artifact.frame")
		}
	}

	timeLabel := formatAgentClock(artifact.StartSec)
	if artifact.EndSec > artifact.StartSec+0.5 {
		timeLabel = fmt.Sprintf("%s–%s", formatAgentClock(artifact.StartSec), formatAgentClock(artifact.EndSec))
	}

	ui.Column().Style(
		s.Width(s.Fill),
		s.MaxWidth(380),
		s.Margin(6, 0),
		s.Radius(10),
		s.Background(tk.Tint(0.03)),
		s.BorderWidth(1),
		s.BorderColor(tk.Border),
		s.Overflow(s.Clip),
	).Role(ui.RoleGroup).Label("Artifact: " + title).Children(func() {
		// Media preview stage.
		ui.Box().Style(
			s.Width(s.Fill),
			s.Height(180),
			s.Background(tk.InsetBg),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Overflow(s.Clip),
		).Children(func() {
			ui.Show(func() bool { return bmpSig.Get() != nil }, func() {
				ui.Image(func() ui.ImageSource { return bmpSig.Get() }).
					Fit(ui.Contain).
					Style(s.Width(s.Fill), s.Height(180))
			}, func() {
				ui.Column().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Icon(agentIcon("video")).Style(s.Width(24), s.Height(24), s.TextColor(tk.TextMuted))
					if artifact.Kind == "video" {
						ui.Text(i18n.T("sidebar.agent.artifact.videoPreview")).Style(
							s.FontSize(12),
							s.TextColor(tk.TextMuted),
						).Unselectable()
					}
				})
			})
		})

		// Footer bar: caption + clickable timestamp seek pill + Save/Export button.
		ui.Row().Style(
			s.Width(s.Fill),
			s.Padding(8, 10),
			s.Gap(8),
			s.Align(s.Center),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(tk.Hairline),
		).Children(func() {
			fileElement(ui.Text(title), artifact.FilePath, opts.OnRevealFile).Style(
				s.FontSize(12.5),
				s.FontWeight(500),
				s.TextColor(tk.TextPrimary.Alpha(0.9)),
				s.Grow(1),
				s.MinWidth(0),
				s.MaxLines(1),
				s.Ellipsis("…"),
			)

			// Clickable m:ss or m:ss–m:ss seek pill.
			ui.ButtonBase().
				Label("Seek artifact "+timeLabel).
				OnClick(func() {
					if opts.OnSeek != nil {
						opts.OnSeek(artifact.StartSec)
					}
				}).
				Style(
					s.Height(24),
					s.Padding(0, 8),
					s.Radius(999),
					s.Background(tk.HoverBg),
					s.BorderWidth(1),
					s.BorderColor(tk.Border),
					s.Align(s.Center),
					s.Gap(4),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(tk.MutedBg)),
				).
				Children(func() {
					ui.Icon(agentIcon("play")).Style(s.Width(10), s.Height(10), s.TextColor(tk.Accent))
					ui.Text(timeLabel).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(tk.Accent)).Unselectable()
				})

			// Save / Export button.
			saveLabel := i18n.T("sidebar.agent.artifact.save")
			ui.ButtonBase().
				Label(i18n.T("sidebar.agent.artifact.saveArtifact")).
				OnClick(func() {
					if opts.OnSaveArtifact != nil {
						opts.OnSaveArtifact(artifact)
					}
				}).
				Style(
					s.Height(24),
					s.Padding(0, 8),
					s.Radius(6),
					s.Background(tk.Tint(0.07)),
					s.BorderWidth(1),
					s.BorderColor(tk.Hairline),
					s.Align(s.Center),
					s.Gap(4),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.TextColor(tk.TextPrimary.Alpha(0.9)),
					s.Hover(s.Background(tk.Tint(0.13))),
				).
				Children(func() {
					ui.Icon(agentIcon("download")).Style(s.Width(11), s.Height(11))
					ui.Text(saveLabel).Style(s.FontSize(11.5), s.FontWeight(500)).Unselectable()
				})
		})
	})
}
