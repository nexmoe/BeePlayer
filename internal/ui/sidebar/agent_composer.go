package sidebar

import (
	"context"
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
	composerMaxLength           = 20000
	composerMaxImages           = 10
	composerMinHeight           = float32(28)
	composerMaxHeight           = float32(320)
	composerKindSpace           = float32(32)
	composerSendSpace           = float32(32)
	composerControlGap          = float32(4)
	composerFooterHeight        = float32(36)
	composerControlFooterOffset = float32(8)
	composerCollapsedRadius     = float32(28)
	composerExpandedRadius      = float32(20)
	composerExpandThreshold     = float32(6)
	mentionRowHeight            = float32(32)
)

var (
	// Mirrors VidBee's COMPOSER_SHAPE_TRANSITION: 280ms zero-bounce spring.
	composerShapeSpringAnim = ui.Animation{
		Spring: ui.SpringOptions{
			Duration:  280 * time.Millisecond,
			Bounce:    0,
			Precision: 0.25,
		},
	}
	// Mirrors FluidHoverHighlight smooth vertical glide inside AgentMentionMenu.
	mentionFluidHoverAnim = ui.Animation{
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

// composerShouldExpand mirrors VidBee's hysteresis helper in agent-chat-composer.tsx.
func composerShouldExpand(value string, contentHeight float32, expanded bool) bool {
	if strings.Contains(value, "\n") {
		return true
	}
	if expanded {
		return contentHeight > composerMinHeight
	}
	return contentHeight > composerMinHeight+composerExpandThreshold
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
			Radius:     6,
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
	all := make([]composerMentionOption, 0, 12)

	a.mu.RLock()
	sks := slices.Clone(a.allSkills)
	a.mu.RUnlock()
	if len(sks) == 0 {
		for _, name := range agent.DefaultSidebarSkillNames() {
			all = append(all, composerMentionOption{
				Kind:        "skill",
				ID:          name,
				Label:       skillDisplayLabel(name),
				Description: name,
				InsertToken: "$" + name,
				Icon:        "puzzle",
			})
		}
	} else {
		for _, sk := range sks {
			all = append(all, composerMentionOption{
				Kind:        "skill",
				ID:          sk.Name,
				Label:       skillDisplayLabel(sk.Name),
				Description: sk.Description,
				InsertToken: "$" + sk.Name,
				Icon:        "puzzle",
			})
		}
	}

	all = append(all,
		composerMentionOption{
			Kind:        "context",
			ID:          "video",
			Label:       "@video",
			Description: agentT("sidebar.agent.mention.videoDesc", "Reference current video metadata"),
			InsertToken: "@video",
			Icon:        "video",
		},
		composerMentionOption{
			Kind:        "context",
			ID:          "transcript",
			Label:       "@transcript",
			Description: agentT("sidebar.agent.mention.transcriptDesc", "Reference video transcript"),
			InsertToken: "@transcript",
			Icon:        "video",
		},
		composerMentionOption{
			Kind:        "context",
			ID:          "chapters",
			Label:       "@chapters",
			Description: agentT("sidebar.agent.mention.chaptersDesc", "Reference video chapters"),
			InsertToken: "@chapters",
			Icon:        "video",
		},
	)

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

// renderAgentChatComposer renders VidBee's Clipii floating dark capsule composer:
// a sleek 44px single-line pill (radius 28px) that springs smoothly into a multiline
// card (radius 20px) ONLY when text wraps past 1 line, contains \n, or has images.
func (c *Controller) renderAgentChatComposer(panelWidth ui.Reader[float32]) {
	tk := cinemaSidebarTokens
	a := c.agentShell
	ctx := ui.Current()

	expanded := ui.NewSignal(false)
	focused := ui.NewSignal(false)
	modelPopoverView := ui.NewSignal("root") // "root" | "models" | "thinking"
	actionsWidth := ui.NewSignal(float32(128))
	frameWidth := ui.NewSignal(float32(396))
	measuredLinesHeight := ui.NewSignal(float32(20))

	capsuleRadius := ui.NewAnimated(composerCollapsedRadius, composerShapeSpringAnim)
	controlOffsetAnim := ui.NewAnimated(0, composerShapeSpringAnim)
	editorHeightAnim := ui.NewAnimated(composerMinHeight, composerShapeSpringAnim)
	editorMarginLeftAnim := ui.NewAnimated(composerKindSpace, composerShapeSpringAnim)
	editorMarginRightAnim := ui.NewAnimated(actionsWidth.Peek()+composerControlGap, composerShapeSpringAnim)
	footerHeightAnim := ui.NewAnimated(0, composerShapeSpringAnim)
	footerOpacityAnim := ui.NewAnimated(0, composerShapeSpringAnim)

	var taPtr *ui.TextAreaElement
	softWrapMinRunes := 0

	// Compute pill TextRanges reactively from draft text.
	rangesMemo := ui.NewMemoFunc(func() []ui.TextRange {
		r, _ := computeComposerTextRanges(a.draft.Get())
		return r
	}, nil)

	// Model capability check for Vision & Thinking levels (respecting CLI ModelInfo.ThinkingEffort).
	capsMemo := ui.NewMemoFunc(func() harness.ModelCapabilities {
		_ = a.providersRev.Get()
		_ = a.selectedModelRef.Get()
		if p, info, ok := a.activeProviderAndModelInfo(); ok {
			caps := harness.EffectiveModelCapabilities(p)
			if len(info.ThinkingEffort) > 0 {
				var levels []harness.ThinkingLevel
				for _, eff := range info.ThinkingEffort {
					if lvl := parseThinkingEffort(eff); lvl != "" && !slices.Contains(levels, lvl) {
						levels = append(levels, lvl)
					}
				}
				if len(levels) > 0 {
					caps.Reasoning = true
					caps.ThinkingLevels = levels
				}
			}
			return caps
		}
		return harness.ModelCapabilities{
			Vision:         true,
			Tools:          true,
			Reasoning:      true,
			ThinkingLevels: []harness.ThinkingLevel{harness.ThinkingOff, harness.ThinkingLow, harness.ThinkingMedium, harness.ThinkingHigh, harness.ThinkingMax},
		}
	}, nil)

	applyLayout := func(animate bool) {
		txt := a.draft.Peek()
		hasImages := len(a.attachments.Peek()) > 0
		curExp := expanded.Peek()

		// Total content height = wrapped lines height + 8px vertical padding (4px top + 4px bottom).
		contentH := measuredLinesHeight.Peek() + 8
		if txt == "" {
			contentH = composerMinHeight
		}
		if nlCount := strings.Count(txt, "\n"); nlCount > 0 {
			minForNewlines := float32(nlCount+1)*20 + 8
			if contentH < minForNewlines {
				contentH = minForNewlines
			}
		}

		var nextExp bool
		if hasImages || strings.Contains(txt, "\n") {
			nextExp = true
			softWrapMinRunes = 0
		} else if !curExp {
			nextExp = composerShouldExpand(txt, contentH, false)
			if nextExp {
				runes := len([]rune(txt))
				collapsedW := frameWidth.Peek() - 16 - composerKindSpace - (actionsWidth.Peek() + composerControlGap)
				est := int(collapsedW / 8.5)
				if est > 4 && est < runes {
					softWrapMinRunes = est
				} else {
					softWrapMinRunes = runes
				}
			}
		} else {
			if composerShouldExpand(txt, contentH, true) {
				nextExp = true
			} else if softWrapMinRunes > 0 && len([]rune(txt)) >= softWrapMinRunes-2 {
				// Prevent narrow<->wide wrap oscillation while single-line text still exceeds collapsed width.
				nextExp = true
			} else {
				nextExp = false
				softWrapMinRunes = 0
			}
		}

		if curExp != nextExp {
			expanded.Set(nextExp)
		}

		targetRadius := composerCollapsedRadius
		targetEdH := composerMinHeight
		targetCtrlY := float32(0)
		targetML := composerKindSpace
		targetMR := max(composerSendSpace, actionsWidth.Peek()+composerControlGap)
		targetFooterH := float32(0)
		targetFooterOp := float32(0)

		if nextExp {
			targetRadius = composerExpandedRadius
			targetEdH = min(composerMaxHeight, max(composerMinHeight, contentH))
			targetCtrlY = targetEdH + composerControlFooterOffset
			targetML = 0
			targetMR = 0
			targetFooterH = composerFooterHeight
			targetFooterOp = 1
		}

		useAnim := animate && !c.disableAnimations.Peek()
		setAnim := func(av *ui.Animated, v float32) {
			if useAnim {
				av.Animate(v, composerShapeSpringAnim)
			} else {
				av.Jump(v)
			}
		}
		setAnim(capsuleRadius, targetRadius)
		setAnim(controlOffsetAnim, targetCtrlY)
		setAnim(editorHeightAnim, targetEdH)
		setAnim(editorMarginLeftAnim, targetML)
		setAnim(editorMarginRightAnim, targetMR)
		setAnim(footerHeightAnim, targetFooterH)
		setAnim(footerOpacityAnim, targetFooterOp)
	}

	ui.Watch(func() int {
		return len(a.draft.Get()) + len(a.attachments.Get())*100000 + strings.Count(a.draft.Get(), "\n")*1000
	}, func(_, _ int) {
		applyLayout(true)
	})

	// Focus composer TextArea whenever Edit-in-Composer is triggered.
	ui.Watch(a.composerFocusReq.Get, func(req, _ uint64) {
		if req == 0 {
			return
		}
		ctx.Post(func() {
			if taPtr != nil {
				taPtr.Focus()
			}
		})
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
			a.setComposerError(err.Error(), false)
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
		editing := a.editingMsgID.Peek() != ""
		if text == "" && len(atts) == 0 && (!editing || len(a.editingImageIDs) == 0) {
			return
		}
		if !a.checkTranscriptReadyForPrompt(text, "") {
			return
		}
		imgIDs := make([]string, 0, len(atts))
		for _, att := range atts {
			imgIDs = append(imgIDs, att.ID)
		}
		a.draft.Set("")
		a.attachments.Set(nil)
		a.mentionOpen.Set(false)
		if editing {
			a.submitEditedMessage(text, imgIDs)
			return
		}
		a.sendPromptWithParent(text, "", imgIDs)
	}

	// Outer dock container housing Alma Edit Banner + Clipii capsule (popovers attach natively via ui.PopoverBase).
	ui.Column().
		Label("Agent Chat Composer").
		Style(
			s.Position(s.Relative),
			s.Width(s.Fill),
			s.NoShrink(true),
		).
		Children(func() {
			// Verbatim Alma msgEditBanner directly above the floating Composer capsule.
			ui.Show(func() bool { return a.editingMsgID.Get() != "" }, func() {
				ui.Row().
					Label("Agent Edit Banner").
					Style(
						s.Width(s.Fill),
						s.Margin(0, 0, 6.5, 0),
						s.Padding(6.5, 9.75),
						s.Radius(8.125),
						s.BorderWidth(1),
						s.BorderColor(tk.border.Alpha(0.5)),
						s.Background(s.Hex("#232327").Alpha(0.85)),
						s.Justify(s.SpaceBetween),
						s.Align(s.Center),
					).
					Children(func() {
						ui.Row().Style(s.Gap(6.5), s.Align(s.Center)).Children(func() {
							ui.Icon(sbIcon("pencil")).Style(s.Width(13), s.Height(13), s.TextColor(tk.textPrimary), s.NoShrink(true))
							ui.Text(agentT("sidebar.agent.editBanner", "Edit")).Style(
								s.FontSize(12.5),
								s.LineHeight(1.35),
								s.TextColor(tk.textPrimary),
							)
						})
						ui.ButtonBase().
							Label(agentT("sidebar.agent.cancelEdit", "Cancel edit")).
							Tooltip(agentT("sidebar.agent.cancel", "Cancel")).
							Style(
								s.Width(19.5),
								s.Height(19.5),
								s.Radius(9.75),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Background(s.Transparent),
								s.TextColor(tk.textMuted),
								s.Cursor(s.CursorPointer),
								s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
							).
							OnClick(func() {
								a.cancelEditMessage()
							}).
							Children(func() {
								ui.Icon(sbIcon("x")).Style(s.Width(13), s.Height(13))
							})
					})
			})
			// VidBee Clipii Capsule (.dark .clipii-quick-capture):
			// #282A30 surface, 44px single-line pill (radius 28) <-> expanded card (radius 20).
			capsuleEl := ui.Column().
				Label("Agent Composer Capsule").
				Style(
					s.Width(s.Fill),
					s.MinHeight(44),
					s.Background(s.RGB(40, 42, 48)),
					s.BorderWidth(1),
					s.Overflow(s.Clip),
					s.Shadow(
						s.BoxShadow{Y: 2, Blur: 4, Color: s.RGBA(0, 0, 0, 0.06)},
						s.BoxShadow{Y: 6, Blur: 16, Color: s.RGBA(0, 0, 0, 0.10)},
					),
					s.Dynamic(func() s.Attr {
						bc := s.RGBA(255, 255, 255, 0.15)
						if focused.Get() {
							bc = s.RGBA(255, 255, 255, 0.25)
						}
						return s.Of(
							s.Radius(capsuleRadius.Get()),
							s.BorderColor(bc),
						)
					}),
				)

			capsuleEl.Children(func() {
				// Vision image attachments strip (ONLY rendered when attachments exist; forces expanded=true).
				ui.Show(func() bool { return len(a.attachments.Get()) > 0 }, func() {
					ui.Row().
						Label("Composer Attachments Strip").
						Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Padding(12, 12, 4, 12)).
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
											s.Width(64),
											s.Height(64),
											s.Radius(12),
											s.Background(s.Hex("#181A20")),
											s.BorderWidth(1),
											s.BorderColor(s.RGBA(255, 255, 255, 0.12)),
											s.Overflow(s.Clip),
										).
										Children(func() {
											ui.Show(func() bool { return bmpSig.Get() != nil }, func() {
												ui.Image(func() ui.ImageSource { return bmpSig.Get() }).
													Fit(ui.Cover).
													Style(s.Width(64), s.Height(64))
											}, func() {
												ui.Box().Style(s.Width(64), s.Height(64), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
													ui.Icon(sbIcon("camera")).Style(s.Width(20), s.Height(20), s.TextColor(tk.textMuted))
												})
											})
											ui.ButtonBase().
												Label("Remove attachment " + item.Name).
												Style(
													s.Position(s.Absolute),
													s.Top(2),
													s.Right(2),
													s.Width(20),
													s.Height(20),
													s.Radius(10),
													s.Background(s.RGBA(24, 24, 27, 0.90)),
													s.TextColor(s.RGB(255, 255, 255)),
													s.Align(s.Center),
													s.Justify(s.Center),
													s.Cursor(s.CursorPointer),
													s.Hover(s.Background(s.Hex("#18181B"))),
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
													ui.Icon(sbIcon("x")).Style(s.Width(12), s.Height(12))
												})
										})
								}
							})
						})
				})

				// Inner relative control wrapper: Editor Frame + Animated Footer Spacer + floating + & Right Actions.
				ui.Column().
					Style(s.Position(s.Relative), s.Width(s.Fill)).
					Children(func() {
						// Editor Frame (p-2 = 8px padding + animated left/right control clearance in collapsed pill mode).
						frameEl := ui.Box().
							Style(
								s.Width(s.Fill),
								s.Dynamic(func() s.Attr {
									return s.Padding(8, 8+editorMarginRightAnim.Get(), 8, 8+editorMarginLeftAnim.Get())
								}),
							)

						frameEl.Children(func() {
							ui.Box().
								Style(
									s.Width(s.Fill),
									s.Overflow(s.Clip),
									s.Dynamic(func() s.Attr {
										return s.Height(editorHeightAnim.Get())
									}),
								).
								Children(func() {
									ta := ui.TextAreaBase(a.draft).
										Placeholder(agentT("sidebar.agent.composerPlaceholder", "Ask anything, type @ for skills or video…")).
										MaxLength(composerMaxLength).
										Lines(1, 16).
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
													if k.Key == ui.KeySpace {
														a.mentionOpen.Set(false)
													}
													return true
												}
											}

											// Escape in composer while in edit mode cancels edit cleanly.
											if k.Key == ui.KeyEscape && a.editingMsgID.Peek() != "" {
												a.cancelEditMessage()
												return true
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
										s.Height(s.Fill),
										s.MinHeight(composerMinHeight),
										s.MaxHeight(composerMaxHeight),
										s.Padding(4, 8),
										s.FontSize(14),
										s.LineHeight(1.43),
										s.TextColor(tk.textPrimary),
										s.CaretColor(tk.textPrimary),
										s.CaretWidth(1.5),
										s.PlaceholderColor(tk.textMuted),
										s.SelectionColor(tk.accent.Alpha(0.32)),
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
										if h <= 0 {
											h = 20
										}
										if h != measuredLinesHeight.Peek() {
											measuredLinesHeight.Set(h)
											applyLayout(true)
										}
									})
								})
						})

						frameSize := frameEl.Size()
						ui.Watch(frameSize.Get, func(sz, prev ui.Size) {
							if sz.Width > 0 && sz.Width != frameWidth.Peek() {
								frameWidth.Set(sz.Width)
								if sz.Width > prev.Width+8 {
									softWrapMinRunes = 0
								}
								applyLayout(false)
							}
						})

						// Animated Footer Spacer (0 collapsed <-> 36px expanded).
						ui.Box().
							PassThrough(true).
							Style(
								s.Width(s.Fill),
								s.Overflow(s.Clip),
								s.Dynamic(func() s.Attr {
									return s.Of(
										s.Height(footerHeightAnim.Get()),
										s.Opacity(footerOpacityAnim.Get()),
									)
								}),
							)

						// Left + Attach button (28x28 circular, glides from top-left row down into footer).
						ui.Box().
							Style(
								s.Position(s.Absolute),
								s.Top(8),
								s.Left(8),
								ui.LivePose(ui.AnimatedPose{Y: controlOffsetAnim}),
							).
							Children(func() {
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
										s.Radius(999),
										s.NoShrink(true),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Background(s.RGBA(255, 255, 255, 0.08)),
										s.TextColor(s.RGBA(255, 255, 255, 0.80)),
										s.Cursor(s.CursorPointer),
										s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14)), s.TextColor(s.RGB(255, 255, 255))),
										s.Disabled(s.Opacity(0.40)),
									).
									OnClick(pickImages).
									Children(func() {
										ui.Icon(sbIcon("plus")).Style(s.Width(16), s.Height(16))
									})
							})

						// Right Actions cluster: [Model ▾] [↑ / ■] (glides from top-right row down into footer).
						actionsEl := ui.Row().
							Style(
								s.Position(s.Absolute),
								s.Top(8),
								s.Right(8),
								s.Gap(8),
								s.Align(s.Center),
								ui.LivePose(ui.AnimatedPose{Y: controlOffsetAnim}),
							)

						actionsEl.Children(func() {
							// AgentModelSelect ghost trigger (.clipii-capture-menu)
							modelTriggerBtn := ui.ButtonBase().
								Label("Agent Model Selector").
								Tooltip(agentT("sidebar.agent.model.selectTooltip", "Select model & reasoning")).
								Style(
									s.Height(28),
									s.Padding(0, 8, 0, 10),
									s.Radius(999),
									s.Gap(4),
									s.Align(s.Center),
									s.Cursor(s.CursorPointer),
									s.Dynamic(func() s.Attr {
										if a.modelMenuOpen.Get() {
											return s.Of(
												s.Background(s.RGBA(255, 255, 255, 0.08)),
												s.TextColor(s.RGBA(255, 255, 255, 0.90)),
											)
										}
										return s.Of(
											s.Background(s.Transparent),
											s.TextColor(s.RGBA(255, 255, 255, 0.70)),
											s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08)), s.TextColor(s.RGBA(255, 255, 255, 0.90))),
										)
									}),
								).
								OnClick(func() {
									opening := !a.modelMenuOpen.Peek()
									a.mentionOpen.Set(false)
									if opening {
										modelPopoverView.Set("root")
										a.modelSearch.Set("")
										if !a.hasEnabledProvider() {
											a.syncLocalCLIsAsync(false)
										}
									}
									a.modelMenuOpen.Set(opening)
								}).
								Children(func() {
									ui.Text(func() string {
										_ = a.providersRev.Get()
										_ = a.selectedModelRef.Get()
										return a.activeModelButtonLabel()
									}).Style(
										s.FontSize(13),
										s.SingleLine(true),
										s.MaxLines(1),
										s.Ellipsis("…"),
										s.Dynamic(func() s.Attr {
											pw := float32(0)
											if panelWidth != nil {
												pw = panelWidth.Get()
											}
											if expanded.Get() {
												if pw > 0 && pw < sidebarCompactBreakpoint {
													return s.MaxWidth(max(float32(120), pw-140))
												}
												return s.MaxWidth(220)
											}
											if pw > 0 && pw < sidebarCompactBreakpoint {
												return s.MaxWidth(max(float32(72), pw-232))
											}
											return s.MaxWidth(140)
										}),
									)
									ui.Icon(sbIcon("chevron-down")).Style(s.Width(12), s.Height(12), s.NoShrink(true))
								})

							ui.PopoverBase(modelTriggerBtn, a.modelMenuOpen, func(panel ui.Element) {
								c.populateAgentModelSelectPopover(panel, capsMemo, panelWidth, modelPopoverView)
							}, ui.Placement{
								Side:           ui.SideTop,
								Align:          s.End,
								Offset:         8,
								EdgeMargin:     8,
								SwallowOutside: true,
							})

							// Circular 28x28 Submit / Stop button (.clipii-capture-submit): solid white #FAFAFA + dark #111113 icon.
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
									s.Radius(999),
									s.NoShrink(true),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Background(s.Hex("#FAFAFA")),
									s.TextColor(s.Hex("#111113")),
									s.Cursor(s.CursorPointer),
									ui.Animate(controlPressTransition),
									s.Pressed(s.Scale(0.95)),
									s.Disabled(s.Opacity(0.50)),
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
									}).Style(s.Dynamic(func() s.Attr {
										if a.streamActive.Get() {
											return s.Of(s.Width(12), s.Height(12))
										}
										return s.Of(s.Width(16), s.Height(16))
									}))
								})
						})

						actionsSize := actionsEl.Size()
						ui.Watch(actionsSize.Get, func(sz, _ ui.Size) {
							if sz.Width > 0 && sz.Width != actionsWidth.Peek() {
								actionsWidth.Set(sz.Width)
								applyLayout(false)
							}
						})
					})
			})

			// Native @ Fluid Hover Mention Menu anchored 8px above capsuleEl.
			// SwallowOutside is false so clicking back into the editor stays natural.
			ui.PopoverBase(capsuleEl, a.mentionOpen, func(panel ui.Element) {
				c.populateAgentMentionPopover(panel, panelWidth, insertMentionOption)
			}, ui.Placement{
				Side:           ui.SideTop,
				Align:          s.Start,
				Offset:         8,
				EdgeMargin:     8,
				MatchWidth:     true,
				SwallowOutside: false,
			})
		})
}

// populateAgentMentionPopover populates the native ui.PopoverBase panel for
// VidBee's @ mention menu with an animated FluidHoverHighlight sliding pill.
func (c *Controller) populateAgentMentionPopover(
	panel ui.Element,
	panelWidth ui.Reader[float32],
	onSelect func(composerMentionOption),
) {
	tk := cinemaSidebarTokens
	a := c.agentShell

	initIdx := a.mentionIdx.Peek()
	if initIdx < 0 {
		initIdx = 0
	}
	highlightY := ui.NewAnimated(float32(initIdx)*mentionRowHeight, mentionFluidHoverAnim)
	ui.Watch(a.mentionIdx.Get, func(idx, _ int) {
		if idx < 0 {
			idx = 0
		}
		target := float32(idx) * mentionRowHeight
		if c.disableAnimations.Peek() {
			highlightY.Jump(target)
		} else {
			highlightY.Animate(target, mentionFluidHoverAnim)
		}
	})

	panel.
		Label("Agent Mention Menu").
		Style(
			s.Padding(6),
			s.Radius(12),
			s.Background(s.Hex("#18181B")),
			s.BorderWidth(1),
			s.BorderColor(s.RGBA(255, 255, 255, 0.12)),
			s.Shadow(s.BoxShadow{Y: -6, Blur: 22, Color: s.RGBA(0, 0, 0, 0.55)}),
			s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				maxW := float32(384)
				if panelWidth != nil {
					if pw := panelWidth.Get(); pw > 0 {
						maxW = min(maxW, max(float32(180), pw-16))
					}
				}
				return s.MaxWidth(maxW)
			}),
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
			ui.Box().
				Style(
					s.Position(s.Relative),
					s.Width(s.Fill),
					s.MaxHeight(260),
					s.Overflow(s.Scroll),
				).
				Children(func() {
					ui.Dynamic(func() {
						opts := a.filteredMentionOptions(a.mentionQuery.Get())
						if len(opts) == 0 {
							ui.Text(agentT("sidebar.agent.model.noModels", "No matches")).Style(
								s.Padding(12, 10),
								s.FontSize(14),
								s.TextColor(tk.textSecondary),
							)
							return
						}

						ui.Box().
							Style(s.Position(s.Relative), s.Width(s.Fill)).
							Children(func() {
								// FluidHoverHighlight sliding pill behind the active/hovered row.
								ui.Box().
									Label("Mention Fluid Highlight").
									PassThrough(true).
									Style(
										s.Position(s.Absolute),
										s.Left(0),
										s.Right(0),
										s.Top(0),
										s.Height(mentionRowHeight),
										s.Radius(8),
										s.Background(s.RGBA(255, 255, 255, 0.08)),
										ui.LivePose(ui.AnimatedPose{Y: highlightY}),
									)

								ui.Column().Style(s.Width(s.Fill)).Children(func() {
									for i, opt := range opts {
										idx := i
										item := opt
										ui.ButtonBase().
											Label("Mention " + item.Label).
											Style(
												s.Width(s.Fill),
												s.Height(mentionRowHeight),
												s.Padding(6, 8),
												s.Radius(8),
												s.Gap(8),
												s.Align(s.Center),
												s.Justify(s.Start),
												s.Background(s.Transparent),
												s.TextColor(tk.textPrimary),
												s.Cursor(s.CursorPointer),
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
												ui.Icon(sbIcon(item.Icon)).Style(s.Width(16), s.Height(16), s.TextColor(tk.textSecondary), s.NoShrink(true))
												ui.Text(item.Label).Style(
													s.Grow(1),
													s.MinWidth(0),
													s.FontSize(14),
													s.TextAlign(s.Start),
													s.TextColor(tk.textPrimary),
													s.SingleLine(true),
													s.MaxLines(1),
													s.Ellipsis("…"),
												)
											})
									}
								})
							})
					})
				})
		})
}

// populateAgentModelSelectPopover populates the native ui.PopoverBase panel for
// VidBee's compact 2-row AgentModelSelect popover ("Model >" & "Reasoning effort >")
// that transitions cleanly in place to the searchable CommandMenu or reasoning level list.
func (c *Controller) populateAgentModelSelectPopover(
	panel ui.Element,
	capsMemo ui.Reader[harness.ModelCapabilities],
	panelWidth ui.Reader[float32],
	popoverView *ui.Signal[string],
) {
	a := c.agentShell

	panel.
		Label("Agent Model Select Popover").
		Focusable().
		Style(
			s.Radius(8),
			s.Background(s.Hex("#18181B")),
			s.BorderWidth(1),
			s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
			s.Shadow(s.BoxShadow{Y: -6, Blur: 24, Color: s.RGBA(0, 0, 0, 0.55)}),
			s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				pw := panelWidth.Get()
				avail := max(float32(180), pw-16)
				if pw <= 0 {
					avail = 288
				}
				return s.Width(min(float32(288), avail))
			}),
		).
		OnKey(func(ev ui.KeyEvent) bool {
			switch ev.Key {
			case ui.KeyEscape:
				if popoverView.Peek() != "root" {
					popoverView.Set("root")
					return true
				}
				a.modelMenuOpen.Set(false)
				return true
			case ui.KeySpace, ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown:
				return true
			}
			return false
		}).
		Children(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				ui.Dynamic(func() {
					switch popoverView.Get() {
					case "models":
						c.renderAgentModelCommandMenu(popoverView)
					case "thinking":
						c.renderAgentThinkingSubmenu(capsMemo, popoverView)
					default:
						c.renderAgentModelRootMenu(capsMemo, popoverView)
					}
				})
			})
		})

	ctx := ui.Current()
	ui.Watch(popoverView.Get, func(_, _ string) {
		ctx.Post(func() {
			if a.modelMenuOpen.Peek() && panel.Valid() {
				panel.Focus()
			}
		})
	})
}

func (c *Controller) renderAgentModelRootMenu(
	capsMemo ui.Reader[harness.ModelCapabilities],
	popoverView *ui.Signal[string],
) {
	tk := cinemaSidebarTokens
	a := c.agentShell

	ui.Column().
		Style(s.Width(s.Fill), s.Padding(6), s.Gap(2)).
		Children(func() {
			// Row 1: Model  [icon] <selectedLabel> >
			ui.ButtonBase().
				Label(agentT("sidebar.agent.model.label", "Model")).
				Style(
					s.Width(s.Fill),
					s.Padding(8, 10),
					s.Radius(6),
					s.Gap(12),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.Background(s.Transparent),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08))),
				).
				OnClick(func() {
					a.modelSearch.Set("")
					a.probePlaceholderCLIModels()
					popoverView.Set("models")
				}).
				Children(func() {
					ui.Text(agentT("sidebar.agent.model.label", "Model")).Style(
						s.NoShrink(true),
						s.FontSize(14),
						s.FontWeight(s.Medium),
						s.TextAlign(s.Start),
						s.TextColor(tk.textPrimary),
					)
					ui.Row().
						Style(s.Grow(1), s.MinWidth(0), s.Justify(s.End), s.Align(s.Center), s.Gap(6)).
						Children(func() {
							iconName := "cpu"
							if p, ok := a.activeProviderConfig(); ok && p.Kind == harness.ProviderACPCLI {
								iconName = "terminal"
							}
							ui.Icon(sbIcon(iconName)).Style(s.Width(16), s.Height(16), s.TextColor(tk.textSecondary), s.NoShrink(true))
							ui.Text(func() string {
								_ = a.providersRev.Get()
								_ = a.selectedModelRef.Get()
								return a.activeModelButtonLabel()
							}).Style(
								s.MinWidth(0),
								s.FontSize(14),
								s.TextColor(tk.textSecondary),
								s.SingleLine(true),
								s.MaxLines(1),
								s.Ellipsis("…"),
							)
							ui.Icon(sbIcon("chevron-right")).Style(s.Width(14), s.Height(14), s.TextColor(tk.textSecondary), s.NoShrink(true))
						})
				})

			// Row 2 (when >1 reasoning level): Reasoning effort  <Level> >
			levels := normalizeThinkingLevels(capsMemo.Get())
			if len(levels) > 1 {
				ui.ButtonBase().
					Label(agentT("sidebar.agent.model.reasoningEffort", "Reasoning effort")).
					Style(
						s.Width(s.Fill),
						s.Padding(8, 10),
						s.Radius(6),
						s.Gap(12),
						s.Align(s.Center),
						s.Justify(s.Start),
						s.Background(s.Transparent),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08))),
					).
					OnClick(func() {
						popoverView.Set("thinking")
					}).
					Children(func() {
						ui.Text(agentT("sidebar.agent.model.reasoningEffort", "Reasoning effort")).Style(
							s.NoShrink(true),
							s.FontSize(14),
							s.FontWeight(s.Medium),
							s.TextAlign(s.Start),
							s.TextColor(tk.textPrimary),
						)
						ui.Row().
							Style(s.Grow(1), s.MinWidth(0), s.Justify(s.End), s.Align(s.Center), s.Gap(6)).
							Children(func() {
								ui.Text(func() string {
									return thinkingLevelLabel(a.selectedThinking.Get())
								}).Style(
									s.FontSize(14),
									s.TextColor(tk.textSecondary),
									s.SingleLine(true),
								)
								ui.Icon(sbIcon("chevron-right")).Style(s.Width(14), s.Height(14), s.TextColor(tk.textSecondary), s.NoShrink(true))
							})
					})
			}
		})
}

func (c *Controller) renderAgentModelCommandMenu(popoverView *ui.Signal[string]) {
	tk := cinemaSidebarTokens
	a := c.agentShell

	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		// Top row: Back chevron + search input (Height 36) with bottom hairline border.
		ui.Row().
			Style(
				s.Width(s.Fill),
				s.Height(36),
				s.Padding(0, 8),
				s.Gap(6),
				s.Align(s.Center),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(tk.hairline),
			).
			Children(func() {
				ui.ButtonBase().
					Label("Back").
					Style(
						s.Width(24),
						s.Height(24),
						s.Radius(5),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Background(s.Transparent),
						s.TextColor(tk.textSecondary),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
					).
					OnClick(func() {
						popoverView.Set("root")
					}).
					Children(func() {
						ui.Icon(sbIcon("chevron-left")).Style(s.Width(14), s.Height(14))
					})

				inp := ui.TextInput(a.modelSearch).
					Placeholder(agentT("sidebar.agent.model.searchPlaceholder", "Search models…"))
				inp.Label(agentT("sidebar.agent.model.searchLabel", "Search models"))
				inp.Style(
					s.Grow(1),
					s.MinWidth(0),
					s.Height(28),
					s.Padding(0, 4),
					s.Background(s.Transparent),
					s.BorderWidth(0),
					s.FontSize(13),
					s.TextColor(tk.textPrimary),
					s.CaretColor(tk.textPrimary),
					s.CaretWidth(1.5),
					s.PlaceholderColor(tk.textMuted),
					s.SelectionColor(tk.accent.Alpha(0.32)),
				)
			})

		// Scrollable max-h-[280px] list of clean 36px-tall model rows (all Local Coding CLI models + BYOK).
		ui.ScrollView().
			Style(s.Width(s.Fill), s.MaxHeight(280), s.Padding(4)).
			Children(func() {
				ui.Dynamic(func() {
					_ = a.providersRev.Get()
					q := strings.ToLower(strings.TrimSpace(a.modelSearch.Get()))
					activeRef := a.selectedModelRef.Get()

					options := a.buildChatModelOptions(q)
					a.mu.RLock()
					clis := slices.Clone(a.discoveredCLIs)
					providers := slices.Clone(a.providers)
					a.mu.RUnlock()

					var extraCLIs []acpcli.CLI
					for _, cli := range clis {
						if cli.Path == "" && cli.AdapterPath == "" {
							continue
						}
						if q != "" && !strings.Contains(strings.ToLower(cli.Name), q) && !strings.Contains(strings.ToLower(cli.ID), q) {
							continue
						}
						alreadyListed := slices.ContainsFunc(providers, func(p harness.ProviderConfig) bool {
							return p.Enabled && (p.PresetID == cli.ID || p.ID == cli.ID)
						})
						if !alreadyListed {
							extraCLIs = append(extraCLIs, cli)
						}
					}

					if len(options) == 0 && len(extraCLIs) == 0 {
						if a.scanningCLIs.Get() {
							ui.Row().
								Style(s.Width(s.Fill), s.Padding(16, 12), s.Gap(8), s.Align(s.Center), s.Justify(s.Center)).
								Children(func() {
									renderAlmaLoadingOrb(almaOrbThinking, 14, true, c.disableAnimations.Peek())
									ui.Text(agentT("sidebar.agent.detectingCLIs", "Detecting local Coding CLIs…")).Style(
										s.FontSize(12.5),
										s.TextColor(tk.textSecondary),
									)
								})
							return
						}
						ui.Text(agentT("sidebar.agent.model.noModels", "No models found")).Style(
							s.Width(s.Fill),
							s.Padding(16, 12),
							s.FontSize(13),
							s.TextColor(tk.textSecondary),
							s.TextAlign(s.Center),
						)
						return
					}

					ui.Column().Style(s.Width(s.Fill), s.Gap(1)).Children(func() {
						for _, opt := range options {
							c.renderChatModelOptionRow(opt, activeRef)
						}
						for _, cli := range extraCLIs {
							c.renderDiscoveredCLIRow(cli)
						}
					})
				})
			})

		// Bottom hairline + subtle Manage AI Settings… row.
		ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(tk.hairline))
		ui.Box().Style(s.Width(s.Fill), s.Padding(4)).Children(func() {
			ui.ButtonBase().
				Label(agentT("sidebar.agent.openAISettings", "Manage AI Settings…")).
				Style(
					s.Width(s.Fill),
					s.Height(32),
					s.Padding(0, 8),
					s.Radius(6),
					s.Gap(8),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.Background(s.Transparent),
					s.TextColor(tk.textSecondary),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
				).
				OnClick(func() {
					a.modelMenuOpen.Set(false)
					if c.actions.OpenSettingsWindow != nil {
						c.actions.OpenSettingsWindow("ai")
					}
				}).
				Children(func() {
					ui.Icon(sbIcon("settings")).Style(s.Width(14), s.Height(14), s.NoShrink(true))
					ui.Text(agentT("sidebar.agent.openAISettings", "Manage AI Settings…")).Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(12.5),
						s.FontWeight(s.Medium),
						s.TextAlign(s.Start),
						s.SingleLine(true),
					)
				})
		})
	})
}

func (c *Controller) renderAgentThinkingSubmenu(
	capsMemo ui.Reader[harness.ModelCapabilities],
	popoverView *ui.Signal[string],
) {
	tk := cinemaSidebarTokens
	a := c.agentShell
	levels := normalizeThinkingLevels(capsMemo.Get())

	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		ui.Row().
			Style(
				s.Width(s.Fill),
				s.Height(34),
				s.Padding(0, 8),
				s.Gap(6),
				s.Align(s.Center),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(tk.hairline),
			).
			Children(func() {
				ui.ButtonBase().
					Label("Back").
					Style(
						s.Width(24),
						s.Height(24),
						s.Radius(5),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Background(s.Transparent),
						s.TextColor(tk.textSecondary),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(tk.hoverBg), s.TextColor(tk.textPrimary)),
					).
					OnClick(func() {
						popoverView.Set("root")
					}).
					Children(func() {
						ui.Icon(sbIcon("chevron-left")).Style(s.Width(14), s.Height(14))
					})
				ui.Text(agentT("sidebar.agent.model.reasoningEffort", "Reasoning effort")).Style(
					s.FontSize(13),
					s.FontWeight(s.Medium),
					s.TextColor(tk.textPrimary),
				)
			})

		ui.Column().Style(s.Width(s.Fill), s.Padding(4), s.Gap(2)).Children(func() {
			menuLevels := append([]harness.ThinkingLevel{""}, levels...)
			for _, lvl := range menuLevels {
				l := lvl
				lbl := thinkingLevelLabel(l)
				ui.ButtonBase().
					Label("Reasoning " + lbl).
					Style(
						s.Width(s.Fill),
						s.Height(32),
						s.Padding(6, 8),
						s.Radius(6),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr {
							if a.selectedThinking.Get() == l {
								return s.Of(
									s.Background(s.RGBA(255, 255, 255, 0.10)),
									s.TextColor(tk.textPrimary),
								)
							}
							return s.Of(
								s.Background(s.Transparent),
								s.TextColor(tk.textPrimary),
								s.Hover(s.Background(s.RGBA(255, 255, 255, 0.06))),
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
						a.modelMenuOpen.Set(false)
					}).
					Children(func() {
						ui.Text(lbl).Style(s.FontSize(13.5), s.TextAlign(s.Start))
						ui.Show(func() bool { return a.selectedThinking.Get() == l }, func() {
							ui.Icon(sbIcon("check")).Style(s.Width(15), s.Height(15), s.TextColor(tk.textPrimary), s.NoShrink(true))
						})
					})
			}
		})
	})
}

type chatModelOption struct {
	ProviderID   string
	ProviderName string
	ProviderKind harness.ProviderKind
	ModelID      string
	Label        string
	Tag          string
	Ref          string
	ModelInfo    acpcli.ModelInfo
}

func (a *agentShellState) buildChatModelOptions(query string) []chatModelOption {
	svc := a.service()
	a.mu.RLock()
	providers := slices.Clone(a.providers)
	cachedByProvider := make(map[string][]acpcli.ModelInfo, len(a.providerModels))
	for k, v := range a.providerModels {
		cachedByProvider[k] = slices.Clone(v)
	}
	a.mu.RUnlock()

	matchesQuery := func(fields ...string) bool {
		if query == "" {
			return true
		}
		for _, f := range fields {
			if strings.Contains(strings.ToLower(f), query) {
				return true
			}
		}
		return false
	}

	var out []chatModelOption
	for _, p := range providers {
		if !p.Enabled {
			continue
		}
		if p.Kind == harness.ProviderACPCLI {
			models := cachedByProvider[p.ID]
			if len(models) == 0 && svc != nil {
				models = svc.InstantCLIModels(p.ID)
			}
			if len(models) == 0 {
				id := p.ModelID
				if id == "" {
					id = "default"
				}
				models = []acpcli.ModelInfo{{ID: id, Name: id}}
			}
			for _, m := range models {
				label := strings.TrimSpace(m.Name)
				if label == "" {
					label = m.ID
				}
				tag := p.Name
				if m.ID == "default" {
					label = p.Name
					tag = "CLI"
				} else if label == tag {
					tag = "CLI"
				}
				if !matchesQuery(p.Name, p.ID, p.PresetID, m.ID, label) {
					continue
				}
				out = append(out, chatModelOption{
					ProviderID:   p.ID,
					ProviderName: p.Name,
					ProviderKind: p.Kind,
					ModelID:      m.ID,
					Label:        label,
					Tag:          tag,
					Ref:          formatModelRef(p.ID, m.ID),
					ModelInfo:    m,
				})
			}
			continue
		}

		// BYOK provider: merge CachedModels (plus configured ModelID).
		models := cachedByProvider[p.ID]
		if len(models) == 0 && svc != nil {
			models = svc.CachedModels(p.ID)
		}
		if len(models) > 0 {
			seen := make(map[string]bool, len(models)+1)
			if p.ModelID != "" {
				seen[p.ModelID] = true
				lbl := shortModelLabel(p.ModelID, p.Name)
				if matchesQuery(p.Name, p.ID, p.PresetID, p.ModelID, lbl) {
					tag := p.Name
					if tag == lbl {
						tag = ""
					}
					out = append(out, chatModelOption{
						ProviderID:   p.ID,
						ProviderName: p.Name,
						ProviderKind: p.Kind,
						ModelID:      p.ModelID,
						Label:        lbl,
						Tag:          tag,
						Ref:          formatModelRef(p.ID, p.ModelID),
						ModelInfo:    acpcli.ModelInfo{ID: p.ModelID, Name: lbl},
					})
				}
			}
			for _, m := range models {
				if m.ID == "" || seen[m.ID] {
					continue
				}
				seen[m.ID] = true
				lbl := strings.TrimSpace(m.Name)
				if lbl == "" {
					lbl = shortModelLabel(m.ID, p.Name)
				}
				if !matchesQuery(p.Name, p.ID, p.PresetID, m.ID, lbl) {
					continue
				}
				tag := p.Name
				if tag == lbl {
					tag = ""
				}
				out = append(out, chatModelOption{
					ProviderID:   p.ID,
					ProviderName: p.Name,
					ProviderKind: p.Kind,
					ModelID:      m.ID,
					Label:        lbl,
					Tag:          tag,
					Ref:          formatModelRef(p.ID, m.ID),
					ModelInfo:    m,
				})
			}
			continue
		}

		lbl := shortModelLabel(p.ModelID, p.Name)
		if !matchesQuery(p.Name, p.ID, p.PresetID, p.ModelID, lbl) {
			continue
		}
		tag := p.Name
		if tag == lbl {
			tag = ""
		}
		out = append(out, chatModelOption{
			ProviderID:   p.ID,
			ProviderName: p.Name,
			ProviderKind: p.Kind,
			ModelID:      p.ModelID,
			Label:        lbl,
			Tag:          tag,
			Ref:          formatModelRef(p.ID, p.ModelID),
			ModelInfo:    acpcli.ModelInfo{ID: p.ModelID, Name: lbl},
		})
	}
	return out
}

func shortModelLabel(modelID, fallback string) string {
	if modelID == "" {
		return fallback
	}
	if idx := strings.LastIndex(modelID, "/"); idx >= 0 && idx+1 < len(modelID) {
		return modelID[idx+1:]
	}
	return modelID
}

func (c *Controller) renderChatModelOptionRow(opt chatModelOption, activeRef string) {
	tk := cinemaSidebarTokens
	a := c.agentShell
	selected := activeRef == opt.Ref

	iconName := "cpu"
	if opt.ProviderKind == harness.ProviderACPCLI {
		iconName = "terminal"
	}

	ui.ButtonBase().
		Label(opt.Label).
		Style(
			s.Width(s.Fill),
			s.Height(36),
			s.Padding(6, 8, 6, 12),
			s.Radius(6),
			s.Gap(10),
			s.Align(s.Center),
			s.Justify(s.Start),
			s.Cursor(s.CursorPointer),
			s.Background(s.Transparent),
			s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08))),
		).
		OnClick(func() {
			a.selectedModelRef.Set(opt.Ref)
			// Default smoothly to "" (model default) when switching models rather than forcing slow xhigh.
			nextThinking := harness.ThinkingLevel("")
			a.selectedThinking.Set(nextThinking)
			a.modelMenuOpen.Set(false)
			if svc := a.service(); svc != nil {
				if tid := a.activeThreadID.Peek(); tid != "" {
					_ = svc.Store.SetThreadModel(context.Background(), tid, opt.Ref, nextThinking)
				}
			}
		}).
		Children(func() {
			ui.Icon(sbIcon(iconName)).Style(s.Width(16), s.Height(16), s.TextColor(tk.textSecondary), s.NoShrink(true))
			ui.Text(opt.Label).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(13.5),
				s.TextAlign(s.Start),
				s.TextColor(tk.textPrimary),
				s.SingleLine(true),
				s.MaxLines(1),
				s.Ellipsis("…"),
			)
			if opt.Tag != "" {
				ui.Text(opt.Tag).Style(
					s.MaxWidth(92),
					s.NoShrink(true),
					s.FontSize(12),
					s.FontFeatures("tnum"),
					s.TextColor(tk.textSecondary),
					s.SingleLine(true),
					s.MaxLines(1),
					s.Ellipsis("…"),
				)
			}
			if selected {
				ui.Icon(sbIcon("check")).Style(s.Width(14), s.Height(14), s.TextColor(tk.accent), s.NoShrink(true))
			}
		})
}

func (c *Controller) renderDiscoveredCLIRow(cli acpcli.CLI) {
	tk := cinemaSidebarTokens
	ui.Row().
		Style(
			s.Width(s.Fill),
			s.Height(36),
			s.Padding(6, 8, 6, 12),
			s.Radius(6),
			s.Gap(10),
			s.Align(s.Center),
		).
		Children(func() {
			ui.Icon(sbIcon("terminal")).Style(s.Width(16), s.Height(16), s.TextColor(tk.textMuted), s.NoShrink(true))
			ui.Text(cli.Name).Style(s.Grow(1), s.MinWidth(0), s.FontSize(13.5), s.TextColor(tk.textSecondary), s.SingleLine(true))
			ui.Text(cli.Login).Style(s.FontSize(12), s.TextColor(tk.textMuted), s.NoShrink(true))
		})
}

func (a *agentShellState) activeModelButtonLabel() string {
	p, info, ok := a.activeProviderAndModelInfo()
	if !ok {
		return agentT("sidebar.agent.model.selectModel", "Select Model")
	}
	if p.Kind == harness.ProviderACPCLI && (p.ModelID == "" || p.ModelID == "default") {
		return p.Name
	}
	if info.Name != "" && info.Name != "Default" && info.ID == p.ModelID {
		return info.Name
	}
	if p.ModelID != "" {
		return shortModelLabel(p.ModelID, p.Name)
	}
	return p.Name
}

func parseThinkingEffort(raw string) harness.ThinkingLevel {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "off", "none":
		return harness.ThinkingOff
	case "minimal", "min":
		return harness.ThinkingMinimal
	case "low":
		return harness.ThinkingLow
	case "medium", "med":
		return harness.ThinkingMedium
	case "high":
		return harness.ThinkingHigh
	case "xhigh":
		return harness.ThinkingXHigh
	case "max":
		return harness.ThinkingMax
	default:
		return ""
	}
}

func normalizeThinkingLevels(caps harness.ModelCapabilities) []harness.ThinkingLevel {
	if len(caps.ThinkingLevels) > 0 {
		out := make([]harness.ThinkingLevel, 0, len(caps.ThinkingLevels))
		for _, l := range caps.ThinkingLevels {
			switch l {
			case harness.ThinkingOff, harness.ThinkingMinimal, harness.ThinkingLow, harness.ThinkingMedium, harness.ThinkingHigh, harness.ThinkingXHigh, harness.ThinkingMax:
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
	case "":
		return agentT("sidebar.agent.thinking.default", "Default")
	case harness.ThinkingOff:
		return agentT("sidebar.agent.thinking.off", "Off")
	case harness.ThinkingMinimal:
		return agentT("sidebar.agent.thinking.minimal", "Minimal")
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
