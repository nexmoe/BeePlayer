package agentpane

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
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
	composerMenuOffset          = float32(14) // 8px inside the capsule, 6px between glass surfaces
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
	return computeComposerTextRangesForPalette(text, chrome.Cinema)
}

func computeComposerTextRangesForPalette(text string, tk chrome.Palette) ([]ui.TextRange, []runeRange) {
	if text == "" {
		return nil, nil
	}
	matches := composerMentionBadgeRe.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return nil, nil
	}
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
			Color:      tk.TextPrimary,
			Weight:     s.Medium,
			Background: tk.Tint(0.12),
			Radius:     6,
			PaddingX:   4,
		})
		runes = append(runes, runeRange{start: startRune, end: endRune})
	}
	return ranges, runes
}

// renderChatComposer renders VidBee's Clipii floating dark capsule composer:
// a sleek 44px single-line pill (radius 28px) that springs smoothly into a multiline
// card (radius 20px) ONLY when text wraps past 1 line, contains \n, or has images.
func (a *Workspace) renderChatComposer(panelWidth ui.Reader[float32]) {
	tk := chrome.WindowPalette(ui.Untrack(a.isDark))
	ctx := ui.Current()
	placeholder := i18n.T("sidebar.agent.composerPlaceholder")
	if a.host.ChatScope != "" {
		placeholder = i18n.T("sidebar.agent.chatPlaceholder")
	}

	expanded := ui.NewSignal(false)
	focused := ui.NewSignal(false)
	plusMenuView := ui.NewSignal("root")     // "root" | "skills"
	modelPopoverView := ui.NewSignal("root") // "root" | "models" | "thinking" | "permissions"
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
		r, _ := computeComposerTextRangesForPalette(a.draft.Get(), tk)
		return r
	}, nil)

	// Model capability check for Vision & Thinking levels (respecting CLI ModelInfo.ThinkingEffort).
	capsMemo := ui.NewMemoFunc(func() harness.ModelCapabilities {
		_ = a.providersRev.Get()
		_ = a.selectedModelRef.Get()
		return a.activeModelCapabilities()
	}, nil)

	applyLayout := func(animate bool) {
		txt := a.draft.Peek()
		hasAttachments := len(a.attachments.Peek()) > 0 || len(a.attachedFiles.Peek()) > 0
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
		if hasAttachments || strings.Contains(txt, "\n") {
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

		useAnim := animate && !a.host.DisableAnimations.Peek()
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
		return len(a.draft.Get()) + len(a.attachments.Get())*100000 + len(a.attachedFiles.Get())*1000000 + strings.Count(a.draft.Get(), "\n")*1000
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
		if !mygo.App.IsReady() {
			att, err := saveComposerImage(svc, tid, name, data)
			if err != nil {
				a.setComposerError(err.Error(), false)
				return
			}
			a.attachments.Set(append(slices.Clone(a.attachments.Peek()), att))
			return
		}
		pending := harness.ImageAttachment{ID: "pending-" + rand.Text(), Name: name}
		a.attachments.Set(append(slices.Clone(a.attachments.Peek()), pending))
		go func() {
			att, err := saveComposerImage(svc, tid, name, data)
			a.host.Post(func() {
				if svc != a.service() {
					return
				}
				a.finishImage(tid, pending.ID, att, err)
			})
		}()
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
				if data, err := readComposerImage(p); err == nil {
					attachImageBytes(filepath.Base(p), data)
				} else {
					a.setComposerError(err.Error(), false)
				}
			}
			return
		}
		if !mygo.App.IsReady() {
			return
		}
		target := a.activeThreadID.Peek()
		go func() {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Title:    i18n.T("sidebar.agent.attachImages"),
				Multiple: true,
				Filters: []mygo.FileFilter{
					{Name: "Images", Extensions: []string{"png", "jpg", "jpeg", "gif", "webp", "heic", "heif", "avif", "tiff", "bmp"}},
				},
			})
			if err != nil || len(paths) == 0 {
				return
			}
			for _, p := range paths {
				data, err := readComposerImage(p)
				if err != nil {
					ctx.Post(func() {
						if a.activeThreadID.Peek() == target {
							a.setComposerError(err.Error(), false)
						}
					})
					continue
				}
				name := filepath.Base(p)
				ctx.Post(func() {
					if a.activeThreadID.Peek() == target {
						attachImageBytes(name, data)
					}
				})
			}
		}()
	}

	insertSkillFromPlusMenu := func(opt composerMentionOption) {
		token := opt.InsertToken + " "
		cur := a.draft.Peek()
		if taPtr != nil && taPtr.Valid() {
			caretStart, caretEnd := taPtr.TextSelection()
			rs := []rune(cur)
			if caretStart < 0 || caretStart > len(rs) {
				caretStart = len(rs)
			}
			if caretEnd < caretStart || caretEnd > len(rs) {
				caretEnd = caretStart
			}
			prefix := ""
			if caretStart > 0 && rs[caretStart-1] != ' ' && rs[caretStart-1] != '\n' {
				prefix = " "
			}
			taPtr.ReplaceText(caretStart, caretEnd, prefix+token)
			taPtr.Focus()
			return
		}
		if cur != "" && !strings.HasSuffix(cur, " ") && !strings.HasSuffix(cur, "\n") {
			a.draft.Set(cur + " " + token)
		} else {
			a.draft.Set(cur + token)
		}
	}

	attachFilePath := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" || len(a.attachedFiles.Peek()) >= composerMaxFiles {
			return
		}
		if isImageFileExt(path) && capsMemo.Peek().Vision && len(a.attachments.Peek()) < composerMaxImages {
			if data, err := readComposerImage(path); err == nil {
				attachImageBytes(filepath.Base(path), data)
			} else {
				a.setComposerError(err.Error(), false)
			}
			return
		}
		var size int64
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			size = info.Size()
		}
		cur := slices.Clone(a.attachedFiles.Peek())
		for _, existing := range cur {
			if existing.Path == path {
				return
			}
		}
		cur = append(cur, composerFileAttachment{
			Name: filepath.Base(path),
			Path: path,
			Size: size,
		})
		a.attachedFiles.Set(cur)
	}

	pickFiles := func() {
		if len(a.attachedFiles.Peek()) >= composerMaxFiles {
			return
		}
		a.mu.RLock()
		customPick := a.pickFilesFn
		a.mu.RUnlock()
		if customPick != nil {
			paths, err := customPick()
			if err != nil {
				return
			}
			for _, p := range paths {
				attachFilePath(p)
			}
			return
		}
		if !mygo.App.IsReady() {
			return
		}
		target := a.activeThreadID.Peek()
		go func() {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Title:    i18n.T("sidebar.agent.attachFiles"),
				Multiple: true,
			})
			if err != nil || len(paths) == 0 {
				return
			}
			for _, p := range paths {
				fp := p
				ctx.Post(func() {
					if a.activeThreadID.Peek() == target {
						attachFilePath(fp)
					}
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
		files := a.attachedFiles.Peek()
		imgIDs := make([]string, 0, len(atts))
		for _, att := range atts {
			if strings.HasPrefix(att.ID, "pending-") {
				return
			}
			if len(att.SliceIDs) > 0 {
				imgIDs = append(imgIDs, att.SliceIDs...)
			} else {
				imgIDs = append(imgIDs, att.ID)
			}
		}
		if a.submitMessage(text, a.editingMsgID.Peek(), imgIDs, files) {
			a.cancelEditMessage()
			a.persistDraft(true)
		}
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
						s.BorderColor(tk.Border.Alpha(0.5)),
						s.Background(tk.RaisedBg.Alpha(0.85)),
						s.Justify(s.SpaceBetween),
						s.Align(s.Center),
					).
					Children(func() {
						ui.Row().Style(s.Gap(6.5), s.Align(s.Center)).Children(func() {
							ui.Icon(chrome.Icon("pencil")).Style(s.Width(13), s.Height(13), s.TextColor(tk.TextPrimary), s.NoShrink(true))
							ui.Text(i18n.T("sidebar.agent.editBanner")).Style(
								s.FontSize(12.5),
								s.LineHeight(1.35),
								s.TextColor(tk.TextPrimary),
							)
						})
						ui.ButtonBase().
							Label(i18n.T("sidebar.agent.cancelEdit")).
							Tooltip(i18n.T("sidebar.agent.cancel")).
							Style(
								s.Width(19.5),
								s.Height(19.5),
								s.Radius(9.75),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Background(s.Transparent),
								s.TextColor(tk.TextMuted),
								s.Cursor(s.CursorPointer),
								s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
							).
							OnClick(func() {
								a.cancelEditMessage()
							}).
							Children(func() {
								ui.Icon(chrome.Icon("x")).Style(s.Width(13), s.Height(13))
							})
					})
			})
			// Unified native MyGo Liquid Glass composer capsule across both the
			// floating Home Agent window and the player sidebar, falling back to
			// a clean neutral translucent fill only when glass is reduced.
			// During light-mode offscreen morph caching, the bottom region of the
			// cached layer is transparent over the window glass, so use a matching
			// frosted light pill until morph settle hands off to live Liquid Glass.
			lightMorphPill := func() bool {
				return !tk.Dark && a.composerLiquidGlass() && a.isMorphing()
			}
			capsuleEl := ui.Column().
				Label("Agent Composer Capsule").
				MaterialFunc(func() ui.Material {
					if a.composerLiquidGlass() && !lightMorphPill() {
						return glass.Glass{Interactive: true}
					}
					return nil
				}).
				Style(
					s.Width(s.Fill),
					s.MinHeight(44),
					s.Overflow(s.Clip),
					s.Dynamic(func() s.Attr {
						rad := s.Radius(capsuleRadius.Get())
						if lightMorphPill() {
							return s.Of(
								rad,
								s.Background(s.RGBA(255, 255, 255, 0.84)),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(0, 0, 0, 0.08)),
								s.Shadow(
									s.BoxShadow{Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.06)},
									s.BoxShadow{Y: 3, Blur: 12, Color: s.RGBA(0, 0, 0, 0.07)},
								),
							)
						}
						if a.composerLiquidGlass() {
							if tk.Dark {
								return s.Of(
									rad,
									s.Background(s.Transparent),
									s.BorderWidth(0),
									s.Shadow(s.BoxShadow{Y: 6, Blur: 20, Color: s.RGBA(0, 0, 0, 0.28)}),
								)
							}
							return s.Of(
								rad,
								s.Background(s.Transparent),
								s.BorderWidth(0),
								s.Shadow(
									s.BoxShadow{Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.08)},
									s.BoxShadow{Y: 3, Blur: 12, Color: s.RGBA(0, 0, 0, 0.07)},
								),
							)
						}
						if tk.Dark {
							bg := s.RGBA(255, 255, 255, 0.11)
							bc := s.RGBA(255, 255, 255, 0.22)
							if focused.Get() {
								bg = s.RGBA(255, 255, 255, 0.14)
								bc = s.RGBA(255, 255, 255, 0.34)
							}
							return s.Of(
								rad,
								s.BorderWidth(1),
								s.Background(bg),
								s.BorderColor(bc),
								s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.24)}),
							)
						}
						bg := s.RGBA(0, 0, 0, 0.055)
						bc := s.RGBA(0, 0, 0, 0.12)
						if focused.Get() {
							bg = s.RGBA(0, 0, 0, 0.04)
							bc = s.RGBA(0, 0, 0, 0.22)
						}
						return s.Of(
							rad,
							s.BorderWidth(1),
							s.Background(bg),
							s.BorderColor(bc),
							s.Shadow(
								s.BoxShadow{Y: 1, Blur: 4, Color: s.RGBA(0, 0, 0, 0.05)},
								s.BoxShadow{Y: 4, Blur: 12, Color: s.RGBA(0, 0, 0, 0.06)},
							),
						)
					}),
				)

			capsuleEl.Children(func() {
				// Attachments strip (Vision images + attached files; forces expanded=true).
				ui.Show(func() bool { return len(a.attachments.Get()) > 0 || len(a.attachedFiles.Get()) > 0 }, func() {
					ui.Row().
						Label("Composer Attachments Strip").
						Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Align(s.Center), s.Padding(12, 12, 4, 12)).
						Children(func() {
							ui.Dynamic(func() {
								atts := a.attachments.Get()
								replyState := a.replyUIState(a.activeThreadID.Peek())
								for _, att := range atts {
									item := att
									bmpSig := replyState.loadArtifactBitmap(item.FilePath)
									ui.Box().
										Label("Attachment "+item.Name).
										Style(
											s.Position(s.Relative),
											s.Width(64),
											s.Height(64),
											s.Radius(12),
											s.Background(tk.PopupBg),
											s.BorderWidth(1),
											s.BorderColor(tk.Border),
											s.Overflow(s.Clip),
										).
										Children(func() {
											ui.Show(func() bool { return bmpSig.Get() != nil }, func() {
												img := ui.Image(func() ui.ImageSource { return bmpSig.Get() }).
													Fit(ui.Cover).
													Style(s.Width(64), s.Height(64))
												fileElement(img, item.FilePath, a.revealFile)
											}, func() {
												ui.Box().Style(s.Width(64), s.Height(64), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
													ui.Icon(chrome.Icon("camera")).Style(s.Width(20), s.Height(20), s.TextColor(tk.TextMuted))
												})
											})
											ui.ButtonBase().
												Label("Remove attachment "+item.Name).
												Style(
													s.Position(s.Absolute),
													s.Top(2),
													s.Right(2),
													s.Width(20),
													s.Height(20),
													s.Radius(10),
													s.Background(tk.PopupBg.Alpha(0.90)),
													s.TextColor(tk.TextPrimary),
													s.Align(s.Center),
													s.Justify(s.Center),
													s.Cursor(s.CursorPointer),
													s.Hover(s.Background(tk.PopupBg)),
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
													ui.Icon(chrome.Icon("x")).Style(s.Width(12), s.Height(12))
												})
										})
								}

								files := a.attachedFiles.Get()
								chipBg := s.RGBA(255, 255, 255, 0.12)
								chipBorder := s.RGBA(255, 255, 255, 0.18)
								if !tk.Dark {
									chipBg = s.RGBA(0, 0, 0, 0.06)
									chipBorder = s.RGBA(0, 0, 0, 0.10)
								}
								for _, f := range files {
									fileItem := f
									ui.Row().
										Label("File attachment "+fileItem.Name).
										Style(
											s.Height(30),
											s.MaxWidth(210),
											s.Padding(0, 6, 0, 9),
											s.Gap(6),
											s.Radius(999),
											s.Align(s.Center),
											s.Background(chipBg),
											s.BorderWidth(1),
											s.BorderColor(chipBorder),
										).
										Children(func() {
											ui.Icon(chrome.Icon("file")).Style(s.Width(13), s.Height(13), s.TextColor(tk.TextSecondary), s.NoShrink(true))
											fileElement(ui.Text(fileItem.Name), fileItem.Path, a.revealFile).Style(
												s.MinWidth(0),
												s.FontSize(12),
												s.FontWeight(s.Medium),
												s.TextColor(tk.TextPrimary),
												s.SingleLine(true),
												s.MaxLines(1),
												s.Ellipsis("…"),
											)
											ui.ButtonBase().
												Label("Remove file "+fileItem.Name).
												Style(
													s.Width(18),
													s.Height(18),
													s.Radius(9),
													s.NoShrink(true),
													s.Align(s.Center),
													s.Justify(s.Center),
													s.Background(s.Transparent),
													s.TextColor(tk.TextSecondary),
													s.Cursor(s.CursorPointer),
													s.Hover(s.Background(tk.Tint(0.14)), s.TextColor(tk.TextPrimary)),
												).
												OnClick(func() {
													cur := a.attachedFiles.Peek()
													next := make([]composerFileAttachment, 0, len(cur))
													for _, x := range cur {
														if x.Path != fileItem.Path {
															next = append(next, x)
														}
													}
													a.attachedFiles.Set(next)
												}).
												Children(func() {
													ui.Icon(chrome.Icon("x")).Style(s.Width(11), s.Height(11))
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
										Placeholder(placeholder).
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
									ta.Label(i18n.T("sidebar.agent.composerLabel"))
									placeholderColor := tk.TextPrimary.Alpha(0.50)
									if tk.Dark {
										placeholderColor = tk.TextPrimary.Alpha(0.58)
									}
									ta.Style(
										s.Width(s.Fill),
										s.Height(s.Fill),
										s.MinHeight(composerMinHeight),
										s.MaxHeight(composerMaxHeight),
										s.Padding(4, 8),
										s.FontSize(14),
										s.LineHeight(1.43),
										s.TextColor(tk.TextPrimary),
										s.CaretColor(tk.TextPrimary),
										s.CaretWidth(1.5),
										s.PlaceholderColor(placeholderColor),
										s.SelectionColor(tk.Accent.Alpha(0.32)),
										s.Background(s.Transparent),
									)
									ta.OnFocus(func(in bool) {
										focused.Set(in)
									})
									taPtr = ta
									a.bindTVControl("composer:input", ta.Element, false, func() {
										if a.host.OpenTVInput != nil {
											a.host.OpenTVInput(ta.Element, a.draft, submitDraft)
											return
										}
										ta.Focus()
									})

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

						// Left + menu button (28x28 circular, opens Liquid Glass menu for Skills, Images, Files).
						ui.Box().
							Style(
								s.Position(s.Absolute),
								s.Top(8),
								s.Left(8),
								ui.LivePose(ui.AnimatedPose{Y: controlOffsetAnim}),
							).
							Children(func() {
								togglePlusMenu := func() {
									opening := !a.plusMenuOpen.Peek()
									a.mentionOpen.Set(false)
									a.modelMenuOpen.Set(false)
									if opening {
										plusMenuView.Set("root")
									}
									a.plusMenuOpen.Set(opening)
								}
								plusBtn := ui.ButtonBase().
									Label(i18n.T("sidebar.agent.plusMenu")).
									Tooltip(i18n.T("sidebar.agent.plusMenu")).
									Style(
										s.Width(28),
										s.Height(28),
										s.Radius(999),
										s.NoShrink(true),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Cursor(s.CursorPointer),
										s.Dynamic(func() s.Attr {
											tvFocus := s.Attr{}
											if a.isBigScreen() {
												ring := s.RGBA(255, 255, 255, 0.90)
												if !tk.Dark {
													ring = tk.Accent
												}
												tvFocus = s.Of(s.BorderWidth(2), s.BorderColor(s.Transparent),
													s.Focused(s.Background(tk.Accent.Alpha(0.24)), s.TextColor(tk.TextPrimary), s.BorderColor(ring)))
											}
											if a.plusMenuOpen.Get() {
												return s.Of(
													s.Background(tk.Tint(0.16)),
													s.TextColor(tk.TextPrimary),
													tvFocus,
												)
											}
											return s.Of(
												s.Background(tk.Tint(0.08)),
												s.TextColor(tk.TextPrimary.Alpha(0.84)),
												s.Hover(s.Background(tk.Tint(0.14)), s.TextColor(tk.TextPrimary)),
												tvFocus,
											)
										}),
									).
									OnClick(togglePlusMenu).
									Children(func() {
										ui.Icon(chrome.Icon("plus")).Style(
											s.Width(16),
											s.Height(16),
											ui.Animate(studio.ChevronRotateTransition),
											s.Dynamic(func() s.Attr {
												if a.plusMenuOpen.Get() {
													return s.Rotate(45)
												}
												return s.Rotate(0)
											}),
										)
									})

								a.bindTVControl("composer:plus", plusBtn, false, togglePlusMenu)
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
								Tooltip(i18n.T("sidebar.agent.model.selectTooltip")).
								Style(
									s.Height(28),
									s.Padding(0, 8, 0, 10),
									s.Radius(999),
									s.Gap(4),
									s.Align(s.Center),
									s.Cursor(s.CursorPointer),
									s.Dynamic(func() s.Attr {
										tvFocus := s.Attr{}
										if a.isBigScreen() {
											ring := s.RGBA(255, 255, 255, 0.90)
											if !tk.Dark {
												ring = tk.Accent
											}
											tvFocus = s.Of(s.BorderWidth(2), s.BorderColor(s.Transparent),
												s.Focused(s.Background(tk.Accent.Alpha(0.24)), s.TextColor(tk.TextPrimary), s.BorderColor(ring)))
										}
										if a.modelMenuOpen.Get() {
											return s.Of(
												s.Background(tk.Tint(0.08)),
												s.TextColor(tk.TextPrimary.Alpha(0.90)),
												tvFocus,
											)
										}
										return s.Of(
											s.Background(s.Transparent),
											s.TextColor(tk.TextPrimary.Alpha(0.70)),
											s.Hover(s.Background(tk.Tint(0.08)), s.TextColor(tk.TextPrimary.Alpha(0.90))),
											tvFocus,
										)
									}),
								).
								OnClick(func() {
									opening := !a.modelMenuOpen.Peek()
									a.plusMenuOpen.Set(false)
									a.mentionOpen.Set(false)
									if opening {
										modelPopoverView.Set("root")
										a.modelSearch.Set("")
										if !a.hasEnabledProvider() {
											a.syncLocalCLIsAsync()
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
												if pw > 0 && pw < chrome.CompactBreakpoint {
													return s.MaxWidth(max(float32(120), pw-140))
												}
												return s.MaxWidth(220)
											}
											if pw > 0 && pw < chrome.CompactBreakpoint {
												return s.MaxWidth(max(float32(72), pw-232))
											}
											return s.MaxWidth(140)
										}),
									)
									ui.Dynamic(func() {
										if a.permissionMode.Get() == harness.PermissionModeBypass {
											a.renderPermissionIcon(harness.PermissionModeBypass, 14)
										} else {
											ui.Icon(chrome.Icon("chevron-down")).Style(s.Width(12), s.Height(12), s.NoShrink(true))
										}
									})
								})

							ui.PopoverBase(modelTriggerBtn, a.modelMenuOpen, func(panel ui.Element) {
								a.populateModelSelectPopover(panel, capsMemo, panelWidth, modelPopoverView)
							}, ui.Placement{
								Side:           ui.SideTop,
								Align:          s.End,
								Offset:         composerMenuOffset,
								EdgeMargin:     8,
								SwallowOutside: true,
							})

							a.bindTVControl("composer:model", modelTriggerBtn, false, func() {
								opening := !a.modelMenuOpen.Peek()
								a.mentionOpen.Set(false)
								if opening {
									modelPopoverView.Set("root")
									a.modelSearch.Set("")
									if !a.hasEnabledProvider() {
										a.syncLocalCLIsAsync()
									}
								}
								a.modelMenuOpen.Set(opening)
							})

							// Circular 28x28 Submit / Stop button (.clipii-capture-submit).
							sendAction := func() {
								if a.streamActive.Peek() {
									a.abortActiveRun()
									return
								}
								submitDraft()
							}
							sendBtn := ui.ButtonBase().
								Label(func() string {
									if a.streamActive.Get() {
										return i18n.T("sidebar.agent.stop")
									}
									return i18n.T("sidebar.agent.send")
								}).
								Disabled(func() bool {
									if a.streamActive.Get() {
										return false
									}
									return slices.ContainsFunc(a.attachments.Get(), func(att harness.ImageAttachment) bool { return strings.HasPrefix(att.ID, "pending-") }) || strings.TrimSpace(a.draft.Get()) == "" && len(a.attachments.Get()) == 0 && len(a.attachedFiles.Get()) == 0
								}).
								Style(
									s.Width(28),
									s.Height(28),
									s.Radius(999),
									s.NoShrink(true),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Background(tk.PrimaryActionBg()),
									s.TextColor(tk.PrimaryActionText()),
									s.Cursor(s.CursorPointer),
									ui.Animate(chrome.ControlPress),
									s.Pressed(s.Scale(0.95)),
									s.Disabled(s.Opacity(0.50)),
									s.Dynamic(func() s.Attr {
										if !a.isBigScreen() {
											return s.Attr{}
										}
										return s.Focused(s.BorderWidth(2), s.BorderColor(tk.Accent), s.Scale(1.1))
									}),
								).
								OnClick(sendAction).
								Children(func() {
									ui.Icon(func() *ui.SVG {
										if a.streamActive.Get() {
											return chrome.Icon("stop")
										}
										return chrome.Icon("arrow-up")
									}).Style(s.Dynamic(func() s.Attr {
										if a.streamActive.Get() {
											return s.Of(s.Width(12), s.Height(12))
										}
										return s.Of(s.Width(16), s.Height(16))
									}))
								})
							a.bindTVControl("composer:send", sendBtn, false, sendAction)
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

			// Liquid Glass "+" menu anchored flush with the left edge of capsuleEl.
			ui.PopoverBase(capsuleEl, a.plusMenuOpen, func(panel ui.Element) {
				a.populatePlusMenuPopover(
					panel,
					capsMemo,
					panelWidth,
					plusMenuView,
					insertSkillFromPlusMenu,
					pickImages,
					pickFiles,
				)
			}, ui.Placement{
				Side:           ui.SideTop,
				Align:          s.Start,
				Offset:         6,
				EdgeMargin:     8,
				SwallowOutside: true,
			})

			// Native @ Fluid Hover Mention Menu anchored 8px above capsuleEl.
			// SwallowOutside is false so clicking back into the editor stays natural.
			ui.PopoverBase(capsuleEl, a.mentionOpen, func(panel ui.Element) {
				a.populateMentionPopover(panel, panelWidth, insertMentionOption)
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

// populateMentionPopover populates the native ui.PopoverBase panel for
func readClipboardImageBytes(ctx *ui.Context) []byte {
	if ctx != nil {
		imageFormats := []transfer.Format{
			transfer.Format("image/png"),
			transfer.Format("image/jpeg"),
			transfer.Format("image/webp"),
			transfer.Format("image/gif"),
			transfer.Format("image/heic"),
			transfer.Format("image/avif"),
			transfer.Format("image/tiff"),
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
