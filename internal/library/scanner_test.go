package library

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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
	} {
		if got := ParseFilename(test.path); got != test.want {
			t.Errorf("%s: %+v, want %+v", test.path, got, test.want)
		}
	}
}
