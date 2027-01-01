package library

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func benchmarkScanSource(b *testing.B) *vfs.Local {
	b.Helper()
	dir := b.TempDir()
	for i := range 500 {
		name := fmt.Sprintf("Archive.Film.%04d.mkv", i)
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			b.Fatal(err)
		}
	}
	p, err := vfs.NewLocal("scan", dir)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { p.Close() })
	return p
}

func benchmarkScanner(b *testing.B, path string) *Scanner {
	b.Helper()
	db, err := Open(b.Context(), path)
	if err != nil {
		b.Fatal(err)
	}
	if err := db.PutSource(b.Context(), Source{ID: "scan", Kind: "local"}); err != nil {
		db.Close()
		b.Fatal(err)
	}
	return &Scanner{DB: db}
}

func BenchmarkScannerScan500Cold(b *testing.B) {
	p, dir := benchmarkScanSource(b), b.TempDir()
	var iteration int
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		iteration++
		s := benchmarkScanner(b, filepath.Join(dir, fmt.Sprintf("%d.db", iteration)))
		b.StartTimer()
		result, err := s.Scan(b.Context(), p, "", nil)
		b.StopTimer()
		s.DB.Close()
		if err != nil || result.Updated != 500 || len(result.ItemIDs) != 500 {
			b.Fatalf("indexed %d files, %d items: %v", result.Updated, len(result.ItemIDs), err)
		}
		b.StartTimer()
	}
}

func BenchmarkScannerScan500Incremental(b *testing.B) {
	p := benchmarkScanSource(b)
	s := benchmarkScanner(b, filepath.Join(b.TempDir(), "library.db"))
	defer s.DB.Close()
	if _, err := s.Scan(b.Context(), p, "", nil); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		result, err := s.Scan(b.Context(), p, "", nil)
		if err != nil || result.Skipped != 500 || result.Updated != 0 {
			b.Fatalf("skipped %d files: %v", result.Skipped, err)
		}
	}
}

func benchmarkLibrarySearch(b *testing.B, query, id string) {
	db, err := Open(b.Context(), ":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	if err := populateSearch(b.Context(), db); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		got, err := db.Search(b.Context(), query, 12)
		if err != nil || len(got) == 0 || got[0].Item.ID != id {
			b.Fatalf("search %q: %v %v", query, got, err)
		}
	}
}

func BenchmarkSearch5000Exact(b *testing.B)  { benchmarkLibrarySearch(b, "interstellar", "movie-2200") }
func BenchmarkSearch5000Pinyin(b *testing.B) { benchmarkLibrarySearch(b, "wujiandao", "movie-0765") }
func BenchmarkSearch5000Typo(b *testing.B)   { benchmarkLibrarySearch(b, "interstellr", "movie-2200") }

func benchmarkPoster(b *testing.B, width, height int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.SetRGBA(x, y, color.RGBA{R: byte(x / 3), G: byte(y / 5), B: byte((x + y) / 2), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		b.Fatal(err)
	}
	return buf.Bytes()
}

func BenchmarkArtworkCacheHit(b *testing.B) {
	poster := benchmarkPoster(b, 320, 480)
	cache, err := OpenArtworkCache(ArtworkOptions{
		Directory:      b.TempDir(),
		EmbeddedLoader: func(context.Context, string, string) ([]byte, error) { return poster, nil },
	})
	if err != nil {
		b.Fatal(err)
	}
	const ref = "embedded:source/movie.mkv"
	if _, err := cache.Get(b.Context(), ref, ArtworkPreview); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(poster)))
	for b.Loop() {
		if data, err := cache.Get(b.Context(), ref, ArtworkPreview); err != nil || len(data) != len(poster) {
			b.Fatalf("cache hit returned %d bytes: %v", len(data), err)
		}
	}
}

func BenchmarkArtworkCacheResize(b *testing.B) {
	poster := benchmarkPoster(b, 1600, 2400)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := resizeArtworkTo(poster, 480, 84); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkArtworkResize_NativeVsGo(b *testing.B) {
	for _, size := range []image.Point{{X: 1600, Y: 2400}, {X: 3840, Y: 2160}} {
		poster := benchmarkPoster(b, size.X, size.Y)
		name := fmt.Sprintf("%dx%d/", size.X, size.Y)
		if runtime.GOOS == "darwin" {
			b.Run(name+"ImageIO", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := artworkDimensions(poster); err != nil {
						b.Fatal(err)
					}
					if _, ok := resizeArtworkNative(poster, 480, 84); !ok {
						b.Fatal("ImageIO failed to resize JPEG")
					}
				}
			})
		}
		b.Run(name+"Go", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				cfg, err := artworkDimensions(poster)
				if err != nil {
					b.Fatal(err)
				}
				if _, err := resizeArtworkGo(poster, cfg, 480, 84); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkListAllEpisodes(b *testing.B) {
	db, err := Open(b.Context(), ":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	if err := db.db.TransactionFunc(b.Context(), func(tx *sqlite.Tx) error {
		for i := range 50 {
			series := MediaItem{ID: fmt.Sprintf("series-%02d", i), Kind: "series", Title: "Show"}
			if _, err := tx.Execute(items.insert(), items.values(series)...); err != nil {
				return err
			}
			for j := range 20 {
				ep := Episode{ID: fmt.Sprintf("%s-%02d", series.ID, j), SeriesID: series.ID, SeasonNum: j/10 + 1, EpisodeNum: j%10 + 1}
				if _, err := tx.Execute(episodes.insert(), episodes.values(ep)...); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		rows, err := db.ListAllEpisodes(b.Context())
		if err != nil || len(rows) != 1000 {
			b.Fatalf("read %d episodes: %v", len(rows), err)
		}
	}
}
