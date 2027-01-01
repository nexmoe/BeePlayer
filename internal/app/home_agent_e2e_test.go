// Surface: Home and its floating Agent window in the headless MyGo application.
package app

import (
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func homeAgentView(t *testing.T, a *Application, width, height float32) *ui.Tester {
	t.Helper()
	a.WelcomeWindow = a.newWelcomeWindow("test")
	tt := ui.NewTester(a.WelcomeWindow.View(), width, height)
	t.Cleanup(func() { tt.SetLocale(""); tt.Close() })
	tt.SetLocale("en")
	tt.Advance(time.Second)
	return tt
}

func homeAgentClick(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Advance(700 * time.Millisecond)
}

func homeAgentBounds(t *testing.T, tt *ui.Tester) ui.Rect {
	t.Helper()
	info, ok := tt.AccessNamed("AI Assistant")
	if !ok || info.Role != ui.RoleDialog {
		t.Fatalf("missing assistant window: %+v", info)
	}
	return info.Bounds
}

func TestHomeAgentResize(t *testing.T) {
	t.Run("user resizes the assistant from each edge and corner without moving the opposite edge", func(t *testing.T) {
		// Given a floating assistant with space on all sides and a draft.
		a := v2App(t, t.TempDir())
		configuredHomeAgent(t, a)
		tt := homeAgentView(t, a, 1280, 850)
		homeAgentClick(t, tt, "AI Assistant")
		if err := tt.Focus("Message Agent"); err != nil {
			t.Fatal(err)
		}
		tt.Type("Find a comedy")
		tt.Frame()
		handle, ok := tt.Find("Agent Window Drag Handle")
		if !ok {
			t.Fatal("missing title drag handle")
		}
		from := handle.Center()
		tt.Drag(from, ui.Point{X: from.X - 310, Y: from.Y - 140})
		tt.Advance(700 * time.Millisecond)

		// When the user pulls each border and corner outwards.
		for _, edge := range []ui.Point{{X: -1}, {X: 1}, {Y: -1}, {Y: 1}, {X: -1, Y: -1}, {X: 1, Y: -1}, {X: -1, Y: 1}, {X: 1, Y: 1}} {
			before := homeAgentBounds(t, tt)
			padding := float32(3)
			if edge.X != 0 && edge.Y != 0 {
				padding = 9
			}
			start := ui.Point{X: before.Center().X + edge.X*(before.W/2-padding), Y: before.Center().Y + edge.Y*(before.H/2-padding)}
			end := ui.Point{X: start.X + edge.X*28, Y: start.Y + edge.Y*20}
			tt.PressButton(start, 0, 1)
			tt.MoveTo(end)
			tt.Frame()
			want := before
			want.X += min(0, end.X-start.X)
			want.Y += min(0, end.Y-start.Y)
			want.W += 28 * edge.X * edge.X
			want.H += 20 * edge.Y * edge.Y
			if got := homeAgentBounds(t, tt); got != want {
				t.Fatalf("dragging %+v should resize live: got %+v, want %+v", edge, got, want)
			}
			tt.ReleaseButton(end, 0)
			tt.Advance(700 * time.Millisecond)
			if got := homeAgentBounds(t, tt); got != want {
				t.Fatalf("window jumped on release: %+v, want %+v", got, want)
			}
		}
		// Then restoring after minimize and maximize keeps the resized window and draft.
		custom := homeAgentBounds(t, tt)
		for _, action := range []string{"Minimize", "Maximize"} {
			homeAgentClick(t, tt, action)
			homeAgentClick(t, tt, "Restore")
			if got := homeAgentBounds(t, tt); got != custom {
				t.Fatalf("%s changed the saved frame: %+v -> %+v", action, custom, got)
			}
		}
		if input, ok := tt.AccessNamed("Message Agent"); !ok || input.Value != "Find a comedy" {
			t.Fatalf("lost draft while resizing: %+v", input)
		}
	})

	t.Run("user can shrink the window by touch and still reach the composer when the keyboard appears", func(t *testing.T) {
		// Given the assistant at its default bottom-right position on a phone.
		a := v2App(t, t.TempDir())
		configuredHomeAgent(t, a)
		tt := homeAgentView(t, a, 390, 844)
		tt.SetInsets(47, 0, 34, 0)
		homeAgentClick(t, tt, "AI Assistant")
		initial := homeAgentBounds(t, tt)
		// When the user pulls the top-left corner almost to the bottom right.
		from := ui.Point{X: initial.X + 10, Y: initial.Y + 10}
		to := ui.Point{X: initial.X + initial.W - 20, Y: initial.Y + initial.H - 20}
		tt.FingerDown(from)
		tt.FingerMove(to)
		tt.FingerUp(to)
		tt.Advance(700 * time.Millisecond)
		// Then it stops at a usable size, stays anchored, and adapts to the keyboard.
		small := homeAgentBounds(t, tt)
		if small.W < 300 || small.H < 260 || small.W >= initial.W || small.H >= initial.H ||
			small.X+small.W != initial.X+initial.W || small.Y+small.H != initial.Y+initial.H {
			t.Fatalf("unexpected minimum frame: %+v -> %+v", initial, small)
		}
		tt.SetInsets(47, 0, 340, 0)
		tt.Advance(700 * time.Millisecond)
		if input, ok := tt.AccessNamed("Message Agent"); !ok || input.Bounds.W < 80 || input.Bounds.Y+input.Bounds.H > 504 {
			t.Fatalf("keyboard covered the input: %+v", input)
		}
		tt.SetInsets(47, 0, 34, 0)
		tt.Advance(700 * time.Millisecond)
		if got := homeAgentBounds(t, tt); got != small {
			t.Fatalf("keyboard changed the chosen size: %+v -> %+v", small, got)
		}
	})
}

func TestHomeAgent(t *testing.T) {
	t.Run("user moves and enlarges the floating assistant without losing the conversation or draft", func(t *testing.T) {
		// Given a conversation opened over the lower right of Home.
		a := v2App(t, t.TempDir())
		_, msg := seedHomeConversation(t, configuredHomeAgent(t, a))
		tt := homeAgentView(t, a, 1080, 720)
		homeAgentClick(t, tt, "AI Assistant")
		small := homeAgentBounds(t, tt)
		if small.X < 540 || small.Y < 80 || small.X+small.W > 1070 || small.Y+small.H > 710 {
			t.Fatalf("expected a floating window clear of the edges, got %+v", small)
		}
		if err := tt.Focus("Message Agent"); err != nil {
			t.Fatal(err)
		}
		tt.Type("Under 90 minutes")
		tt.Frame()
		// When the user drags the title, maximizes the window, and restores it.
		handle, ok := tt.Find("Agent Window Drag Handle")
		if !ok || handle.W < 32 {
			t.Fatalf("no room to drag the window: %+v", handle)
		}
		start := handle.Center()
		tt.Drag(start, ui.Point{X: start.X - 220, Y: start.Y - 90})
		tt.Advance(700 * time.Millisecond)
		moved := homeAgentBounds(t, tt)
		if moved.X > small.X-200 || moved.Y > small.Y-70 || moved.W != small.W || moved.H != small.H {
			t.Fatalf("dragging did not move the window: %+v -> %+v", small, moved)
		}
		homeAgentClick(t, tt, "Minimize")
		if _, ok := tt.Find("Message Agent"); ok || !tt.HasText("Weekend plans") {
			t.Fatal("expected just the minimized conversation title")
		}
		homeAgentClick(t, tt, "Restore")
		if homeAgentBounds(t, tt) != moved {
			t.Fatal("minimizing lost the window position")
		}
		homeAgentClick(t, tt, "Maximize")
		large := homeAgentBounds(t, tt)
		if large.X != moved.X || large.W != moved.W || large.H <= moved.H || large.Y >= moved.Y || large.X < 0 || large.X+large.W > 1080 || large.Y < 0 || large.Y+large.H > 720 {
			t.Fatalf("Y-axis enlarge should keep X/width and expand vertically within Home: moved=%+v large=%+v", moved, large)
		}
		homeAgentClick(t, tt, "Restore")
		// Then the same conversation and draft remain in the moved window.
		if restored := homeAgentBounds(t, tt); restored != moved {
			t.Fatalf("restore lost the window position: %+v -> %+v", moved, restored)
		}
		if input, ok := tt.AccessNamed("Message Agent"); !ok || input.Value != "Under 90 minutes" || !tt.HasText(msg.Text) {
			t.Fatalf("conversation or draft disappeared: %v, %v", input.Value, tt.Texts())
		}
		homeAgentClick(t, tt, "Maximize")
		tt.KeyPress(0, ui.KeyEscape)
		tt.Advance(700 * time.Millisecond)
		if restored := homeAgentBounds(t, tt); restored != moved {
			t.Fatalf("Escape should restore the floating window, got %+v", restored)
		}
		homeAgentClick(t, tt, "Library")
		if _, ok := tt.Find("Agent Workspace Pane"); ok || a.WelcomeWindow.CurrentNav() != welcome.NavAllMedia {
			t.Fatal("the floating window blocked navigation on Home")
		}
	})

	t.Run("user opens history from the title and starts a conversation with the adjacent plus", func(t *testing.T) {
		// Given a saved chat in a compact Home window.
		a := v2App(t, t.TempDir())
		svc := configuredHomeAgent(t, a)
		chat, msg := seedHomeConversation(t, svc)
		tt := homeAgentView(t, a, 1080, 720)
		homeAgentClick(t, tt, "AI Assistant")
		// When a new chat is opened, its title is a history dropdown followed by +.
		homeAgentClick(t, tt, "Start a new chat")
		title, hasTitle := tt.Find("History")
		plus, hasPlus := tt.Find("Start a new chat")
		expand, hasExpand := tt.Find("Maximize")
		if !hasTitle || !hasPlus || !hasExpand || plus.X < title.X+title.W-1 || plus.X > title.X+title.W+8 || plus.X+plus.W+32 > expand.X || tt.HasText(msg.Text) {
			t.Fatalf("unexpected chat toolbar: title %+v, new %+v, expand %+v", title, plus, expand)
		}
		homeAgentClick(t, tt, "New chat")
		menu, ok := tt.Find("Agent Chat History")
		panel := homeAgentBounds(t, tt)
		if !ok || !tt.HasText("Chat history") || menu.Y < title.Y+title.H || menu.Y > title.Y+title.H+10 || menu.X < panel.X+12 || menu.X+menu.W > panel.X+panel.W-12 || menu.H > 240 {
			t.Fatalf("expected the history menu below the title and inset within the assistant: panel=%+v title=%+v menu=%+v", panel, title, menu)
		}
		// Then choosing the saved conversation restores it in the same window.
		homeAgentClick(t, tt, "Open history "+chat.Title)
		if _, ok := tt.Find("Agent Chat History"); ok || !tt.HasText(msg.Text) || !tt.HasText(chat.Title) {
			t.Fatalf("failed to return to the saved conversation: %v", tt.Texts())
		}
		homeAgentClick(t, tt, chat.Title)
		checkPluginE2E(t, tt.RightClick("Open history "+chat.Title))
		checkPluginE2E(t, tt.ChooseMenuItem("Rename"))
		if _, ok := tt.Find("Rename thread input"); !ok {
			t.Fatal("history actions did not open a rename dialog")
		}
		homeAgentClick(t, tt, "Cancel")
		if _, ok := tt.Find("Message Agent"); !ok || !tt.HasText(msg.Text) {
			t.Fatal("canceling a rename closed the window")
		}
	})

	t.Run("user sees neutral chat surfaces and a native Liquid Glass assistant capsule", func(t *testing.T) {
		// Given a Home conversation with a message in it.
		a := v2App(t, t.TempDir())
		seedHomeConversation(t, configuredHomeAgent(t, a))
		tt := homeAgentView(t, a, 1080, 720)
		// When opening the assistant and the model selector.
		button := homeSurfaceColor(t, tt, "AI Assistant")
		homeAgentClick(t, tt, "AI Assistant")
		panel := homeSurfaceColor(t, tt, "Agent Workspace Pane")
		bubble := homeSurfaceColor(t, tt, "Agent User Bubble")
		composer := homeSurfaceColor(t, tt, "Agent Composer Capsule")
		homeAgentClick(t, tt, "Agent Model Selector")
		menu := homeSurfaceColor(t, tt, "Agent Model Select Popover")
		// Then both the Liquid Glass capsule and chat surfaces stay neutral.
		if max(button.R, button.G, button.B)-min(button.R, button.G, button.B) > 4 {
			t.Errorf("expected a neutral Liquid Glass capsule, got %v", button)
		}
		for name, c := range map[string]color.RGBA{"panel": panel, "message": bubble, "composer": composer, "menu": menu} {
			if max(c.R, c.G, c.B)-min(c.R, c.G, c.B) > 1 {
				t.Errorf("%s has a color cast: %v", name, c)
			}
		}
		if panel.R >= min(bubble.R, composer.R, menu.R) {
			t.Errorf("raised surfaces blend into the background: %v %v %v %v", panel, bubble, composer, menu)
		}
	})

	t.Run("user opens the assistant on Home and can recover from unavailable storage", func(t *testing.T) {
		// Given Home opened without a player or a writable Agent data directory.
		dir := t.TempDir()
		a := v2App(t, dir)
		path := filepath.Join(dir, "agent")
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		tt := homeAgentView(t, a, 1080, 720)
		if a.Agent() != nil {
			t.Fatal("browsing Home opened Agent storage")
		}
		// When the user clicks the floating button, an error must be dismissible.
		btn, ok := tt.Find("AI Assistant")
		if !ok || btn.X+btn.W < 1000 || btn.Y < 560 || btn.W < 44 || btn.H < 44 {
			t.Fatalf("missing bottom-right assistant button: %+v", btn)
		}
		homeAgentClick(t, tt, "AI Assistant")
		if !tt.HasText("Agent unavailable") {
			t.Fatalf("missing storage error: %v", tt.Texts())
		}
		tt.ClickAt(ui.Point{X: 200, Y: 400})
		tt.Advance(700 * time.Millisecond)
		if _, ok := tt.Find("Agent Workspace Pane"); ok {
			t.Fatal("clicking outside did not dismiss the chat window")
		}
		// Then reopening after storage is restored starts a usable chat without a video.
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		homeAgentClick(t, tt, "AI Assistant")
		pane, ok := tt.Find("Agent Workspace Pane")
		if !ok || pane.X < 540 || pane.W < 320 || pane.X+pane.W > 1080 || a.Agent() == nil || tt.HasText("Agent unavailable") {
			t.Fatalf("expected a working chat window on the right: %+v, %v", pane, tt.Texts())
		}
		tt.KeyPress(0, ui.KeyEscape)
		tt.Advance(700 * time.Millisecond)
		if _, ok := tt.Find("Agent Workspace Pane"); ok {
			t.Fatal("Escape left the chat window open")
		}
		a.WelcomeWindow.SelectNav(welcome.NavAllMedia)
		tt.Advance(700 * time.Millisecond)
		if _, ok := tt.Find("AI Assistant"); !ok {
			t.Fatal("the assistant is missing from the library")
		}
	})

	t.Run("user can resume a draft on a phone and browse shared chat history", func(t *testing.T) {
		// Given a configured assistant and a conversation about a video.
		a := v2App(t, t.TempDir())
		svc := configuredHomeAgent(t, a)
		if _, err := svc.CreateThread(t.Context(), "/movies/film.mp4", "Film notes"); err != nil {
			t.Fatal(err)
		}
		tt := homeAgentView(t, a, 360, 760)
		btn, ok := tt.Find("AI Assistant")
		nav, hasNav := tt.Find("Welcome Bottom Nav")
		if !ok || !hasNav || btn.Y+btn.H > nav.Y {
			t.Fatalf("assistant button should clear bottom navigation: %+v, %+v", btn, nav)
		}
		// When the user opens chat, enters a draft and reopens it.
		homeAgentClick(t, tt, "AI Assistant")
		input, ok := tt.AccessNamed("Message Agent")
		if !ok || input.Bounds.W < 100 || input.Bounds.X+input.Bounds.W > 360 || input.Bounds.Y+input.Bounds.H > 760 {
			t.Fatalf("composer does not fit: %+v", input)
		}
		if err := tt.Focus("Message Agent"); err != nil {
			t.Fatal(err)
		}
		tt.SetInsets(43, 0, 300, 0)
		tt.Advance(700 * time.Millisecond)
		if input, ok := tt.AccessNamed("Message Agent"); !ok || input.Bounds.H < 20 || input.Bounds.Y+input.Bounds.H > 460 {
			t.Fatalf("keyboard covered composer: %+v", input)
		}
		tt.Type("What should I watch next?")
		tt.Frame()
		tt.SetInsets(43, 0, 34, 0)
		tt.Advance(700 * time.Millisecond)
		homeAgentClick(t, tt, "Close")
		homeAgentClick(t, tt, "AI Assistant")
		// The draft survives and history lists conversations from both windows.
		if input, ok := tt.AccessNamed("Message Agent"); !ok || input.Value != "What should I watch next?" {
			t.Fatalf("lost draft: %+v", input)
		}
		homeAgentClick(t, tt, "History")
		if _, ok := tt.Find("Agent Chat History"); !ok || !tt.HasText("Film notes") || !tt.HasText("New chat") ||
			!tt.HasText("film.mp4 · ") || !tt.HasText("Home · ") {
			t.Fatalf("unexpected Home history: %v", tt.Texts())
		}
		tt.KeyPress(0, ui.KeyEscape)
		tt.Advance(700 * time.Millisecond)
		if _, ok := tt.Find("Agent Chat History"); ok {
			t.Fatal("Escape did not close chat history")
		}
		if _, ok := tt.Find("Message Agent"); !ok {
			t.Fatal("closing history also dismissed the assistant")
		}
		chats, err := svc.Store.ListHistory(t.Context())
		if err != nil || len(chats) != 2 || !chats[0].FreeChat || chats[0].MediaKey == chats[1].MediaKey {
			t.Fatalf("reopening should reuse one independent chat: %v, %v", chats, err)
		}
		homeAgentClick(t, tt, "History")
		homeAgentClick(t, tt, "Open history Film notes")
		if !tt.HasText("Film notes") {
			t.Fatal("main-window history did not open the video conversation")
		}
		a.WelcomeWindow.SelectNav(welcome.NavFavorites)
		tt.Advance(700 * time.Millisecond)
		homeAgentClick(t, tt, "Start a new chat")
		if chats, err = svc.Store.ListHistory(t.Context()); err != nil || len(chats) != 3 || chats[0].MediaKey != chats[1].MediaKey {
			t.Fatalf("new chat did not join Home history: %v, %v", chats, err)
		}
		if chats[0].Origin.Page != "favorites" {
			t.Fatalf("new chat did not record the Favorites page: %+v", chats[0].Origin)
		}
		if !a.WelcomeWindow.NavigateBack() {
			t.Fatal("system Back did not dismiss the assistant")
		}
		tt.Advance(700 * time.Millisecond)
		if _, ok := tt.Find("Welcome Bottom Nav"); !ok || a.WelcomeWindow.HasModalOverlay() {
			t.Fatal("system Back did not return to Home")
		}
		checkPluginE2E(t, svc.RenameThread(t.Context(), chats[0].ID, "Saved from Favorites"))
		a.WelcomeWindow.SelectNav(welcome.NavHome)
		tt.Advance(700 * time.Millisecond)
		homeAgentClick(t, tt, "AI Assistant")
		homeAgentClick(t, tt, "History")
		checkPluginE2E(t, tt.RightClick("Open history Saved from Favorites"))
		checkPluginE2E(t, tt.ChooseMenuItem("Open page"))
		tt.Advance(700 * time.Millisecond)
		if a.WelcomeWindow.CurrentNav() != welcome.NavMe || a.WelcomeWindow.HasModalOverlay() {
			t.Fatal("open page did not return to Favorites")
		}
	})

	t.Run("user reopens Home and resumes the last conversation without creating a duplicate", func(t *testing.T) {
		// Given a saved conversation from a previous window.
		a := v2App(t, t.TempDir())
		svc := configuredHomeAgent(t, a)
		chat, msg := seedHomeConversation(t, svc)

		// When the user opens the assistant from a fresh Home view.
		tt := homeAgentView(t, a, 1080, 720)
		homeAgentClick(t, tt, "AI Assistant")

		// Then the conversation and its title return, with no extra empty thread.
		if !tt.HasText(chat.Title) || !tt.HasText(msg.Text) {
			t.Fatalf("saved chat missing: %v", tt.Texts())
		}
		if history, err := svc.Store.ListHistory(t.Context()); err != nil || len(history) != 1 || history[0].ID != chat.ID {
			t.Fatalf("unexpected chat history: %v, %v", history, err)
		}
	})
}

// Use the most common painted color so text, icons and rounded corners do not
// influence the measurement of a surface.
func homeSurfaceColor(t *testing.T, tt *ui.Tester, label string) color.RGBA {
	t.Helper()
	rect, ok := tt.Find(label)
	if !ok || rect.W < 1 || rect.H < 1 {
		t.Fatalf("missing surface %s", label)
	}
	img := tt.Image()
	counts := make(map[color.RGBA]int)
	var most color.RGBA
	for y := int(rect.Y); y < int(rect.Y+rect.H); y++ {
		for x := int(rect.X); x < int(rect.X+rect.W); x++ {
			pixel := img.RGBAAt(x, y)
			counts[pixel]++
			if counts[pixel] > counts[most] {
				most = pixel
			}
		}
	}
	return most
}

func configuredHomeAgent(t *testing.T, a *Application) *agent.Service {
	t.Helper()
	svc, err := a.EnsureAgent()
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SaveProvider(t.Context(), harness.ProviderConfig{
		ID: "home", Kind: harness.ProviderBYOK, PresetID: "openai",
		Name: "OpenAI", ModelID: "gpt-4.1", Enabled: true,
	}, "test-token"); err != nil {
		t.Fatal(err)
	}
	return svc
}

func seedHomeConversation(t *testing.T, svc *agent.Service) (harness.Thread, harness.Message) {
	t.Helper()
	chat, err := svc.CreateThread(t.Context(), "beeplayer:home", "Weekend plans")
	if err != nil {
		t.Fatal(err)
	}
	msg := harness.Message{ID: "weekend", ThreadID: chat.ID, Role: "user", Text: "Suggest a short comedy", CreatedAt: time.Now()}
	if err := svc.Store.PutMessage(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	if err := svc.Store.SetLeafID(t.Context(), chat.ID, msg.ID); err != nil {
		t.Fatal(err)
	}
	return chat, msg
}

func TestHomeAgentPreferences(t *testing.T) {
	t.Run("user keeps their chosen size after dismissal and a restart on a smaller screen", func(t *testing.T) {
		// Given a custom size dragged from the top-left corner.
		dir := t.TempDir()
		var want ui.Rect
		t.Run("resize", func(t *testing.T) {
			a := v2App(t, dir)
			tt := homeAgentView(t, a, 1280, 850)
			homeAgentClick(t, tt, "AI Assistant")
			start := homeAgentBounds(t, tt)
			tt.Drag(ui.Point{X: start.X + 9, Y: start.Y + 9}, ui.Point{X: start.X - 71, Y: start.Y - 51})
			tt.Advance(time.Second)
			want = homeAgentBounds(t, tt)
			if want.W != start.W+80 || want.H != start.H+60 {
				t.Fatalf("resize: %+v -> %+v", start, want)
			}
			homeAgentClick(t, tt, "Close")
			homeAgentClick(t, tt, "AI Assistant")
			if got := homeAgentBounds(t, tt); got != want {
				t.Errorf("reopened: %+v, want %+v", got, want)
			}
		})
		// When the user opens the assistant on a smaller display, it must fit.
		t.Run("compact", func(t *testing.T) {
			a := v2App(t, dir)
			tt := homeAgentView(t, a, 390, 510)
			homeAgentClick(t, tt, "AI Assistant")
			if got := homeAgentBounds(t, tt); got.W >= 390 || got.H >= 510 {
				t.Fatal(got)
			}
		})
		// Then the chosen size returns when there's room again.
		t.Run("restore", func(t *testing.T) {
			a := v2App(t, dir)
			tt := homeAgentView(t, a, 1280, 850)
			homeAgentClick(t, tt, "AI Assistant")
			if got := homeAgentBounds(t, tt); got != want {
				t.Fatalf("restored: %+v, want %+v", got, want)
			}
		})
	})

	t.Run("user keeps a separate reasoning level per model and uses the last selection in new chats", func(t *testing.T) {
		dir := t.TempDir()
		open := func(t *testing.T) *ui.Tester {
			a := v2App(t, dir)
			svc := configuredHomeAgent(t, a)
			checkPluginE2E(t, svc.SaveProvider(t.Context(), harness.ProviderConfig{ID: "zeta", Kind: harness.ProviderBYOK, PresetID: "openai", Name: "Second", ModelID: "gpt-5", Enabled: true}, "test-token"))
			tt := homeAgentView(t, a, 1280, 850)
			homeAgentClick(t, tt, "AI Assistant")
			return tt
		}
		choose := func(t *testing.T, tt *ui.Tester, menu, option string) {
			t.Helper()
			homeAgentClick(t, tt, "Agent Model Selector")
			homeAgentClick(t, tt, menu)
			homeAgentClick(t, tt, option)
		}
		check := func(t *testing.T, tt *ui.Tester) {
			t.Helper()
			homeAgentClick(t, tt, "Agent Model Selector")
			if !tt.HasExactText("gpt-5") || !tt.HasExactText("High") {
				t.Errorf("missing saved choice: %v", tt.Texts())
			}
			tt.KeyPress(0, ui.KeyEscape)
			tt.Advance(time.Second)
		}
		// Given a user who sets high effort and tries a different model.
		t.Run("choose", func(t *testing.T) {
			tt := open(t)
			choose(t, tt, "Model", "gpt-5")
			choose(t, tt, "Reasoning effort", "Reasoning High")
			choose(t, tt, "Model", "gpt-4.1")
			choose(t, tt, "Model", "gpt-5")
			check(t, tt)
			homeAgentClick(t, tt, "New chat")
			check(t, tt)
		})
		// When the application restarts, even a fresh thread inherits the choice.
		t.Run("restart", func(t *testing.T) {
			tt := open(t)
			homeAgentClick(t, tt, "New chat")
			check(t, tt)
		})
	})
}
