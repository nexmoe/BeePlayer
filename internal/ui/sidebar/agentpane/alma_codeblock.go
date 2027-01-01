// Ported verbatim from github.com/yetone/alma/desktop-native/internal/app (MIT License).
// Source: w5_codeblock.go.

package agentpane

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/syntax"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane/internal/markdown"
)

const (
	almaCodeRadius   = float32(10)
	almaCodeFontSize = float32(13)
	almaCodeLineH    = float32(1.6)
)

// Alma's calm sage green for copy confirmation (msgGreen dark).
var almaSageGreen = s.Hex("#8db19a")

// almaWrapTextIcon is Alma's artFIWrapText Lucide icon.
var almaWrapTextIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="m16 16-2 2 2 2"></path><path d="M3 12h15a3 3 0 1 1 0 6h-4"></path><path d="M3 18h7"></path><path d="M3 6h18"></path></svg>`))

// almaWrapsByDefault matches w5WrapsByDefault: prose blocks wrap their lines
// by default while code scrolls sideways unless toggled.
func almaWrapsByDefault(lang string) bool {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "text", "txt", "plaintext", "plain", "markdown", "md", "mdx":
		return true
	}
	return false
}

// almaHighlightSpans tokenizes code with MyGo's ui/syntax tokenizer using
// Alma's calm low-chroma palette for wrapped code blocks.
func almaHighlightSpans(code, lang string, dark bool) []ui.Span {
	cc := buildCodeColors(dark)
	var tok syntax.Tokenizer
	if l := syntax.LanguageNamed(lang); l != nil && lang != "" {
		tok = l.Tokenizer
	}
	trimmed := strings.TrimSuffix(code, "\n")
	if trimmed == "" {
		return []ui.Span{{Text: " ", Style: s.TextColor(cc.Text)}}
	}
	lines := strings.Split(trimmed, "\n")
	spans := make([]ui.Span, 0, len(lines)*3)
	var st uint64
	for li, line := range lines {
		if li > 0 {
			spans = append(spans, ui.Span{Text: "\n"})
		}
		if tok == nil {
			spans = append(spans, ui.Span{Text: line, Style: s.TextColor(cc.Text)})
			continue
		}
		var toks []syntax.Token
		toks, st = tok.Tokenize(line, st, nil)
		pos := 0
		for _, t := range toks {
			end := min(t.End, len(line))
			if end > pos {
				col := cc.Tokens[t.Kind].Color
				if !col.IsSet() {
					col = cc.Text
				}
				stAttr := s.TextColor(col)
				if cc.Tokens[t.Kind].Bold {
					stAttr = s.Of(stAttr, s.FontWeight(s.Semibold))
				} else if cc.Tokens[t.Kind].Italic {
					stAttr = s.Of(stAttr, s.Italic(true))
				}
				spans = append(spans, ui.Span{Text: line[pos:end], Style: stAttr})
			}
			pos = max(pos, end)
		}
		if pos < len(line) {
			spans = append(spans, ui.Span{Text: line[pos:], Style: s.TextColor(cc.Text)})
		}
	}
	return spans
}

// renderAlmaCodeBlock ports Alma's w5CodeBlock verbatim:
//   - Single soft surface (tk.TextPrimary.Alpha(0.05) dark), Radius(10), NO
//     outer border and NO separate bordered header bar;
//   - Quiet 11px muted language label top-left when a language is specified;
//   - Floating top-right hover controls: Wrap lines toggle + Copy button with
//     Alma sage green (#8db19a) checkmark & "Copied" caption for 2 seconds.
func renderAlmaCodeBlock(b *markdown.CodeBlockView, opts replyOptions) {
	tk := opts.palette()
	ctx := ui.Current()
	lang := strings.TrimSpace(b.Language)
	hasLang := lang != ""

	groupLabel := "Code"
	if hasLang {
		groupLabel = "Code, " + lang
	}

	hovered := ui.NewSignal(false)
	copied := ui.NewSignal(false)
	wrapSig := ui.NewSignal(almaWrapsByDefault(lang))

	var cancelCopy func()
	ui.OnCleanup(func() {
		if cancelCopy != nil {
			cancelCopy()
		}
	})

	fill := tk.TextPrimary.Alpha(0.05)
	surface := fill.Over(tk.PanelBg)

	block := ui.Column().
		Role(ui.RoleGroup).
		Label(groupLabel).
		OnHover(func(in bool) { hovered.Set(in) }).
		Style(
			s.Width(s.Fill),
			s.Margin(4, 0),
			s.Radius(almaCodeRadius),
			s.Background(fill),
			s.Overflow(s.Clip),
			s.Position(s.Relative),
		)
	block.Children(func() {
		// Quiet 11px muted language label on the same soft surface.
		if hasLang {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(9.25, 16, 4.25, 16),
				s.Align(s.Center),
			).Children(func() {
				ui.Text(lang).Style(
					s.FontSize(11),
					s.LineHeight(1.4),
					s.TextColor(tk.TextSecondary.Alpha(0.85)),
				).Unselectable()
			})
		}

		// Code body: toggles cleanly between horizontal scroll (MyGo's native
		// chunked Body) and wrapped syntax-highlighted spans.
		ui.Show(wrapSig, func() {
			topPad := float32(14)
			rightPad := float32(58)
			if hasLang {
				topPad = 4
				rightPad = 16
			}
			spansMemo := ui.NewMemoFunc(func() []ui.Span {
				return almaHighlightSpans(b.Code(), lang, tk.Dark)
			}, nil)
			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(topPad, rightPad, 14, 16),
			).Children(func() {
				ui.Spans(spansMemo).Style(
					s.Font("monospace"),
					s.FontSize(almaCodeFontSize),
					s.LineHeight(almaCodeLineH),
					s.NoWrap(false),
				).Selectable()
			})
		}, func() {
			topPad := float32(10.5)
			rightPad := float32(58)
			if hasLang {
				topPad = 0
				rightPad = 2
			}
			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(topPad, rightPad, 0, 2),
			).Children(func() {
				b.Body()
			})
		})

		// Floating top-right hover controls: [Copied] [Wrap] [Copy].
		ctrlRow := ui.Row().Style(s.Dynamic(func() s.Attr {
			shown := hovered.Get() || copied.Get()
			op := float32(0)
			if shown {
				op = 1
			}
			padLeft := float32(1)
			if copied.Get() {
				padLeft = 8
			}
			bg := s.Transparent
			if shown {
				bg = surface
			}
			return s.Of(
				s.Position(s.Absolute),
				s.Top(5),
				s.Right(5),
				s.Padding(1, 1, 1, padLeft),
				s.Gap(4),
				s.Radius(6),
				s.Background(bg),
				s.Align(s.Center),
				s.Opacity(op),
			)
		}))
		ctrlRow.Children(func() {
			// Transient green "Copied" caption next to the buttons.
			ui.Show(copied, func() {
				caption := i18n.T("sidebar.agent.code.copied")
				ui.Text(caption).Style(
					s.FontSize(11),
					s.LineHeight(1.4),
					s.TextColor(almaSageGreen),
					s.NoShrink(true),
				).Unselectable()
			})

			// Wrap lines toggle button (22x22).
			ui.ButtonBase().
				Label(func() string {
					if wrapSig.Get() {
						return i18n.T("sidebar.agent.code.noWrap")
					}
					return i18n.T("sidebar.agent.code.wrap")
				}).
				Tooltip(func() string {
					if wrapSig.Get() {
						return i18n.T("sidebar.agent.code.noWrap")
					}
					return i18n.T("sidebar.agent.code.wrap")
				}).
				OnClick(func() {
					opts.beforeFold(block)
					wrapSig.Set(!wrapSig.Peek())
				}).
				Style(s.Dynamic(func() s.Attr {
					fg := tk.TextSecondary
					if wrapSig.Get() {
						fg = tk.TextPrimary
					}
					return s.Of(
						s.Width(22),
						s.Height(22),
						s.Radius(4),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.TextColor(fg),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(tk.TextSecondary.Alpha(0.12)), s.TextColor(tk.TextPrimary)),
					)
				})).
				Children(func() {
					ui.Icon(almaWrapTextIcon).Style(s.Width(12.5), s.Height(12.5))
				})

			// Copy code button (22x22).
			ui.ButtonBase().
				Label(func() string {
					if copied.Get() {
						return i18n.T("sidebar.agent.code.copied")
					}
					return i18n.T("sidebar.agent.code.copy")
				}).
				Tooltip(func() string {
					if copied.Get() {
						return i18n.T("sidebar.agent.code.copied")
					}
					return i18n.T("sidebar.agent.code.copy")
				}).
				Disabled(b.Open).
				OnClick(func() {
					if ui.Untrack(b.Open) {
						return
					}
					if ctx != nil {
						ctx.WriteClipboard(strings.TrimSuffix(ui.Untrack(b.Code), "\n"))
						copied.Set(true)
						if cancelCopy != nil {
							cancelCopy()
						}
						cancelCopy = ctx.After(2*time.Second, func() { copied.Set(false) })
					}
				}).
				Style(s.Dynamic(func() s.Attr {
					fg := tk.TextSecondary
					hoverFg := tk.TextPrimary
					if copied.Get() {
						fg = almaSageGreen
						hoverFg = almaSageGreen
					}
					return s.Of(
						s.Width(22),
						s.Height(22),
						s.Radius(4),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.TextColor(fg),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(tk.TextSecondary.Alpha(0.12)), s.TextColor(hoverFg)),
					)
				})).
				Children(func() {
					ui.Show(copied, func() {
						ui.Icon(agentIcon("check")).Style(s.Width(12.5), s.Height(12.5), s.TextColor(almaSageGreen))
					}, func() {
						ui.Icon(agentIcon("copy")).Style(s.Width(12.5), s.Height(12.5))
					})
				})
		})
	})
}
