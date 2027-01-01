package agentpane

import (
	"context"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/chrome"
)

const (
	overviewTabKey = "agent:overview"
	recentChatKey  = "agent:recent-chat"
)

var (
	// Status dot colors (6px indicators on Agent tabs).
	statusColorRunning = s.Hex("#F59E0B") // amber
	statusColorUnread  = s.Hex("#10B981") // emerald
	statusColorError   = s.Hex("#EF4444") // red
)

func skillTabKey(name string) string {
	return "agent:skill:" + strings.TrimSpace(name)
}

func chatTabKey(threadID string) string {
	return "agent:chat:" + strings.TrimSpace(threadID)
}

func skillDisplayLabel(name string) string {
	switch name {
	case "overview":
		return i18n.T("sidebar.agent.overview")
	case "generate-faq":
		return i18n.T("sidebar.agent.skill.generateFaq")
	case "create-mindmap":
		return i18n.T("sidebar.agent.skill.createMindmap")
	case "bullet-points":
		return i18n.T("sidebar.agent.skill.bulletPoints")
	case "extract-statistics":
		return i18n.T("sidebar.agent.skill.extractStatistics")
	case "improve-grammar":
		return i18n.T("sidebar.agent.skill.improveGrammar")
	case "paraphrase-content":
		return i18n.T("sidebar.agent.skill.paraphraseContent")
	case "translate":
		return i18n.T("sidebar.agent.skill.translate")
	case "article-rewrite":
		return i18n.T("sidebar.agent.skill.articleRewrite")
	default:
		parts := strings.Split(strings.ReplaceAll(name, "_", "-"), "-")
		for i, p := range parts {
			if len(p) > 0 {
				parts[i] = strings.ToUpper(p[:1]) + p[1:]
			}
		}
		return strings.Join(parts, " ")
	}
}

type chatTabInfo struct {
	ID    string
	Title string
}

type tabStatus struct {
	running         bool
	pendingApproval bool
	hasError        bool
	completedAt     time.Time
	viewedAt        time.Time
}

func defaultSkillTabs() []string {
	return slices.DeleteFunc(agent.DefaultSidebarSkillNames(), func(name string) bool { return name == "overview" })
}

// Take a consistent copy before resolving labels and building UI callbacks.
func (a *Workspace) visibleTabs(includeUnpinned bool) ([]string, []chatTabInfo) {
	_ = a.tabsRev.Get()
	a.mu.RLock()
	defer a.mu.RUnlock()
	chats := slices.Clone(a.openChats)
	if a.svc == nil && len(a.pinnedSkills) == 0 {
		return defaultSkillTabs(), chats
	}
	if includeUnpinned {
		return slices.Clone(a.enabledSkills), chats
	}
	names := slices.Clone(a.pinnedSkills)
	for _, name := range a.extraOpenSkills {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names, chats
}

func (a *Workspace) tabStatus(key string) (s.Color, bool) {
	_ = a.statusRev.Get()
	a.mu.RLock()
	defer a.mu.RUnlock()
	st := a.tabStatuses[key]
	if st == nil {
		return s.Color{}, false
	}
	switch {
	case st.hasError || st.pendingApproval:
		return statusColorError, true
	case st.running:
		return statusColorRunning, true
	case st.completedAt.After(st.viewedAt):
		return statusColorUnread, true
	}
	return s.Color{}, false
}

func (a *Workspace) tab(key, label string, selectTab func()) chrome.Tab {
	return chrome.Tab{
		Key: key, Label: label, Select: selectTab,
		Status: func() (s.Color, bool) { return a.tabStatus(key) },
	}
}

// OverviewTab belongs between the transcript and playlist tabs.
func (a *Workspace) OverviewTab() chrome.Tab {
	return a.tab(overviewTabKey, skillDisplayLabel("overview"), a.OpenOverview)
}

// Tabs returns skills followed by open chats. The switcher also lists
// enabled skills that have not been pinned or opened yet.
func (a *Workspace) Tabs(includeUnpinned bool) []chrome.Tab {
	skills, chats := a.visibleTabs(includeUnpinned)
	tabs := make([]chrome.Tab, 0, len(skills)+len(chats))
	for _, name := range skills {
		tabs = append(tabs, a.tab(skillTabKey(name), skillDisplayLabel(name), func() { a.OpenSkill(name) }))
	}
	for _, chat := range chats {
		title := chat.Title
		if title == "" {
			title = i18n.T("sidebar.agent.newChat")
		}
		tab := a.tab(chatTabKey(chat.ID), title, func() { a.OpenChat(chat.ID) })
		tab.Close = func() { a.closeChatTab(chat.ID) }
		tabs = append(tabs, tab)
	}
	if len(tabs) > 0 {
		tabs[0].DividerBefore = true
	}
	return tabs
}

func (a *Workspace) markTabViewed(key string) {
	a.setTabStatus(key, func(st *tabStatus) { st.viewedAt = time.Now() })
}

func (a *Workspace) setTabStatus(tabKey string, fn func(st *tabStatus)) {
	if tabKey == "" {
		return
	}
	a.mu.Lock()
	st := a.tabStatuses[tabKey]
	if st == nil {
		st = &tabStatus{}
		a.tabStatuses[tabKey] = st
	}
	fn(st)
	a.mu.Unlock()
	a.statusRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *Workspace) inChatWindow() bool {
	return a.host.ChatScope != "" || a.host.FloatingChatVisible != nil && ui.Untrack(a.host.FloatingChatVisible)
}

func (a *Workspace) selectedTab() *ui.Signal[string] {
	if a.inChatWindow() {
		return a.chatWindowTabKey
	}
	return a.sidebarTabKey
}

// Activate restores the selection for the visible Agent surface.
func (a *Workspace) Activate() {
	if tab := a.selectedTab(); tab == a.sidebarTabKey {
		a.markTabViewed(tab.Peek())
	}
	a.ensureActiveTabThread()
}

func (a *Workspace) ensureActiveTabThread() {
	svc, err := a.ensureService()
	if err != nil || svc == nil {
		return
	}
	ctx := context.Background()
	snapshot := a.playbackSnapshot()
	mediaKey := agent.MediaKeyForSnapshot(snapshot)
	key := a.selectedTab().Peek()

	switch {
	case key == recentChatKey:
		threads, err := svc.ListThreads(ctx, mediaKey)
		if err != nil {
			return
		}
		for _, thread := range threads {
			if thread.FreeChat {
				a.showChat(svc, thread.ID, thread.Title)
				return
			}
		}
		a.NewChat()
	case key == overviewTabKey:
		th, err := svc.EnsureSkillThread(ctx, mediaKey, "overview", a.conversationOrigin(snapshot))
		if err == nil {
			a.loadThreadIntoActive(svc, th.ID)
		}
	case strings.HasPrefix(key, "agent:skill:"):
		skillName := strings.TrimPrefix(key, "agent:skill:")
		th, err := svc.EnsureSkillThread(ctx, mediaKey, skillName, a.conversationOrigin(snapshot))
		if err == nil {
			a.loadThreadIntoActive(svc, th.ID)
		}
	case strings.HasPrefix(key, "agent:chat:"):
		tid := strings.TrimPrefix(key, "agent:chat:")
		a.loadThreadIntoActive(svc, tid)
	}
}

func (a *Workspace) ensureSkillTabVisible(name string) {
	a.mu.Lock()
	if slices.Contains(a.pinnedSkills, name) || slices.Contains(a.extraOpenSkills, name) {
		a.mu.Unlock()
		return
	}
	a.extraOpenSkills = append(a.extraOpenSkills, name)
	a.mu.Unlock()
	a.dispatch(func() {
		a.tabsRev.Update(func(v uint64) uint64 { return v + 1 })
	})
}

func (a *Workspace) ensureChatTabVisible(threadID, title string) {
	title = strings.TrimSpace(title)
	a.mu.Lock()
	found := false
	for i := range a.openChats {
		if a.openChats[i].ID == threadID {
			a.openChats[i].Title = title
			found = true
			break
		}
	}
	if !found {
		a.openChats = append(a.openChats, chatTabInfo{ID: threadID, Title: title})
	}
	a.mu.Unlock()
	a.tabsRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *Workspace) closeChatTab(threadID string) {
	if threadID == "" {
		return
	}
	a.mu.Lock()
	a.openChats = slices.DeleteFunc(a.openChats, func(chat chatTabInfo) bool { return chat.ID == threadID })
	a.mu.Unlock()

	if a.sidebarTabKey.Peek() == chatTabKey(threadID) {
		a.sidebarTabKey.Set(overviewTabKey)
		if !a.inChatWindow() && a.host.Active() {
			a.ensureActiveTabThread()
		}
	}
	a.tabsRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *Workspace) refreshHistory(svc *agent.Service) {
	if list, err := svc.Store.ListHistory(context.Background()); err == nil {
		if a.host.ChatScope == "" {
			snap := a.host.Snapshot().Peek()
			key := agent.MediaKeyForSnapshot(snap)
			if title := ContextText(snap.DisplayTitle(true), 120); key != "" && title != "" {
				for i := range list {
					if list[i].MediaKey == key && list[i].Origin.Title == "" {
						list[i].Origin.Page, list[i].Origin.Title = "player", title
					}
				}
			}
		}
		a.mu.Lock()
		a.historyThreads = list
		a.mu.Unlock()
		a.historyRev.Update(func(v uint64) uint64 { return v + 1 })
	}
}

func (a *Workspace) toggleChatHistory() {
	_, _ = a.ensureService()
	opening := !a.historyOpen.Peek()
	a.closeAllOverlays()
	if opening {
		if svc := a.service(); svc != nil {
			a.refreshHistory(svc)
		}
		a.historyOpen.Set(true)
	}
}

func (a *Workspace) toggleSkillMenu() {
	_, _ = a.ensureService()
	opening := !a.skillMenuOpen.Peek()
	a.closeAllOverlays()
	if opening {
		a.skillMenuOpen.Set(true)
	}
}

func (a *Workspace) openSkillMenu() {
	_, _ = a.ensureService()
	if !a.skillMenuOpen.Peek() {
		a.closeAllOverlays()
		a.skillMenuOpen.Set(true)
	}
}
