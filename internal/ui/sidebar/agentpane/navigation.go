package agentpane

import (
	"context"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/agent"
)

func (a *Workspace) selectTab(key string) {
	tab := a.selectedTab()
	tab.Set(key)
	if tab == a.sidebarTabKey {
		a.markTabViewed(key)
	}
	a.host.Show()
}

// OpenOverview lazily initializes the service and opens the video overview.
func (a *Workspace) OpenOverview() {
	a.closeAllOverlays()
	a.selectTab(overviewTabKey)
	a.ensureActiveTabThread()
}

// OpenSkill also makes an unpinned skill visible in the tab strip.
func (a *Workspace) OpenSkill(name string) {
	if strings.TrimSpace(name) == "" {
		return
	}
	if name == "overview" {
		a.OpenOverview()
		return
	}
	a.closeAllOverlays()
	if !a.inChatWindow() {
		a.ensureSkillTabVisible(name)
	}
	a.selectTab(skillTabKey(name))
	a.ensureActiveTabThread()
}

// OpenChat restores an existing conversation, including skill threads from history.
func (a *Workspace) OpenChat(threadID string) {
	if strings.TrimSpace(threadID) == "" {
		return
	}
	a.closeAllOverlays()
	svc, err := a.ensureService()
	if err != nil || svc == nil {
		return
	}
	th, err := svc.GetThread(context.Background(), threadID)
	if err != nil {
		return
	}
	// Skills from another video open by thread ID to preserve the selected conversation.
	if !th.FreeChat && th.MediaKey == a.mediaKey.Peek() {
		a.OpenSkill(th.PromptID)
		return
	}
	a.showChat(svc, th.ID, th.Title)
}

func (a *Workspace) showChat(svc *agent.Service, id, title string) {
	if !a.inChatWindow() {
		a.ensureChatTabVisible(id, title)
	}
	a.selectTab(chatTabKey(id))
	a.loadThreadIntoActive(svc, id)
}

// NewChat creates a conversation in the current chat scope.
func (a *Workspace) NewChat() {
	a.newChat()
}

// NewChatWithPrompt opens a fresh conversation and sends the supplied prompt.
// If sending is unavailable, keep the prompt as a draft for the user.
func (a *Workspace) NewChatWithPrompt(text string) {
	if !a.newChat() {
		return
	}
	if !a.hasEnabledProvider() || !a.submitMessage(text, "", nil, nil) {
		a.draft.Set(text)
	}
}

func (a *Workspace) newChat() bool {
	a.closeAllOverlays()
	svc, err := a.ensureService()
	if err != nil || svc == nil {
		a.host.Show()
		return false
	}
	snapshot := a.playbackSnapshot()
	mediaKey := agent.MediaKeyForSnapshot(snapshot)
	// "New chat" is a localized placeholder, not a user-supplied name.
	th, err := svc.CreateThread(context.Background(), mediaKey, "", a.conversationOrigin(snapshot))
	if err != nil {
		return false
	}
	a.showChat(svc, th.ID, th.Title)
	return a.activeThreadID.Peek() == th.ID
}

// OpenTranslate starts translation only for an empty thread with an enabled provider.
func (a *Workspace) OpenTranslate() {
	a.OpenSkill("translate")
	if !a.hasEnabledProvider() {
		return
	}
	tid := a.activeThreadID.Peek()
	a.mu.RLock()
	th := a.threads[tid]
	empty := th == nil || len(th.Messages) == 0
	a.mu.RUnlock()
	if empty {
		a.sendPrompt("$translate")
	}
}
