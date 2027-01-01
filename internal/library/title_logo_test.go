package library

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestTMDBTitleLogo(t *testing.T) {
	// Check the HTTP and saved JSON contracts separately from rendering. A
	// mirror can omit images or return an unfiltered list for any locale.
	for _, tc := range []struct {
		name, kind, language, logos, want string
	}{
		{"user gets the highest rated localized movie logo", "movie", "zh-TW", `[
			{"iso_639_1":"en","file_path":"/english.png","vote_average":10},
			{"iso_639_1":"zh","file_path":"/small.png","vote_average":5},
			{"iso_639_1":"zh","file_path":"/local.png","vote_average":8},
			{"iso_639_1":"zh","file_path":"//other.org/bad.png","vote_average":9}]`, "/local.png"},
		{"user gets an English series logo if no Japanese image exists", "series", "ja-JP", `[
			{"iso_639_1":null,"file_path":"/symbol.png"},
			{"iso_639_1":"en","file_path":"/show.png"}]`, "/show.png"},
		{"user can see an untagged logo with the default language", "movie", "", `[
			{"iso_639_1":"zh","file_path":"/../bad.png"},
			{"iso_639_1":null,"file_path":"/symbol.png"}]`, "/symbol.png"},
		{"user retains a text title when all paths are unsafe or unrelated", "movie", "en-US", `[
			{"iso_639_1":"fr","file_path":"/fr.png"},
			{"iso_639_1":"en","file_path":"/bad.png?token=x"},
			{"iso_639_1":"en","file_path":"/broken.html"}]`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a mirror serving the requested language and its fallback images.
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if r.URL.Path != "/"+map[string]string{"movie": "movie", "series": "tv"}[tc.kind]+"/8" {
					http.NotFound(w, r)
					return
				}
				lang, _, _ := strings.Cut(q.Get("language"), "-")
				languages := strings.Split(q.Get("include_image_language"), ",")
				if !slices.Contains(strings.Split(q.Get("append_to_response"), ","), "images") ||
					!slices.Contains(languages, lang) || !slices.Contains(languages, "en") || !slices.Contains(languages, "null") {
					t.Errorf("missing logo language options for %q", lang)
				}
				fmt.Fprintf(w, `{"id":8,"title":"City","images":{"logos":%s}}`, tc.logos)
			}))
			defer srv.Close()
			p, err := NewTMDB(TMDBOptions{APIKey: "test", BaseURL: srv.URL, ImageBaseURL: "https://images.example.org/t/p"})
			if err != nil {
				t.Fatal(err)
			}
			// When the user retrieves a film or series from TMDB.
			d, err := p.GetDetail(t.Context(), DetailRequest{Kind: tc.kind, ExternalID: "8", Language: tc.language})
			if err != nil {
				t.Fatal(err)
			}
			// Then the artwork is independent of the searchable title and uses the configured CDN.
			raw, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				LogoURL string `json:"logoUrl"`
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			want := tc.want
			if want != "" {
				want = "https://images.example.org/t/p/w500" + want
			}
			if d.Title != "City" || got.LogoURL != want {
				t.Fatalf("got %s, want title City and logo %q", raw, want)
			}
		})
	}
}

func TestTitleLogoLibrary(t *testing.T) {
	t.Run("user opens an older movie and keeps its localized logo until correcting the match", func(t *testing.T) {
		// Given an already scraped movie from a library saved before logo support.
		ctx := t.Context()
		db := openWorkTest(t, ":memory:")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/movie/7":
				lang, _, _ := strings.Cut(r.URL.Query().Get("language"), "-")
				fmt.Fprintf(w, `{"id":7,"title":"City","images":{"logos":[{"iso_639_1":%q,"file_path":"/%s.png"}]}}`, lang, lang)
			case "/movie/8":
				fmt.Fprint(w, `{"id":8,"title":"River","images":{"logos":[]}}`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		p, err := NewTMDB(TMDBOptions{APIKey: "test", BaseURL: srv.URL})
		if err != nil {
			t.Fatal(err)
		}
		reg := new(ScraperRegistry)
		if err := reg.RegisterProvider(p); err != nil {
			t.Fatal(err)
		}
		q := NewScrapeQueue(db, reg, ScrapeQueueOptions{Language: "zh-CN", Interval: -1})
		item := MediaItem{ID: "film", Kind: "movie", Title: "City", ExternalIDsJSON: `{"tmdb":"7"}`,
			Overview: "城市", PosterKey: "poster", BackdropKey: "wide", MetadataJSON: `{"scrapeLanguage":"zh-CN","localizedMerge":true,"castMembers":[{"name":"Actor","role":"cast"}]}`}
		if err := db.PutMediaItem(ctx, item); err != nil {
			t.Fatal(err)
		}
		// When the user opens the movie in both languages.
		for _, locale := range []string{"zh-CN", "en-US"} {
			if _, err := q.ScrapeIndexedDetail(ctx, item.ID, locale, 0); err != nil {
				t.Fatal(err)
			}
		}
		// Then the saved work can show either language without losing the other.
		work, err := db.GetWork(ctx, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, lang := range []string{"zh-CN", "en-US"} {
			raw := work.Localized(lang).Item.MetadataJSON
			if DecodeMediaMetadata(raw).LogoURL != "https://image.tmdb.org/t/p/w500/"+lang[:2]+".png" {
				t.Errorf("missing %s logo in %s", lang, raw)
			}
		}
		// When the user corrects the match to a movie with no logo.
		if err := q.Rematch(ctx, item.ID, TMDBID, "8", false); err != nil {
			t.Fatal(err)
		}
		// Then the previous title art is gone from the index and saved translations.
		row, err := db.GetMediaItem(ctx, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		work, err = db.GetWork(ctx, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if row.Title != "River" || DecodeMediaMetadata(row.MetadataJSON).LogoURL != "" || DecodeMediaMetadata(work.Localized("zh-CN").Item.MetadataJSON).LogoURL != "" {
			t.Fatalf("wrong artwork after correction: %+v %+v", row, work)
		}
		if q.NeedsTitleLogo(work, "zh-CN") {
			t.Fatal("reopening a verified logo-less title would start another lookup")
		}
	})
}

func TestTitleLogoBackfillUsesCrossProviderID(t *testing.T) {
	ctx := t.Context()
	db := openWorkTest(t, ":memory:")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/find/tt1234":
			fmt.Fprint(w, `{"movie_results":[{"id":7}]}`)
		case "/movie/7":
			if lang := r.URL.Query().Get("language"); lang != "en-US" {
				t.Errorf("logo requested using %q", lang)
			}
			fmt.Fprint(w, `{"id":7,"title":"City","imdb_id":"tt1234","images":{"logos":[{"iso_639_1":"en","file_path":"/en.png"}]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p, err := NewTMDB(TMDBOptions{APIKey: "test", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	reg := new(ScraperRegistry)
	q := NewScrapeQueue(db, reg, ScrapeQueueOptions{Language: "en-US", Interval: -1})
	meta := MediaMetadata{ScrapeLanguage: "en-US", LocalizedMerge: true, CastMembers: []CastMember{{Name: "Lead"}}}
	item := MediaItem{ID: "film", Kind: "movie", Title: "City", Overview: "City overview", PosterKey: "poster", BackdropKey: "wide",
		ExternalIDsJSON: `{"imdb":"tt1234"}`, MetadataJSON: EncodeMediaMetadata(meta)}
	if err := db.PutMediaItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	saved, err := db.GetWork(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !saved.ScrapeCovers("en-US", nil) || q.NeedsTitleLogo(saved, "en-US") {
		t.Fatal("the original metadata should cover detail without a logo provider")
	}
	if err := reg.RegisterProvider(p); err != nil {
		t.Fatal(err)
	}
	if !q.NeedsTitleLogo(saved, "en-US") {
		t.Error("the linked IMDb ID should make the saved work eligible for a logo lookup")
	}
	work, err := q.ScrapeIndexedDetail(ctx, item.ID, "en-US", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := DecodeMediaMetadata(work.Localized("en-US").Item.MetadataJSON).LogoURL; got != "https://image.tmdb.org/t/p/w500/en.png" {
		t.Fatalf("logo after reopening = %q", got)
	}
	if q.NeedsTitleLogo(work, "en-US") {
		t.Fatal("an updated work should not look up the logo again")
	}
}

func TestLocalTitleLogo(t *testing.T) {
	t.Run("user can scan their own clearlogos without an API key and replace or remove them later", func(t *testing.T) {
		// Given a movie with file-specific artwork and a series with a shared logo.
		ctx, dir := t.Context(), t.TempDir()
		const film, ep = "Film/City.2024.mkv", "Series/Season 1/Show.S01E01.mkv"
		const logo, shared = "Film/City.2024-clearlogo.png", "Series/clearlogo.png"
		for _, file := range []string{film, ep, logo, shared, "Film/clearlogo.png"} {
			writeScanFile(t, dir, file, "initial")
		}
		db := openWorkTest(t, ":memory:")
		p, err := vfs.NewLocal("local", dir)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		if err := db.PutSource(ctx, Source{ID: p.ID(), Kind: "local"}); err != nil {
			t.Fatal(err)
		}
		reg := new(vfs.Registry)
		if err := reg.Register(p); err != nil {
			t.Fatal(err)
		}
		lib := NewService(db, reg, nil, nil, ScrapeQueueOptions{})
		readLogo := func(name string) string {
			t.Helper()
			file, err := db.FindMediaFile(ctx, p.ID(), name)
			if err != nil {
				t.Fatal(err)
			}
			item, err := db.GetMediaItem(ctx, file.ItemID)
			if err != nil {
				t.Fatal(err)
			}
			return DecodeMediaMetadata(item.MetadataJSON).LocalLogoKey
		}
		// When the film and show are scanned.
		if _, err := lib.Scan(ctx, p.ID(), "", nil); err != nil {
			t.Fatal(err)
		}
		// Then the film-specific logo takes priority and the episode uses the series logo.
		old := readLogo(film)
		if !strings.HasPrefix(old, artworkReference(p.ID(), logo)+"?v=") || !strings.HasPrefix(readLogo(ep), artworkReference(p.ID(), shared)+"?v=") {
			t.Fatalf("movie %q, show %q", old, readLogo(ep))
		}
		// When only the artwork changes on disk.
		writeScanFile(t, dir, logo, "new version")
		if err := os.Remove(filepath.Join(dir, shared)); err != nil {
			t.Fatal(err)
		}
		if _, err := lib.Scan(ctx, p.ID(), "", nil); err != nil {
			t.Fatal(err)
		}
		// Then a rescan invalidates the old artwork and clears the deleted one.
		if got := readLogo(film); got == old || got == "" || readLogo(ep) != "" {
			t.Fatalf("movie %q, show %q", got, readLogo(ep))
		}
	})
}
