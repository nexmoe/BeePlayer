// Surface: Agent workspace, local history and shared reply export.
package agentpane

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/internal/sidebartest"
)

func TestConversationIsolation(t *testing.T) {
	newPane := func() *Workspace {
		return New(Host{ChatScope: "demo", Active: func() bool { return true }, Post: func(f func()) bool { f(); return true }, Show: func() {}})
	}
	t.Run("user can switch away from an unsent draft without sending it to another thread", func(t *testing.T) {
		// Given two conversations with one unsent draft.
		svc := sidebartest.NewService(t, true)
		a := newPane()
		a.svc = svc
		a.NewChat()
		first := a.ThreadID()
		a.SetDraft("first")
		a.SetAttachments([]harness.ImageAttachment{{ID: "image"}})
		// When a second chat opens.
		a.NewChat()
		// Then each conversation keeps its own input.
		if a.Draft() != "" || len(a.attachments.Peek()) != 0 {
			t.Error("draft leaked")
		}
		a.SetDraft("second")
		a.OpenChat(first)
		if a.Draft() != "first" || len(a.attachments.Peek()) != 1 {
			t.Error("draft lost")
		}
	})
	t.Run("user keeps the completed answer when an older update arrives", func(t *testing.T) {
		// Given a completed reply.
		a := newPane()
		id, tip, older := "thread", "a2", "a1"
		a.cacheThread(harness.Thread{ID: id, FreeChat: true, Seq: 9, LeafID: tip, Messages: []harness.Message{
			{ID: older, Role: "assistant", Text: "done"}, {ID: tip, Role: "assistant", Text: "new branch"},
		}}, &harness.Run{MessageID: tip, Status: harness.RunCompleted}, nil)
		a.activeThreadID.Set(id)
		// When a partial answer arrives late.
		a.ApplyPatch(&harness.ThreadPatch{ThreadID: id, Seq: 8, LeafID: &older, Messages: []harness.Message{{ID: older, Role: "assistant", Text: "part"}}, Run: &harness.Run{MessageID: older, Status: harness.RunRunning}})
		// Then the chosen branch does not revert.
		if a.threads[id].LeafID != tip || a.threads[id].Messages[0].Text != "done" || a.streamActive.Peek() {
			t.Error("stale reply overwrote branch")
		}
	})
	t.Run("user cannot invoke a disabled skill from either picker", func(t *testing.T) {
		// Given a disabled FAQ skill.
		svc := sidebartest.NewService(t, true)
		a := newPane()
		a.svc = svc
		a.host.ChatScope = ""
		if err := svc.SetSkillPref(t.Context(), harness.SkillPref{SkillName: "generate-faq", Enabled: false}); err != nil {
			t.Fatal(err)
		}
		// When the user searches both lists.
		a.refreshMetadataSync(svc)
		// Then it is absent from both.
		for _, list := range [][]composerMentionOption{a.filteredMentionOptions("faq"), a.availableSkillOptions()} {
			for _, opt := range list {
				if opt.ID == "generate-faq" {
					t.Error("disabled skill offered")
				}
			}
		}
	})
	t.Run("user shares a reply without embedding local files", func(t *testing.T) {
		// Given a note attached to a question.
		a := newPane()
		path := filepath.Join(t.TempDir(), "notes.txt")
		if err := os.WriteFile(path, []byte("demo text 12"), 0600); err != nil {
			t.Fatal(err)
		}
		text := "read this\n\n[Attached file: notes.txt (" + path + ")]\n```\ndemo text 12\n```"
		th := harness.Thread{FreeChat: true, Messages: []harness.Message{{ID: "question", Role: "user", Text: text}}}
		// When sharing this reply.
		req := a.replyShareRequest(th, harness.Message{ID: "answer", ParentID: "question", Role: "assistant", Text: "OK"}, nil)
		plain := ""
		for _, span := range req.UserPrompt {
			plain += span.Text
		}
		// Then the question is preserved without the file payload or local path.
		if strings.Contains(plain, path) || strings.Contains(plain, "demo text 12") || !strings.Contains(plain, "read this") {
			t.Fatal(plain)
		}
	})
}

func TestConversationAttachments(t *testing.T) {
	// Given a long screenshot and a separate image in the same conversation.
	svc := sidebartest.NewService(t, true)
	a := New(Host{ChatScope: "demo", Active: func() bool { return true }, Post: func(f func()) bool { f(); return true }, Show: func() {}})
	a.svc = svc
	a.NewChat()
	id := a.ThreadID()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 120, 5600))); err != nil {
		t.Fatal(err)
	}
	img, err := saveComposerImage(svc, id, "example.png", b.Bytes())
	if err != nil || len(img.SliceIDs) < 2 {
		t.Fatal(err, len(img.SliceIDs))
	}
	b.Reset()
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 64, 64))); err != nil {
		t.Fatal(err)
	}
	second, err := saveComposerImage(svc, id, "normal.png", b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	// When editing the two attachments together.
	a.SetDraft("keep for tomorrow")
	a.startEditMessage(harness.Message{ID: "original", ThreadID: id, ImageIDs: append(img.SliceIDs, second.ID)})
	atts := a.attachments.Peek()
	if len(atts) != 2 || len(atts[0].SliceIDs) != len(img.SliceIDs) || atts[1].ID != second.ID {
		t.Fatalf("invalid grouping %+v", atts)
	}
	// Then removing one image keeps the other, cancelling restores the draft and reopening restores its text.
	a.SetAttachments(atts[1:])
	a.NewChat()
	a.OpenChat(id)
	if len(a.attachments.Peek()) != 1 || a.attachments.Peek()[0].ID != second.ID || a.EditingID() != "original" {
		t.Fatal("edit not restored")
	}
	a.cancelEditMessage()
	a.Close()
	if text := svc.Store.LoadDraft(t.Context(), id); text != "keep for tomorrow" {
		t.Fatal(text)
	}
}
