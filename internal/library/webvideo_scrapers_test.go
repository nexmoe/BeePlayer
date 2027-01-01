package library

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestWebVideoScrapersEnrichOnlyVideos(t *testing.T) {
	const youtubeID = "dQw4w9WgXcQ"
	const biliID = "BV1ab2cD3eFg"
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/oembed":
			if q := r.URL.Query(); q.Get("format") != "json" || q.Get("url") != "https://www.youtube.com/watch?v="+youtubeID {
				t.Errorf("YouTube request query %v", q)
			}
			io.WriteString(w, `{"title":"Online YouTube title","author_name":"Online channel"}`)
		case "/x/web-interface/view":
			if r.URL.Query().Get("bvid") != biliID || r.Referer() != bilibiliReferer || r.UserAgent() == "" {
				t.Errorf("Bilibili request query=%v headers=%v", r.URL.Query(), r.Header)
			}
			io.WriteString(w, `{"code":0,"data":{"title":"线上标题","desc":"简介","pic":"http://i0.hdslb.com/cover.webp","owner":{"name":"线上作者"},"pubdate":1768089600}}`)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	opts := WebVideoScraperOptions{BaseURL: server.URL, Client: server.Client()}
	youtube, err := NewYouTubeScraper(opts)
	if err != nil {
		t.Fatal(err)
	}
	bili, err := NewBilibiliScraper(opts)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	registry := &ScraperRegistry{}
	for _, scraper := range []ScraperProvider{youtube, bili} {
		if err := registry.RegisterProvider(scraper); err != nil {
			t.Fatal(err)
		}
		if results, err := scraper.Search(ctx, ScrapeQuery{Kind: "video", Title: "Random filename"}); err != nil || len(results) != 0 {
			t.Fatalf("%s searched by filename: %v, %v", scraper.ID(), results, err)
		}
		if _, err := scraper.GetDetail(ctx, DetailRequest{Kind: "movie", ExternalID: youtubeID}); !errors.Is(err, fs.ErrInvalid) {
			t.Fatalf("%s accepted movie request: %v", scraper.ID(), err)
		}
	}
	if _, err := bili.GetDetail(ctx, DetailRequest{Kind: "video", ExternalID: "b23-token"}); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("Bilibili accepted a short-link token: %v", err)
	}
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, item := range []MediaItem{
		{ID: "yt", Kind: "video", Title: "Filename", Creator: "Local creator", PosterKey: "frame:src/yt",
			BackdropKey: "frame:src/yt", ExternalIDsJSON: `{"youtube":"` + youtubeID + `"}`, scrapePending: true},
		{ID: "bili", Kind: "video", Title: "Local title", LocalTitle: true, Overview: "Local overview",
			ExternalIDsJSON: `{"bilibili":"` + biliID + `"}`, scrapePending: true},
		{ID: "movie", Kind: "movie", Title: "Movie title", ExternalIDsJSON: `{"youtube":"` + youtubeID + `"}`, scrapePending: true},
	} {
		if err := db.PutMediaItem(ctx, item); err != nil {
			t.Fatal(err)
		}
	}
	service := NewService(db, nil, registry, nil, ScrapeQueueOptions{Interval: -1})
	var attempted int
	if err := service.ScrapePending(ctx, "", func(p ScanProgress) { attempted = p.ScrapeTotal }); err != nil {
		t.Fatal(err)
	}
	if attempted != 2 || requests.Load() != 2 {
		t.Fatalf("attempted %d items and made %d requests", attempted, requests.Load())
	}
	yt, err := db.GetMediaItem(ctx, "yt")
	if err != nil || yt.scrapePending || yt.Title != "Online YouTube title" || yt.Creator != "Local creator" ||
		yt.Platform != YouTubeID || yt.PosterKey != "https://i.ytimg.com/vi/"+youtubeID+"/hqdefault.jpg" ||
		yt.PosterKey != yt.BackdropKey || yt.SourceURL != "https://www.youtube.com/watch?v="+youtubeID {
		t.Fatalf("YouTube result: %+v, %v", yt, err)
	}
	bv, err := db.GetMediaItem(ctx, "bili")
	if err != nil || bv.scrapePending || bv.Title != "Local title" || bv.Creator != "线上作者" || bv.Overview != "Local overview" ||
		bv.Platform != BilibiliID || bv.Year != 2026 || bv.PosterKey != "https://i0.hdslb.com/cover.webp" || bv.PosterKey != bv.BackdropKey ||
		decodeExternalIDs(bv.ExternalIDsJSON)[BilibiliID] != biliID {
		t.Fatalf("Bilibili result: %+v, %v", bv, err)
	}
	movie, err := db.GetMediaItem(ctx, "movie")
	if err != nil || !movie.scrapePending || movie.Title != "Movie title" || movie.Creator != "" || movie.PosterKey != "" {
		t.Fatalf("movie was changed: %+v, %v", movie, err)
	}
	if err := service.Rematch(ctx, yt.ID, YouTubeID, youtubeID, true); err != nil {
		t.Fatal(err)
	}
	yt, err = db.GetMediaItem(ctx, "yt")
	if err != nil || !yt.ScrapeLocked || yt.Creator != "Online channel" {
		t.Fatalf("manual rematch failed to replace creator: %+v, %v", yt, err)
	}
}

func TestBilibiliScraperAPIFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"code":-404,"message":"Video missing"}`)
	}))
	defer server.Close()
	bili, err := NewBilibiliScraper(WebVideoScraperOptions{BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bili.GetDetail(t.Context(), DetailRequest{Kind: "video", ExternalID: "BV1ab2cD3eFg"}); err == nil || !strings.Contains(err.Error(), "-404") {
		t.Fatalf("expected nonzero Bilibili API code to fail: %v", err)
	}
}

func TestWebVideoScrapersUnescapeHTMLEntities(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/view":
			io.WriteString(w, `{"code":0,"data":{"title":"AI &amp; &quot;全双工&quot;","desc":"今天还是&quot;你说一句、它答一句&quot;。","pic":"https://i0.hdslb.com/cover.webp","owner":{"name":"UP &amp; Lab"},"pubdate":1768089600}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	bili, err := NewBilibiliScraper(WebVideoScraperOptions{BaseURL: server.URL, Client: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	det, err := bili.GetDetail(t.Context(), DetailRequest{Kind: "video", ExternalID: "BV1ab2cD3eFg"})
	if err != nil {
		t.Fatal(err)
	}
	if det.Title != `AI & "全双工"` || det.Overview != `今天还是"你说一句、它答一句"。` || det.Creator != "UP & Lab" {
		t.Fatalf("expected HTML entities unescaped, got %+v", det)
	}
}
