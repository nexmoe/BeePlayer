package library

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func writeScanFile(t *testing.T, dir, name, content string) {
	t.Helper()
	filename := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestScanIncrementalWithNFOAndManualLock(t *testing.T) {
	const movie = "Unnamed.Movie.2021.[tmdbid=12].mkv"
	const series = "改名片名 {tmdb-45}"
	const season = series + "/第二季"
	const episode = season + "/Different.Name.S02E03.mkv"
	const episodeNFO = season + "/Different.Name.S02E03.nfo"
	const other = season + "/另一个名字第四話.mkv"
	dir := t.TempDir()
	for name, content := range map[string]string{
		movie:                                "movie",
		"Unnamed.Movie.2021.[tmdbid=12].nfo": `<movie><title>斷橋</title><originaltitle>Broken Bridge</originaltitle><year>2021</year><plot>Local plot</plot><uniqueid type="imdb">tt100</uniqueid></movie>`,
		"poster.jpg":                         "poster",
		"fanart.png":                         "backdrop",
		series + "/tvshow.nfo":               `<tvshow><title>夜行列車</title><premiered>2018-02-01</premiered><ratings><rating name="default" default="true"><value>8.2</value></rating></ratings></tvshow>`,
		series + "/poster.png":               "series poster",
		episode:                              "episode text",
		episodeNFO:                           `<episodedetails><title>地鐵</title><season>2</season><episode>3</episode><runtime>42</runtime><aired>2018-04-01</aired></episodedetails>`,
		season + "/Different.Name.S02E03-thumb.jpg": "still",
		other: "another episode",
	} {
		writeScanFile(t, dir, name, content)
	}
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := vfs.NewLocal("scan", dir)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := db.PutSource(ctx, Source{ID: p.ID(), Kind: "local"}); err != nil {
		t.Fatal(err)
	}
	sources := &vfs.Registry{}
	if err := sources.Register(p); err != nil {
		t.Fatal(err)
	}
	service := NewService(db, sources, nil, nil, ScrapeQueueOptions{})
	var callback ScanProgress
	first, err := service.Scan(ctx, p.ID(), "", func(progress ScanProgress) { callback = progress })
	if err != nil || first.Visited != 3 || first.Updated != 3 || len(first.ItemIDs) != 2 || callback != first.ScanProgress {
		t.Fatalf("initial scan %+v callback %+v error %v", first, callback, err)
	}
	film, err := db.FindMediaFile(ctx, p.ID(), movie)
	if err != nil {
		t.Fatal(err)
	}
	filmItem, err := db.GetMediaItem(ctx, film.ItemID)
	if err != nil || filmItem.Title != "斷橋" || filmItem.Year != 2021 || filmItem.Overview != "Local plot" ||
		!strings.HasPrefix(filmItem.PosterKey, artworkReference(p.ID(), "poster.jpg")+"?v=") || !strings.HasPrefix(filmItem.BackdropKey, artworkReference(p.ID(), "fanart.png")+"?v=") ||
		decodeExternalIDs(filmItem.ExternalIDsJSON)["tmdb"] != "12" || decodeExternalIDs(filmItem.ExternalIDsJSON)["imdb"] != "tt100" {
		t.Fatalf("movie %+v %v", filmItem, err)
	}
	show, err := db.FindMediaFile(ctx, p.ID(), episode)
	if err != nil {
		t.Fatal(err)
	}
	showItem, err := db.GetMediaItem(ctx, show.ItemID)
	if err != nil || showItem.Kind != "series" || showItem.Title != "夜行列車" || showItem.Year != 2018 || showItem.Rating != 8.2 ||
		!strings.HasPrefix(showItem.PosterKey, artworkReference(p.ID(), series+"/poster.png")+"?v=") {
		t.Fatalf("series %+v, %v", showItem, err)
	}
	episodes, err := db.ListEpisodes(ctx, show.ItemID)
	if err != nil || len(episodes) != 2 || episodes[0].SeasonNum != 2 || episodes[0].EpisodeNum != 3 ||
		episodes[0].Title != "地鐵" || episodes[0].RuntimeSec != 2520 || !strings.Contains(episodes[0].StillKey, "-thumb.jpg?v=") ||
		episodes[1].EpisodeNum != 4 {
		t.Fatalf("episodes %+v, %v", episodes, err)
	}
	next, err := service.Scan(ctx, p.ID(), "", nil)
	if err != nil || next.Skipped != 3 || next.Updated != 0 {
		t.Fatalf("unchanged scan %+v, %v", next, err)
	}
	writeScanFile(t, dir, episodeNFO, `<episodedetails><title>改名</title><episode>3</episode><season>2</season></episodedetails>`)
	next, err = service.Scan(ctx, p.ID(), "", nil)
	if err != nil || next.Updated != 1 || next.Skipped != 2 {
		t.Fatalf("changed sidecar scan %+v, %v", next, err)
	}
	service.ScrapeQueue.options.Interval = -1
	if err := service.Scrapers.RegisterProvider(scannerScraper{}); err != nil {
		t.Fatal(err)
	}
	if err := service.Rematch(ctx, filmItem.ID, "demo", "new-id", true); err != nil {
		t.Fatal(err)
	}
	writeScanFile(t, dir, movie, "edited length")
	next, err = service.Scan(ctx, p.ID(), "", nil)
	if err != nil || next.Updated != 1 {
		t.Fatalf("changed bytes scan %+v, %v", next, err)
	}
	locked, err := db.GetMediaItem(ctx, filmItem.ID)
	if err != nil || !locked.ScrapeLocked || locked.Title != "Manually matched" ||
		decodeExternalIDs(locked.ExternalIDsJSON)["demo"] != "new-id" || locked.PosterKey != filmItem.PosterKey {
		t.Fatalf("locked metadata changed %+v, %v", locked, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	_, err = service.Scan(cancelled, p.ID(), "", func(ScanProgress) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("scan ignored cancellation: %v", err)
	}
	now := time.Now()
	if err := db.PutWatchProgress(ctx, WatchProgress{MediaKey: show.ID, Watched: true, LastPlayedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutWatchProgress(ctx, WatchProgress{MediaKey: film.ID, PositionSec: 30, LastPlayedAt: now}); err != nil {
		t.Fatal(err)
	}
	resume, err := service.ContinueWatching(ctx, 0)
	if err != nil || len(resume) != 1 || resume[0].Item.ID != film.ItemID {
		t.Fatalf("continue watching %+v, %v", resume, err)
	}
	up, err := service.NextUp(ctx, 0)
	if err != nil || len(up) != 1 || up[0].Episode == nil || up[0].Episode.EpisodeNum != 4 || up[0].File.Path != other {
		t.Fatalf("next up %+v, %v", up, err)
	}
}

type scannerScraper struct{}

func (scannerScraper) ID() string      { return "demo" }
func (scannerScraper) Name() string    { return "Demo" }
func (scannerScraper) Kinds() []string { return []string{"movie"} }
func (scannerScraper) Search(context.Context, ScrapeQuery) ([]ScrapeCandidate, error) {
	return nil, fs.ErrInvalid
}
func (scannerScraper) GetDetail(_ context.Context, request DetailRequest) (ScrapeDetail, error) {
	return ScrapeDetail{ScrapeCandidate: ScrapeCandidate{
		ExternalID: request.ExternalID, Title: "Manually matched", Overview: "Manual plot",
	}}, nil
}
func (scannerScraper) GetSeason(context.Context, SeasonRequest) ([]ScrapeEpisode, error) {
	return nil, fs.ErrInvalid
}

func TestParseMediaFilenames(t *testing.T) {
	for _, test := range []struct {
		path string
		want ParsedFilename
	}{
		{"Inception (2010) [tmdbid=272].mkv", ParsedFilename{Title: "Inception", Year: 2010, TMDBID: "272"}},
		{"Shows/Folder Alias {tmdb-12345}/Season 02/[Team] Original.S02E05.1080p.mkv", ParsedFilename{Title: "Folder Alias", TMDBID: "12345", Season: 2, Episode: 5, IsEpisode: true}},
		{"剧集/劇名/第兩季/第十二話.mp4", ParsedFilename{Title: "劇名", Season: 2, Episode: 12, IsEpisode: true}},
		{"TV/Show/S00/03 - Extras.mkv", ParsedFilename{Title: "Show", Season: 0, Episode: 3, IsEpisode: true}},
		{"Movie.2024.2160p.WEB-DL.mkv", ParsedFilename{Title: "Movie", Year: 2024}},
		{"Cyberpunk.Edgerunners.S02.1080p.NF.WEB-DL.DUAL.DDP5.1.H.264-FLUX/Cyberpunk.Edgerunners.S02E01.Last.Chance.for.a.Slow.Dance.1080p.NF.WEB-DL.DUAL.DDP5.1.H.264-FLUX.mkv", ParsedFilename{Title: "Cyberpunk Edgerunners", Season: 2, Episode: 1, IsEpisode: true}},
		{"Severance.Season.2.2160p.WEB-DL/03.mkv", ParsedFilename{Title: "Severance", Season: 2, Episode: 3, IsEpisode: true}},
		{"进击的巨人.第2季.1080p/01.mkv", ParsedFilename{Title: "进击的巨人", Season: 2, Episode: 1, IsEpisode: true}},
	} {
		if got := ParseFilename(test.path); got != test.want {
			t.Errorf("%s: %+v, want %+v", test.path, got, test.want)
		}
	}
}

func TestScanMediaServerVersionsAndArtwork(t *testing.T) {
	ctx := t.Context()
	var art bytes.Buffer
	if err := png.Encode(&art, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	var movieMulti atomic.Bool
	var episodeSingle atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "test-token" {
			t.Error("missing server authentication")
		}
		switch r.URL.Path {
		case "/Users/user/Views":
			fmt.Fprint(w, `{"Items":[{"Id":"library","Name":"Library","IsFolder":true,"CollectionType":"mixed"}]}`)
		case "/Users/user/Items":
			switch r.URL.Query().Get("ParentId") {
			case "library":
				fmt.Fprint(w, `{"Items":[
					{"Id":"movie","Name":"A Film","Type":"Movie","MediaType":"Video","Overview":"Film plot","CommunityRating":8.4,"ImageTags":{"Primary":"film"},"BackdropImageTags":["film"]},
					{"Id":"show","Name":"A Show","Type":"Series","Overview":"Series plot","CommunityRating":7.9,"ImageTags":{"Primary":"series"},"BackdropImageTags":["series"]}]}`)
			case "show":
				fmt.Fprint(w, `{"Items":[{"Id":"season","Name":"Season 2","Type":"Season"}]}`)
			case "season":
				fmt.Fprint(w, `{"Items":[{"Id":"episode","Name":"The Third Episode","Type":"Episode","MediaType":"Video",
					"SeriesName":"A Show","SeriesId":"show","IndexNumber":3,"ParentIndexNumber":2,
					"Overview":"Episode plot","ImageTags":{"Primary":"still"},"SeriesPrimaryImageTag":"series"}]}`)
			default:
				http.NotFound(w, r)
			}
		case "/Items/movie/PlaybackInfo", "/Items/episode/PlaybackInfo":
			const hd = `{"Id":"hd","Name":"HD","Container":"mkv","Size":100,"RunTimeTicks":1800000000}`
			const sd = `{"Id":"sd","Name":"SD","Container":"mp4","Size":50,"RunTimeTicks":1795000000}`
			if r.URL.Path == "/Items/movie/PlaybackInfo" && !movieMulti.Load() {
				fmt.Fprintf(w, `{"MediaSources":[%s]}`, hd)
			} else if r.URL.Path == "/Items/episode/PlaybackInfo" && episodeSingle.Load() {
				fmt.Fprintf(w, `{"MediaSources":[%s]}`, sd)
			} else {
				fmt.Fprintf(w, `{"MediaSources":[%s,%s]}`, hd, sd)
			}
		case "/Items/movie/Images/Primary", "/Items/movie/Images/Backdrop/0", "/Items/show/Images/Primary",
			"/Items/show/Images/Backdrop/0", "/Items/episode/Images/Primary":
			http.ServeContent(w, r, "image.png", time.Time{}, bytes.NewReader(art.Bytes()))
		default:
			t.Errorf("unexpected server request: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	newProvider := func() *vfs.Jellyfin {
		provider, err := vfs.NewJellyfin(vfs.JellyfinConfig{ID: "source", URL: server.URL, Token: "test-token", UserID: "user"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { provider.Close() })
		return provider
	}
	provider := newProvider()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.PutSource(ctx, Source{ID: provider.ID(), Kind: string(provider.Kind())}); err != nil {
		t.Fatal(err)
	}
	s := Scanner{DB: db}
	if result, err := s.Scan(ctx, provider, "", nil); err != nil || result.Updated != 2 || len(result.ItemIDs) != 2 {
		t.Fatalf("scan %+v, %v", result, err)
	}
	single, err := db.FindMediaFile(ctx, "source", "movie")
	if err != nil || single.DisplayName != "HD" || single.DurationSec != 180 || single.Size != 100 {
		t.Fatalf("single version %+v, %v", single, err)
	}
	if err := db.PutWatchProgress(ctx, WatchProgress{MediaKey: single.ID, PositionSec: 20}); err != nil {
		t.Fatal(err)
	}
	movieMulti.Store(true)
	provider = newProvider()
	for range 2 {
		if _, err := s.Scan(ctx, provider, "", nil); err != nil {
			t.Fatal(err)
		}
		files, err := db.ListMediaFiles(ctx, "source")
		if err != nil || len(files) != 4 {
			t.Fatalf("versions %+v, %v", files, err)
		}
		for i, file := range files {
			_, hd := strings.CutSuffix(file.Path, "/version/hd/HD.mkv")
			if hd && (file.DisplayName != "HD" || file.Size != 100 || file.DurationSec != 180) ||
				!hd && (file.DisplayName != "SD" || file.Size != 50 || file.DurationSec != 179.5) {
				t.Errorf("incorrect file metadata %+v", file)
			}
			if i/2 == 0 && (file.EpisodeID == "" || file.EpisodeID != files[0].EpisodeID || file.ItemID != files[0].ItemID) ||
				i/2 == 1 && (file.EpisodeID != "" || file.ItemID != single.ItemID) {
				t.Errorf("incorrect grouping %+v", file)
			}
		}
	}
	migrated, err := db.FindMediaFile(ctx, "source", "movie/version/hd/HD.mkv")
	if err != nil || migrated.ID != single.ID {
		t.Fatalf("default version lost file identity: %+v, %v", migrated, err)
	}
	if progress, err := db.GetWatchProgress(ctx, migrated.ID); err != nil || progress.PositionSec != 20 {
		t.Fatalf("default version lost progress: %+v, %v", progress, err)
	}
	movie, err := db.GetMediaItem(ctx, single.ItemID)
	if err != nil || movie.Overview != "Film plot" || movie.Rating != 8.4 || movie.ScrapePending() ||
		movie.PosterKey != "vfs:source/movie/image/primary" || movie.BackdropKey != "vfs:source/movie/image/backdrop" {
		t.Fatalf("movie %+v, %v", movie, err)
	}
	file, err := db.FindMediaFile(ctx, "source", "episode/version/sd/SD.mp4")
	if err != nil {
		t.Fatal(err)
	}
	show, err := db.GetMediaItem(ctx, file.ItemID)
	if err != nil || show.Overview != "Series plot" || show.Rating != 7.9 || show.ScrapePending() ||
		show.PosterKey != "vfs:source/show/image/primary" || show.BackdropKey != "vfs:source/show/image/backdrop" {
		t.Fatalf("show %+v, %v", show, err)
	}
	episode, err := db.GetEpisode(ctx, file.EpisodeID)
	if err != nil || episode.Overview != "Episode plot" || episode.SeasonNum != 2 || episode.EpisodeNum != 3 ||
		episode.StillKey != "vfs:source/episode/image/primary" {
		t.Fatalf("episode %+v, %v", episode, err)
	}
	var sources vfs.Registry
	if err := sources.Register(provider); err != nil {
		t.Fatal(err)
	}
	cache, err := OpenArtworkCache(ArtworkOptions{Directory: t.TempDir(), Sources: &sources})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{movie.PosterKey, movie.BackdropKey, show.PosterKey, show.BackdropKey, episode.StillKey} {
		data, err := cache.Get(ctx, key, ArtworkOriginal)
		if err != nil || !bytes.Equal(data, art.Bytes()) {
			t.Fatalf("artwork %s: %v", key, err)
		}
	}
	episodeSingle.Store(true)
	if _, err := s.Scan(ctx, newProvider(), "", nil); err != nil {
		t.Fatal(err)
	}
	retired, err := db.FindMediaFile(ctx, "source", "episode/version/hd/HD.mkv")
	if err != nil || retired.ItemID != "" || retired.EpisodeID != "" {
		t.Fatalf("retired version remained attached: %+v, %v", retired, err)
	}
}

func TestScanIncrementalPluginCatalog(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.PutSource(ctx, Source{ID: "plug", Kind: string(vfs.SourcePlugin), Name: "Catalog"}); err != nil {
		t.Fatal(err)
	}

	entries := []vfs.Entry{
		{Path: "a", Name: "Film A", MediaKind: "movie", ETag: "etag-a1", ArtworkURL: "https://img.example/a.jpg",
			Classification: &vfs.PluginClassification{Provider: "p", Name: "Catalog", Categories: []vfs.PluginLibraryField{{ID: "vod", Label: "VOD"}}}},
		{Path: "b", Name: "Film B", MediaKind: "movie", ETag: "etag-b1", ArtworkURL: "https://img.example/b.jpg",
			Classification: &vfs.PluginClassification{Provider: "p", Name: "Catalog", Filters: []vfs.PluginLibraryFilter{{PluginLibraryField: vfs.PluginLibraryField{ID: "site", Label: "Site"}, Values: []string{"Site1"}}}}},
		{Path: "legacy", Name: "Legacy Film", MediaKind: "movie"},
	}
	metaCalls := 0
	provider, err := vfs.NewPluginSource(vfs.PluginSourceOptions{
		ID: "plug", Name: "Catalog",
		HasMetadata: func() bool { return true },
		List: func(context.Context, string) ([]vfs.Entry, error) {
			return slices.Clone(entries), nil
		},
		Stat: func(_ context.Context, p string) (vfs.Entry, error) {
			return vfs.Entry{Path: p}, nil
		},
		GetMetadata: func(_ context.Context, p string) (vfs.PluginMetadata, error) {
			metaCalls++
			return vfs.PluginMetadata{Title: path.Base(p), Year: 2026}, nil
		},
		ResolveStream: func(context.Context, string) (vfs.PluginStream, error) {
			return vfs.PluginStream{URL: "https://media.example/play.m3u8", Direct: true}, nil
		},
		AllowsURL: func(string) bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}

	s := Scanner{DB: db}
	first, err := s.Scan(ctx, provider, "", nil)
	if err != nil || first.Updated != 3 || first.Skipped != 0 || metaCalls != 3 {
		t.Fatalf("first scan: %+v metaCalls=%d err=%v", first, metaCalls, err)
	}

	// Rescanning unchanged entries skips those with stable ETags without calling
	// GetMetadata, while legacy entries without ETag/ModTime still refresh.
	metaCalls = 0
	second, err := s.Scan(ctx, provider, "", nil)
	if err != nil || second.Updated != 1 || second.Skipped != 2 || metaCalls != 1 {
		t.Fatalf("second scan: %+v metaCalls=%d err=%v", second, metaCalls, err)
	}

	// Changing ETag on A, changing Classification filter values on B (same ETag),
	// and adding a new entry C updates exactly the changed/new entries.
	entries[0].ETag = "etag-a2"
	entries[1].Classification = &vfs.PluginClassification{Provider: "p", Name: "Catalog",
		Filters: []vfs.PluginLibraryFilter{{PluginLibraryField: vfs.PluginLibraryField{ID: "site", Label: "Site"}, Values: []string{"Site1", "Site2"}}}}
	entries = append(entries, vfs.Entry{Path: "c", Name: "Film C", MediaKind: "movie", ETag: "etag-c1"})
	metaCalls = 0
	third, err := s.Scan(ctx, provider, "", nil)
	if err != nil || third.Updated != 4 || third.Skipped != 0 || metaCalls != 4 {
		t.Fatalf("third scan: %+v metaCalls=%d err=%v", third, metaCalls, err)
	}

	// A follow-up rescan skips all three tagged entries (A, B, C) and only refreshes legacy.
	metaCalls = 0
	fourth, err := s.Scan(ctx, provider, "", nil)
	if err != nil || fourth.Updated != 1 || fourth.Skipped != 3 || metaCalls != 1 {
		t.Fatalf("fourth scan: %+v metaCalls=%d err=%v", fourth, metaCalls, err)
	}
}

func TestPluginScannerRetriesTransientSectionFailure(t *testing.T) {
	ctx := t.Context()
	newDB := func(t *testing.T, id string) *DB {
		t.Helper()
		db, err := Open(ctx, ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		if err := db.PutSource(ctx, Source{ID: id, Kind: "plugin", Name: "OnlineCatalog", ScanEnabled: true}); err != nil {
			t.Fatal(err)
		}
		return db
	}

	t.Run("recovers when failed section succeeds after sibling sections", func(t *testing.T) {
		db := newDB(t, "plugin-retry-ok")
		var movieCalls int
		provider, err := vfs.NewPluginSource(vfs.PluginSourceOptions{
			ID:   "plugin-retry-ok",
			Name: "OnlineCatalog",
			List: func(context.Context, string) ([]vfs.Entry, error) { return nil, nil },
			ListForScan: func(_ context.Context, p string) ([]vfs.Entry, error) {
				switch p {
				case "":
					return []vfs.Entry{
						{Path: "movies", Name: "电影", IsDir: true},
						{Path: "series", Name: "剧集", IsDir: true},
					}, nil
				case "movies":
					movieCalls++
					if movieCalls == 1 {
						return nil, errors.New("站点暂时无法访问，请稍后重试")
					}
					return []vfs.Entry{{Path: "movies/a", Name: "Film A", MediaKind: "movie", ETag: "m1"}}, nil
				case "series":
					return []vfs.Entry{{Path: "series/s1", Name: "Show S1", MediaKind: "video", ETag: "s1"}}, nil
				default:
					return nil, nil
				}
			},
			Stat: func(_ context.Context, p string) (vfs.Entry, error) { return vfs.Entry{Path: p, Name: p}, nil },
			ResolveStream: func(context.Context, string) (vfs.PluginStream, error) {
				return vfs.PluginStream{URL: "https://media.example/play.m3u8", Direct: true}, nil
			},
			AllowsURL: func(string) bool { return true },
		})
		if err != nil {
			t.Fatal(err)
		}
		s := Scanner{DB: db}
		res, err := s.Scan(ctx, provider, "", nil)
		if err != nil {
			t.Fatalf("expected transient section failure to recover, got err=%v", err)
		}
		if movieCalls != 2 || res.Updated != 2 {
			t.Fatalf("movieCalls=%d res=%+v", movieCalls, res)
		}
	})

	t.Run("reports display section label when section still fails on retry", func(t *testing.T) {
		db := newDB(t, "plugin-retry-fail")
		var movieCalls int
		cause := errors.New("站点暂时无法访问，请稍后重试")
		provider, err := vfs.NewPluginSource(vfs.PluginSourceOptions{
			ID:   "plugin-retry-fail",
			Name: "OnlineCatalog",
			List: func(context.Context, string) ([]vfs.Entry, error) { return nil, nil },
			ListForScan: func(_ context.Context, p string) ([]vfs.Entry, error) {
				switch p {
				case "":
					return []vfs.Entry{
						{Path: "movies", Name: "电影", IsDir: true},
						{Path: "series", Name: "剧集", IsDir: true},
					}, nil
				case "movies":
					movieCalls++
					return nil, cause
				case "series":
					return []vfs.Entry{{Path: "series/s1", Name: "Show S1", MediaKind: "video", ETag: "s1"}}, nil
				default:
					return nil, nil
				}
			},
			Stat: func(_ context.Context, p string) (vfs.Entry, error) { return vfs.Entry{Path: p, Name: p}, nil },
			ResolveStream: func(context.Context, string) (vfs.PluginStream, error) {
				return vfs.PluginStream{URL: "https://media.example/play.m3u8", Direct: true}, nil
			},
			AllowsURL: func(string) bool { return true },
		})
		if err != nil {
			t.Fatal(err)
		}
		s := Scanner{DB: db}
		res, err := s.Scan(ctx, provider, "", nil)
		if !errors.Is(err, cause) || err.Error() != "电影: 站点暂时无法访问，请稍后重试" {
			t.Fatalf("unexpected scan error: %v", err)
		}
		if movieCalls != 2 || res.Updated != 1 {
			t.Fatalf("movieCalls=%d res=%+v", movieCalls, res)
		}
	})

	t.Run("does not retry when all sections fail offline", func(t *testing.T) {
		db := newDB(t, "plugin-offline")
		calls := map[string]int{}
		cause := errors.New("站点暂时无法访问，请稍后重试")
		provider, err := vfs.NewPluginSource(vfs.PluginSourceOptions{
			ID:   "plugin-offline",
			Name: "OnlineCatalog",
			List: func(context.Context, string) ([]vfs.Entry, error) { return nil, nil },
			ListForScan: func(_ context.Context, p string) ([]vfs.Entry, error) {
				if p == "" {
					return []vfs.Entry{
						{Path: "movies", Name: "电影", IsDir: true},
						{Path: "series", Name: "剧集", IsDir: true},
					}, nil
				}
				calls[p]++
				return nil, cause
			},
			Stat: func(_ context.Context, p string) (vfs.Entry, error) { return vfs.Entry{Path: p, Name: p}, nil },
			ResolveStream: func(context.Context, string) (vfs.PluginStream, error) {
				return vfs.PluginStream{URL: "https://media.example/play.m3u8", Direct: true}, nil
			},
			AllowsURL: func(string) bool { return true },
		})
		if err != nil {
			t.Fatal(err)
		}
		s := Scanner{DB: db}
		_, err = s.Scan(ctx, provider, "", nil)
		if !errors.Is(err, cause) || err.Error() != "电影: 站点暂时无法访问，请稍后重试" {
			t.Fatalf("unexpected offline scan error: %v", err)
		}
		if calls["movies"] != 1 || calls["series"] != 1 {
			t.Fatalf("expected no retries when offline, calls=%v", calls)
		}
	})
}

func TestContinueWatchingDeduplicatesSeriesAndNextUpRecency(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := &Service{DB: db}

	source := Source{ID: "src-local", Kind: "local", Name: "Local"}
	series := MediaItem{ID: "series-conan", Kind: "series", Title: "名侦探柯南"}
	movie := MediaItem{ID: "movie-other", Kind: "movie", Title: "Other Movie"}
	if err := db.PutSource(ctx, source); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaItem(ctx, series); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaItem(ctx, movie); err != nil {
		t.Fatal(err)
	}
	movieFile := MediaFile{ID: "file-movie", SourceID: source.ID, ItemID: movie.ID, Path: "Other.mp4"}
	if err := db.PutMediaFile(ctx, movieFile); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := db.PutWatchProgress(ctx, WatchProgress{
		MediaKey: movieFile.ID, PositionSec: 300, DurationSec: 3600, LastPlayedAt: now.Add(-2 * time.Hour), UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	// Add 4 in-progress episodes of the same series, with ep 966 most recently played.
	for i, epNum := range []int{960, 964, 965, 966} {
		ep := Episode{ID: fmt.Sprintf("ep-%d", epNum), SeriesID: series.ID, SeasonNum: 1, EpisodeNum: epNum}
		file := MediaFile{ID: fmt.Sprintf("file-%d", epNum), SourceID: source.ID, ItemID: series.ID, EpisodeID: ep.ID, Path: fmt.Sprintf("Conan.S01E%d.mp4", epNum)}
		if err := db.PutEpisode(ctx, ep); err != nil {
			t.Fatal(err)
		}
		if err := db.PutMediaFile(ctx, file); err != nil {
			t.Fatal(err)
		}
		playedAt := now.Add(time.Duration(i-4) * 10 * time.Minute)
		if err := db.PutWatchProgress(ctx, WatchProgress{
			MediaKey: file.ID, PositionSec: 1200, DurationSec: 1440, LastPlayedAt: playedAt, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Limit=2 must still include the other movie instead of filling up with older Conan episodes.
	resume, err := service.ContinueWatching(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(resume) != 2 {
		t.Fatalf("ContinueWatching(limit=2) = %d items, want 2: %+v", len(resume), resume)
	}
	if resume[0].Item.ID != series.ID || resume[0].Episode == nil || resume[0].Episode.EpisodeNum != 966 {
		t.Fatalf("resume[0] = %+v, want Conan E966", resume[0])
	}
	if resume[1].Item.ID != movie.ID {
		t.Fatalf("resume[1] = %+v, want Other Movie", resume[1])
	}

	// Mark E966 watched and add E967 -> NextUp carries E966's recency timestamp.
	ep967 := Episode{ID: "ep-967", SeriesID: series.ID, SeasonNum: 1, EpisodeNum: 967}
	file967 := MediaFile{ID: "file-967", SourceID: source.ID, ItemID: series.ID, EpisodeID: ep967.ID, Path: "Conan.S01E967.mp4"}
	if err := db.PutEpisode(ctx, ep967); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaFile(ctx, file967); err != nil {
		t.Fatal(err)
	}
	watchedAt := now.Add(-time.Minute)
	if err := db.PutWatchProgress(ctx, WatchProgress{
		MediaKey: "file-966", PositionSec: 1440, DurationSec: 1440, Watched: true, LastPlayedAt: watchedAt, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	up, err := service.NextUp(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(up) != 1 || up[0].Episode == nil || up[0].Episode.EpisodeNum != 967 || !up[0].Progress.LastPlayedAt.Equal(watchedAt) {
		t.Fatalf("NextUp = %+v, want E967 with recency %v", up, watchedAt)
	}
}
