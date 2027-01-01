// Adapted from Alma desktop-native/internal/app (messages_activity.go, messages_tool.go,
// w5_reasoning.go, w6_approvals.go, messages_row.go).
// Copyright (c) 2025-2026 yetone (MIT License).

package agentpane

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

func toolItemKey(segKey string, phaseIdx int, it agentActivityItem) string {
	if it.Part.ToolCallID != "" {
		return "id:" + it.Part.ToolCallID
	}
	return fmt.Sprintf("idx:%s:%d:%d", segKey, phaseIdx, it.PartIndex)
}

func toolRowKey(msgID, segKey, itemKey string) string {
	if id, ok := strings.CutPrefix(itemKey, "id:"); ok {
		return msgID + ":tool:" + id
	}
	return segKey + ":" + itemKey
}

func renderLiveToolPhaseBody(
	state *replyUIState,
	msgID, segKey string,
	phaseIdx int,
	phaseReader ui.Reader[agentPhaseCluster],
	artifactsReader ui.Reader[map[string]agent.ArtifactRef],
	opts replyOptions,
) {
	tk := opts.palette()

	itemKeysMemo := ui.NewMemoFunc(func() []string {
		ph := phaseReader.Get()
		keys := make([]string, len(ph.Items))
		for i, it := range ph.Items {
			keys[i] = toolItemKey(segKey, phaseIdx, it)
		}
		return keys
	}, slices.Equal)

	ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
		ui.For(itemKeysMemo, func(k string) string { return k }, func(itemKey string) {
			partMemo := ui.NewMemoFunc(func() harness.Part {
				ph := phaseReader.Get()
				for _, it := range ph.Items {
					if toolItemKey(segKey, phaseIdx, it) == itemKey {
						return it.Part
					}
				}
				return harness.Part{}
			}, activityPartsEqual)

			infoMemo := ui.NewMemoFunc(func() agentToolRowInfo {
				var arts map[string]agent.ArtifactRef
				if artifactsReader != nil {
					arts = artifactsReader.Get()
				}
				return formatAgentToolRow(partMemo.Get(), arts)
			}, toolRowInfoEqual)

			statusMemo := ui.NewMemo(func() harness.ToolCallStatus {
				return infoMemo.Get().Status
			})
			isPendingMemo := ui.NewMemo(func() bool {
				return statusMemo.Get() == harness.ToolPendingApproval
			})

			rowKey := toolRowKey(msgID, segKey, itemKey)
			rowOpen := state.toolRowOpen(rowKey, ux25ToolDefaultOpen("auto", ui.Untrack(partMemo.Get).ToolName))
			rowHovered := ui.NewSignal(false)

			build := func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
					// Alma msgToolRow: Padding(2, 5), Gap(5), Radius(4), Align(Center), Justify(Start), Hover(tk.HoverBg).
					rowBtn := ui.ButtonBase().
						Label(func() string {
							inf := infoMemo.Get()
							if inf.Object != "" {
								return inf.Verb + " " + inf.Object
							}
							return inf.Verb
						}).
						OnHover(func(in bool) { rowHovered.Set(in) }).
						Style(
							s.Width(s.Fill),
							s.Padding(2, 5),
							s.Gap(5),
							s.Radius(4),
							s.Align(s.Center),
							s.Justify(s.Start),
							s.MinWidth(0),
							s.NoShrink(false),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tk.HoverBg)),
							ui.Animate(chrome.RowHover),
						)
					rowBtn.OnClick(func() {
						opts.beforeFold(rowBtn)
						rowOpen.Set(!rowOpen.Peek())
					})
					rowBtn.Children(func() {
						// Leading status mark ONLY when needed (running / waiting / error).
						renderToolStatusIconReactive(statusMemo, opts)

						// Verb (13px, FontWeight 500, tk.TextPrimary.Alpha(0.85) or #be9392 on error).
						ui.Text(func() string { return infoMemo.Get().Verb }).Style(s.Dynamic(func() s.Attr {
							inf := infoMemo.Get()
							col := tk.TextPrimary.Alpha(0.85)
							if inf.Status == harness.ToolError || inf.Status == harness.ToolDenied {
								col = s.Hex("#be9392")
							}
							if utf8.RuneCountInString(inf.Verb) > 24 {
								return s.Of(
									s.FontSize(13),
									s.FontWeight(500),
									s.TextColor(col),
									s.NoShrink(false),
									s.Shrink(1),
									s.MinWidth(0),
									s.MaxLines(1),
									s.Ellipsis("…"),
								)
							}
							return s.Of(
								s.FontSize(13),
								s.FontWeight(500),
								s.TextColor(col),
								s.NoWrap(true),
								s.NoShrink(true),
							)
						})).Unselectable()

						// Object (13px, tk.TextSecondary, Grow(1), MinWidth(0), MaxLines(1), Ellipsis).
						ui.Text(func() string { return infoMemo.Get().Object }).Style(
							s.FontSize(13),
							s.TextColor(tk.TextSecondary),
							s.Grow(1),
							s.NoShrink(false),
							s.Shrink(1),
							s.MinWidth(0),
							s.MaxLines(1),
							s.Ellipsis("…"),
						).Unselectable()

						// Optional waiting-approval label.
						ui.Show(isPendingMemo, func() {
							ui.Text(i18n.T("sidebar.agent.tool.needsApproval")).Style(
								s.FontSize(11.5),
								s.FontWeight(500),
								s.TextColor(s.Hex("#cba887")),
								s.NoWrap(true),
								s.NoShrink(true),
							).Unselectable()
						})

						// Optional diffstat (+N -M).
						ui.Show(func() bool { return infoMemo.Get().HasDiff }, func() {
							ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(3)).Children(func() {
								ui.Show(func() bool { return infoMemo.Get().Plus > 0 }, func() {
									ui.Text(func() string { return fmt.Sprintf("+%d", infoMemo.Get().Plus) }).Style(
										s.Font("monospace"),
										s.FontSize(11.5),
										s.TextColor(s.Hex("#8dbba3")),
										s.FontFeatures("tnum"),
									).Unselectable()
								})
								ui.Show(func() bool { return infoMemo.Get().Minus > 0 }, func() {
									ui.Text(func() string { return fmt.Sprintf("-%d", infoMemo.Get().Minus) }).Style(
										s.Font("monospace"),
										s.FontSize(11.5),
										s.TextColor(s.Hex("#be9392")),
										s.FontFeatures("tnum"),
									).Unselectable()
								})
							})
						})

						// Subtle trailing 11.5x11.5 chevron.
						ui.Icon(agentIcon("chevron-down")).Style(s.Dynamic(func() s.Attr {
							rot := float32(0)
							if rowOpen.Get() {
								rot = 180
							}
							alpha := float32(0.45)
							if rowOpen.Get() || rowHovered.Get() {
								alpha = 0.75
							}
							attrs := []s.Attr{
								s.Width(11.5),
								s.Height(11.5),
								s.NoShrink(true),
								s.TextColor(tk.TextSecondary.Alpha(alpha)),
								s.Rotate(rot),
							}
							if !opts.DisableAnim {
								attrs = append(attrs, ui.Animate(chrome.ControlPress))
							}
							return s.Of(attrs...)
						}))
					})

					// Seek timestamp pills & compact artifact thumbnails directly visible under tool row.
					ui.Show(func() bool {
						inf := infoMemo.Get()
						return len(inf.SeekSecs) > 0 || len(inf.ArtifactIDs) > 0
					}, func() {
						renderToolInlineExtrasReactive(state, infoMemo, artifactsReader, opts)
					})

					// Expandable Input / Output detail block (Alma msgCollapse spring).
					renderAlmaCollapse(rowOpen, opts.DisableAnim, func() {
						ui.Dynamic(func() { renderToolDetailBlock(partMemo.Get(), opts) })
					})

					// Inline Approval card whenever pending approval.
					ui.Show(isPendingMemo, func() {
						renderInlineApprovalCard(state, ui.Untrack(func() harness.Part { return partMemo.Get() }), opts)
					})
				})
			}
			if len(ui.Untrack(itemKeysMemo.Get)) < 24 {
				build()
				return
			}
			renderCulledTool(statusMemo, rowOpen, build)
		})
	})
}

// Like Alma msg_toolcull, keep the measured space of settled rows far
// outside the scroll view. A live or pending action is always mounted.
func renderCulledTool(status ui.Reader[harness.ToolCallStatus], open ui.Reader[bool], build func()) {
	wrapper := ui.Column().Style(s.Width(s.Fill))
	visible := wrapper.InView(ui.InViewOptions{Margin: s.Edges{Top: 400, Bottom: 400}})
	size := wrapper.Size()
	var last ui.Size
	var expanded bool
	wrapper.Children(func() {
		ui.Show(func() bool {
			st := status.Get()
			return st == harness.ToolRunning || st == harness.ToolPendingApproval || visible.Get()
		}, func() {
			ui.Watch(size.Get, func(now, _ ui.Size) {
				if now.Height > 0 {
					last = now
					expanded = open.Peek()
				}
			})
			build()
		}, func() {
			ui.Box().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
				h := float32(25)
				if open.Get() {
					h = 110
				}
				if expanded == open.Get() && last.Width == size.Get().Width && last.Height > 0 {
					h = last.Height
				}
				return s.Height(h)
			}))
		})
	})
}

const almaToolPulsePeriod = 2 * time.Second

func renderToolStatusIconReactive(statusReader ui.Reader[harness.ToolCallStatus], opts replyOptions) {
	ui.DynamicOn(statusReader.Get, func(status harness.ToolCallStatus) {
		switch status {
		case harness.ToolRunning, harness.ToolBackground:
			// 5x5 #cba887 running dot pulsing smoothly (animate-pulse: 1 -> 0.4 -> 1 over 2s)
			// via Draw + AnimationFrameRate(25) with zero style allocations.
			dotCol := s.Hex("#cba887")
			disableAnim := opts.DisableAnim
			ui.Box().
				Label("Running tool pulse").
				Style(
					s.Width(5),
					s.Height(5),
					s.NoShrink(true),
				).
				Draw(func(pt *ui.Painter, r ui.Rect) {
					op := float32(0.85)
					if !disableAnim && !pt.ReduceMotion() {
						pt.AnimationFrameRate(almaAnimClockFPS)
						n := almaClockSince(pt.Now())
						t := float64(n%int64(almaToolPulsePeriod)) / float64(almaToolPulsePeriod)
						// Smooth cosine wave: 1.0 at t=0 -> 0.4 at t=0.5 -> 1.0 at t=1.0
						op = float32(0.7 + 0.3*math.Cos(t*2*math.Pi))
					}
					cx, cy := r.X+r.W/2, r.Y+r.H/2
					rad := min(r.W, r.H) / 2
					almaFillCircle(pt, cx, cy, rad, dotCol.Alpha(op))
				})
		case harness.ToolPendingApproval:
			ui.Icon(agentIcon("circle-alert")).Style(
				s.Width(10),
				s.Height(10),
				s.NoShrink(true),
				s.TextColor(s.Hex("#cba887").Alpha(0.9)),
			)
		case harness.ToolError, harness.ToolDenied:
			ui.Icon(agentIcon("circle-x")).Style(
				s.Width(10),
				s.Height(10),
				s.NoShrink(true),
				s.TextColor(s.Hex("#b37c77").Alpha(0.85)),
			)
		}
	})
}

func renderToolInlineExtrasReactive(
	state *replyUIState,
	infoReader ui.Reader[agentToolRowInfo],
	artifactsReader ui.Reader[map[string]agent.ArtifactRef],
	opts replyOptions,
) {
	keyMemo := ui.NewMemo(func() string {
		inf := infoReader.Get()
		var b strings.Builder
		for _, sec := range inf.SeekSecs {
			fmt.Fprintf(&b, "%.1f,", sec)
		}
		b.WriteByte('|')
		for _, id := range inf.ArtifactIDs {
			b.WriteString(id)
			b.WriteByte(',')
		}
		if artifactsReader != nil {
			arts := artifactsReader.Get()
			fmt.Fprintf(&b, "|%d", len(arts))
		}
		return b.String()
	})
	ui.DynamicOn(keyMemo.Get, func(_ string) {
		inf := ui.Untrack(func() agentToolRowInfo { return infoReader.Get() })
		var arts map[string]agent.ArtifactRef
		if artifactsReader != nil {
			arts = ui.Untrack(func() map[string]agent.ArtifactRef { return artifactsReader.Get() })
		}
		renderToolInlineExtras(state, inf, arts, opts)
	})
}

func renderToolInlineExtras(
	state *replyUIState,
	info agentToolRowInfo,
	artifacts map[string]agent.ArtifactRef,
	opts replyOptions,
) {
	tk := opts.palette()
	ui.Column().Style(
		s.Width(s.Fill),
		s.Padding(0, 0, 2, 5),
		s.Gap(6),
	).Children(func() {
		if len(info.SeekSecs) > 0 {
			ui.Row().Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				for _, secVal := range info.SeekSecs {
					sec := secVal
					pillText := fmt.Sprintf("[%s ↗]", formatAgentClock(sec))
					ui.ButtonBase().
						Label("Seek to "+formatAgentClock(sec)).
						OnClick(func() {
							if opts.OnSeek != nil {
								opts.OnSeek(sec)
							}
						}).
						Style(
							s.Padding(2, 7),
							s.Radius(999),
							s.Background(tk.HoverBg),
							s.BorderWidth(1),
							s.BorderColor(tk.Border),
							s.TextColor(tk.Accent),
							s.FontSize(11.5),
							s.FontWeight(500),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(tk.MutedBg)),
						).
						Children(func() {
							ui.Text(pillText).Unselectable()
						})
				}
			})
		}

		// Compact thumbnail strip for captured frames / clips produced by this tool.
		var thumbs []agent.ArtifactRef
		for _, id := range info.ArtifactIDs {
			if a, ok := artifacts[id]; ok {
				thumbs = append(thumbs, a)
			}
		}
		if len(thumbs) > 0 {
			ui.Row().Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				for _, art := range thumbs {
					a := art
					imgPath := a.PosterPath
					if imgPath == "" {
						imgPath = a.FilePath
					}
					bmpSig := state.loadArtifactBitmap(imgPath)
					ui.ButtonBase().
						Label("Artifact "+a.Name).
						OnClick(func() {
							if opts.OnSeek != nil && a.StartSec >= 0 {
								opts.OnSeek(a.StartSec)
							}
						}).
						Style(
							s.Width(84),
							s.Height(48),
							s.Radius(6),
							s.Background(tk.Tint(0.05)),
							s.BorderWidth(1),
							s.BorderColor(tk.Hairline),
							s.Overflow(s.Clip),
							s.Cursor(s.CursorPointer),
							s.Align(s.Center),
							s.Justify(s.Center),
						).
						Children(func() {
							ui.Show(func() bool { return bmpSig.Get() != nil }, func() {
								ui.Image(func() ui.ImageSource { return bmpSig.Get() }).
									Fit(ui.Cover).
									Style(s.Width(84), s.Height(48))
							}, func() {
								ui.Icon(agentIcon("video")).Style(s.Width(16), s.Height(16), s.TextColor(tk.TextMuted))
							})
						})
				}
			})
		}
	})
}

func renderToolDetailBlock(pt harness.Part, opts replyOptions) {
	if msgToolDetail(pt, opts) {
		return
	}
	tk := opts.palette()
	ui.Column().Selectable().Style(
		s.Width(s.Fill),
		s.Margin(3, 0, 4, 5),
		s.Padding(8, 10),
		s.Radius(8),
		s.Background(tk.Tint(0.03)),
		s.BorderWidth(1),
		s.BorderColor(tk.Hairline),
		s.Gap(8),
	).Children(func() {
		// Structured Input section.
		if pt.Input != nil {
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				ui.Text(i18n.T("sidebar.agent.tool.input")).Style(
					s.FontSize(10.5),
					s.FontWeight(600),
					s.LetterSpacing(0.4),
					s.TextColor(tk.TextMuted),
				).Unselectable()
				renderStructuredPayload(pt.Input, opts)
			})
		}
		// Error section.
		if pt.ErrorText != "" {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(6, 8),
				s.Radius(6),
				s.Background(tk.Danger.Alpha(0.10)),
				s.BorderWidth(1),
				s.BorderColor(tk.Danger.Alpha(0.32)),
				s.Gap(2),
			).Children(func() {
				ui.Text(i18n.T("sidebar.agent.tool.error")).Style(
					s.FontSize(10.5),
					s.FontWeight(600),
					s.TextColor(tk.Danger),
				).Unselectable()
				opts.pathText(pt.ErrorText).Style(
					s.FontSize(12),
					s.TextColor(tk.Danger),
				)
			})
		}
		// Structured Output section.
		if pt.Output != nil {
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				ui.Text(i18n.T("sidebar.agent.tool.output")).Style(
					s.FontSize(10.5),
					s.FontWeight(600),
					s.LetterSpacing(0.4),
					s.TextColor(tk.TextMuted),
				).Unselectable()
				toolOutput(pt, opts)
			})
		}
	})
}

func renderStructuredPayload(v any, opts replyOptions) {
	tk := opts.palette()
	if m := asStringMap(v); len(m) > 0 {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		hint, _ := m["language"].(string)
		block := func(k string) bool {
			if isPathKey(k) {
				return false
			}
			switch v := m[k].(type) {
			case []any, map[string]any:
				return true
			case string:
				return msgCodeLikeKey[strings.ToLower(k)] || strings.Contains(v, "\n") || utf8.RuneCountInString(v) > 120
			}
			return false
		}
		slices.SortStableFunc(keys, func(x, y string) int {
			if block(x) == block(y) {
				return 0
			}
			if block(x) {
				return 1
			}
			return -1
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
			for _, k := range keys {
				valStr := formatPayloadValue(m[k])
				if block(k) {
					ui.Text(k).Style(s.FontSize(11.5), s.TextColor(tk.TextSecondary))
					lang := "json"
					if _, ok := m[k].(string); ok {
						lang = msgArgLanguage(k, hint)
					}
					msgCodeBox(valStr, lang, opts)
					continue
				}
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
					ui.Text(k).Style(
						s.Font("monospace"),
						s.FontSize(11.5),
						s.TextColor(tk.TextSecondary),
						s.NoShrink(true),
					).Unselectable()
					opts.payloadText(k, valStr, 360).Style(
						s.Font("monospace"),
						s.FontSize(11.5),
						s.TextColor(tk.TextPrimary.Alpha(0.88)),
						s.Grow(1),
						s.MinWidth(0),
					)
				})
			}
		})
		return
	}
	text := formatPayloadValue(v)
	if len(text) > w6LargeOutput {
		w6LargeResult(text, opts)
		return
	}
	opts.payloadText("", text, 0).Style(
		s.Font("monospace"),
		s.FontSize(11.5),
		s.LineHeight(1.45),
		s.TextColor(tk.TextPrimary.Alpha(0.86)),
	)
}

func formatPayloadValue(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	default:
		b, err := json.MarshalIndent(t, "", "  ")
		if err != nil {
			return fmt.Sprint(t)
		}
		return string(b)
	}
}
