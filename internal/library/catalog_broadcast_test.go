package library

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Exercise the configured HTTP mirror and real SQLite cache. The regular season
// scraper filters out episode zero, fractional specials and non-episode rows.
func TestCatalogBroadcast(t *testing.T) {
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0/search/subjects":
			assertBuiltinScraperRequest(t, r, http.MethodPost)
			var query struct {
				Keyword string
				Filter  struct{ Type []int }
			}
			if err := json.NewDecoder(r.Body).Decode(&query); err != nil || !slices.Equal(query.Filter.Type, []int{2}) {
				http.Error(w, "expected animation search", http.StatusBadRequest)
				return
			}
			switch query.Keyword {
			case "北境":
				io.WriteString(w, `{"data":[
					{"id":10,"name_cn":"北境 第二季 ～归来～","date":"2023-01-01"},
					{"id":11,"name_cn":"北境 第三季 ～归来～ Part 2","date":"2023-01-01"},
					{"id":12,"name_cn":"北境 第二季 ～归来～ Part 2","date":"2021-01-01"},
					{"id":13,"name_cn":"北境 第二季 ～归来～ Part 2","date":"2023-01-01"}]}`)
			case "同名":
				io.WriteString(w, `{"data":[{"id":13,"name_cn":"同名","date":"2023-01-01"},{"id":14,"name_cn":"同名","date":"2023-03-01"}]}`)
			default:
				http.NotFound(w, r)
			}
		case "/v0/episodes":
			assertBuiltinScraperRequest(t, r, http.MethodGet)
			if r.URL.Query().Has("type") || r.URL.Query().Get("limit") != "100" {
				http.Error(w, "expected mixed episode types", http.StatusBadRequest)
				return
			}
			switch r.URL.Query().Get("subject_id") {
			case "13", "14":
				io.WriteString(w, `{"total":5,"data":[
					{"type":0,"sort":0,"ep":1,"name_cn":"前夜","airdate":"2023-01-01"},
					{"type":0,"sort":13,"ep":2,"name":"The Return","name_cn":"重返","airdate":"2023-01-08"},
					{"type":1,"sort":13.5,"name_cn":"回顾","airdate":"2023-01-15"},
					{"type":2,"sort":1,"name_cn":"主题曲","airdate":"2023-01-15"},
					{"type":0,"sort":14,"ep":3,"name_cn":"到达","airdate":"2023-01-22"}]}`)
			case "15":
				io.WriteString(w, `{"total":101,"data":[{"type":0,"sort":1,"name":"Incomplete","airdate":"2023-01-01"}]}`)
			case "16":
				io.WriteString(w, `{"total":2,"data":[{"type":0,"sort":1,"airdate":"2023-01-01"},{"type":0,"sort":3,"airdate":"2023-01-20"}]}`)
			case "18":
				io.WriteString(w, `{"total":2,"data":[{"type":0,"sort":1,"airdate":"0000-00-00"},{"type":0,"sort":2,"airdate":"2023-01-20"}]}`)
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mirror.Close)
	provider, err := NewBangumi(BangumiOptions{BaseURL: mirror.URL})
	if err != nil {
		t.Fatal(err)
	}
	registry := new(ScraperRegistry)
	if err := registry.RegisterProvider(provider); err != nil {
		t.Fatal(err)
	}
	q := NewScrapeQueue(openWorkTest(t, ":memory:"), registry, ScrapeQueueOptions{Interval: -1, Language: "zh-CN"})
	card := vfs.CatalogCard{MediaKind: "series", Categories: []string{"anime"}, PluginMetadata: vfs.PluginMetadata{Title: "北境", Year: 2023}}
	season := vfs.CatalogSeason{Number: 2, DisplayTitle: "北境 第二季 ～归来～ Part 2"}
	t.Run("user sees the exact season and part with prologue and recap separate from regular broadcasts", func(t *testing.T) {
		// Given several parts, years and seasons sharing the same title.
		want := []CatalogBroadcast{
			{Sort: 0, Title: "前夜", AirDate: "2023-01-01", Special: true, Prologue: true},
			{Sort: 13, Title: "重返", AirDate: "2023-01-08"},
			{Sort: 13.5, Title: "回顾", AirDate: "2023-01-15", Special: true},
			{Sort: 14, Title: "到达", AirDate: "2023-01-22"},
		}
		// When opening the second part of season two.
		got := q.CatalogBroadcast(t.Context(), card, season)
		// Then the published order wins over the sequential index and opening songs are excluded.
		if !slices.Equal(got, want) {
			t.Fatalf("wrong broadcast data: %+v", got)
		}
	})
	t.Run("user keeps the original listing when identities or episode numbering are uncertain", func(t *testing.T) {
		// Given ambiguous titles, a partial response and a missing regular episode.
		for _, id := range []string{"", "15", "16", "bad", "17", "18"} {
			ambiguous := card
			ambiguous.Title = "同名"
			s := vfs.CatalogSeason{Number: 1, ExternalIDs: map[string]string{BangumiID: id}}
			// When matching a listing without a reliable complete index.
			got := q.CatalogBroadcast(t.Context(), ambiguous, s)
			// Then no part of a questionable timeline is offered.
			if len(got) != 0 {
				t.Fatalf("untrusted index %q: %+v", id, got)
			}
		}
	})
	t.Run("user retains the selected season offline while disabling the scraper suppresses cached lookups", func(t *testing.T) {
		// Given a successful cached lookup through the configured mirror.
		s := vfs.CatalogSeason{Number: 2, ExternalIDs: map[string]string{BangumiID: "13"}}
		if got := q.CatalogBroadcast(t.Context(), card, season); len(got) != 4 {
			t.Fatalf("matching season: %+v", got)
		}
		mirror.Close()
		// When reopening offline, cancelling the view or disabling the provider.
		got := q.CatalogBroadcast(t.Context(), card, season)
		explicit := q.CatalogBroadcast(t.Context(), vfs.CatalogCard{}, s)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		cancelled := q.CatalogBroadcast(ctx, card, season)
		if err := registry.UnregisterProvider(BangumiID); err != nil {
			t.Fatal(err)
		}
		disabled := q.CatalogBroadcast(t.Context(), card, season)
		// Then only the active, enabled view gets the saved broadcast dates.
		if len(got) != 4 || got[1].Title != "重返" || !slices.Equal(got, explicit) || len(cancelled) != 0 || len(disabled) != 0 {
			t.Fatalf("offline=%v explicit=%v cancelled=%v disabled=%v", got, explicit, cancelled, disabled)
		}
	})
}
