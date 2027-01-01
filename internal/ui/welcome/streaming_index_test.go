package welcome

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

func TestStreamingIndexPosterFailure(t *testing.T) {
	t.Run("user can still identify an indexed show when the poster is unavailable", func(t *testing.T) {
		// Given a previous failed download for a show with a known poster address.
		card := MediaCard{ID: "catalog:foundation", Title: "基地", OriginalTitle: "Foundation", Kind: MediaSeries,
			SourceID: "apple", PosterKey: "https://example.org/foundation.jpg",
			ExternalTargets: []ExternalCatalogRef{{SourceID: "apple", ItemID: "tv/93740"}}}
		w := New(WelcomeDeps{})
		t.Cleanup(w.Close)
		w.thumbMu.Lock()
		w.putPosterLocked("art:"+card.PosterKey, nil)
		w.thumbMu.Unlock()
		// When the user returns to the grid while offline.
		view := ui.NewTester(func() {
			w.posterCard(t.Context(), "library", card, func() studio.Colors { return studio.DarkColors })
		}, 200, 360)
		t.Cleanup(view.Close)
		view.Frame()
		// Then the cover shows the original title again and loading has stopped.
		if _, ok := view.Find("Index Cover " + card.ID); !ok || !view.HasText(card.OriginalTitle) {
			t.Fatal("missing readable fallback on the poster")
		}
		if _, ok := view.Find(i18n.T("player.loading")); ok {
			t.Fatal("failed poster is still loading")
		}
	})
}

func TestStreamingIndex(t *testing.T) {
	for _, kind := range []SourceKind{SourceNetflix, SourceAppleTV, SourceDisneyPlus} {
		t.Run(string(kind), func(t *testing.T) {
			// Given an ordinary source and a platform that has not been enabled.
			sources := &stubSources{sources: []SourceItem{{ID: "files", Name: "Files", Kind: SourceLocal, Status: SourceOnline}}}
			w := New(WelcomeDeps{BuiltinSourceKinds: func() []SourceKind { return []SourceKind{kind} }, Sources: sources})
			t.Cleanup(w.Close)
			w.SelectNav(NavSources)
			view := ui.NewTester(w.View(), 960, 890)
			t.Cleanup(view.Close)
			view.Frame()
			if !view.HasText(i18n.T("welcome.streaming.hint")) {
				t.Fatal("platform handoff should be explained before enabling")
			}
			// When the user enables the platform, it opens directly without an account sheet.
			if err := view.Click("Quick Connect " + string(kind)); err != nil {
				t.Fatal(err)
			}
			view.Frame()
			if len(sources.added) != 1 || w.sourceModalOpen.Peek() {
				t.Fatal("expected one-click activation")
			}
			if got := sources.added[0]; got.Name != kind.StreamingName() || got.Kind != kind || got.URL != "" || got.APIKey != "" || got.Market != "" {
				t.Fatal("expected a platform name without any server settings")
			}
			id := sources.sources[1].ID
			if w.selectedNav.Peek() != NavAllMedia || w.catalogScope.Peek() != id || w.libraryCategory.Peek() != CategoryAll {
				t.Fatalf("wrong navigation %s / %s", w.selectedNav.Peek(), w.catalogScope.Peek())
			}
			// Then the index is managed separately, without a scan count or connection status.
			w.SelectNav(NavSources)
			view.Frame()
			regular := findUnclipped(t, view, "Sources Connected Grid")
			indexes := findUnclipped(t, view, "Streaming Indexes Grid")
			row := findUnclipped(t, view, "Source Row "+id)
			if !indexes.Contains(row.Center()) || regular.Contains(row.Center()) || !regular.Contains(findUnclipped(t, view, "Source Row files").Center()) {
				t.Fatal("ordinary sources and platform indexes mixed")
			}
			if _, ok := view.Find("Source Status " + id); ok || formatSourceItemCountText(sources.sources[1]) != "" {
				t.Fatal("platform index rendered as a file server")
			}
			if err := view.Click("Quick Connect " + string(kind)); err != nil {
				t.Fatal(err)
			}
			view.Frame()
			if len(sources.added) != 1 || w.catalogScope.Peek() != id {
				t.Fatal("choosing an enabled platform must reopen it without creating a duplicate")
			}
			w.SelectNav(NavSources)
			view.Frame()
			if err := view.Click(i18n.T("welcome.sources.editBtn") + " " + kind.StreamingName()); err != nil {
				t.Fatal(err)
			}
			view.Frame()
			if !w.sourceModalOpen.Peek() || view.HasText(i18n.T("welcome.sourceForm.keepCredentialsHint")) {
				t.Fatal("editing an index should only allow renaming")
			}
		})
	}
}

func TestStreamingWallActions(t *testing.T) {
	// Given a platform result and two movies of the same name and year.
	tv := MediaCard{ID: "tv", SourceID: "tv", Title: "Orchard", Year: 2024, Kind: MediaMovie, ExternalIDs: map[string]string{"tmdb": "9"}, ExternalTargets: []ExternalCatalogRef{{SourceID: "tv", ItemID: "movie/9"}}}
	match := MediaCard{ID: "real", SourceID: "local", Title: tv.Title, Year: tv.Year, Kind: tv.Kind, ExternalIDs: tv.ExternalIDs}
	other := MediaCard{ID: "other", SourceID: "another", Title: tv.Title, Year: tv.Year, Kind: tv.Kind}
	// When both sources appear in a search, only confirmed identities share an action.
	for _, wall := range [][]MediaCard{{tv, match, other}, {match, tv, other}} {
		out, _ := mergeCatalogCards(wall)
		if len(out) != 2 || len(out[0].ExternalTargets) != 1 || len(out[1].ExternalTargets) != 0 {
			t.Fatal("ambiguous work inherited a platform link")
		}
	}
}

func TestStreamingIndexAllEnabledChoiceState(t *testing.T) {
	kinds := []SourceKind{SourceNetflix, SourceAppleTV, SourceDisneyPlus}
	sources := &stubSources{sources: []SourceItem{{ID: "files", Name: "Files", Kind: SourceLocal, Status: SourceOnline}}}
	w := New(WelcomeDeps{BuiltinSourceKinds: func() []SourceKind { return kinds }, Sources: sources})
	t.Cleanup(w.Close)
	w.SelectNav(NavSources)
	view := ui.NewTester(w.View(), 1080, 900)
	t.Cleanup(view.Close)
	view.Frame()

	// Before enabling, cards explain that they open externally.
	if !view.HasText(i18n.T("welcome.streaming.external")) {
		t.Fatal("expected external platform subtitle before enabling")
	}

	// Enable all three streaming indexes simultaneously.
	for _, kind := range kinds {
		if err := view.Click("Quick Connect " + string(kind)); err != nil {
			t.Fatalf("enable %s: %v", kind, err)
		}
		view.Frame()
		w.SelectNav(NavSources)
		view.Frame()
	}

	// All three choice cards now show the clear enabled state instead of repeating the unenabled subtitle.
	grid := findUnclipped(t, view, "Source Choices Grid streaming")
	for _, kind := range kinds {
		card := findUnclipped(t, view, "Quick Connect "+string(kind))
		if !grid.Contains(card.Center()) {
			t.Fatalf("streaming choice %s outside grid: card=%+v grid=%+v", kind, card, grid)
		}
		badge, ok := view.Find("Platform Badge " + string(kind))
		if !ok || !card.Contains(badge.Center()) {
			t.Fatalf("missing enabled badge on %s card", kind)
		}
	}
	if !view.HasText(i18n.T("common.enabled")) {
		t.Fatalf("expected enabled state label on active streaming cards, texts=%v", view.Texts())
	}
	assertReactiveClean(t, view)
}
