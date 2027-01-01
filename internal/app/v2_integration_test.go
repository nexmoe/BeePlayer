package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/download"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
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

func disableV2BuiltinMetadata(t *testing.T, a *Application) {
	t.Helper()
	if a.Plugins.Plugin("io.beeplayer.scraper.bilibili-pgc") != nil {
		checkPluginE2E(t, a.Plugins.Uninstall("io.beeplayer.scraper.bilibili-pgc"))
	}
	for _, key := range []config.Key{
		config.KeyScraperDoubanEnabled,
		config.KeyScraperBangumiEnabled,
		config.KeyScraperTVmazeEnabled,
		config.KeyScraperITunesEnabled,
	} {
		checkPluginE2E(t, a.Config.Set(key, false))
	}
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
	checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, "en"))
	checkPluginE2E(t, a.Secrets.Set(config.TMDBAPIKeySecret, []byte("fixture-api-key")))
	checkPluginE2E(t, a.ensureMediaPlatform())
	if !a.HasTMDB() || !slices.Equal(a.ActiveScraperNames(), []string{"TMDB", "TVmaze", "Apple TV", "Douban", "Bangumi", "Bilibili Anime & TV Scraper"}) {
		t.Fatalf("unexpected provider status with a keychain credential: %v", a.ActiveScraperNames())
	}
	if a.Library.Scanner == nil || a.Library.Scrapers == nil || a.Downloads == nil || a.SyncV2 == nil || a.VFSGateway != nil {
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

func TestV2InitialScanAndTMDBPendingScrape(t *testing.T) {
	const filename = "Northern Lights (2024).mp4"
	listStarted, releaseList := make(chan struct{}), make(chan struct{})
	unblockList := sync.OnceFunc(func() { close(releaseList) })
	var lists atomic.Int32
	bucket := &v2Bucket{t: t, files: map[string][]byte{filename: []byte("fixture video")}}
	sourceServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("list-type") == "2" && lists.Add(1) == 1 {
			close(listStarted)
			select {
			case <-releaseList:
			case <-r.Context().Done():
				return
			}
		}
		bucket.ServeHTTP(w, r)
	}))
	defer sourceServer.Close()
	defer unblockList()

	detailStarted, releaseDetail := make(chan struct{}), make(chan struct{})
	unblockDetail := sync.OnceFunc(func() { close(releaseDetail) })
	var detailCalls atomic.Int32
	tmdb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if r.Header.Get("Authorization") != "Bearer fixture-access-token" || query.Has("api_key") {
			t.Error("incorrect TMDB fixture authentication")
		}
		switch r.URL.Path {
		case "/3/search/movie":
			switch query.Get("query") {
			case "Northern Lights":
				if query.Get("language") != "ja-JP" || query.Get("year") != "2024" {
					t.Errorf("initial scrape search parameters %s", r.URL.RawQuery)
				}
				io.WriteString(w, `{"results":[{"id":11,"title":"Northern Lights","release_date":"2024-01-01"}]}`)
			case "Alternate":
				if query.Get("language") != "ko-KR" || query.Has("year") {
					t.Errorf("rematch search parameters %s", r.URL.RawQuery)
				}
				io.WriteString(w, `{"results":[{"id":12,"title":"Alternate","overview":"Candidate summary","poster_path":"/alternate.jpg"}]}`)
			default:
				t.Errorf("unexpected search query %q", query.Get("query"))
				http.NotFound(w, r)
			}
		case "/3/movie/11":
			if query.Get("language") != "ja-JP" {
				t.Errorf("initial scrape detail language %q", query.Get("language"))
			}
			if detailCalls.Add(1) == 1 {
				close(detailStarted)
				select {
				case <-releaseDetail:
				case <-r.Context().Done():
					return
				}
			}
			io.WriteString(w, `{"id":11,"title":"Northern Lights","overview":"Scraped without a rescan","poster_path":"/first.jpg"}`)
		case "/3/movie/12":
			if query.Get("language") != "ko-KR" {
				t.Errorf("rematch detail language %q", query.Get("language"))
			}
			io.WriteString(w, `{"id":12,"title":"Alternate","overview":"Rematched","poster_path":"/alternate.jpg"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer tmdb.Close()
	defer unblockDetail()

	a := newV2App(t, t.TempDir())
	ctx := t.Context()
	disableV2BuiltinMetadata(t, a)
	checkPluginE2E(t, a.Config.Set(config.KeyLibraryAutoScan, false))
	checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, "ja"))
	checkPluginE2E(t, a.Config.Set(config.KeyTmdbMirrorURL, tmdb.URL+"/3"))
	checkPluginE2E(t, a.Config.Set(config.KeyTmdbImageMirrorURL, tmdb.URL+"/first-images"))
	source := addV2Bucket(t, a, sourceServer.URL)
	waitForPluginSignal(t, "automatic source listing", listStarted)
	if progress, ok := a.SourceScanProgress(source.ID); !ok || progress.Phase != "scanning" {
		t.Fatalf("source progress %+v, active %v", progress, ok)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := a.ScanSource(cancelled, source.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting for initial scan ignored cancellation: %v", err)
	}
	unblockList()
	waitForPlugin(t, "initial scan completion", func() bool {
		_, active := a.SourceScanProgress(source.ID)
		return !active
	})
	file, err := a.LibraryDB.FindMediaFile(ctx, source.ID, filename)
	checkPluginE2E(t, err)
	if a.HasScrapers() {
		t.Fatal("unexpected scraper before credential save")
	}
	if st := (welcomeLibrary{welcomeBridge{app: a}}).ScraperStatus(); st.HasMovieSeriesScraper || st.PendingMovieSeries != 1 {
		t.Fatalf("unexpected ScraperStatus before credential save: %+v", st)
	}
	if _, err := a.SearchRematchCandidates(ctx, file.ItemID, ""); !errors.Is(err, library.ErrNoScrapers) {
		t.Fatalf("rematch search without provider: %v", err)
	}

	completed := make(chan library.ScanProgress, 1)
	off := a.media.changes.subscribe(func() {
		if progress, active := a.GlobalScrapeProgress(); active && progress.ScrapeDone > 0 {
			select {
			case completed <- progress:
			default:
			}
		}
	})
	defer off()
	checkPluginE2E(t, a.SetTMDBAPIKey(" Bearer fixture-access-token "))
	waitForPluginSignal(t, "automatic pending scrape", detailStarted)
	if progress, active := a.GlobalScrapeProgress(); !active || progress.Phase != "scraping" ||
		progress.ScrapeDone != 0 || progress.ScrapeTotal != 1 || !a.HasScrapers() {
		t.Fatalf("initial global progress %+v, active %v", progress, active)
	}
	joined := make(chan error, 1)
	go func() { joined <- a.ScrapePendingAll(ctx) }()
	unblockDetail()
	select {
	case err := <-joined:
		checkPluginE2E(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("concurrent pending scrape did not complete")
	}
	select {
	case progress := <-completed:
		if progress.ScrapeDone != 1 || progress.ScrapeTotal != 1 || progress.CurrentTitle != "Northern Lights" {
			t.Fatalf("completed global progress: %+v", progress)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing global completion notification")
	}
	if _, active := a.GlobalScrapeProgress(); active {
		t.Fatal("finished global scrape left progress visible")
	}
	item, err := a.LibraryDB.GetMediaItem(ctx, file.ItemID)
	checkPluginE2E(t, err)
	if item.Overview != "Scraped without a rescan" || item.PosterKey != tmdb.URL+"/first-images/w780/first.jpg" ||
		detailCalls.Load() != 1 || lists.Load() != 1 {
		t.Fatalf("unexpected pending scrape result %+v, detail calls %d, listings %d", item, detailCalls.Load(), lists.Load())
	}
	if st := (welcomeLibrary{welcomeBridge{app: a}}).ScraperStatus(); !st.HasMovieSeriesScraper || st.PendingMovieSeries != 0 {
		t.Fatalf("unexpected ScraperStatus after pending scrape: %+v", st)
	}

	checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, "ko"))
	checkPluginE2E(t, a.Config.Set(config.KeyTmdbImageMirrorURL, tmdb.URL+"/new-images"))
	candidates, err := a.SearchRematchCandidates(ctx, item.ID, " Alternate ")
	checkPluginE2E(t, err)
	if len(candidates) != 1 || candidates[0].Overview != "Candidate summary" ||
		candidates[0].PosterURL != tmdb.URL+"/new-images/w342/alternate.jpg" {
		t.Fatalf("rematch candidates %+v", candidates)
	}
	checkPluginE2E(t, a.ApplyRematch(ctx, item.ID, candidates[0].ProviderID, candidates[0].ExternalID, true))
	item, err = a.LibraryDB.GetMediaItem(ctx, item.ID)
	checkPluginE2E(t, err)
	if !item.ScrapeLocked || item.Title != "Alternate" || item.Overview != "Rematched" ||
		item.PosterKey != tmdb.URL+"/new-images/w780/alternate.jpg" {
		t.Fatalf("rematched item %+v", item)
	}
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
	disableV2BuiltinMetadata(t, a)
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
	historyURL := sourcePlayURL(source.ID, filename)
	history := a.History.Entries()
	expectedHistoryURL := historyURLWithWork(historyURL, personalMedia{
		itemID: matches[0].Item.ID, work: itemDetailIdentity(matches[0].Item),
	})
	if len(history) != 1 || history[0].URL != expectedHistoryURL || history[0].Name != "Northern Lights" ||
		history[0].SourceName != source.Name || !history[0].IsNetwork {
		t.Fatalf("remote playback history = %+v", history)
	}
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
	// Older clients can leave both an indexed item and a downloaded path in history.
	checkPluginE2E(t, a.History.Add(model.HistoryEntry{URL: filePlayURL(file), Name: filename, IsNetwork: true}))
	checkPluginE2E(t, a.History.Add(model.HistoryEntry{URL: rows[0].LocalPath}))
	a.openRecent(historyURL)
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
	if replay := a.History.Entries(); len(replay) != 1 || replay[0].URL != expectedHistoryURL || !replay[0].Date.After(history[0].Date) {
		t.Fatalf("offline replay history = %+v", replay)
	}
	checkPluginE2E(t, core.Resume())
	if !awaitPluginCondition(7*time.Second, func() bool {
		progress, err := a.LibraryDB.GetWatchProgress(ctx, file.ID)
		return err == nil && progress.Watched
	}) {
		t.Fatal("end of offline playback did not mark the origin watched")
	}
	checkPluginE2E(t, a.DeleteVFSSource(ctx, source.ID))
	for _, task := range rows {
		kept, err := a.LibraryDB.GetDownload(ctx, task.ID)
		checkPluginE2E(t, err)
		if kept.SourceID != "beeplayer.offline" || kept.State != download.StateCompleted || kept.LocalPath != task.LocalPath {
			t.Fatalf("source deletion lost the offline task: %+v", kept)
		}
		_, err = os.Stat(task.LocalPath)
		checkPluginE2E(t, err)
	}
	copy, err := a.LibraryDB.GetMediaFile(ctx, "offline:"+rows[0].ID)
	checkPluginE2E(t, err)
	if copy.OriginFileID != "" || copy.ItemID != matches[0].Item.ID {
		t.Fatalf("source deletion did not preserve the work association: %+v", copy)
	}
	a.openRecent(expectedHistoryURL)
	waitForPlayback(t, a.Players.Active(), func(s player.Snapshot) bool {
		return s.CurrentURL == rows[0].LocalPath && s.Position > 0.1
	})
}

func TestV2ApplicationRestoresPluginHostsBeforePlatform(t *testing.T) {
	dir := t.TempDir()
	plugins := filepath.Join(dir, "plugins")
	root := filepath.Join(plugins, "platform.beeplugin")
	checkPluginE2E(t, os.MkdirAll(root, 0700))
	checkPluginE2E(t, os.WriteFile(filepath.Join(plugins, ".enabled.json"), []byte(`{"io.test.platform":true}`), 0600))
	checkPluginE2E(t, os.WriteFile(filepath.Join(root, "Info.json"), []byte(`{
		"name":"Runtime fixture","identifier":"io.test.platform","version":"1.0.0","author":{"name":"Tests"},
		"entry":"main.js","beeplayerApiVersion":1,
		"permissions":["beeplayer-scraper","beeplayer-source","beeplayer-danmaku","beeplayer-library","network-request"],
		"allowedDomains":["fixture.invalid"]
	}`), 0600))
	checkPluginE2E(t, os.WriteFile(filepath.Join(root, "main.js"), []byte(`
		beeplayer.scraper.registerProvider({id:"fixture.scraper",name:"Fixture",kinds:["movie"],
			search(query){return [{externalId:"1",title:"Fixture",overview:"JS candidate",
				posterUrl:query.title==="Blocked"?"https://unlisted.invalid/poster.jpg":"https://fixture.invalid/preview.jpg"}]},
			getDetail(){return {externalId:"1",title:"Fixture",overview:"From JS",posterUrl:"https://fixture.invalid/poster.jpg"}}});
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
	checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, "zh-Hans"))
	checkPluginE2E(t, a.ensureMediaPlatform())
	if _, ok := a.Library.Scrapers.Get("fixture.scraper"); !ok {
		t.Fatal("JS scraper missing from the application registry")
	}
	if got := a.ActiveScraperNames(); !slices.Equal(got, []string{"Douban", "Bangumi", "TVmaze", "Apple TV", "哔哩哔哩番剧刮削器", "Fixture"}) {
		t.Fatalf("active scraper names: %v", got)
	}
	disableV2BuiltinMetadata(t, a)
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
	if len(rows) != 1 || rows[0].Item.Overview != "From JS" || rows[0].Item.PosterKey != "https://fixture.invalid/poster.jpg" {
		t.Fatalf("JS scrape did not update indexed item: %+v", rows)
	}
	candidates, err := a.SearchRematchCandidates(t.Context(), rows[0].Item.ID, "")
	checkPluginE2E(t, err)
	if len(candidates) != 1 || candidates[0].Overview != "JS candidate" || candidates[0].PosterURL != "https://fixture.invalid/preview.jpg" {
		t.Fatalf("JS rematch candidate lost preview metadata: %+v", candidates)
	}
	if _, err := a.SearchRematchCandidates(t.Context(), rows[0].Item.ID, "Blocked"); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("JS rematch candidate bypassed artwork permissions: %v", err)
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
	checkPluginE2E(t, a.Plugins.Uninstall("io.test.platform"))
	_, scraperRegistered := a.Library.Scrapers.Get("fixture.scraper")
	if _, ok := a.VFSRegistry.Get(source.ID()); ok || scraperRegistered || a.HasScrapers() ||
		len(a.welcomeDetailSections(&welcome.MediaDetail{})) != 0 || len(a.DanmakuProviders()) != 0 {
		t.Fatal("disabling the plugin left its providers registered")
	}
}

func TestV2TwoApplicationCloudSync(t *testing.T) {
	backend := syncv2.NewMemoryCloudKitBackend()
	one, two := newSyncV2App(t, backend), newSyncV2App(t, backend)
	ctx := t.Context()
	if one.SyncV2.device.DeviceID == two.SyncV2.device.DeviceID {
		t.Fatal("shared device ID")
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
	if n, err := two.LibraryDB.CountSyncOutbox(ctx); err != nil || n != 0 {
		t.Fatalf("echoed %d rows: %v", n, err)
	}
}

func TestV2SettingsLazyMediaInitAndLiveSourceRefresh(t *testing.T) {
	a := newV2App(t, t.TempDir())
	disableV2BuiltinMetadata(t, a)
	a.SettingsWindow = settings.New(settings.SettingsDeps{
		Config:           a.Config,
		Secrets:          a.Secrets,
		Plugins:          a.Plugins,
		OnPageSelected:   a.prepareSettingsPage,
		OnTMDBKeyChanged: a.reloadTMDB,
		OnCloudSync:      a.SyncCloud,
		OnScanLibraryNow: a.ScanAllSources,
	})

	if a.LibraryDB != nil || a.VFSRegistry != nil {
		t.Fatal("media platform should remain lazy before opening v0.2 settings pages")
	}

	// Visiting PageLibrary triggers lazy media platform init and injects services into SettingsWindow.
	a.SettingsWindow.SelectPage(settings.PageLibrary)
	if a.LibraryDB == nil || a.Library == nil || a.VFSRegistry == nil || a.Downloads == nil || a.SyncV2 == nil {
		t.Fatal("prepareSettingsPage(PageLibrary) did not initialize media platform services")
	}

	// Adding a local source via WelcomeWindow bridge refreshes SettingsWindow live (sync sources + library scan).
	mediaDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(mediaDir, "Arrival (2016).mp4"), pluginE2EWave(), 0o600); err != nil {
		t.Fatal(err)
	}
	sourcesBridge := welcomeSources{welcomeBridge{app: a}}
	added, err := sourcesBridge.AddSource(welcome.SourceConfig{
		Kind:      welcome.SourceLocal,
		Name:      "Local Archive",
		LocalPath: mediaDir,
	})
	checkPluginE2E(t, err)
	a.SettingsWindow.Sync().RefreshSyncSources()
	if _, err := a.LibraryDB.GetSource(t.Context(), added.ID); err != nil {
		t.Fatal(err)
	}
	if got := a.SettingsWindow.Sync().Status().Channel; got != "off" {
		t.Fatalf("expected inactive sync controller, got %q", got)
	}

	// ScanAllSources scans enabled sources cleanly.
	checkPluginE2E(t, a.SettingsWindow.Library().ScanAllNow(t.Context()))
	matches, err := a.Library.Search(t.Context(), "Arrival", 10)
	checkPluginE2E(t, err)
	if len(matches) != 1 {
		t.Fatalf("expected Arrival indexed by ScanAllNow, got %+v", matches)
	}

	// Removing the source via WelcomeWindow bridge refreshes SettingsWindow live.
	checkPluginE2E(t, sourcesBridge.RemoveSource(added.ID))
	a.SettingsWindow.Sync().RefreshSyncSources()
	if _, err := a.LibraryDB.GetSource(t.Context(), added.ID); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("source remained after removal: %v", err)
	}
}

func TestV2AddLocalWebVideoSourceScansAndScrapesAutomatically(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}
	a := newV2App(t, t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	disableV2BuiltinMetadata(t, a)
	checkPluginE2E(t, a.Config.Set(config.KeyLibraryAutoScan, false))
	checkPluginE2E(t, a.ensureMediaPlatform())
	if a.HasScrapers() {
		t.Fatal("video scrapers must leave the movie scraper status unset")
	}
	for _, id := range []string{library.YouTubeID, library.BilibiliID} {
		if p, ok := a.Library.Scrapers.Get(id); !ok || !slices.Equal(p.Kinds(), []string{"video"}) {
			t.Fatalf("built-in provider %q is missing", id)
		}
	}
	var onlineCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		onlineCalls.Add(1)
		if r.URL.Path != "/x/web-interface/view" || r.URL.Query().Get("bvid") != "BV1ab2cD3eFg" {
			t.Errorf("unexpected scraper request %q", r.URL)
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, `{"code":0,"data":{"title":"Online Bilibili title","desc":"Bilibili overview","owner":{"name":"光影学院"},"pic":"//i0.hdslb.com/fixture.webp"}}`)
	}))
	defer server.Close()
	opts := library.WebVideoScraperOptions{BaseURL: server.URL, Client: server.Client()}
	bili, err := library.NewBilibiliScraper(opts)
	checkPluginE2E(t, err)
	youtube, err := library.NewYouTubeScraper(opts)
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.Library.Scrapers.ReplaceProvider(bili))
	checkPluginE2E(t, a.Library.Scrapers.ReplaceProvider(youtube))

	dir := t.TempDir()
	cover := filepath.Join(dir, "cover.webp")
	webp, err := base64.StdEncoding.DecodeString("UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoQABAAAgA0JaQAA3AA/vv9UAA=")
	checkPluginE2E(t, err)
	checkPluginE2E(t, os.WriteFile(cover, webp, 0600))
	const embedded = "Motion Studio 5.1 - Fixture (2160p, av.08, youtube, 1-abCD2eF34) via VidBee.mkv"
	const online = "Draft [BV1ab2cD3eFg].mp4"
	const frame = "Episode S10E13.mp4"
	generate := func(name string, options ...string) {
		t.Helper()
		args := []string{"-v", "error", "-nostdin", "-f", "lavfi", "-i", "color=s=64x36:r=10:d=1", "-c:v", "mpeg4"}
		args = append(args, options...)
		out, err := exec.CommandContext(ctx, ffmpeg, append(args, filepath.Join(dir, name))...).CombinedOutput()
		if err != nil {
			t.Fatalf("generate %s: %v: %s", name, err, out)
		}
	}
	generate(embedded, "-metadata", "title=Motion Studio 5.1", "-metadata", "artist=Fixture creator",
		"-metadata", "PURL=https://www.youtube.com/watch?v=1-abCD2eF34", "-metadata", "DESCRIPTION=Embedded overview",
		"-attach", cover, "-metadata:s:t", "mimetype=image/webp")
	generate(online)
	generate(frame)
	checkPluginE2E(t, os.WriteFile(filepath.Join(dir, "Episode S10E13.info.json"),
		[]byte(`{"title":"Episode S10E13","channel":"Podcast channel","webpage_url":"https://www.xiaoyuzhoufm.com/episode/123"}`), 0600))
	checkPluginE2E(t, os.Mkdir(filepath.Join(dir, ".vidbee"), 0700))
	generate(".vidbee/Hidden.mp4")

	var published atomic.Bool
	unsubscribe := a.media.changes.subscribe(func() {
		if items, err := a.LibraryDB.Search(ctx, "Motion", 2); err == nil && len(items) == 1 {
			published.Store(true)
		}
	})
	defer unsubscribe()
	src, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourceLocal, Name: "Downloaded web videos", LocalPath: dir})
	checkPluginE2E(t, err)
	if !awaitPluginCondition(10*time.Second, func() bool {
		a.media.sourceMu.Lock()
		defer a.media.sourceMu.Unlock()
		return !a.media.scanTimes[src.ID].IsZero() || a.media.sourceErrors[src.ID] != nil
	}) {
		t.Fatal("initial scan did not finish")
	}
	a.media.sourceMu.Lock()
	scanErr := a.media.sourceErrors[src.ID]
	a.media.sourceMu.Unlock()
	checkPluginE2E(t, scanErr)
	if !published.Load() || onlineCalls.Load() != 1 {
		t.Fatalf("library update notification=%t online calls=%d", published.Load(), onlineCalls.Load())
	}
	items, err := a.LibraryDB.ListMediaItems(ctx)
	checkPluginE2E(t, err)
	if len(items) != 3 {
		t.Fatalf("expected 3 visible videos, got %+v", items)
	}
	get := func(name string) (library.MediaFile, library.MediaItem) {
		t.Helper()
		file, err := a.LibraryDB.FindMediaFile(ctx, src.ID, name)
		checkPluginE2E(t, err)
		item, err := a.LibraryDB.GetMediaItem(ctx, file.ItemID)
		checkPluginE2E(t, err)
		if file.EpisodeID != "" || item.Kind != "video" || file.DurationSec != 1 || fileCodecs(file).VideoCodec != "mpeg4" {
			t.Fatalf("%s was indexed incorrectly: %+v %+v", name, file, item)
		}
		return file, item
	}
	_, local := get(embedded)
	if local.Title != "Motion Studio 5.1" || local.Creator != "Fixture creator" || local.Overview != "Embedded overview" ||
		local.Platform != "youtube" || !strings.HasPrefix(local.PosterKey, "embedded:") || local.PosterKey != local.BackdropKey {
		t.Fatalf("embedded video: %+v", local)
	}
	art, err := a.Library.Artwork.Get(ctx, local.PosterKey, library.ArtworkOriginal)
	checkPluginE2E(t, err)
	if !bytes.Equal(art, webp) {
		t.Fatal("artwork loader failed to return the embedded WebP cover")
	}
	_, scraped := get(online)
	if scraped.Title != "Online Bilibili title" || scraped.Creator != "光影学院" || scraped.Overview != "Bilibili overview" ||
		scraped.Platform != "bilibili" || scraped.PosterKey != "https://i0.hdslb.com/fixture.webp" {
		t.Fatalf("video was not scraped immediately: %+v", scraped)
	}
	_, noCover := get(frame)
	if noCover.Title != "Episode S10E13" || noCover.Platform != "xiaoyuzhou" || noCover.PosterKey != noCover.BackdropKey ||
		!strings.HasPrefix(noCover.PosterKey, "frame:") {
		t.Fatalf("podcast classification or frame fallback failed: %+v", noCover)
	}
	art, err = a.Library.Artwork.Get(ctx, noCover.PosterKey, library.ArtworkPreview)
	checkPluginE2E(t, err)
	if http.DetectContentType(art) != "image/jpeg" {
		t.Fatalf("frame returned an invalid JPEG: %q", http.DetectContentType(art))
	}

	// Verify Welcome bridge surfaces Creator, Platform, SourceURL, Duration, and ContinueWatching Subtitle for kind="video".
	wl := welcomeLibrary{welcomeBridge{app: a}}
	videoCards := wl.ListMedia(welcome.MediaVideo, false)
	if len(videoCards) != 3 {
		t.Fatalf("welcome ListMedia(MediaVideo) = %d, want 3", len(videoCards))
	}
	det, ok := wl.GetDetail(local.ID)
	if !ok || det.Creator != "Fixture creator" || det.Platform != "youtube" ||
		det.SourceURL != "https://www.youtube.com/watch?v=1-abCD2eF34" || det.Duration != time.Second {
		t.Fatalf("welcome GetDetail(video) = %+v, ok=%t", det, ok)
	}
	localFile, _ := get(embedded)
	checkPluginE2E(t, a.LibraryDB.PutWatchProgress(ctx, library.WatchProgress{
		MediaKey: localFile.ID, PositionSec: 0.4, DurationSec: 1.0, LastPlayedAt: time.Now(), UpdatedAt: time.Now(),
	}))
	cont := wl.ContinueWatching()
	var foundVideoContinue bool
	for _, ci := range cont {
		if ci.MediaID == local.ID {
			foundVideoContinue = true
			if ci.Subtitle != "Fixture creator" || ci.PosterKey != local.PosterKey || ci.BackdropKey != local.BackdropKey {
				t.Fatalf("welcome ContinueWatching(video) = %+v", ci)
			}
		}
	}
	if !foundVideoContinue {
		t.Fatalf("expected video item %q in ContinueWatching(), got %+v", local.ID, cont)
	}
}

func TestV2TestTMDBKey(t *testing.T) {
	a := newV2App(t, t.TempDir())

	// Missing key returns error.
	if _, err := a.TestTMDBKey(t.Context(), "", ""); err == nil || !strings.Contains(err.Error(), "TMDB API key required") {
		t.Fatalf("expected TMDB API key required error, got %v", err)
	}

	const savedKey = "saved-tmdb-v3-key"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/3/configuration" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if r.URL.Query().Get("api_key") != savedKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"images":{"secure_base_url":"https://image.tmdb.org/t/p/"}}`)
	}))
	defer srv.Close()

	checkPluginE2E(t, a.Secrets.Set(config.TMDBAPIKeySecret, []byte(savedKey)))
	checkPluginE2E(t, a.Config.Set(config.KeyTmdbMirrorURL, srv.URL+"/3"))

	// Empty rawKey & mirrorURL fall back to saved secret & configured mirror URL.
	res, err := a.TestTMDBKey(t.Context(), "", "")
	if err != nil {
		t.Fatalf("TestTMDBKey fallback failed: %v", err)
	}
	if res.AuthKind != "v3" {
		t.Fatalf("AuthKind = %q, want v3", res.AuthKind)
	}

	// Wrong explicit key returns ErrTMDBUnauthorized.
	if _, err := a.TestTMDBKey(t.Context(), "wrong-key", ""); !errors.Is(err, library.ErrTMDBUnauthorized) {
		t.Fatalf("expected ErrTMDBUnauthorized, got %v", err)
	}
}

func TestV2OfflineLibraryVisibilityAndDownloadsEnrichment(t *testing.T) {
	const filename = "Northern Lights (2024).mp4"
	wave := pluginE2EWave()
	bucket := httptest.NewServer(&v2Bucket{t: t, files: map[string][]byte{
		filename: wave,
	}})
	defer bucket.Close()

	a := newV2App(t, t.TempDir())
	disableV2BuiltinMetadata(t, a)
	ctx := t.Context()
	source := addV2Bucket(t, a, bucket.URL)
	_, err := a.ScanSource(ctx, source.ID)
	checkPluginE2E(t, err)

	matches, err := a.Library.Search(ctx, "Northern Lights", 10)
	checkPluginE2E(t, err)
	if len(matches) != 1 {
		t.Fatalf("expected 1 library match, got %+v", matches)
	}
	item := matches[0].Item
	item.PosterKey = "poster-northern-lights"
	item.BackdropKey = "backdrop-northern-lights"
	checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, item))

	wl := welcomeLibrary{welcomeBridge{app: a}}
	wd := welcomeDownloads{welcomeBridge{app: a}}

	// Before download: IsOffline must be false.
	before := wl.ListMedia(welcome.MediaAll, false)
	if len(before) != 1 || before[0].IsOffline {
		t.Fatalf("expected item not offline before download, got %+v", before)
	}

	// Enqueue and wait for completion.
	rows, err := a.EnqueueDownload(ctx, source.ID, filename)
	checkPluginE2E(t, err)
	if len(rows) == 0 {
		t.Fatal("expected download task rows")
	}
	if !awaitPluginCondition(8*time.Second, func() bool {
		row, err := a.LibraryDB.GetDownload(ctx, rows[0].ID)
		return err == nil && row.State == download.StateCompleted
	}) {
		tasks, _ := a.LibraryDB.ListDownloads(ctx)
		t.Fatalf("download did not complete: %+v", tasks)
	}

	// After completion: ListMedia sets IsOffline == true & OfflineBytes > 0.
	after := wl.ListMedia(welcome.MediaAll, false)
	if len(after) != 1 || !after[0].IsOffline || after[0].OfflineBytes <= 0 {
		t.Fatalf("expected IsOffline=true and OfflineBytes>0 after download, got %+v", after)
	}

	// GetDetail sets IsOffline == true and OfflineTaskID.
	det, ok := wl.GetDetail(item.ID)
	if !ok || !det.IsOffline || det.OfflineTaskID != rows[0].ID {
		t.Fatalf("expected GetDetail IsOffline=true and OfflineTaskID=%q, got ok=%v det=%+v", rows[0].ID, ok, det)
	}

	// welcomeDownloads.ListTasks() enriches Title, Subtitle, MediaID, MediaKind, and artwork keys.
	tasks := wd.ListTasks()
	if len(tasks) != 1 {
		t.Fatalf("expected 1 parent download task, got %+v", tasks)
	}
	got := tasks[0]
	if got.Title != "Northern Lights" || got.Subtitle != "2024" || got.MediaID != item.ID ||
		got.MediaKind != welcome.MediaMovie || got.PosterKey != "poster-northern-lights" ||
		got.BackdropKey != "backdrop-northern-lights" || got.State != welcome.DownloadCompleted {
		t.Fatalf("unexpected enriched download task: %+v", got)
	}

	// Verify downloadRateTracker EWMA speed, ETA derivation, and stale cleanup.
	var tracker downloadRateTracker
	t0 := time.Now()
	_ = tracker.sample(map[string]activeDownloadProgress{
		"dl-live": {done: 1000, total: 11000},
	}, t0)
	snaps := tracker.sample(map[string]activeDownloadProgress{
		"dl-live": {done: 3000, total: 11000},
	}, t0.Add(2*time.Second))
	if snap := snaps["dl-live"]; snap.speed != 1000 || snap.eta != 8*time.Second {
		t.Fatalf("rate tracker snap = %+v, want speed=1000 eta=8s", snap)
	}
	// Stale task IDs are cleaned when no longer active.
	_ = tracker.sample(map[string]activeDownloadProgress{}, t0.Add(3*time.Second))
	tracker.mu.Lock()
	remaining := len(tracker.samples)
	tracker.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected stale samples cleaned, remaining=%d", remaining)
	}
}

func TestV2BuiltinScrapersEnrichLibraryWithoutCredentials(t *testing.T) {
	const appleMovie = `{"wrapperType":"track","kind":"feature-movie","trackId":14,"trackName":"Apple Movie",
		"releaseDate":"2021-01-01","shortDescription":"Apple movie overview","artworkUrl100":"https://images.example/apple/100x100bb.jpg"}`
	const appleSeries = `{"wrapperType":"collection","collectionId":28,"collectionName":"Lantern, Season 1",
		"releaseDate":"2023-01-01","longDescription":"Apple series overview","artworkUrl100":"https://images.example/lantern/100x100.jpg"}`
	const tvmazeSeries = `{"id":25,"name":"Lantern","premiered":"2023-01-01","summary":"<p>TVmaze overview.</p>",
		"image":{"original":"https://images.example/tvmaze.jpg"},"rating":{"average":8.5},"externals":{"imdb":"tt125"}}`
	const bangumiMovie = `{"id":71,"name":"パプリカ","name_cn":"红辣椒","date":"2006-11-25","summary":"Bangumi movie overview",
		"images":{"large":"https://images.example/bangumi.jpg"},"rating":{"score":8.6}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "BeePlayer/0.2 (+https://beeplayer.org)" || r.Header.Get("Authorization") != "" ||
			r.URL.Query().Has("api_key") {
			t.Errorf("unexpected metadata request: %s %s", r.Method, r.URL)
		}
		params := r.URL.Query()
		switch r.URL.Path {
		case "/bangumi/v0/search/subjects":
			var query struct{ Keyword string }
			if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
				t.Errorf("Bangumi search body: %v", err)
			}
			if query.Keyword == "红辣椒" {
				io.WriteString(w, `{"data":[`+bangumiMovie+`]}`)
			} else {
				io.WriteString(w, `{"data":[]}`)
			}
		case "/bangumi/search/subject/Apple Movie", "/bangumi/search/subject/Lantern":
			io.WriteString(w, `{"list":[]}`)
		case "/bangumi/v0/subjects/71":
			io.WriteString(w, bangumiMovie)
		case "/bangumi/v0/subjects/71/characters", "/bangumi/v0/subjects/71/persons":
			io.WriteString(w, `[]`)
		case "/tvmaze/search/shows":
			if params.Get("q") != "Lantern" {
				t.Errorf("TVmaze search query: %v", params)
			}
			io.WriteString(w, `[{"show":`+tvmazeSeries+`}]`)
		case "/tvmaze/shows/25":
			io.WriteString(w, tvmazeSeries)
		case "/tvmaze/shows/25/images":
			io.WriteString(w, `[{"type":"background","main":true,"resolutions":{"original":{"url":"https://images.example/tvmaze-bg.jpg","width":1920,"height":1080}}}]`)
		case "/tvmaze/shows/25/seasons":
			io.WriteString(w, `[
				{"id":251,"number":1,"name":"","premiereDate":"2022-04-01"},
				{"id":252,"number":2,"name":"Lantern Season 2","premiereDate":"2024-05-01"}
			]`)
		case "/tvmaze/shows/25/episodes":
			io.WriteString(w, `[
				{"season":1,"number":1,"name":"TVmaze premiere","image":{"original":"https://images.example/still.jpg"}},
				{"season":2,"number":1,"name":"TVmaze second season","runtime":50}]`)
		case "/itunes/search":
			switch {
			case params.Get("term") == "Apple Movie" && params.Get("country") == "us":
				io.WriteString(w, `{"results":[`+appleMovie+`]}`)
			case params.Get("term") == "Lantern":
				io.WriteString(w, `{"results":[`+appleSeries+`]}`)
			default:
				io.WriteString(w, `{"results":[]}`)
			}
		case "/itunes/lookup":
			switch {
			case params.Get("id") == "14" && params.Get("country") == "cn":
				io.WriteString(w, `{"results":[]}`)
			case params.Get("id") == "14":
				io.WriteString(w, `{"results":[`+appleMovie+`]}`)
			case params.Get("id") == "28" && params.Get("entity") == "":
				io.WriteString(w, `{"results":[`+appleSeries+`]}`)
			case params.Get("id") == "28" && params.Get("entity") == "tvEpisode":
				io.WriteString(w, `{"results":[`+appleSeries+`,{"wrapperType":"track","kind":"tv-episode","trackNumber":1,
					"trackName":"Apple premiere","longDescription":"Apple episode overview","trackTimeMillis":1440000}]}`)
			default:
				t.Errorf("iTunes lookup query: %v", params)
				http.NotFound(w, r)
			}
		default:
			t.Errorf("unexpected metadata route %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	a := newV2App(t, t.TempDir())
	ctx := t.Context()
	checkPluginE2E(t, a.Config.Set(config.KeyAppLanguage, "zh-CN"))
	checkPluginE2E(t, a.ensureMediaPlatform())
	wantNames := []string{"Douban", "Bangumi", "TVmaze", "Apple TV", "哔哩哔哩番剧刮削器"}
	if a.HasTMDB() || !a.HasScrapers() || !slices.Equal(a.ActiveScraperNames(), wantNames) ||
		!(welcomeLibrary{welcomeBridge{app: a}}).ScraperStatus().HasMovieSeriesScraper {
		t.Fatalf("default zero-key scraper status: %v", a.ActiveScraperNames())
	}
	for index, key := range []config.Key{config.KeyScraperDoubanEnabled, config.KeyScraperBangumiEnabled, config.KeyScraperTVmazeEnabled, config.KeyScraperITunesEnabled} {
		checkPluginE2E(t, a.Config.Set(key, false))
		want := slices.Delete(slices.Clone(wantNames), index, index+1)
		if got := a.ActiveScraperNames(); !slices.Equal(got, want) {
			t.Fatalf("active providers after disabling %s: %v, want %v", key, got, want)
		}
		checkPluginE2E(t, a.Config.Set(key, true))
		if got := a.ActiveScraperNames(); !slices.Equal(got, wantNames) {
			t.Fatalf("active providers after enabling %s: %v", key, got)
		}
	}
	// Keep the fixture scan offline once the default lineup has been checked.
	checkPluginE2E(t, a.Plugins.Uninstall("io.beeplayer.scraper.bilibili-pgc"))
	tvmaze, err := library.NewTVmaze(library.TVmazeOptions{BaseURL: server.URL + "/tvmaze"})
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.Config.Set(config.KeyScraperDoubanEnabled, false))
	itunes, err := library.NewITunes(library.ITunesOptions{BaseURL: server.URL + "/itunes"})
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.Library.Scrapers.ReplaceProvider(tvmaze))
	checkPluginE2E(t, a.Library.Scrapers.ReplaceProvider(itunes))
	checkPluginE2E(t, a.Config.Set(config.KeyBangumiMirrorURL, server.URL+"/bangumi"))

	dir := t.TempDir()
	const paprikaFile = "红辣椒 (2006).mp4"
	const appleFile = "Apple Movie (2021).mp4"
	const firstEpisode = "Lantern (2023)/Season 01/Lantern S01E01.mp4"
	const secondEpisode = "Lantern (2023)/Season 02/Lantern S02E01.mp4"
	for _, name := range []string{paprikaFile, appleFile, firstEpisode, secondEpisode} {
		filename := filepath.Join(dir, filepath.FromSlash(name))
		checkPluginE2E(t, os.MkdirAll(filepath.Dir(filename), 0700))
		checkPluginE2E(t, os.WriteFile(filename, pluginE2EWave(), 0600))
	}
	source, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourceLocal, Name: "Offline Metadata", LocalPath: dir})
	checkPluginE2E(t, err)
	_, err = a.ScanSource(ctx, source.ID)
	checkPluginE2E(t, err)

	itemFor := func(path string) library.MediaItem {
		t.Helper()
		file, err := a.LibraryDB.FindMediaFile(ctx, source.ID, path)
		checkPluginE2E(t, err)
		item, err := a.LibraryDB.GetMediaItem(ctx, file.ItemID)
		checkPluginE2E(t, err)
		if item.ScrapePending() {
			t.Fatalf("metadata still pending for %s: %+v", path, item)
		}
		return item
	}

	bangumi := itemFor(paprikaFile)
	if bangumi.Title != "红辣椒" || bangumi.OriginalTitle != "パプリカ" || bangumi.Overview != "Bangumi movie overview" ||
		bangumi.PosterKey != "https://images.example/bangumi.jpg" || bangumi.Rating != 8.6 {
		t.Fatalf("Bangumi did not enrich the movie: %+v", bangumi)
	}
	apple := itemFor(appleFile)
	if apple.Overview != "Apple movie overview" || apple.PosterKey != "https://images.example/apple/1200x1200bb.jpg" {
		t.Fatalf("Apple TV did not enrich the movie: %+v", apple)
	}
	series := itemFor(firstEpisode)
	if series.Kind != "series" || series.Overview != "TVmaze overview." ||
		series.PosterKey != "https://images.example/tvmaze.jpg" || series.BackdropKey != "https://images.example/tvmaze-bg.jpg" {
		t.Fatalf("TVmaze did not enrich the series: %+v", series)
	}
	if series.Rating != 0 || len(library.DecodeMediaMetadata(series.MetadataJSON).Ratings) != 0 {
		t.Fatalf("series retained a TVmaze rating: %+v", series)
	}
	episodes, err := a.LibraryDB.ListEpisodes(ctx, series.ID)
	checkPluginE2E(t, err)
	if len(episodes) != 2 || episodes[0].Title != "TVmaze premiere" || episodes[0].Overview != "Apple episode overview" ||
		episodes[0].RuntimeSec != 1440 || episodes[0].StillKey != "https://images.example/still.jpg" ||
		episodes[1].Title != "TVmaze second season" || episodes[1].RuntimeSec != 3000 || episodes[1].Overview != "" {
		t.Fatalf("metadata did not merge by episode and season: %+v", episodes)
	}

	search := func(wantFirst string) {
		t.Helper()
		results, err := a.SearchRematchCandidates(ctx, series.ID, "")
		checkPluginE2E(t, err)
		if len(results) != 2 || results[0].ProviderID != wantFirst || results[0].Score != results[1].Score {
			t.Fatalf("rematch order: %+v", results)
		}
	}
	search(library.TVmazeID)
	checkPluginE2E(t, a.Config.Set(config.KeyScraperPriority, " itunes , tvmaze "))
	if got := a.ActiveScraperNames(); !slices.Equal(got, []string{"Apple TV", "TVmaze", "Bangumi"}) {
		t.Fatalf("active providers after priority change: %v", got)
	}
	search(library.ITunesID)
}

func TestV2SourceScanStaysOnlineWhenMetadataScraperTimesOut(t *testing.T) {
	release := make(chan struct{})
	slowBangumi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		close(release)
		slowBangumi.Close()
	}()

	a := newV2App(t, t.TempDir())
	ctx := t.Context()
	disableV2BuiltinMetadata(t, a)
	checkPluginE2E(t, a.Config.Set(config.KeyLibraryAutoScan, false))
	checkPluginE2E(t, a.ensureMediaPlatform())
	bangumi, err := library.NewBangumi(library.BangumiOptions{
		BaseURL: slowBangumi.URL,
		Client:  &http.Client{Timeout: 50 * time.Millisecond},
	})
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.Library.Scrapers.ReplaceProvider(bangumi))

	dir := t.TempDir()
	const moviePath = "红辣椒 (2006)/红辣椒 (2006).mp4"
	fullPath := filepath.Join(dir, filepath.FromSlash(moviePath))
	checkPluginE2E(t, os.MkdirAll(filepath.Dir(fullPath), 0700))
	checkPluginE2E(t, os.WriteFile(fullPath, pluginE2EWave(), 0600))

	source, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourceLocal, Name: "Torrent", LocalPath: dir})
	checkPluginE2E(t, err)
	_, err = a.ScanSource(ctx, source.ID)
	if err != nil {
		t.Fatalf("ScanSource failed on metadata timeout: %v", err)
	}

	ws := welcomeSources{welcomeBridge{app: a}}
	srcs := ws.ListSources()
	if len(srcs) != 1 || srcs[0].Status != welcome.SourceOnline || srcs[0].LastError != "" || srcs[0].LastScanAt.IsZero() {
		t.Fatalf("expected source to stay online without error after metadata timeout, got %+v", srcs)
	}
	file, err := a.LibraryDB.FindMediaFile(ctx, source.ID, moviePath)
	checkPluginE2E(t, err)
	item, err := a.LibraryDB.GetMediaItem(ctx, file.ItemID)
	checkPluginE2E(t, err)
	if !item.ScrapePending() {
		t.Fatalf("expected item to remain scrape-pending after Bangumi timeout: %+v", item)
	}
	if err := a.ScrapePendingAll(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected explicit ScrapePendingAll to report timeout, got %v", err)
	}
}

func TestV2WelcomeContinueWatchingEpisodeSeasonAndDedup(t *testing.T) {
	a := newV2App(t, t.TempDir())
	ctx := t.Context()
	disableV2BuiltinMetadata(t, a)
	checkPluginE2E(t, a.Config.Set(config.KeyLibraryAutoScan, false))
	checkPluginE2E(t, a.ensureMediaPlatform())

	dir := t.TempDir()
	ep1Path := "Cyberpunk Edgerunners/Season 1/Cyberpunk.Edgerunners.S01E01.mp4"
	ep2Path := "Cyberpunk Edgerunners/Season 1/Cyberpunk.Edgerunners.S01E02.mp4"
	for _, rel := range []string{ep1Path, ep2Path} {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		checkPluginE2E(t, os.MkdirAll(filepath.Dir(full), 0700))
		checkPluginE2E(t, os.WriteFile(full, pluginE2EWave(), 0600))
	}

	source, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourceLocal, Name: "Anime", LocalPath: dir})
	checkPluginE2E(t, err)
	_, err = a.ScanSource(ctx, source.ID)
	checkPluginE2E(t, err)

	f1, err := a.LibraryDB.FindMediaFile(ctx, source.ID, ep1Path)
	checkPluginE2E(t, err)
	f2, err := a.LibraryDB.FindMediaFile(ctx, source.ID, ep2Path)
	checkPluginE2E(t, err)

	now := time.Now()
	// Mark S01E01 watched -> NextUp resolves S01E02 with SeasonNum=1, EpisodeNum=2.
	checkPluginE2E(t, a.LibraryDB.PutWatchProgress(ctx, library.WatchProgress{
		MediaKey: f1.ID, PositionSec: 1200, DurationSec: 1200, Watched: true, LastPlayedAt: now.Add(-10 * time.Minute), UpdatedAt: now,
	}))

	wl := welcomeLibrary{welcomeBridge{app: a}}
	nextItems := wl.ContinueWatching()
	if len(nextItems) != 1 {
		t.Fatalf("ContinueWatching(NextUp only) = %d items, want 1: %+v", len(nextItems), nextItems)
	}
	if !nextItems[0].IsNextUp || nextItems[0].SeasonNum != 1 || nextItems[0].EpisodeNum != 2 || nextItems[0].EpisodeCode != "S01E02" {
		t.Fatalf("ContinueWatching(NextUp) = %+v, want IsNextUp=true S01E02", nextItems[0])
	}

	// Start watching S01E02 -> ContinueWatching must return S01E02 ONCE (deduplicated against NextUp), with SeasonNum=1, EpisodeNum=2.
	checkPluginE2E(t, a.LibraryDB.PutWatchProgress(ctx, library.WatchProgress{
		MediaKey: f2.ID, PositionSec: 300, DurationSec: 1400, Watched: false, LastPlayedAt: now, UpdatedAt: now,
	}))
	inProgItems := wl.ContinueWatching()
	if len(inProgItems) != 1 {
		t.Fatalf("ContinueWatching(in-progress + NextUp overlap) = %d items, want 1 (no duplicate): %+v", len(inProgItems), inProgItems)
	}
	if inProgItems[0].IsNextUp || inProgItems[0].SeasonNum != 1 || inProgItems[0].EpisodeNum != 2 || inProgItems[0].EpisodeCode != "S01E02" {
		t.Fatalf("ContinueWatching(in-progress) = %+v, want IsNextUp=false S01E02", inProgItems[0])
	}
}

func TestV2WelcomeHistoryScrapedMetadataAndLegacyContinue(t *testing.T) {
	a := newV2App(t, t.TempDir())
	ctx := t.Context()
	disableV2BuiltinMetadata(t, a)
	checkPluginE2E(t, a.Config.Set(config.KeyLibraryAutoScan, false))
	checkPluginE2E(t, a.ensureMediaPlatform())

	dir := t.TempDir()
	epRel := "Cyberpunk.Edgerunners.S02/Cyberpunk.Edgerunners.S02E01.1080p.mp4"
	fullPath := filepath.Join(dir, filepath.FromSlash(epRel))
	checkPluginE2E(t, os.MkdirAll(filepath.Dir(fullPath), 0700))
	checkPluginE2E(t, os.WriteFile(fullPath, pluginE2EWave(), 0600))

	source, err := a.AddVFSSource(ctx, welcome.SourceConfig{Kind: welcome.SourceLocal, Name: "Anime", LocalPath: dir})
	checkPluginE2E(t, err)
	_, err = a.ScanSource(ctx, source.ID)
	checkPluginE2E(t, err)

	f, err := a.LibraryDB.FindMediaFile(ctx, source.ID, epRel)
	checkPluginE2E(t, err)
	ep, err := a.LibraryDB.GetEpisode(ctx, f.EpisodeID)
	checkPluginE2E(t, err)
	item, err := a.LibraryDB.GetMediaItem(ctx, ep.SeriesID)
	checkPluginE2E(t, err)

	// Simulate scraped metadata on series & episode.
	item.Title = "赛博浪客"
	item.PosterKey = "poster-edgerunners"
	item.BackdropKey = "backdrop-edgerunners"
	checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, item))
	ep.Title = "新的开始"
	ep.StillKey = "still-s02e01"
	checkPluginE2E(t, a.LibraryDB.PutEpisode(ctx, ep))

	wl := welcomeLibrary{welcomeBridge{app: a}}

	// All playback locators for this episode resolve to the same metadata.
	fileURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(fullPath)}).String()
	indexedURL := filePlayURL(f)
	sourceURL := sourcePlayURL(source.ID, epRel)
	resolved := wl.ResolveHistoryMetadata([]string{fullPath, fileURL, indexedURL, sourceURL, "/nonexistent/other.mkv"})
	for _, key := range []string{fullPath, fileURL, indexedURL, sourceURL} {
		meta, ok := resolved[key]
		if !ok {
			t.Fatalf("ResolveHistoryMetadata(%q) missing, got %+v", key, resolved)
		}
		if meta.MediaID != item.ID || meta.EpisodeID != ep.ID || meta.Title != "赛博浪客" || meta.Subtitle != "新的开始" ||
			meta.SeasonNum != 2 || meta.EpisodeNum != 1 || meta.EpisodeCode != "S02E01" ||
			meta.PosterKey != "poster-edgerunners" || meta.BackdropKey != "backdrop-edgerunners" ||
			meta.PlayURL != indexedURL {
			t.Fatalf("ResolveHistoryMetadata(%q) = %+v, want scraped Cyberpunk metadata", key, meta)
		}
	}
	if _, ok := resolved["/nonexistent/other.mkv"]; ok {
		t.Fatalf("unexpected metadata for unindexed path: %+v", resolved["/nonexistent/other.mkv"])
	}

	// 2. Legacy path-keyed watch_progress row + HistoryStore entry resolves to scraped metadata.
	now := time.Now()
	checkPluginE2E(t, a.History.Add(model.HistoryEntry{
		URL:      fullPath,
		Name:     filepath.Base(fullPath),
		Progress: 5 * time.Minute,
		Duration: 29 * time.Minute,
		Date:     now,
	}))
	checkPluginE2E(t, a.LibraryDB.PutWatchProgress(ctx, library.WatchProgress{
		MediaKey:     library.LegacyMediaKey(fullPath),
		PositionSec:  300,
		DurationSec:  1740,
		Watched:      false,
		LastPlayedAt: now,
		UpdatedAt:    now,
	}))
	cont := wl.ContinueWatching()
	if len(cont) != 1 {
		t.Fatalf("ContinueWatching(legacy path key) = %d items, want 1: %+v", len(cont), cont)
	}
	got := cont[0]
	if got.MediaID != item.ID || got.Title != "赛博浪客" || got.Subtitle != "新的开始" ||
		got.SeasonNum != 2 || got.EpisodeNum != 1 || got.BackdropKey != "backdrop-edgerunners" || got.LocalPath == "" {
		t.Fatalf("ContinueWatching(legacy path key) = %+v, want scraped metadata + LocalPath", got)
	}
}

func TestV2WelcomeContinueWatchingKeepsOnlyLatestEpisodePerSeries(t *testing.T) {
	a := newV2App(t, t.TempDir())
	ctx := t.Context()
	disableV2BuiltinMetadata(t, a)
	checkPluginE2E(t, a.Config.Set(config.KeyLibraryAutoScan, false))
	checkPluginE2E(t, a.ensureMediaPlatform())

	db := a.LibraryDB
	source := library.Source{ID: "src-local", Kind: "local", Name: "Anime"}
	conan := library.MediaItem{ID: "series-conan", Kind: "series", Title: "名侦探柯南"}
	movie := library.MediaItem{ID: "movie-hp", Kind: "movie", Title: "Harry Potter"}
	checkPluginE2E(t, db.PutSource(ctx, source))
	checkPluginE2E(t, db.PutMediaItem(ctx, conan))
	checkPluginE2E(t, db.PutMediaItem(ctx, movie))
	movieFile := library.MediaFile{ID: "file-hp", SourceID: source.ID, ItemID: movie.ID, Path: "hp.mp4"}
	checkPluginE2E(t, db.PutMediaFile(ctx, movieFile))

	now := time.Now().UTC().Truncate(time.Microsecond)
	checkPluginE2E(t, db.PutWatchProgress(ctx, library.WatchProgress{
		MediaKey: movieFile.ID, PositionSec: 400, DurationSec: 7200, LastPlayedAt: now.Add(-4 * time.Hour), UpdatedAt: now,
	}))

	// Create 55 unfinished Conan episodes so we also verify >50 episodes of one
	// series never crowd out other media items before deduplication.
	for epNum := 912; epNum <= 966; epNum++ {
		ep := library.Episode{ID: fmt.Sprintf("ep-conan-%d", epNum), SeriesID: conan.ID, SeasonNum: 1, EpisodeNum: epNum}
		file := library.MediaFile{ID: fmt.Sprintf("file-conan-%d", epNum), SourceID: source.ID, ItemID: conan.ID, EpisodeID: ep.ID, Path: fmt.Sprintf("Conan/S01E%d.mp4", epNum)}
		checkPluginE2E(t, db.PutEpisode(ctx, ep))
		checkPluginE2E(t, db.PutMediaFile(ctx, file))
		playedAt := now.Add(-time.Duration(966-epNum+1) * time.Minute)
		checkPluginE2E(t, db.PutWatchProgress(ctx, library.WatchProgress{
			MediaKey: file.ID, PositionSec: 1200, DurationSec: 1440, LastPlayedAt: playedAt, UpdatedAt: now,
		}))
	}

	wl := welcomeLibrary{welcomeBridge{app: a}}
	cont := wl.ContinueWatching()
	if len(cont) != 2 {
		t.Fatalf("ContinueWatching() = %d items, want 2 (1 Conan + 1 Movie): %+v", len(cont), cont)
	}
	if cont[0].MediaID != conan.ID || cont[0].EpisodeNum != 966 || cont[0].IsNextUp {
		t.Fatalf("cont[0] = %+v, want Conan S01E966 in-progress", cont[0])
	}
	if cont[1].MediaID != movie.ID {
		t.Fatalf("cont[1] = %+v, want Harry Potter movie", cont[1])
	}

	// Re-watching an earlier episode (E960) more recently makes E960 the single Conan card.
	checkPluginE2E(t, db.PutWatchProgress(ctx, library.WatchProgress{
		MediaKey: "file-conan-960", PositionSec: 600, DurationSec: 1440, LastPlayedAt: now, UpdatedAt: now,
	}))
	cont = wl.ContinueWatching()
	if len(cont) != 2 || cont[0].MediaID != conan.ID || cont[0].EpisodeNum != 960 {
		t.Fatalf("ContinueWatching(after rewatching E960) = %+v, want Conan E960 then movie", cont)
	}

	// Finishing E966 AFTER E960 was paused promotes NextUp E967 (replacing older unfinished episodes).
	ep967 := library.Episode{ID: "ep-conan-967", SeriesID: conan.ID, SeasonNum: 1, EpisodeNum: 967}
	file967 := library.MediaFile{ID: "file-conan-967", SourceID: source.ID, ItemID: conan.ID, EpisodeID: ep967.ID, Path: "Conan/S01E967.mp4"}
	checkPluginE2E(t, db.PutEpisode(ctx, ep967))
	checkPluginE2E(t, db.PutMediaFile(ctx, file967))
	checkPluginE2E(t, db.PutWatchProgress(ctx, library.WatchProgress{
		MediaKey: "file-conan-966", PositionSec: 1440, DurationSec: 1440, Watched: true, LastPlayedAt: now.Add(time.Minute), UpdatedAt: now.Add(time.Minute),
	}))
	cont = wl.ContinueWatching()
	if len(cont) != 2 || cont[0].MediaID != conan.ID || cont[0].EpisodeNum != 967 || !cont[0].IsNextUp {
		t.Fatalf("ContinueWatching(after finishing E966) = %+v, want Conan NextUp E967 then movie", cont)
	}
}
