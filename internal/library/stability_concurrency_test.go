package library

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/vfs"
	"golang.org/x/text/unicode/norm"
)

type stabilityLibrary struct {
	root string
	*Scanner
	source *vfs.Local
	art    *ArtworkCache
}

func openStabilityLibrary(t *testing.T) stabilityLibrary {
	t.Helper()
	root := t.TempDir()
	p, err := vfs.NewLocal("movies", root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = db.PutSource(t.Context(), Source{ID: p.ID(), Kind: "local"}); err != nil {
		t.Fatal(err)
	}
	sources := &vfs.Registry{}
	if err = sources.Register(p); err != nil {
		t.Fatal(err)
	}
	art, err := OpenArtworkCache(ArtworkOptions{Directory: t.TempDir(), Sources: sources})
	if err != nil {
		t.Fatal(err)
	}
	return stabilityLibrary{root, &Scanner{DB: db}, p, art}
}

func stabilityJPEG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 80, 45)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestStabilityLibraryConcurrency(t *testing.T) {
	t.Run("user searches browses and saves progress while the library is rescanned", func(t *testing.T) {
		// Given a disk-backed catalog with a stable movie, show and original poster.
		lib := openStabilityLibrary(t)
		ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
		defer cancel()
		poster := stabilityJPEG(t)
		writeScanFile(t, lib.root, "Space.mkv", "movie")
		writeScanFile(t, lib.root, "Space.nfo", "<movie><title>無間道</title><originaltitle>Infernal Affairs</originaltitle></movie>")
		writeScanFile(t, lib.root, "Space-poster.jpg", string(poster))
		writeScanFile(t, lib.root, "Show/Show.S01E01.mkv", "episode")
		writeScanFile(t, lib.root, "Changing.mkv", "initial")
		if r, err := lib.Scan(ctx, lib.source, "", nil); err != nil || r.Updated != 3 {
			t.Fatalf("initial scan: %+v %v", r, err)
		}
		film, err := lib.DB.FindMediaFile(ctx, lib.source.ID(), "Space.mkv")
		if err != nil {
			t.Fatal(err)
		}
		movie, err := lib.DB.GetMediaItem(ctx, film.ItemID)
		if err != nil || movie.PosterKey == "" || movie.Title != "無間道" {
			t.Fatalf("movie=%+v %v", movie, err)
		}
		// When all readers and writers begin during an active scan.
		const rounds = 16
		start := make(chan struct{})
		var wg sync.WaitGroup
		run := func(name string, fn func(int) error) {
			wg.Go(func() {
				select {
				case <-start:
				case <-ctx.Done():
					return
				}
				for i := range rounds {
					if err := fn(i); err != nil {
						t.Errorf("%s round %d: %v", name, i, err)
						return
					}
				}
			})
		}
		for _, query := range []string{"無間道", "wu jian dao", "infrnal"} {
			run(query, func(_ int) error {
				rows, err := lib.DB.Search(ctx, query, 5)
				if err != nil {
					return err
				}
				if len(rows) == 0 || rows[0].Item.ID != movie.ID {
					return fmt.Errorf("wrong movie for %q: %+v", query, rows)
				}
				return nil
			})
		}
		run("catalog", func(_ int) error {
			rows, err := lib.DB.ListMediaItems(ctx)
			if err != nil {
				return err
			}
			if len(rows) != 3 || !slices.ContainsFunc(rows, func(v MediaItem) bool { return v.ID == movie.ID && v.Title == movie.Title }) {
				return fmt.Errorf("inconsistent catalog %+v", rows)
			}
			return nil
		})
		run("episodes", func(_ int) error {
			rows, err := lib.DB.ListAllEpisodes(ctx)
			if err != nil {
				return err
			}
			if len(rows) != 1 || rows[0].SeasonNum != 1 || rows[0].EpisodeNum != 1 {
				return fmt.Errorf("inconsistent episodes %+v", rows)
			}
			return nil
		})
		for id := range 3 {
			key := fmt.Sprintf("%s-user-%d", film.ID, id)
			run("watch progress", func(i int) error {
				return lib.DB.PutWatchProgress(ctx, WatchProgress{MediaKey: key, PositionSec: float64(i + 1), DurationSec: 180, LastPlayedAt: time.Unix(1700000000+int64(i), 0)})
			})
			run("poster", func(_ int) error {
				data, err := lib.art.Get(ctx, movie.PosterKey, ArtworkOriginal)
				if err != nil {
					return err
				}
				if !bytes.Equal(data, poster) {
					return errors.New("poster data changed between readers")
				}
				data[0] = 0 // caller owns this copy
				return nil
			})
		}
		var begin sync.Once
		for i := range rounds {
			err := os.WriteFile(filepath.Join(lib.root, "Changing.mkv"), bytes.Repeat([]byte("x"), 32+i), 0600)
			if err != nil {
				t.Error(err)
				break
			}
			r, err := lib.Scan(ctx, lib.source, "", func(ScanProgress) { begin.Do(func() { close(start) }) })
			if err != nil || r.Updated != 1 || r.Skipped != 2 {
				t.Errorf("scan %d: %+v %v", i, r, err)
				break
			}
		}
		begin.Do(func() { close(start) })
		wg.Wait()
		// Then every write survives contention, with no lost progress or duplicate files.
		rows, err := lib.DB.ListWatchProgress(ctx)
		if err != nil || len(rows) != 3 {
			t.Fatalf("progress rows=%+v %v", rows, err)
		}
		for _, row := range rows {
			if row.PositionSec != rounds || row.DurationSec != 180 {
				t.Errorf("lost progress %+v", row)
			}
		}
		files, err := lib.DB.ListMediaFiles(ctx, lib.source.ID())
		if err != nil || len(files) != 3 {
			t.Fatalf("files=%+v %v", files, err)
		}
	})
}

func TestStabilityFilesystemHazards(t *testing.T) {
	t.Run("user scans a deep tree with a symlink cycle and system folders", func(t *testing.T) {
		// Given a real directory cycle and canonically equivalent accents in distinct paths.
		lib := openStabilityLibrary(t)
		for _, dir := range []string{".git", "@eaDir", "#recycle"} {
			writeScanFile(t, lib.root, dir+"/hidden.mkv", "hidden")
		}
		title := "Café 电影 'cut' #50%.mkv"
		if runtime.GOOS != "windows" {
			title = "\"" + title + "\".mov"
		}
		names := []string{"dir/" + title, strings.Repeat("d/", 40) + norm.NFD.String(title)}
		for _, name := range names {
			writeScanFile(t, lib.root, name, "valid")
		}
		if err := os.Symlink(".", filepath.Join(lib.root, "dir", "loop")); err != nil {
			t.Fatal(err)
		}
		// When the user starts a recursive scan.
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		r, err := lib.Scan(ctx, lib.source, "", nil)
		// Then only the two real media files are indexed once each.
		if err != nil || r.Visited != 2 || r.Updated != 2 || r.Directories != 42 {
			t.Fatalf("scan=%+v error=%v", r, err)
		}
		files, err := lib.DB.ListMediaFiles(ctx, lib.source.ID())
		if err != nil || len(files) != 2 {
			t.Fatalf("files=%+v %v", files, err)
		}
		for _, name := range names {
			if !slices.ContainsFunc(files, func(f MediaFile) bool { return norm.NFC.String(f.Path) == norm.NFC.String(name) && f.Size == 5 }) {
				t.Errorf("missing %q in %+v", name, files)
			}
		}
	})
	t.Run("user restores access to a folder and resumes scanning", func(t *testing.T) {
		// Given a readable sibling and a directory with no permissions.
		lib := openStabilityLibrary(t)
		writeScanFile(t, lib.root, "Readable.mkv", "ok")
		writeScanFile(t, lib.root, "locked/Private.mkv", "ok")
		locked := filepath.Join(lib.root, "locked")
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(locked, 0700); err != nil {
				t.Error(err)
			}
		})
		_, access := os.ReadDir(locked)
		// When the OS denies access, the scanner must report the permission failure
		// and preserve already committed results. Privileged CI may still read it.
		r, err := lib.Scan(t.Context(), lib.source, "", nil)
		if errors.Is(access, fs.ErrPermission) {
			if !errors.Is(err, fs.ErrPermission) || r.Updated != 1 {
				t.Fatalf("denied scan=%+v %v", r, err)
			}
		} else if access != nil || err != nil || r.Updated != 2 {
			t.Fatalf("access=%v scan=%+v %v", access, r, err)
		}
		if _, err := lib.DB.FindMediaFile(t.Context(), lib.source.ID(), "Readable.mkv"); err != nil {
			t.Fatal(err)
		}
		// Then a retry reuses committed rows and picks up the restored file.
		if err := os.Chmod(locked, 0700); err != nil {
			t.Fatal(err)
		}
		retry, err := lib.Scan(t.Context(), lib.source, "", nil)
		if err != nil || retry.Visited != 2 || retry.Skipped != r.Updated || retry.Updated != 2-r.Updated {
			t.Fatalf("retry=%+v %v", retry, err)
		}
	})
}

func TestStabilityCorruptSidecars(t *testing.T) {
	for _, tc := range []struct{ ext, content, diagnostic string }{
		{".nfo", "<movie><title>truncated", "NFO"},
		{".nfo", "<movie><plot></title></movie>", "NFO"},
		{".info.json", "{\"title\":", "yt-dlp"},
	} {
		t.Run("user scans a damaged "+tc.ext+" alongside a valid movie", func(t *testing.T) {
			// Given a damaged sidecar sorted ahead of a valid title.
			lib := openStabilityLibrary(t)
			writeScanFile(t, lib.root, "Broken.mkv", "film")
			writeScanFile(t, lib.root, "Broken"+tc.ext, tc.content)
			writeScanFile(t, lib.root, "Good.mkv", "film")
			writeScanFile(t, lib.root, "Good.nfo", "<movie><title>Still visible</title></movie>")
			// When metadata preparation fails for one item.
			r, err := lib.Scan(t.Context(), lib.source, "", nil)
			// Then the error identifies the file and the sibling remains searchable.
			if err == nil || !strings.Contains(err.Error(), tc.diagnostic) || !strings.Contains(err.Error(), "Broken.mkv") || r.Visited != 2 {
				t.Fatalf("result=%+v diagnostic=%v", r, err)
			}
			rows, err := lib.DB.Search(t.Context(), "Still visible", 2)
			if err != nil || len(rows) != 1 || rows[0].Item.Title != "Still visible" {
				t.Fatalf("valid sibling: %+v %v", rows, err)
			}
		})
	}
}

func TestStabilityArtworkLimits(t *testing.T) {
	// Given a small valid JPEG and a modified SOF header describing 36 MP.
	lib := openStabilityLibrary(t)
	good := stabilityJPEG(t)
	writeScanFile(t, lib.root, "valid.jpg", string(good))
	bomb := bytes.Clone(good)
	marker := bytes.Index(bomb, []byte{0xff, 0xc0})
	if marker < 0 {
		t.Fatal("missing baseline JPEG frame header")
	}
	binary.BigEndian.PutUint16(bomb[marker+5:], 6000)
	binary.BigEndian.PutUint16(bomb[marker+7:], 6000)
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(bomb)); err != nil || cfg.Height*cfg.Width != 36000000 {
		t.Fatalf("oversized header %+v: %v", cfg, err)
	}
	for _, tc := range []struct {
		name   string
		data   []byte
		reason string
	}{
		{"cut.jpg", good[:20], ""}, {"noise.jpg", []byte("broken jpeg"), ""}, {"bomb.jpg", bomb, "pixel limit"}, {"huge.jpg", good, "size limit"},
	} {
		t.Run("user requests artwork from "+tc.name, func(t *testing.T) {
			writeScanFile(t, lib.root, tc.name, string(tc.data))
			if tc.name == "huge.jpg" {
				if err := os.Truncate(filepath.Join(lib.root, tc.name), (24<<20)+1); err != nil {
					t.Fatal(err)
				}
			}
			// When the cache loads the image from disk through the local VFS.
			_, err := lib.art.Get(t.Context(), artworkReference(lib.source.ID(), tc.name), ArtworkPreview)
			// Then the image fails without poisoning future reads of a valid sibling.
			if err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("rejection=%v want %q", err, tc.reason)
			}
			got, err := lib.art.Get(t.Context(), artworkReference(lib.source.ID(), "valid.jpg"), ArtworkPreview)
			if err != nil || !bytes.Equal(got, good) {
				t.Fatalf("valid preview length=%d err=%v", len(got), err)
			}
		})
	}
}

func TestStabilityIncrementalScan(t *testing.T) {
	t.Run("user refreshes unchanged files and then edits size time and metadata separately", func(t *testing.T) {
		// Given two media files and deterministic timestamps independent of filesystem speed.
		lib := openStabilityLibrary(t)
		ctx := t.Context()
		writeScanFile(t, lib.root, "Stable.mkv", "unchanged")
		writeScanFile(t, lib.root, "Edit.mkv", "first")
		writeScanFile(t, lib.root, "Edit.nfo", "<movie><title>Before</title></movie>")
		path := filepath.Join(lib.root, "Edit.mkv")
		fixed := time.Unix(1700000000, 0)
		stamp := func(when time.Time) {
			if err := os.Chtimes(path, when, when); err != nil {
				t.Fatal(err)
			}
		}
		stamp(fixed)
		scan := func(updated int) MediaFile {
			t.Helper()
			r, err := lib.Scan(ctx, lib.source, "", nil)
			if err != nil || r.Visited != 2 || r.Updated != updated || r.Skipped != 2-updated || len(r.ItemIDs) != updated {
				t.Fatalf("want %d updates, result=%+v err=%v", updated, r, err)
			}
			f, err := lib.DB.FindMediaFile(ctx, lib.source.ID(), "Edit.mkv")
			if err != nil {
				t.Fatal(err)
			}
			if updated == 1 && r.ItemIDs[0] != f.ItemID {
				t.Fatalf("wrong file changed: %v", r.ItemIDs)
			}
			return f
		}
		// When the user refreshes, then only the changed file is reindexed each time.
		initial := scan(2)
		if got := scan(0); got != initial {
			t.Fatal("unchanged row rewritten")
		}
		writeScanFile(t, lib.root, "Edit.mkv", "new size")
		stamp(fixed)
		if f := scan(1); f.Size != 8 || !f.ModTime.Equal(fixed) {
			t.Fatalf("size change %+v", f)
		}
		later := fixed.Add(2 * time.Hour)
		stamp(later)
		if f := scan(1); f.Size != 8 || !f.ModTime.Equal(later) {
			t.Fatalf("time change %+v", f)
		}
		writeScanFile(t, lib.root, "Edit.nfo", "<movie><title>Corrected title</title></movie>")
		f := scan(1)
		item, err := lib.DB.GetMediaItem(ctx, f.ItemID)
		if err != nil || item.Title != "Corrected title" || f.ID != initial.ID || f.ItemID != initial.ItemID {
			t.Fatalf("sidecar update %+v %+v %v", item, f, err)
		}
		scan(0)
	})
}
