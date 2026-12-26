// Adapted from Alma desktop-native/internal/app (messages_markdown.go, messages_row.go).
// Copyright (c) 2025-2026 yetone (MIT License).

package sidebar

import (
	"encoding/csv"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/egoist/mygo/ui/syntax"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
)

// ---- Artifact Async Bitmap Cache ----

type agentArtifactImageState struct {
	once   sync.Once
	bitmap *ui.Signal[*ui.Bitmap]
}

func (st *AgentReplyUIState) loadArtifactBitmap(path string) *ui.Signal[*ui.Bitmap] {
	path = strings.TrimSpace(path)
	if path == "" {
		return ui.NewSignal[*ui.Bitmap](nil)
	}
	st.mu.Lock()
	entry, ok := st.artifactImages[path]
	if !ok {
		entry = &agentArtifactImageState{
			bitmap: ui.NewSignal[*ui.Bitmap](nil),
		}
		st.artifactImages[path] = entry
	}
	st.mu.Unlock()

	entry.once.Do(func() {
		ctx := ui.Current()
		go func(p string, c *ui.Context) {
			data, err := os.ReadFile(p)
			if err != nil || len(data) == 0 {
				return
			}
			bmp, err := ui.DecodeBitmap(data)
			if err != nil || bmp == nil {
				return
			}
			if c != nil {
				c.Post(func() {
					entry.bitmap.Set(bmp)
				})
			} else {
				entry.bitmap.Set(bmp)
			}
		}(path, ctx)
	})
	return entry.bitmap
}

type agentStreamPartState struct {
	textSig *ui.Signal[string]
	doneSig *ui.Signal[bool]
}

func (st *AgentReplyUIState) streamPartState(key, initialText string, initialDone bool) *agentStreamPartState {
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

// buildAgentCodeColors constructs Alma's low-chroma dark cinema syntax palette
// for ui/syntax code highlighting over BeePlayer's dark sidebar surface.
func buildAgentCodeColors() *markdown.CodeColors {
	cc := &markdown.CodeColors{
		Text: s.Hex("#D6D6DC"),
	}
	set := func(hex string, kinds ...syntax.TokenKind) {
		col := s.Hex(hex)
		for _, k := range kinds {
			cc.Tokens[k] = markdown.TokenStyle{Color: col}
		}
	}
	set("#D6D6DC", syntax.TokenText, syntax.TokenType, syntax.TokenVariable, syntax.TokenProperty,
		syntax.TokenOperator, syntax.TokenPunctuation, syntax.TokenAttribute)
	set("#A7AADE", syntax.TokenKeyword, syntax.TokenFunction, syntax.TokenTag, syntax.TokenMeta)
	set("#9DBF98", syntax.TokenString, syntax.TokenEscape, syntax.TokenRegexp, syntax.TokenInserted)
	set("#CFAE74", syntax.TokenNumber, syntax.TokenConstant)
	set("#96969F", syntax.TokenComment)
	set("#E08E8B", syntax.TokenDeleted, syntax.TokenInvalid)
	set("#79C0FF", syntax.TokenHeading, syntax.TokenLink, syntax.TokenCode)
	cc.Tokens[syntax.TokenHeading].Bold = true
	cc.Tokens[syntax.TokenStrong].Bold = true
	cc.Tokens[syntax.TokenEmphasis].Italic = true
	return cc
}

func agentBodyFontSize(opts AgentReplyOptions) float32 {
	w := opts.SidebarWidth
	if opts.SidebarWidthSig != nil {
		w = ui.Untrack(func() float32 { return opts.SidebarWidthSig.Get() })
	}
	if w >= 520 {
		return 15
	}
	return 14
}

// buildAgentProseOptions configures MyGo ui/markdown.Options with Alma's
// Calm-Article Prose typography mapped onto cinemaSidebarTokens.
func buildAgentProseOptions(state *AgentReplyUIState, fontSize float32, opts AgentReplyOptions) *markdown.Options {
	if fontSize <= 0 {
		fontSize = 14
	}
	tk := cinemaSidebarTokens
	th := &markdown.Theme{
		FontSize:            fontSize,
		CodeFont:            "monospace",
		LineHeight:          1.68,
		CodeLineHeight:      1.58,
		Text:                tk.textPrimary.Alpha(0.86),
		Muted:               tk.textSecondary,
		Link:                tk.accent,
		Strong:              tk.textPrimary,
		StrongWeight:        600,
		LinkWeight:          500,
		Code:                tk.textPrimary.Alpha(0.92),
		CodeBackground:      s.RGBA(255, 255, 255, 0.08),
		CodeSize:            13.0 / fontSize,
		InlineCodeSize:      0.88,
		InlineCodeMargin:    0.125,
		InlineCodePadding:   0.25,
		BlockSpacing:        0.85,
		ItemSpacing:         0.22,
		ListIndent:          1.55,
		QuoteBar:            tk.textSecondary.Alpha(0.32),
		QuoteText:           tk.textSecondary,
		QuoteBarWidth:       2,
		Rule:                tk.hairline,
		CodeBlockBackground: s.RGBA(255, 255, 255, 0.035),
		CodeBlockBorder:     tk.hairline,
		CodeBlockRadius:     8,
		CodeBlockPadding:    0.85,
		CodeColors:          buildAgentCodeColors(),
		TableBorder:         tk.hairline,
		TableHeader:         s.Transparent,
		TableStripe:         s.Transparent,
		TableCellPadding:    [2]float32{0.65, 0.45},
		TableMaxColumn:      26,
		Mark:                s.RGBA(250, 204, 21, 0.28),
		Checkbox:            tk.accent,
	}

	headSizes := [6]float32{1.28, 1.15, 1.05, 1.05, 1.05, 1.05}
	for i := range th.Headings {
		th.Headings[i] = markdown.HeadingStyle{
			Size:   headSizes[i],
			Weight: 600,
			Color:  tk.textPrimary,
			Top:    1.5,
			Bottom: 0.4,
		}
	}

	reveal := &markdown.Reveal{
		Unit:    markdown.ByWord,
		CatchUp: 250 * time.Millisecond,
		Fade:    300 * time.Millisecond,
	}
	if opts.DisableAnim {
		reveal = &markdown.Reveal{
			Unit: markdown.AtOnce,
			Fade: -1,
		}
	}

	return &markdown.Options{
		Theme:              th,
		Extensions:         parser.Default,
		PreserveLineBreaks: true,
		Reveal:             reveal,
		OnLink: func(rawURL string) bool {
			if sec, ok := agent.ParseSeekURL(rawURL); ok {
				if opts.OnSeek != nil {
					opts.OnSeek(sec)
				}
				return true
			}
			return false
		},
		LinkColor: func(dest string) (markdown.Color, bool) {
			if _, ok := agent.ParseSeekURL(dest); ok {
				return tk.accent, true
			}
			return s.Color{}, false
		},
		CodeBlock: func(b *markdown.CodeBlockView) {
			renderAgentCodeBlock(b)
		},
		Code: map[string]func(b *markdown.CodeBlockView){
			"mermaid": func(b *markdown.CodeBlockView) {
				renderAgentMermaidBlock(state, b, opts)
			},
		},
		Block: func(d *parser.Document, i int) bool {
			if d.Block(i).Kind == parser.Table {
				renderAgentTableBlock(d, i, fontSize, opts)
				return true
			}
			return false
		},
	}
}

func buildAgentThinkOptions(state *AgentReplyUIState, opts AgentReplyOptions) *markdown.Options {
	if state != nil {
		state.mu.Lock()
		cached := state.thinkOpts
		state.mu.Unlock()
		if cached != nil {
			return cached
		}
	}
	tk := cinemaSidebarTokens
	th := &markdown.Theme{
		FontSize:            12.5,
		CodeFont:            "monospace",
		LineHeight:          1.55,
		Text:                tk.textSecondary,
		Muted:               tk.textMuted,
		Link:                tk.accent,
		Strong:              tk.textPrimary.Alpha(0.85),
		StrongWeight:        600,
		Code:                tk.textPrimary.Alpha(0.85),
		CodeBackground:      s.RGBA(255, 255, 255, 0.06),
		CodeSize:            0.9,
		InlineCodeSize:      0.9,
		BlockSpacing:        0.5,
		ItemSpacing:         0.18,
		QuoteBar:            tk.hairline,
		QuoteText:           tk.textMuted,
		QuoteBarWidth:       2,
		CodeBlockBackground: s.RGBA(255, 255, 255, 0.03),
		CodeBlockBorder:     tk.hairline,
		CodeBlockRadius:     6,
		CodeBlockPadding:    0.65,
		CodeColors:          buildAgentCodeColors(),
	}
	for i := range th.Headings {
		th.Headings[i] = markdown.HeadingStyle{
			Size:   1.05,
			Weight: 600,
			Color:  tk.textPrimary.Alpha(0.88),
			Top:    0.8,
			Bottom: 0.25,
		}
	}
	o := &markdown.Options{
		Theme:              th,
		Extensions:         parser.Default,
		PreserveLineBreaks: true,
		OnLink: func(rawURL string) bool {
			if sec, ok := agent.ParseSeekURL(rawURL); ok {
				if opts.OnSeek != nil {
					opts.OnSeek(sec)
				}
				return true
			}
			return false
		},
	}
	if state != nil {
		state.mu.Lock()
		state.thinkOpts = o
		state.mu.Unlock()
	}
	return o
}

// renderAgentCodeBlock renders a calm dark cinema code block with language tag
// and MyGo's native copy button.
func renderAgentCodeBlock(b *markdown.CodeBlockView) {
	tk := cinemaSidebarTokens
	lang := strings.TrimSpace(b.Language)
	if lang == "" {
		lang = "code"
	}
	ui.Column().Style(
		s.Width(s.Fill),
		s.Margin(4, 0),
		s.Radius(8),
		s.Background(s.RGBA(255, 255, 255, 0.035)),
		s.BorderWidth(1),
		s.BorderColor(tk.hairline),
		s.Overflow(s.Clip),
	).Role(ui.RoleGroup).Label("Code, " + lang).Children(func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Padding(5, 8, 5, 12),
			s.Align(s.Center),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(tk.hairline),
			s.Background(s.RGBA(255, 255, 255, 0.02)),
		).Children(func() {
			ui.Text(lang).Style(
				s.Font("monospace"),
				s.FontSize(11.5),
				s.TextColor(tk.textSecondary),
			).Unselectable()
			ui.Spacer()
			b.CopyButton()
		})
		b.Body()
	})
}

// ---- Borderless Alma Table with Hover Copy & CSV Toolbar ----

type agentTableCell struct {
	text  string
	align parser.Align
}

type agentTableRow struct {
	header bool
	cells  []agentTableCell
}

func extractAgentTable(d *parser.Document, i int) (rows []agentTableRow, rawMD string, csvData string) {
	b := d.Block(i)
	src := d.Source()
	if b.Start >= 0 && b.End <= len(src) && b.Start <= b.End {
		rawMD = strings.TrimRight(src[b.Start:b.End], "\n")
	}

	var csvBuf strings.Builder
	csvWriter := csv.NewWriter(&csvBuf)

	for r := i + 1; r < b.Next; r = d.Block(r).Next {
		rb := d.Block(r)
		if rb.Kind != parser.TableRow {
			continue
		}
		row := agentTableRow{header: rb.Header}
		var csvRec []string
		colIdx := 0
		for cell := r + 1; cell < rb.Next; cell = d.Block(cell).Next {
			cb := d.Block(cell)
			if cb.Kind != parser.TableCell {
				continue
			}
			inlines := d.Inlines(cell)
			plain := strings.TrimSpace(parser.PlainText(inlines))
			if plain == "" && cb.Start >= 0 && cb.End <= len(src) && cb.Start <= cb.End {
				plain = strings.TrimSpace(src[cb.Start:cb.End])
			}
			align := parser.AlignNone
			if colIdx < len(b.Align) {
				align = b.Align[colIdx]
			}
			row.cells = append(row.cells, agentTableCell{text: plain, align: align})
			csvRec = append(csvRec, plain)
			colIdx++
		}
		rows = append(rows, row)
		_ = csvWriter.Write(csvRec)
	}
	csvWriter.Flush()
	csvData = csvBuf.String()
	return rows, rawMD, csvData
}

func renderAgentTableBlock(d *parser.Document, i int, fontSize float32, opts AgentReplyOptions) {
	tk := cinemaSidebarTokens
	ctx := ui.Current()
	rows, rawMD, csvData := extractAgentTable(d, i)
	if len(rows) == 0 {
		return
	}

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

	// Estimate per-column widths from content so columns align crisply with no column lines.
	colCount := 0
	for _, r := range rows {
		if len(r.cells) > colCount {
			colCount = len(r.cells)
		}
	}
	colWidths := make([]float32, colCount)
	for _, r := range rows {
		for ci, cell := range r.cells {
			sz := fontSize - 0.5
			w := float32(len([]rune(cell.text)))*sz*0.64 + 24
			if w < 64 {
				w = 64
			}
			if w > 240 {
				w = 240
			}
			if w > colWidths[ci] {
				colWidths[ci] = w
			}
		}
	}

	wrapper := ui.Box().
		Role(ui.RoleTable).
		Label(agentT("sidebar.agent.table.label", "Table")).
		OnHover(func(in bool) { hovered.Set(in) }).
		Style(
			s.Width(s.Fill),
			s.Margin(6, 0),
			s.Position(s.Relative),
		)
	wrapper.Children(func() {
		// Borderless table: no outer frame, no column lines, no background fill,
		// crisp header bottom hairline and faint row hairlines.
		ui.Column().Style(
			s.Width(s.Fill),
			s.Overflow(s.ScrollX),
			s.Align(s.Start),
		).Children(func() {
			ui.Column().Style(s.NoShrink(true)).Children(func() {
				for rIdx, row := range rows {
					borderBottom := float32(1)
					borderColor := tk.hairline
					if row.header {
						borderColor = tk.border
					} else if rIdx == len(rows)-1 {
						borderBottom = 0
					}
					ui.Row().Role(ui.RoleRow).Style(
						s.Align(s.Stretch),
						s.BorderWidth(0, 0, borderBottom, 0),
						s.BorderColor(borderColor),
					).Children(func() {
						for cIdx := 0; cIdx < colCount; cIdx++ {
							cell := agentTableCell{}
							if cIdx < len(row.cells) {
								cell = row.cells[cIdx]
							}
							align := s.Start
							switch cell.align {
							case parser.AlignCenter:
								align = s.Center
							case parser.AlignRight:
								align = s.End
							}
							role := ui.RoleCell
							textColor := tk.textPrimary.Alpha(0.86)
							textSize := fontSize - 0.5
							weight := s.Weight(400)
							if row.header {
								role = ui.RoleColumnHeader
								textColor = tk.textSecondary
								textSize = 12.5
								weight = 600
							}
							ui.Column().Role(role).Style(
								s.Width(colWidths[cIdx]),
								s.NoShrink(true),
								s.Padding(7, 10),
							).Children(func() {
								ui.Text(cell.text).Style(
									s.FontSize(textSize),
									s.FontWeight(weight),
									s.LineHeight(1.5),
									s.TextColor(textColor),
									s.TextAlign(align),
								).Selectable()
							})
						}
					})
				}
			})
		})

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
				s.Background(tk.popupBg.Alpha(0.95)),
				s.BorderWidth(1),
				s.BorderColor(tk.border),
				s.Align(s.Center),
				s.Opacity(op),
			)
		}))
		toolbar.Children(func() {
			copyLabel := agentT("sidebar.agent.table.copy", "Copy")
			ui.ButtonBase().
				Label(agentT("sidebar.agent.table.copyMarkdown", "Copy table")).
				OnClick(func() {
					if ctx != nil {
						ctx.WriteClipboard(rawMD)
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
					s.TextColor(tk.textSecondary),
					s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
				).
				Children(func() {
					ui.Show(copiedMD, func() {
						ui.Icon(agentIcon("check")).Style(s.Width(11), s.Height(11), s.TextColor(s.Hex("#34D399")))
					}, func() {
						ui.Icon(agentIcon("copy")).Style(s.Width(11), s.Height(11))
					})
					ui.Text(func() string {
						if copiedMD.Get() {
							return agentT("sidebar.agent.table.copied", "Copied")
						}
						return copyLabel
					}).Style(s.FontSize(11)).Unselectable()
				})

			csvLabel := agentT("sidebar.agent.table.csv", "CSV")
			ui.ButtonBase().
				Label(agentT("sidebar.agent.table.exportCSV", "Export table CSV")).
				OnClick(func() {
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
					s.TextColor(tk.textSecondary),
					s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
				).
				Children(func() {
					ui.Icon(agentIcon("download")).Style(s.Width(11), s.Height(11))
					ui.Text(csvLabel).Style(s.FontSize(11)).Unselectable()
				})
		})
	})
}

// ---- Artifact Attachment Card ----

// renderAgentArtifactCard renders an inline or standalone artifact://<id>
// attachment (FFmpeg captured frame or exported clip poster) with caption,
// clickable timestamp seek pill, and Save/Export button.
func renderAgentArtifactCard(
	state *AgentReplyUIState,
	artifact agent.ArtifactRef,
	caption string,
	opts AgentReplyOptions,
) {
	tk := cinemaSidebarTokens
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
			title = agentT("sidebar.agent.artifact.clip", "Video clip")
		} else {
			title = agentT("sidebar.agent.artifact.frame", "Captured frame")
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
		s.Background(s.RGBA(255, 255, 255, 0.03)),
		s.BorderWidth(1),
		s.BorderColor(tk.border),
		s.Overflow(s.Clip),
	).Role(ui.RoleGroup).Label("Artifact: " + title).Children(func() {
		// Media preview stage.
		ui.Box().Style(
			s.Width(s.Fill),
			s.Height(180),
			s.Background(s.Hex("#121216")),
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
					ui.Icon(agentIcon("video")).Style(s.Width(24), s.Height(24), s.TextColor(tk.textMuted))
					if artifact.Kind == "video" {
						ui.Text(agentT("sidebar.agent.artifact.videoPreview", "Clip preview")).Style(
							s.FontSize(12),
							s.TextColor(tk.textMuted),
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
			s.BorderColor(tk.hairline),
		).Children(func() {
			ui.Text(title).Style(
				s.FontSize(12.5),
				s.FontWeight(500),
				s.TextColor(tk.textPrimary.Alpha(0.9)),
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
					s.Background(tk.accent.Alpha(0.14)),
					s.BorderWidth(1),
					s.BorderColor(tk.accent.Alpha(0.32)),
					s.Align(s.Center),
					s.Gap(4),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(tk.accent.Alpha(0.24))),
				).
				Children(func() {
					ui.Icon(agentIcon("play")).Style(s.Width(10), s.Height(10), s.TextColor(tk.accent))
					ui.Text(timeLabel).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(tk.accent)).Unselectable()
				})

			// Save / Export button.
			saveLabel := agentT("sidebar.agent.artifact.save", "Save")
			ui.ButtonBase().
				Label(agentT("sidebar.agent.artifact.saveArtifact", "Save artifact")).
				OnClick(func() {
					if opts.OnSaveArtifact != nil {
						opts.OnSaveArtifact(artifact)
					}
				}).
				Style(
					s.Height(24),
					s.Padding(0, 8),
					s.Radius(6),
					s.Background(s.RGBA(255, 255, 255, 0.07)),
					s.BorderWidth(1),
					s.BorderColor(tk.hairline),
					s.Align(s.Center),
					s.Gap(4),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.TextColor(tk.textPrimary.Alpha(0.9)),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.13))),
				).
				Children(func() {
					ui.Icon(agentIcon("download")).Style(s.Width(11), s.Height(11))
					ui.Text(saveLabel).Style(s.FontSize(11.5), s.FontWeight(500)).Unselectable()
				})
		})
	})
}

// ---- Streaming Assistant Response Body ----

// renderAgentResponseBody feeds textSig & doneSig through
// agent.NormalizeMarkdownWithSeekLinks + agent.SplitResponseMedia into
// markdown.Stream with Alma's Calm-Article Prose theme, wiring md.Revealed() to
// opts.OnRevealed so AgentReplyActions waits until reveal finishes.
func renderAgentResponseBody(
	state *AgentReplyUIState,
	key string,
	textSig ui.Reader[string],
	doneSig ui.Reader[bool],
	artifacts []agent.ArtifactRef,
	ownRunID string,
	includeStandalone bool,
	opts AgentReplyOptions,
) {
	if state == nil {
		state = NewAgentReplyUIState()
	}
	fontSize := agentBodyFontSize(opts)
	mdOpts := buildAgentProseOptions(state, fontSize, opts)

	// Fast reactive streaming path: when there are no artifacts to splice in,
	// mount a single markdown.Stream directly over a normalized memo so every
	// streaming chunk updates in place with zero element remakes.
	if len(artifacts) == 0 {
		normMemo := ui.NewMemo(func() string {
			return agent.NormalizeMarkdownWithSeekLinks(textSig.Get())
		})
		md := markdown.Stream(normMemo, doneSig.Get, mdOpts)
		if opts.OnRevealed != nil {
			ui.Watch(func() bool { return doneSig.Get() && md.Revealed().Get() }, func(rev, _ bool) {
				opts.OnRevealed(rev)
			})
		}
		return
	}

	// Media-aware path: split inline & standalone artifact:// references into
	// interleaved prose streams and native artifact cards.
	partsMemo := ui.NewMemoFunc(func() []agent.ResponsePart {
		norm := agent.NormalizeMarkdownWithSeekLinks(textSig.Get())
		return agent.SplitResponseMedia(norm, artifacts, ownRunID, includeStandalone)
	}, responsePartsEqual)

	// Track per-segment text signals so existing text segments stream in place
	// without recreating markdown.Stream when trailing text grows.
	structKeyMemo := ui.NewMemo(func() string {
		parts := partsMemo.Get()
		var b strings.Builder
		for i, p := range parts {
			if i > 0 {
				b.WriteByte('|')
			}
			if p.Artifact != nil {
				b.WriteString("A:")
				b.WriteString(p.Key)
			} else {
				b.WriteString("T:")
				b.WriteString(p.Key)
			}
		}
		return b.String()
	})

	ui.WatchFunc(func() []agent.ResponsePart { return partsMemo.Get() }, func(parts, _ []agent.ResponsePart) {
		done := ui.Untrack(func() bool { return doneSig.Get() })
		for _, p := range parts {
			if p.Artifact == nil {
				sp := state.streamPartState(key+":"+p.Key, p.Text, done)
				if sp.textSig.Peek() != p.Text {
					sp.textSig.Set(p.Text)
				}
				if sp.doneSig.Peek() != done {
					sp.doneSig.Set(done)
				}
			}
		}
	}, responsePartsEqual)
	ui.Watch(func() bool { return doneSig.Get() }, func(done, _ bool) {
		parts := ui.Untrack(func() []agent.ResponsePart { return partsMemo.Get() })
		for _, p := range parts {
			if p.Artifact == nil {
				sp := state.streamPartState(key+":"+p.Key, p.Text, done)
				if sp.doneSig.Peek() != done {
					sp.doneSig.Set(done)
				}
			}
		}
	})

	ui.Dynamic(func() {
		_ = structKeyMemo.Get()
		parts := ui.Untrack(func() []agent.ResponsePart { return partsMemo.Get() })
		doneInit := ui.Untrack(func() bool { return doneSig.Get() })
		lastTextIdx := -1
		for i := range parts {
			if parts[i].Artifact == nil {
				lastTextIdx = i
			}
		}
		if lastTextIdx < 0 && opts.OnRevealed != nil {
			ui.Watch(func() bool { return doneSig.Get() }, func(d, _ bool) {
				opts.OnRevealed(d)
			})
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			for i, p := range parts {
				if p.Artifact != nil {
					renderAgentArtifactCard(state, *p.Artifact, p.Caption, opts)
					continue
				}
				sp := state.streamPartState(key+":"+p.Key, p.Text, doneInit)
				md := markdown.Stream(sp.textSig, sp.doneSig, mdOpts)
				if i == lastTextIdx && opts.OnRevealed != nil {
					ui.Watch(func() bool { return sp.doneSig.Get() && md.Revealed().Get() }, func(rev, _ bool) {
						opts.OnRevealed(rev)
					})
				}
			}
		})
	})
}

func responsePartsEqual(a, b []agent.ResponsePart) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Key != b[i].Key || a[i].Text != b[i].Text || a[i].Caption != b[i].Caption {
			return false
		}
		if (a[i].Artifact == nil) != (b[i].Artifact == nil) {
			return false
		}
		if a[i].Artifact != nil && a[i].Artifact.ID != b[i].Artifact.ID {
			return false
		}
	}
	return true
}

// ---- Top-Level Assistant Message Entrypoints (for Wave 4 agent_pane.go) ----

func effectiveMessageParts(msg harness.Message) []harness.Part {
	if len(msg.Parts) > 0 {
		return msg.Parts
	}
	var out []harness.Part
	if strings.TrimSpace(msg.Thinking) != "" {
		out = append(out, harness.Part{
			Type: harness.PartReasoning,
			Text: msg.Thinking,
		})
	}
	if strings.TrimSpace(msg.Text) != "" {
		out = append(out, harness.Part{
			Type: harness.PartText,
			Text: msg.Text,
		})
	}
	return out
}

func indexArtifacts(list []agent.ArtifactRef) map[string]agent.ArtifactRef {
	if len(list) == 0 {
		return nil
	}
	m := make(map[string]agent.ArtifactRef, len(list))
	for _, a := range list {
		m[a.ID] = a
	}
	return m
}

// renderAssistantMessageParts renders a complete or streaming assistant message
// snapshot (ActivitySegments, Calm-Article Prose Markdown, inline/standalone
// Artifact cards, Mermaid/Mindmap diagrams, standalone AskUserQuestion/show_ui
// cards, and Compaction dividers).
func renderAssistantMessageParts(
	state *AgentReplyUIState,
	msg harness.Message,
	run *harness.Run,
	artifacts []agent.ArtifactRef,
	streaming bool,
	opts AgentReplyOptions,
) {
	if state == nil {
		state = NewAgentReplyUIState()
	}
	parts := effectiveMessageParts(msg)
	groups := deriveMessageGroups(parts)
	artMap := indexArtifacts(artifacts)
	ownRunID := msg.RunID
	if ownRunID == "" && run != nil {
		ownRunID = run.ID
	}

	lastTextGroup := -1
	for i, g := range groups {
		if g.Kind == agentGroupText {
			lastTextGroup = i
		}
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		for gi, g := range groups {
			isLast := gi == len(groups)-1
			switch g.Kind {
			case agentGroupActivity:
				liveSig := ui.NewSignal(streaming && isLast)
				renderActivitySegment(state, msg.ID, g, msg.ThinkingMs, artMap, liveSig, opts)
			case agentGroupText:
				partKey := fmt.Sprintf("%s:txt:%d", msg.ID, g.PartIndex)
				textSig := ui.NewSignal(g.Part.Text)
				doneSig := ui.NewSignal(!(streaming && isLast))
				incStandalone := gi == lastTextGroup && !streaming
				partOpts := opts
				if gi != lastTextGroup {
					partOpts.OnRevealed = nil
				}
				renderAgentResponseBody(state, partKey, textSig, doneSig, artifacts, ownRunID, incStandalone, partOpts)
			case agentGroupStandaloneTool:
				renderStandaloneToolCard(state, msg.ID, g.PartIndex, g.Part, opts)
			case agentGroupImage:
				renderImageFilePart(state, g.Part, opts)
			case agentGroupCompaction:
				renderCompactionDivider(state, msg.ID, g.PartIndex, g.Part, opts)
			}
		}

		// If there was no text group at all, still render standalone artifacts produced by this run.
		if lastTextGroup < 0 && !streaming && len(artifacts) > 0 {
			for _, art := range artifacts {
				if ownRunID == "" || art.RunID == ownRunID {
					renderAgentArtifactCard(state, art, "", opts)
				}
			}
		}
	})
}

// renderStreamingAssistantMessageParts renders an actively streaming assistant
// message bound to reactive signals. Incremental text appends update the active
// markdown.Stream signals in place without rebuilding the message tree, keeping
// Untracked() == 0, OwnedWrites() == 0, and historical rows untouched.
func renderStreamingAssistantMessageParts(
	state *AgentReplyUIState,
	msgSig ui.Reader[harness.Message],
	runSig ui.Reader[*harness.Run],
	artifactsSig ui.Reader[[]agent.ArtifactRef],
	streamingSig ui.Reader[bool],
	opts AgentReplyOptions,
) {
	if state == nil {
		state = NewAgentReplyUIState()
	}

	// Compute a structural signature that changes only when parts/groups change
	// structurally (not when the trailing text part merely appends tokens).
	structSig := ui.NewMemo(func() string {
		msg := msgSig.Get()
		parts := effectiveMessageParts(msg)
		groups := deriveMessageGroups(parts)
		var b strings.Builder
		b.WriteString(msg.ID)
		b.WriteByte('|')
		for i, g := range groups {
			fmt.Fprintf(&b, "%d:%d:%d;", i, g.Kind, g.PartIndex)
			if g.Kind == agentGroupActivity {
				for _, ph := range g.Phases {
					fmt.Fprintf(&b, "%s(", ph.Kind)
					for _, it := range ph.Items {
						fmt.Fprintf(&b, "%s:%s:%s:%t,", it.Part.ToolCallID, it.Part.ToolName, it.Part.State, it.Part.Approval != nil)
					}
					b.WriteByte(')')
				}
			}
		}
		if artifactsSig != nil {
			arts := artifactsSig.Get()
			fmt.Fprintf(&b, "|A%d", len(arts))
		}
		return b.String()
	})

	// Feed text & done changes into per-part signals via ui.WatchFunc (clean writes!).
	type streamMsgSnap struct {
		msg       harness.Message
		streaming bool
	}
	ui.WatchFunc(func() streamMsgSnap {
		return streamMsgSnap{
			msg:       msgSig.Get(),
			streaming: streamingSig != nil && streamingSig.Get(),
		}
	}, func(cur, _ streamMsgSnap) {
		parts := effectiveMessageParts(cur.msg)
		groups := deriveMessageGroups(parts)
		for gi, g := range groups {
			if g.Kind != agentGroupText {
				continue
			}
			isLast := gi == len(groups)-1
			partKey := fmt.Sprintf("%s:txt:%d", cur.msg.ID, g.PartIndex)
			done := !(cur.streaming && isLast)
			sp := state.streamPartState(partKey, g.Part.Text, done)
			if sp.textSig.Peek() != g.Part.Text {
				sp.textSig.Set(g.Part.Text)
			}
			if sp.doneSig.Peek() != done {
				sp.doneSig.Set(done)
			}
		}
	}, nil)

	ui.Dynamic(func() {
		_ = structSig.Get()
		msg := ui.Untrack(func() harness.Message { return msgSig.Get() })
		var run *harness.Run
		if runSig != nil {
			run = ui.Untrack(func() *harness.Run { return runSig.Get() })
		}
		var artifacts []agent.ArtifactRef
		if artifactsSig != nil {
			artifacts = ui.Untrack(func() []agent.ArtifactRef { return artifactsSig.Get() })
		}
		streamingInit := false
		if streamingSig != nil {
			streamingInit = ui.Untrack(func() bool { return streamingSig.Get() })
		}

		parts := effectiveMessageParts(msg)
		groups := deriveMessageGroups(parts)
		artMap := indexArtifacts(artifacts)
		ownRunID := msg.RunID
		if ownRunID == "" && run != nil {
			ownRunID = run.ID
		}

		lastTextGroup := -1
		for i, g := range groups {
			if g.Kind == agentGroupText {
				lastTextGroup = i
			}
		}

		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			for gi, g := range groups {
				isLast := gi == len(groups)-1
				switch g.Kind {
				case agentGroupActivity:
					var segLive ui.Reader[bool]
					if isLast && streamingSig != nil {
						segLive = streamingSig
					} else {
						segLive = ui.NewSignal(false)
					}
					renderActivitySegment(state, msg.ID, g, msg.ThinkingMs, artMap, segLive, opts)
				case agentGroupText:
					partKey := fmt.Sprintf("%s:txt:%d", msg.ID, g.PartIndex)
					sp := state.streamPartState(partKey, g.Part.Text, !(streamingInit && isLast))
					partOpts := opts
					if gi != lastTextGroup {
						partOpts.OnRevealed = nil
					}
					renderAgentResponseBody(state, partKey, sp.textSig, sp.doneSig, artifacts, ownRunID, gi == lastTextGroup, partOpts)
				case agentGroupStandaloneTool:
					renderStandaloneToolCard(state, msg.ID, g.PartIndex, g.Part, opts)
				case agentGroupImage:
					renderImageFilePart(state, g.Part, opts)
				case agentGroupCompaction:
					renderCompactionDivider(state, msg.ID, g.PartIndex, g.Part, opts)
				}
			}
		})
	})
}

func renderImageFilePart(state *AgentReplyUIState, pt harness.Part, opts AgentReplyOptions) {
	if pt.URL == "" {
		return
	}
	art := agent.ArtifactRef{
		ID:       pt.ToolCallID,
		Kind:     "image",
		Name:     pt.Text,
		FilePath: pt.URL,
	}
	renderAgentArtifactCard(state, art, pt.Text, opts)
}
