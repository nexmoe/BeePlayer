package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// The broadcaster numbers episodes across both parts. A catalog may restart
// at one or keep the same numbers, regardless of its opaque playback paths.
func TestCatalogBroadcastSupplement(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v0/episodes" && r.URL.Query().Get("subject_id") == "33" {
			io.WriteString(w, `{"total":3,"data":[
				{"type":0,"sort":0,"name":"Prelude","airdate":"2023-01-01"},
				{"type":0,"sort":1,"name":"Departure","airdate":"2023-01-08"},
				{"type":1,"sort":0,"name":"Interview","airdate":"2023-01-15"}]}`)
			return
		}
		if r.URL.Path != "/v0/episodes" || r.URL.Query().Get("subject_id") != "32" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, `{"total":6,"data":[
			{"type":0,"sort":0,"name":"Prelude","airdate":"2023-01-01"},
			{"type":0,"sort":13,"name":"Departure","airdate":"2023-01-08"},
			{"type":1,"sort":13.5,"name":"Recap","airdate":"2023-01-15"},
			{"type":0,"sort":14,"name":"Arrival","airdate":"2023-01-22"},
			{"type":1,"sort":15,"name":"Afterword","airdate":"2023-01-29"},
			{"type":1,"sort":16,"name":"Future","airdate":"2999-01-01"}]}`)
	}))
	t.Cleanup(server.Close)
	p, err := library.NewBangumi(library.BangumiOptions{BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	svc := library.NewService(nil, nil, nil, nil, library.ScrapeQueueOptions{Interval: -1, Language: "en"})
	if err := svc.Scrapers.RegisterProvider(p); err != nil {
		t.Fatal(err)
	}
	b := welcomeLibrary{welcomeBridge{app: &Application{Library: svc}}}
	detail := func() vfs.CatalogDetail {
		return vfs.CatalogDetail{
			Card: vfs.CatalogCard{MediaKind: "series", PluginMetadata: vfs.PluginMetadata{Title: "North Season 2 Part 2"}, ExternalIDs: map[string]string{"bangumi": "32"}},
			Episodes: []vfs.CatalogEpisode{
				{Name: "第0集", Path: "p", Season: 2, Special: true},
				{Name: "EP 1", Path: "a", Season: 2, Episode: 1, Sources: []string{"A", "B"}},
				{Name: "My title", Path: "b", Season: 2, Episode: 2, AirDate: "2023-01-23"},
				{Name: "第1.5话", Path: "c", Season: 2, Special: true},
			},
		}
	}
	t.Run("user sees dated episodes and only aired missing specials while keeping every route", func(t *testing.T) {
		// Given a standalone split part with a prologue, a recap and an existing custom title.
		d := detail()
		// When opening the second part.
		got := b.supplementCatalogBroadcast(t.Context(), d, 2)
		// Then episode one is still playable on both original sources. Missing specials have no route.
		if len(got.Seasons) != 1 || len(got.Episodes) != 4 || got.Seasons[0].EpisodeCount != 4 || len(got.Seasons[0].UnavailableSpecials) != 1 ||
			got.Seasons[0].UnavailableSpecials[0].AirDate != "2023-01-29" {
			t.Fatalf("season %+v episodes %+v", got.Seasons, got.Episodes)
		}
		first, second, prologue, recap := got.Episodes[1], got.Episodes[2], got.Episodes[0], got.Episodes[3]
		if first.Episode != 1 || first.Name != "Departure" || first.Path != "a" || first.AirDate != "2023-01-08" || !reflect.DeepEqual(first.Sources, []string{"A", "B"}) ||
			second.Name != "My title" || second.AirDate != "2023-01-23" || prologue.AirDate != "2023-01-01" || !prologue.Special ||
			recap.AirDate != "2023-01-15" || !recap.Special || !reflect.DeepEqual(d, detail()) {
			t.Fatalf("routes or dates changed: %+v", got.Episodes)
		}
	})
	t.Run("user does not mistake a zero-numbered extra for a prologue", func(t *testing.T) {
		// Given a zero-numbered prologue and a zero-numbered interview.
		d := detail()
		d.Card.ExternalIDs["bangumi"] = "33"
		d.Episodes = d.Episodes[:2]
		d.Episodes = append(d.Episodes, vfs.CatalogEpisode{Season: 2, Special: true, Path: "interview", Name: "SP"})
		// When the interview and the prologue both have playable routes.
		got := b.supplementCatalogBroadcast(t.Context(), d, 2)
		// Then neither appears as missing, and each has its own date.
		if len(got.Seasons) != 1 || len(got.Seasons[0].UnavailableSpecials) != 0 || got.Episodes[0].AirDate != "2023-01-01" || got.Episodes[2].AirDate != "2023-01-15" {
			t.Fatalf("zero collision: %+v", got)
		}
	})
	t.Run("user keeps an unidentified special without a duplicate unavailable notice", func(t *testing.T) {
		// Given multiple extras that could match a single undated special.
		d := detail()
		d.Episodes[3].Name = "SP"
		// When the catalog cannot identify which of those extras is playable.
		got := b.supplementCatalogBroadcast(t.Context(), d, 2)
		// Then the ambiguous special keeps its own name, without guessing a date or a missing route.
		if len(got.Seasons) != 1 || len(got.Seasons[0].UnavailableSpecials) != 0 || got.Episodes[3].AirDate != "" || got.Episodes[3].Name != "SP" || got.Episodes[1].Name != "Departure" {
			t.Fatalf("ambiguous special: %+v", got)
		}
	})
	t.Run("user sees an additional numbered special without making it a regular episode", func(t *testing.T) {
		// Given a multi-season catalog with its own season ID and continuous episode numbers.
		d := detail()
		d.Card.ExternalIDs = nil
		d.Seasons = []vfs.CatalogSeason{{Number: 1, EpisodeCount: 10}, {Number: 2, EpisodeCount: 99, ExternalIDs: map[string]string{"bangumi": "32"}}}
		d.Episodes[1].Episode, d.Episodes[2].Episode = 13, 14
		d.Episodes[1].Name, d.Episodes[3].Name = "Episode 13", "第13.5话"
		d.Episodes = append(d.Episodes, vfs.CatalogEpisode{Name: "EP 15", Path: "extra", Season: 2, Episode: 15})
		// When the dated reference identifies episode fifteen as a special.
		got := b.supplementCatalogBroadcast(t.Context(), d, 2)
		// Then it remains playable only once and the other season is unchanged.
		if ep := got.Episodes[4]; ep.Episode != 0 || !ep.Special || ep.Path != "extra" || ep.AirDate != "2023-01-29" ||
			got.Seasons[0].EpisodeCount != 10 || got.Seasons[1].EpisodeCount != 5 || len(got.Seasons[1].UnavailableSpecials) != 0 {
			t.Fatalf("season %+v episodes %+v", got.Seasons, got.Episodes)
		}
	})
	t.Run("user keeps original episodes when the catalog conflicts with the index or is incomplete", func(t *testing.T) {
		// Given conflicting broadcast dates, pagination, a merged season or an ambiguous season ID.
		for _, kind := range []string{"date", "partial", "merged", "ambiguous", "complete", "excess", "duplicate", "short"} {
			d := detail()
			switch kind {
			case "date":
				d.Episodes[2].AirDate = "2024-01-23"
			case "partial":
				d.NextCursor = "more"
			case "merged":
				d.Seasons = []vfs.CatalogSeason{{Number: 2, CombinedParts: true}}
			case "ambiguous":
				d.Seasons = []vfs.CatalogSeason{{Number: 1}, {Number: 2}}
			case "complete":
				d.Episodes = []vfs.CatalogEpisode{{Name: "Complete", Season: 2, Episode: 1, Path: "a", AirDate: "2023-01-08"}}
			case "excess":
				d.Episodes = append(d.Episodes, vfs.CatalogEpisode{Name: "EP 20", Season: 2, Episode: 20, Path: "other"})
			case "duplicate":
				d.Episodes = append(d.Episodes, vfs.CatalogEpisode{Name: "EP 1", Season: 2, Episode: 1, Path: "other"})
			case "short":
				d.Episodes = d.Episodes[:2]
			}
			// When viewing a source that cannot safely be supplemented.
			got := b.supplementCatalogBroadcast(t.Context(), d, 2)
			// Then its own catalog remains authoritative.
			if !reflect.DeepEqual(got, d) {
				t.Fatalf("%s changed: %+v", kind, got)
			}
		}
	})
}
