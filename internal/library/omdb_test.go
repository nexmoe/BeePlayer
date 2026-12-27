package library

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOMDbSearchDetailSeasonAndConnection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("apikey") != "valid-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"Response": "False", "Error": "Invalid API key!"})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if s := q.Get("s"); s != "" {
			if q.Get("y") == "2023" {
				_ = json.NewEncoder(w).Encode(map[string]any{"Response": "False", "Error": "Movie not found!"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Response": "True",
				"Search": []map[string]string{
					{
						"Title":  "Severance",
						"Year":   "2022–",
						"imdbID": "tt11280740",
						"Type":   "series",
						"Poster": "https://img.omdb.test/severance.jpg",
					},
				},
			})
			return
		}
		if season := q.Get("Season"); season != "" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Response": "True",
				"Episodes": []map[string]string{
					{"Title": "Good News About Hell", "Released": "2022-02-18", "Episode": "1"},
					{"Title": "Half Loop", "Released": "2022-02-18", "Episode": "2"},
				},
			})
			return
		}
		switch q.Get("i") {
		case "tt0111161":
			_ = json.NewEncoder(w).Encode(map[string]any{"Response": "True", "imdbID": "tt0111161"})
		case "tt11280740":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Response":   "True",
				"Title":      "Severance",
				"Year":       "2022–",
				"Runtime":    "55 min",
				"Genre":      "Drama, Mystery, Sci-Fi",
				"Director":   "N/A",
				"Actors":     "Adam Scott, Zach Cherry, Britt Lower",
				"Plot":       "Mark leads a team of office workers whose memories have been surgically divided.",
				"Country":    "United States",
				"Poster":     "https://img.omdb.test/severance.jpg",
				"imdbRating": "8.7",
				"imdbVotes":  "240,000",
				"imdbID":     "tt11280740",
				"Ratings": []map[string]string{
					{"Source": "Internet Movie Database", "Value": "8.7/10"},
					{"Source": "Rotten Tomatoes", "Value": "97%"},
				},
				"Metascore": "83",
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"Response": "False", "Error": "Incorrect IMDb ID."})
		}
	}))
	defer server.Close()

	ctx := context.Background()

	bad, err := NewOMDb(OMDbOptions{APIKey: "wrong", BaseURL: server.URL, Client: server.Client()})
	if err != nil {
		t.Fatalf("NewOMDb bad: %v", err)
	}
	if _, err := bad.TestConnection(ctx); !errors.Is(err, ErrOMDbUnauthorized) {
		t.Fatalf("expected ErrOMDbUnauthorized, got %v", err)
	}

	omdb, err := NewOMDb(OMDbOptions{APIKey: "valid-key", BaseURL: server.URL, Client: server.Client()})
	if err != nil {
		t.Fatalf("NewOMDb: %v", err)
	}
	if _, err := omdb.TestConnection(ctx); err != nil {
		t.Fatalf("TestConnection: %v", err)
	}

	// Year fallback should retry without year when year filter yields no results.
	candidates, err := omdb.Search(ctx, ScrapeQuery{Kind: "series", Title: "Severance", Year: 2023})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(candidates) != 1 || candidates[0].ExternalID != "tt11280740" || candidates[0].Year != 2022 {
		t.Fatalf("unexpected candidates: %+v", candidates)
	}

	id, err := omdb.LookupExternalID(ctx, "series", map[string]string{"imdb": "tt11280740"}, "en-US")
	if err != nil || id != "tt11280740" {
		t.Fatalf("LookupExternalID = %q, %v", id, err)
	}

	detail, err := omdb.GetDetail(ctx, DetailRequest{Kind: "series", ExternalID: "tt11280740"})
	if err != nil {
		t.Fatalf("GetDetail: %v", err)
	}
	if detail.Rating != 8.7 || detail.RuntimeSec != 55*60 || len(detail.Ratings) != 3 {
		t.Fatalf("unexpected detail: rating=%v runtime=%v ratings=%+v", detail.Rating, detail.RuntimeSec, detail.Ratings)
	}

	episodes, err := omdb.GetSeason(ctx, SeasonRequest{DetailRequest: DetailRequest{Kind: "series", ExternalID: "tt11280740"}, Season: 1})
	if err != nil {
		t.Fatalf("GetSeason: %v", err)
	}
	if len(episodes) != 2 || episodes[0].Title != "Good News About Hell" {
		t.Fatalf("unexpected episodes: %+v", episodes)
	}
}
