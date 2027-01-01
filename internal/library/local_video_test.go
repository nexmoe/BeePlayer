package library

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestPersonalVideoFilenameClassification(t *testing.T) {
	personal := []string{
		"Cap 2026-10-01 at 10.15.20.mp4",
		"Desktop 2026.10.02 - 09.12.30.01.mp4",
		"Demo - Product Walkthrough (Window) 2026-10-03 05.30 PM (1).mp4",
		"产品入门演示_20261004112030.mp4",
		"ScreenRecording_10-05-2026 14-20-10_1.MP4",
		"ScreenRecording_10-06-2026 19-10-05_1.MP4",
		"ScreenRecording_10-07-2026 12-15-00_1.MP4",
		"Weixin Videos2026-10-08_120000_001.mp4",
		"clip_1_0001-0045_a1b2c3d4e5f6.mp4",
		"clip_2_0100-0130_112233445566.mp4",
		"export-1760000000000.mp4",
		"export-1760000000000_compressed.mp4",
		"capture-20261009-093000.mp4",
		"团队分享回放_20261010150000.mp4",
		"屏幕录制 (Window) 2026-10-11 04.15 PM.mp4",
		"IMG_4821.MOV",
		"VID_20260501_093012.mp4",
		"DJI_0104.MP4",
		"RPReplay_Final1720001234.MP4",
		"录屏 2026-01-01.mov",
	}
	for _, name := range personal {
		if !isPersonalVideoFilename(name) {
			t.Errorf("expected %q to be classified as personal video", name)
		}
	}

	movies := []string{
		"Inception (2010).mkv",
		"2001 A Space Odyssey (1968).mkv",
		"1917.2019.2160p.BluRay.x265.mkv",
		"红辣椒 (2006).mp4",
		"Paprika.2006.2160p.UHD.BluRay.HDR.DV.x265.10bit.TrueHD.7.1.Atmos.mkv",
		"BladeRunner2049.mkv",
		"Interstellar.mkv",
		"Northern Lights.mp4",
	}
	for _, name := range movies {
		if isPersonalVideoFilename(name) {
			t.Errorf("did not expect movie %q to be classified as personal video", name)
		}
	}
}

func TestScanClassifiesPersonalVideosSeparatelyFromMovies(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	dir := t.TempDir()
	const (
		recA        = "ScreenRecording_10-07-2026 12-15-00_1.MP4"
		recB        = "ScreenRecording_10-07-2026 13-45-00_1.MP4"
		capFile     = "Cap 2026-10-01 at 10.15.20.mp4"
		guideFile   = "使用指南.mp4"
		randomClip  = "a1B2c3D4e5F6g7H8.mp4"
		verticalVid = "竖屏演示.mp4"
		realMovie   = "红辣椒 (2006).mp4"
		shortFilm   = "Pixar Short (2016).mp4"
		nfoClip     = "Archive 2026-01-01.mp4"
		nfoClipSide = "Archive 2026-01-01.nfo"
	)
	for _, name := range []string{recA, recB, capFile, guideFile, randomClip, verticalVid, realMovie, shortFilm, nfoClip} {
		writeScanFile(t, dir, name, "media")
	}
	writeScanFile(t, dir, nfoClipSide, `<movie><title>Archive Documentary</title><year>2026</year></movie>`)

	source, err := vfs.NewLocal("downloads", dir)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if err := db.PutSource(ctx, Source{ID: source.ID(), Kind: "local", Name: "Downloads/Videos", ScanEnabled: true}); err != nil {
		t.Fatal(err)
	}

	scanner := &Scanner{
		DB: db,
		Probe: func(_ context.Context, _ vfs.Provider, entry vfs.Entry) (*ProbedMedia, error) {
			switch entry.Path {
			case recA, recB:
				return &ProbedMedia{Width: 1170, Height: 2532, DurationSec: 4.5, VideoCodec: "hevc"}, nil
			case capFile:
				return &ProbedMedia{Width: 3840, Height: 2160, DurationSec: 23.5, VideoCodec: "h264"}, nil
			case guideFile:
				return &ProbedMedia{Width: 1280, Height: 720, DurationSec: 138.7, VideoCodec: "h264"}, nil
			case randomClip:
				return &ProbedMedia{Width: 1280, Height: 720, DurationSec: 14.9, VideoCodec: "h264"}, nil
			case verticalVid:
				return &ProbedMedia{Width: 1080, Height: 1920, DurationSec: 2400, VideoCodec: "h264"}, nil
			case realMovie:
				return &ProbedMedia{Width: 1920, Height: 1080, DurationSec: 5400, VideoCodec: "h264"}, nil
			case shortFilm:
				return &ProbedMedia{Width: 1920, Height: 1080, DurationSec: 360, VideoCodec: "h264"}, nil
			case nfoClip:
				return &ProbedMedia{Width: 1920, Height: 1080, DurationSec: 120, VideoCodec: "h264"}, nil
			}
			return nil, nil
		},
	}

	if _, err := scanner.Scan(ctx, source, "", nil); err != nil {
		t.Fatal(err)
	}

	getItem := func(p string) MediaItem {
		t.Helper()
		f, err := db.FindMediaFile(ctx, source.ID(), p)
		if err != nil {
			t.Fatalf("find file %s: %v", p, err)
		}
		it, err := db.GetMediaItem(ctx, f.ItemID)
		if err != nil {
			t.Fatalf("get item %s: %v", p, err)
		}
		return it
	}

	// Screen recordings on the same day must NOT merge into one movie.
	itemA, itemB := getItem(recA), getItem(recB)
	if itemA.ID == itemB.ID {
		t.Fatalf("expected distinct video items for recordings, both got %q", itemA.ID)
	}
	for _, tc := range []struct {
		path, wantTitle string
	}{
		{recA, "ScreenRecording_10-07-2026 12-15-00_1"},
		{recB, "ScreenRecording_10-07-2026 13-45-00_1"},
		{capFile, "Cap 2026-10-01 at 10.15.20"},
		{guideFile, "使用指南"},
		{randomClip, "a1B2c3D4e5F6g7H8"},
		{verticalVid, "竖屏演示"},
	} {
		it := getItem(tc.path)
		if it.Kind != "video" || it.Title != tc.wantTitle || it.Year != 0 || it.Platform != "" || it.Creator != "" ||
			it.ScrapePending() || !strings.HasPrefix(it.PosterKey, "frame:") || it.BackdropKey != it.PosterKey {
			t.Errorf("%s: unexpected personal video item %+v", tc.path, it)
		}
	}

	// Movies with year or explicit NFO remain movies.
	for _, p := range []string{realMovie, shortFilm, nfoClip} {
		it := getItem(p)
		if it.Kind != "movie" {
			t.Errorf("%s: got kind=%q, want movie (%+v)", p, it.Kind, it)
		}
	}
}

func TestUnmatchedLocalMovieDemotesToVideoAndCanRematchToMovie(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	dir := t.TempDir()
	const (
		talkFile   = "公司内部分享会.mp4"
		blurayFile = "Obscure.Film.2026.2160p.BluRay.x265.mkv"
	)
	writeScanFile(t, dir, talkFile, "talk")
	writeScanFile(t, dir, blurayFile, "bluray")

	source, err := vfs.NewLocal("local", dir)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if err := db.PutSource(ctx, Source{ID: source.ID(), Kind: "local", Name: "Local", ScanEnabled: true}); err != nil {
		t.Fatal(err)
	}

	service := NewService(db, nil, nil, nil, ScrapeQueueOptions{Interval: -1})
	if err := service.Sources.Register(source); err != nil {
		t.Fatal(err)
	}
	service.Scanner.Probe = func(_ context.Context, _ vfs.Provider, _ vfs.Entry) (*ProbedMedia, error) {
		return &ProbedMedia{Width: 1920, Height: 1080, DurationSec: 3600, VideoCodec: "h264"}, nil
	}

	// Register a movie scraper that returns 0 matches for auto-scrape,
	// and a real result when explicitly queried for "Inception".
	provider := mergeTestScraper{
		testScraper: testScraper{id: "demo", kind: "movie", search: func(q ScrapeQuery) ([]ScrapeCandidate, error) {
			if strings.EqualFold(q.Title, "Inception") {
				return []ScrapeCandidate{{ExternalID: "inc-1", Title: "Inception", Year: 2010, Overview: "Dreams", PosterURL: "https://img.example/inception.jpg"}}, nil
			}
			return nil, nil
		}},
		detail: ScrapeDetail{
			ScrapeCandidate: ScrapeCandidate{ExternalID: "inc-1", Title: "Inception", Year: 2010, Overview: "Dreams", PosterURL: "https://img.example/inception.jpg"},
			BackdropURL:     "https://img.example/inception-bg.jpg",
		},
	}
	if err := service.Scrapers.RegisterProvider(provider); err != nil {
		t.Fatal(err)
	}

	if _, err := service.Scan(ctx, source.ID(), "", nil); err != nil {
		t.Fatal(err)
	}

	talkFileRow, err := db.FindMediaFile(ctx, source.ID(), talkFile)
	if err != nil {
		t.Fatal(err)
	}
	talkItem, err := db.GetMediaItem(ctx, talkFileRow.ItemID)
	if err != nil {
		t.Fatal(err)
	}
	if talkItem.Kind != "video" || talkItem.ScrapePending() || talkItem.Title != "公司内部分享会" ||
		!strings.HasPrefix(talkItem.PosterKey, "frame:") || talkItem.BackdropKey != talkItem.PosterKey {
		t.Fatalf("expected unmatched local file to demote to video, got %+v", talkItem)
	}

	blurayFileRow, err := db.FindMediaFile(ctx, source.ID(), blurayFile)
	if err != nil {
		t.Fatal(err)
	}
	blurayItem, err := db.GetMediaItem(ctx, blurayFileRow.ItemID)
	if err != nil {
		t.Fatal(err)
	}
	if blurayItem.Kind != "movie" || blurayItem.ScrapePending() {
		t.Fatalf("expected BluRay release to remain movie after 0 matches, got %+v", blurayItem)
	}

	// Users can still search movie metadata on a demoted video and rematch it to a locked movie.
	candidates, err := service.SearchMetadata(ctx, talkItem.ID, "Inception")
	if err != nil || len(candidates) != 1 || candidates[0].ExternalID != "inc-1" {
		t.Fatalf("SearchMetadata on video = %+v, %v", candidates, err)
	}
	if err := service.Rematch(ctx, talkItem.ID, "demo", "inc-1", true); err != nil {
		t.Fatalf("Rematch video -> movie: %v", err)
	}
	promoted, err := db.GetMediaItem(ctx, talkItem.ID)
	if err != nil || promoted.Kind != "movie" || !promoted.ScrapeLocked || promoted.Title != "Inception" ||
		promoted.PosterKey != "https://img.example/inception.jpg" || promoted.Overview != "Dreams" {
		t.Fatalf("expected rematched video to become locked movie, got %+v, %v", promoted, err)
	}

	// Rescanning a modified file must NOT revert a locked manual movie back to video.
	writeScanFile(t, dir, talkFile, "talk updated bytes")
	if _, err := service.Scan(ctx, source.ID(), "", nil); err != nil {
		t.Fatal(err)
	}
	afterRescan, err := db.GetMediaItem(ctx, talkItem.ID)
	if err != nil || afterRescan.Kind != "movie" || !afterRescan.ScrapeLocked || afterRescan.Title != "Inception" {
		t.Fatalf("rescan reverted locked movie: %+v, %v", afterRescan, err)
	}
}

func TestMigrateLocalPersonalVideos(t *testing.T) {
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "library.sqlite")
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := db.PutSource(ctx, Source{ID: "local-dl", Kind: "local", Name: "Downloads/Videos", ScanEnabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutSource(ctx, Source{ID: "vod-plug", Kind: "plugin", Name: "VOD", ScanEnabled: false}); err != nil {
		t.Fatal(err)
	}

	// 1. Two screen recordings collapsed into one legacy movie item, with watch progress.
	collapsed := MediaItem{
		ID: "movie:collapsed", Kind: "movie", Title: "ScreenRecording 10-07", Year: 2026,
		PosterKey: "frame:local-dl/ScreenRecording_10-07-2026%2012-15-00_1.MP4", ExternalIDsJSON: "{}",
		scrapePending: true, AddedAt: now, UpdatedAt: now,
	}
	if err := db.PutMediaItem(ctx, collapsed); err != nil {
		t.Fatal(err)
	}
	f1 := MediaFile{ID: MediaFileID("local-dl", "ScreenRecording_10-07-2026 12-15-00_1.MP4"), ItemID: collapsed.ID, SourceID: "local-dl", Path: "ScreenRecording_10-07-2026 12-15-00_1.MP4", DurationSec: 5.2, Size: 100, ModTime: now}
	f2 := MediaFile{ID: MediaFileID("local-dl", "ScreenRecording_10-07-2026 13-45-00_1.MP4"), ItemID: collapsed.ID, SourceID: "local-dl", Path: "ScreenRecording_10-07-2026 13-45-00_1.MP4", DurationSec: 3.9, Size: 120, ModTime: now}
	if err := db.PutMediaFile(ctx, f1); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaFile(ctx, f2); err != nil {
		t.Fatal(err)
	}
	if err := db.PutWatchProgress(ctx, WatchProgress{MediaKey: f1.ID, PositionSec: 2.5, DurationSec: 5.2, LastPlayedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}

	// 2. Short untagged local movie still pending scrape.
	shortItem := MediaItem{
		ID: "movie:guide", Kind: "movie", Title: "使用指南", PosterKey: "frame:local-dl/guide",
		ExternalIDsJSON: "{}", scrapePending: true, AddedAt: now, UpdatedAt: now,
	}
	if err := db.PutMediaItem(ctx, shortItem); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaFile(ctx, MediaFile{ID: MediaFileID("local-dl", "使用指南.mp4"), ItemID: shortItem.ID, SourceID: "local-dl", Path: "使用指南.mp4", DurationSec: 138.7, Size: 200, ModTime: now}); err != nil {
		t.Fatal(err)
	}

	// 3. Already-scraped 0-match unenriched local video.
	zeroMatch := MediaItem{
		ID: "movie:talk", Kind: "movie", Title: "公司分享", PosterKey: "frame:local-dl/talk",
		ExternalIDsJSON: "{}", scrapePending: false, AddedAt: now, UpdatedAt: now,
	}
	if err := db.PutMediaItem(ctx, zeroMatch); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaFile(ctx, MediaFile{ID: MediaFileID("local-dl", "公司分享.mp4"), ItemID: zeroMatch.ID, SourceID: "local-dl", Path: "公司分享.mp4", DurationSec: 4000, Size: 300, ModTime: now}); err != nil {
		t.Fatal(err)
	}

	// 4. Legitimate movies that must stay Kind="movie": scraped TMDB movie, BluRay release, and plugin VOD movie.
	tmdbMovie := MediaItem{
		ID: "movie:paprika", Kind: "movie", Title: "Paprika", Year: 2006,
		PosterKey: "https://image.tmdb.org/t/p/w780/paprika.jpg", ExternalIDsJSON: `{"tmdb":"4977"}`,
		AddedAt: now, UpdatedAt: now,
	}
	if err := db.PutMediaItem(ctx, tmdbMovie); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaFile(ctx, MediaFile{ID: MediaFileID("local-dl", "Paprika.2006.mkv"), ItemID: tmdbMovie.ID, SourceID: "local-dl", Path: "Paprika.2006.mkv", DurationSec: 5400}); err != nil {
		t.Fatal(err)
	}

	blurayMovie := MediaItem{
		ID: "movie:bluray", Kind: "movie", Title: "Obscure", Year: 2026,
		PosterKey: "frame:local-dl/obscure", ExternalIDsJSON: "{}", AddedAt: now, UpdatedAt: now,
	}
	if err := db.PutMediaItem(ctx, blurayMovie); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaFile(ctx, MediaFile{ID: MediaFileID("local-dl", "Obscure.2026.2160p.BluRay.x265.mkv"), ItemID: blurayMovie.ID, SourceID: "local-dl", Path: "Obscure.2026.2160p.BluRay.x265.mkv", DurationSec: 6000}); err != nil {
		t.Fatal(err)
	}

	pluginMovie := MediaItem{
		ID: "movie:vod", Kind: "movie", Title: "VOD Film", Year: 2026,
		ExternalIDsJSON: "{}", AddedAt: now, UpdatedAt: now,
	}
	if err := db.PutMediaItem(ctx, pluginMovie); err != nil {
		t.Fatal(err)
	}
	if err := db.PutMediaFile(ctx, MediaFile{ID: MediaFileID("vod-plug", "vod/1"), ItemID: pluginMovie.ID, SourceID: "vod-plug", Path: "vod/1"}); err != nil {
		t.Fatal(err)
	}

	// Remove the migration marker and reopen DB to run the one-time migration on legacy data.
	if _, err := db.db.Execute(ctx, "DELETE FROM data_migrations WHERE name=?", localPersonalVideoMigration); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Collapsed recordings were split into 2 distinct video items with preserved watch progress.
	if _, err := db.GetMediaItem(ctx, collapsed.ID); !os.IsNotExist(err) {
		t.Fatalf("expected old collapsed movie row to be deleted, err=%v", err)
	}
	mf1, err := db.FindMediaFile(ctx, "local-dl", f1.Path)
	if err != nil {
		t.Fatal(err)
	}
	mf2, err := db.FindMediaFile(ctx, "local-dl", f2.Path)
	if err != nil {
		t.Fatal(err)
	}
	if mf1.ItemID == mf2.ItemID {
		t.Fatalf("expected split item IDs, both=%q", mf1.ItemID)
	}
	for _, mf := range []MediaFile{mf1, mf2} {
		it, err := db.GetMediaItem(ctx, mf.ItemID)
		if err != nil || it.Kind != "video" || it.Year != 0 || !strings.HasPrefix(it.PosterKey, "frame:") || it.BackdropKey != it.PosterKey {
			t.Fatalf("split item %s: %+v, %v", mf.Path, it, err)
		}
	}
	prog, err := db.GetWatchProgress(ctx, f1.ID)
	if err != nil || prog.PositionSec != 2.5 {
		t.Fatalf("watch progress lost during migration: %+v, %v", prog, err)
	}

	// Short untagged and 0-match unenriched items were demoted to video.
	for _, id := range []string{shortItem.ID, zeroMatch.ID} {
		it, err := db.GetMediaItem(ctx, id)
		if err != nil || it.Kind != "video" || it.ScrapePending() {
			t.Fatalf("expected %s to demote to video, got %+v, %v", id, it, err)
		}
	}

	// Scraped TMDB, BluRay, and plugin movies remain untouched as movies.
	for _, id := range []string{tmdbMovie.ID, blurayMovie.ID, pluginMovie.ID} {
		it, err := db.GetMediaItem(ctx, id)
		if err != nil || it.Kind != "movie" {
			t.Fatalf("expected %s to stay movie, got %+v, %v", id, it, err)
		}
	}
}
