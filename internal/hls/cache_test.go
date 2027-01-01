package hls

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Surface: HTTP playback, persistent media storage and a VOD origin that
// continues to serve its manifest when individual segments become unavailable.
func TestPersistentVOD(t *testing.T) {
	t.Run("user replays a movie when its media server is slow, then clears the shared cache", func(t *testing.T) {
		// Given a completed public segment and two players sharing their storage.
		dir := t.TempDir()
		var offline atomic.Bool
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/stream.m3u8" {
				fmt.Fprint(w, "#EXTM3U\n#EXTINF:8,\nplay.ts\n#EXT-X-ENDLIST\n")
				return
			}
			if offline.Load() {
				w.WriteHeader(503)
				return
			}
			w.Header().Set("Content-Type", "video/mp2t")
			fmt.Fprint(w, "flight")
		}))
		defer origin.Close()
		read := func() *DiskCache {
			cache := SharedDiskCache(dir, 4096, nil)
			s, err := Open(t.Context(), origin.URL+"/stream.m3u8", Options{Cache: cache})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if got := readBody(playlistURLs(t, s.URL)[0]); got != "flight" {
				t.Fatalf("unexpected media: %q", got)
			}
			return cache
		}
		first := read()
		// When the player closes and the movie is opened in a different session.
		offline.Store(true)
		if first.Bytes() == 0 {
			t.Fatal("movie was never cached")
		}
		second := read()
		if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("mine"), 0600); err != nil {
			t.Fatal(err)
		}
		// Then cache cleanup is shared, without removing unrelated files.
		if err := second.Clear(); err != nil {
			t.Fatal(err)
		}
		if first.Bytes() != 0 {
			t.Fatal("did not clear player cache")
		}
		if got, err := os.ReadFile(filepath.Join(dir, "keep.txt")); err != nil || string(got) != "mine" {
			t.Fatal("cleanup removed unrelated data")
		}
	})
	for _, tc := range []struct {
		name, manifest, part, tag, policy string
		headers                           http.Header
	}{
		{name: "user plays an authenticated feed", headers: http.Header{"Authorization": {"Bearer scoped"}}},
		{name: "user plays a signed URL", manifest: "?signature=private"},
		{name: "user plays a timed segment", part: "?expires=123"},
		{name: "user watches an encrypted playlist", tag: "#EXT-X-KEY:METHOD=AES-128,URI=\"media.key\"\n"},
		{name: "user watches private media", policy: "private, max-age=600"},
		{name: "user plays non-cacheable media", policy: "no-store"},
		{name: "user streams expired media", policy: "max-age=0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given a media stream that should not survive the current session.
			cache := SharedDiskCache(t.TempDir(), 4096, nil)
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/film.m3u8" {
					fmt.Fprintf(w, "#EXTM3U\n%s#EXTINF:5,\npart.ts%s\n#EXT-X-ENDLIST\n", tc.tag, tc.part)
					return
				}
				if tc.policy != "" {
					w.Header().Set("Cache-Control", tc.policy)
				}
				fmt.Fprint(w, "private")
			}))
			defer origin.Close()
			// When the client plays the video successfully.
			s, err := Open(t.Context(), origin.URL+"/film.m3u8"+tc.manifest, Options{Cache: cache, Headers: tc.headers})
			if err != nil {
				t.Fatal(err)
			}
			if got := readBody(playlistURLs(t, s.URL)[0]); got != "private" {
				t.Fatalf("missing media: %q", got)
			}
			s.Close()
			// Then the temporary playback session has not populated the disk store.
			if cache.Bytes() != 0 {
				t.Fatal("unexpected persistent media")
			}
		})
	}
	t.Run("user revisits one title while a second player fills the disk budget", func(t *testing.T) {
		// Given storage for two similarly sized segments.
		cache := SharedDiskCache(t.TempDir(), 2400, nil)
		var offline atomic.Bool
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, ".m3u8") {
				fmt.Fprint(w, "#EXTM3U\n#EXTINF:5,\nclip.ts\n#EXT-X-ENDLIST\n")
				return
			}
			if offline.Load() {
				w.WriteHeader(503)
				return
			}
			fmt.Fprint(w, strings.Repeat(r.URL.Path[1:2], 1024))
		}))
		defer origin.Close()
		watch := func(title string) string {
			s, err := Open(t.Context(), origin.URL+"/"+title+"/film.m3u8", Options{Cache: cache})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			return readBody(playlistURLs(t, s.URL)[0])
		}
		// When replaying A then adding C.
		for _, title := range []string{"A", "B", "A", "C"} {
			if got := watch(title); got != strings.Repeat(title, 1024) {
				t.Fatal("movie unavailable")
			}
		}
		offline.Store(true)
		// Then the recently replayed A and C remain accessible and B was evicted.
		if cache.Bytes() > 2400 || watch("A") != strings.Repeat("A", 1024) || watch("B") != "" || watch("C") != strings.Repeat("C", 1024) {
			t.Fatalf("incorrect LRU playback budget: %d", cache.Bytes())
		}
	})
}

// Surface: next-episode preparation, restart from an existing cache directory,
// real origin responses and motion from disk to the playback HTTP endpoint.
func TestEpisodeSegmentReuse(t *testing.T) {
	t.Run("user plays a preloaded episode from disk after restarting", func(t *testing.T) {
		// Given a variant with two segments, only the first should be prepared.
		var offline atomic.Bool
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/master.m3u8":
				fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=500000\nfilm.m3u8\n")
			case "/film.m3u8":
				fmt.Fprint(w, "#EXTM3U\n#EXTINF:4,\na.ts\n#EXTINF:4,\nb.ts\n#EXT-X-ENDLIST\n")
			default:
				if offline.Load() {
					w.WriteHeader(503)
					return
				}
				w.Header().Set("Cache-Control", "public, max-age=3600")
				fmt.Fprint(w, "opening")
			}
		}))
		defer origin.Close()
		dir := t.TempDir()
		url := origin.URL + "/master.m3u8"
		WarmFirst(t.Context(), url, Options{Cache: SharedDiskCache(dir, 4096, nil)})
		files, err := os.ReadDir(dir)
		if err != nil || len(files) != 1 {
			t.Fatalf("first segment was not the only warm file: %v %v", files, err)
		}
		// When the app builds a fresh disk index with no in-memory state.
		restored := t.TempDir()
		path := filepath.Join(restored, files[0].Name())
		if err := os.Rename(filepath.Join(dir, files[0].Name()), path); err != nil {
			t.Fatal(err)
		}
		cache := SharedDiskCache(restored, 4096, nil)
		read := func() string {
			s, err := Open(t.Context(), url, Options{Cache: cache})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			master := playlistURLs(t, s.URL)
			return readBody(playlistURLs(t, master[0])[0])
		}
		offline.Store(true)
		// Then an intact segment works during an outage, but a damaged file
		// is fetched again and the shared budget can be reduced immediately.
		if got := read(); got != "opening" {
			t.Fatalf("lost opening: %q", got)
		}
		stat, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, stat.Size()), 0600); err != nil {
			t.Fatal(err)
		}
		offline.Store(false)
		if got := read(); got != "opening" {
			t.Fatalf("corrupt cache served: %q", got)
		}
		SharedDiskCache(restored, 1, nil)
		if cache.Bytes() != 0 {
			t.Fatal("old player ignored the reduced budget")
		}
	})
	t.Run("user receives new footage after a playlist refresh at the same address", func(t *testing.T) {
		// Given one segment with its original media sequence.
		var edition atomic.Int64
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/film.m3u8" {
				fmt.Fprintf(w, "#EXTM3U\n#EXT-X-MEDIA-SEQUENCE:%d\n#EXTINF:6,\nplay.ts\n#EXT-X-ENDLIST\n", edition.Load())
				return
			}
			fmt.Fprintf(w, "edition %d", edition.Load())
		}))
		defer origin.Close()
		cache := SharedDiskCache(t.TempDir(), 4096, nil)
		url := origin.URL + "/film.m3u8"
		WarmFirst(t.Context(), url, Options{Cache: cache})
		// When the provider replaces the playlist in place.
		edition.Store(2)
		session, err := Open(t.Context(), url, Options{Cache: cache})
		if err != nil {
			t.Fatal(err)
		}
		defer session.Close()
		// Then a stale cached segment sharing the address must not be played.
		if got := readBody(playlistURLs(t, session.URL)[0]); got != "edition 2" {
			t.Fatalf("unexpected footage: %q", got)
		}
	})
	t.Run("user can still watch a movie when the cache directory is unavailable", func(t *testing.T) {
		// Given a folder blocked by an ordinary file.
		blocked := filepath.Join(t.TempDir(), "other-data")
		if err := os.WriteFile(blocked, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
		cache := SharedDiskCache(blocked, 4096, nil)
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/film.m3u8" {
				fmt.Fprint(w, "#EXTM3U\n#EXTINF:4,\na.ts\n#EXT-X-ENDLIST\n")
				return
			}
			fmt.Fprint(w, "movie")
		}))
		defer origin.Close()
		// When streaming with disk caching enabled.
		s, err := Open(t.Context(), origin.URL+"/film.m3u8", Options{Cache: cache})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		// Then media is still playable, and storage contents are preserved.
		if got := readBody(playlistURLs(t, s.URL)[0]); got != "movie" {
			t.Fatalf("cache blocked playback: %q", got)
		}
		if data, err := os.ReadFile(blocked); err != nil || string(data) != "keep" {
			t.Fatal("cache changed the directory blocker")
		}
	})
}

func TestLargeSegmentUsesSeekableDiskStorage(t *testing.T) {
	data := bytes.Repeat([]byte("segment data "), segmentMemoryLimit/4)
	var capture segmentBuffer
	t.Cleanup(capture.close)
	if _, err := io.Copy(&capture, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if capture.file == nil || len(capture.data) != 0 || capture.size != int64(len(data)) {
		t.Fatal("large segment did not spill to disk")
	}
	cache := SharedDiskCache(t.TempDir(), int64(len(data))+1024, nil)
	key := strings.Repeat("a", 64)
	cache.put(key, &capture.segmentBody, time.Now().Add(time.Minute).Unix())
	hit := cache.open(key)
	if hit == nil {
		t.Fatal("missing disk cache entry")
	}
	t.Cleanup(hit.close)
	if hit.file == nil || len(hit.data) != 0 {
		t.Fatal("disk cache hit was materialized in memory")
	}
	if err := cache.Clear(); err != nil || cache.Bytes() != 0 {
		t.Fatalf("clear during playback: %d bytes, %v", cache.Bytes(), err)
	}

	req := httptest.NewRequest(http.MethodGet, "/video.ts", nil)
	req.Header.Set("Range", "bytes=250000-300000")
	w := httptest.NewRecorder()
	http.ServeContent(w, req, "video.ts", time.Time{}, hit.reader())
	if w.Code != http.StatusPartialContent || !bytes.Equal(w.Body.Bytes(), data[250000:300001]) {
		t.Fatalf("cached range: status %d, bytes %d", w.Code, w.Body.Len())
	}
}

func TestDiscardedPrefetchClosesScratchBody(t *testing.T) {
	var capture segmentBuffer
	if _, err := capture.Write(make([]byte, segmentMemoryLimit+1)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(capture.close)
	job := &download{cancel: func() {}}
	job.release()
	job.setBody(&capture.segmentBody)
	if job.body != nil {
		t.Fatal("discarded download kept its scratch file")
	}
	if _, err := capture.file.Stat(); err == nil {
		t.Fatal("discarded scratch file is still open")
	}
}
