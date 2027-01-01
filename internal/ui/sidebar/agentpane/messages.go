package agentpane

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

// One immutable snapshot per branch revision. Mounted rows share its message
// index and sibling order, including while scrolling back through older turns.
type messageBranch struct {
	thread    harness.Thread
	ids       []string
	positions map[string]int
	versions  map[string][]string
}

func (a *Workspace) messageBranchSnapshot(tid string) *messageBranch {
	v := &messageBranch{}
	a.mu.RLock()
	if th := a.threads[tid]; th != nil {
		v.thread = *th
		v.thread.Messages = slices.Clone(th.Messages)
	}
	a.mu.RUnlock()
	v.positions = make(map[string]int, len(v.thread.Messages))
	v.versions = make(map[string][]string)
	for i := range v.thread.Messages {
		m := &v.thread.Messages[i]
		v.positions[m.ID] = i
		v.versions[m.ParentID] = append(v.versions[m.ParentID], m.ID)
	}
	for id := v.thread.LeafID; id != ""; {
		pos, ok := v.positions[id]
		if !ok || pos < 0 {
			break
		}
		v.ids = append(v.ids, id)
		// Mark visited positions in place to terminate malformed cyclic histories.
		v.positions[id] = -pos - 1
		id = v.thread.Messages[pos].ParentID
	}
	for _, id := range v.ids {
		v.positions[id] = -v.positions[id] - 1
	}
	slices.Reverse(v.ids)
	return v
}

func (a *Workspace) renderMessageBranch(
	tid string,
	panelWidth, viewport ui.Reader[float32],
) *ui.ListElement[string, string] {
	replyState := a.replyUIState(tid)
	baseOpts := a.buildReplyOptions(panelWidth, tid)
	baseOpts.turnFoldRev = ui.NewSignal(0)

	// Stable keyed message ID slice so adding a new user/assistant turn mounts
	// ONLY the new row without flickering or tearing down prior messages.
	branch := ui.NewMemo(func() *messageBranch { _ = a.branchRev.Get(); return a.messageBranchSnapshot(tid) })
	msgIDsMemo := ui.NewMemoFunc(func() []string { return branch.Get().ids }, slices.Equal)

	// Alma mpThreadFade: 120ms ease fade-in when switching active threads.
	// Skip on initial mount while the host bubble is already playing its
	// GPU-cached open morph so the cached content layer renders once without
	// per-frame redraws or layer-teardown spikes.
	listAttrs := []s.Attr{s.Width(s.Fill), s.Height(s.Fill)}
	if !a.host.DisableAnimations.Peek() && !ui.Untrack(a.isMorphing) {
		fadeAnim := ui.Keyframes([]ui.Keyframe{
			{At: 0, Value: 0},
			{At: mpThreadDur, Value: 1, Ease: mpThreadCurve},
		}, ui.KeyframeOptions{NonMotion: true})
		listAttrs = append(listAttrs, ui.LiveOpacity(fadeAnim))
	}

	// Alma mainpane.go keeps the selected branch in a measured list.
	// Mount visible turns and a small buffer for scrolling back into history.
	list := ui.List(msgIDsMemo, func(id string) string { return id }, func(msgID string, row ui.ListRow) {
		view := ui.Untrack(branch.Get)
		pos, ok := view.positions[msgID]
		if !ok {
			return
		}
		initMsg := view.thread.Messages[pos]
		if initMsg.Role == "user" {
			a.renderUserMessage(tid, msgID, initMsg, baseOpts, branch, row)
			return
		}

		startedStreaming := a.streamActive.Peek() && a.streamMsgID.Peek() == msgID
		if startedStreaming {
			liveForMsg := ui.NewMemo(func() bool {
				return a.streamActive.Get() && a.streamMsgID.Get() == msgID
			})
			msgMemo := ui.NewMemoFunc(func() harness.Message {
				if a.streamMsgID.Get() == msgID {
					return a.streamMsg.Get()
				}
				_ = a.branchRev.Get()
				if m, found := a.lookupBranchMessage(tid, msgID); found {
					return m
				}
				return initMsg
			}, func(x, y harness.Message) bool {
				return x.ID == y.ID &&
					x.Text == y.Text &&
					x.ThinkingMs == y.ThinkingMs &&
					len(x.Parts) == len(y.Parts) &&
					reflect.DeepEqual(x.Parts, y.Parts)
			})
			runMemo := ui.NewMemoFunc(func() *harness.Run {
				if a.streamMsgID.Get() == msgID {
					return a.streamRun.Get()
				}
				_ = a.branchRev.Get()
				a.mu.RLock()
				r := a.latestRuns[tid]
				a.mu.RUnlock()
				if r != nil && r.MessageID == msgID {
					return r
				}
				return nil
			}, nil)
			artsMemo := ui.NewMemoFunc(func() []agent.ArtifactRef {
				if a.streamMsgID.Get() == msgID {
					return a.streamArts.Get()
				}
				_ = a.branchRev.Get()
				a.mu.RLock()
				arts := slices.Clone(a.artifacts[tid])
				a.mu.RUnlock()
				return arts
			}, nil)

			revSig := a.revealedSignal(msgID, false)
			opts := baseOpts
			opts.OnRevealed = func(rev bool) {
				if revSig.Peek() != rev {
					revSig.Set(rev)
				}
			}
			renderLiveReply(liveForMsg, viewport, opts, func(opts replyOptions) {
				renderStreamingAssistantMessageParts(
					replyState,
					msgMemo,
					runMemo,
					artsMemo,
					liveForMsg,
					opts,
				)
				ui.Show(func() bool {
					return !liveForMsg.Get() && revSig.Get()
				}, func() {
					ui.Dynamic(func() { a.renderOnlineSubtitleActions(msgMemo.Get()) })
					ui.Dynamic(func() { a.renderBranchActions(branch, msgMemo.Get(), runMemo.Get()) })
					a.renderSkillSuggestion(msgID)
				})
			})
			return
		}

		// Keep the list key stable, but rederive a settled row when a later
		// revision replaces its parts (including delayed child transcripts).
		type settledRow struct {
			msg  harness.Message
			run  *harness.Run
			arts []agent.ArtifactRef
		}
		current := ui.NewMemoFunc(func() *settledRow {
			v := branch.Get()
			pos, ok := v.positions[msgID]
			if !ok || pos < 0 {
				return nil
			}
			a.mu.RLock()
			defer a.mu.RUnlock()
			run := a.latestRuns[tid]
			if run != nil && run.MessageID != msgID {
				run = nil
			}
			return &settledRow{v.thread.Messages[pos], run, a.artifacts[tid]}
		}, func(x, y *settledRow) bool { return reflect.DeepEqual(x, y) })
		revSig := a.revealedSignal(msgID, true)
		opts := baseOpts
		opts.OnRevealed = func(rev bool) {
			if revSig.Peek() != rev {
				revSig.Set(rev)
			}
		}
		ui.DynamicOn(current.Get, func(cur *settledRow) {
			if cur == nil {
				return
			}
			ui.Column().Label("Agent Assistant Reply").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				renderAssistantMessageParts(replyState, cur.msg, cur.run, cur.arts, false, opts)
				ui.Show(revSig.Get, func() {
					a.renderOnlineSubtitleActions(cur.msg)
					a.renderBranchActions(branch, cur.msg, cur.run)
					a.renderSkillSuggestion(msgID)
				})
			})
		})
	}).EstimatedRowHeight(240).Overscan(3).FollowEnd().Style(listAttrs...).RowStyle(s.Of(s.Direction(s.Vertical), s.Padding(8, 0)))
	// Alma app.go and ux34_side_chat.go use the same measured list and
	// smooth follow for streamed text, activity folds and appended turns.
	if !a.host.DisableAnimations.Peek() {
		list.FollowAnimation(ui.Smooth)
	}
	return list
}

func (a *Workspace) revealFile(path string) {
	if err := platform.NewPlatformExtras().OpenInFileManager(path); err != nil {
		a.setComposerError(i18n.Tf("sidebar.agent.revealFailed", map[string]any{"path": path}), false)
	}
}

func (a *Workspace) buildReplyOptions(panelWidth ui.Reader[float32], threadID string) replyOptions {
	tk := a.palette()
	var dir string
	if svc := a.service(); svc != nil {
		dir = svc.ACP.SessionDir(threadID)
	}
	return replyOptions{
		onFold: func(header ui.Element) {
			if a.chatList != nil {
				a.chatList.HoldPlace()
			}
			if a.activityAnchor != nil {
				a.activityAnchor.hold(header)
			}
		},
		FileDir:         dir,
		OnRevealFile:    a.revealFile,
		SidebarWidthSig: panelWidth,
		DisableAnim:     a.host.DisableAnimations.Peek(),
		Palette:         &tk,
		OnSeek: func(sec float64) {
			a.seekSecondsForThread(threadID, sec)
		},
		OnMediaLink: func(link model.MediaLink) {
			if open := a.host.OpenMediaLink; open != nil {
				if err := open(link); err != nil {
					a.setComposerError(err.Error(), false)
				}
			}
		},
		OnDecideTool: func(decision harness.ApprovalDecision) {
			if svc := a.service(); svc != nil {
				_ = svc.ResolveApproval(decision.RequestID, decision)
			}
		},
		OnUIRespond: func(text string, resp harness.UIResponse) {
			if svc := a.service(); svc != nil {
				_ = svc.RespondUI(resp.RequestID, resp)
			}
			if strings.TrimSpace(text) != "" {
				a.sendPrompt(text)
			}
		},
		OnSaveArtifact: func(art agent.ArtifactRef) {
			a.saveArtifact(art)
		},
		OnSaveText: func(text string) { a.saveBytesToFile("message.md", []byte(text)) },
		OnSaveTableCSV: func(csvData string) {
			a.saveBytesToFile("table.csv", []byte(csvData))
		},
	}
}

type userMsgBranchMeta struct {
	canRegenerate   bool
	nextAssistantID string
	siblingIDs      []string
	siblingIdx      int
}

func userMsgBranchMetaEqual(a, b userMsgBranchMeta) bool {
	return a.canRegenerate == b.canRegenerate &&
		a.nextAssistantID == b.nextAssistantID &&
		a.siblingIdx == b.siblingIdx &&
		slices.Equal(a.siblingIDs, b.siblingIDs)
}

func drawUserBubble(p *ui.Painter, r ui.Rect, bg s.Color, corner, topRight float32) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	// Fill the body and tail together so translucent bubbles have no seam.
	const arc = 0.55228475
	limit := min(r.W*0.4, r.H/2)
	corner, topRight = min(corner, limit), min(topRight, limit)
	left, top, right, bottom := r.X, r.Y, r.X+r.W, r.Y+r.H
	tailBase := right - corner
	tailTip := right - min(7, corner*0.32)
	tailDepth := min(4, corner*0.25)
	var shape ui.Path
	shape.MoveTo(left+corner, top).
		LineTo(right-topRight, top).
		CubeTo(right-topRight+arc*topRight, top, right, top+topRight-arc*topRight, right, top+topRight).
		LineTo(right, bottom-corner).
		// Leave the lower-right arc before it flattens into the bottom edge.
		CubeTo(right, bottom-0.61*corner, right-0.22*corner, bottom-0.28*corner, right-0.54*corner, bottom-0.11*corner).
		CubeTo(right-0.66*corner, bottom-0.04*corner, tailTip-2, bottom+tailDepth/2, tailTip, bottom+tailDepth).
		CubeTo(tailTip-4, bottom+tailDepth, tailBase+4, bottom, tailBase, bottom).
		LineTo(left+corner, bottom).
		CubeTo(left+corner-arc*corner, bottom, left, bottom-corner+arc*corner, left, bottom-corner).
		LineTo(left, top+corner).
		CubeTo(left, top+corner-arc*corner, left+corner-arc*corner, top, left+corner, top).
		Close()
	p.FillPath(&shape, bg)
}

func (a *Workspace) renderUserMessage(tid, msgID string, msg harness.Message, opts replyOptions, branch ui.Reader[*messageBranch], row ui.ListRow) {
	tk := a.palette()
	ctx := ui.Current()

	hovered := ui.NewSignal(false)
	copied := ui.NewSignal(false)
	var cancelCopied func()
	ui.OnCleanup(func() {
		if cancelCopied != nil {
			cancelCopied()
		}
	})

	a.mu.RLock()
	arts := slices.Clone(a.artifacts[tid])
	a.mu.RUnlock()
	artMap := indexArtifacts(arts)
	replyState := a.replyUIState(tid)

	// Reactive branch metadata (version pager + regenerate target) so updating
	// sibling branches never tears down the user bubble or interrupts entry motion.
	branchMetaMemo := ui.NewMemoFunc(func() userMsgBranchMeta {
		v := branch.Get()
		idx := row.Index()
		sibIDs := v.versions[msg.ParentID]
		siblingIdx := slices.Index(sibIDs, msgID)
		nextAssistantID := ""
		if idx >= 0 && idx+1 < len(v.ids) {
			next := v.thread.Messages[v.positions[v.ids[idx+1]]]
			if next.Role == "assistant" {
				nextAssistantID = next.ID
			}
		}
		canRegen := nextAssistantID != "" || (idx >= 0 && idx == len(v.ids)-1)
		return userMsgBranchMeta{
			canRegenerate:   canRegen,
			nextAssistantID: nextAssistantID,
			siblingIDs:      sibIDs,
			siblingIdx:      siblingIdx,
		}
	}, userMsgBranchMetaEqual)

	// Alma user bubble entry motion (mp_messages.go):
	// float-in (450ms) + diagonal sheen sweep (900ms after 100ms delay) ONLY for
	// freshly sent messages, never for historical messages loaded from SQLite.
	playEntry := !a.host.DisableAnimations.Peek() && a.claimUserEntry(msgID)
	var floatProgress *ui.Animated
	if playEntry {
		floatProgress = ui.Keyframes([]ui.Keyframe{
			{At: 0, Value: 0},
			{At: mpFloatDur, Value: 1, Ease: ui.Linear},
		})
	}

	hasText := strings.TrimSpace(msg.Text) != ""
	files := messageFiles(msg)
	bare := !hasText && (len(msg.ImageIDs) > 0 || len(files) > 0)

	renderAttachments := func() {
		ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
			for _, f := range files {
				fileElement(ui.Text(f.Name), f.Path, opts.OnRevealFile).Style(s.FontSize(12), s.Padding(6, 8), s.Radius(8), s.Background(tk.InsetBg))
			}
			images := make([]harness.ImageAttachment, 0, len(msg.ImageIDs))
			for _, id := range msg.ImageIDs {
				art := artMap[id]
				images = append(images, harness.ImageAttachment{ID: id, FilePath: art.FilePath, Name: art.Name, Width: art.Width, Height: art.Height})
			}
			picture := func(imgState *agentArtifactImageState) {
				ui.Box().
					Style(
						s.Width(52),
						s.Height(52),
						s.Radius(8),
						s.Background(tk.InsetBg),
						s.Overflow(s.Clip),
					).
					Children(func() {
						ui.Show(func() bool { return imgState.bitmap.Get() != nil }, func() {
							img := ui.Image(func() ui.ImageSource { return imgState.bitmap.Get() }).
								Fit(ui.Cover).
								Style(s.Width(52), s.Height(52))
							fileElement(img, imgState.path.Peek(), opts.OnRevealFile)
						})
					})
			}
			for _, art := range w4GroupSlices(images) {
				if art.FilePath == "" {
					continue
				}
				im := replyState.messageBitmap(art, artMap)
				if len(art.SliceIDs) < 2 {
					picture(im)
					continue
				}
				ui.Show(func() bool { return im != nil && im.path.Get() != "" }, func() {
					picture(im)
				}, func() {
					for _, id := range art.SliceIDs {
						if path := artMap[id].FilePath; path != "" {
							picture(replyState.cachedBitmap(path, nil))
						}
					}
				})
			}
		})
	}

	userToolbarBtnStyle := []s.Attr{
		s.Width(22.75),
		s.Height(22.75),
		s.Radius(8),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(s.Transparent),
		s.TextColor(tk.TextMuted),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
		s.Disabled(s.Opacity(0.35)),
	}

	toolbarFadeTr := &ui.Transition{
		Animation: ui.Animation{
			Duration: 150 * time.Millisecond,
			Ease:     ui.EaseOut,
		},
		Opacity: true,
	}

	appendEntryAttrs := func(attrs []s.Attr) []s.Attr {
		if floatProgress == nil {
			return attrs
		}
		return append(attrs,
			ui.LiveOpacity(func() float32 {
				op, _, _, _, _, _ := mpFloatIn(floatProgress.Get())
				return op
			}),
			ui.LivePose(func() s.Transform {
				_, y, sc, _, _, _ := mpFloatIn(floatProgress.Get())
				return s.Transform{
					Y:       y,
					Scale:   sc,
					OriginX: s.Frac(0.5),
					OriginY: s.Frac(0.5),
				}
			}),
			s.Dynamic(func() s.Attr {
				u := floatProgress.Get()
				if u >= 1 {
					return s.Of()
				}
				_, _, _, shY, shBlur, shA := mpFloatIn(u)
				if shA <= 0.001 {
					return s.Of()
				}
				return s.Shadow(s.BoxShadow{
					Y:     shY,
					Blur:  shBlur,
					Color: s.RGBA(0, 0, 0, shA),
				})
			}),
		)
	}

	ui.Column().
		Label("Agent User Message").
		Style(s.Width(s.Fill), s.Align(s.End)).
		OnHover(func(in bool) { hovered.Set(in) }).
		Children(func() {
			if bare {
				bubbleAttrs := appendEntryAttrs([]s.Attr{
					s.Align(s.End),
					s.MaxWidth(s.Percent(80)),
					s.TextColor(tk.TextPrimary),
					s.Gap(6),
				})
				ui.Column().
					Label("Agent User Bubble").Selectable().
					Style(bubbleAttrs...).
					Children(func() {
						renderAttachments()
					})
			} else {
				bubbleBg := tk.RaisedBg
				corner, topRight := float32(24), float32(4)
				if a.useLiquidGlass() {
					corner, topRight = 20, 20
					if tk.Dark {
						bubbleBg = s.RGBA(255, 255, 255, 0.14)
					} else {
						bubbleBg = s.RGBA(0, 0, 0, 0.065)
					}
				}
				bubbleAttrs := appendEntryAttrs([]s.Attr{
					s.Position(s.Relative),
					s.MaxWidth(s.Percent(80)),
					s.Padding(9.75, 13),
					s.Radius(corner, topRight, corner, corner),
					s.BorderWidth(0),
					s.TextColor(tk.TextPrimary),
					s.Overflow(s.Clip),
					s.Gap(6),
				})
				ui.Column().
					Label("Agent User Bubble").
					Style(bubbleAttrs...).
					Draw(func(p *ui.Painter, r ui.Rect) { drawUserBubble(p, r, bubbleBg, corner, topRight) }).
					Children(func() {
						if hasText {
							shown, cut := msgCapText(msg.Text)
							opts.pathText(shown).
								Style(
									s.FontSize(14),
									s.LineHeight(1.5),
									s.TextColor(tk.TextPrimary),
								)
							if cut {
								msgHugeNote(func() string { return msg.Text }, opts)
							}
						}
						if len(msg.ImageIDs) > 0 || len(files) > 0 {
							renderAttachments()
						}
						// Alma mpSheen: 900ms diagonal sheen sweep starting after 100ms delay,
						// clipped cleanly inside the bubble's rounded corners.
						if playEntry {
							var sheenStart time.Time
							ui.Box().
								Label("Agent User Sheen").
								PassThrough(true).
								Style(
									s.Position(s.Absolute),
									s.Top(0),
									s.Right(0),
									s.Bottom(0),
									s.Left(0),
									s.Radius(corner, topRight, corner, corner),
								).
								Draw(func(pt *ui.Painter, r ui.Rect) {
									if pt.ReduceMotion() || r.W <= 0 || r.H <= 0 {
										return
									}
									now := pt.Now()
									if sheenStart.IsZero() {
										sheenStart = now
									}
									el := now.Sub(sheenStart) - mpSheenDelay
									if el >= mpSheenDur {
										return
									}
									if el < 0 {
										pt.RepaintAfter(-el)
										return
									}
									pt.AnimationFrameRate(60)
									if el == 0 {
										return
									}
									x, op := mpSheen(float32(el) / float32(mpSheenDur))
									if op <= 0.001 {
										return
									}
									cx, cy := r.X+r.W/2, r.Y+r.H/2
									m := ui.Skewing(-12, 0).Around(cx, cy).Then(ui.Translation(x*r.W, 0))
									pt.Transform(m, func() {
										pt.FillGradient(r, ui.LinearGradient{
											From:  s.RGBA(255, 255, 255, 0.35*op),
											To:    s.RGBA(255, 255, 255, 0),
											Angle: 120,
										}, 0)
									})
								})
						}
					})
			}

			// Verbatim Alma msgUser hover-faded icon-only toolbar (messages_edit.go).
			tbAttrs := []s.Attr{
				s.Height(22.75),
				s.Gap(3.25),
				s.Align(s.Center),
				s.Justify(s.End),
				s.Dynamic(func() s.Attr {
					if hovered.Get() || copied.Get() {
						return s.Opacity(1)
					}
					return s.Opacity(0)
				}),
			}
			if !a.host.DisableAnimations.Peek() {
				tbAttrs = append(tbAttrs, ui.Animate(toolbarFadeTr))
			}

			hoverActions := func() {
				// 1. Clock send time (11px, tnum, tk.TextMuted)
				if !msg.CreatedAt.IsZero() {
					ui.Row().
						Style(s.Height(22.75), s.Padding(0, 3.25), s.Align(s.Center)).
						Tooltip(msg.CreatedAt.Local().Format("2006-01-02 15:04:05")).
						Children(func() {
							ui.Text(msg.CreatedAt.Local().Format("15:04")).Style(
								s.FontSize(11),
								s.LineHeight(1.4),
								s.FontFeatures("tnum"),
								s.TextColor(tk.TextMuted),
								s.NoWrap(true),
							)
						})
				}

				// 2. Copy icon button (turns Alma sage green #9ac3a4 checkmark for 1.5s)
				if hasText {
					ui.ButtonBase().
						Label(i18n.T("sidebar.agent.actions.copyUserMessage")).
						Tooltip(i18n.T("sidebar.agent.actions.copy")).
						Style(
							s.Width(22.75),
							s.Height(22.75),
							s.Radius(8),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(s.Transparent),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tk.HoverBg)),
							s.Dynamic(func() s.Attr {
								if copied.Get() {
									return s.TextColor(s.Hex("#9ac3a4"))
								}
								return s.TextColor(tk.TextMuted)
							}),
						).
						OnClick(func() {
							chrome.CopyText(ctx, msg.Text)
							copied.Set(true)
							if cancelCopied != nil {
								cancelCopied()
							}
							cancelCopied = ctx.After(1500*time.Millisecond, func() {
								copied.Set(false)
							})
						}).
						Children(func() {
							ui.Icon(func() *ui.SVG {
								if copied.Get() {
									return chrome.Icon("check")
								}
								return chrome.Icon("copy")
							}).Style(s.Width(10), s.Height(10))
						})
				}

				// 3. Regenerate icon button (when assistant reply follows or this is last message)
				ui.Show(func() bool { return branchMetaMemo.Get().canRegenerate }, func() {
					regenDisabled := func() bool {
						_ = a.providersRev.Get()
						return a.streamActive.Get() || !a.hasEnabledProvider()
					}
					ui.ButtonBase().
						Label(i18n.T("sidebar.agent.actions.regenerate")).
						Tooltip(i18n.T("sidebar.agent.actions.regenerate")).
						Disabled(regenDisabled).
						Style(userToolbarBtnStyle...).
						OnClick(func() {
							meta := ui.Untrack(branchMetaMemo.Get)
							if meta.nextAssistantID != "" {
								a.rerunMessage(meta.nextAssistantID)
								return
							}
							// Last user message with no assistant reply: resend cleanly.
							a.submitMessage(msg.Text, msg.ID, msg.ImageIDs, messageFiles(msg))
						}).
						Children(func() {
							ui.Icon(chrome.Icon("rotate-ccw")).Style(s.Width(10), s.Height(10))
						})
				})

				// 4. Edit icon button (triggers Alma Edit-in-Composer!)
				ui.ButtonBase().
					Label(i18n.T("sidebar.agent.editMessage")).
					Tooltip(i18n.T("sidebar.agent.editMessage")).
					Style(userToolbarBtnStyle...).
					OnClick(func() {
						a.startEditMessage(msg)
					}).
					Children(func() {
						ui.Icon(chrome.Icon("pencil")).Style(s.Width(10), s.Height(10))
					})

				// 5. Version Pager (< 1/N >) when user message has sibling branches
				pagerKeyMemo := ui.NewMemo(func() string {
					meta := branchMetaMemo.Get()
					if len(meta.siblingIDs) <= 1 || meta.siblingIdx < 0 {
						return ""
					}
					return fmt.Sprintf("%d:%s", meta.siblingIdx, strings.Join(meta.siblingIDs, ","))
				})
				ui.DynamicOn(pagerKeyMemo.Get, func(key string) {
					if key == "" {
						return
					}
					meta := ui.Untrack(branchMetaMemo.Get)
					if len(meta.siblingIDs) <= 1 || meta.siblingIdx < 0 {
						return
					}
					ui.Row().
						Label("User Branch Switcher").
						Style(s.Align(s.Center), s.Gap(1)).
						Children(func() {
							prevDisabled := meta.siblingIdx <= 0
							nextDisabled := meta.siblingIdx >= len(meta.siblingIDs)-1
							pagerBtnStyle := []s.Attr{
								s.Width(19.5),
								s.Height(19.5),
								s.Radius(6),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Background(s.Transparent),
								s.TextColor(tk.TextMuted),
								s.Cursor(s.CursorPointer),
								s.Hover(s.Background(tk.HoverBg), s.TextColor(tk.TextPrimary)),
								s.Disabled(s.Opacity(0.35)),
							}
							ui.ButtonBase().
								Label(i18n.T("sidebar.agent.branch.previous")).
								Disabled(prevDisabled).
								Style(pagerBtnStyle...).
								OnClick(func() {
									if meta.siblingIdx > 0 {
										a.switchBranch(meta.siblingIDs[meta.siblingIdx-1])
									}
								}).
								Children(func() {
									ui.Icon(chrome.Icon("chevron-left")).Style(s.Width(11.4), s.Height(11.4))
								})
							ui.Text(fmt.Sprintf("%d/%d", meta.siblingIdx+1, len(meta.siblingIDs))).Style(
								s.FontSize(11),
								s.LineHeight(1.4),
								s.FontFeatures("tnum"),
								s.TextColor(tk.TextMuted),
								s.Padding(0, 2),
								s.NoWrap(true),
							)
							ui.ButtonBase().
								Label(i18n.T("sidebar.agent.branch.next")).
								Disabled(nextDisabled).
								Style(pagerBtnStyle...).
								OnClick(func() {
									if meta.siblingIdx+1 < len(meta.siblingIDs) {
										a.switchBranch(meta.siblingIDs[meta.siblingIdx+1])
									}
								}).
								Children(func() {
									ui.Icon(chrome.Icon("chevron-right")).Style(s.Width(11.4), s.Height(11.4))
								})
						})
				})
			}
			ui.Row().Label("Agent User Toolbar").Style(s.Margin(6, 0, 0, 0), s.Padding(0, 6.5), s.Height(22.75), s.Align(s.Center), s.Justify(s.End), s.Gap(3.25)).Children(func() {
				ui.Row().Style(tbAttrs...).Children(hoverActions)
				a.turnFoldButton(replyState, branch, row, opts)
			})
		})
}

func (a *Workspace) renderSkillSuggestion(msgID string) {
	ui.DynamicOn(a.skillRev.Get, func(_ uint64) {
		svc := a.service()
		if svc == nil {
			return
		}
		proposal := svc.SkillSuggestion(msgID)
		if proposal == nil {
			return
		}
		review := ui.NewSignal(false)
		resolve := func(save bool) {
			if err := svc.ResolveSkillSuggestion(msgID, save); err != nil {
				a.setComposerError(err.Error(), false)
			}
		}
		ui.Column().Label("Agent skill suggestion").Style(s.Width(s.Fill), s.Gap(6), s.Padding(10), s.Radius(10), s.BorderWidth(1), s.BorderColor(s.RGBA(125, 125, 125, .3))).Children(func() {
			ui.Text(i18n.T("sidebar.agent.suggestSkill") + " · " + proposal.Name).Style(s.FontWeight(s.Medium))
			ui.Text(proposal.Description).Style(s.Width(s.Fill), s.FontSize(12))
			ui.Show(review.Get, func() { ui.Text(proposal.Content).Style(s.Width(s.Fill), s.FontSize(12)) })
			ui.Row().Style(s.Wrap(true), s.Gap(8)).Children(func() {
				button := func(key string, fn func()) {
					label := i18n.T(key)
					ui.ButtonBase().Label(label).OnClick(fn).Style(s.Padding(6, 10), s.Radius(6), s.Background(s.RGBA(127, 127, 127, .14))).Children(func() { ui.Text(label).Style(s.FontSize(12)) })
				}
				button("sidebar.agent.reviewSkill", func() { review.Set(!review.Peek()) })
				button("sidebar.agent.dismissSkill", func() { resolve(false) })
				key := "common.save"
				if proposal.Previous != "" {
					key = "sidebar.agent.updateSkill"
				}
				button(key, func() { resolve(true) })
			})
		})
	})
}

// Keep branch controls current without retaining an old copy of every message
// in each row. The full thread is needed only when sharing a reply.
func (a *Workspace) renderBranchActions(branch ui.Reader[*messageBranch], msg harness.Message, run *harness.Run) {
	versions := ui.NewMemoFunc(func() []string { return branch.Get().versions[msg.ParentID] }, slices.Equal)
	ui.Dynamic(func() {
		siblings := versions.Get()
		th := ui.Untrack(branch.Get).thread
		th.Messages = nil
		a.renderReplyActionBar(th, msg, run, siblings, slices.Index(siblings, msg.ID), func() harness.Thread { return ui.Untrack(branch.Get).thread })
	})
}
