package mainwin

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
)

type stubPlaybackSourceProvider struct {
	choices   []player.SourceChoice
	pinned    string
	active    string
	switching bool
	switched  []string
	applied   []player.SourceChoice
	onSwitch  func(id string)
}

func (p *stubPlaybackSourceProvider) PlaybackSources() ([]player.SourceChoice, string, string, bool) {
	return p.choices, p.pinned, p.active, p.switching
}

func (p *stubPlaybackSourceProvider) ProbePlaybackSources(_ context.Context, _ uint64, report player.SourceReport, recommend func(id, label string)) bool {
	report("route-a", model.StreamSize{Bytes: 4 << 20, Resolution: "1080p"}, model.StreamNetworkSample{TTFBMillis: 42, BytesPerSecond: 12 << 20})
	report("route-b", model.StreamSize{Bytes: 5 << 20, Resolution: "4K"}, model.StreamNetworkSample{TTFBMillis: 18, BytesPerSecond: 24 << 20})
	recommend("route-b", "South CDN")
	return true
}

func (p *stubPlaybackSourceProvider) SwitchPlaybackSource(id string) error {
	p.switched = append(p.switched, id)
	p.pinned = id
	for _, ch := range p.choices {
		if ch.ID == id {
			p.active = ch.Label
		}
	}
	if p.onSwitch != nil {
		p.onSwitch(id)
	}
	return nil
}

func (p *stubPlaybackSourceProvider) SwitchRecommendedSource(_ uint64, choice player.SourceChoice) error {
	p.applied = append(p.applied, choice)
	p.active = choice.Label
	if p.onSwitch != nil {
		p.onSwitch("")
	}
	return nil
}

func (p *stubPlaybackSourceProvider) OSD(string) error { return nil }

func TestOSCPlaybackSourceSelectorDesktopAndMobile(t *testing.T) {
	assertNeighbors := func(tt *ui.Tester, layout CinemaOSCLayout) ui.Rect {
		t.Helper()
		rate, rateOK := tt.Find(i18n.T("osc.network.label"))
		source, sourceOK := tt.Find(i18n.T("sidebar.switchSource"))
		gap := source.X - (rate.X + rate.W)
		if !rateOK || !sourceOK || gap < 0 || gap > layout.RightGap+0.5 || rate.Y != source.Y || rate.W != source.W || rate.H != source.H {
			t.Fatalf("expected matching network and source buttons side by side: rate=%+v source=%+v", rate, source)
		}
		return source
	}

	// 1. Desktop: the source selector sits next to network rate and opens route details.
	mw, core, cfg, _ := newTestMainWindow(t)
	ctrl := sidebar.New(core, cfg, nil, beeui.AppActions{})
	mw.sidebars = ctrl
	t.Cleanup(ctrl.Close)
	tt := ui.NewTester(mw.View, 960, 540)
	defer tt.Close()
	tt.Frame()

	// Hidden when single/no playback sources.
	if _, ok := tt.Find(i18n.T("sidebar.switchSource")); ok {
		t.Fatal("did not expect playback source selector when fewer than 2 sources exist")
	}

	prov := &stubPlaybackSourceProvider{
		choices: []player.SourceChoice{
			{ID: "route-a", Label: "North CDN"},
			{ID: "route-b", Label: "South CDN"},
		},
		active: "North CDN",
		onSwitch: func(string) {
			core.Info.Update(func(s *player.Snapshot) { s.SourceRevision++ })
		},
	}
	mw.sourceProvider = prov
	core.Info.Update(func(s *player.Snapshot) {
		s.IsNetworkResource = true
		s.CacheSpeed = 2 * 1024 * 1024
		s.SourceRevision++
	})
	tt.Frame()

	srcRect := assertNeighbors(tt, ComputeCinemaOSCLayout(960))
	speedRect, okSpeed := tt.Find("Playback Speed")
	if !okSpeed {
		t.Fatal("expected the speed button in the OSC")
	}
	if !tt.HasExactText(i18n.T("playbackSource.label")) || tt.HasExactText(prov.active) {
		t.Fatalf("expected a fixed source label in the toolbar, texts=%v", tt.Texts())
	}
	agentLabel := i18n.T("settings.ai.title")
	agentRect, okAgent := tt.Find(agentLabel)
	gap := agentRect.X - (srcRect.X + srcRect.W)
	if !okAgent || agentRect.H <= 0 || agentRect.H > 28 || gap < 0 || gap > 8 || agentRect.X+agentRect.W > speedRect.X {
		t.Fatalf("expected the stream controls directly to the left of Agent: source=%+v agent=%+v speed=%+v", srcRect, agentRect, speedRect)
	}

	if err := tt.Click(i18n.T("sidebar.switchSource")); err != nil {
		t.Fatalf("click desktop source selector: %v", err)
	}
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	if _, okPop := tt.Find("Playback Source Popover"); !okPop {
		t.Fatal("expected Playback Source Popover open on desktop")
	}
	if !tt.HasText("North CDN") || !tt.HasText("South CDN") || !tt.HasText("18 ms") {
		t.Fatalf("expected both source routes and probe details rendered in popover, texts=%v", tt.Texts())
	}
	// Verify descending download-speed sort: South CDN (24 MiB/s) renders above North CDN (12 MiB/s).
	southRect, okSouth := tt.Find("South CDN")
	northRect, okNorth := tt.Find("North CDN")
	if !okSouth || !okNorth || southRect.Y >= northRect.Y {
		t.Fatalf("expected faster South CDN above slower North CDN, south=%+v north=%+v", southRect, northRect)
	}

	if err := tt.Click("South CDN"); err != nil {
		t.Fatalf("click South CDN route: %v", err)
	}
	tt.Frame()
	if mw.sourcePopoverOpen.Peek() {
		t.Fatal("expected source popover closed after selecting route")
	}
	if len(prov.switched) != 1 || prov.switched[0] != "route-b" {
		t.Fatalf("expected SwitchPlaybackSource(route-b), got %v", prov.switched)
	}
	if !tt.HasExactText(i18n.T("playbackSource.label")) {
		t.Fatal("source label changed after a manual switch")
	}
	tt.Resize(400, 540)
	tt.Frame()
	tt.Frame()
	compactSource := assertNeighbors(tt, ComputeCinemaOSCLayout(400))
	compactAgent, okCompact := tt.Find(agentLabel)
	if !okCompact || compactAgent.W >= agentRect.W || compactSource.X+compactSource.W > compactAgent.X {
		t.Fatalf("expected the Agent capsule to shrink and retain its position on narrow stages: source=%+v agent=%+v", compactSource, compactAgent)
	}

	// 2. Mobile: also placed next to network rate and opens inside the unified
	// right-side floating glass drawer.
	mobMW, mobCore, _ := setupMobileSheetTestPlayer(t)
	mobMW.goos = "ios"
	mobProv := &stubPlaybackSourceProvider{
		choices: []player.SourceChoice{
			{ID: "route-a", Label: "North CDN"},
			{ID: "route-b", Label: "South CDN"},
		},
		active: "North CDN",
		onSwitch: func(string) {
			mobCore.Info.Update(func(s *player.Snapshot) { s.SourceRevision++ })
		},
	}
	mobMW.sourceProvider = mobProv
	mobCore.Info.Update(func(s *player.Snapshot) {
		s.IsNetworkResource = true
		s.CacheSpeed = 2 * 1024 * 1024
		s.SourceRevision++
	})

	mobTT := ui.NewTester(mobMW.EmbeddedView(), 874, 402)
	defer mobTT.Close()
	mobTT.SetInsets(0, 59, 21, 59)
	mobTT.Frame()
	mobTT.Frame()
	assertNeighbors(mobTT, ComputeCinemaOSCLayoutForPlatform(874, false, true))

	mSrc, okMSrc := mobTT.Find(i18n.T("sidebar.switchSource"))
	mSpeed, okMSpeed := mobTT.Find("Playback Speed")
	if !okMSrc || !okMSpeed {
		t.Fatalf("expected mobile OSC source selector left of speed, src=%v speed=%v", okMSrc, okMSpeed)
	}
	if !mobTT.HasExactText(i18n.T("playbackSource.label")) || mobTT.HasExactText(mobProv.active) {
		t.Fatalf("expected a fixed mobile source label, texts=%v", mobTT.Texts())
	}
	if mSrc.X+mSrc.W > mSpeed.X+1 {
		t.Fatalf("expected mobile source selector left of Playback Speed: src=%+v speed=%+v", mSrc, mSpeed)
	}

	if err := mobTT.Click(i18n.T("sidebar.switchSource")); err != nil {
		t.Fatalf("click mobile source selector: %v", err)
	}
	mobTT.Advance(450 * time.Millisecond)
	mobTT.Frame()

	if _, okDrawer := mobTT.Find("Mobile Sheet Surface"); !okDrawer {
		t.Fatal("expected mobile right-side floating glass drawer for source selector")
	}
	if _, okPanel := mobTT.Find("Playback Source Popover"); !okPanel || !mobTT.HasText("South CDN") {
		t.Fatalf("expected shared Playback Source Popover inside mobile right drawer, texts=%v", mobTT.Texts())
	}

	if err := mobTT.Click("South CDN"); err != nil {
		t.Fatalf("click South CDN in mobile drawer: %v", err)
	}
	mobTT.Advance(450 * time.Millisecond)
	mobTT.Frame()
	if len(mobProv.switched) != 1 || mobProv.switched[0] != "route-b" {
		t.Fatalf("expected mobile SwitchPlaybackSource(route-b), got %v", mobProv.switched)
	}
	if !mobTT.HasExactText(i18n.T("playbackSource.label")) {
		t.Fatal("mobile source label changed after a manual switch")
	}

	if u := mobTT.Untracked(); len(u) > 0 {
		t.Errorf("mobile untracked reads: %v", u)
	}
	if ow := mobTT.OwnedWrites(); len(ow) > 0 {
		t.Errorf("mobile owned writes: %v", ow)
	}
}

func TestOSCApplySmartRecommendation(t *testing.T) {
	mw, core, _, _ := newTestMainWindow(t)
	tt := ui.NewTester(mw.View, 960, 540)
	defer tt.Close()
	tt.Frame()
	prov := &stubPlaybackSourceProvider{
		choices:  []player.SourceChoice{{ID: "route-a", Label: "North CDN"}, {ID: "route-b", Label: "South CDN"}},
		active:   "North CDN",
		onSwitch: func(string) { core.Info.Update(func(s *player.Snapshot) { s.SourceRevision++ }) },
	}
	mw.sourceProvider = prov
	core.Info.Update(func(s *player.Snapshot) { s.SourceRevision++ })
	open := func() {
		tt.Frame()
		if err := tt.Click(i18n.T("sidebar.switchSource")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
	open()
	label := i18n.T("playbackSource.switchNow")
	if err := tt.Click(label); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Frame()
	if len(prov.applied) != 1 || prov.applied[0] != prov.choices[1] || len(prov.switched) != 0 || mw.sourcePopoverOpen.Peek() {
		t.Fatalf("smart switch: applied=%v manual=%v", prov.applied, prov.switched)
	}
	open()
	if tt.HasText(label) {
		t.Fatal("button displayed while playing recommendation")
	}
}
