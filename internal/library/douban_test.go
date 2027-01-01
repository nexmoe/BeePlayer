package library

import (
	"context"
	"encoding/json"
	"io"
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
		case "/api/v2/movie/1292052/photos":
			if r.URL.Query().Get("start") != "0" || r.URL.Query().Get("count") != "20" {
				t.Errorf("unexpected movie photos query: %s", r.URL.RawQuery)
			}
			http.NotFound(w, r)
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
	if detail.PosterURL != "https://img.doubanio.com/large.jpg" || detail.BackdropURL != "" {
		t.Fatalf("unexpected artwork: poster=%q backdrop=%q", detail.PosterURL, detail.BackdropURL)
	}
}

func TestDoubanDetailCoverBackdropAndVendor(t *testing.T) {
	const largePoster = "https://img3.doubanio.com/view/photo/l/public/p1.jpg"
	const normalPoster = "https://img3.doubanio.com/view/photo/m/public/p1.jpg"
	const backdrop = "https://img3.doubanio.com/view/photo/l/public/p4.jpg"
	const normalStill = "https://img3.doubanio.com/view/photo/m/public/p7.jpg"
	for _, tc := range []struct {
		name, large, photos, wantBackdrop string
		status                            int
	}{
		{
			name:  "highest resolution widescreen",
			large: largePoster,
			photos: `{"photos": [
				{"image":{"large":{"width":1600,"height":2400,"url":"https://img3.doubanio.com/view/photo/l/public/p2.jpg"}}},
				{"image":{"large":{"width":4000,"height":3000,"url":"https://img3.doubanio.com/view/photo/l/public/p3.jpg"}}},
				{"image":{"large":{"width":1920,"height":1080,"url":"` + backdrop + `"},"normal":{"width":600,"height":337,"url":"https://img3.doubanio.com/view/photo/m/public/p4.jpg"}}},
				{"image":{"large":{"width":1600,"height":900,"url":"https://img3.doubanio.com/view/photo/l/public/p5.jpg"}}},
				{"image":{"large":{"width":4000,"height":2250}}}
			]}`,
			wantBackdrop: backdrop,
			status:       http.StatusOK,
		},
		{
			name: "normal landscape without widescreen",
			photos: `{"photos": [
				{"image":{"large":{"width":1600,"height":2400,"url":"https://img3.doubanio.com/view/photo/l/public/p6.jpg"}}},
				{"image":{"normal":{"width":600,"height":450,"url":"` + normalStill + `"}}}
			]}`,
			wantBackdrop: normalStill,
			status:       http.StatusOK,
		},
		{name: "empty photo list", photos: `{"photos":[]}`, status: http.StatusOK},
		{name: "empty response", status: http.StatusOK},
		{name: "photo request failed", status: http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v2/movie/123":
					http.NotFound(w, r)
				case "/api/v2/tv/123":
					_ = json.NewEncoder(w).Encode(map[string]any{
						"id":        "123",
						"title":     "Series",
						"cover_url": "https://img3.doubanio.com/thumbnail.jpg",
						"pic":       map[string]string{"large": "https://img3.doubanio.com/poster.jpg"},
						"cover": map[string]any{"image": map[string]any{
							"large":  map[string]string{"url": tc.large},
							"normal": map[string]string{"url": normalPoster},
						}},
						"vendors": []map[string]string{
							{"uri": "bilibili://pgc/season/999/extra"},
							{"uri": "bilibili://pgc/season/12345?h5awaken=douban"},
						},
					})
				case "/api/v2/tv/123/photos":
					if r.URL.Query().Get("start") != "0" || r.URL.Query().Get("count") != "20" {
						t.Errorf("unexpected TV photos query: %s", r.URL.RawQuery)
					}
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.photos)
				default:
					t.Errorf("unexpected route: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			douban, err := NewDouban(DoubanOptions{BaseURL: server.URL, Client: server.Client()})
			if err != nil {
				t.Fatal(err)
			}
			detail, err := douban.GetDetail(t.Context(), DetailRequest{Kind: "movie", ExternalID: "123"})
			if err != nil {
				t.Fatalf("GetDetail: %v", err)
			}
			wantPoster := firstText(tc.large, normalPoster)
			if detail.PosterURL != wantPoster || detail.BackdropURL != tc.wantBackdrop {
				t.Fatalf("artwork = (%q, %q), want (%q, %q)", detail.PosterURL, detail.BackdropURL, wantPoster, tc.wantBackdrop)
			}
			if detail.ExternalIDs[DoubanID] != "123" || detail.ExternalIDs["bilibili-pgc"] != "12345" {
				t.Errorf("unexpected external IDs: %v", detail.ExternalIDs)
			}
		})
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

func TestDoubanDetailCelebritiesPortraitsAndFallback(t *testing.T) {
	t.Run("fetches celebrities portraits, cleans characters, and filters default avatars", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v2/tv/27063402":
				// Mirror real Douban Rexxar payload: actors only contain name, no avatar/character.
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id":        "27063402",
					"title":     "黑色五叶草",
					"year":      "2017",
					"directors": []map[string]any{{"name": "吉原达矢"}},
					"actors": []map[string]any{
						{"name": "梶原岳人"},
						{"name": "岛崎信长"},
					},
				})
			case "/api/v2/tv/27063402/photos":
				_ = json.NewEncoder(w).Encode(map[string]any{"photos": []any{}})
			case "/api/v2/tv/27063402/celebrities":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"directors": []map[string]any{
						{
							"name":      "吉原达矢",
							"character": "导演",
							"avatar":    map[string]string{"large": "https://img3.doubanio.com/view/personage/m/public/dir1.jpg"},
						},
						{
							"name":      "无头像导演",
							"character": "导演",
							"avatar":    map[string]string{"large": "https://img3.doubanio.com/f/vendors/abc/pics/personage-default-medium.png"},
						},
					},
					"actors": []map[string]any{
						{
							"name":      "梶原岳人",
							"character": "配 阿斯塔",
							"avatar":    map[string]string{"large": "https://img2.doubanio.com/view/personage/m/public/asta.jpg"},
						},
						{
							"name":      "岛崎信长",
							"character": "饰 尤诺",
							"avatar":    map[string]string{"normal": "https://img3.doubanio.com/view/personage/m/public/yuno.jpg"},
						},
						{
							"name":      "路人声优",
							"character": "配音",
							"avatar":    map[string]string{"large": "https://asset.doubanio.com/cuphead/vendors/pics/personage-default-medium.016343b9cfc5.png"},
						},
					},
				})
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()

		douban, err := NewDouban(DoubanOptions{BaseURL: server.URL, Client: server.Client(), MinInterval: time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		detail, err := douban.GetDetail(t.Context(), DetailRequest{Kind: "series", ExternalID: "27063402"})
		if err != nil {
			t.Fatalf("GetDetail: %v", err)
		}
		if len(detail.CastMembers) != 5 {
			t.Fatalf("expected 5 castMembers (3 actors + 2 directors), got %+v", detail.CastMembers)
		}
		if cm := detail.CastMembers[0]; cm.Name != "梶原岳人" || cm.Character != "阿斯塔" || cm.Role != "cast" || cm.ProfileURL != "https://img2.doubanio.com/view/personage/m/public/asta.jpg" {
			t.Fatalf("unexpected actor[0]: %+v", cm)
		}
		if cm := detail.CastMembers[1]; cm.Name != "岛崎信长" || cm.Character != "尤诺" || cm.Role != "cast" || cm.ProfileURL != "https://img3.doubanio.com/view/personage/m/public/yuno.jpg" {
			t.Fatalf("unexpected actor[1]: %+v", cm)
		}
		if cm := detail.CastMembers[2]; cm.Name != "路人声优" || cm.Character != "" || cm.ProfileURL != "" {
			t.Fatalf("expected default avatar & generic role stripped on actor[2]: %+v", cm)
		}
		if cm := detail.CastMembers[3]; cm.Name != "吉原达矢" || cm.Role != "director" || cm.ProfileURL != "https://img3.doubanio.com/view/personage/m/public/dir1.jpg" {
			t.Fatalf("unexpected director[0]: %+v", cm)
		}
		if cm := detail.CastMembers[4]; cm.Name != "无头像导演" || cm.Role != "director" || cm.ProfileURL != "" {
			t.Fatalf("expected default avatar filtered on director[1]: %+v", cm)
		}
	})

	t.Run("falls back to credits endpoint when celebrities returns 404", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v2/movie/1292052":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id":     "1292052",
					"title":  "肖申克的救赎",
					"actors": []map[string]any{{"name": "蒂姆·罗宾斯"}},
				})
			case "/api/v2/movie/1292052/credits":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []map[string]any{{
						"category":         "演员",
						"name":             "蒂姆·罗宾斯",
						"character":        "演员 Actor (饰 安迪·杜佛兰)",
						"simple_character": "饰 安迪·杜佛兰",
						"avatar":           map[string]string{"large": "https://img9.doubanio.com/view/celebrity/m/public/p17525.jpg"},
					}},
				})
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()

		douban, err := NewDouban(DoubanOptions{BaseURL: server.URL, Client: server.Client(), MinInterval: time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		detail, err := douban.GetDetail(t.Context(), DetailRequest{Kind: "movie", ExternalID: "1292052"})
		if err != nil {
			t.Fatalf("GetDetail: %v", err)
		}
		if len(detail.CastMembers) != 1 || detail.CastMembers[0].Character != "安迪·杜佛兰" || detail.CastMembers[0].ProfileURL != "https://img9.doubanio.com/view/celebrity/m/public/p17525.jpg" {
			t.Fatalf("unexpected credits fallback: %+v", detail.CastMembers)
		}
	})
}

func TestMergeLibraryCastMembersPrefersPortraitsAndHealsLegacyWorks(t *testing.T) {
	// Portrait-less Douban/OMDb cast must not shadow portrait-rich TMDB/Bangumi cast.
	legacyDouban := []CastMember{
		{Name: "梶原岳人", Role: "Actor"},
		{Name: "岛崎信长", Role: "Actor"},
	}
	tmdbCast := []CastMember{
		{Name: "Gakuto Kajiwara", Character: "Asta", Role: "cast", ProfileURL: "https://image.tmdb.org/t/p/w342/asta.jpg"},
		{Name: "Nobunaga Shimazaki", Character: "Yuno", Role: "cast", ProfileURL: "https://image.tmdb.org/t/p/w342/yuno.jpg"},
	}
	merged := mergeLibraryCastMembers(legacyDouban, tmdbCast)
	if len(merged) != 2 || merged[0].ProfileURL != tmdbCast[0].ProfileURL || merged[0].Role != "cast" {
		t.Fatalf("expected portrait-rich incoming cast to replace portrait-less cast: %+v", merged)
	}

	// Same-name enrichment fills missing portrait & character while keeping existing localized order.
	sameNameRich := []CastMember{
		{Name: "梶原岳人", Character: "阿斯塔", Role: "cast", ProfileURL: "https://img2.doubanio.com/asta.jpg"},
	}
	mergedSame := mergeLibraryCastMembers(legacyDouban, sameNameRich)
	if len(mergedSame) != 2 || mergedSame[0].Name != "梶原岳人" || mergedSame[0].ProfileURL != "https://img2.doubanio.com/asta.jpg" || mergedSame[0].Character != "阿斯塔" || mergedSame[0].Role != "cast" {
		t.Fatalf("expected in-place name enrichment: %+v", mergedSame)
	}

	// Legacy portrait-less Douban work (Role == "Actor", ProfileURL == "") must trigger a one-time refresh.
	legacyWork := Work{
		ID: "work-legacy",
		Item: MediaItem{
			Kind:            "series",
			Title:           "黑色五叶草",
			PosterKey:       "https://img.doubanio.com/poster.jpg",
			BackdropKey:     "https://img.doubanio.com/backdrop.jpg",
			Overview:        "魔法世界的热血冒险故事。",
			ExternalIDsJSON: `{"douban":"27063402"}`,
			MetadataJSON: EncodeMediaMetadata(MediaMetadata{
				ScrapeLanguage: "zh-CN",
				ScrapedAt:      time.Now().UnixMicro(),
				CastMembers:    legacyDouban,
			}),
		},
		UpdatedAt: time.Now(),
	}
	if legacyWork.ScrapeCovers("zh-CN", nil) {
		t.Fatal("expected legacy portrait-less Actor work to be treated as stale for one-time portrait refresh")
	}

	// Once re-scraped with canonical "cast" role (even if no portraits exist), ScrapeCovers returns true.
	healedWork := legacyWork
	healedWork.Item.MetadataJSON = EncodeMediaMetadata(MediaMetadata{
		ScrapeLanguage: "zh-CN",
		ScrapedAt:      time.Now().UnixMicro(),
		CastMembers:    []CastMember{{Name: "梶原岳人", Role: "cast"}},
	})
	if !healedWork.ScrapeCovers("zh-CN", nil) {
		t.Fatal("expected normalized cast work to be covered without repeated re-scrapes")
	}
}
