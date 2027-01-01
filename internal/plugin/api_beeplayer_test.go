package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func installBeePlayerFixture(t *testing.T, dir, name, server string) string {
	t.Helper()
	folder := name + ".beeplugin"
	source := filepath.Join("testdata", "beeplayer", folder)
	dest := filepath.Join(dir, folder)
	if err := os.CopyFS(dest, os.DirFS(source)); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dest, "Info.json")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := ParseManifest(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	manifest.PreferenceDefaults["apiBase"] = server
	manifest.AllowedDomains = []string{parsed.Hostname()}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	return manifest.Identifier
}

func TestBeePlayerScrapersThroughManagerAndLibrary(t *testing.T) {
	episode := `{"ep":2,"name":"Second light","name_cn":"第二束光","airdate":"2020-01-12"}`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v0/search/subjects":
			var search struct{ Keyword string }
			if r.Method != http.MethodPost || r.UserAgent() != "BeePlayer/0.2 Bangumi plugin" ||
				json.NewDecoder(r.Body).Decode(&search) != nil || search.Keyword != "Northern Lights" {
				t.Errorf("unexpected Bangumi search %s %+v", r.Method, search)
			}
			io.WriteString(w, `{"data":[{"id":45,"name":"Northern Lights","name_cn":"北极光","date":"2020-01-01"}]}`)
		case "/v0/subjects/45":
			io.WriteString(w, `{"id":45,"name":"Northern Lights","name_cn":"北极光","date":"2020-01-01","rating":{"score":8.3}}`)
		case "/v0/episodes":
			if r.URL.Query().Get("subject_id") != "45" {
				t.Error("missing Bangumi subject ID")
			}
			io.WriteString(w, `{"data":[`+episode+`]}`)
		case "/search/shows":
			if r.URL.Query().Get("q") != "Northern Lights" {
				t.Errorf("TVmaze query %q", r.URL.RawQuery)
			}
			io.WriteString(w, `[{"score":0.9,"show":{"id":66,"name":"Northern Lights","premiered":"2020-01-01"}}]`)
		case "/shows/66":
			io.WriteString(w, `{"id":66,"name":"Northern Lights","premiered":"2020-01-01","summary":"<p>An expedition.</p>","externals":{"imdb":"tt66"}}`)
		case "/shows/66/episodes":
			io.WriteString(w, `[{"season":1,"number":2,"name":"Second light","runtime":42,"summary":"<p>A discovery.</p>"},{"season":2,"number":2,"name":"Different season"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	dir := t.TempDir()
	bangumi := installBeePlayerFixture(t, dir, "bangumi", ts.URL)
	tvmaze := installBeePlayerFixture(t, dir, "tvmaze", ts.URL)
	registry := &library.ScraperRegistry{}
	manager, err := NewManager(dir, InstanceOptions{Scraper: registry})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	for _, id := range []string{bangumi, tvmaze} {
		if err := manager.PrepareInstalled(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := manager.Reload(tvmaze); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	db, err := library.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	item := library.MediaItem{ID: "show", Kind: "series", Title: "Northern Lights", Year: 2020}
	if err := db.PutMediaItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	if err := db.PutEpisode(ctx, library.Episode{ID: "episode", SeriesID: item.ID, SeasonNum: 1, EpisodeNum: 2}); err != nil {
		t.Fatal(err)
	}
	queue := library.NewScrapeQueue(db, registry, library.ScrapeQueueOptions{Workers: 2, Interval: -1})
	if err := queue.Run(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetMediaItem(ctx, item.ID)
	if err != nil || got.Title != "北极光" || got.Rating != 8.3 || got.Overview != "An expedition." ||
		!strings.Contains(got.ExternalIDsJSON, `"tvmaze":"66"`) || !strings.Contains(got.ExternalIDsJSON, `"bangumi":"45"`) {
		t.Fatalf("merged metadata %+v, %v", got, err)
	}
	ep, err := db.GetEpisode(ctx, "episode")
	if err != nil || ep.Title != "第二束光" || ep.RuntimeSec != 42*60 || ep.Overview != "A discovery." {
		t.Fatalf("merged episode %+v, %v", ep, err)
	}
	if err := manager.Uninstall(bangumi); err != nil {
		t.Fatal(err)
	}
	if _, ok := registry.Get("bangumi"); ok {
		t.Fatal("disabled scraper is still registered")
	}
}

func TestBeePlayerSourceThroughGateway(t *testing.T) {
	const movie = "the plugin delivered a byte range"
	const subtitle = "WEBVTT\n\n00:00:00.000 --> 00:00:01.000\nHello\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"entries": []map[string]any{
				{"path": "episode.mp4", "name": "episode.mp4", "size": len(movie), "mediaKind": "video"},
				{"path": "episode.en.vtt", "name": "episode.en.vtt", "size": len(subtitle)},
				{"path": "blocked.mp4", "name": "blocked.mp4", "size": 9},
			}})
		case "/stream/episode.mp4", "/stream/episode.en.vtt":
			if r.Header.Get("X-Media-Session") != "session-for-test" {
				t.Error("plugin stream's authorized headers were lost")
			}
			body := movie
			if strings.HasSuffix(r.URL.Path, ".vtt") {
				body = subtitle
			}
			http.ServeContent(w, r, filepath.Base(r.URL.Path), time.Time{}, strings.NewReader(body))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	id := installBeePlayerFixture(t, dir, "mocksource", server.URL)
	registry := &vfs.Registry{}
	manager, err := NewManager(dir, InstanceOptions{Source: registry})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	if err := manager.PrepareInstalled(id); err != nil {
		t.Fatal(err)
	}
	source, ok := registry.Get("video-api")
	if !ok || source.Kind() != vfs.SourcePlugin {
		t.Fatalf("plugin source unavailable: %v", source)
	}
	ctx := t.Context()
	rows, err := source.List(ctx, "")
	if err != nil || len(rows) != 3 || rows[0].SourceID != source.ID() {
		t.Fatalf("plugin listing %+v, %v", rows, err)
	}
	gateway, err := vfs.NewGateway()
	if err != nil {
		t.Fatal(err)
	}
	defer gateway.Close()
	session, err := gateway.Open(ctx, source, "episode.mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if strings.Contains(session.URL, server.URL) || strings.Contains(session.URL, "session-for-test") {
		t.Fatalf("gateway disclosed the upstream: %s", session.URL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, session.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=4-9")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || res.StatusCode != http.StatusPartialContent || string(body) != movie[4:10] {
		t.Fatalf("gateway status %d body %q error %v", res.StatusCode, body, err)
	}
	sidecars, err := gateway.OpenSidecars(ctx, source, "episode.mp4")
	if err != nil || len(sidecars) != 1 || sidecars[0].Language != "en" {
		t.Fatalf("plugin subtitles %+v, %v", sidecars, err)
	}
	defer sidecars[0].Close()
	if _, _, err := source.OpenRange(ctx, "blocked.mp4", 0, -1); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("unlisted stream domain: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := source.List(cancelled, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled plugin call: %v", err)
	}
	if err := manager.Uninstall(id); err != nil {
		t.Fatal(err)
	}
	if _, ok := registry.Get("video-api"); ok {
		t.Fatal("disabled source is still registered")
	}
}

type testBeePlayerExtraHosts struct {
	danmaku DanmakuProvider
	section DetailSection
}

func (h *testBeePlayerExtraHosts) RegisterProvider(provider DanmakuProvider) error {
	h.danmaku = provider
	return nil
}

func (h *testBeePlayerExtraHosts) UnregisterProvider(string) error {
	h.danmaku = DanmakuProvider{}
	return nil
}

func (h *testBeePlayerExtraHosts) RegisterDetailSection(section DetailSection) error {
	h.section = section
	return nil
}

func (h *testBeePlayerExtraHosts) UnregisterDetailSection(string) error {
	h.section = DetailSection{}
	return nil
}

func TestBeePlayerPermissionsAndExtraBridges(t *testing.T) {
	const page = "<!doctype html><p>Stars</p>"
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "rating.html"), []byte(page), 0600); err != nil {
		t.Fatal(err)
	}
	hosts := &testBeePlayerExtraHosts{}
	manifest := Manifest{BeePlayerAPIVersion: BeePlayerAPIVersion, Permissions: []string{PermissionBeePlayerDanmaku, PermissionBeePlayerLibrary}}
	plugin, err := NewInstance(InstanceOptions{Root: dir, Manifest: manifest, Danmaku: hosts, Library: hosts, Scraper: &library.ScraperRegistry{}})
	if err != nil {
		t.Fatal(err)
	}
	defer plugin.Close()
	if _, err := plugin.Eval(`beeplayer.scraper.registerProvider({id:"bad"})`); err == nil {
		t.Fatal("scraper registered without its permission")
	}
	if _, err := plugin.Eval(`
		beeplayer.danmaku.registerProvider({id:"comments",name:"Comments",
			match(item) { return { externalId: "match-" + item.id } },
			async fetch(match) { return [{ time: 1, text: match.externalId }] }
		});
		beeplayer.library.registerDetailSection({id:"rating",title:"Rating",
			loadFile(item) { return item.bad ? "../rating.html" : "@plugin/rating.html" }
		});
	`); err != nil {
		t.Fatal(err)
	}
	match, err := hosts.danmaku.Match(t.Context(), map[string]any{"id": "episode"})
	if err != nil || !bytes.Contains(match, []byte("match-episode")) {
		t.Fatalf("danmaku match %s, %v", match, err)
	}
	comments, err := hosts.danmaku.Fetch(t.Context(), match)
	if err != nil || !bytes.Contains(comments, []byte("match-episode")) {
		t.Fatalf("danmaku fetch %s, %v", comments, err)
	}
	content, err := hosts.section.LoadFile(t.Context(), map[string]any{})
	if err != nil || string(content) != page {
		t.Fatalf("detail HTML %s, %v", content, err)
	}
	if _, err := hosts.section.LoadFile(t.Context(), map[string]any{"bad": true}); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("detail callback accepted traversal: %v", err)
	}
	if err := plugin.Close(); err != nil || hosts.section.ID != "" || hosts.danmaku.ID != "" {
		t.Fatalf("unregistering extra hosts: %v %+v", err, hosts)
	}
}

type testV2VFSHost struct {
	callbacks map[string]HostCallback
}

func (h *testV2VFSHost) VFS(_ context.Context, call HostCall) (HostResult, error) {
	if call.Method != "vfs.registerProvider" {
		return HostResult{}, fs.ErrInvalid
	}
	h.callbacks = call.Callbacks
	return HostResult{}, nil
}

func TestPluginCallbackErrorsPreserveRedactedReason(t *testing.T) {
	diag := NewDiagLog("")
	diag.RegisterSecret("test.errors", "super-secret-value")
	host := &testV2VFSHost{}
	inst, err := NewInstance(InstanceOptions{
		Root: t.TempDir(),
		VFS:  host,
		Diag: diag,
		Manifest: Manifest{
			Identifier:          "test.errors",
			BeePlayerAPIVersion: BeePlayerAPIVersionV2,
			Permissions:         []string{PermissionBeePlayerSource},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()

	if _, err := inst.Eval(`
		beeplayer.vfs.registerProvider({
			id: "demo",
			name: "Demo",
			async listForScan(mode) {
				if (mode === "message") throw new Error("站点暂时无法访问，请稍后重试");
				if (mode === "secret") throw new Error("failed with super-secret-value and token=abcd1234\n    at stack:1");
				if (mode === "empty") return Promise.reject();
				return [];
			},
			list(mode) {
				if (mode === "sync") throw new Error("sync boom");
				if (mode === "empty") throw "";
				return [];
			}
		});
	`); err != nil {
		t.Fatal(err)
	}

	listForScan := host.callbacks["0.listForScan"]
	list := host.callbacks["0.list"]
	if listForScan == nil || list == nil {
		t.Fatalf("missing vfs callbacks: %+v", host.callbacks)
	}

	if _, err := listForScan(t.Context(), "message"); err == nil || err.Error() != "站点暂时无法访问，请稍后重试" {
		t.Fatalf("rejected message error = %v", err)
	}
	if _, err := listForScan(t.Context(), "secret"); err == nil ||
		strings.Contains(err.Error(), "super-secret-value") ||
		strings.Contains(err.Error(), "abcd1234") ||
		strings.Contains(err.Error(), "at stack") ||
		!strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("secret rejection not redacted cleanly: %v", err)
	}
	if _, err := listForScan(t.Context(), "empty"); err == nil || err.Error() != "plugin callback listForScan rejected" {
		t.Fatalf("empty rejection error = %v", err)
	}
	if _, err := list(t.Context(), "sync"); err == nil || err.Error() != "sync boom" {
		t.Fatalf("sync throw error = %v", err)
	}
	if _, err := list(t.Context(), "empty"); err == nil || err.Error() != "plugin callback list failed" {
		t.Fatalf("empty sync throw error = %v", err)
	}
}
