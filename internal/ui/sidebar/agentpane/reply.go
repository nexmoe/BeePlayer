// Adapted from Alma desktop-native/internal/app (messages_markdown.go, messages_row.go).
// Copyright (c) 2025-2026 yetone (MIT License).

package agentpane

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane/internal/markdown"
)

// ---- Streaming Assistant Response Body ----

// renderResponseBody feeds textSig & doneSig through
// agent.NormalizeMarkdownWithSeekLinks + agent.SplitResponseMedia into
// markdown.Stream with Alma's Calm-Article Prose theme, wiring md.Revealed() to
// opts.OnRevealed so AgentReplyActions waits until reveal finishes.
func renderResponseBody(
	state *replyUIState,
	key string,
	textSig ui.Reader[string],
	doneSig ui.Reader[bool],
	artifacts []agent.ArtifactRef,
	ownRunID string,
	includeStandalone bool,
	opts replyOptions,
) {
	if len(artifacts) == 0 {
		renderResponseBodyReactive(state, key, textSig, doneSig, nil, ownRunID, nil, opts)
		return
	}
	artsSig := ui.NewSignalFunc(artifacts, nil)
	incSig := ui.NewSignal(includeStandalone)
	renderResponseBodyReactive(state, key, textSig, doneSig, artsSig, ownRunID, incSig, opts)
}

type respPartSlot struct {
	Key        string
	IsArtifact bool
	ArtifactID string
}

func respPartSlotKey(sl respPartSlot) string {
	if sl.IsArtifact {
		return "A:" + sl.Key + ":" + sl.ArtifactID
	}
	return "T:" + sl.Key
}

func renderResponseBodyReactive(
	state *replyUIState,
	key string,
	textSig ui.Reader[string],
	doneSig ui.Reader[bool],
	artifactsSig ui.Reader[[]agent.ArtifactRef],
	ownRunID string,
	includeStandaloneSig ui.Reader[bool],
	opts replyOptions,
) {
	// Apply the cap to original Markdown, before paths and timestamps expand it.
	preview := ui.NewMemo(func() string { shown, _ := msgCapText(textSig.Get()); return shown })
	defer func() {
		ui.Show(func() bool { return len(textSig.Get()) > msgRenderCap }, func() { msgHugeNote(textSig.Get, opts) })
	}()
	if state == nil {
		state = newReplyUIState()
	}
	fontSize := float32(msgProseSize)
	mdOpts := buildProseOptions(state, fontSize, opts)

	// Fast reactive streaming path when no artifacts reader is attached.
	if artifactsSig == nil {
		normMemo := ui.NewMemo(func() string {
			return agent.NormalizeMarkdownWithSeekLinks(opts.cite(opts.linkifyPaths(preview.Get())))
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
	// interleaved prose streams and native artifact cards, keyed by slot so
	// trailing text tokens update markdown.Stream in place with zero remakes.
	partsMemo := ui.NewMemoFunc(func() []agent.ResponsePart {
		norm := agent.NormalizeMarkdownWithSeekLinks(opts.cite(opts.linkifyPaths(preview.Get())))
		arts := artifactsSig.Get()
		inc := includeStandaloneSig != nil && includeStandaloneSig.Get()
		if len(arts) == 0 {
			if norm == "" {
				return nil
			}
			return []agent.ResponsePart{{Key: "text-0", Text: norm}}
		}
		return agent.SplitResponseMedia(norm, arts, ownRunID, inc)
	}, responsePartsEqual)

	slotsMemo := ui.NewMemoFunc(func() []respPartSlot {
		parts := partsMemo.Get()
		slots := make([]respPartSlot, len(parts))
		for i, p := range parts {
			slots[i] = respPartSlot{Key: p.Key, IsArtifact: p.Artifact != nil}
			if p.Artifact != nil {
				slots[i].ArtifactID = p.Artifact.ID
			}
		}
		return slots
	}, slices.Equal)

	lastTextKeyMemo := ui.NewMemo(func() string {
		parts := partsMemo.Get()
		last := ""
		for _, p := range parts {
			if p.Artifact == nil {
				last = p.Key
			}
		}
		return last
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

	if opts.OnRevealed != nil {
		ui.Watch(func() bool {
			return lastTextKeyMemo.Get() == "" && doneSig.Get()
		}, func(rev, _ bool) {
			if ui.Untrack(func() bool { return lastTextKeyMemo.Get() == "" }) {
				opts.OnRevealed(rev)
			}
		})
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.For(slotsMemo, respPartSlotKey, func(slot respPartSlot) {
			if slot.IsArtifact {
				partMemo := ui.NewMemoFunc(func() agent.ResponsePart {
					for _, p := range partsMemo.Get() {
						if p.Artifact != nil && p.Key == slot.Key && p.Artifact.ID == slot.ArtifactID {
							return p
						}
					}
					return agent.ResponsePart{}
				}, func(a, b agent.ResponsePart) bool {
					return a.Caption == b.Caption && (a.Artifact == nil) == (b.Artifact == nil) &&
						(a.Artifact == nil || (a.Artifact.FilePath == b.Artifact.FilePath && a.Artifact.PosterPath == b.Artifact.PosterPath && a.Artifact.StartSec == b.Artifact.StartSec && a.Artifact.EndSec == b.Artifact.EndSec))
				})
				p := ui.Untrack(func() agent.ResponsePart { return partMemo.Get() })
				if p.Artifact != nil {
					renderArtifactCard(state, *p.Artifact, p.Caption, opts)
				}
				return
			}

			initText := ""
			for _, p := range ui.Untrack(func() []agent.ResponsePart { return partsMemo.Get() }) {
				if p.Artifact == nil && p.Key == slot.Key {
					initText = p.Text
					break
				}
			}
			doneInit := ui.Untrack(func() bool { return doneSig.Get() })
			sp := state.streamPartState(key+":"+slot.Key, initText, doneInit)
			md := markdown.Stream(sp.textSig, sp.doneSig, mdOpts)
			if opts.OnRevealed != nil {
				ui.Watch(func() bool {
					if lastTextKeyMemo.Get() != slot.Key {
						return false
					}
					return sp.doneSig.Get() && md.Revealed().Get()
				}, func(rev, _ bool) {
					if ui.Untrack(func() bool { return lastTextKeyMemo.Get() == slot.Key }) {
						opts.OnRevealed(rev)
					}
				})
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

// ---- Top-Level Assistant Message Entrypoints ----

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

func visibleMessageGroups(groups []agentMessageGroup, streaming bool) []agentMessageGroup {
	if !streaming || len(groups) == 0 {
		return groups
	}
	// While streaming, an empty trailing text part is not yet visible prose;
	// keep the preceding activity/empty placeholder active until tokens arrive.
	last := groups[len(groups)-1]
	if last.Kind == agentGroupText && strings.TrimSpace(last.Part.Text) == "" {
		return groups[:len(groups)-1]
	}
	return groups
}

// renderAssistantMessageParts renders a complete or streaming assistant message
// snapshot (ActivitySegments, Calm-Article Prose Markdown, inline/standalone
// Artifact cards, Mermaid/Mindmap diagrams, standalone AskUserQuestion/show_ui
// cards, Alma Worked-for dividers, and Compaction dividers).
func renderAssistantMessageParts(
	state *replyUIState,
	msg harness.Message,
	run *harness.Run,
	artifacts []agent.ArtifactRef,
	streaming bool,
	opts replyOptions,
) {
	if state == nil {
		state = newReplyUIState()
	}
	tk := opts.palette()
	src := sourcesFor(msg)
	opts.sources = ui.NewSignal(src)
	allGroups := presentationGroups(msg, run, streaming)
	allArtifacts := artifacts
	artifacts = unclaimedArtifacts(artifacts, msg.Parts)
	groups := visibleMessageGroups(allGroups, streaming)
	artMap := indexArtifacts(allArtifacts)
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

	workedFor := computeWorkedForDuration(msg, run, groups, streaming)
	wfAt := agentWorkedAt(groups, workedFor, streaming)

	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		if streaming && len(groups) == 0 {
			runSig := ui.NewSignalFunc(run, nil)
			renderEmptyStreamingThinking(state, msg.ID, runSig, opts)
			return
		}
		for gi, g := range groups {
			isLast := gi == len(groups)-1
			if gi == wfAt {
				renderAlmaWorkedDivider(workedFor, tk)
			}
			switch g.Kind {
			case agentGroupActivity:
				renderActivitySegment(state, msg.ID, g, msg.ThinkingMs, artMap, ui.NewSignal(streaming && isLast), opts)
			case agentGroupText:
				partKey := fmt.Sprintf("%s:txt:%d", msg.ID, g.PartIndex)
				textSig := ui.NewSignal(g.Part.Text)
				doneSig := ui.NewSignal(!(streaming && isLast))
				incStandalone := gi == lastTextGroup && !streaming
				partOpts := opts
				if gi != lastTextGroup {
					partOpts.OnRevealed = nil
				}
				renderResponseBody(state, partKey, textSig, doneSig, artifacts, ownRunID, incStandalone, partOpts)
			case agentGroupTask:
				renderTask(state, msg.ID, ui.NewSignalFunc(g, nil), ui.NewSignalFunc(artMap, nil), ui.NewSignal(streaming), opts)
			case agentGroupStandaloneTool:
				renderStandaloneToolCard(state, msg.ID, g.PartIndex, g.Part, opts)
				if streaming && isLast {
					renderAlmaStreamCursor(tk.Accent, opts.DisableAnim)
				}
			case agentGroupImage:
				resolveImageFile(g.Part, artMap).render(state, opts)
			case agentGroupCompaction:
				renderCompactionDivider(state, msg.ID, g.PartIndex, g.Part, opts)
			}
		}

		if !streaming {
			renderSources(src, opts)
		}
		if wfAt == len(groups) {
			renderAlmaWorkedDivider(workedFor, tk)
		}

		if shouldShowTrailingGapOrb(allGroups, streaming) {
			renderAlmaFollowingThreadRow(ui.NewSignal(true), nil, opts)
		}

		// If there was no text group at all, still render standalone artifacts produced by this run.
		if lastTextGroup < 0 && !streaming && len(artifacts) > 0 {
			for _, art := range artifacts {
				if ownRunID == "" || art.RunID == ownRunID {
					renderArtifactCard(state, art, "", opts)
				}
			}
		}
	})
}

func shouldShowTrailingGapOrb(groups []agentMessageGroup, streaming bool) bool {
	if !streaming {
		return false
	}
	vis := visibleMessageGroups(groups, true)
	if len(vis) == 0 {
		return false
	}
	last := vis[len(vis)-1]
	// Activity handles w5ActOrb directly; StandaloneTool shows m1StreamCursor.
	return last.Kind != agentGroupText && last.Kind != agentGroupActivity && last.Kind != agentGroupStandaloneTool && last.Kind != agentGroupTask
}

type agentGroupSlot struct {
	MsgID     string
	GroupIdx  int
	Kind      agentGroupKind
	PartIndex int
}

func agentGroupSlotKey(sl agentGroupSlot) string {
	return fmt.Sprintf("%s:%d:%d:%d", sl.MsgID, sl.GroupIdx, sl.Kind, sl.PartIndex)
}

// renderStreamingAssistantMessageParts renders an actively streaming assistant
// message bound to reactive signals. Top-level group slots key ONLY on
// (msgID, groupIndex, groupKind, groupStartPartIndex) so ActivitySegment updates
// and trailing prose token appends occur in place with zero remakes of sibling
// markdown.Stream blocks, keeping Untracked() == 0 and OwnedWrites() == 0.
func renderStreamingAssistantMessageParts(
	state *replyUIState,
	msgSig ui.Reader[harness.Message],
	runSig ui.Reader[*harness.Run],
	artifactsSig ui.Reader[[]agent.ArtifactRef],
	streamingSig ui.Reader[bool],
	opts replyOptions,
) {
	if state == nil {
		state = newReplyUIState()
	}
	tk := opts.palette()

	// A text delta does not change the results already supplied by search.
	search := ui.NewMemoFunc(func() harness.Message {
		msg := msgSig.Get()
		input := harness.Message{ID: msg.ID}
		for _, part := range msg.Parts {
			if web, mcp := searchOutput(part); web || mcp {
				input.Parts = append(input.Parts, part)
			}
		}
		return input
	}, func(a, b harness.Message) bool { return a.ID == b.ID && reflect.DeepEqual(a.Parts, b.Parts) })
	opts.sources = ui.NewMemo(func() *replySources { return sourcesFor(search.Get()) })
	type derivedSnap struct {
		msg       harness.Message
		streaming bool
		groups    []agentMessageGroup
	}
	derivedMemo := ui.NewMemoFunc(func() derivedSnap {
		msg := msgSig.Get()
		streaming := streamingSig != nil && streamingSig.Get()
		var run *harness.Run
		if !streaming && runSig != nil {
			run = runSig.Get()
		}
		groups := visibleMessageGroups(presentationGroups(msg, run, streaming), streaming)
		return derivedSnap{msg: msg, streaming: streaming, groups: groups}
	}, nil)

	allArtifacts := artifactsSig
	if allArtifacts != nil {
		artifactsSig = ui.NewMemoFunc(func() []agent.ArtifactRef { return unclaimedArtifacts(allArtifacts.Get(), msgSig.Get().Parts) }, func(a, b []agent.ArtifactRef) bool { return reflect.DeepEqual(a, b) })
	}

	// Outer slots key ONLY on (msg.ID, GroupIdx, Kind, PartIndex) — NEVER on
	// individual tool states, reasoning text, or len(artifacts).
	slotsMemo := ui.NewMemoFunc(func() []agentGroupSlot {
		d := derivedMemo.Get()
		slots := make([]agentGroupSlot, len(d.groups))
		for i, g := range d.groups {
			slots[i] = agentGroupSlot{
				MsgID:     d.msg.ID,
				GroupIdx:  i,
				Kind:      g.Kind,
				PartIndex: g.PartIndex,
			}
		}
		return slots
	}, slices.Equal)

	showEmptyThinkingMemo := ui.NewMemo(func() bool {
		d := derivedMemo.Get()
		return d.streaming && len(d.groups) == 0
	})

	showTrailingGapOrbMemo := ui.NewMemo(func() bool {
		d := derivedMemo.Get()
		return shouldShowTrailingGapOrb(d.groups, d.streaming)
	})

	workedForMemo := ui.NewMemo(func() string {
		d := derivedMemo.Get()
		var r *harness.Run
		if runSig != nil {
			r = runSig.Get()
		}
		return computeWorkedForDuration(d.msg, r, d.groups, d.streaming)
	})

	workedAtMemo := ui.NewMemo(func() int {
		d := derivedMemo.Get()
		return agentWorkedAt(d.groups, workedForMemo.Get(), d.streaming)
	})

	msgIDMemo := ui.NewMemo(func() string {
		return msgSig.Get().ID
	})

	thinkMsMemo := ui.NewMemo(func() int64 {
		return msgSig.Get().ThinkingMs
	})

	artsMapMemo := ui.NewMemoFunc(func() map[string]agent.ArtifactRef {
		if allArtifacts == nil {
			return nil
		}
		return indexArtifacts(allArtifacts.Get())
	}, func(a, b map[string]agent.ArtifactRef) bool {
		return len(a) == len(b) && len(a) == 0
	})

	lastTextGroupMemo := ui.NewMemo(func() int {
		d := derivedMemo.Get()
		last := -1
		for i, g := range d.groups {
			if g.Kind == agentGroupText {
				last = i
			}
		}
		return last
	})

	ownRunIDMemo := ui.NewMemo(func() string {
		id := msgSig.Get().RunID
		if id == "" && runSig != nil {
			if r := runSig.Get(); r != nil {
				id = r.ID
			}
		}
		return id
	})

	// Feed text & done changes into per-part signals via ui.WatchFunc (clean writes!).
	ui.WatchFunc(derivedMemo.Get, func(cur, _ derivedSnap) {
		for gi, g := range cur.groups {
			if g.Kind != agentGroupText {
				continue
			}
			isLast := gi == len(cur.groups)-1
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

	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Show(showEmptyThinkingMemo, func() {
			renderEmptyStreamingThinking(state, ui.Untrack(msgIDMemo.Get), runSig, opts)
		})

		ui.For(slotsMemo, agentGroupSlotKey, func(slot agentGroupSlot) {
			showWorkedBefore := ui.NewMemo(func() bool {
				return workedAtMemo.Get() == slot.GroupIdx
			})
			ui.Show(showWorkedBefore, func() {
				renderAlmaWorkedDivider(ui.Untrack(workedForMemo.Get), tk)
			})

			switch slot.Kind {
			case agentGroupActivity:
				groupMemo := ui.NewMemoFunc(func() agentMessageGroup {
					d := derivedMemo.Get()
					if slot.GroupIdx < 0 || slot.GroupIdx >= len(d.groups) {
						return agentMessageGroup{}
					}
					return d.groups[slot.GroupIdx]
				}, activityGroupEqual)

				segLiveMemo := ui.NewMemo(func() bool {
					d := derivedMemo.Get()
					return d.streaming && slot.GroupIdx == len(d.groups)-1
				})

				renderReactiveActivitySegment(
					state,
					slot.MsgID,
					groupMemo,
					thinkMsMemo,
					artsMapMemo,
					segLiveMemo,
					opts,
					streamingSig,
				)

			case agentGroupText:
				partKey := fmt.Sprintf("%s:txt:%d", slot.MsgID, slot.PartIndex)
				initSnap := ui.Untrack(derivedMemo.Get)
				initText := ""
				if slot.GroupIdx >= 0 && slot.GroupIdx < len(initSnap.groups) {
					initText = initSnap.groups[slot.GroupIdx].Part.Text
				}
				initDone := !(initSnap.streaming && slot.GroupIdx == len(initSnap.groups)-1)
				sp := state.streamPartState(partKey, initText, initDone)

				isLastTextMemo := ui.NewMemo(func() bool {
					return lastTextGroupMemo.Get() == slot.GroupIdx
				})
				incStandaloneMemo := ui.NewMemo(func() bool {
					d := derivedMemo.Get()
					return !d.streaming && isLastTextMemo.Get()
				})

				partOpts := opts
				if opts.OnRevealed != nil {
					partOpts.OnRevealed = func(rev bool) {
						if ui.Untrack(isLastTextMemo.Get) {
							opts.OnRevealed(rev)
						}
					}
				}
				ownRunID := ui.Untrack(ownRunIDMemo.Get)
				renderResponseBodyReactive(
					state,
					partKey,
					sp.textSig,
					sp.doneSig,
					artifactsSig,
					ownRunID,
					incStandaloneMemo,
					partOpts,
				)

			case agentGroupTask:
				group := ui.NewMemoFunc(func() agentMessageGroup {
					d := derivedMemo.Get()
					if slot.GroupIdx >= len(d.groups) || d.groups[slot.GroupIdx].Kind != agentGroupTask {
						return agentMessageGroup{}
					}
					return d.groups[slot.GroupIdx]
				}, nil)
				renderTask(state, slot.MsgID, group, artsMapMemo, ui.NewMemo(func() bool { return derivedMemo.Get().streaming }), opts)
			case agentGroupStandaloneTool:
				partMemo := ui.NewMemoFunc(func() harness.Part {
					d := derivedMemo.Get()
					if slot.GroupIdx < 0 || slot.GroupIdx >= len(d.groups) {
						return harness.Part{}
					}
					return d.groups[slot.GroupIdx].Part
				}, activityPartsEqual)
				ui.Dynamic(func() { renderStandaloneToolCard(state, slot.MsgID, slot.PartIndex, partMemo.Get(), opts) })
				showCursorMemo := ui.NewMemo(func() bool {
					d := derivedMemo.Get()
					return d.streaming && slot.GroupIdx == len(d.groups)-1
				})
				ui.Show(showCursorMemo, func() {
					renderAlmaStreamCursor(tk.Accent, opts.DisableAnim)
				})

			case agentGroupImage:
				renderReactiveImageFilePart(state, func() harness.Part {
					groups := derivedMemo.Get().groups
					if slot.GroupIdx >= len(groups) || groups[slot.GroupIdx].Kind != agentGroupImage {
						return harness.Part{}
					}
					return groups[slot.GroupIdx].Part
				}, artsMapMemo, opts)
			case agentGroupCompaction:
				d := ui.Untrack(derivedMemo.Get)
				if slot.GroupIdx >= 0 && slot.GroupIdx < len(d.groups) {
					renderCompactionDivider(state, slot.MsgID, slot.PartIndex, d.groups[slot.GroupIdx].Part, opts)
				}
			}
		})

		ui.DynamicOn(func() *replySources {
			if streamingSig != nil && streamingSig.Get() {
				return nil
			}
			return opts.sources.Get()
		}, func(src *replySources) { renderSources(src, opts) })
		showWorkedAfter := ui.NewMemo(func() bool {
			d := derivedMemo.Get()
			at := workedAtMemo.Get()
			return at >= 0 && at == len(d.groups)
		})
		ui.Show(showWorkedAfter, func() {
			renderAlmaWorkedDivider(ui.Untrack(workedForMemo.Get), tk)
		})

		renderAlmaFollowingThreadRow(showTrailingGapOrbMemo, nil, opts)

		// If there was no text group at all once streaming finishes, show standalone run artifacts.
		showTrailingArtsMemo := ui.NewMemo(func() bool {
			d := derivedMemo.Get()
			if d.streaming || lastTextGroupMemo.Get() >= 0 || artifactsSig == nil {
				return false
			}
			return len(artifactsSig.Get()) > 0
		})
		ui.Show(showTrailingArtsMemo, func() {
			if artifactsSig == nil {
				return
			}
			arts := ui.Untrack(artifactsSig.Get)
			ownRunID := ui.Untrack(ownRunIDMemo.Get)
			for _, art := range arts {
				if ownRunID == "" || art.RunID == ownRunID {
					renderArtifactCard(state, art, "", opts)
				}
			}
		})
	})
}

type imageFile struct {
	art     agent.ArtifactRef
	caption string
	ready   bool
}

func resolveImageFile(pt harness.Part, arts map[string]agent.ArtifactRef) imageFile {
	id := fileArtifactID(pt)
	if art, ok := arts[id]; ok {
		return imageFile{art, pt.Text, true}
	}
	if pt.URL == "" || strings.HasPrefix(pt.URL, "artifact://") {
		return imageFile{}
	}
	return imageFile{agent.ArtifactRef{ID: id, Kind: "image", Name: pt.Text, FilePath: pt.URL}, pt.Text, true}
}

func (f imageFile) render(state *replyUIState, opts replyOptions) {
	if f.ready {
		renderArtifactCard(state, f.art, f.caption, opts)
	}
}

// The cache registration can land after its file part. Track only this
// card's resolved artifact so unrelated tokens never remount the bitmap.
func renderReactiveImageFilePart(state *replyUIState, part func() harness.Part, arts ui.Reader[map[string]agent.ArtifactRef], opts replyOptions) {
	file := ui.NewMemo(func() imageFile {
		p := part()
		if p.Type != harness.PartFile {
			return imageFile{}
		}
		if arts == nil {
			return resolveImageFile(p, nil)
		}
		return resolveImageFile(p, arts.Get())
	})
	ui.DynamicOn(file.Get, func(f imageFile) { f.render(state, opts) })
}
