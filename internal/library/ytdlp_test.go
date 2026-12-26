package library

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"path"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestParseWebVideoFilename(t *testing.T) {
	for _, tt := range []struct {
		name string
		want WebVideoFilename
	}{
		{"Motion Studio 5.1 + Shader Guide for Vector Graphics - Alex Morgan (2160p, av.08, youtube, 1-abCD2eF34) via VidBee.mkv",
			WebVideoFilename{"Motion Studio 5.1 + Shader Guide for Vector Graphics", "Alex Morgan", "youtube", "1-abCD2eF34", "4K", "av.08"}},
		{"光影学院/色彩管理入门：从广色域到色调映射 - 光影学院 (2880p, av01.0.00M.10.0.110.01.01.01.0, BiliBili, BV1ab2cD3eFg) via VidBee.mp4",
			WebVideoFilename{"色彩管理入门：从广色域到色调映射", "光影学院", "bilibili", "BV1ab2cD3eFg", "4K", "av01.0.00m.10.0.110.01.01.01.0"}},
		{"Title [dQw4w9WgXcQ].mkv",
			WebVideoFilename{Title: "Title", Platform: "youtube", VideoID: "dQw4w9WgXcQ"}},
		{"【技术漫谈EP07】为什么？｜甲⧸乙 (BV1ab2cD3eFg).mp4",
			WebVideoFilename{Title: "【技术漫谈EP07】为什么？｜甲⧸乙", Platform: "bilibili", VideoID: "BV1ab2cD3eFg"}},
		{"标题 [BV1ab2cD3eFg].mp4",
			WebVideoFilename{Title: "标题", Platform: "bilibili", VideoID: "BV1ab2cD3eFg"}},
		{"Title - Channel (1080p, avc1.640028).mp4",
			WebVideoFilename{Title: "Title", Creator: "Channel", Platform: "web", Resolution: "1080p", VideoCodec: "avc1.640028"}},
		{"Title (2025) via VidBee.mp4", WebVideoFilename{Title: "Title (2025)", Platform: "web"}},
		{"现代视频编码原理 - 影像周刊MediaLab (1920p, av01.0.08M, BiliBili) via VidBee.f100027.mp4",
			WebVideoFilename{Title: "现代视频编码原理", Creator: "影像周刊MediaLab", Platform: "bilibili", Resolution: "1440p", VideoCodec: "av01.0.08m"}},
		{"音频渲染管线演进？｜ S10E13 - www.xiaoyuzhoufm.com (NAp, NA, generic, abc123def456ghi789jkl012mno3) via VidBee.mp4",
			WebVideoFilename{Title: "音频渲染管线演进？｜ S10E13", Platform: "xiaoyuzhou", VideoID: "abc123def456ghi789jkl012mno3"}},
	} {
		if got, ok := ParseWebVideoFilename(tt.name); !ok || got != tt.want {
			t.Errorf("%q: %+v, detected %t, want %+v", tt.name, got, ok, tt.want)
		}
	}
	for _, suffix := range []string{"[1080p]", "[x265]", "[REMUX]", "[tmdbid=123]", "[BluRay1080p]", "(2025)", "(1080p, x265)"} {
		if got, ok := ParseWebVideoFilename("Movie " + suffix + ".mkv"); ok {
			t.Errorf("%q was classified as web video: %+v", suffix, got)
		}
	}
}

func TestExtractWebVideoOriginAndResolution(t *testing.T) {
	for _, tt := range []struct{ url, platform, id string }{
		{"https://www.youtube.com/watch?v=1-abCD2eF34&list=other", "youtube", "1-abCD2eF34"},
		{"https://youtu.be/dQw4w9WgXcQ?t=30", "youtube", "dQw4w9WgXcQ"},
		{"https://m.youtube.com/shorts/dQw4w9WgXcQ", "youtube", "dQw4w9WgXcQ"},
		{"https://www.bilibili.com/video/BV1ab2cD3eFg/?other=true", "bilibili", "BV1ab2cD3eFg"},
		{"https://b23.tv/short", "bilibili", "short"},
		{"https://www.xiaoyuzhoufm.com/episode/123", "xiaoyuzhou", "123"},
		{"https://www.youtube.com.example.org/watch?v=dQw4w9WgXcQ", "web", ""},
		{"file:///tmp/cover.jpg", "", ""},
	} {
		if platform, id := ExtractPlatformID(tt.url); platform != tt.platform || id != tt.id {
			t.Errorf("%s: got %q/%q, want %q/%q", tt.url, platform, id, tt.platform, tt.id)
		}
	}
	for _, tt := range []struct {
		width, height int
		want          string
	}{
		{3840, 1600, "4K"}, {2160, 2880, "4K"}, {1440, 2560, "1440p"}, {1920, 800, "1080p"}, {0, 720, "720p"}, {0, 0, ""},
	} {
		if got := resolutionLabel(tt.width, tt.height); got != tt.want {
			t.Errorf("%dx%d: got %q, want %q", tt.width, tt.height, got, tt.want)
		}
	}
}

func TestParseYTDLPInfo(t *testing.T) {
	info, err := ParseYTDLPInfo(strings.NewReader(`{
		"id":"BV1ab2cD3eFg","extractor_key":"BiliBili","extractor":"bilibili","title":"标题 2.5｜测试",
		"uploader":"Uploader","channel":"频道","creator":"作者","upload_date":"20260111","description":"介绍",
		"duration":389.84,"thumbnail":"https://i0.hdslb.com/cover.jpg","webpage_url":"https://www.bilibili.com/video/BV1ab2cD3eFg",
		"width":2160,"height":2880,"vcodec":"av01.0","acodec":"mp4a.40.2","tags":["test"],"categories":["Education"]
	}`))
	if err != nil || info.ID != "BV1ab2cD3eFg" || info.ExtractorKey != "BiliBili" || info.Extractor != "bilibili" ||
		info.Title != "标题 2.5｜测试" || info.Uploader != "Uploader" || info.Channel != "频道" || info.Creator != "作者" ||
		info.UploadDate != "20260111" || info.Description != "介绍" || info.Duration != 389.84 || info.Width != 2160 ||
		info.Height != 2880 || info.VCodec != "av01.0" || info.ACodec != "mp4a.40.2" || info.Thumbnail == "" ||
		info.WebpageURL == "" || strings.Join(info.Tags, "") != "test" || strings.Join(info.Categories, "") != "Education" {
		t.Fatalf("unexpected info JSON %+v, %v", info, err)
	}
	for _, malformed := range []string{"null", "[]", `{"title":2}`, `{}{}`} {
		if _, err := ParseYTDLPInfo(strings.NewReader(malformed)); err == nil {
			t.Errorf("accepted %s", malformed)
		}
	}
}

func TestScanWebVideoMetadataAndUpgrade(t *testing.T) {
	const youtube = "Motion Studio 5.1 + Shader Guide - Alex Morgan (2160p, av.08, youtube, 1-abCD2eF34) via VidBee"
	const bili = "光影学院/色彩管理入门：从广色域到色调映射 [BV1ab2cD3eFg]"
	const podcast = "主持人/【技术漫谈EP07】 S10E13"
	const generic = "Exports/Generic - Channel (1080p, avc1.640028)"
	dir := t.TempDir()
	writeScanFile(t, dir, podcast+".mp4", "old episode")
	ctx := t.Context()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	p, err := vfs.NewLocal("vidbee", dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	if err := db.PutSource(ctx, Source{ID: p.ID(), Kind: "local"}); err != nil {
		t.Fatal(err)
	}
	scan := &Scanner{DB: db}
	if _, err := scan.Scan(ctx, p, "", nil); err != nil {
		t.Fatal(err)
	}
	legacy, err := db.FindMediaFile(ctx, p.ID(), podcast+".mp4")
	if err != nil || legacy.EpisodeID == "" {
		t.Fatalf("expected legacy episode: %+v, %v", legacy, err)
	}
	if _, err := db.db.Execute(ctx, "UPDATE media_files SET scan_assets='' WHERE id=?", legacy.ID); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		youtube + ".mkv":      "youtube",
		youtube + ".jpg":      "sidecar",
		bili + ".f100027.mp4": "bilibili",
		bili + ".webp":        "sidecar",
		bili + ".info.json":   `{"title":"Sidecar title","channel":"光影学院","description":"Sidecar plot","upload_date":"20260111","duration":90,"width":2160,"height":2880}`,
		bili + ".nfo":         `<movie><title>本地标题</title><plot>本地简介</plot></movie>`,
		generic + ".mp4":      "generic",
		".vidbee/ignore.mp4":  "hidden", "@eaDir/ignore.mp4": "system",
		"#recycle/ignore.mp4": "system", "$RECYCLE.BIN/ignore.mp4": "system",
	} {
		writeScanFile(t, dir, name, value)
	}
	scan.Probe = func(_ context.Context, _ vfs.Provider, entry vfs.Entry) (*ProbedMedia, error) {
		switch entry.Path {
		case youtube + ".mkv":
			return &ProbedMedia{Description: "Embedded overview", VideoCodec: "av1", AudioCodec: "opus", HDRFormat: "PQ",
				DurationSec: 825, Width: 3840, Height: 2160, HasArtwork: true}, nil
		case bili + ".f100027.mp4":
			return &ProbedMedia{Title: "Embedded title", Artist: "Embedded creator", Description: "Embedded plot", Width: 1920, Height: 1080,
				DurationSec: 42, VideoCodec: "av1", AudioCodec: "aac", HasArtwork: true}, nil
		case podcast + ".mp4":
			return &ProbedMedia{SourceURL: "https://www.xiaoyuzhoufm.com/episode/123", HasArtwork: true}, nil
		}
		return nil, nil
	}
	result, err := scan.Scan(ctx, p, "", nil)
	if err != nil || result.Updated != 4 || result.Visited != 4 || len(result.ItemIDs) != 4 {
		t.Fatalf("reindex: %+v, %v", result, err)
	}
	get := func(name string) (MediaFile, MediaItem) {
		t.Helper()
		file, err := db.FindMediaFile(ctx, p.ID(), name)
		if err != nil || file.EpisodeID != "" || !strings.HasPrefix(file.scanAssets, "v2:") {
			t.Fatalf("file %+v: %v", file, err)
		}
		item, err := db.GetMediaItem(ctx, file.ItemID)
		if err != nil || item.Kind != "video" || item.scrapePending || item.PosterKey == "" || item.PosterKey != item.BackdropKey {
			t.Fatalf("item %+v: %v", item, err)
		}
		return file, item
	}
	file, item := get(youtube + ".mkv")
	if item.Title != "Motion Studio 5.1 + Shader Guide" || item.Creator != "Alex Morgan" || item.Platform != YouTubeID ||
		item.SourceURL != "https://www.youtube.com/watch?v=1-abCD2eF34" || item.Overview != "Embedded overview" ||
		file.DurationSec != 825 || !strings.HasPrefix(item.PosterKey, artworkReference(p.ID(), youtube+".jpg")+"?v=") {
		t.Fatalf("Youtube file=%+v item=%+v", file, item)
	}
	var codecs map[string]string
	if err := json.Unmarshal([]byte(file.CodecSummaryJSON), &codecs); err != nil || codecs["videoCodec"] != "av1" ||
		codecs["audioCodec"] != "opus" || codecs["hdrFormat"] != "PQ" || codecs["resolution"] != "4K" {
		t.Fatalf("codec summary %v, %v", codecs, err)
	}
	file, item = get(bili + ".f100027.mp4")
	if item.Title != "本地标题" || item.Overview != "本地简介" || item.Creator != "光影学院" || item.Year != 2026 ||
		item.Platform != BilibiliID || file.DurationSec != 90 || !strings.Contains(item.PosterKey, ".webp?v=") ||
		!strings.Contains(file.CodecSummaryJSON, `"resolution":"4K"`) {
		t.Fatalf("Bilibili file=%+v item=%+v", file, item)
	}
	biliID := item.ID
	podcastFile, item := get(podcast + ".mp4")
	if podcastFile.ID != legacy.ID || item.Title != path.Base(podcast) || item.Creator != "主持人" || item.Platform != "xiaoyuzhou" ||
		!strings.HasPrefix(item.PosterKey, "embedded:") {
		t.Fatalf("podcast file=%+v item=%+v", podcastFile, item)
	}
	if _, err := db.GetEpisode(ctx, legacy.EpisodeID); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("legacy TV episode remains: %v", err)
	}
	file, item = get(generic + ".mp4")
	if item.Creator != "Channel" || item.Platform != "web" || !strings.HasPrefix(item.PosterKey, "frame:") ||
		!strings.Contains(file.CodecSummaryJSON, `"resolution":"1080p"`) {
		t.Fatalf("generic file=%+v item=%+v", file, item)
	}

	for _, query := range []string{"光影学院", "guangyingxueyuan", "gyxy", "guangyingxueyuen", "bilibili", "BV1ab2cD3eFg"} {
		rows, err := db.Search(ctx, query, 2)
		if err != nil || len(rows) != 1 || rows[0].Item.ID != biliID {
			t.Errorf("search %q: %+v, %v", query, rows, err)
		}
	}
	for _, query := range []string{"alex morgan", "youtube", "1-abCD2eF34"} {
		rows, err := db.Search(ctx, query, 2)
		if err != nil || len(rows) != 1 || rows[0].Item.Platform != YouTubeID {
			t.Errorf("search %q: %+v, %v", query, rows, err)
		}
	}
	result, err = scan.Scan(ctx, p, "", nil)
	if err != nil || result.Skipped != 4 || result.Updated != 0 {
		t.Fatalf("incremental scan %+v %v", result, err)
	}
	writeScanFile(t, dir, bili+".info.json", `{"channel":"New UP","duration":125}`)
	result, err = scan.Scan(ctx, p, "", nil)
	if err != nil || result.Updated != 1 {
		t.Fatalf("info JSON update %+v %v", result, err)
	}
	file, item = get(bili + ".f100027.mp4")
	if file.DurationSec != 125 || item.Creator != "New UP" {
		t.Fatalf("changed sidecar did not refresh the file: %+v, %+v", file, item)
	}
}

func TestExactStemArtworkRespectsExplicitRoles(t *testing.T) {
	siblings := []vfs.Entry{{Path: "Some file.JPG"}, {Path: "some file-thumb.webp"}, {Path: "poster.png"}}
	got := DiscoverArtwork("Some file.mp4", siblings)
	if got.Poster != "some file-thumb.webp" || got.Backdrop != "Some file.JPG" || got.Still != "some file-thumb.webp" {
		t.Fatalf("unexpected artwork priority: %+v", got)
	}
	siblings = append(siblings, vfs.Entry{Path: "some file-poster.png"}, vfs.Entry{Path: "fanart.png"})
	got = DiscoverArtwork("Some file.mp4", siblings)
	if got.Poster != "some file-poster.png" || got.Backdrop != "fanart.png" {
		t.Fatalf("unexpected explicit artwork priority: %+v", got)
	}
}
