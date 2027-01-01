package agentpane

import (
	"slices"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

type composerMentionOption struct {
	Kind        string // "context" or "skill"
	ID          string
	Label       string
	Description string
	InsertToken string
	Icon        string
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

func (a *Workspace) filteredMentionOptions(query string) []composerMentionOption {
	q := strings.ToLower(strings.TrimSpace(query))
	all := a.availableSkillOptions()
	if a.host.ChatScope != "" || !a.threadMatchesMedia(a.activeThreadID.Peek()) {
		all = slices.DeleteFunc(all, func(opt composerMentionOption) bool {
			return agent.SkillRequiresTranscript(opt.ID)
		})
	} else {
		all = append([]composerMentionOption{
			composerMentionOption{
				Kind:        "context",
				ID:          "video",
				Label:       "@video",
				Description: i18n.T("sidebar.agent.mention.videoDesc"),
				InsertToken: "@video",
				Icon:        "video",
			},
			composerMentionOption{
				Kind:        "context",
				ID:          "transcript",
				Label:       "@transcript",
				Description: i18n.T("sidebar.agent.mention.transcriptDesc"),
				InsertToken: "@transcript",
				Icon:        "video",
			},
			composerMentionOption{
				Kind:        "context",
				ID:          "chapters",
				Label:       "@chapters",
				Description: i18n.T("sidebar.agent.mention.chaptersDesc"),
				InsertToken: "@chapters",
				Icon:        "video",
			},
		}, all...)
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

// VidBee's @ mention menu with an animated FluidHoverHighlight sliding pill.
func (a *Workspace) populateMentionPopover(
	panel ui.Element,
	panelWidth ui.Reader[float32],
	onSelect func(composerMentionOption),
) {
	tk := a.palette()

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
		if a.host.DisableAnimations.Peek() {
			highlightY.Jump(target)
		} else {
			highlightY.Animate(target, mentionFluidHoverAnim)
		}
	})

	a.menuPanel(panel, ui.SideTop).
		Label("Agent Mention Menu").
		Style(
			s.Padding(6),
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
							ui.Text(i18n.T("sidebar.agent.model.noModels")).Style(
								s.Padding(12, 10),
								s.FontSize(14),
								s.TextColor(tk.TextSecondary),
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
										s.Background(tk.Tint(0.08)),
										ui.LivePose(ui.AnimatedPose{Y: highlightY}),
									)

								ui.Column().Style(s.Width(s.Fill)).Children(func() {
									for i, opt := range opts {
										idx := i
										item := opt
										ui.ButtonBase().
											Label("Mention "+item.Label).
											Style(
												s.Width(s.Fill),
												s.Height(mentionRowHeight),
												s.Padding(6, 8),
												s.Radius(8),
												s.Gap(8),
												s.Align(s.Center),
												s.Justify(s.Start),
												s.Background(s.Transparent),
												s.TextColor(tk.TextPrimary),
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
												ui.Icon(chrome.Icon(item.Icon)).Style(s.Width(16), s.Height(16), s.TextColor(tk.TextSecondary), s.NoShrink(true))
												ui.Text(item.Label).Style(
													s.Grow(1),
													s.MinWidth(0),
													s.FontSize(14),
													s.TextAlign(s.Start),
													s.TextColor(tk.TextPrimary),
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

// populateModelSelectPopover populates the native ui.PopoverBase panel for
