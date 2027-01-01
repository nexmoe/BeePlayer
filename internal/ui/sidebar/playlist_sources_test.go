package sidebar

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/streaminfo"
)

type sidebarRoutePlayer struct {
	choices                 []player.SourceChoice
	pinned, active, message string
	switching               bool
	fail                    bool
	switchIDs               []string
	probe                   func(context.Context, uint64, player.SourceReport, func(string, string)) bool
}

func (p *sidebarRoutePlayer) PlaybackSources() ([]player.SourceChoice, string, string, bool) {
	return p.choices, p.pinned, p.active, p.switching
}

func (p *sidebarRoutePlayer) ProbePlaybackSources(ctx context.Context, revision uint64, report player.SourceReport, recommend func(string, string)) bool {
	return p.probe != nil && p.probe(ctx, revision, report, recommend)
}

func (p *sidebarRoutePlayer) SwitchPlaybackSource(id string) error {
	p.switchIDs = append(p.switchIDs, id)
	if p.fail {
		return errors.New("route unavailable")
	}
	return nil
}

func (p *sidebarRoutePlayer) OSD(text string) error { p.message = text; return nil }

func TestPlaylistSourceSelector(t *testing.T) {
	core := &sidebarRoutePlayer{
		choices: []player.SourceChoice{{ID: "west", Label: "West"}, {ID: "east", Label: "East"}},
		active:  "West",
	}
	snap := ui.NewSignalFunc(player.Snapshot{}, nil)
	label := i18n.T("sidebar.switchSource")
	auto := streaminfo.Smart()
	tt := ui.NewTester(func() {
		query := ui.NewSignal("")
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Padding(12)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				renderPlaylistSearchInput(query, "Search", "Search", false, nil)
			})
			renderPlaylistSourceSlot(core, snap, 36, func() { ui.Text("Folder") })
		})
	}, 280, 480)
	t.Cleanup(tt.Close)
	tt.Frame()
	update := func() {
		sn := snap.Peek()
		sn.SourceRevision++
		snap.Set(sn)
		tt.Frame()
	}
	click := func(id string) {
		t.Helper()
		if err := tt.Click(id); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if !tt.HasText(auto+" · West") || tt.HasText("Folder") {
		t.Fatalf("initial selector: %v", tt.Texts())
	}
	click(label)
	if !tt.HasText(i18n.T("playbackSource.unavailable")) || !tt.HasText(i18n.T("playbackSource.noRecommendation")) || tt.HasText(streaminfo.Testing()) {
		t.Fatalf("unavailable probe stuck pending: %v", tt.Texts())
	}
	sn := snap.Peek()
	sn.Position++
	snap.Set(sn)
	tt.Frame()
	click("East")
	if len(core.switchIDs) != 1 || core.switchIDs[0] != "east" {
		t.Fatalf("switch commands: %q", core.switchIDs)
	}
	core.switching = true
	update()
	if !tt.HasText(i18n.T("sidebar.sourceSwitching")) {
		t.Fatalf("missing switching state: %v", tt.Texts())
	}
	_ = tt.Click(label)
	tt.Frame()
	if _, ok := tt.Find(label + " Menu"); ok {
		t.Fatal("menu reopened while switching")
	}

	core.pinned, core.active, core.switching = "east", "East", false
	update()
	click(label)
	core.fail = true
	click(auto)
	if !tt.HasText("East") || core.message != i18n.T("sidebar.sourceSwitchFailed") || len(core.switchIDs) != 2 || core.switchIDs[1] != "" {
		t.Fatalf("failed switch did not restore selection: %q, %q, %v", core.switchIDs, core.message, tt.Texts())
	}
	core.fail = false
	click(label)
	click(auto)
	if len(core.switchIDs) != 3 || core.switchIDs[2] != "" {
		t.Fatalf("automatic command: %q", core.switchIDs)
	}

	core.pinned, core.active = "", "Very long CDN name with both English and 中文字符"
	update()
	box, ok := tt.Find(label)
	search, found := tt.Find("Search")
	if !found || !ok || search.W < 90 || box.X < search.X+search.W || box.X+box.W > 280 {
		t.Fatalf("narrow source selector overflow: search=%+v picker=%+v", search, box)
	}
	core.choices = core.choices[:1]
	update()
	if _, ok := tt.Find(label); ok || !tt.HasText("Folder") {
		t.Fatal("single source occupied toolbar space")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("owned writes: %v", w)
	}
}

func TestPlaylistSourceMeasurements(t *testing.T) {
	for _, width := range []float32{280, 420} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			type probe struct {
				ctx       context.Context
				rev       uint64
				report    player.SourceReport
				recommend func(string, string)
			}
			var probes []probe
			core := &sidebarRoutePlayer{
				active:  "West",
				choices: []player.SourceChoice{{ID: "one", Label: "West"}, {ID: "two", Label: "A very long source name with 线路 and English"}},
				probe: func(ctx context.Context, rev uint64, report player.SourceReport, recommend func(string, string)) bool {
					probes = append(probes, probe{ctx, rev, report, recommend})
					return true
				},
			}
			for i := 3; i <= 20; i++ {
				label := fmt.Sprintf("Source %d", i)
				core.choices = append(core.choices, player.SourceChoice{ID: label, Label: label})
			}
			snap := ui.NewSignalFunc(player.Snapshot{SourceRevision: 12}, nil)
			visible := ui.NewSignal(true)
			label := i18n.T("sidebar.switchSource")
			tt := ui.NewTesterWith(func() {
				ui.Show(visible.Get, func() {
					ui.Row().Style(s.Width(s.Fill), s.Padding(12), s.Align(s.Center)).Children(func() {
						ui.Box().Style(s.Grow(1))
						renderPlaylistSourceSlot(core, snap, 36, func() { ui.Text("Folder") })
					})
				})
			}, width, 440, ui.TesterOptions{Dark: true})
			t.Cleanup(tt.Close)
			open := func() {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Advance(240 * time.Millisecond)
			}
			if len(probes) != 0 {
				t.Fatal("probed before opening")
			}
			open()
			if len(probes) != 1 || probes[0].rev != 12 || !tt.HasText(streaminfo.Testing()) {
				t.Fatalf("initial probes: %d, %v", len(probes), tt.Texts())
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				report := probes[0].report
				probes[0].recommend("one", "West")
				report("one", model.StreamSize{Resolution: "720p", Bytes: 1 << 30}, model.StreamNetworkSample{TTFBMillis: 180, BytesPerSecond: 3 << 20})
				report("two", model.StreamSize{Resolution: "1080p"}, model.StreamNetworkSample{})
			}()
			<-done
			tt.Frame()
			for _, want := range []string{
				streaminfo.Smart(),
				i18n.Tf("playbackSource.recommendation", map[string]any{"source": "West"}),
				"720p · 1.0 GiB", "180 ms", "3.0 MiB/s", i18n.T("playbackSource.unavailable"),
			} {
				if !tt.HasExactText(want) {
					t.Errorf("missing %q in %v", want, tt.Texts())
				}
			}
			if len(core.switchIDs) != 0 {
				t.Error("probing changed the playing route")
			}
			box, ok := tt.Find(label + " Menu")
			if !ok || box.X < 0 || box.X+box.W > width || box.Y < 0 || box.Y+box.H > 440 {
				t.Fatalf("unbounded source menu: %+v", box)
			}
			tt.Scroll(box.Center(), 0, 2000)
			tt.Advance(240 * time.Millisecond)
			last, ok := tt.Find("Source 20")
			if !ok || last.Y < box.Y || last.Y+last.H > box.Y+box.H {
				t.Fatalf("final source is unreachable: %+v inside %+v", last, box)
			}
			tt.Key(0, ui.KeyEscape)
			tt.Advance(200 * time.Millisecond)
			open()
			if len(probes) != 1 || !tt.HasText("180 ms") {
				t.Fatal("menu did not keep existing measurements")
			}
			snap.Set(player.Snapshot{SourceRevision: 13})
			tt.Advance(250 * time.Millisecond)
			if probes[0].ctx.Err() == nil {
				t.Fatal("old episode probe still running")
			}
			open()
			probes[0].recommend("one", "stale")
			probes[0].report("one", model.StreamSize{Resolution: "stale"}, model.StreamNetworkSample{})
			tt.Frame()
			if len(probes) != 2 || probes[1].rev != 13 || tt.HasText("stale") || tt.HasText("180 ms") || !tt.HasText(streaminfo.Testing()) {
				t.Fatal("used stale results after episode changed")
			}
			probes[1].recommend("one", "")
			tt.Frame()
			if !tt.HasExactText(i18n.T("playbackSource.noRecommendation")) {
				t.Fatal("empty recommendation still pending")
			}
			visible.Set(false)
			tt.Frame()
			if probes[1].ctx.Err() == nil {
				t.Fatal("closed sidebar still probing")
			}
			probes[1].report("one", model.StreamSize{Resolution: "late"}, model.StreamNetworkSample{})
			tt.Frame()
			if u := tt.Untracked(); len(u) > 0 {
				t.Errorf("untracked signals: %v", u)
			}
			if w := tt.OwnedWrites(); len(w) > 0 {
				t.Errorf("owned signal writes: %v", w)
			}
		})
	}
}
