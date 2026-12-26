package sync

import (
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"strings"
	stdsync "sync"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

type mockSyncStore struct {
	t       *testing.T
	s3      bool
	mu      stdsync.Mutex
	objects map[string][]byte
	puts    int
}

func (m *mockSyncStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const directory = "sync-data"
	base := "/dav/"
	if m.s3 {
		base = "/bucket/"
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=test-access/") ||
			r.Header.Get("X-Amz-Security-Token") != "test-session" {
			m.t.Errorf("missing signed R2 request: %s", r.Method)
			w.WriteHeader(http.StatusForbidden)
			return
		}
	} else {
		user, password, _ := r.BasicAuth()
		if user != "sync-user" || password != "sync-password" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	key, ok := strings.CutPrefix(r.URL.Path, base)
	if m.s3 && r.URL.Path == "/bucket" {
		ok = true
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.s3 && r.URL.Query().Get("list-type") == "2":
		if r.URL.Query().Get("prefix") != directory+"/" {
			m.t.Errorf("invalid R2 prefix %q", r.URL.RawQuery)
		}
		io.WriteString(w, "<ListBucketResult><IsTruncated>false</IsTruncated>")
		for _, key := range slices.Sorted(maps.Keys(m.objects)) {
			fmt.Fprintf(w, "<Contents><Key>")
			xml.EscapeText(w, []byte(key))
			fmt.Fprintf(w, "</Key><Size>%d</Size></Contents>", len(m.objects[key]))
		}
		io.WriteString(w, "</ListBucketResult>")
	case !m.s3 && r.Method == "PROPFIND" && key == directory:
		if r.Header.Get("Depth") != "1" {
			m.t.Errorf("unexpected DAV listing depth %q", r.Header.Get("Depth"))
		}
		w.WriteHeader(http.StatusMultiStatus)
		io.WriteString(w, `<multistatus xmlns="DAV:">`)
		for _, key := range slices.Sorted(maps.Keys(m.objects)) {
			io.WriteString(w, "<response><href>")
			xml.EscapeText(w, []byte(base+key))
			fmt.Fprintf(w, "</href><propstat><status>HTTP/1.1 200 OK</status><prop><getcontentlength>%d</getcontentlength></prop></propstat></response>", len(m.objects[key]))
		}
		io.WriteString(w, "</multistatus>")
	case r.Method == http.MethodPut && path.Dir(key) == directory:
		data, err := io.ReadAll(r.Body)
		if err != nil || r.ContentLength != int64(len(data)) {
			m.t.Errorf("invalid PUT body length %d, received %d (%v)", r.ContentLength, len(data), err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if m.s3 && (r.Header.Get("X-Amz-Content-Sha256") != fmt.Sprintf("%x", sha256.Sum256(data)) ||
			!strings.Contains(r.Header.Get("Authorization"), "SignedHeaders=host;x-amz-content-sha256;x-amz-date;x-amz-security-token")) {
			m.t.Error("R2 PUT did not sign the actual payload")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		for _, secret := range []string{"secret_ref", "secret-reference", "private-api-key", "option-private", "sync-password", "test-access", "test-session"} {
			if bytes.Contains(data, []byte(secret)) {
				m.t.Errorf("snapshot includes private data %q", secret)
			}
		}
		if _, err := decodeSnapshot(data); err != nil {
			m.t.Error(err)
		}
		m.objects[key] = data
		m.puts++
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		data, ok := m.objects[key]
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, key, time.Time{}, bytes.NewReader(data))
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func TestTwoDeviceSyncOnR2AndWebDAV(t *testing.T) {
	for _, backend := range []string{"r2", "webdav"} {
		t.Run(backend, func(t *testing.T) {
			mock := &mockSyncStore{t: t, s3: backend == "r2", objects: make(map[string][]byte)}
			server := httptest.NewServer(mock)
			defer server.Close()
			newProvider := func() vfs.Provider {
				var provider vfs.Provider
				var err error
				if mock.s3 {
					provider, err = vfs.NewS3(vfs.S3Config{ID: "remote", Endpoint: server.URL, Bucket: "bucket",
						Region: "auto", ForcePathStyle: true, AccessKeyID: "test-access", SecretAccessKey: "test-secret",
						SessionToken: "test-session", PublicBaseURL: server.URL + "/unused-public-media"})
				} else {
					provider, err = vfs.NewWebDAV(vfs.WebDAVConfig{ID: "remote", URL: server.URL + "/dav",
						Username: "sync-user", Password: "sync-password"})
				}
				requireSync(t, err)
				t.Cleanup(func() { provider.Close() })
				return provider
			}
			ctx := t.Context()
			dbA, err := library.Open(ctx, ":memory:")
			requireSync(t, err)
			defer dbA.Close()
			dbB, err := library.Open(ctx, ":memory:")
			requireSync(t, err)
			defer dbB.Close()
			storeA, err := NewStorage(newProvider(), "sync-data")
			requireSync(t, err)
			storeB, err := NewStorage(newProvider(), "sync-data")
			requireSync(t, err)
			a, err := New(dbA, storeA, "laptop")
			requireSync(t, err)
			b, err := New(dbB, storeB, "desktop")
			requireSync(t, err)

			now := time.Now().UTC().Truncate(time.Microsecond)
			watch := library.WatchProgress{MediaKey: "ep:1", PositionSec: 100, DurationSec: 1000, UpdatedAt: now, LastPlayedAt: now, SyncRev: 2}
			requireSync(t, dbA.PutWatchProgress(ctx, watch))
			watch.PositionSec, watch.SyncRev = 300, 3
			requireSync(t, dbB.PutWatchProgress(ctx, watch))
			secretWatch := "https://user:private-api-key@nas.local/play?api_key=private-api-key"
			requireSync(t, dbA.PutWatchProgress(ctx, library.WatchProgress{MediaKey: secretWatch, PositionSec: 40}))
			requireSync(t, dbA.SetFavorite(ctx, "movie:1", true))
			requireSync(t, dbB.SetFavorite(ctx, "movie:2", true))
			requireSync(t, dbA.PutSource(ctx, library.Source{ID: "nas", Kind: "smb", Name: "Shared NAS", Endpoint: "nas.local",
				SecretRef: "secret-reference-a", ConfigJSON: `{"share":"media","custom":"option-private"}`, UpdatedAt: now}))
			requireSync(t, dbA.PutSource(ctx, library.Source{ID: "other", Kind: "webdav", Name: "Other", Endpoint: "https://nas.local/dav",
				SecretRef: "secret-reference-a"}))
			requireSync(t, dbB.PutSource(ctx, library.Source{ID: "nas", Kind: "smb", Name: "Old NAS",
				SecretRef: "secret-reference-b", UpdatedAt: now.Add(-time.Minute)}))

			errs := make(chan error, 2)
			go func() { errs <- a.Sync(ctx) }()
			go func() { errs <- b.Sync(ctx) }()
			requireSync(t, <-errs)
			requireSync(t, <-errs)
			requireSync(t, a.Sync(ctx))
			requireSync(t, b.Sync(ctx))
			for _, db := range []*library.DB{dbA, dbB} {
				got, err := db.GetWatchProgress(ctx, "ep:1")
				if err != nil || got.PositionSec != 300 || got.SyncRev != 3 {
					t.Fatalf("watch conflict result %+v, %v", got, err)
				}
				keys, err := db.ListFavorites(ctx)
				slices.Sort(keys)
				if err != nil || !slices.Equal(keys, []string{"movie:1", "movie:2"}) {
					t.Fatalf("favorite merge %v, %v", keys, err)
				}
			}
			source, err := dbB.GetSource(ctx, "nas")
			if err != nil || source.Name != "Shared NAS" || source.SecretRef != "secret-reference-b" || source.ConfigJSON != `{"share":"media"}` {
				t.Fatalf("source merge %+v, %v", source, err)
			}
			copy, err := dbB.GetSource(ctx, "other")
			if err != nil || copy.SecretRef != "" {
				t.Fatalf("new source brought credentials %+v, %v", copy, err)
			}

			requireSync(t, dbA.DeleteWatchProgress(ctx, "ep:1"))
			requireSync(t, dbB.SetFavorite(ctx, "movie:1", false))
			requireSync(t, dbA.DeleteSource(ctx, "other"))
			for _, device := range []*Syncer{a, b, a, b} {
				requireSync(t, device.Sync(ctx))
			}
			for _, db := range []*library.DB{dbA, dbB} {
				if _, err := db.GetWatchProgress(ctx, "ep:1"); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("watch deletion did not converge: %v", err)
				}
				if _, err := db.GetSource(ctx, "other"); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("source deletion did not converge: %v", err)
				}
				keys, err := db.ListFavorites(ctx)
				if err != nil || !slices.Equal(keys, []string{"movie:2"}) {
					t.Fatalf("favorite deletion did not converge: %v, %v", keys, err)
				}
			}
			mock.mu.Lock()
			before := mock.puts
			mock.mu.Unlock()
			requireSync(t, a.Sync(ctx))
			requireSync(t, b.Sync(ctx))
			mock.mu.Lock()
			after := mock.puts
			mock.mu.Unlock()
			if after != before {
				t.Fatalf("unchanged state wrote new snapshots: %d -> %d", before, after)
			}
		})
	}
}

func TestSyncFallsBackAfterInterruptedWrite(t *testing.T) {
	ctx := t.Context()
	db, err := library.Open(ctx, ":memory:")
	requireSync(t, err)
	defer db.Close()
	local, err := vfs.NewLocal("sync", t.TempDir())
	requireSync(t, err)
	defer local.Close()
	storage, err := NewStorage(local, "")
	requireSync(t, err)
	s, err := New(db, storage, "one")
	requireSync(t, err)
	requireSync(t, db.SetFavorite(ctx, "favorite", true))
	requireSync(t, s.Sync(ctx))
	requireSync(t, local.Put(ctx, "beeplayer-sync-one.0.json", strings.NewReader("{"), 1))
	requireSync(t, db.SetFavorite(ctx, "another", true))
	requireSync(t, s.Sync(ctx))
	found, err := storage.list(ctx)
	requireSync(t, err)
	if found["one"].Generation != 2 || len(found["one"].Records) != 2 {
		t.Fatalf("snapshot recovery %+v", found)
	}
}

func requireSync(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
