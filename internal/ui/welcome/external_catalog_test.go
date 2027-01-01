package welcome

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/gamepad"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

// The system browser is outside MyGo. Keep the handoff outstanding until the
// simulated OS answers or the user leaves the active screen.
type platformHandoff struct {
	ctx    context.Context
	target ExternalCatalogRef
	answer chan error
}
type platformInbox chan platformHandoff

func (in platformInbox) accept(ctx context.Context, target ExternalCatalogRef) error {
	h := platformHandoff{ctx, target, make(chan error, 1)}
	select {
	case in <- h:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-h.answer:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// A second provider's episodes arrive through the host projection after the
// initiating directory has returned a title with no playable streams.
type platformCatalog struct {
	*cachedCatalogFixture
	sibling *Episode
}

func (lib *platformCatalog) CatalogDetailWithProgress(d *MediaDetail) *MediaDetail {
	if lib.sibling == nil {
		return d
	}
	out := *d
	out.Seasons = []Season{{Number: 1, Episodes: []Episode{*lib.sibling}}}
	return &out
}

func TestExternalCatalogKeyboard(t *testing.T) {
	// Given a platform title without episodes and a second provider the host can discover.
	src := catalogFixtureSource("netflix", "series")
	src.ExternalOnly = true
	lib := &platformCatalog{cachedCatalogFixture: newCachedCatalogFixture(src)}
	lib.sources = append(lib.sources, catalogFixtureSource("pdd", "series"))
	target := ExternalCatalogRef{SourceID: src.ID, ItemID: "tv/9", Name: "Netflix", Revision: src.Revision}
	d := MediaDetail{MediaCard: MediaCard{ID: "catalog:platform", SourceID: src.ID, Kind: MediaSeries, Title: "Orchard", CatalogRevision: src.Revision, ExternalTargets: []ExternalCatalogRef{target}}}
	lib.details[d.ID] = &d
	inbox := make(platformInbox, 2)
	var plays []string
	w := New(WelcomeDeps{Library: lib, Actions: WelcomeActions{
		OpenCatalogExternal: inbox.accept,
		PlayURL:             func(raw string) { plays = append(plays, raw) },
	}})
	tt := ui.NewTester(w.View(), 1140, 820)
	defer tt.Close()
	defer w.Close()
	tt.Frame()
	w.OpenDetail(d.ID)
	tt.Frame()
	response := d
	response.Overview = "Platform overview"
	nextCatalogCall(t, lib.detailsRequested).reply <- CatalogDetailPage{Detail: response}
	waitUntilWelcome(t, tt, func() bool { return tt.HasText(response.Overview) && len(lib.discoveries) > 0 }, "discover alternatives without primary episodes")
	lib.sibling = &Episode{ID: "ep1", SourceID: "pdd", SourceName: "拼多多", SeasonNum: 1, EpisodeNum: 1, PlayURL: "beeplayer-vfs://pdd/ep1"}
	w.Refresh()
	tt.Frame()
	tt.Advance(500 * time.Millisecond)

	// When the user presses Enter on the platform action, key repeat cannot open it twice.
	external := i18n.Tf("welcome.detail.playExternal", map[string]any{"platform": target.Name})
	internal := i18n.Tf("welcome.detail.playInternal", map[string]any{"source": lib.sibling.SourceName, "action": detailPlayCTALabelForEpisode(&d, lib.sibling)})
	if len(inbox) != 0 || len(plays) != 0 || !tt.HasText(internal) {
		t.Fatalf("unexpected actions after discovery: %v", tt.Texts())
	}
	if err := tt.Focus(external); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	handoff := nextCatalogCall(t, inbox)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	handoff.answer <- nil
	waitUntilWelcome(t, tt, func() bool {
		return !tt.HasText(i18n.T("player.loading")) && tt.Focused(external)
	}, "finish platform handoff")
	if handoff.target != target || len(inbox) != 0 || len(plays) != 0 {
		t.Fatalf("wrong handoff or playback: %v, %v", handoff.target, plays)
	}
	// Then the other action still plays that provider's episode inside BeePlayer.
	if err := tt.Focus(internal); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(plays) != 1 || plays[0] != lib.sibling.PlayURL || len(inbox) != 0 {
		t.Fatalf("expected selected provider, got %v", plays)
	}
	assertReactiveClean(t, tt)
}

type platformDownloads struct {
	stubDownloads
	probes chan detailDownload
}

func (dl *platformDownloads) CanDownload(ctx context.Context, raw, source, path string) bool {
	select {
	case dl.probes <- detailDownload{raw: raw, source: source, name: path}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (*platformDownloads) EnqueueMedia(context.Context, string, string, string, string) error {
	return errors.New("unexpected download")
}

func TestExternalCatalogMovieDownload(t *testing.T) {
	// Given a platform title whose movie is available through a provider with named sites.
	src := catalogFixtureSource("netflix", "movies")
	src.ExternalOnly = true
	w, lib, tt := catalogFixture(t, 1024, []CatalogSource{src, catalogFixtureSource("pdd", "movies")}, nil)
	downloads := &platformDownloads{probes: make(chan detailDownload, 1)}
	w.deps.Downloads = downloads
	target := ExternalCatalogRef{SourceID: src.ID, ItemID: "movie/9", Name: "Netflix", Revision: src.Revision}
	raw := "beeplayer-vfs:?catalog=catalog%3A9&path=movie.mp4&source=pdd"
	d := MediaDetail{
		MediaCard:  MediaCard{ID: "catalog:platform", SourceID: src.ID, SourceName: src.Name, Kind: MediaMovie, Title: "Orchard", CatalogRevision: src.Revision, ExternalTargets: []ExternalCatalogRef{target}, PlayURL: raw},
		RemotePath: "movie.mp4", SourceKind: SourcePlugin,
		Versions: []MediaVersion{{ID: "pdd-1", SourceID: "pdd", SourceName: "PDD", SourceKind: SourcePlugin, Path: "movie.mp4", PlayURL: raw + "&route=1"}},
	}
	lib.details[d.ID] = &d
	w.OpenDetail(d.ID)
	tt.Frame()
	nextCatalogCall(t, lib.detailsRequested).reply <- CatalogDetailPage{Detail: d}
	more := i18n.T("welcome.detail.moreActions")
	waitUntilWelcome(t, tt, func() bool { return tt.HasText(more) }, "movie controls")
	tt.Advance(500 * time.Millisecond)
	// When checking the automatic internal version for offline support.
	if err := tt.Click(more); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// Then only the provider of this actual file is queried, using the unpinned route.
	request := nextCatalogCall(t, downloads.probes)
	if request.source != "pdd" || request.name != d.RemotePath || request.raw != raw {
		t.Fatalf("wrong offline source %v", request)
	}
	assertReactiveClean(t, tt)
}

func TestExternalCatalogActions(t *testing.T) {
	t.Run("user can open a series on its platform without selecting an episode", func(t *testing.T) {
		// Given an external series with no internal episodes.
		src := catalogFixtureSource("netflix-us", "series")
		src.ExternalOnly = true
		w, lib, tt := catalogFixture(t, 390, []CatalogSource{src}, nil)
		target := ExternalCatalogRef{SourceID: src.ID, ItemID: "tt4574334", Name: "Netflix", Revision: src.Revision}
		d := MediaDetail{MediaCard: MediaCard{ID: "catalog:platform", Title: "Stranger Things", SourceID: src.ID, Kind: MediaSeries, CatalogRevision: src.Revision, ExternalTargets: []ExternalCatalogRef{target}}}
		lib.details[d.ID] = &d
		inbox := make(platformInbox, 1)
		w.deps.Actions.OpenCatalogExternal = inbox.accept
		// When the user opens the detail, the platform action is visible on a narrow screen.
		w.OpenDetail(d.ID)
		tt.Frame()
		nextCatalogCall(t, lib.detailsRequested).reply <- CatalogDetailPage{Detail: d}
		label := i18n.Tf("welcome.detail.playExternal", map[string]any{"platform": target.Name})
		waitUntilWelcome(t, tt, func() bool { return tt.HasText(label) }, "platform action")
		tt.Advance(500 * time.Millisecond)
		if _, ok := tt.AccessByRole(ui.RoleButton, i18n.T("welcome.detail.play")); ok {
			t.Fatal("offered internal playback without a media file")
		}
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		// Then a handoff for the selected episode-free series is pending and leaving cancels it.
		request := nextCatalogCall(t, inbox)
		if request.target != target {
			t.Fatal(request.target)
		}
		if !tt.HasText(i18n.T("player.loading")) {
			t.Fatalf("missing handoff feedback: %v", tt.Texts())
		}
		w.PopDetail()
		tt.Frame()
		select {
		case <-request.ctx.Done():
		case <-time.After(time.Second):
			t.Fatal("handoff survived navigation")
		}
		assertReactiveClean(t, tt)
	})
	t.Run("user can still play a local version if opening the platform fails", func(t *testing.T) {
		// Given a film with both an internal file and a platform subscription.
		target := ExternalCatalogRef{SourceID: "apple", ItemID: "tt001", Name: "Apple TV", Revision: 1}
		d := MediaDetail{MediaCard: MediaCard{ID: "file:movie", Title: "A Film", Kind: MediaMovie, PlayURL: "beeplayer-file:/a/film.mkv", SourceName: "NAS", SourceID: "nas", ExternalTargets: []ExternalCatalogRef{target}}}
		inbox := make(platformInbox, 1)
		w := New(WelcomeDeps{Library: &stubLibrary{details: map[string]*MediaDetail{d.ID: &d}}, Actions: WelcomeActions{OpenCatalogExternal: inbox.accept}})
		tt := ui.NewTester(w.View(), 1060, 764)
		defer tt.Close()
		defer w.Close()
		tt.Frame()
		w.OpenDetail(d.ID)
		tt.Frame()
		tt.Advance(500 * time.Millisecond)
		// When the OS declines the selected platform handoff.
		label := i18n.Tf("welcome.detail.playExternal", map[string]any{"platform": target.Name})
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		nextCatalogCall(t, inbox).answer <- errors.New("no app handler")
		// Then the detail remains usable and surfaces the problem without leaking technical errors.
		failure := i18n.Tf("welcome.detail.openExternalFailed", map[string]any{"platform": target.Name})
		waitUntilWelcome(t, tt, func() bool { return tt.HasText(failure) }, "platform error")
		internal := i18n.Tf("welcome.detail.playInternal", map[string]any{"source": "NAS", "action": i18n.T("welcome.detail.play")})
		if _, ok := tt.AccessByRole(ui.RoleButton, label); !ok || !tt.HasText(internal) || !tt.HasText(target.Name) || tt.HasText("no app handler") {
			t.Fatalf("unexpected actions: %v", tt.Texts())
		}
		assertReactiveClean(t, tt)
	})
}

func TestExternalCatalogTVDetail(t *testing.T) {
	// Given two services offering a film, entered through the second service's rail.
	resetBigScreenPlatform(t)
	platform.SetBigScreenMode(true)
	first, origin := catalogFixtureSource("apple", "movies"), catalogFixtureSource("disney", "movies")
	first.ExternalOnly, origin.ExternalOnly = true, true
	w, lib, tt := catalogFixture(t, 1280, []CatalogSource{first, origin}, nil)
	refs := []ExternalCatalogRef{
		{SourceID: first.ID, ItemID: "movie/9", Name: "Apple TV · US", Revision: first.Revision},
		{SourceID: origin.ID, ItemID: "movie/5", Name: "Disney+ · US", Revision: origin.Revision},
	}
	d := MediaDetail{MediaCard: MediaCard{ID: "catalog:movie", Title: "Orchard", SourceID: origin.ID, Kind: MediaMovie, CatalogRevision: origin.Revision, ExternalTargets: refs}}
	lib.details[d.ID] = &d
	inbox := make(platformInbox, 1)
	w.deps.Actions.OpenCatalogExternal = inbox.accept
	w.OpenDetail(d.ID)
	tt.Frame()
	nextCatalogCall(t, lib.detailsRequested).reply <- CatalogDetailPage{Detail: d}
	label := func(ref ExternalCatalogRef) string {
		return i18n.Tf("welcome.detail.playExternal", map[string]any{"platform": ref.Name})
	}
	waitUntilWelcome(t, tt, func() bool { return tt.Focused(label(refs[1])) }, "entry service gets initial focus")
	tt.Advance(time.Second)
	// When going right once and selecting the other platform with the remote.
	for _, a := range []gamepad.Action{gamepad.ActionRight, gamepad.ActionConfirm} {
		w.HandleGamepadAction(gamepad.Event{Action: a, Pressed: true, Device: gamepad.DeviceRemote})
		w.HandleGamepadAction(gamepad.Event{Action: a, Device: gamepad.DeviceRemote})
		tt.Advance(400 * time.Millisecond)
	}
	call := nextCatalogCall(t, inbox)
	if call.target != refs[0] {
		t.Fatalf("wrong provider selected: %v", call.target)
	}
	call.answer <- nil
	// Then the selected provider remains focused when the user returns.
	waitUntilWelcome(t, tt, func() bool {
		b, ok := tt.AccessByRole(ui.RoleButton, label(refs[1]))
		return ok && !b.Disabled && tt.Focused(label(refs[0]))
	}, "remember selected platform")
	assertReactiveClean(t, tt)
}

func TestExternalCatalogPosters(t *testing.T) {
	for _, tc := range []struct {
		name string
		tv   bool
	}{
		{"user opens a platform from a poster context menu", false},
		{"user opens a platform from the TV remote long press menu", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given an indexed movie is also available at an external provider.
			resetBigScreenPlatform(t)
			platform.SetBigScreenMode(tc.tv)
			cfg, hist, lib, srcs, dls := makeFullFixture(t)
			target := ExternalCatalogRef{SourceID: "disney", ItemID: "movie/123", Name: "Disney+", Revision: 1}
			lib.cards[0].ExternalTargets = []ExternalCatalogRef{target}
			inbox := make(platformInbox, 1)
			w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls, Actions: WelcomeActions{OpenCatalogExternal: inbox.accept}})
			tt := ui.NewTester(w.View(), 1080, 1040)
			defer tt.Close()
			defer w.Close()
			tt.Frame()
			tt.Frame()
			label := i18n.Tf("welcome.detail.playExternal", map[string]any{"platform": target.Name})
			// When the user explicitly chooses the provider from the poster.
			if tc.tv {
				if err := tt.Focus(lib.cards[0].Title); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if !w.HandleGamepadAction(gamepad.Event{Action: gamepad.ActionConfirm, Pressed: true, LongPress: true, Device: gamepad.DeviceRemote}) {
					t.Fatal("could not open TV card menu")
				}
				tt.Frame()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := tt.RightClick(lib.cards[0].Title); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if err := tt.ChooseMenuItem(label); err != nil {
					t.Fatal(err)
				}
			}
			tt.Frame()
			// Then the chosen platform owns this handoff and the original screen stays open.
			handoff := nextCatalogCall(t, inbox)
			if handoff.target != target || w.CurrentNav() != NavHome || w.HasCardContextMenu() {
				t.Fatal("presentation changed during external handoff")
			}
			handoff.answer <- nil
			assertReactiveClean(t, tt)
		})
	}
}

func TestExternalCatalogMultiPluginLayout(t *testing.T) {
	apple := catalogFixtureSource("apple-tv", "movies")
	apple.Name = "Apple TV"
	apple.ExternalOnly = true
	netflix := catalogFixtureSource("netflix", "movies")
	netflix.Name = "Netflix"
	netflix.ExternalOnly = true
	disney := catalogFixtureSource("disney-plus", "movies")
	disney.Name = "Disney+"
	disney.ExternalOnly = true
	internal := catalogFixtureSource("yinghui", "movies")
	internal.Name = "影汇"

	refs := []ExternalCatalogRef{
		{SourceID: apple.ID, ItemID: "movie/1", Name: "Apple TV", Revision: apple.Revision},
		{SourceID: netflix.ID, ItemID: "movie/2", Name: "Netflix", Revision: netflix.Revision},
		{SourceID: disney.ID, ItemID: "movie/3", Name: "Disney+", Revision: disney.Revision},
	}
	versions := []MediaVersion{
		{ID: "v1", SourceID: internal.ID, SourceName: internal.Name, Label: "线路 A", PlayURL: "beeplayer-vfs://yinghui/m1?r=1"},
		{ID: "v2", SourceID: internal.ID, SourceName: internal.Name, Label: "线路 B", PlayURL: "beeplayer-vfs://yinghui/m1?r=2"},
	}

	t.Run("internal playback leads on the left while streaming platforms stay grouped below", func(t *testing.T) {
		w, lib, tt := catalogFixture(t, 1180, []CatalogSource{netflix, apple, disney, internal}, nil)
		inbox := make(platformInbox, 2)
		w.deps.Actions.OpenCatalogExternal = inbox.accept
		// Enter from Apple TV even though Netflix appears earlier in the slice.
		d := MediaDetail{
			MediaCard: MediaCard{
				ID: "catalog:multi-3", Title: "Everything Everywhere", SourceID: apple.ID, SourceName: apple.Name,
				Kind: MediaMovie, CatalogRevision: apple.Revision, PlayURL: versions[0].PlayURL,
				ExternalTargets: []ExternalCatalogRef{refs[1], refs[0], refs[2]},
			},
			Versions: versions,
		}
		lib.details[d.ID] = &d
		w.OpenDetail(d.ID)
		tt.Frame()
		nextCatalogCall(t, lib.detailsRequested).reply <- CatalogDetailPage{Detail: d}
		playLabel := i18n.Tf("welcome.detail.playInternal", map[string]any{"source": internal.Name, "action": i18n.T("welcome.detail.play")})
		appleLabel := i18n.Tf("welcome.detail.playExternal", map[string]any{"platform": "Apple TV"})
		netflixLabel := i18n.Tf("welcome.detail.playExternal", map[string]any{"platform": "Netflix"})
		disneyLabel := i18n.Tf("welcome.detail.playExternal", map[string]any{"platform": "Disney+"})
		waitUntilWelcome(t, tt, func() bool { return tt.HasText(playLabel) && tt.HasText("Disney+") }, "all streaming platforms")
		tt.Advance(500 * time.Millisecond)

		actions := findUnclipped(t, tt, "Detail Hero Actions")
		group := findUnclipped(t, tt, "Detail Internal Playback Group")
		extra := findUnclipped(t, tt, "Detail External Platforms")
		playBtn := findUnclipped(t, tt, playLabel)
		versionBtn := findUnclipped(t, tt, i18n.T("welcome.detail.version"))
		favBtn := findUnclipped(t, tt, i18n.T("welcome.detail.favorite"))
		appleBtn := findUnclipped(t, tt, appleLabel)
		netflixBtn := findUnclipped(t, tt, netflixLabel)
		disneyBtn := findUnclipped(t, tt, disneyLabel)

		// Play + route selector sit at the leftmost edge of Row 1, followed by Favorite.
		if !actions.Contains(group.Center()) || playBtn.X > versionBtn.X || versionBtn.X > favBtn.X {
			t.Fatalf("wrong primary row order: play=%+v version=%+v fav=%+v", playBtn, versionBtn, favBtn)
		}
		// All streaming platforms stay grouped on Row 2 below Row 1, with the entry platform first.
		if extra.Y < actions.Y+actions.H {
			t.Fatalf("external platforms row %+v should sit below hero actions %+v", extra, actions)
		}
		if !extra.Contains(appleBtn.Center()) || !extra.Contains(netflixBtn.Center()) || !extra.Contains(disneyBtn.Center()) {
			t.Fatalf("platforms not grouped in external row %+v: apple=%+v netflix=%+v disney=%+v", extra, appleBtn, netflixBtn, disneyBtn)
		}
		if !(appleBtn.X < netflixBtn.X && netflixBtn.X < disneyBtn.X) {
			t.Fatalf("entry platform should lead external row: apple=%+v netflix=%+v disney=%+v", appleBtn, netflixBtn, disneyBtn)
		}
		if err := tt.Click(disneyLabel); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		call := nextCatalogCall(t, inbox)
		if call.target != refs[2] {
			t.Fatalf("expected Disney+ handoff, got %+v", call.target)
		}
		call.answer <- nil
		assertReactiveClean(t, tt)
	})
}
