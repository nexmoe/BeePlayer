// Adapted from Alma desktop-native/internal/app (messages_activity.go, messages_tool.go,
// w5_reasoning.go, w6_approvals.go, messages_row.go).
// Copyright (c) 2025-2026 yetone (MIT License).

package agentpane

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

// ---- Inline Tool Approval Card ----

func approvalRiskLabel(toolName string) (label string, color s.Color) {
	lower := strings.ToLower(toolName)
	switch {
	case lower == "create_clip" || strings.Contains(lower, "delete") || strings.Contains(lower, "remove") ||
		strings.Contains(lower, "bash") || strings.Contains(lower, "exec") || strings.Contains(lower, "shell"):
		return i18n.T("sidebar.agent.approval.highRisk"), s.Hex("#F59E0B")
	case strings.HasPrefix(toolName, "mcp__"+harness.BeePlayerMCPServerID+"__"):
		return "BeePlayer MCP", s.Hex("#8B8B8B")
	case strings.HasPrefix(lower, "mcp__"):
		return i18n.T("sidebar.agent.approval.externalMCP"), s.Hex("#60A5FA")
	default:
		return i18n.T("sidebar.agent.approval.confirm"), s.Hex("#FBBF24")
	}
}

func renderInlineApprovalCard(state *replyUIState, pt harness.Part, opts replyOptions) {
	tk := opts.palette()
	req := pt.Approval
	reqID := pt.ToolCallID
	toolName := pt.ToolName
	reason := ""
	var input any = pt.Input
	if req != nil {
		if req.ID != "" {
			reqID = req.ID
		}
		if req.ToolName != "" {
			toolName = req.ToolName
		}
		reason = req.Reason
		if req.Input != nil {
			input = req.Input
		}
	}
	decidedSig := state.approvalDecisionSig(reqID)
	riskLabel, riskColor := approvalRiskLabel(toolName)

	cardBg := s.Transparent
	cardBorderW := float32(0)
	cardBorder := s.Transparent
	cardShadow := s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.28)})
	if !tk.Dark {
		cardShadow = s.Shadow(
			s.BoxShadow{Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.08)},
			s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, 0.08)},
		)
	}
	secondaryBg := s.RGBA(255, 255, 255, 0.10)
	secondaryHover := s.RGBA(255, 255, 255, 0.16)
	denyText := s.Hex("#FF453A")
	if !tk.Dark {
		secondaryBg = s.RGBA(0, 0, 0, 0.06)
		secondaryHover = s.RGBA(0, 0, 0, 0.10)
		denyText = s.Hex("#D70015")
	}

	ui.Box().Style(s.Width(s.Fill), s.Padding(6, 6, 8, 12)).Children(func() {
		ui.Column().
			Material(glass.Glass{Style: glass.Regular}).
			Style(
				s.Width(s.Fill),
				s.Padding(13, 14),
				s.Radius(16),
				s.Background(cardBg),
				s.BorderWidth(cardBorderW),
				s.BorderColor(cardBorder),
				cardShadow,
				s.Gap(10),
			).Children(func() {
			// Top row: subtle status dot + tool name + quiet risk label.
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
				ui.Box().Style(
					s.Width(7), s.Height(7), s.Radius(3.5), s.NoShrink(true),
					s.Background(riskColor),
				)
				ui.Text(prettyToolName(toolName)).Style(
					s.FontSize(13.5),
					s.FontWeight(600),
					s.TextColor(tk.TextPrimary),
				).Unselectable()
				ui.Text(riskLabel).Style(
					s.FontSize(11.5),
					s.FontWeight(500),
					s.TextColor(tk.TextSecondary),
				).Unselectable()
			})

			if reason != "" {
				opts.pathText(reason).Style(
					s.FontSize(12.5),
					s.LineHeight(1.45),
					s.TextColor(tk.TextPrimary.Alpha(0.84)),
				)
			}
			if input != nil {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(8, 10),
					s.Radius(10),
					s.Background(tk.Tint(0.05)),
				).Selectable().Children(func() {
					renderStructuredPayload(input, opts)
				})
			}

			// Buttons row (or decided status pill).
			ui.Show(func() bool { return decidedSig.Get() == "" }, func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(7), s.Wrap(true), s.Align(s.Center)).Children(func() {
					// Allow (clean high-contrast monochrome primary pill)
					allowLabel := i18n.T("sidebar.agent.approval.allow")
					ui.ButtonBase().
						Label(allowLabel).
						OnClick(func() {
							decidedSig.Set("allowed")
							if opts.OnDecideTool != nil {
								opts.OnDecideTool(harness.ApprovalDecision{
									RequestID: reqID,
									Action:    harness.ApprovalAllow,
									Remember:  false,
								})
							}
						}).
						Style(
							s.Height(30),
							s.Padding(0, 14),
							s.Radius(999),
							s.Background(tk.PrimaryActionBg()),
							s.TextColor(tk.PrimaryActionText()),
							s.FontSize(12.5),
							s.FontWeight(600),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Opacity(0.88)),
							s.Pressed(s.Scale(0.97)),
						).
						Children(func() { ui.Text(allowLabel).Unselectable() })

					// A one-time permission has no persistent grant key.
					if req != nil && req.GrantKey != "" {
						rememberLabel := i18n.T("sidebar.agent.approval.allowRemember")
						ui.ButtonBase().
							Label(rememberLabel).
							OnClick(func() {
								decidedSig.Set("remembered")
								if opts.OnDecideTool != nil {
									opts.OnDecideTool(harness.ApprovalDecision{
										RequestID: reqID,
										Action:    harness.ApprovalAllow,
										Remember:  true,
									})
								}
							}).
							Style(
								s.Height(30),
								s.Padding(0, 13),
								s.Radius(999),
								s.Background(secondaryBg),
								s.TextColor(tk.TextPrimary),
								s.FontSize(12.5),
								s.FontWeight(500),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorPointer),
								s.Hover(s.Background(secondaryHover)),
								s.Pressed(s.Scale(0.97)),
							).
							Children(func() { ui.Text(rememberLabel).Unselectable() })
					}

					// Deny (clean translucent glass pill with crisp Apple system red text)
					denyLabel := i18n.T("sidebar.agent.approval.deny")
					ui.ButtonBase().
						Label(denyLabel).
						OnClick(func() {
							decidedSig.Set("denied")
							if opts.OnDecideTool != nil {
								opts.OnDecideTool(harness.ApprovalDecision{
									RequestID: reqID,
									Action:    harness.ApprovalDeny,
									Remember:  false,
								})
							}
						}).
						Style(
							s.Height(30),
							s.Padding(0, 13),
							s.Radius(999),
							s.Background(secondaryBg),
							s.TextColor(denyText),
							s.FontSize(12.5),
							s.FontWeight(500),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(secondaryHover)),
							s.Pressed(s.Scale(0.97)),
						).
						Children(func() { ui.Text(denyLabel).Unselectable() })
				})
			}, func() {
				ui.Text(func() string {
					switch decidedSig.Get() {
					case "allowed":
						return i18n.T("sidebar.agent.approval.statusAllowed")
					case "remembered":
						return i18n.T("sidebar.agent.approval.statusRemembered")
					default:
						return i18n.T("sidebar.agent.approval.statusDenied")
					}
				}).Style(s.Dynamic(func() s.Attr {
					col := s.Hex("#34D399")
					if decidedSig.Get() == "denied" {
						col = denyText
					}
					return s.Of(s.FontSize(12), s.FontWeight(600), s.TextColor(col))
				})).Unselectable()
			})
		})
	})
}

// ---- Standalone Interactive Cards (AskUserQuestion & show_ui) ----

func extractUISpec(pt harness.Part) harness.UISpec {
	if pt.UISpec != nil {
		return *pt.UISpec
	}
	in := asStringMap(pt.Input)
	var spec harness.UISpec
	if in != nil {
		// Direct UISpec JSON in Input or nested under "spec" / "uiSpec".
		raw := in
		if sub, ok := in["spec"].(map[string]any); ok {
			raw = sub
		} else if sub, ok := in["uiSpec"].(map[string]any); ok {
			raw = sub
		}
		if b, err := json.Marshal(raw); err == nil {
			_ = json.Unmarshal(b, &spec)
		}
		if spec.Schema == nil {
			spec.Schema = raw
		}
	}
	if spec.Type == "" {
		if strings.EqualFold(pt.ToolName, "AskUserQuestion") || strings.EqualFold(pt.ToolName, "ask_user_question") {
			spec.Type = "AskUserQuestion"
		} else {
			spec.Type = "InfoCard"
		}
	}
	return spec
}

// renderStandaloneToolCard renders standalone AskUserQuestion and show_ui
// interactive cards (Stack, InfoCard, ChoiceCard, AgentProgress, MediaSettings)
// natively in MyGo.
func renderStandaloneToolCard(
	state *replyUIState,
	msgID string,
	partIdx int,
	pt harness.Part,
	opts replyOptions,
) {
	spec := extractUISpec(pt)
	cardKey := fmt.Sprintf("%s:ui:%d", msgID, partIdx)
	if pt.ToolCallID != "" {
		cardKey = msgID + ":ui:" + pt.ToolCallID
	}
	// The dispatcher generates a fresh request ID for each prompt. A tool
	// call may ask several questions and its ID cannot resolve a request.
	reqID := pt.RequestID
	if reqID != "" {
		if pt.State != "input-requested" {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				renderToolStatusIconReactive(ui.NewSignal(agentPartStatus(pt)), opts)
				title := spec.Title
				if title == "" {
					title = pt.ToolName
				}
				ui.Text(title).Style(s.TextColor(opts.palette().TextSecondary))
			})
			return
		}
		cardKey += ":" + reqID
		if respond := opts.OnUIRespond; respond != nil {
			// This response resumes the suspended turn. Sending a second
			// user message would also put sensitive form fields in chat.
			opts.OnUIRespond = func(_ string, response harness.UIResponse) { respond("", response) }
		}
	} else {
		if pt.State == "input-available" || pt.State == "input-streaming" {
			return
		}
		reqID = pt.ToolCallID
		if reqID == "" {
			reqID = cardKey
		}
	}
	renderUISpecNode(state, cardKey, reqID, spec, opts)
}

func renderUISpecNode(
	state *replyUIState,
	cardKey, reqID string,
	spec harness.UISpec,
	opts replyOptions,
) {
	switch strings.ToLower(strings.TrimSpace(spec.Type)) {
	case "stack":
		renderUIStackCard(state, cardKey, reqID, spec, opts)
	case "choicecard", "choice_card":
		renderUIChoiceCard(state, cardKey, reqID, spec, opts)
	case "askuserquestion", "ask_user_question":
		renderUIAskUserQuestionCard(state, cardKey, reqID, spec, opts)
	case "agentprogress", "agent_progress":
		renderUIProgressCard(spec, opts)
	case "mediasettings", "media_settings":
		renderUIMediaSettingsCard(state, cardKey, reqID, spec, opts)
	default:
		renderUIInfoCard(spec, opts)
	}
}

func renderUIStackCard(state *replyUIState, cardKey, reqID string, spec harness.UISpec, opts replyOptions) {
	tk := opts.palette()
	ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Margin(4, 0)).Children(func() {
		if spec.Title != "" {
			opts.pathText(spec.Title).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(tk.TextPrimary))
		}
		if spec.Description != "" {
			opts.pathText(spec.Description).Style(s.FontSize(12.5), s.TextColor(tk.TextSecondary))
		}
		var rawChildren []any
		if spec.Schema != nil {
			if c, ok := spec.Schema["children"].([]any); ok {
				rawChildren = c
			} else if c, ok := spec.Schema["items"].([]any); ok {
				rawChildren = c
			}
		}
		for i, item := range rawChildren {
			b, err := json.Marshal(item)
			if err != nil {
				continue
			}
			var child harness.UISpec
			if json.Unmarshal(b, &child) == nil {
				if child.Schema == nil {
					child.Schema = asStringMap(item)
				}
				renderUISpecNode(state, fmt.Sprintf("%s:%d", cardKey, i), reqID, child, opts)
			}
		}
	})
}

func renderUIInfoCard(spec harness.UISpec, opts replyOptions) {
	tk := opts.palette()
	ui.Column().Style(
		s.Width(s.Fill),
		s.Margin(4, 0),
		s.Padding(12, 14),
		s.Radius(10),
		s.Background(tk.Tint(0.035)),
		s.BorderWidth(1),
		s.BorderColor(tk.Border),
		s.Gap(6),
	).Children(func() {
		if spec.Title != "" {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Icon(agentIcon("shield")).Style(s.Width(14), s.Height(14), s.TextColor(tk.Accent))
				opts.pathText(spec.Title).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(tk.TextPrimary))
			})
		}
		if spec.Description != "" {
			opts.pathText(spec.Description).Style(s.FontSize(13), s.LineHeight(1.5), s.TextColor(tk.TextPrimary.Alpha(0.84)))
		}
		if spec.Schema != nil {
			if items, ok := spec.Schema["items"].([]any); ok && len(items) > 0 {
				ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.MarginTop(2)).Children(func() {
					for _, raw := range items {
						if m := asStringMap(raw); m != nil {
							k := strings.TrimSpace(asString(m["label"]))
							v := strings.TrimSpace(asString(m["value"]))
							if k != "" || v != "" {
								ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
									ui.Text(k).Style(s.FontSize(12.5), s.TextColor(tk.TextSecondary))
									opts.payloadText(k, v, 0).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(tk.TextPrimary))
								})
							}
						} else if str := strings.TrimSpace(asString(raw)); str != "" {
							opts.pathText("• "+str).Style(s.FontSize(12.5), s.TextColor(tk.TextPrimary.Alpha(0.84)))
						}
					}
				})
			}
		}
	})
}

func renderUIProgressCard(spec harness.UISpec, opts replyOptions) {
	tk := opts.palette()
	progress := 0.0
	status := ""
	var steps []any
	if spec.Schema != nil {
		if p, ok := asFloat(spec.Schema["progress"]); ok {
			if p > 1 {
				p = p / 100.0
			}
			progress = math.Max(0, math.Min(1, p))
		}
		status = strings.TrimSpace(asString(spec.Schema["status"]))
		if st, ok := spec.Schema["steps"].([]any); ok {
			steps = st
		}
	}

	ui.Column().Style(
		s.Width(s.Fill),
		s.Margin(4, 0),
		s.Padding(12, 14),
		s.Radius(10),
		s.Background(tk.Tint(0.035)),
		s.BorderWidth(1),
		s.BorderColor(tk.Border),
		s.Gap(8),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			title := spec.Title
			if title == "" {
				title = i18n.T("sidebar.agent.ui.progress")
			}
			opts.pathText(title).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(tk.TextPrimary))
			ui.Text(fmt.Sprintf("%d%%", int(math.Round(progress*100)))).Style(
				s.FontSize(12),
				s.FontWeight(500),
				s.TextColor(tk.Accent),
			)
		})
		if status != "" || spec.Description != "" {
			msg := status
			if msg == "" {
				msg = spec.Description
			}
			opts.pathText(msg).Style(s.FontSize(12.5), s.TextColor(tk.TextSecondary))
		}
		// Progress bar track.
		ui.Box().Style(
			s.Width(s.Fill),
			s.Height(6),
			s.Radius(3),
			s.Background(tk.Tint(0.08)),
			s.Overflow(s.Clip),
		).Children(func() {
			ui.Box().Style(
				s.Width(s.Percent(float32(progress*100))),
				s.Height(6),
				s.Radius(3),
				s.Background(tk.Accent),
			)
		})
		if len(steps) > 0 {
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				for _, raw := range steps {
					m := asStringMap(raw)
					if m == nil {
						continue
					}
					lbl := strings.TrimSpace(asString(m["label"]))
					done, _ := m["done"].(bool)
					ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
						ic := "clock"
						col := tk.TextMuted
						if done {
							ic = "circle-check"
							col = s.Hex("#34D399")
						}
						ui.Icon(agentIcon(ic)).Style(s.Width(12), s.Height(12), s.TextColor(col))
						opts.pathText(lbl).Style(s.FontSize(12.5), s.TextColor(tk.TextPrimary.Alpha(0.86)))
					})
				}
			})
		}
	})
}

func renderUIMediaSettingsCard(state *replyUIState, cardKey, reqID string, spec harness.UISpec, opts replyOptions) {
	tk := opts.palette()
	cs := state.uiCardState(cardKey)
	var settings []map[string]any
	if spec.Schema != nil {
		if list, ok := spec.Schema["settings"].([]any); ok {
			for _, item := range list {
				if m := asStringMap(item); m != nil {
					settings = append(settings, m)
				}
			}
		}
	}

	ui.Column().Style(
		s.Width(s.Fill),
		s.Margin(4, 0),
		s.Padding(12, 14),
		s.Radius(10),
		s.Background(tk.Tint(0.035)),
		s.BorderWidth(1),
		s.BorderColor(tk.Border),
		s.Gap(8),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Icon(agentIcon("sliders")).Style(s.Width(14), s.Height(14), s.TextColor(tk.Accent))
			title := spec.Title
			if title == "" {
				title = i18n.T("sidebar.agent.ui.mediaSettings")
			}
			opts.pathText(title).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(tk.TextPrimary))
		})
		if spec.Description != "" {
			opts.pathText(spec.Description).Style(s.FontSize(12.5), s.TextColor(tk.TextSecondary))
		}
		for idx, item := range settings {
			key := strings.TrimSpace(asString(item["key"]))
			if key == "" {
				key = fmt.Sprintf("setting_%d", idx)
			}
			label := strings.TrimSpace(asString(item["label"]))
			if label == "" {
				label = key
			}
			initOn, _ := item["value"].(bool)
			sig := cs.toggleSignal(key, initOn)
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
				ui.Text(label).Style(s.FontSize(13), s.TextColor(tk.TextPrimary.Alpha(0.9)))
				ui.SwitchBase(sig).Label(label)
			})
		}

		ui.Show(func() bool { return !cs.submitted.Get() }, func() {
			applyLabel := i18n.T("sidebar.agent.ui.apply")
			ui.ButtonBase().
				Label(applyLabel).
				OnClick(func() {
					vals := make(map[string]any, len(settings))
					for idx, item := range settings {
						key := strings.TrimSpace(asString(item["key"]))
						if key == "" {
							key = fmt.Sprintf("setting_%d", idx)
						}
						vals[key] = cs.toggleSignal(key, false).Peek()
					}
					cs.submitted.Set(true)
					cs.summary.Set(applyLabel)
					if opts.OnUIRespond != nil {
						opts.OnUIRespond("Applied media settings", harness.UIResponse{
							RequestID: reqID,
							Action:    "accept",
							Values:    vals,
						})
					}
				}).
				Style(
					s.Height(28),
					s.Padding(0, 12),
					s.Radius(6),
					s.Background(tk.Accent),
					s.TextColor(tk.AccentText),
					s.FontSize(12.5),
					s.FontWeight(500),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.AlignSelf(s.Start),
					s.Cursor(s.CursorPointer),
				).
				Children(func() { ui.Text(applyLabel).Unselectable() })
		}, func() {
			ui.Text(i18n.T("sidebar.agent.ui.applied")).Style(
				s.FontSize(12),
				s.FontWeight(500),
				s.TextColor(s.Hex("#34D399")),
			).Unselectable()
		})
	})
}

func extractChoiceOptions(spec harness.UISpec) (qID string, multi bool, options []harness.UIOption) {
	if len(spec.Questions) > 0 {
		q := spec.Questions[0]
		id := q.ID
		if id == "" {
			id = "choice"
		}
		return id, q.MultiSelect, q.Options
	}
	qID = "choice"
	if spec.Schema != nil {
		if m, ok := spec.Schema["multiSelect"].(bool); ok {
			multi = m
		}
		if rawOpts, ok := spec.Schema["options"].([]any); ok {
			for _, item := range rawOpts {
				if m := asStringMap(item); m != nil {
					val := strings.TrimSpace(asString(m["value"]))
					lbl := strings.TrimSpace(asString(m["label"]))
					desc := strings.TrimSpace(asString(m["description"]))
					if lbl == "" {
						lbl = val
					}
					if val == "" {
						val = lbl
					}
					options = append(options, harness.UIOption{Value: val, Label: lbl, Description: desc})
				} else if str := strings.TrimSpace(asString(item)); str != "" {
					options = append(options, harness.UIOption{Value: str, Label: str})
				}
			}
		}
	}
	return qID, multi, options
}

func renderUIChoiceCard(state *replyUIState, cardKey, reqID string, spec harness.UISpec, opts replyOptions) {
	tk := opts.palette()
	cs := state.uiCardState(cardKey)
	qID, multi, options := extractChoiceOptions(spec)

	ui.Column().Style(
		s.Width(s.Fill),
		s.Margin(4, 0),
		s.Padding(12, 14),
		s.Radius(10),
		s.Background(tk.Tint(0.035)),
		s.BorderWidth(1),
		s.BorderColor(tk.Border),
		s.Gap(8),
	).Children(func() {
		if spec.Title != "" {
			opts.pathText(spec.Title).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(tk.TextPrimary))
		}
		if spec.Description != "" {
			opts.pathText(spec.Description).Style(s.FontSize(12.5), s.LineHeight(1.45), s.TextColor(tk.TextSecondary))
		}

		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			for _, optVal := range options {
				opt := optVal
				ui.ButtonBase().
					Label(opt.Label).
					Disabled(cs.submitted).
					OnClick(func() {
						if cs.submitted.Peek() {
							return
						}
						cur := cloneSelectionMap(cs.selected.Peek())
						if multi {
							cur[qID] = toggleStringSlice(cur[qID], opt.Value)
							cs.selected.Set(cur)
							return
						}
						// Single-select ChoiceCard immediately responds on click.
						cur[qID] = []string{opt.Value}
						cs.selected.Set(cur)
						cs.submitted.Set(true)
						cs.summary.Set(opt.Label)
						if opts.OnUIRespond != nil {
							opts.OnUIRespond(opt.Label, harness.UIResponse{
								RequestID: reqID,
								Action:    "accept",
								Answers:   []harness.UIAnswer{{Selected: []string{opt.Value}}},
								Values:    map[string]any{qID: opt.Value},
							})
						}
					}).
					Style(s.Dynamic(func() s.Attr {
						chosen := containsString(cs.selected.Get()[qID], opt.Value)
						bg := tk.Tint(0.03)
						bc := tk.Hairline
						if chosen {
							bg = tk.MutedBg
							bc = tk.Accent.Alpha(0.65)
						}
						return s.Of(
							s.Width(s.Fill),
							s.Padding(8, 10),
							s.Radius(8),
							s.Background(bg),
							s.BorderWidth(1),
							s.BorderColor(bc),
							s.Align(s.Center),
							s.Justify(s.SpaceBetween),
							s.Gap(8),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tk.Tint(0.07))),
						)
					})).
					Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Text(opt.Label).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(tk.TextPrimary)).Unselectable()
							if opt.Description != "" {
								ui.Text(opt.Description).Style(s.FontSize(12), s.TextColor(tk.TextSecondary)).Unselectable()
							}
						})
						ui.Show(func() bool { return containsString(cs.selected.Get()[qID], opt.Value) }, func() {
							ui.Icon(agentIcon("check")).Style(s.Width(14), s.Height(14), s.TextColor(tk.Accent))
						})
					})
			}
		})

		if multi {
			ui.Show(func() bool { return !cs.submitted.Get() }, func() {
				confirmLabel := i18n.T("sidebar.agent.ui.confirm")
				ui.ButtonBase().
					Label(confirmLabel).
					OnClick(func() {
						sel := cs.selected.Peek()[qID]
						if len(sel) == 0 {
							return
						}
						cs.submitted.Set(true)
						text := strings.Join(sel, ", ")
						cs.summary.Set(text)
						if opts.OnUIRespond != nil {
							opts.OnUIRespond(text, harness.UIResponse{
								RequestID: reqID,
								Action:    "accept",
								Answers:   []harness.UIAnswer{{Selected: append([]string(nil), sel...)}},
								Values:    map[string]any{qID: append([]string(nil), sel...)},
							})
						}
					}).
					Style(
						s.Height(28),
						s.Padding(0, 12),
						s.Radius(6),
						s.Background(tk.Accent),
						s.TextColor(tk.AccentText),
						s.FontSize(12.5),
						s.FontWeight(500),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.AlignSelf(s.Start),
						s.Cursor(s.CursorPointer),
					).
					Children(func() { ui.Text(confirmLabel).Unselectable() })
			})
		}

		ui.Show(cs.submitted, func() {
			ui.Text(func() string {
				return i18n.Tf("sidebar.agent.ui.selected", map[string]any{"value": cs.summary.Get()})
			}).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(s.Hex("#34D399"))).Unselectable()
		})
	})
}

func renderUIAskUserQuestionCard(state *replyUIState, cardKey, reqID string, spec harness.UISpec, opts replyOptions) {
	tk := opts.palette()
	cs := state.uiCardState(cardKey)

	ui.Column().Style(
		s.Width(s.Fill),
		s.Margin(4, 0),
		s.Padding(12, 14),
		s.Radius(10),
		s.Background(tk.Tint(0.035)),
		s.BorderWidth(1),
		s.BorderColor(tk.Border),
		s.Gap(10),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Icon(agentIcon("question")).Style(s.Width(14), s.Height(14), s.TextColor(tk.Accent))
			title := spec.Title
			if title == "" {
				title = i18n.T("sidebar.agent.ui.questionTitle")
			}
			opts.pathText(title).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(tk.TextPrimary))
		})
		if spec.Description != "" {
			opts.pathText(spec.Description).Style(s.FontSize(12.5), s.TextColor(tk.TextSecondary))
		}

		for qIdx, qVal := range spec.Questions {
			q := qVal
			qID := q.ID
			if qID == "" {
				qID = fmt.Sprintf("q%d", qIdx)
			}
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				if q.Question != "" {
					opts.pathText(q.Question).Style(s.FontSize(13), s.FontWeight(500), s.TextColor(tk.TextPrimary.Alpha(0.92)))
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					for _, optVal := range q.Options {
						opt := optVal
						ui.ButtonBase().
							Label(opt.Label).
							Disabled(cs.submitted).
							OnClick(func() {
								if cs.submitted.Peek() {
									return
								}
								cur := cloneSelectionMap(cs.selected.Peek())
								if q.MultiSelect {
									cur[qID] = toggleStringSlice(cur[qID], opt.Value)
								} else {
									cur[qID] = []string{opt.Value}
								}
								cs.selected.Set(cur)
							}).
							Style(s.Dynamic(func() s.Attr {
								chosen := containsString(cs.selected.Get()[qID], opt.Value)
								bg := tk.Tint(0.025)
								bc := tk.Hairline
								if chosen {
									bg = tk.MutedBg
									bc = tk.Accent.Alpha(0.65)
								}
								return s.Of(
									s.Width(s.Fill),
									s.Padding(7, 10),
									s.Radius(8),
									s.Background(bg),
									s.BorderWidth(1),
									s.BorderColor(bc),
									s.Align(s.Center),
									s.Justify(s.SpaceBetween),
									s.Gap(8),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(tk.Tint(0.06))),
								)
							})).
							Children(func() {
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
									ui.Text(opt.Label).Style(s.FontSize(13), s.TextColor(tk.TextPrimary)).Unselectable()
									if opt.Description != "" {
										ui.Text(opt.Description).Style(s.FontSize(11.5), s.TextColor(tk.TextSecondary)).Unselectable()
									}
								})
								ui.Show(func() bool { return containsString(cs.selected.Get()[qID], opt.Value) }, func() {
									ui.Icon(agentIcon("check")).Style(s.Width(13), s.Height(13), s.TextColor(tk.Accent))
								})
							})
					}
				})
				if q.AllowCustom {
					customSig := cs.customSignal(qID)
					ui.TextInput(customSig).Password(q.Secret).
						Placeholder(i18n.T("sidebar.agent.ui.customPlaceholder")).
						Label("Custom answer for "+qID).
						Style(
							s.Width(s.Fill),
							s.Height(32),
							s.Padding(4, 10),
							s.Radius(6),
							s.Background(tk.InputBg),
							s.BorderWidth(1),
							s.BorderColor(tk.InputBorder),
							s.TextColor(tk.TextPrimary),
							s.CaretColor(tk.TextPrimary),
							s.CaretWidth(1.5),
							s.PlaceholderColor(tk.TextMuted),
							s.SelectionColor(tk.Accent.Alpha(0.32)),
							s.FontSize(12.5),
						)
				}
			})
		}

		ui.Show(func() bool { return !cs.submitted.Get() }, func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				submitLabel := i18n.T("sidebar.agent.ui.submit")
				ui.ButtonBase().
					Label(submitLabel).
					OnClick(func() {
						selMap := cs.selected.Peek()
						answers := make([]harness.UIAnswer, len(spec.Questions))
						var summaryParts []string
						for i, q := range spec.Questions {
							qID := q.ID
							if qID == "" {
								qID = fmt.Sprintf("q%d", i)
							}
							sel := append([]string(nil), selMap[qID]...)
							custom := ""
							if q.AllowCustom {
								field := cs.customSignal(qID)
								custom = field.Peek()
								if q.Secret {
									field.Set("")
								} else {
									custom = strings.TrimSpace(custom)
								}
							}
							answers[i] = harness.UIAnswer{Selected: sel, Custom: custom}
							if q.Secret {
								summaryParts = append(summaryParts, "••••")
								continue
							}
							if len(sel) > 0 {
								summaryParts = append(summaryParts, strings.Join(sel, ", "))
							}
							if custom != "" {
								summaryParts = append(summaryParts, custom)
							}
						}
						summaryText := strings.Join(summaryParts, "; ")
						cs.submitted.Set(true)
						cs.summary.Set(summaryText)
						if opts.OnUIRespond != nil {
							opts.OnUIRespond(summaryText, harness.UIResponse{
								RequestID: reqID,
								Action:    "accept",
								Answers:   answers,
							})
						}
					}).
					Style(
						s.Height(28),
						s.Padding(0, 12),
						s.Radius(6),
						s.Background(tk.Accent),
						s.TextColor(tk.AccentText),
						s.FontSize(12.5),
						s.FontWeight(500),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
					).
					Children(func() { ui.Text(submitLabel).Unselectable() })

				skipLabel := i18n.T("sidebar.agent.ui.skip")
				ui.ButtonBase().
					Label(skipLabel).
					OnClick(func() {
						cs.submitted.Set(true)
						cs.summary.Set(skipLabel)
						if opts.OnUIRespond != nil {
							opts.OnUIRespond("", harness.UIResponse{
								RequestID: reqID,
								Action:    "decline",
							})
						}
					}).
					Style(
						s.Height(28),
						s.Padding(0, 10),
						s.Radius(6),
						s.Background(tk.Tint(0.06)),
						s.TextColor(tk.TextSecondary),
						s.FontSize(12.5),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Hover(s.TextColor(tk.TextPrimary)),
					).
					Children(func() { ui.Text(skipLabel).Unselectable() })
			})
		}, func() {
			ui.Text(func() string {
				if v := cs.summary.Get(); v != "" {
					return i18n.Tf("sidebar.agent.ui.answered", map[string]any{"value": v})
				}
				return i18n.T("sidebar.agent.ui.skipped")
			}).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(s.Hex("#34D399"))).Unselectable()
		})
	})
}

func cloneSelectionMap(src map[string][]string) map[string][]string {
	dst := make(map[string][]string, len(src))
	for k, v := range src {
		dst[k] = append([]string(nil), v...)
	}
	return dst
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func toggleStringSlice(list []string, target string) []string {
	for i, s := range list {
		if s == target {
			return append(append([]string(nil), list[:i]...), list[i+1:]...)
		}
	}
	return append(append([]string(nil), list...), target)
}
