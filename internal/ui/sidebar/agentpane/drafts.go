// Adapted from Alma desktop-native/internal/app/{ux2_drafts,w4_edit}.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package agentpane

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
)

type composerDraft struct {
	text, edit string
	images     []harness.ImageAttachment
	files      []composerFileAttachment
	before     *composerDraft
}
type draftWriter struct {
	mu         sync.Mutex
	timer      *time.Timer
	generation uint64
}

func (a *Workspace) captureDraft() composerDraft {
	return composerDraft{text: a.draft.Peek(), edit: a.editingMsgID.Peek(), images: slices.Clone(a.attachments.Peek()), files: slices.Clone(a.attachedFiles.Peek()), before: a.beforeEdit}
}
func (a *Workspace) restoreDraft(d composerDraft) {
	a.beforeEdit = d.before
	a.editingMsgID.Set(d.edit)
	a.draft.Set(d.text)
	a.attachments.Set(d.images)
	a.attachedFiles.Set(d.files)
	a.mentionOpen.Set(false)
	a.plusMenuOpen.Set(false)
}
func (a *Workspace) persistDraft(now bool) {
	svc, id := a.service(), a.activeThreadID.Peek()
	if svc == nil || id == "" {
		return
	}
	text := a.draft.Peek()
	if a.beforeEdit != nil {
		text = a.beforeEdit.text
	}
	w := &a.writer
	w.mu.Lock()
	defer w.mu.Unlock()
	w.generation++
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	if now {
		_ = svc.Store.SaveDraft(context.Background(), id, text)
		return
	}
	gen := w.generation
	w.timer = time.AfterFunc(300*time.Millisecond, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.generation == gen {
			_ = svc.Store.SaveDraft(context.Background(), id, text)
		}
	})
}
func (a *Workspace) bindDraft(id string) {
	old := a.activeThreadID.Peek()
	if old == id {
		return
	}
	if a.drafts == nil {
		a.drafts = make(map[string]composerDraft)
	}
	if old != "" {
		a.drafts[old] = a.captureDraft()
		a.persistDraft(true)
	}
	d, ok := a.drafts[id]
	if svc := a.service(); svc != nil && !ok && id != "" {
		d.text = svc.Store.LoadDraft(context.Background(), id)
	}
	delete(a.drafts, id)
	a.activeThreadID.Set(id)
	a.restoreDraft(d)
	a.clearComposerError()
}
func messageFiles(m harness.Message) []composerFileAttachment {
	var out []composerFileAttachment
	for _, p := range m.Parts {
		if p.Type == harness.PartFile && p.FilePath != "" {
			out = append(out, composerFileAttachment{Name: p.Text, Path: p.FilePath})
		}
	}
	return out
}

func saveComposerImage(svc *agent.Service, tid, name string, data []byte) (harness.ImageAttachment, error) {
	var att harness.ImageAttachment
	parts, err := prepareImage(data)
	if err != nil {
		return att, err
	}
	for i, part := range parts {
		file := name
		if len(parts) > 1 {
			file = d1SliceName(name, i, len(parts), part.MediaType)
		}
		img, err := svc.SaveImageAttachment(context.Background(), tid, file, part.Data)
		if err != nil {
			return att, err
		}
		if i == 0 {
			att = img
			att.Name = name
		}
		if len(parts) > 1 {
			att.SliceIDs = append(att.SliceIDs, img.ID)
		}
	}
	return att, nil
}

// Finish compression at the original pending slot, even if the user changed
// threads, started an edit, or removed the attachment while it was decoding.
func (a *Workspace) finishImage(tid, id string, att harness.ImageAttachment, err error) {
	active := tid == a.activeThreadID.Peek()
	draft := a.drafts[tid]
	if active {
		draft = a.captureDraft()
	}
	for d := &draft; d != nil; d = d.before {
		i := slices.IndexFunc(d.images, func(x harness.ImageAttachment) bool { return x.ID == id })
		if i < 0 {
			continue
		}
		if err == nil {
			d.images[i] = att
		} else {
			d.images = slices.Delete(d.images, i, i+1)
			if active {
				a.setComposerError(err.Error(), false)
			}
		}
		if active {
			a.attachments.Set(draft.images)
		} else {
			a.drafts[tid] = draft
		}
		return
	}
}
