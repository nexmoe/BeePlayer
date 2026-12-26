package sidebar

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
)

const (
	composerMaxLength        = 20000
	composerMaxImages        = 10
	composerSingleLineRadius = float32(28)
	composerMultilineRadius  = float32(20)
)

var (
	composerCapsuleSpringAnim = ui.Animation{
		Spring: ui.SpringOptions{
			Duration:  180 * time.Millisecond,
			Bounce:    0,
			Precision: 0.25,
		},
	}
	composerMentionBadgeRe = regexp.MustCompile(`(?:^|\s)(\$[a-zA-Z0-9][a-zA-Z0-9_-]*|@(?:video|transcript|chapters)|@\[[^\]]+\]\(media:[^)]+\))`)
)

type composerMentionOption struct {
	Kind        string // "context" or "skill"
	ID          string
	Label       string
	Description string
	InsertToken string
	Icon        string
}

type runeRange struct {
	start int
	end   int
}

// computeComposerTextRanges computes inline pill TextRanges (rune-indexed) for
// $skill and @video / @transcript / @chapters / @[title](media:...) tokens.
func computeComposerTextRanges(text string) ([]ui.TextRange, []runeRange) {
	if text == "" {
		return nil, nil
	}
	matches := composerMentionBadgeRe.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return nil, nil
	}
	tk := cinemaSidebarTokens
	ranges := make([]ui.TextRange, 0, len(matches))
	runes := make([]runeRange, 0, len(matches))
	for _, m := range matches {
		if len(m) < 4 || m[2] < 0 || m[3] <= m[2] {
			continue
		}
		startRune := utf8.RuneCountInString(text[:m[2]])
		endRune := startRune + utf8.RuneCountInString(text[m[2]:m[3]])
		ranges = append(ranges, ui.TextRange{
			Start:      startRune,
			End:        endRune,
			Color:      tk.textPrimary,
			Weight:     s.Medium,
			Background: s.RGBA(255, 255, 255, 0.12),
			Radius:     5,
			PaddingX:   4,
		})
		runes = append(runes, runeRange{start: startRune, end: endRune})
	}
	return ranges, runes
}

// detectAtMentionTrigger checks whether the rune caret sits inside an active
// `@query` trigger at the beginning of the text or after whitespace.
func detectAtMentionTrigger(text string, caretRune int) (startRune int, query string, active bool) {
	rs := []rune(text)
	if caretRune < 0 || caretRune > len(rs) {
		caretRune = len(rs)
	}
	for i := caretRune - 1; i >= 0; i-- {
		r := rs[i]
		if r == '@' {
			if i > 0 && !unicode.IsSpace(rs[i-1]) {
				return -1, "", false
			}
			return i, string(rs[i+1 : caretRune]), true
		}
		if unicode.IsSpace(r) {
			return -1, "", false
		}
	}
	return -1, "", false
}

func (a *agentShellState) filteredMentionOptions(query string) []composerMentionOption {
	q := strings.ToLower(strings.TrimSpace(query))
	all := []composerMentionOption{
		{
			Kind:        "context",
			ID:          "video",
			Label:       "@video",
			Description: agentT("sidebar.agent.mention.videoDesc", "Reference current video metadata"),
			InsertToken: "@video",
			Icon:        "video",
		},
		{
			Kind:        "context",
			ID:          "transcript",
			Label:       "@transcript",
			Description: agentT("sidebar.agent.mention.transcriptDesc", "Reference video transcript"),
			InsertToken: "@transcript",
			Icon:        "transcript",
		},
		{
			Kind:        "context",
			ID:          "chapters",
			Label:       "@chapters",
			Description: agentT("sidebar.agent.mention.chaptersDesc", "Reference video chapters"),
			InsertToken: "@chapters",
			Icon:        "chapters",
		},
	}

	a.mu.RLock()
	sks := slices.Clone(a.allSkills)
	a.mu.RUnlock()
	if len(sks) == 0 {
		for _, name := range agent.DefaultSidebarSkillNames() {
			all = append(all, composerMentionOption{
				Kind:        "skill",
				ID:          name,
				Label:       "$" + name,
				Description: skillDisplayLabel(name),
				InsertToken: "$" + name,
				Icon:        "puzzle",
			})
		}
	} else {
		for _, sk := range sks {
			desc := sk.Description
			if desc == "" {
				desc = skillDisplayLabel(sk.Name)
			}
			all = append(all, composerMentionOption{
				Kind:        "skill",
				ID:          sk.Name,
				Label:       "$" + sk.Name,
				Description: desc,
				InsertToken: "$" + sk.Name,
				Icon:        "puzzle",
			})
		}
	}

	if q == "" {
		return all
	}
	out := make([]composerMentionOption, 0, len(all))
	for _, opt := range all {
		if strings.Contains(strings.ToLower(opt.ID), q) ||
			strings.Contains(strings.ToLower(opt.Label), q) ||
			strings.Contains(strings.ToLower(opt.Description), q) {
			out = append(out, opt)
		}
	}
	return out
}

// renderAgentChatComposer renders VidBee's floating dark capsule composer
// (28px↔20px adaptive spring radius, #282A30 surface, TextArea + TextRanges
// pills, @ Fluid Hover menu, Vision attachments, AgentModelSelect, Send/Stop).
func (c *Controller) renderAgentChatComposer(panelWidth ui.Reader[float32]) {
	tk := cinemaSidebarTokens
	a := c.agentShell
	ctx := ui.Current()

	expanded := ui.NewSignal(false)
	focused := ui.NewSignal(false)
	capsuleRadius := ui.NewAnimated(composerSingleLineRadius, composerCapsuleSpringAnim)

	var taPtr *ui.TextAreaElement

	// Compute pill TextRanges reactively from draft text.
	rangesMemo := ui.NewMemoFunc(func() []ui.TextRange {
		r, _ := computeComposerTextRanges(a.draft.Get())
		return r
	}, nil)

	// Model capability check for Vision & Thinking levels.
	capsMemo := ui.NewMemoFunc(func() harness.ModelCapabilities {
		_ = a.providersRev.Get()
		_ = a.selectedModelRef.Get()
		if p, ok := a.activeProviderConfig(); ok {
			return harness.EffectiveModelCapabilities(p)
		}
		return harness.ModelCapabilities{
			Vision:         true,
			Tools:          true,
			Reasoning:      true,
			ThinkingLevels: []harness.ThinkingLevel{harness.ThinkingOff, harness.ThinkingLow, harness.ThinkingMedium, harness.ThinkingHigh, harness.ThinkingMax},
		}
	}, nil)

	// Determine expanded multiline state based on newlines, attachments, or wrapped lines.
	syncExpanded := func(wrappedHeight float32) {
		txt := a.draft.Peek()
		hasImages := len(a.attachments.Peek()) > 0
		isMulti := hasImages || strings.Contains(txt, "\n") || len([]rune(txt)) > 48
		if !isMulti {
			if expanded.Peek() {
				// 6px hysteresis before collapsing back to single-line pill.
				isMulti = wrappedHeight > 28
			} else {
				isMulti = wrappedHeight > 34
			}
		}
		if expanded.Peek() != isMulti {
			expanded.Set(isMulti)
			target := composerSingleLineRadius
			if isMulti {
				target = composerMultilineRadius
			}
			if c.disableAnimations.Peek() {
				capsuleRadius.Jump(target)
			} else {
				capsuleRadius.Animate(target, composerCapsuleSpringAnim)
			}
		}
	}

	ui.Watch(func() int {
		return len(a.draft.Get()) + len(a.attachments.Get())*100000
	}, func(_, _ int) {
		syncExpanded(0)
	})

	insertMentionOption := func(opt composerMentionOption) {
		if taPtr == nil {
			return
		}
		start := a.mentionStartRune.Peek()
		caretStart, caretEnd := taPtr.TextSelection()
		if start < 0 || start > caretEnd {
			start = caretStart
		}
		taPtr.ReplaceText(start, caretEnd, opt.InsertToken+" ")
		a.mentionOpen.Set(false)
		a.mentionQuery.Set("")
		a.mentionStartRune.Set(-1)
		a.mentionIdx.Set(0)
		taPtr.Focus()
	}

	syncMentionFromCaret := func() {
		if taPtr == nil || taPtr.Composing() {
			return
		}
		caretStart, caretEnd := taPtr.TextSelection()
		if caretStart != caretEnd {
			if a.mentionOpen.Peek() {
				a.mentionOpen.Set(false)
			}
			return
		}
		start, query, active := detectAtMentionTrigger(a.draft.Peek(), caretStart)
		if active {
			opts := a.filteredMentionOptions(query)
			if len(opts) > 0 {
				a.mentionStartRune.Set(start)
				a.mentionQuery.Set(query)
				if a.mentionIdx.Peek() >= len(opts) {
					a.mentionIdx.Set(0)
				}
				if !a.mentionOpen.Peek() {
					a.modelMenuOpen.Set(false)
					a.mentionOpen.Set(true)
				}
				return
			}
		}
		if a.mentionOpen.Peek() {
			a.mentionOpen.Set(false)
		}
	}

	attachImageBytes := func(name string, data []byte) {
		if len(data) == 0 || len(a.attachments.Peek()) >= composerMaxImages {
			return
		}
		svc, err := a.ensureService()
		if err != nil || svc == nil {
			return
		}
		tid := a.activeThreadID.Peek()
		if tid == "" {
			a.ensureActiveTabThread()
			tid = a.activeThreadID.Peek()
		}
		if tid == "" {
			return
		}
		att, err := svc.SaveImageAttachment(context.Background(), tid, name, data)
		if err != nil {
			a.composerError.Set(err.Error())
			return
		}
		cur := slices.Clone(a.attachments.Peek())
		cur = append(cur, att)
		a.attachments.Set(cur)
	}

	pickImages := func() {
		if !capsMemo.Peek().Vision || len(a.attachments.Peek()) >= composerMaxImages {
			return
		}
		a.mu.RLock()
		customPick := a.pickImagesFn
		a.mu.RUnlock()
		if customPick != nil {
			paths, err := customPick()
			if err != nil {
				return
			}
			for _, p := range paths {
				if data, err := os.ReadFile(p); err == nil {
					attachImageBytes(filepath.Base(p), data)
				}
			}
			return
		}
		if !mygo.App.IsReady() {
			return
		}
		go func() {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Title:    agentT("sidebar.agent.attachImages", "Attach images"),
				Multiple: true,
				Filters: []mygo.FileFilter{
					{Name: "Images", Extensions: []string{"png", "jpg", "jpeg", "gif", "webp"}},
				},
			})
			if err != nil || len(paths) == 0 {
				return
			}
			for _, p := range paths {
				data, err := os.ReadFile(p)
				if err != nil {
					continue
				}
				name := filepath.Base(p)
				c.dispatch(func() {
					attachImageBytes(name, data)
				})
			}
		}()
	}

	submitDraft := func() {
		if a.streamActive.Peek() {
			return
		}
		text := strings.TrimSpace(a.draft.Peek())
		atts := a.attachments.Peek()
		if text == "" && len(atts) == 0 {
			return
		}
		imgIDs := make([]string, 0, len(atts))
		for _, att := range atts {
			imgIDs = append(imgIDs, att.ID)
		}
		a.draft.Set("")
		a.attachments.Set(nil)
		a.mentionOpen.Set(false)
		a.sendPromptWithParent(text, "", imgIDs)
	}

	// Outer composer anchor container (strictly inside Sidebar bounds).
	ui.Box().
		Label("Agent Chat Composer").
		Style(
			s.Position(s.Relative),
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Padding(6, 12, 12, 12),
		).
		Children(func() {
			// Clamped opaque dark @ Fluid Hover Mention Menu anchored directly above the capsule.
			ui.Show(a.mentionOpen.Get, func() {
				c.renderAgentMentionPopover(insertMentionOption)
			})

			// Clamped opaque dark AgentModelSelect popover anchored directly above the capsule.
			ui.Show(a.modelMenuOpen.Get, func() {
				c.renderAgentModelSelectPopover(capsMemo)
			})

			// VidBee Capsule Card (#282A30 surface, 28px↔20px adaptive spring radius).
			ui.Column().
				Label("Agent Composer Capsule").
				Style(
					s.Width(s.Fill),
					s.Background(s.Hex("#282A30")),
					s.BorderWidth(1),
					s.Padding(8, 10, 8, 10),
					s.Gap(6),
					s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.28)}),
					s.Dynamic(func() s.Attr {
						rad := capsuleRadius.Get()
						bc := s.RGBA(255, 255, 255, 0.12)
						if focused.Get() {
							bc = s.RGBA(255, 255, 255, 0.24)
						}
						return s.Of(
							s.Radius(rad),
							s.BorderColor(bc),
						)
					}),
				).
				Children(func() {
					// Vision image attachment chips strip (above textarea).
					ui.Show(func() bool { return len(a.attachments.Get()) > 0 }, func() {
						ui.Row().
							Label("Composer Attachments Strip").
							Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Padding(2, 2, 4, 2)).
							Children(func() {
								ui.Dynamic(func() {
									atts := a.attachments.Get()
									replyState := a.replyUIState(a.activeThreadID.Peek())
									for _, att := range atts {
										item := att
										bmpSig := replyState.loadArtifactBitmap(item.FilePath)
										ui.Box().
											Label("Attachment " + item.Name).
											Style(
												s.Position(s.Relative),
												s.Width(56),
												s.Height(56),
												s.Radius(10),
												s.Background(s.Hex("#181A20")),
												s.BorderWidth(1),
												s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
												s.Overflow(s.Clip),
											).
											Children(func() {
												ui.Show(func() bool { return bmpSig.Get() != nil }, func() {
													ui.Image(func() ui.ImageSource { return bmpSig.Get() }).
														Fit(ui.Cover).
														Style(s.Width(56), s.Height(56))
												}, func() {
													ui.Box().Style(s.Width(56), s.Height(56), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
														ui.Icon(sbIcon("camera")).Style(s.Width(18), s.Height(18), s.TextColor(tk.textMuted))
													})
												})
												ui.ButtonBase().
													Label("Remove attachment " + item.Name).
													Style(
														s.Position(s.Absolute),
														s.Top(3),
														s.Right(3),
														s.Width(18),
														s.Height(18),
														s.Radius(9),
														s.Background(s.RGBA(0, 0, 0, 0.72)),
														s.TextColor(s.RGB(255, 255, 255)),
														s.Align(s.Center),
														s.Justify(s.Center),
														s.Cursor(s.CursorPointer),
													).
													OnClick(func() {
														cur := a.attachments.Peek()
														next := make([]harness.ImageAttachment, 0, len(cur))
														for _, x := range cur {
															if x.ID != item.ID {
																next = append(next, x)
															}
														}
														a.attachments.Set(next)
													}).
													Children(func() {
														ui.Icon(sbIcon("x")).Style(s.Width(10), s.Height(10))
													})
											})
									}
								})
							})
					})

					// TextArea editor with native TextRanges inline badges, IME guard, & atomic Backspace.
					ta := ui.TextAreaBase(a.draft).
						Placeholder(agentT("sidebar.agent.composerPlaceholder", "Ask anything, type @ for skills or video…")).
						MaxLength(composerMaxLength).
						Lines(1, 8).
						TextRanges(rangesMemo).
						OnChange(func() {
							syncMentionFromCaret()
						}).
						OnTextKey(func(k ui.TextKey) bool {
							// Strict CJK IME guard: NEVER intercept keys while composing!
							if taPtr != nil && taPtr.Composing() {
								return false
							}

							// When @ mention menu is open, consume navigation, selection, space, and Escape.
							if a.mentionOpen.Peek() {
								opts := a.filteredMentionOptions(a.mentionQuery.Peek())
								switch k.Key {
								case ui.KeyDown:
									if len(opts) > 0 {
										a.mentionIdx.Set((a.mentionIdx.Peek() + 1) % len(opts))
									}
									return true
								case ui.KeyUp:
									if len(opts) > 0 {
										a.mentionIdx.Set((a.mentionIdx.Peek() - 1 + len(opts)) % len(opts))
									}
									return true
								case ui.KeyEnter, ui.KeyTab:
									if len(opts) > 0 {
										idx := a.mentionIdx.Peek()
										if idx < 0 || idx >= len(opts) {
											idx = 0
										}
										insertMentionOption(opts[idx])
									} else {
										a.mentionOpen.Set(false)
									}
									return true
								case ui.KeyEscape:
									a.mentionOpen.Set(false)
									return true
								case ui.KeyLeft, ui.KeyRight, ui.KeySpace:
									// Close on space, consume so root player shortcuts never fire.
									if k.Key == ui.KeySpace {
										a.mentionOpen.Set(false)
									}
									return true
								}
							}

							// Atomic Backspace for inline $skill / @video pill badges.
							if k.Key == ui.KeyBackspace && k.Mods == 0 && taPtr != nil {
								selStart, selEnd := taPtr.TextSelection()
								if selStart == selEnd && selStart > 0 {
									_, badgeRuns := computeComposerTextRanges(a.draft.Peek())
									for _, br := range badgeRuns {
										if selStart == br.end || (selStart > br.start && selStart <= br.end) {
											taPtr.ReplaceText(br.start, br.end, "")
											return true
										}
									}
								}
							}

							// Enter submits (when not composing and @ menu closed); Shift+Enter inserts newline.
							if k.Key == ui.KeyEnter {
								if k.Mods&ui.Shift != 0 {
									if taPtr != nil {
										selStart, selEnd := taPtr.TextSelection()
										taPtr.ReplaceText(selStart, selEnd, "\n")
									}
									return true
								}
								if k.Mods == 0 {
									submitDraft()
									return true
								}
							}

							// Clipboard image paste (Cmd/Ctrl+V) when model supports Vision.
							if k.Key == ui.KeyV && (k.Mods == ui.Super || k.Mods == ui.Ctrl) && capsMemo.Peek().Vision {
								if imgBytes := readClipboardImageBytes(ctx); len(imgBytes) > 0 {
									attachImageBytes("pasted.png", imgBytes)
									return true
								}
							}

							return false
						})
					ta.Label(agentT("sidebar.agent.composerLabel", "Message Agent"))
					ta.Style(
						s.Width(s.Fill),
						s.MinHeight(26),
						s.MaxHeight(180),
						s.Padding(3, 6),
						s.FontSize(14),
						s.LineHeight(1.45),
						s.TextColor(tk.textPrimary),
						s.Background(s.Transparent),
					)
					ta.OnFocus(func(in bool) {
						focused.Set(in)
					})
					taPtr = ta

					linesSig := ta.TrackLines()
					ui.Watch(func() float32 {
						return linesSig.Get().Height()
					}, func(h, _ float32) {
						syncExpanded(h)
					})

					// Bottom composer action bar: [+] Attach | [Model Select ▾] | [Context micro-pill] | [↑ Send / ■ Stop]
					ui.Row().
						Style(
							s.Width(s.Fill),
							s.Align(s.Center),
							s.Gap(6),
						).
						Children(func() {
							// + Vision Attachment button
							ui.ButtonBase().
								Label(agentT("sidebar.agent.attachImages", "Attach images")).
								Tooltip(func() string {
									if !capsMemo.Get().Vision {
										return agentT("sidebar.agent.visionUnsupported", "Current model does not support images")
									}
									return agentT("sidebar.agent.attachImages", "Attach images")
								}).
								Disabled(func() bool {
									return !capsMemo.Get().Vision || len(a.attachments.Get()) >= composerMaxImages
								}).
								Style(
									s.Width(28),
									s.Height(28),
									s.Radius(14),
									s.NoShrink(true),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Background(s.RGBA(255, 255, 255, 0.08)),
									s.TextColor(tk.textPrimary),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14))),
									s.Disabled(s.Opacity(0.40)),
								).
								OnClick(pickImages).
								Children(func() {
									ui.Icon(sbIcon("plus")).Style(s.Width(14), s.Height(14))
								})

							// AgentModelSelect pill button
							ui.ButtonBase().
								Label("Agent Model Selector").
								Tooltip(agentT("sidebar.agent.model.selectTooltip", "Select model & reasoning")).
								Style(
									s.Height(28),
									s.MaxWidth(210),
									s.Padding(0, 10),
									s.Radius(14),
									s.Gap(5),
									s.Align(s.Center),
									s.Cursor(s.CursorPointer),
									s.Dynamic(func() s.Attr {
										if a.modelMenuOpen.Get() {
											return s.Of(
												s.Background(s.RGBA(255, 255, 255, 0.12)),
												s.TextColor(tk.textPrimary),
											)
										}
										return s.Of(
											s.Background(s.Transparent),
											s.TextColor(tk.textSecondary),
											s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08)), s.TextColor(tk.textPrimary)),
										)
									}),
								).
								OnClick(func() {
									opening := !a.modelMenuOpen.Peek()
									a.mentionOpen.Set(false)
									a.modelMenuOpen.Set(opening)
									if opening {
										a.modelSearch.Set("")
									}
								}).
								Children(func() {
									ui.Text(func() string {
										_ = a.providersRev.Get()
										_ = a.selectedModelRef.Get()
										return a.activeModelButtonLabel()
									}).Style(
										s.FontSize(12.5),
										s.FontWeight(s.Medium),
										s.SingleLine(true),
										s.MaxLines(1),
										s.Ellipsis("…"),
									)
									ui.Icon(sbIcon("chevron-down")).Style(s.Width(12), s.Height(12), s.NoShrink(true))
								})

							// Spacer + Context Status Micro-Pill
							ui.Box().Style(s.Grow(1), s.MinWidth(0))
							ui.Show(func() bool { return a.contextStatus.Get() != nil }, func() {
								ui.Box().
									Label("Context Status Pill").
									Style(
										s.Height(22),
										s.Padding(0, 7),
										s.Radius(999),
										s.Background(s.RGBA(255, 255, 255, 0.06)),
										s.BorderWidth(1),
										s.BorderColor(tk.hairline),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.NoShrink(true),
									).
									Children(func() {
										ui.Text(func() string {
											cs := a.contextStatus.Get()
											if cs == nil {
												return ""
											}
											txt := fmt.Sprintf("%s/%s", formatCompactTokens(cs.EstimatedTokens), formatCompactTokens(cs.ContextWindow))
											if cs.Compacted {
												txt += " · " + agentT("sidebar.agent.compactedShort", "Compacted")
											}
											return txt
										}).Style(
											s.FontSize(10.5),
											s.FontFeatures("tnum"),
											s.TextColor(tk.textMuted),
											s.NoWrap(true),
										)
									})
							})

							// Circular Send (↑) / Stop (■) button
							ui.ButtonBase().
								Label(func() string {
									if a.streamActive.Get() {
										return agentT("sidebar.agent.stop", "Stop")
									}
									return agentT("sidebar.agent.send", "Send")
								}).
								Disabled(func() bool {
									if a.streamActive.Get() {
										return false
									}
									return strings.TrimSpace(a.draft.Get()) == "" && len(a.attachments.Get()) == 0
								}).
								Style(
									s.Width(28),
									s.Height(28),
									s.Radius(14),
									s.NoShrink(true),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Cursor(s.CursorPointer),
									ui.Animate(controlPressTransition),
									s.Pressed(s.Scale(0.94)),
									s.Disabled(s.Opacity(0.45)),
									s.Dynamic(func() s.Attr {
										if a.streamActive.Get() {
											return s.Of(
												s.Background(s.RGBA(239, 68, 68, 0.85)),
												s.TextColor(s.RGB(255, 255, 255)),
											)
										}
										return s.Of(
											s.Background(tk.accent),
											s.TextColor(tk.accentText),
										)
									}),
								).
								OnClick(func() {
									if a.streamActive.Peek() {
										a.abortActiveRun()
										return
									}
									submitDraft()
								}).
								Children(func() {
									ui.Icon(func() *ui.SVG {
										if a.streamActive.Get() {
											return sbIcon("stop")
										}
										return sbIcon("arrow-up")
									}).Style(s.Width(14), s.Height(14))
								})
						})
				})
		})
}

// renderAgentMentionPopover renders the @ Fluid Hover mention menu strictly
// clamped within [0, sidebarWidth] right above the composer capsule.
func (c *Controller) renderAgentMentionPopover(onSelect func(composerMentionOption)) {
	tk := cinemaSidebarTokens
	a := c.agentShell

	ui.Column().
		Label("Agent Mention Menu").
		Style(
			s.Position(s.Absolute),
			s.Left(12),
			s.Right(12),
			s.Bottom(96),
			s.MaxHeight(260),
			s.Padding(6),
			s.Radius(10),
			s.Background(s.Hex("#141519")),
			s.BorderWidth(1),
			s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
			s.Shadow(s.BoxShadow{Y: -6, Blur: 22, Color: s.RGBA(0, 0, 0, 0.55)}),
			s.Gap(2),
			s.Overflow(s.Scroll),
		).
		OnKey(func(ev ui.KeyEvent) bool {
			opts := a.filteredMentionOptions(a.mentionQuery.Peek())
			switch ev.Key {
			case ui.KeyEscape:
				a.mentionOpen.Set(false)
				return true
			case ui.KeyDown:
				if len(opts) > 0 {
					a.mentionIdx.Set((a.mentionIdx.Peek() + 1) % len(opts))
				}
				return true
			case ui.KeyUp:
				if len(opts) > 0 {
					a.mentionIdx.Set((a.mentionIdx.Peek() - 1 + len(opts)) % len(opts))
				}
				return true
			case ui.KeyEnter:
				if len(opts) > 0 {
					idx := a.mentionIdx.Peek()
					if idx < 0 || idx >= len(opts) {
						idx = 0
					}
					onSelect(opts[idx])
				}
				return true
			case ui.KeySpace, ui.KeyLeft, ui.KeyRight:
				return true
			}
			return false
		}).
		Children(func() {
			ui.Dynamic(func() {
				opts := a.filteredMentionOptions(a.mentionQuery.Get())
				activeIdx := a.mentionIdx.Get()
				for i, opt := range opts {
					idx := i
					item := opt
					ui.ButtonBase().
						Label("Mention " + item.Label).
						Style(
							s.Width(s.Fill),
							s.Padding(7, 8),
							s.Radius(6),
							s.Gap(8),
							s.Align(s.Center),
							s.Cursor(s.CursorPointer),
							ui.Animate(rowHoverTransition),
							s.Dynamic(func() s.Attr {
								if a.mentionIdx.Get() == idx {
									return s.Of(
										s.Background(s.RGBA(255, 255, 255, 0.10)),
										s.TextColor(tk.textPrimary),
									)
								}
								return s.Of(
									s.Background(s.Transparent),
									s.TextColor(tk.textSecondary),
									s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08)), s.TextColor(tk.textPrimary)),
								)
							}),
						).
						OnHover(func(in bool) {
							if in && a.mentionIdx.Peek() != idx {
								a.mentionIdx.Set(idx)
							}
						}).
						OnClick(func() {
							onSelect(item)
						}).
						Children(func() {
							ui.Icon(sbIcon(item.Icon)).Style(s.Width(14), s.Height(14), s.TextColor(tk.accent), s.NoShrink(true))
							ui.Text(item.Label).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(tk.textPrimary), s.NoShrink(true))
							ui.Text(item.Description).Style(
								s.Grow(1),
								s.MinWidth(0),
								s.FontSize(11.5),
								s.TextColor(tk.textMuted),
								s.MaxLines(1),
								s.Ellipsis("…"),
							)
							if activeIdx == idx {
								ui.Box().Style(s.Width(4), s.Height(4), s.Radius(2), s.Background(tk.accent), s.NoShrink(true))
							}
						})
				}
			})
		})
}

// renderAgentModelSelectPopover renders the inline AgentModelSelect popover
// strictly clamped within [0, sidebarWidth] (NO leftward submenu popout over HDR underlay!).
func (c *Controller) renderAgentModelSelectPopover(capsMemo ui.Reader[harness.ModelCapabilities]) {
	tk := cinemaSidebarTokens
	a := c.agentShell

	ui.Column().
		Label("Agent Model Select Popover").
		Focusable().
		Style(
			s.Position(s.Absolute),
			s.Left(12),
			s.Right(12),
			s.Bottom(96),
			s.MaxHeight(360),
			s.Padding(10),
			s.Radius(12),
			s.Background(s.Hex("#141519")),
			s.BorderWidth(1),
			s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
			s.Shadow(s.BoxShadow{Y: -8, Blur: 28, Color: s.RGBA(0, 0, 0, 0.60)}),
			s.Gap(8),
			s.Overflow(s.Scroll),
		).
		OnKey(func(ev ui.KeyEvent) bool {
			switch ev.Key {
			case ui.KeyEscape:
				a.modelMenuOpen.Set(false)
				return true
			case ui.KeySpace, ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown:
				return true
			}
			return false
		}).
		Children(func() {
			// Search filter input.
			renderSearchInputStyled(
				a.modelSearch,
				agentT("sidebar.agent.model.searchPlaceholder", "Filter models…"),
				agentT("sidebar.agent.model.searchLabel", "Filter models"),
				compactSidebarSearchStyle(),
				9, 13, 6,
				nil,
			)

			// Stacked sections: (a) Local Coding CLIs, (b) BYOK Providers.
			ui.Dynamic(func() {
				_ = a.providersRev.Get()
				q := strings.ToLower(strings.TrimSpace(a.modelSearch.Get()))
				activeRef := a.selectedModelRef.Get()

				a.mu.RLock()
				providers := slices.Clone(a.providers)
				clis := slices.Clone(a.discoveredCLIs)
				a.mu.RUnlock()

				var cliProviders []harness.ProviderConfig
				var byokProviders []harness.ProviderConfig
				for _, p := range providers {
					if !p.Enabled {
						continue
					}
					if q != "" &&
						!strings.Contains(strings.ToLower(p.Name), q) &&
						!strings.Contains(strings.ToLower(p.ModelID), q) &&
						!strings.Contains(strings.ToLower(p.PresetID), q) {
						continue
					}
					if p.Kind == harness.ProviderACPCLI {
						cliProviders = append(cliProviders, p)
					} else {
						byokProviders = append(byokProviders, p)
					}
				}

				// Section (a): Local Coding CLIs (Auto)
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Padding(2, 4)).Children(func() {
					ui.Text(agentT("sidebar.agent.model.localCLIs", "Local Coding CLIs (Auto)")).Style(
						s.FontSize(11),
						s.FontWeight(s.Semibold),
						s.TextColor(tk.textMuted),
					)
					ui.ButtonBase().
						Label(agentT("sidebar.agent.scanCLIs", "Scan Local CLIs")).
						Style(
							s.Padding(2, 6),
							s.Radius(5),
							s.Background(s.Transparent),
							s.TextColor(tk.accent),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tk.hoverBg)),
						).
						OnClick(func() { a.scanLocalCLIs() }).
						Children(func() {
							ui.Text(func() string {
								if a.scanningCLIs.Get() {
									return agentT("sidebar.agent.scanningCLIs", "Scanning…")
								}
								return agentT("sidebar.agent.refresh", "Refresh")
							}).Style(s.FontSize(11))
						})
				})

				if len(cliProviders) == 0 && len(clis) == 0 {
					ui.Text(agentT("sidebar.agent.model.noCLIs", "No local CLIs enabled yet")).Style(
						s.Padding(2, 6),
						s.FontSize(12),
						s.TextColor(tk.textMuted),
					)
				} else {
					for _, p := range cliProviders {
						c.renderModelSelectRow(p, activeRef)
					}
					for _, cli := range clis {
						if cli.Path == "" {
							continue
						}
						if q != "" && !strings.Contains(strings.ToLower(cli.Name), q) && !strings.Contains(strings.ToLower(cli.ID), q) {
							continue
						}
						alreadyListed := slices.ContainsFunc(cliProviders, func(p harness.ProviderConfig) bool {
							return p.PresetID == cli.ID || p.ID == cli.ID
						})
						if alreadyListed {
							continue
						}
						c.renderDiscoveredCLIRow(cli)
					}
				}

				// Section (b): BYOK Providers
				ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(tk.hairline), s.Margin(2, 0))
				ui.Text(agentT("sidebar.agent.model.byokProviders", "BYOK Providers")).Style(
					s.Padding(2, 4),
					s.FontSize(11),
					s.FontWeight(s.Semibold),
					s.TextColor(tk.textMuted),
				)
				if len(byokProviders) == 0 {
					ui.Text(agentT("sidebar.agent.model.noProviders", "No BYOK providers configured")).Style(
						s.Padding(2, 6),
						s.FontSize(12),
						s.TextColor(tk.textMuted),
					)
				} else {
					for _, p := range byokProviders {
						c.renderModelSelectRow(p, activeRef)
					}
				}
			})

			// Section (c): Inline Thinking / Reasoning Effort segmented pill
			ui.Dynamic(func() {
				caps := capsMemo.Get()
				levels := normalizeThinkingLevels(caps)
				if len(levels) == 0 {
					return
				}
				ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(tk.hairline))
				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					ui.Text(agentT("sidebar.agent.model.reasoningEffort", "Reasoning Effort")).Style(
						s.Padding(0, 4),
						s.FontSize(11),
						s.FontWeight(s.Semibold),
						s.TextColor(tk.textMuted),
					)
					ui.Row().
						Style(
							s.Width(s.Fill),
							s.Padding(3),
							s.Radius(8),
							s.Background(s.RGBA(255, 255, 255, 0.05)),
							s.Gap(2),
						).
						Children(func() {
							for _, lvl := range levels {
								l := lvl
								lbl := thinkingLevelLabel(l)
								ui.ButtonBase().
									Label("Reasoning " + lbl).
									Style(
										s.Grow(1),
										s.Height(26),
										s.Radius(6),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Cursor(s.CursorPointer),
										s.Dynamic(func() s.Attr {
											if a.selectedThinking.Get() == l {
												return s.Of(
													s.Background(tk.accent.Alpha(0.24)),
													s.TextColor(tk.textPrimary),
												)
											}
											return s.Of(
												s.Background(s.Transparent),
												s.TextColor(tk.textSecondary),
												s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
											)
										}),
									).
									OnClick(func() {
										a.selectedThinking.Set(l)
										if svc := a.service(); svc != nil {
											if tid := a.activeThreadID.Peek(); tid != "" {
												_ = svc.Store.SetThreadModel(context.Background(), tid, a.selectedModelRef.Peek(), l)
											}
										}
									}).
									Children(func() {
										ui.Text(lbl).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.NoWrap(true))
									})
							}
						})
				})
			})

			// Section (d): Manage AI Settings… button
			ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(tk.hairline))
			ui.ButtonBase().
				Label(agentT("sidebar.agent.openAISettings", "Manage AI Settings…")).
				Style(
					s.Width(s.Fill),
					s.Height(32),
					s.Padding(0, 8),
					s.Radius(6),
					s.Gap(8),
					s.Align(s.Center),
					s.Background(s.Transparent),
					s.TextColor(tk.textPrimary),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(tk.hoverBg)),
				).
				OnClick(func() {
					a.modelMenuOpen.Set(false)
					if c.actions.OpenSettingsWindow != nil {
						c.actions.OpenSettingsWindow("ai")
					}
				}).
				Children(func() {
					ui.Icon(sbIcon("settings")).Style(s.Width(14), s.Height(14), s.TextColor(tk.textSecondary))
					ui.Text(agentT("sidebar.agent.openAISettings", "Manage AI Settings…")).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
				})
		})
}

func (c *Controller) renderModelSelectRow(p harness.ProviderConfig, activeRef string) {
	tk := cinemaSidebarTokens
	a := c.agentShell
	ref := formatModelRef(p.ID, p.ModelID)
	selected := activeRef == ref || (activeRef == "" && p.Enabled)
	label := p.Name
	if p.ModelID != "" {
		label = p.Name + " · " + p.ModelID
	}
	iconName := "cpu"
	if p.Kind == harness.ProviderACPCLI {
		iconName = "terminal"
	}

	ui.ButtonBase().
		Label(label).
		Style(
			s.Width(s.Fill),
			s.Height(34),
			s.Padding(0, 8),
			s.Radius(6),
			s.Gap(8),
			s.Align(s.Center),
			s.Cursor(s.CursorPointer),
			s.Background(s.Transparent),
			s.Hover(s.Background(tk.hoverBg)),
		).
		OnClick(func() {
			a.selectedModelRef.Set(ref)
			a.modelMenuOpen.Set(false)
			if svc := a.service(); svc != nil {
				if tid := a.activeThreadID.Peek(); tid != "" {
					_ = svc.Store.SetThreadModel(context.Background(), tid, ref, a.selectedThinking.Peek())
				}
			}
		}).
		Children(func() {
			ui.Icon(sbIcon(iconName)).Style(s.Width(14), s.Height(14), s.TextColor(tk.textSecondary), s.NoShrink(true))
			ui.Text(label).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(12.5),
				s.FontWeight(s.Medium),
				s.TextColor(tk.textPrimary),
				s.MaxLines(1),
				s.Ellipsis("…"),
			)
			if selected {
				ui.Icon(sbIcon("check")).Style(s.Width(13), s.Height(13), s.TextColor(tk.accent), s.NoShrink(true))
			}
		})
}

func (c *Controller) renderDiscoveredCLIRow(cli acpcli.CLI) {
	tk := cinemaSidebarTokens
	ui.Row().
		Style(
			s.Width(s.Fill),
			s.Height(32),
			s.Padding(0, 8),
			s.Radius(6),
			s.Gap(8),
			s.Align(s.Center),
		).
		Children(func() {
			ui.Icon(sbIcon("terminal")).Style(s.Width(14), s.Height(14), s.TextColor(tk.textMuted), s.NoShrink(true))
			ui.Text(cli.Name).Style(s.Grow(1), s.FontSize(12.5), s.TextColor(tk.textSecondary), s.SingleLine(true))
			ui.Text(cli.Login).Style(s.FontSize(11), s.TextColor(tk.textMuted))
		})
}

func (a *agentShellState) activeModelButtonLabel() string {
	p, ok := a.activeProviderConfig()
	if !ok {
		return agentT("sidebar.agent.model.selectModel", "Select Model")
	}
	if p.ModelID != "" {
		return p.Name + " · " + p.ModelID
	}
	return p.Name
}

func normalizeThinkingLevels(caps harness.ModelCapabilities) []harness.ThinkingLevel {
	if len(caps.ThinkingLevels) > 0 {
		out := make([]harness.ThinkingLevel, 0, len(caps.ThinkingLevels))
		for _, l := range caps.ThinkingLevels {
			switch l {
			case harness.ThinkingOff, harness.ThinkingLow, harness.ThinkingMedium, harness.ThinkingHigh, harness.ThinkingMax:
				if !slices.Contains(out, l) {
					out = append(out, l)
				}
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if !caps.Reasoning {
		return nil
	}
	return []harness.ThinkingLevel{
		harness.ThinkingOff,
		harness.ThinkingLow,
		harness.ThinkingMedium,
		harness.ThinkingHigh,
		harness.ThinkingMax,
	}
}

func thinkingLevelLabel(l harness.ThinkingLevel) string {
	switch l {
	case harness.ThinkingOff:
		return agentT("sidebar.agent.thinking.off", "Off")
	case harness.ThinkingMinimal:
		return agentT("sidebar.agent.thinking.minimal", "Min")
	case harness.ThinkingLow:
		return agentT("sidebar.agent.thinking.low", "Low")
	case harness.ThinkingMedium:
		return agentT("sidebar.agent.thinking.medium", "Medium")
	case harness.ThinkingHigh:
		return agentT("sidebar.agent.thinking.high", "High")
	case harness.ThinkingXHigh:
		return agentT("sidebar.agent.thinking.xhigh", "XHigh")
	case harness.ThinkingMax:
		return agentT("sidebar.agent.thinking.max", "Max")
	default:
		return string(l)
	}
}

func formatCompactTokens(n int) string {
	if n >= 1000000 {
		return fmt.Sprintf("%.1fM", float64(n)/1000000.0)
	}
	if n >= 1000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000.0)
	}
	return fmt.Sprintf("%d", n)
}

func readClipboardImageBytes(ctx *ui.Context) []byte {
	if ctx != nil {
		imageFormats := []transfer.Format{
			transfer.Format("image/png"),
			transfer.Format("image/jpeg"),
			transfer.Format("image/webp"),
			transfer.Format("image/gif"),
		}
		data := ctx.Clipboard().Data(imageFormats...)
		for _, f := range imageFormats {
			if raw, err := data.Read(f); err == nil && len(raw) > 0 {
				return raw
			}
		}
	}
	if mygo.App.IsReady() {
		if raw := mygo.Clipboard.ReadImage(); len(raw) > 0 {
			return raw
		}
	}
	return nil
}
