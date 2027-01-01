package agentpane

import (
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
)

// The integration suite runs in agentpane_test so it can mount the real
// sidebar. Keep deterministic streaming, editor and scroll controls test-only.
func (a *Workspace) ApplyEvent(ev harness.Event)                     { a.applyEventOnUI(ev) }
func (a *Workspace) ApplyPatch(patch *harness.ThreadPatch)           { a.applyThreadPatchOnUI(patch) }
func (a *Workspace) ThreadID() string                                { return a.activeThreadID.Peek() }
func (a *Workspace) MediaKey() string                                { return a.mediaKey.Peek() }
func (a *Workspace) Draft() string                                   { return a.draft.Peek() }
func (a *Workspace) SetDraft(text string)                            { a.draft.Set(text) }
func (a *Workspace) EditingID() string                               { return a.editingMsgID.Peek() }
func (a *Workspace) ModelRef() string                                { return a.selectedModelRef.Peek() }
func (a *Workspace) Thinking() harness.ThinkingLevel                 { return a.selectedThinking.Peek() }
func (a *Workspace) Scanning() bool                                  { return a.scanningCLIs.Peek() }
func (a *Workspace) Scroll() *ui.ScrollState                         { return a.scrollState }
func (a *Workspace) AtBottom() bool                                  { return a.stickToBottom.Peek() }
func (a *Workspace) FollowAnswer()                                   { a.requestScrollToBottom() }
func (a *Workspace) SetAttachments(images []harness.ImageAttachment) { a.attachments.Set(images) }

func (a *Workspace) OpenChatCount() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return len(a.openChats)
}

func (a *Workspace) SetSaveFile(fn func(string, []byte) (string, error)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.saveFileFn = fn
}

var CountDifferingPixelsInRect = countDifferingPixelsInRect
