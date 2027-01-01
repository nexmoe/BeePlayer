package agentpane

import (
	"context"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func (a *Workspace) startEditMessage(msg harness.Message) {
	if msg.ThreadID != "" && msg.ThreadID != a.activeThreadID.Peek() {
		return
	}
	var images []harness.ImageAttachment
	if svc := a.service(); svc != nil {
		for _, id := range msg.ImageIDs {
			art, err := svc.GetArtifact(context.Background(), id)
			if err != nil || art.ThreadID != a.activeThreadID.Peek() {
				a.setComposerError("Image unavailable", false)
				return
			}
			images = append(images, harness.ImageAttachment{ID: id, Name: art.Name, FilePath: art.FilePath, Width: art.Width, Height: art.Height, MediaType: art.MediaType})
		}
	}
	before := a.beforeEdit
	if before == nil {
		d := a.captureDraft()
		before = &d
	}
	a.restoreDraft(composerDraft{edit: msg.ID, text: msg.Text, images: w4GroupSlices(images), files: messageFiles(msg), before: before})
	a.plusMenuOpen.Set(false)
	a.mentionOpen.Set(false)
	a.modelMenuOpen.Set(false)
	a.composerFocusReq.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *Workspace) cancelEditMessage() {
	if d := a.beforeEdit; d != nil {
		a.restoreDraft(*d)
	} else {
		a.restoreDraft(composerDraft{})
	}
}

func (a *Workspace) setComposerError(msg string, missingSub bool) {
	a.composerErrorMissingSub.Set(missingSub && msg != "")
	a.composerError.Set(msg)
}

func (a *Workspace) clearComposerError() {
	if a.composerErrorMissingSub.Peek() {
		a.composerErrorMissingSub.Set(false)
	}
	if a.composerError.Peek() != "" {
		a.composerError.Set("")
	}
}

func tabKeyRequiresTranscript(tabKey string) bool {
	if tabKey == overviewTabKey {
		return true
	}
	if strings.HasPrefix(tabKey, "agent:skill:") {
		return agent.SkillRequiresTranscript(strings.TrimPrefix(tabKey, "agent:skill:"))
	}
	return false
}

// A player with online subtitle search can let the Agent look for a text track
// before running a transcript-dependent skill.
func (a *Workspace) checkTranscriptReadyForPrompt(text, tabKey string) bool {
	needsTranscript := false
	if svc := a.service(); svc != nil {
		needsTranscript = svc.PromptRequiresTranscript(text)
	} else {
		needsTranscript = agent.PromptRequiresTranscript(text)
	}
	if !needsTranscript && strings.TrimSpace(text) == "" && tabKeyRequiresTranscript(tabKey) {
		needsTranscript = true
	}
	if !needsTranscript {
		return true
	}
	if a.host.ChatScope != "" || !a.threadMatchesMedia(a.activeThreadID.Peek()) {
		a.setComposerError(i18n.T("sidebar.agent.chatRequiresVideo"), false)
		return false
	}
	if a.host.ShowOnlineSubtitleResults != nil {
		return true
	}
	switch a.subtitleAvailability() {
	case agentSubNone:
		a.setComposerError(
			i18n.T("sidebar.agent.noSubtitlesError"),
			true,
		)
		return false
	case agentSubBitmapOnly:
		a.setComposerError(
			i18n.T("sidebar.agent.bitmapSubtitlesOnlyError"),
			true,
		)
		return false
	default:
		return true
	}
}

func (a *Workspace) turnRequest(tid string) harness.SendRequest {
	req := harness.SendRequest{
		ThreadID:             tid,
		ModelRef:             a.selectedModelRef.Peek(),
		ThinkingLevel:        a.selectedThinking.Peek(),
		Locale:               i18n.Locale(),
		PageContext:          a.pageContext(tid),
		DisableMediaFallback: true,
	}
	if a.host.MediaContext != nil && a.threadMatchesMedia(tid) {
		req.MediaContext = a.host.MediaContext()
	}
	return req
}

func (a *Workspace) sendPrompt(text string) { a.submitMessage(text, "", nil, nil) }

func (a *Workspace) submitMessage(text, replaceAt string, imageIDs []string, files []composerFileAttachment) bool {
	if !a.checkTranscriptReadyForPrompt(text, "") {
		return false
	}
	svc, err := a.ensureService()
	if err != nil || svc == nil {
		if err != nil {
			a.setComposerError(err.Error(), false)
		}
		return false
	}
	tid := a.activeThreadID.Peek()
	if tid == "" {
		a.ensureActiveTabThread()
		tid = a.activeThreadID.Peek()
	}
	if tid == "" {
		return false
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" && len(imageIDs) == 0 && len(files) == 0 {
		return false
	}

	req := a.turnRequest(tid)
	req.ReplaceAt, req.Text, req.ImageIDs = replaceAt, trimmed, imageIDs
	for _, f := range files {
		req.Files = append(req.Files, harness.FileAttachment{Name: f.Name, Path: f.Path})
	}
	a.clearComposerError()
	a.requestScrollToBottom()
	if _, err := svc.Send(context.Background(), req); err != nil {
		a.setComposerError(err.Error(), false)
		return false
	}
	return true
}

func (a *Workspace) abortActiveRun() {
	svc := a.service()
	tid := a.activeThreadID.Peek()
	if svc != nil && tid != "" {
		svc.Abort(tid)
	}
}

func (a *Workspace) rerunMessage(messageID string) {
	svc := a.service()
	tid := a.activeThreadID.Peek()
	if svc == nil || tid == "" || messageID == "" {
		return
	}
	var parentText string
	a.mu.RLock()
	if th := a.threads[tid]; th != nil {
		var parentID string
		for _, m := range th.Messages {
			if m.ID == messageID {
				if m.Role == "user" {
					parentText = m.Text
				} else {
					parentID = m.ParentID
				}
				break
			}
		}
		if parentID != "" {
			for _, m := range th.Messages {
				if m.ID == parentID {
					parentText = m.Text
					break
				}
			}
		}
	}
	a.mu.RUnlock()
	if !a.checkTranscriptReadyForPrompt(parentText, a.selectedTab().Peek()) {
		return
	}
	req := a.turnRequest(tid)

	a.clearComposerError()
	a.requestScrollToBottom()
	if _, err := svc.Rerun(context.Background(), req, messageID); err != nil {
		a.setComposerError(err.Error(), false)
	}
}

func (a *Workspace) switchBranch(messageID string) {
	svc := a.service()
	tid := a.activeThreadID.Peek()
	if svc == nil || tid == "" || messageID == "" {
		return
	}
	if err := svc.SwitchBranch(context.Background(), tid, messageID); err != nil {
		a.composerError.Set(err.Error())
		return
	}
	a.loadThreadIntoActive(svc, tid)
	a.requestScrollToBottom()
}
