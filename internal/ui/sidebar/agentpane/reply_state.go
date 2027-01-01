// Adapted from Alma desktop-native/internal/app (messages_activity.go, messages_tool.go,
// w5_reasoning.go, w6_approvals.go, messages_row.go).
// Copyright (c) 2025-2026 yetone (MIT License).

package agentpane

import (
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

// ---- Shared Reply Options & Persistent State ----

// replyOptions configures rendering and interactive callbacks for an
// Alma-style assistant reply body.
type replyOptions struct {
	sources ui.Reader[*replySources]
	// The chat keeps the same type size at every sidebar width.
	SidebarWidth float32
	// SidebarWidthSig optionally provides a reactive width reader.
	SidebarWidthSig ui.Reader[float32]
	// OnSeek is invoked when the user clicks a beeplayer://seek link, a tool
	// timestamp pill ([12:34 ↗]), or an artifact timestamp button.
	OnSeek      func(sec float64)
	OnMediaLink func(model.MediaLink)
	// FileDir is the sending CLI session's directory for older relative links.
	FileDir      string
	OnRevealFile func(absolutePath string)
	// OnDecideTool is invoked when the user clicks Allow, Allow & Remember,
	// or Deny on an inline tool approval card.
	OnDecideTool func(decision harness.ApprovalDecision)
	// OnUIRespond is invoked when the user responds to an AskUserQuestion or
	// show_ui standalone interactive card.
	OnUIRespond func(text string, resp harness.UIResponse)
	// OnSaveArtifact is invoked when the user clicks Save/Export on an
	// inline or standalone artifact card.
	OnSaveArtifact func(artifact agent.ArtifactRef)
	// OnSaveTableCSV optionally handles CSV export from a Markdown table's
	// hover toolbar. When nil, the CSV is written to the clipboard.
	OnSaveTableCSV func(csvData string)
	OnSaveText     func(text string)
	// onFold releases the live height floor for a manual change of view.
	onFold      func(ui.Element)
	turnFoldRev *ui.Signal[int]
	// OnRevealed is called whenever the active streaming prose reveal state
	// changes (wired to md.Revealed()) so AgentReplyActions waits for reveal.
	OnRevealed func(revealed bool)
	// DisableAnim turns off reveal pacing and delayed transitions (e.g. when
	// the user disables animations).
	DisableAnim bool
	// Palette overrides the default dark chrome.Cinema palette when hosted in
	// a light/dark Kubai Studio window.
	Palette *chrome.Palette
}

func (o replyOptions) beforeFold(header ui.Element) {
	if o.onFold != nil {
		o.onFold(header)
	}
}

func (o replyOptions) palette() chrome.Palette {
	if o.Palette != nil {
		return *o.Palette
	}
	return chrome.Cinema
}

// replyUIState persists expansion, phase-filter, manual-toggle, tool
// detail, interactive card, Mermaid zoom/pan, and decoded artifact image state
// across scroll recycling.
type replyUIState struct {
	mu              sync.Mutex
	segments        map[string]*agentSegmentState
	toolRows        map[string]*ui.Signal[bool]
	compactions     map[string]*ui.Signal[bool]
	approvalDecided map[string]*ui.Signal[string]
	uiCards         map[string]*agentUICardState
	mermaidBlocks   map[string]*agentMermaidBlockState
	artifactImages  map[string]*agentArtifactImageState
	streamParts     map[string]*agentStreamPartState
	liveStarts      map[string]time.Time
}

type agentSegmentState struct {
	open        *ui.Signal[bool]
	filterPhase *ui.Signal[string] // "" = timeline all phases; else single phase kind
	elapsedSec  *ui.Signal[int]
	userToggled bool
	initialized bool
	wasLive     bool
	liveStart   time.Time
	finalDur    time.Duration
}

type agentUICardState struct {
	selected  *ui.Signal[map[string][]string]
	custom    map[string]*ui.Signal[string]
	toggles   map[string]*ui.Signal[bool]
	submitted *ui.Signal[bool]
	summary   *ui.Signal[string]
}

// newReplyUIState creates a persistent UI state store for assistant
// message bodies in a chat view.
func newReplyUIState() *replyUIState {
	return &replyUIState{
		segments:        make(map[string]*agentSegmentState),
		toolRows:        make(map[string]*ui.Signal[bool]),
		compactions:     make(map[string]*ui.Signal[bool]),
		approvalDecided: make(map[string]*ui.Signal[string]),
		uiCards:         make(map[string]*agentUICardState),
		mermaidBlocks:   make(map[string]*agentMermaidBlockState),
		artifactImages:  make(map[string]*agentArtifactImageState),
		streamParts:     make(map[string]*agentStreamPartState),
		liveStarts:      make(map[string]time.Time),
	}
}

func (st *replyUIState) liveStartTime(msgID string, now time.Time) time.Time {
	if now.IsZero() {
		now = time.Now()
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.liveStarts == nil {
		st.liveStarts = make(map[string]time.Time)
	}
	t, ok := st.liveStarts[msgID]
	if !ok || t.IsZero() {
		t = now
		st.liveStarts[msgID] = t
	}
	return t
}

func (st *replyUIState) segmentState(key string, initialOpen bool) *agentSegmentState {
	st.mu.Lock()
	defer st.mu.Unlock()
	seg, ok := st.segments[key]
	if !ok {
		seg = &agentSegmentState{
			open:        ui.NewSignal(initialOpen),
			filterPhase: ui.NewSignal(""),
			elapsedSec:  ui.NewSignal(0),
			initialized: true,
		}
		st.segments[key] = seg
	}
	return seg
}

func (st *replyUIState) toolRowOpen(key string, initial bool) *ui.Signal[bool] {
	st.mu.Lock()
	defer st.mu.Unlock()
	sig, ok := st.toolRows[key]
	if !ok {
		sig = ui.NewSignal(initial)
		st.toolRows[key] = sig
	}
	return sig
}

func (st *replyUIState) compactionOpen(key string) *ui.Signal[bool] {
	st.mu.Lock()
	defer st.mu.Unlock()
	sig, ok := st.compactions[key]
	if !ok {
		sig = ui.NewSignal(false)
		st.compactions[key] = sig
	}
	return sig
}

func (st *replyUIState) approvalDecisionSig(key string) *ui.Signal[string] {
	st.mu.Lock()
	defer st.mu.Unlock()
	sig, ok := st.approvalDecided[key]
	if !ok {
		sig = ui.NewSignal("")
		st.approvalDecided[key] = sig
	}
	return sig
}

func (st *replyUIState) uiCardState(key string) *agentUICardState {
	st.mu.Lock()
	defer st.mu.Unlock()
	cs, ok := st.uiCards[key]
	if !ok {
		cs = &agentUICardState{
			selected:  ui.NewSignalFunc(map[string][]string{}, nil),
			custom:    make(map[string]*ui.Signal[string]),
			toggles:   make(map[string]*ui.Signal[bool]),
			submitted: ui.NewSignal(false),
			summary:   ui.NewSignal(""),
		}
		st.uiCards[key] = cs
	}
	return cs
}

func (cs *agentUICardState) customSignal(qID string) *ui.Signal[string] {
	if sig, ok := cs.custom[qID]; ok {
		return sig
	}
	sig := ui.NewSignal("")
	cs.custom[qID] = sig
	return sig
}

func (cs *agentUICardState) toggleSignal(k string, initVal bool) *ui.Signal[bool] {
	if sig, ok := cs.toggles[k]; ok {
		return sig
	}
	sig := ui.NewSignal(initVal)
	cs.toggles[k] = sig
	return sig
}
