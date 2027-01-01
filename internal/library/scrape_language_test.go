package library

import (
	"testing"
	"time"
)

func TestScrapeUILanguage(t *testing.T) {
	ctx := t.Context()
	db := openWorkTest(t, ":memory:")
	registry := new(ScraperRegistry)
	for _, data := range []struct{ id, title, overview, episode, season, genre string }{
		{"first", "Night Train", "English overview", "The meeting", "The journey", "Drama"},
		{"second", "夜车", "中文简介", "相遇", "旅程", "剧情"},
	} {
		p := seasonDetailTestScraper{
			mergeTestScraper: mergeTestScraper{testScraper: testScraper{id: data.id, kind: "series"}, detail: ScrapeDetail{
				ScrapeCandidate: ScrapeCandidate{Title: data.title, OriginalTitle: "Night Train", Overview: data.overview}, Genres: []string{data.genre}}},
			seasonDetails: map[int]ScrapeSeason{1: {Detail: ScrapeDetail{ScrapeCandidate: ScrapeCandidate{Title: data.season, Overview: data.overview}}, Episodes: []ScrapeEpisode{{Episode: 1, Title: data.episode, Overview: data.overview}}}},
		}
		if err := registry.RegisterProvider(p); err != nil {
			t.Fatal(err)
		}
	}
	item := MediaItem{ID: "night", Kind: "series", Title: "Night Train", ExternalIDsJSON: `{"first":"1","second":"2"}`}
	ep := Episode{ID: "n1", SeriesID: item.ID, SeasonNum: 1, EpisodeNum: 1}
	if err := db.PutMediaItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	if err := db.PutEpisode(ctx, ep); err != nil {
		t.Fatal(err)
	}
	lang := "zh-CN"
	q := NewScrapeQueue(db, registry, ScrapeQueueOptions{LanguageFunc: func() string { return lang }, Interval: -1})
	for _, l := range []string{"zh-CN", "en-US", "zh-CN"} {
		lang = l
		if err := q.Run(ctx, item.ID); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetMediaItem(ctx, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		e, err := db.GetEpisode(ctx, ep.ID)
		if err != nil {
			t.Fatal(err)
		}
		m := DecodeMediaMetadata(got.MetadataJSON)
		if lang == "zh-CN" && (got.Title != "夜车" || got.Overview != "中文简介" || m.Seasons[1].Title != "旅程" || m.Seasons[1].Overview != "中文简介" || e.Title != "相遇" || e.Overview != "中文简介" || len(m.Genres) != 1 || m.Genres[0] != "剧情") {
			t.Errorf("Chinese UI got %q, %q, %q, %q, %v", got.Title, got.Overview, m.Seasons[1].Title, e.Title, m.Genres)
		}
		if lang == "en-US" && (got.Title != "Night Train" || got.Overview != "English overview" || e.Title != "The meeting") {
			t.Errorf("English UI got %q, %q", got.Title, e.Title)
		}
		if got.OriginalTitle != "Night Train" || m.ScrapeLanguage != lang {
			t.Error("original title or language tag changed")
		}
	}
}

func TestScrapeUILanguageCatalogTitles(t *testing.T) {
	ctx := t.Context()
	db := openWorkTest(t, ":memory:")
	registry := new(ScraperRegistry)
	p := mergeTestScraper{testScraper: testScraper{id: "first", kind: "movie"}, detail: ScrapeDetail{ScrapeCandidate: ScrapeCandidate{Title: "夜车", OriginalTitle: "Night Train", Overview: "中文简介"}}}
	if err := registry.RegisterProvider(p); err != nil {
		t.Fatal(err)
	}
	q := NewScrapeQueue(db, registry, ScrapeQueueOptions{Interval: -1})
	row := MediaItem{ID: "local", Title: "Night Train", LocalTitle: true, Kind: "movie", ExternalIDsJSON: `{"first":"1"}`}
	for _, tc := range []struct{ title, want string }{{"Night Train", "夜车"}, {"Night Train (国配)", "Night Train (国配)"}, {"我的译名", "我的译名"}} {
		input := CatalogScrape{Item: row, Language: "zh-CN", Primary: true}
		input.Item.Title = tc.title
		item, _, err := q.ScrapeCatalog(ctx, input)
		if err != nil || item.Title != tc.want {
			t.Errorf("got %q for %q, want %q, %v", item.Title, tc.title, tc.want, err)
		}
	}
	if err := db.PutMediaItem(ctx, row); err != nil {
		t.Fatal(err)
	}
	q.options.Language = "zh-CN"
	if err := q.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := db.GetMediaItem(ctx, row.ID); err != nil || got.Title != row.Title {
		t.Errorf("NFO title lost %q, %v", got.Title, err)
	}
}

func TestScrapeUILanguageLegacyFallback(t *testing.T) {
	meta := MediaMetadata{ScrapeLanguage: "zh-CN"}
	w := Work{Item: MediaItem{Kind: "movie", Overview: "Only English", MetadataJSON: EncodeMediaMetadata(meta)}}
	if w.ScrapeCovers("zh-CN", nil) {
		t.Fatal("legacy English text blocked Chinese request")
	}
	meta.LocalizedMerge = true
	meta.ScrapedAt = time.Now().UnixMicro()
	w.Item.MetadataJSON = EncodeMediaMetadata(meta)
	if !w.ScrapeCovers("zh-CN", nil) {
		t.Fatal("English-only provider was requested again")
	}
	if w.ScrapeCovers("en-US", nil) {
		t.Fatal("language change was ignored")
	}
	w.Item.ScrapeLocked = true
	if !w.ScrapeCovers("en-US", nil) {
		t.Fatal("user lock ignored")
	}
}
