package app

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

func newV2App(t *testing.T, dir string) *Application {
	t.Helper()
	a, err := NewApplication(dir)
	checkPluginE2E(t, err)
	t.Cleanup(func() { checkPluginE2E(t, a.Shutdown()) })
	a.Secrets = config.NewMemorySecretsStore()
	checkPluginE2E(t, a.Config.Set(config.KeyDownloadDir, t.TempDir()))
	return a
}

func configureV2Player(t *testing.T, a *Application) {
	t.Helper()
	lib, err := mpv.LoadLibrary()
	if err != nil {
		t.Skipf("libmpv unavailable: %v", err)
	}
	a.Players.Deps.NewMPV = func() *mpv.Controller { return mpv.NewNativeController(lib) }
	a.Players.Deps.Hardware = nil
	checkPluginE2E(t, a.Config.Set(config.KeyEnableAdvancedSettings, true))
	checkPluginE2E(t, a.Config.Set(config.KeyUserOptions, [][]string{{"config", "no"}, {"vo", "null"}, {"ao", "null"}}))
}

func TestV2LocalOpenKeepsMediaPlatformLazy(t *testing.T) {
	dir := t.TempDir()
	filename := filepath.Join(dir, "Local launch.wav")
	checkPluginE2E(t, os.WriteFile(filename, pluginE2EWave(), 0600))
	a := newV2App(t, dir)
	configureV2Player(t, a)
	if a.LibraryDB != nil || a.Library != nil || a.VFSGateway != nil {
		t.Fatal("NewApplication opened the media platform")
	}
	_, err := a.openRequest(ipc.OpenRequest{Files: []string{filename}, MPVOptions: map[string]string{"pause": "yes"}})
	checkPluginE2E(t, err)
	waitForPlayback(t, a.Players.Active(), func(s player.Snapshot) bool { return s.State == model.StatePaused })
	if a.LibraryDB != nil || a.Library != nil || a.WelcomeWindow != nil {
		t.Fatal("direct local launch initialized Welcome or the media platform")
	}
	if _, err := os.Stat(filepath.Join(dir, "library.sqlite")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected SQLite to remain unopened, stat returned %v", err)
	}
	history := filepath.Join(dir, "history.json")
	a.Players.Active().Shutdown()
	checkPluginE2E(t, a.History.Add(model.HistoryEntry{URL: filename, Progress: time.Second, Duration: 2 * time.Second}))
	before, err := os.ReadFile(history)
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.Secrets.Set(config.TMDBAPIKeySecret, []byte("fixture-api-key")))
	checkPluginE2E(t, a.ensureMediaPlatform())
	if _, ok := a.Library.Scrapers.Get(library.TMDBID); !ok {
		t.Fatal("TMDB scraper did not load the keychain credential")
	}
	if a.Library.Scanner == nil || a.Library.Scrapers == nil || a.Downloads == nil || a.CloudSync == nil || a.VFSGateway != nil {
		t.Fatal("lazy startup left services missing or opened a gateway without remote media")
	}
	migrated, err := a.LibraryDB.GetWatchProgress(t.Context(), filename)
	checkPluginE2E(t, err)
	after, err := os.ReadFile(history)
	checkPluginE2E(t, err)
	if migrated.PositionSec != 1 || !bytes.Equal(before, after) {
		t.Fatalf("history migration changed the input or lost progress: %+v", migrated)
	}
	checkPluginE2E(t, a.LibraryDB.DeleteWatchProgress(t.Context(), filename))
	checkPluginE2E(t, a.ensureMediaPlatform())
	if _, err := a.LibraryDB.GetWatchProgress(t.Context(), filename); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("second initialization reimported deleted history: %v", err)
	}
}

type v2Bucket struct {
	t     *testing.T
	mu    sync.Mutex
	files map[string][]byte
}

func (b *v2Bucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=v2-access/") {
		b.t.Error("missing source credentials in S3 request")
		w.WriteHeader(http.StatusForbidden)
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if r.URL.Path == "/bucket" && r.URL.Query().Get("list-type") == "2" {
		prefix := r.URL.Query().Get("prefix")
		io.WriteString(w, "<ListBucketResult>")
		for _, key := range slices.Sorted(maps.Keys(b.files)) {
			if !strings.HasPrefix(key, prefix) || strings.Contains(strings.TrimPrefix(key, prefix), "/") {
				continue
			}
			io.WriteString(w, "<Contents><Key>")
			_ = xml.EscapeText(w, []byte(key))
			fmt.Fprintf(w, "</Key><Size>%d</Size><ETag>&quot;fixture&quot;</ETag></Contents>", len(b.files[key]))
		}
		io.WriteString(w, "</ListBucketResult>")
		return
	}
	key, ok := strings.CutPrefix(r.URL.Path, "/bucket/")
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodPut {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if bytes.Contains(data, []byte("v2-secret")) || bytes.Contains(data, []byte("secret_ref")) {
			b.t.Error("sync uploaded credentials")
		}
		b.files[key] = data
		w.WriteHeader(http.StatusCreated)
		return
	}
	data, ok := b.files[key]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("ETag", `"fixture"`)
	http.ServeContent(w, r, key, time.Time{}, bytes.NewReader(data))
}

func addV2Bucket(t *testing.T, a *Application, addr string) library.Source {
	t.Helper()
	source, err := a.AddVFSSource(t.Context(), welcome.SourceConfig{Kind: "r2", Name: "Test R2", Endpoint: addr,
		Bucket: "bucket", Region: "auto", ForcePathStyle: true, AccessKeyID: "v2-access", SecretAccessKey: "v2-secret"})
	checkPluginE2E(t, err)
	keychain, err := a.Secrets.Get(source.SecretRef)
	checkPluginE2E(t, err)
	if !bytes.Contains(keychain, []byte("v2-secret")) || strings.Contains(source.ConfigJSON, "v2-secret") || strings.Contains(source.ConfigJSON, "v2-access") {
		t.Fatal("source credentials escaped their keychain entry")
	}
	return source
}

func TestV2R2ScanStreamTranscriptDownloadAndProgress(t *testing.T) {
	const filename = "Northern Lights (2024).mp4"
	const caption = "1\n00:00:00,100 --> 00:00:01,900\nFrom the R2 subtitle\n"
	wave := pluginE2EWave()
	bucket := httptest.NewServer(&v2Bucket{t: t, files: map[string][]byte{
		filename: wave, "Northern Lights (2024).en.srt": []byte(caption),
	}})
	defer bucket.Close()
	a := newV2App(t, t.TempDir())
	configureV2Player(t, a)
	ctx := t.Context()
	source := addV2Bucket(t, a, bucket.URL)
	_, err := a.ScanSource(ctx, source.ID)
	checkPluginE2E(t, err)
	matches, err := a.Library.Search(ctx, "Northern Lights", 10)
	checkPluginE2E(t, err)
	if len(matches) != 1 || matches[0].Item.Year != 2024 {
		t.Fatalf("unexpected search results: %+v", matches)
	}
	file, err := a.LibraryDB.FindMediaFile(ctx, source.ID, filename)
	checkPluginE2E(t, err)
	if a.VFSGateway != nil {
		t.Fatal("source setup or scanning started the gateway")
	}
	remote, _, err := a.resolveVFSPlayback(ctx, file)
	checkPluginE2E(t, err)
	defer remote.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, remote.URL, nil)
	checkPluginE2E(t, err)
	req.Header.Set("Range", "bytes=4-9")
	resp, err := http.DefaultClient.Do(req)
	checkPluginE2E(t, err)
	data, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	checkPluginE2E(t, err)
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(data, wave[4:10]) {
		t.Fatalf("gateway range response %d %q", resp.StatusCode, data)
	}
	if len(remote.Subtitles) != 1 || remote.Subtitles[0].Language != "en" {
		t.Fatalf("gateway subtitles: %+v", remote.Subtitles)
	}
	cues, err := sidebar.LoadExternalTranscript(ctx, remote.Subtitles[0].URL, "utf-8")
	checkPluginE2E(t, err)
	if len(cues) != 1 || cues[0].Text != "From the R2 subtitle" {
		t.Fatalf("parsed transcript: %+v", cues)
	}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("loopback playback attempted to use the configured proxy: %s", r.URL.Path)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	checkPluginE2E(t, a.Config.Set(config.KeyHttpProxy, proxy.URL))
	checkPluginE2E(t, a.PlayVFS(ctx, source.ID, filename))
	remoteCore := a.Players.Active()
	waitForPlayback(t, remoteCore, func(s player.Snapshot) bool {
		return strings.HasPrefix(s.CurrentURL, "http://127.0.0.1:") &&
			slices.ContainsFunc(s.SubTracks, func(track model.Track) bool {
				return track.External && strings.HasSuffix(track.ExternalFilename, ".en.srt")
			})
	})
	checkPluginE2E(t, remoteCore.Stop())
	waitForPlayback(t, remoteCore, func(s player.Snapshot) bool { return s.State == model.StateIdle })

	rows, err := a.EnqueueDownload(ctx, source.ID, filename)
	checkPluginE2E(t, err)
	if len(rows) != 2 || rows[1].ParentID != rows[0].ID {
		t.Fatalf("expected offline video and subtitle tasks: %+v", rows)
	}
	if !awaitPluginCondition(8*time.Second, func() bool {
		for _, input := range rows {
			row, err := a.LibraryDB.GetDownload(ctx, input.ID)
			if err != nil || row.State != download.StateCompleted {
				return false
			}
		}
		return true
	}) {
		tasks, _ := a.LibraryDB.ListDownloads(ctx)
		t.Fatalf("offline transfer did not complete: %+v", tasks)
	}
	local, err := a.DownloadResolver.Resolve(ctx, source.ID, filename, "")
	checkPluginE2E(t, err)
	if local.LocalPath != rows[0].LocalPath || local.OriginFileID != file.ID {
		t.Fatalf("offline resolution lost its origin: %+v", local)
	}
	bucket.Close()
	checkPluginE2E(t, a.PlayMediaItem(ctx, matches[0].Item.ID, ""))
	core := a.Players.Active()
	waitForPlayback(t, core, func(s player.Snapshot) bool {
		return s.CurrentURL == rows[0].LocalPath && s.Position > 0.1
	})
	checkPluginE2E(t, core.Pause())
	if !awaitPluginCondition(6*time.Second, func() bool {
		progress, err := a.LibraryDB.GetWatchProgress(ctx, file.ID)
		return err == nil && progress.PositionSec > 0 && progress.DurationSec >= 1
	}) {
		t.Fatal("offline playback progress was not written to the origin")
	}
	checkPluginE2E(t, core.Resume())
	if !awaitPluginCondition(7*time.Second, func() bool {
		progress, err := a.LibraryDB.GetWatchProgress(ctx, file.ID)
		return err == nil && progress.Watched
	}) {
		t.Fatal("end of offline playback did not mark the origin watched")
	}
}

func TestV2ApplicationRestoresPluginHostsBeforePlatform(t *testing.T) {
	dir := t.TempDir()
	plugins := filepath.Join(dir, "plugins")
	root := filepath.Join(plugins, "platform.iinaplugin")
	checkPluginE2E(t, os.MkdirAll(root, 0700))
	checkPluginE2E(t, os.WriteFile(filepath.Join(plugins, ".enabled.json"), []byte(`{"io.test.platform":true}`), 0600))
	checkPluginE2E(t, os.WriteFile(filepath.Join(root, "Info.json"), []byte(`{
		"name":"Runtime fixture","identifier":"io.test.platform","version":"1.0.0","author":{"name":"Tests"},
		"entry":"main.js","beeplayerApiVersion":1,
		"permissions":["beeplayer-scraper","beeplayer-source","beeplayer-danmaku","beeplayer-library"]
	}`), 0600))
	checkPluginE2E(t, os.WriteFile(filepath.Join(root, "main.js"), []byte(`
		beeplayer.scraper.registerProvider({id:"fixture.scraper",name:"Fixture",kinds:["movie"],
			search(){return [{externalId:"1",title:"Fixture"}]},
			getDetail(){return {externalId:"1",title:"Fixture",overview:"From JS"}}});
		const file = {path:"Fixture.mp4",name:"Fixture.mp4",size:128,mediaKind:"video"};
		beeplayer.source.registerProvider({id:"fixture.source",name:"Fixture Source",
			list(){return [file]},stat(){return file},resolveStream(){return {url:"https://fixture.invalid/video.mp4"}}});
		beeplayer.danmaku.registerProvider({id:"fixture.danmaku",name:"Fixture",match(){return {}},fetch(){return []}});
		beeplayer.library.registerDetailSection({id:"fixture.detail",title:"Fixture",loadFile:"detail.html"});
	`), 0600))
	checkPluginE2E(t, os.WriteFile(filepath.Join(root, "detail.html"), []byte("<h1>Plugin detail</h1>"), 0600))
	a := newV2App(t, dir)
	if a.LibraryDB != nil {
		t.Fatal("restoring registered plug-ins opened SQLite")
	}
	checkPluginE2E(t, a.ensureMediaPlatform())
	if _, ok := a.Library.Scrapers.Get("fixture.scraper"); !ok {
		t.Fatal("JS scraper missing from the application registry")
	}
	source, ok := a.VFSRegistry.Get("fixture.source")
	if !ok {
		t.Fatal("JS source missing from the application registry")
	}
	listed, err := source.List(t.Context(), "")
	checkPluginE2E(t, err)
	if len(listed) != 1 || listed[0].Path != "Fixture.mp4" {
		t.Fatalf("JS source returned %+v", listed)
	}
	_, err = a.ScanSource(t.Context(), source.ID())
	checkPluginE2E(t, err)
	rows, err := a.Library.Search(t.Context(), "Fixture", 10)
	checkPluginE2E(t, err)
	if len(rows) != 1 || rows[0].Item.Overview != "From JS" {
		t.Fatalf("JS scrape did not update indexed item: %+v", rows)
	}
	sections := a.welcomeDetailSections(&welcome.MediaDetail{})
	if len(sections) != 1 || len(a.DanmakuProviders()) != 1 {
		t.Fatal("JS detail and danmaku wrappers were not registered")
	}
	data, err := sections[0].LoadHTML(t.Context())
	checkPluginE2E(t, err)
	if string(data) != "<h1>Plugin detail</h1>" {
		t.Fatalf("plugin detail returned %q", data)
	}
	checkPluginE2E(t, a.Plugins.Disable("io.test.platform"))
	if _, ok := a.VFSRegistry.Get(source.ID()); ok || len(a.Library.Scrapers.List()) != 0 ||
		len(a.welcomeDetailSections(&welcome.MediaDetail{})) != 0 || len(a.DanmakuProviders()) != 0 {
		t.Fatal("disabling the plugin left its providers registered")
	}
}

func TestV2TwoApplicationCloudSync(t *testing.T) {
	store := &v2Bucket{t: t, files: make(map[string][]byte)}
	remote := httptest.NewServer(store)
	defer remote.Close()
	one := newV2App(t, t.TempDir())
	two := newV2App(t, t.TempDir())
	ctx := t.Context()
	for _, a := range []*Application{one, two} {
		src := addV2Bucket(t, a, remote.URL)
		checkPluginE2E(t, a.Config.Set(config.KeyCloudSyncSourceID, src.ID))
		checkPluginE2E(t, a.Config.Set(config.KeyCloudSyncEnabled, true))
	}
	if one.CloudSync.Device == two.CloudSync.Device {
		t.Fatal("both applications share a device ID")
	}
	checkPluginE2E(t, one.LibraryDB.PutWatchProgress(ctx, library.WatchProgress{MediaKey: "shared-item",
		PositionSec: 12, DurationSec: 90, LastPlayedAt: time.Now()}))
	checkPluginE2E(t, two.LibraryDB.SetFavorite(ctx, "shared-item", true))
	checkPluginE2E(t, one.SyncCloud(ctx))
	checkPluginE2E(t, two.SyncCloud(ctx))
	checkPluginE2E(t, one.SyncCloud(ctx))
	progress, err := two.LibraryDB.GetWatchProgress(ctx, "shared-item")
	checkPluginE2E(t, err)
	favorites, err := one.LibraryDB.ListFavorites(ctx)
	checkPluginE2E(t, err)
	if progress.PositionSec != 12 || !slices.Contains(favorites, "shared-item") {
		t.Fatalf("two-device sync did not converge: %+v, %v", progress, favorites)
	}
	checkPluginE2E(t, two.SyncCloud(ctx))
	store.mu.Lock()
	defer store.mu.Unlock()
	for name := range store.files {
		if !strings.HasPrefix(name, "beeplayer-sync/beeplayer-sync-") {
			t.Errorf("snapshot outside configured folder: %s", name)
		}
	}
}
