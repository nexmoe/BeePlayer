package mainwin

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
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
	// 1. Desktop: rendered directly to the left of Playback Speed when >= 2 sources exist,
	// opens popover with probe details, and switches routes cleanly.
	mw, core, _, _ := newTestMainWindow(t)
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
	core.Info.Update(func(s *player.Snapshot) { s.SourceRevision++ })
	tt.Frame()

	srcRect, okSrc := tt.Find(i18n.T("sidebar.switchSource"))
	speedRect, okSpeed := tt.Find("Playback Speed")
	if !okSrc || !okSpeed {
		t.Fatalf("expected source selector and speed button in OSC, src=%v speed=%v", okSrc, okSpeed)
	}
	if !tt.HasExactText(i18n.T("playbackSource.label")) || tt.HasExactText(prov.active) {
		t.Fatalf("expected a fixed source label in the toolbar, texts=%v", tt.Texts())
	}
	if srcRect.X+srcRect.W > speedRect.X+1 {
		t.Fatalf("expected source selector immediately to the left of Playback Speed: src=%+v speed=%+v", srcRect, speedRect)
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

	// 2. Mobile: also placed to the left of Playback Speed and opens inside the unified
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
	mobCore.Info.Update(func(s *player.Snapshot) { s.SourceRevision++ })

	mobTT := ui.NewTester(mobMW.EmbeddedView(), 874, 402)
	defer mobTT.Close()
	mobTT.SetInsets(0, 59, 21, 59)
	mobTT.Frame()
	mobTT.Frame()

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
