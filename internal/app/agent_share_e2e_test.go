package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/harness"
)

func TestHomeAgentShare(t *testing.T) {
	a := v2App(t, t.TempDir())
	svc := configuredHomeAgent(t, a)
	chat, user := seedHomeConversation(t, svc)
	reply := harness.Message{
		ID: "answer", ThreadID: chat.ID, ParentID: user.ID, Role: "assistant", ThinkingMs: 2500,
		Text:      "**Sherlock Jr.** (1924) runs just 45 minutes. Buster Keaton plays a projectionist who steps into a film and becomes the detective he dreams of being.",
		CreatedAt: user.CreatedAt.Add(time.Second),
	}
	if err := svc.Store.PutMessage(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	if err := svc.Store.SetLeafID(t.Context(), chat.ID, reply.ID); err != nil {
		t.Fatal(err)
	}
	tt := homeAgentView(t, a, 1080, 780)
	homeAgentClick(t, tt, "AI Assistant")
	homeAgentClick(t, tt, "Share card")
	for end := time.Now().Add(4 * time.Second); tt.HasText("Rendering preview…") && time.Now().Before(end); {
		time.Sleep(time.Millisecond * 8)
		tt.Frame()
	}
	tt.Advance(300 * time.Millisecond)
	if r, ok := tt.Find("Agent Share Image Preview"); !ok || r.W != 540 || r.X != 270 || tt.HasText("Rendering preview…") {
		t.Fatalf("missing window-centered preview %v %v", r, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	if _, ok := tt.Find("Agent Share Card Dialog"); ok || !tt.HasText(user.Text) {
		t.Fatalf("did not return to chat: %v", tt.Texts())
	}
}
