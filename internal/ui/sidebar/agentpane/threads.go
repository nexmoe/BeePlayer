package agentpane

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
)

func (a *Workspace) reloadMediaThreadsSync(svc *agent.Service, mediaKey string) {
	if svc == nil {
		return
	}
	ctx := context.Background()
	summaries, err := svc.ListThreads(ctx, mediaKey)
	if err != nil {
		return
	}

	threadMap := make(map[string]*harness.Thread)
	threadToTab := make(map[string]string)

	for _, sm := range summaries {
		if sm.FreeChat {
			threadToTab[sm.ID] = chatTabKey(sm.ID)
		} else if sm.PromptID == "overview" {
			threadToTab[sm.ID] = overviewTabKey
		} else if sm.PromptID != "" {
			threadToTab[sm.ID] = skillTabKey(sm.PromptID)
		}
	}

	a.mu.Lock()
	a.openChats = slices.DeleteFunc(a.openChats, func(chat chatTabInfo) bool {
		_, belongs := threadToTab[chat.ID]
		return !belongs
	})
	a.threadToTab = threadToTab
	for id, th := range a.threads {
		if th.MediaKey == mediaKey {
			threadMap[id] = th
		}
	}
	a.threads = threadMap
	a.mu.Unlock()

	a.dispatch(func() {
		a.resetChatOutsideMedia(a.sidebarTabKey, overviewTabKey)
		a.resetChatOutsideMedia(a.chatWindowTabKey, recentChatKey)
		a.tabsRev.Update(func(v uint64) uint64 { return v + 1 })
		// Re-bind the active tab's thread for the new media if we're currently viewing Agent.
		if a.host.Active() {
			a.ensureActiveTabThread()
		}
	})
}

func (a *Workspace) resetChatOutsideMedia(tab *ui.Signal[string], fallback string) {
	id, isChat := strings.CutPrefix(tab.Peek(), "agent:chat:")
	if !isChat {
		return
	}
	a.mu.RLock()
	_, belongs := a.threadToTab[id]
	a.mu.RUnlock()
	if !belongs {
		tab.Set(fallback)
		if tab == a.selectedTab() {
			a.bindDraft("")
			a.permissionMode.Set(harness.PermissionModeAuto)
		}
	}
}

func (a *Workspace) tabKeyForThread(th harness.Thread) string {
	if th.FreeChat || th.MediaKey != a.mediaKey.Peek() {
		return chatTabKey(th.ID)
	}
	if th.PromptID == "overview" {
		return overviewTabKey
	}
	if th.PromptID != "" {
		return skillTabKey(th.PromptID)
	}
	return chatTabKey(th.ID)
}

func (a *Workspace) threadMatchesMedia(threadID string) bool {
	mediaKey := agent.MediaKeyForSnapshot(a.playbackSnapshot())
	a.mu.RLock()
	defer a.mu.RUnlock()
	thread := a.threads[threadID]
	return thread == nil || thread.MediaKey == mediaKey
}

func (a *Workspace) cacheThread(th harness.Thread, run *harness.Run, arts []agent.ArtifactRef) {
	cp := th

	tabKey := a.tabKeyForThread(cp)
	a.mu.Lock()
	if old := a.threads[cp.ID]; old != nil && old.Seq > cp.Seq {
		a.mu.Unlock()
		return
	}
	cp = a.ledger.reconcileSnapshot(a.threads[cp.ID], cp)
	if latest := a.latestRuns[cp.ID]; latest != nil && latest.MessageID == cp.LeafID && run != nil && latest.ID == run.ID && latest.UpdatedAt.After(run.UpdatedAt) {
		run = latest
	}
	if run == nil || run.MessageID != cp.LeafID {
		delete(a.latestRuns, cp.ID)
		run = nil
	}
	a.threads[cp.ID] = &cp
	a.threadToTab[cp.ID] = tabKey
	if run != nil {
		rc := *run
		a.latestRuns[cp.ID] = &rc
	}
	if arts != nil {
		a.artifacts[cp.ID] = slices.Clone(arts)
	}
	a.mu.Unlock()
}

func (a *Workspace) loadThreadIntoActive(svc *agent.Service, threadID string) {
	if svc == nil || threadID == "" {
		return
	}
	ctx := context.Background()
	th, err := svc.GetThread(ctx, threadID)
	if err != nil {
		return
	}
	arts, _ := svc.ListArtifacts(ctx, threadID)
	artRefs := harnessArtifactsToRefs(arts)
	var activeRun *harness.Run
	var stored []harness.Run
	if r, ok := svc.ActiveRun(threadID); ok {
		rc := r
		activeRun = &rc
	} else {
		stored, _ = svc.Store.ListRuns(ctx, threadID)
		for i := len(stored) - 1; i >= 0; i-- {
			r := &stored[i]
			if r.MessageID == th.LeafID {
				// A snapshot left behind on exit has no live runner. Keep
				// the correction local, without rewriting the user's history.
				if r.Status == harness.RunRunning {
					r.Status = harness.RunInterrupted
				}
				activeRun = r
				break
			}
		}
	}
	a.cacheThread(th, activeRun, artRefs)
	a.mu.RLock()
	if cached := a.threads[threadID]; cached != nil && cached.Seq >= th.Seq {
		th = *cached
		th.Messages = slices.Clone(cached.Messages)
		activeRun = a.latestRuns[threadID]
		artRefs = slices.Clone(a.artifacts[threadID])
	}
	a.mu.RUnlock()

	branch := harness.SelectedBranchMessages(&th)
	running := activeRun != nil && activeRun.Status == harness.RunRunning
	if activeRun == nil && len(branch) > 0 && branch[len(branch)-1].Role == "user" {
		// An exhausted empty stream removes its assistant placeholder.
		// The original run and question share a creation timestamp.
		for i := len(stored) - 1; i >= 0; i-- {
			r := &stored[i]
			if r.Status == harness.RunError && r.ErrorCode == "empty_stream" && r.CreatedAt.Equal(branch[len(branch)-1].CreatedAt) {
				activeRun = r
				break
			}
		}
	}
	a.updateGenerationFailure(activeRun, branch, "")
	var tailMsg harness.Message
	if len(branch) > 0 && branch[len(branch)-1].Role == "assistant" {
		tailMsg = branch[len(branch)-1]
	}

	a.bindDraft(th.ID)
	a.permissionMode.Set(th.PermissionMode)
	a.restoreModel(th.ModelRef, th.ThinkingLevel)
	if running && tailMsg.ID != "" {
		a.streamMsgID.Set(tailMsg.ID)
		a.streamMsg.Set(tailMsg)
		a.streamRun.Set(activeRun)
		a.streamArts.Set(artRefs)
		a.streamActive.Set(true)
	} else {
		a.streamMsgID.Set("")
		a.streamMsg.Set(harness.Message{})
		a.streamRun.Set(activeRun)
		a.streamArts.Set(artRefs)
		a.streamActive.Set(false)
	}
	if activeRun != nil && activeRun.ContextStatus != nil {
		cs := *activeRun.ContextStatus
		a.contextStatus.Set(&cs)
	} else {
		a.contextStatus.Set(nil)
	}
	a.branchRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *Workspace) lookupBranchMessage(tid, msgID string) (harness.Message, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	th := a.threads[tid]
	if th == nil {
		return harness.Message{}, false
	}
	for _, m := range th.Messages {
		if m.ID == msgID {
			return m, true
		}
	}
	return harness.Message{}, false
}

func (a *Workspace) handleEvent(ev harness.Event) {
	// The shared service broadcasts every token to every window. Do not load
	// or render other workspaces' conversations on the UI thread.
	if ev.Type == "thread.patch" && ev.Patch != nil {
		a.mu.RLock()
		_, known := a.threadToTab[ev.Patch.ThreadID]
		a.mu.RUnlock()
		if !known {
			return
		}
	}
	if ev.Type == "providers.updated" {
		if !a.host.Post(func() {
			a.applyEventOnUI(ev)
		}) {
			a.providersDirty.Store(true)
		}
		return
	}
	a.dispatch(func() {
		a.applyEventOnUI(ev)
	})
}

func (a *Workspace) applyEventOnUI(ev harness.Event) {
	switch ev.Type {
	case "run.error":
		// The final snapshot itself could not be saved. Do not leave
		// the active turn spinning or apply an old event to a new turn.
		a.mu.RLock()
		run := a.latestRuns[ev.ThreadID]
		a.mu.RUnlock()
		if run != nil && run.ID == ev.RunID && run.Status == harness.RunRunning {
			failed := *run
			failed.Status = harness.RunError
			failed.Error, _ = ev.Data.(string)
			a.applyThreadPatchOnUI(&harness.ThreadPatch{ThreadID: ev.ThreadID, Run: &failed})
		}
	case "skill.suggestion":
		a.skillRev.Update(func(v uint64) uint64 { return v + 1 })
	case "skills.updated":
		a.refreshMetadataSync(a.service())
	case "providers.updated":
		if svc := a.service(); svc != nil {
			a.refreshProvidersFromService(svc)
		}
	case "thread.patch":
		if ev.Patch == nil {
			return
		}
		a.applyThreadPatchOnUI(ev.Patch)
	case "approval.requested":
		if ev.Approval != nil {
			a.mu.RLock()
			tabKey := a.threadToTab[ev.Approval.ThreadID]
			a.mu.RUnlock()
			a.setTabStatus(tabKey, func(st *tabStatus) {
				st.pendingApproval = true
			})
		}
	case "thread.permission":
		if mode, ok := ev.Data.(string); ok && ev.ThreadID == a.activeThreadID.Peek() {
			a.permissionMode.Set(mode)
		}
	case "thread.updated":
		if title, ok := ev.Data.(string); ok {
			a.updateThreadTitle(ev.ThreadID, title)
		}
	case "thread.deleted":
		if a.activeThreadID.Peek() == ev.ThreadID {
			a.bindDraft("")
		}
		delete(a.drafts, ev.ThreadID)
		delete(a.readingPlaces, ev.ThreadID)
		a.closeChatTab(ev.ThreadID)
		a.mu.Lock()
		delete(a.threads, ev.ThreadID)
		delete(a.threadToTab, ev.ThreadID)
		delete(a.latestRuns, ev.ThreadID)
		delete(a.artifacts, ev.ThreadID)
		a.historyThreads = slices.DeleteFunc(a.historyThreads, func(th harness.ThreadSummary) bool { return th.ID == ev.ThreadID })
		a.mu.Unlock()
		if a.chatWindowTabKey.Peek() == chatTabKey(ev.ThreadID) {
			a.chatWindowTabKey.Set(recentChatKey)
			if a.inChatWindow() && a.host.Active() {
				a.ensureActiveTabThread()
			}
		}
		a.historyRev.Update(func(v uint64) uint64 { return v + 1 })
	}
}

// Keep the history menu, tab strip, minimized launcher and exports in sync
// without reloading a conversation or disturbing its streaming reply.
func (a *Workspace) updateThreadTitle(id, title string) {
	a.mu.Lock()
	changed := false
	for i, th := range a.historyThreads {
		if th.ID == id && th.Title != title {
			a.historyThreads[i].Title = title
			changed = true
		}
	}
	for i, chat := range a.openChats {
		if chat.ID == id && chat.Title != title {
			a.openChats[i].Title = title
			changed = true
		}
	}
	if th := a.threads[id]; th != nil && th.Title != title {
		th.Title = title
		changed = true
	}
	a.mu.Unlock()
	if changed {
		a.tabsRev.Update(func(v uint64) uint64 { return v + 1 })
		a.historyRev.Update(func(v uint64) uint64 { return v + 1 })
	}
}

func (a *Workspace) applyThreadPatchOnUI(patch *harness.ThreadPatch) {
	tid := patch.ThreadID
	if tid == "" {
		return
	}

	a.mu.Lock()
	th, ok := a.threads[tid]
	if ok && patch.Seq > 0 && patch.Seq <= th.Seq {
		a.mu.Unlock()
		return
	}
	reloaded := !ok || patch.Seq > th.Seq+1 && a.svc != nil
	if reloaded {
		// Fetch once from store if not yet cached.
		svc := a.svc
		_, open := a.threadToTab[tid]
		a.mu.Unlock()
		if svc != nil {
			if loaded, err := svc.GetThread(context.Background(), tid); err == nil && (open || loaded.MediaKey == a.mediaKey.Peek()) {
				if loaded.Seq > patch.Seq && patch.Seq != 0 {
					// A rename may have advanced the revision after the terminal patch.
					// Reflect the latest committed branch and its run even if no more deltas arrive.
					patch = &harness.ThreadPatch{ThreadID: tid, Seq: loaded.Seq, LeafID: &loaded.LeafID}
					for _, m := range loaded.Messages {
						if m.ID == loaded.LeafID && m.RunID != "" {
							if r, err := svc.Store.GetRun(context.Background(), m.RunID); err == nil {
								patch.Run = &r
							}
							break
						}
					}
				}
				a.cacheThread(loaded, patch.Run, nil)
				a.mu.Lock()
				th = a.threads[tid]
			} else {
				return
			}
		} else {
			return
		}
	}

	if th == nil || patch.Seq > 0 && patch.Seq < th.Seq {
		a.mu.Unlock()
		return
	}
	a.ledger.record(patch)
	// Capture prior non-streaming branch IDs to detect whether historical structure changed.
	prevBranch := harness.SelectedBranchMessages(th)
	prevNonTailIDs := make([]string, 0, len(prevBranch))
	for i, m := range prevBranch {
		if i == len(prevBranch)-1 && m.Role == "assistant" {
			continue
		}
		prevNonTailIDs = append(prevNonTailIDs, m.ID)
	}
	prevLeaf := th.LeafID

	if patch.Seq > th.Seq {
		th.Seq = patch.Seq
	}
	if patch.LeafID != nil {
		th.LeafID = *patch.LeafID
	}
	if len(patch.RemovedMessageIDs) > 0 {
		rmSet := make(map[string]bool, len(patch.RemovedMessageIDs))
		for _, id := range patch.RemovedMessageIDs {
			rmSet[id] = true
		}
		kept := th.Messages[:0]
		for _, m := range th.Messages {
			if !rmSet[m.ID] {
				kept = append(kept, m)
			}
		}
		th.Messages = kept
	}
	for _, incoming := range patch.Messages {
		if a.ledger.isTombstoned(incoming.ID) {
			continue
		}
		idx := slices.IndexFunc(th.Messages, func(m harness.Message) bool { return m.ID == incoming.ID })
		if idx >= 0 {
			th.Messages[idx] = incoming
		} else {
			th.Messages = append(th.Messages, incoming)
			if incoming.Role == "user" {
				if _, exists := a.userEntryAt[incoming.ID]; !exists {
					if incoming.CreatedAt.IsZero() || time.Since(incoming.CreatedAt) <= mpEntryWindow {
						a.userEntryAt[incoming.ID] = time.Now()
					}
				}
			}
		}
	}
	if patch.Run != nil && patch.Run.MessageID == th.LeafID {
		rc := *patch.Run
		a.latestRuns[tid] = &rc
	} else if latest := a.latestRuns[tid]; latest != nil && latest.MessageID != th.LeafID {
		delete(a.latestRuns, tid)
	}
	tabKey := a.tabKeyForThread(*th)
	a.threadToTab[tid] = tabKey

	newBranch := harness.SelectedBranchMessages(th)
	newNonTailIDs := make([]string, 0, len(newBranch))
	for i, m := range newBranch {
		if i == len(newBranch)-1 && m.Role == "assistant" {
			continue
		}
		newNonTailIDs = append(newNonTailIDs, m.ID)
	}
	var tailMsg harness.Message
	if len(newBranch) > 0 && newBranch[len(newBranch)-1].Role == "assistant" {
		tailMsg = newBranch[len(newBranch)-1]
	}
	newLeaf := th.LeafID
	arts := slices.Clone(a.artifacts[tid])
	a.mu.Unlock()

	// A background task may finish while another message is streaming.
	if patch.Background {
		if a.activeThreadID.Peek() == tid {
			a.branchRev.Update(func(v uint64) uint64 { return v + 1 })
		}
		return
	}
	// Update tab status dot.
	if patch.Run != nil {
		isActive := !a.inChatWindow() && a.host.Active() && a.sidebarTabKey.Peek() == tabKey
		hasPendingApproval := false
		for _, tc := range patch.Run.Tools {
			if tc.Status == harness.ToolPendingApproval {
				hasPendingApproval = true
				break
			}
		}
		a.setTabStatus(tabKey, func(st *tabStatus) {
			st.pendingApproval = hasPendingApproval
			switch patch.Run.Status {
			case harness.RunRunning:
				st.running = true
				st.hasError = false
			case harness.RunCompleted:
				st.running = false
				st.hasError = false
				now := time.Now()
				st.completedAt = now
				if isActive {
					st.viewedAt = now
				}
			case harness.RunError:
				st.running = false
				st.hasError = true
			case harness.RunAborted, harness.RunInterrupted:
				st.running = false
			}
		})
	}

	// If this thread is the active view, update streaming signals or branch structure.
	if a.activeThreadID.Peek() != tid {
		return
	}

	if patch.Run == nil || patch.Run.Status != harness.RunRunning || a.generationFailure.Peek() != nil {
		a.updateGenerationFailure(patch.Run, newBranch, patch.RetryMessageID)
	}
	isRunning := patch.Run != nil && patch.Run.Status == harness.RunRunning
	if patch.Run != nil && patch.Run.ContextStatus != nil {
		cs := *patch.Run.ContextStatus
		a.contextStatus.Set(&cs)
	}

	// Detect whether this is a pure in-place token delta on the active streaming assistant message.
	sameHistory := !reloaded && slices.Equal(prevNonTailIDs, newNonTailIDs) && !slices.ContainsFunc(patch.Messages, func(m harness.Message) bool { return m.ID != tailMsg.ID })
	// File parts can arrive before the last token. Resolve new references
	// once, before taking the otherwise allocation-free streaming path.
	if isRunning && sameHistory {
		if svc := a.service(); svc != nil {
			for _, p := range tailMsg.Parts {
				if p.Type != harness.PartFile && len(p.ArtifactIDs) == 0 {
					continue
				}
				ids := p.ArtifactIDs
				if len(ids) == 0 && strings.HasPrefix(p.URL, "artifact://") {
					ids = []string{fileArtifactID(p)}
				}
				for _, id := range ids {
					if id == "" || slices.ContainsFunc(arts, func(ref agent.ArtifactRef) bool { return ref.ID == id }) {
						continue
					}
					if art, err := svc.GetArtifact(context.Background(), id); err == nil && art.ThreadID == tid {
						arts = append(arts, harnessArtifactsToRefs([]harness.Artifact{art})...)
						a.mu.Lock()
						a.artifacts[tid] = arts
						a.mu.Unlock()
					}
				}
			}
		}
	}
	sameTail := tailMsg.ID != "" && (a.streamMsgID.Peek() == tailMsg.ID || (prevLeaf == newLeaf && prevLeaf == tailMsg.ID))

	if sameHistory && sameTail && isRunning {
		// Fast streaming path: ZERO structural rebuilds, historical rows untouched!
		if a.streamMsgID.Peek() != tailMsg.ID {
			a.streamMsgID.Set(tailMsg.ID)
		}
		a.streamMsg.Set(tailMsg)
		a.streamRun.Set(patch.Run)
		a.streamArts.Set(arts)
		if !a.streamActive.Peek() {
			a.streamActive.Set(true)
		}
		return
	}

	// Refresh artifacts on completion or structural transitions if service is available.
	if !isRunning || !sameHistory {
		if svc := a.service(); svc != nil {
			if loadedArts, err := svc.ListArtifacts(context.Background(), tid); err == nil {
				arts = harnessArtifactsToRefs(loadedArts)
				a.mu.Lock()
				a.artifacts[tid] = arts
				a.mu.Unlock()
			}
		}
	}

	if isRunning && tailMsg.ID != "" {
		a.streamMsgID.Set(tailMsg.ID)
		a.streamMsg.Set(tailMsg)
		a.streamRun.Set(patch.Run)
		a.streamArts.Set(arts)
		a.streamActive.Set(true)
	} else {
		if tailMsg.ID != "" && a.streamMsgID.Peek() == tailMsg.ID {
			a.streamMsg.Set(tailMsg)
			a.streamRun.Set(patch.Run)
			a.streamArts.Set(arts)
			a.streamActive.Set(false)
			a.streamMsgID.Set("")
		} else {
			a.streamActive.Set(false)
			a.streamMsgID.Set("")
		}
	}

	if !sameHistory || !isRunning || prevLeaf != newLeaf {
		a.branchRev.Update(func(v uint64) uint64 { return v + 1 })
	}
}

func harnessArtifactsToRefs(list []harness.Artifact) []agent.ArtifactRef {
	if len(list) == 0 {
		return nil
	}
	out := make([]agent.ArtifactRef, len(list))
	for i, art := range list {
		out[i] = agent.ArtifactRef{
			ID:         art.ID,
			ThreadID:   art.ThreadID,
			RunID:      art.RunID,
			Kind:       art.Kind,
			Name:       art.Name,
			FilePath:   art.FilePath,
			PosterPath: art.PosterPath,
			StartSec:   art.StartSec,
			EndSec:     art.EndSec,
			Width:      art.Width,
			Height:     art.Height,
			CreatedAt:  art.CreatedAt,
		}
	}
	return out
}
