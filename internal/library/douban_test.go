package library

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDoubanSearchDetailAndLookup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("apiKey") != "" {
			http.Error(w, "unexpected default apiKey", http.StatusBadRequest)
			return
		}
		if !strings.Contains(r.Header.Get("Referer"), "m.douban.com") {
			http.Error(w, "missing referer", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/search/weixin":
			q := r.URL.Query().Get("q")
			if q == "肖申克的救赎" || q == "tt0111161" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []map[string]any{
						{
							"layout":      "doulist_cards",
							"target_type": "doulist_cards",
							"target":      map[string]any{"doulists": []map[string]any{{"id": "movie_top250", "title": "Top250"}}},
						},
						{
							"layout":      "subject",
							"target_type": "book",
							"target":      map[string]any{"id": "9999", "title": "肖申克的救赎(原著)", "year": 1982},
						},
						{
							"layout":      "subject",
							"target_type": "movie",
							"target": map[string]any{
								"id":             "1292052",
								"title":          "肖申克的救赎",
								"original_title": "The Shawshank Redemption",
								"year":           "1994",
								"card_subtitle":  "1994 / 美国 / 剧情 犯罪",
								"cover_url":      "https://img.doubanio.com/poster.jpg",
							},
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		case "/api/v2/movie/imdb/tt0111161":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "1292052"})
		case "/api/v2/movie/1292052":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":             "1292052",
				"title":          "肖申克的救赎",
				"original_title": "The Shawshank Redemption",
				"year":           "1994",
				"intro":          "希望让人自由。",
				"pic":            map[string]string{"large": "https://img.doubanio.com/large.jpg"},
				"rating":         map[string]any{"value": 9.7, "count": 3000000, "max": 10},
				"genres":         []string{"剧情", "犯罪"},
				"countries":      []string{"美国"},
				"durations":      []string{"142分钟"},
				"imdb":           "tt0111161",
				"directors":      []map[string]any{{"name": "弗兰克·德拉邦特"}},
				"actors": []map[string]any{
					{"name": "蒂姆·罗宾斯", "avatar": map[string]string{"large": "https://img.doubanio.com/tim.jpg"}},
					{"name": "摩根·弗里曼"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	douban, err := NewDouban(DoubanOptions{
		BaseURL:     server.URL,
		Client:      server.Client(),
		MinInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewDouban: %v", err)
	}

	ctx := context.Background()
	candidates, err := douban.Search(ctx, ScrapeQuery{Kind: "movie", Title: "肖申克的救赎", Year: 1994})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(candidates) != 1 || candidates[0].ExternalID != "1292052" || candidates[0].Year != 1994 {
		t.Fatalf("unexpected candidates: %+v", candidates)
	}

	lookedUp, err := douban.LookupExternalID(ctx, "movie", map[string]string{"imdb": "tt0111161"}, "zh-CN")
	if err != nil || lookedUp != "1292052" {
		t.Fatalf("LookupExternalID = %q, %v", lookedUp, err)
	}

	detail, err := douban.GetDetail(ctx, DetailRequest{Kind: "movie", ExternalID: "1292052"})
	if err != nil {
		t.Fatalf("GetDetail: %v", err)
	}
	if detail.Rating != 9.7 || len(detail.Ratings) != 1 || detail.Ratings[0].Source != DoubanID || detail.Ratings[0].Votes != 3000000 {
		t.Fatalf("unexpected ratings: rating=%v ratings=%+v", detail.Rating, detail.Ratings)
	}
	if detail.ExternalIDs["imdb"] != "tt0111161" || detail.RuntimeSec != 142*60 {
		t.Fatalf("unexpected detail: %+v", detail)
	}
	if len(detail.Directors) != 1 || len(detail.CastMembers) != 2 {
		t.Fatalf("unexpected credits: directors=%v cast=%+v", detail.Directors, detail.CastMembers)
	}
}

func TestDoubanSearchParsesRexxarSubjectsWrapperAndExplicitAPIKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("apiKey") != "mirror-key" {
			http.Error(w, "missing custom apiKey", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"subjects": map[string]any{
				"items": []map[string]any{
					{
						"layout":      "subject",
						"target_type": "tv",
						"target": map[string]any{
							"id":    "35118256",
							"title": "赛博朋克：边缘行者 第一季",
							"year":  "2022",
						},
					},
				},
			},
		})
	}))
	defer server.Close()

	douban, err := NewDouban(DoubanOptions{
		BaseURL:     server.URL,
		APIKey:      "mirror-key",
		Client:      server.Client(),
		MinInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewDouban: %v", err)
	}
	candidates, err := douban.Search(context.Background(), ScrapeQuery{Kind: "series", Title: "赛博朋克：边缘行者", Year: 2022})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(candidates) != 1 || candidates[0].ExternalID != "35118256" || candidates[0].Year != 2022 {
		t.Fatalf("unexpected candidates: %+v", candidates)
	}
}

func TestHybridScrapeMergesDoubanAndOMDbRatingsAndSupportsRematch(t *testing.T) {
	doubanServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/movie/imdb/tt15239678":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "35603727"})
		case "/api/v2/movie/35603727":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":             "35603727",
				"title":          "沙丘2",
				"original_title": "Dune: Part Two",
				"year":           "2024",
				"intro":          "保罗在厄拉科斯星球的传奇延续。",
				"rating":         map[string]any{"value": 8.2, "count": 480000, "max": 10},
				"imdb":           "tt15239678",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer doubanServer.Close()

	omdbServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("i") {
		case "tt15239678":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Response":   "True",
				"Title":      "Dune: Part Two",
				"Year":       "2024",
				"Runtime":    "166 min",
				"Genre":      "Action, Adventure, Drama",
				"Director":   "Denis Villeneuve",
				"Actors":     "Timothee Chalamet, Zendaya",
				"Plot":       "Paul Atreides unites with Chani and the Fremen.",
				"imdbRating": "8.5",
				"imdbVotes":  "560,123",
				"imdbID":     "tt15239678",
				"Metascore":  "79",
				"Ratings": []map[string]string{
					{"Source": "Internet Movie Database", "Value": "8.5/10"},
					{"Source": "Rotten Tomatoes", "Value": "92%"},
					{"Source": "Metacritic", "Value": "79/100"},
				},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"Response": "False", "Error": "Movie not found!"})
		}
	}))
	defer omdbServer.Close()

	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	if err := db.PutMediaItem(ctx, MediaItem{
		ID:              "movie-dune2",
		Kind:            "movie",
		Title:           "Dune: Part Two",
		Year:            2024,
		ExternalIDsJSON: `{"imdb":"tt15239678"}`,
	}); err != nil {
		t.Fatalf("PutMediaItem: %v", err)
	}

	douban, err := NewDouban(DoubanOptions{BaseURL: doubanServer.URL, Client: doubanServer.Client(), MinInterval: time.Millisecond})
	if err != nil {
		t.Fatalf("NewDouban: %v", err)
	}
	omdb, err := NewOMDb(OMDbOptions{APIKey: "test-key", BaseURL: omdbServer.URL, Client: omdbServer.Client()})
	if err != nil {
		t.Fatalf("NewOMDb: %v", err)
	}

	registry := &ScraperRegistry{}
	if err := registry.RegisterProvider(douban); err != nil {
		t.Fatalf("RegisterProvider douban: %v", err)
	}
	if err := registry.RegisterProvider(omdb); err != nil {
		t.Fatalf("RegisterProvider omdb: %v", err)
	}

	queue := NewScrapeQueue(db, registry, ScrapeQueueOptions{Interval: time.Millisecond})
	if err := queue.Rematch(ctx, "movie-dune2", DoubanID, "35603727", false); err != nil {
		t.Fatalf("Rematch via Douban: %v", err)
	}

	got, err := db.GetMediaItem(ctx, "movie-dune2")
	if err != nil {
		t.Fatalf("GetMediaItem: %v", err)
	}
	meta := DecodeMediaMetadata(got.MetadataJSON)
	bySource := make(map[string]MediaRating, len(meta.Ratings))
	for _, r := range meta.Ratings {
		bySource[r.Source] = r
	}
	if bySource["douban"].Value != 8.2 {
		t.Fatalf("expected douban 8.2, got %+v", bySource)
	}
	if bySource["imdb"].Value != 8.5 || bySource["imdb"].Votes != 560123 {
		t.Fatalf("expected imdb 8.5 (560123 votes), got %+v", bySource)
	}
	if bySource["rotten_tomatoes"].Value != 92 || bySource["rotten_tomatoes"].Label != "92%" {
		t.Fatalf("expected rotten_tomatoes 92%%, got %+v", bySource)
	}
	if bySource["metacritic"].Value != 79 {
		t.Fatalf("expected metacritic 79, got %+v", bySource)
	}
	if _, dup := bySource["omdb"]; dup {
		t.Fatalf("omdb should not duplicate imdb as a separate rating source: %+v", bySource)
	}
}
