package app

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/agentpane"
)

func TestPlayerAgentCapsule(t *testing.T) {
	a := v2App(t, t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeAgentModelStep(w, 0, "", "", "I’ll help look for subtitles.")
	}))
	t.Cleanup(server.Close)
	svc, err := a.EnsureAgent()
	checkPluginE2E(t, err)
	checkPluginE2E(t, svc.SaveProvider(t.Context(), harness.ProviderConfig{
		ID: "local", Kind: harness.ProviderBYOK, PresetID: "openai", ModelID: "gpt-4.1", BaseURL: server.URL, Enabled: true,
	}, "test-token"))
	core := a.Players.NewPlayerCore()
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.CurrentURL = "/movies/night.mp4"
		s.Title = "Night"
		s.Duration = 120
	})
	mainChat, err := svc.CreateThread(t.Context(), agentpane.HomeChatScope, "Weekend picks", harness.ThreadOrigin{Page: "movies"})
	if err != nil {
		t.Fatal(err)
	}
	var subtitleTarget *player.Core
	a.Actions.LoadExternalSubDialog = func(target *player.Core) { subtitleTarget = target }
	a.Actions.ShowOnlineSubChooser = a.showOnlineSubtitleChooser
	var openedMediaKey string
	a.Actions.OpenAgentOrigin = func(_ harness.ThreadOrigin, key string) error {
		openedMediaKey = key
		return nil
	}
	session := a.session(core)
	tt := ui.NewTester(session.Main.View, 1080, 720)
	t.Cleanup(tt.Close)
	tt.Frame()

	label := i18n.T("settings.ai.title")
	if _, ok := tt.Find(i18n.T("sidebar.switchSource")); ok {
		t.Fatal("an ordinary local video should not show the source selector")
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(700 * time.Millisecond)
	}
	session.Sidebar.Show(beeui.SidebarPlaylist)
	tt.Advance(700 * time.Millisecond)
	if _, ok := tt.Find(i18n.T("sidebar.agent.skillSwitcher")); !ok {
		t.Fatal("the docked sidebar lost its tab switcher")
	}
	for _, retired := range []string{"sidebar.agent.newChat", "sidebar.agent.history"} {
		if _, ok := tt.Find(i18n.T(retired)); ok {
			t.Fatalf("the docked sidebar still shows %s", i18n.T(retired))
		}
	}
	session.Sidebar.OpenAgentSkill("generate-faq")
	tt.Advance(700 * time.Millisecond)
	workspace := session.Sidebar.Agent()
	dockedTab := workspace.ActiveTabKey()
	if dockedTab != "agent:skill:generate-faq" || !session.Sidebar.IsShowing(beeui.SidebarAgent) {
		t.Fatal("expected the FAQ tab to be selected in the docked sidebar")
	}
	session.Sidebar.HideAll()
	tt.Advance(700 * time.Millisecond)
	click(label)
	if dialog, ok := tt.AccessNamed(label); !ok || dialog.Role != ui.RoleDialog || session.Sidebar.IsShowing(beeui.SidebarAgent) {
		t.Fatal("capsule did not open the shared floating Agent window over playback")
	}
	if _, ok := tt.Find("Agent Starter Prompts"); !ok || !tt.HasText("Chat about Night?") {
		t.Fatalf("the empty player chat did not show video guidance: %v", tt.Texts())
	}
	if _, ok := tt.Find(i18n.T("sidebar.agent.starter.playerScene")); !ok {
		t.Fatal("the empty player chat is missing its scene prompt")
	}
	if !tt.HasText(i18n.T("sidebar.agent.videoSubtitles.unavailable")) {
		t.Fatalf("empty player chat did not show the missing subtitle notice: %v", tt.Texts())
	}
	notice, hasNotice := tt.Find("Agent Video Subtitle Status")
	prompts, hasPrompts := tt.Find("Agent Starter Prompts")
	heading, hasHeading := tt.Find("Chat about Night?")
	centerOffset := notice.Center().X - prompts.Center().X
	if !hasNotice || !hasPrompts || !hasHeading || notice.Y < heading.Y+heading.H ||
		notice.Y+notice.H > prompts.Y || centerOffset < -1 || centerOffset > 1 {
		t.Fatalf("subtitle notice is outside the centered chat guidance: heading=%+v notice=%+v prompts=%+v", heading, notice, prompts)
	}
	guidance, hasGuidance := tt.Find(i18n.T("sidebar.agent.videoSubtitles.searchGuidance"))
	if !hasGuidance || guidance.Y+guidance.H > notice.Y || notice.H > 34 {
		t.Fatalf("expected a single-row subtitle capsule below the explanation: guidance=%+v notice=%+v", guidance, notice)
	}
	tt.Resize(400, 640)
	tt.Advance(400 * time.Millisecond)
	findLabel := i18n.T("sidebar.agent.videoSubtitles.find")
	find, hasFind := tt.Find(findLabel)
	load, hasLoad := tt.Find(i18n.T("sidebar.agent.loadSubtitle"))
	empty, hasEmpty := tt.Find("Agent Chat Empty State")
	if !hasFind || !hasLoad || !hasEmpty || find.Y > load.Y ||
		find.X < empty.X || load.X < empty.X || find.X+find.W > empty.X+empty.W || load.X+load.W > empty.X+empty.W {
		t.Fatalf("subtitle actions overflowed the narrow empty state: empty=%+v find=%+v load=%+v", empty, find, load)
	}
	click(i18n.T("sidebar.agent.loadSubtitle"))
	if subtitleTarget != core {
		t.Fatal("load subtitle did not target the video in this player")
	}
	tt.Resize(1080, 720)
	tt.Advance(400 * time.Millisecond)
	core.Info.Update(func(s *player.Snapshot) {
		s.SubTracks = []model.Track{{ID: 1, Type: model.TrackSub, Codec: "hdmv_pgs_subtitle"}}
	})
	tt.Frame()
	if !tt.HasText(i18n.T("sidebar.agent.videoSubtitles.bitmapOnly")) {
		t.Fatal("the player did not distinguish image subtitles from readable subtitles")
	}
	click(findLabel)
	key := agent.MediaKeyForSnapshot(core.Info.Snapshot())
	threads, err := svc.ListThreads(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	findSent := false
	for _, thread := range threads {
		chat, err := svc.GetThread(t.Context(), thread.ID)
		if err != nil {
			t.Fatal(err)
		}
		findSent = findSent || slices.ContainsFunc(chat.Messages, func(m harness.Message) bool {
			return m.Role == "user" && m.Text == i18n.T("sidebar.agent.videoSubtitles.findPrompt")
		})
	}
	if !findSent {
		t.Fatal("find subtitles did not send a search request in the current video's conversation")
	}
	click(i18n.T("sidebar.agent.startChat"))
	core.Info.Update(func(s *player.Snapshot) {
		s.SubTracks = append(s.SubTracks, model.Track{ID: 2, Type: model.TrackSub, Codec: "subrip"})
	})
	tt.Frame()
	if !tt.HasText(i18n.T("sidebar.agent.videoSubtitles.available")) || tt.HasText(i18n.T("sidebar.agent.loadSubtitle")) ||
		tt.HasText(i18n.T("sidebar.agent.videoSubtitles.searchGuidance")) || tt.HasText(findLabel) {
		t.Fatal("adding a text subtitle did not update the availability notice")
	}
	saved, err := svc.CreateThread(t.Context(), agent.MediaKeyForSnapshot(core.Info.Snapshot()), "Scene notes")
	if err != nil {
		t.Fatal(err)
	}
	click(i18n.T("sidebar.agent.history"))
	for _, source := range []string{"Movies", "Night"} {
		if !tt.HasText(source + " · ") {
			t.Fatalf("shared history is missing the %s source label", source)
		}
	}
	click("Open history " + mainChat.Title)
	if session.Sidebar.Agent().ChatTitle() != mainChat.Title {
		t.Fatal("player history did not open a main-window conversation")
	}
	if _, ok := tt.Find("Agent Video Subtitle Status"); ok {
		t.Fatal("subtitle status followed the user into an unrelated conversation")
	}
	click(i18n.T("sidebar.agent.history"))
	click("Open history " + saved.Title)
	if session.Sidebar.Agent().ChatTitle() != saved.Title {
		t.Fatal("floating history did not reopen the saved conversation")
	}
	click(i18n.T("sidebar.agent.startChat"))
	if session.Sidebar.Agent().ChatTitle() != i18n.T("sidebar.agent.newChat") {
		t.Fatal("the floating Agent window did not start a new conversation")
	}
	if err := tt.Focus(i18n.T("sidebar.agent.composerLabel")); err != nil {
		t.Fatalf("the Agent composer is unavailable: %v", err)
	}
	tt.Type("Explain this scene")
	tt.Frame()
	if !tt.HasText("Explain this scene") {
		t.Fatal("the Agent composer did not accept text")
	}
	click(i18n.T("window.minimize"))
	if session.Sidebar.FloatingAgent().IsOpen() {
		t.Fatal("the floating Agent window stayed open after minimize")
	}
	session.Sidebar.Show(beeui.SidebarAgent)
	tt.Advance(700 * time.Millisecond)
	if workspace.ActiveTabKey() != dockedTab || !session.Sidebar.IsShowing(beeui.SidebarAgent) {
		t.Fatal("opening chats in the floating window changed the selected docked tab")
	}
	for _, tab := range workspace.Tabs(true) {
		if tab.Close != nil {
			t.Fatalf("the floating window added %q to the docked tabs", tab.Label)
		}
	}
	click(label)
	if !tt.HasText("Explain this scene") {
		t.Fatal("minimizing the floating Agent window lost the draft")
	}
	click(i18n.T("sidebar.agent.history"))
	checkPluginE2E(t, tt.RightClick("Open history "+saved.Title))
	checkPluginE2E(t, tt.ChooseMenuItem(i18n.T("sidebar.agent.history.openVideo")))
	tt.Advance(700 * time.Millisecond)
	if openedMediaKey != key {
		t.Fatalf("history opened %q, want %q", openedMediaKey, key)
	}
	if session.Sidebar.FloatingAgent().Visible() {
		t.Fatal("the floating Agent window stayed visible after opening the video")
	}
}

func TestPlayerAgentReplyTimestamps(t *testing.T) {
	t.Run("bound conversation", func(t *testing.T) { testPlayerAgentReplyTimestamps(t, false) })
	t.Run("recover saved timestamps from a conversation with no media key", func(t *testing.T) {
		testPlayerAgentReplyTimestamps(t, true)
	})
}

func testPlayerAgentReplyTimestamps(t *testing.T, legacy bool) {
	t.Helper()
	a := v2App(t, t.TempDir())
	core := a.Players.NewPlayerCore()
	const source = "/movies/timestamps.mp4"
	const duration = 220
	core.Info.Update(func(s *player.Snapshot) {
		s.CurrentURL, s.Title = source, "Timestamp playback"
		s.Duration, s.State = duration, model.StatePaused
	})
	other := a.Players.NewPlayerCore()
	other.Info.Update(func(s *player.Snapshot) {
		s.CurrentURL, s.Duration, s.Position, s.State = "/movies/other.mp4", duration, 20, model.StatePlaying
	})
	var remote *player.RemotePlayback
	var seeks []float64
	remote = core.AttachRemotePlayback(source, core.Info.Snapshot().PlaybackGeneration, player.RemoteStatus{
		Duration: duration, Position: 8, Paused: true,
	}, func(action string, seconds float64) error {
		if action != "seek" {
			t.Errorf("unexpected playback action %q", action)
		}
		seeks = append(seeks, seconds)
		remote.Update(player.RemoteStatus{Duration: duration, Position: seconds, Paused: true})
		return nil
	})
	if remote == nil {
		t.Fatal("could not attach the test playback transport")
	}
	t.Cleanup(func() { remote.Detach(false) })

	svc, err := a.EnsureAgent()
	checkPluginE2E(t, err)
	mediaKey := agent.MediaKeyForSnapshot(core.Info.Snapshot())
	if legacy {
		mediaKey = ""
	}
	chat, err := svc.CreateThread(t.Context(), mediaKey, "Scene timings",
		harness.ThreadOrigin{Page: "player", Title: "Timestamp playback"})
	checkPluginE2E(t, err)
	msg := harness.Message{ID: "scene-timings", ThreadID: chat.ID, Role: "assistant", CreatedAt: time.Now(),
		Text: "- **[1:44](beeplayer://seek?t=104)** The first scene starts here.\n- **2:17** The next scene begins.\n- **5:00** Outside the timeline."}
	if legacy {
		msg.Parts = []harness.Part{
			{Type: harness.PartToolResult, MCPServer: harness.BeePlayerMCPServerID, MCPTool: "player_list",
				Output: map[string]any{"structuredContent": map[string]any{"players": []map[string]any{
					{"title": "Timestamp playback", "duration": duration},
				}}}},
			{Type: harness.PartText, Text: msg.Text},
		}
	}
	checkPluginE2E(t, svc.Store.PutMessage(t.Context(), msg))
	checkPluginE2E(t, svc.Store.SetLeafID(t.Context(), chat.ID, msg.ID))
	session := a.session(core)
	tt := ui.NewTester(session.Main.View, 1080, 720)
	t.Cleanup(tt.Close)
	a.Players.SetActive(other)
	checkPluginE2E(t, tt.Click(i18n.T("settings.ai.title")))
	tt.Advance(700 * time.Millisecond)
	if legacy {
		checkPluginE2E(t, tt.Click(i18n.T("sidebar.agent.history")))
		tt.Advance(700 * time.Millisecond)
		checkPluginE2E(t, tt.Click("Open history "+chat.Title))
		tt.Advance(700 * time.Millisecond)
	}
	for _, item := range []struct {
		label   string
		seconds float64
	}{{"1:44", 104}, {"2:17", 137}} {
		link, ok := tt.AccessByRole(ui.RoleLink, item.label)
		if !ok || link.Bounds.W <= 0 || link.Bounds.H <= 0 {
			t.Fatalf("timestamp %q was not a visible link", item.label)
		}
		tt.MoveTo(link.Bounds.Center())
		tt.Advance(850 * time.Millisecond)
		tt.ClickAt(link.Bounds.Center())
		state := core.PlaybackSnapshot()
		if state.Position != item.seconds || state.State != model.StatePaused || other.PlaybackSnapshot().Position != 20 {
			t.Fatalf("%s did not seek only the paused video in this window: got position=%v state=%v", item.label, state.Position, state.State)
		}
	}
	outside, ok := tt.AccessByRole(ui.RoleLink, "5:00")
	if !ok || outside.Bounds.W <= 0 || outside.Bounds.H <= 0 {
		t.Fatal("expected the unavailable timestamp link")
	}
	tt.ClickAt(outside.Bounds.Center())
	if !tt.HasText(i18n.T("sidebar.agent.seekUnavailable")) || core.PlaybackSnapshot().Position != 137 {
		t.Fatal("an out-of-range timestamp did not leave the video at its previous position and show an error")
	}
	if !slices.Equal(seeks, []float64{104, 137}) {
		t.Fatalf("unexpected seek requests: %v", seeks)
	}
}

func TestPlayerAgentExpandedAlignsRight(t *testing.T) {
	a := v2App(t, t.TempDir())
	core := a.Players.NewPlayerCore()
	core.Info.Update(func(s *player.Snapshot) {
		s.State, s.CurrentURL, s.Title = model.StatePaused, "/movies/alignment.mp4", "Alignment"
	})
	const width, height = 1120, 760
	tt := ui.NewTester(a.session(core).Main.View, width, height)
	t.Cleanup(tt.Close)
	click := func(key string) {
		t.Helper()
		checkPluginE2E(t, tt.Click(i18n.T(key)))
		tt.Advance(700 * time.Millisecond)
	}
	panelBounds := func() ui.Rect {
		t.Helper()
		dialog, ok := tt.AccessByRole(ui.RoleDialog, i18n.T("settings.ai.title"))
		if !ok {
			t.Fatal("missing player Agent dialog")
		}
		return dialog.Bounds
	}

	click("settings.ai.title")
	initial := panelBounds()
	handle, ok := tt.Find("Agent Window Drag Handle")
	if !ok {
		t.Fatal("missing title drag handle")
	}
	start := handle.Center()
	tt.Drag(start, ui.Point{X: start.X - 220, Y: start.Y - 48})
	moved := panelBounds()
	if moved.X >= initial.X-200 {
		t.Fatalf("could not move the floating window away from the right edge: %+v -> %+v", initial, moved)
	}

	click("window.maximize")
	expanded := panelBounds()
	if expanded.X+expanded.W != width || expanded.W != moved.W || expanded.H <= moved.H {
		t.Fatalf("expanded Agent should keep its width and meet the right edge: moved=%+v expanded=%+v", moved, expanded)
	}
	tt.Resize(950, height)
	tt.Advance(700 * time.Millisecond)
	if resized := panelBounds(); resized.X+resized.W != 950 {
		t.Fatalf("expanded Agent lost its right alignment after resizing: %+v", resized)
	}
	tt.SetInsets(0, 24, 0, 0)
	tt.Advance(700 * time.Millisecond)
	if inset := panelBounds(); inset.X+inset.W != 950-24 {
		t.Fatalf("expanded Agent did not respect the system's right safe area: %+v", inset)
	}
	tt.SetInsets(0, 0, 0, 0)
	tt.Resize(width, height)
	tt.Advance(700 * time.Millisecond)
	click("window.restore")
	if restored := panelBounds(); restored != moved {
		t.Fatalf("restoring the Agent lost its floating frame: moved=%+v restored=%+v", moved, restored)
	}
}
