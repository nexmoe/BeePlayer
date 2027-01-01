package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"github.com/nexmoe/BeePlayer/internal/library"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
	"github.com/nexmoe/BeePlayer/internal/ui/settings"
	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Each in-memory CloudKit account also has a shared Keychain. Each application
// keeps its own local SecretsStore, including its copy of the master key.
var testSyncKeychains sync.Map

type memorySyncKeychain struct{ store *config.SecretsStore }

func (k memorySyncKeychain) Get(ctx context.Context, account string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return k.store.Get(account)
}

func (k memorySyncKeychain) Set(ctx context.Context, account string, value []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return k.store.Set(account, value)
}

func (k memorySyncKeychain) Delete(ctx context.Context, account string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return k.store.Delete(account)
}

func newSyncV2App(t *testing.T, b syncv2.CloudKitBackend) *Application {
	t.Helper()
	shared, loaded := testSyncKeychains.LoadOrStore(b, memorySyncKeychain{config.NewMemorySecretsStore()})
	if !loaded {
		t.Cleanup(func() { testSyncKeychains.Delete(b) })
	}
	a := newV2App(t, t.TempDir())
	a.syncFactory = func() syncv2.SyncTransport { return syncv2.NewCloudKitTransport(b) }
	checkPluginE2E(t, a.Config.Set(config.KeySyncV2Transport, "icloud"))
	checkPluginE2E(t, a.Config.Set(config.KeyLibraryAutoScan, false))
	checkPluginE2E(t, a.ensureMediaPlatform())
	a.SyncV2.keychain = shared.(memorySyncKeychain)
	checkPluginE2E(t, a.Config.Set(config.KeyCloudSyncEnabled, true))
	return a
}

func syncEventually(t *testing.T, f func() bool) {
	t.Helper()
	end := time.Now().Add(10 * time.Second)
	for !f() {
		if time.Now().After(end) {
			t.Fatal("timed out waiting for sync")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func seedPlayback(t *testing.T, a *Application) (string, string) {
	t.Helper()
	ctx := t.Context()
	card := vfs.CatalogCard{ID: "film", MediaKind: "series", PluginMetadata: vfs.PluginMetadata{Title: "Night Train", ArtworkURL: "https://example.test/poster.jpg"}}
	rec := library.CatalogRecord{SourceID: "online", Card: card}
	episode := vfs.CatalogEpisode{Path: "train/s01e02", Name: "Chapter two", Season: 1, Episode: 2, Sources: []string{"https://ephemeral.invalid/stream?token=private"}}
	id, key := library.CatalogItemID(rec.SourceID, card.ID), library.MediaFileID(rec.SourceID, episode.Path)
	checkPluginE2E(t, a.LibraryDB.PutCatalogProgress(ctx, library.CatalogPlayback{Record: rec, Episode: episode}, library.WatchProgress{
		MediaKey: key, PositionSec: 2530, DurationSec: 3600, LastPlayedAt: time.Now()}))
	checkPluginE2E(t, a.SyncV2.remember(ctx, key, watchLanguages{"ja", "zh-Hans"}))
	_, err := a.LibraryDB.ToggleCatalogFavorite(ctx, rec)
	checkPluginE2E(t, err)
	return id, key
}

func assertPlayback(t *testing.T, a *Application, id, key string) {
	t.Helper()
	ctx := t.Context()
	catalog, err := a.LibraryDB.PersonalCatalog(ctx)
	checkPluginE2E(t, err)
	watch, err := a.LibraryDB.GetWatchProgress(ctx, key)
	checkPluginE2E(t, err)
	fav, err := a.LibraryDB.ListFavorites(ctx)
	checkPluginE2E(t, err)
	if !slices.Contains(fav, id) || watch.PositionSec != 2530 || catalog.Items[id].Card.Title != "Night Train" || catalog.Plays[key].Episode.Episode != 2 || a.SyncV2.languages(ctx, key) != (watchLanguages{"ja", "zh-Hans"}) {
		t.Fatalf("playback mismatch %+v %v %+v", watch, fav, catalog)
	}
}

func seedSettings(t *testing.T, a *Application) {
	t.Helper()
	checkPluginE2E(t, a.Keybinds.Save("Editing", keybind.ParseInputConf("Alt+x cycle pause")))
	for k, v := range map[config.Key]any{
		config.KeyCurrentInputConfigName: "Editing", config.KeyAudioLanguage: "jpn", config.KeySubLang: "en",
		config.KeyMCPServerEnabled: false, config.KeyMCPServerPort: 12346, config.KeyPluginDeveloperMode: true,
		config.KeyDownloadDir: filepath.Join(a.dataDir, "never-sync"), config.KeyReviewLUTDirs: []string{"/private/looks"},
	} {
		checkPluginE2E(t, a.Config.Set(k, v))
	}
	for _, kind := range []config.FilterKind{config.VideoFilters, config.AudioFilters} {
		checkPluginE2E(t, a.Filters.Set(kind, []model.SavedFilter{{Name: "Grade", FilterString: "eq=1"}}))
	}
}

func assertSettings(t *testing.T, a *Application) {
	t.Helper()
	bindings, err := a.Keybinds.Load("Editing")
	checkPluginE2E(t, err)
	if len(bindings) != 1 || bindings[0].RawAction != "cycle pause" || a.Config.String(config.KeyCurrentInputConfigName) != "Editing" || a.Config.String(config.KeyAudioLanguage) != "jpn" {
		t.Fatal("portable settings or bindings missing")
	}
	for _, kind := range []config.FilterKind{config.VideoFilters, config.AudioFilters} {
		filters, err := a.Filters.List(kind)
		if err != nil || len(filters) != 1 || filters[0].Name != "Grade" {
			t.Fatalf("filters %v: %v", filters, err)
		}
	}
	if a.Config.Bool(config.KeyPluginDeveloperMode) || a.Config.Int(config.KeyMCPServerPort) == 12346 || strings.Contains(a.Config.String(config.KeyDownloadDir), "never-sync") || len(a.Config.ReviewLUTDirs()) > 0 {
		t.Fatal("local-only setting crossed devices")
	}
}

func TestSyncV2PlaybackSettingsAndEcho(t *testing.T) {
	backend := syncv2.NewMemoryCloudKitBackend()
	a, b := newSyncV2App(t, backend), newSyncV2App(t, backend)
	ctx := t.Context()
	id, key := seedPlayback(t, a)
	seedSettings(t, a)
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	assertPlayback(t, b, id, key)
	assertSettings(t, b)
	for _, k := range []config.Key{config.KeyPluginDeveloperMode, config.KeyMCPServerEnabled, config.KeyMCPServerPort, config.KeyDownloadDir} {
		before := b.Config.Get(k)
		checkPluginE2E(t, b.SyncV2.ApplyOps(ctx, []syncv2.SyncOp{{Domain: syncv2.DomainSettings, Kind: "preference", EntityKey: string(k), Payload: json.RawMessage("true"), HLC: b.SyncV2.clock.Now()}}))
		if b.Config.Get(k) != before {
			t.Fatalf("accepted %s", k)
		}
	}
	records, err := backend.ListRecords(ctx, syncv2.RecordBatch)
	checkPluginE2E(t, err)
	keys := syncTestKeys(t, a)
	for _, record := range records {
		var batch syncv2.DeltaBatch
		checkPluginE2E(t, json.Unmarshal(record.Data, &batch))
		raw, err := syncv2.OpenEnvelope(&keys, batch.Envelope)
		checkPluginE2E(t, err)
		for _, bad := range []string{"ephemeral.invalid", "never-sync", "pluginDeveloperMode", "mcpServer", "/private/looks"} {
			if bytes.Contains(raw, []byte(bad)) {
				t.Fatalf("forbidden value %q in %s", bad, batch.Domain)
			}
		}
	}
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	again, err := backend.ListRecords(ctx, syncv2.RecordBatch)
	checkPluginE2E(t, err)
	if len(again) != len(records) {
		t.Fatal("import caused an echo batch")
	}
	checkPluginE2E(t, b.LibraryDB.SetFavorite(ctx, id, false))
	b.SyncV2.favoriteChanged(ctx)
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	fav, err := a.LibraryDB.ListFavorites(ctx)
	if err != nil || slices.Contains(fav, id) {
		t.Fatalf("favorite tombstone did not converge: %v %v", fav, err)
	}
}

func syncTestKeys(t *testing.T, a *Application) syncv2.KeySet {
	t.Helper()
	key, err := a.Secrets.Get(masterKeyRef)
	checkPluginE2E(t, err)
	defer clear(key)
	salt, err := base64.StdEncoding.DecodeString(a.Config.String(config.KeySyncV2VaultSalt))
	checkPluginE2E(t, err)
	keys, err := syncv2.DeriveSubkeys(key, salt)
	checkPluginE2E(t, err)
	return keys
}

func seedSyncLibrary(t *testing.T, a *Application, movies, episodes int) {
	t.Helper()
	ctx := t.Context()
	for _, s := range []library.Source{{ID: "nas", Kind: "smb", Name: "Films", Endpoint: "nas.example.invalid", ConfigJSON: `{"share":"movies"}`}, {ID: "disk", Kind: "local", Name: "Local", Endpoint: "/private/movies"}, {ID: "server", Kind: "emby", Name: "Emby", Endpoint: "https://server.invalid"}} {
		checkPluginE2E(t, a.LibraryDB.PutSource(ctx, s))
		if s.ID != "nas" {
			checkPluginE2E(t, a.LibraryDB.PutMediaItem(ctx, library.MediaItem{ID: s.ID, Title: s.Name, Kind: "movie"}))
			checkPluginE2E(t, a.LibraryDB.PutMediaFile(ctx, library.MediaFile{ID: s.ID + "-file", SourceID: s.ID, Path: "video.mkv", ItemID: s.ID}))
		}
	}
	idx := library.LibrarySourceIndex{SourceID: "nas", SourceKind: "smb"}
	for i := range movies {
		id := fmt.Sprintf("film-%04d", i)
		title := "Film " + id
		if i == 0 {
			title = "Orchid Nebula"
		}
		idx.Items = append(idx.Items, library.LibraryIndexItem{ID: id, Kind: "movie", Title: title, ScrapeLocked: i == 0, Year: 2024, PosterKey: "poster:" + id, Overview: "Scraped movie metadata", MetadataJSON: `{"genre":"drama"}`})
		idx.Files = append(idx.Files, library.LibraryIndexFile{ID: id + "-file", ItemID: id, Path: id + ".mkv", CodecSummaryJSON: `{"video":"hevc"}`})
	}
	for i := range episodes {
		series := fmt.Sprintf("series-%03d", i/50)
		if i%50 == 0 {
			idx.Items = append(idx.Items, library.LibraryIndexItem{ID: series, Kind: "series", Title: "Serial " + series})
		}
		id := fmt.Sprintf("episode-%05d", i)
		idx.Episodes = append(idx.Episodes, library.LibraryIndexEpisode{ID: id, SeriesID: series, SeasonNum: 1, EpisodeNum: i%50 + 1, Title: "Part " + id, StillKey: "art:" + id})
		idx.Files = append(idx.Files, library.LibraryIndexFile{ID: id + "-file", EpisodeID: id, Path: series + "/" + id + ".mkv", DurationSec: 2700})
	}
	checkPluginE2E(t, a.LibraryDB.ImportLibraryIndexCheckpoint(ctx, idx))
}

func assertSyncLibrary(t *testing.T, a *Application, movies, episodes int) {
	t.Helper()
	ctx := t.Context()
	idx, err := a.LibraryDB.ExportLibraryIndexCheckpoint(ctx, "nas")
	checkPluginE2E(t, err)
	if len(idx.Files) != movies+episodes || len(idx.Episodes) != episodes || len(idx.Items) != movies+(episodes+49)/50 {
		t.Fatalf("index counts %d %d %d", len(idx.Files), len(idx.Episodes), len(idx.Items))
	}
	rows, err := a.Library.Search(ctx, "Orchid", 10)
	checkPluginE2E(t, err)
	if len(rows) != 1 {
		t.Fatalf("FTS result %+v", rows)
	}
	items, err := a.LibraryDB.ListMediaItems(ctx)
	checkPluginE2E(t, err)
	if len(items) != len(idx.Items) {
		t.Fatal("unexpected media rows")
	}
	for _, row := range items {
		if row.ScrapePending() || row.ID == "film-0000" && !row.ScrapeLocked {
			t.Fatalf("scrape state %+v", row)
		}
	}
	if _, err = a.LibraryDB.GetSource(ctx, "disk"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("local source escaped")
	}
	if server, err := a.LibraryDB.GetSource(ctx, "server"); err != nil || server.Kind != "emby" {
		t.Fatalf("server config missing: %v", err)
	}
	if files, err := a.LibraryDB.ListMediaFiles(ctx, "server"); err != nil || len(files) > 0 {
		t.Fatal("media server index escaped")
	}
}

func TestSyncV2LibraryCheckpoint(t *testing.T) {
	backend := syncv2.NewMemoryCloudKitBackend()
	a, b := newSyncV2App(t, backend), newSyncV2App(t, backend)
	ctx := t.Context()
	seedSyncLibrary(t, a, 1000, 5000)
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	record, err := backend.FetchRecord(ctx, "ckpt-library:nas")
	checkPluginE2E(t, err)
	if len(record.Asset) > 4<<20 || !bytes.Contains(record.Asset, []byte(`"comp":"zlib"`)) {
		t.Fatalf("invalid compressed checkpoint %d", len(record.Asset))
	}
	if _, err = backend.FetchRecord(ctx, "ckpt-library:server"); !errors.Is(err, syncv2.ErrRecordNotFound) {
		t.Fatal("server checkpoint")
	}
	start := time.Now()
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	t.Logf("cold sync %v, CKAsset %d bytes", time.Since(start), len(record.Asset))
	assertSyncLibrary(t, b, 1000, 5000)
	idx, err := a.LibraryDB.ExportLibraryIndexCheckpoint(ctx, "nas")
	checkPluginE2E(t, err)
	idx.Items[0].Title = "Automatic overwrite"
	idx.Items[0].ScrapeLocked = false
	checkPluginE2E(t, b.LibraryDB.ImportLibraryIndexCheckpoint(ctx, idx))
	item, err := b.LibraryDB.GetMediaItem(ctx, "film-0000")
	if err != nil || !item.ScrapeLocked || item.Title != "Orchid Nebula" {
		t.Fatalf("lost manual match %+v %v", item, err)
	}
}

func enableSecrets(t *testing.T, a *Application, key string) {
	t.Helper()
	checkPluginE2E(t, a.Config.Set(config.KeySyncV2DomainSecrets, true))
	checkPluginE2E(t, a.SyncV2.SetRecoveryKey(t.Context(), key))
	if !a.SyncV2.HasEncryptionKey() {
		t.Fatal("key not stored")
	}
}

func seedSecrets(t *testing.T, a *Application) {
	t.Helper()
	ctx := t.Context()
	row, err := a.LibraryDB.GetSource(ctx, "nas")
	checkPluginE2E(t, err)
	row.SecretRef = "vfs.source.nas.credential"
	checkPluginE2E(t, a.Secrets.Set(row.SecretRef, []byte(`{"Password":"private-sync-secret"}`)))
	checkPluginE2E(t, a.LibraryDB.PutSource(ctx, row))
	for _, ref := range serviceSecrets {
		checkPluginE2E(t, a.Secrets.Set(ref, []byte("private-sync-secret")))
	}
	svc, err := a.EnsureAgent()
	checkPluginE2E(t, err)
	checkPluginE2E(t, svc.SaveProvider(ctx, harness.ProviderConfig{ID: "sync-ai", Kind: harness.ProviderBYOK, PresetID: "openai-chat", BaseURL: "https://provider.invalid/v1", ModelID: "model"}, "private-sync-secret"))
}

func assertSecrets(t *testing.T, a *Application) {
	t.Helper()
	row, err := a.LibraryDB.GetSource(t.Context(), "nas")
	checkPluginE2E(t, err)
	for _, ref := range append(slices.Clone(serviceSecrets), row.SecretRef) {
		value, err := a.Secrets.Get(ref)
		if err != nil || !bytes.Contains(value, []byte("private-sync-secret")) {
			t.Fatalf("missing %s: %v", ref, err)
		}
	}
	svc, err := a.EnsureAgent()
	checkPluginE2E(t, err)
	providers, err := svc.ListProviders(t.Context())
	checkPluginE2E(t, err)
	if len(providers) != 1 || providers[0].ID != "sync-ai" {
		t.Fatalf("BYOK provider not restored: %v", providers)
	}
	value, err := a.Secrets.Get("agent." + providers[0].SecretRef)
	if err != nil || string(value) != "private-sync-secret" {
		t.Fatal("BYOK credential missing")
	}
	paths, _ := filepath.Glob(filepath.Join(a.dataDir, "library.sqlite*"))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		checkPluginE2E(t, err)
		if bytes.Contains(data, []byte("private-sync-secret")) || bytes.Contains(data, []byte("cHJpdmF0ZS1zeW5jLXNlY3JldA")) {
			t.Fatal("plaintext credential in SQLite")
		}
	}
}

// user opens General settings before visiting Library.
func TestSyncV2GeneralSettings(t *testing.T) {
	// Given a fresh application with no media services running.
	a := newV2App(t, t.TempDir())
	a.SettingsWindow = settings.New(settings.SettingsDeps{
		Config: a.Config, Secrets: a.Secrets, Plugins: a.Plugins, OnPageSelected: a.prepareSettingsPage,
	})
	// When the user opens General, sync status should already be available.
	a.SettingsWindow.SelectPage(settings.PageGeneral)
	// Then the user can configure sync without first opening another page.
	if a.SyncV2 == nil || a.LibraryDB == nil || a.SettingsWindow.Sync().Status().Channel != "off" {
		t.Fatal("General did not initialize the inactive sync controller")
	}
}

// user runs an unsigned build with no synchronized Keychain entitlement.
func TestSyncV2PlatformKeychainFallback(t *testing.T) {
	// Given an ordinary go test binary without a Keychain access group.
	ctx := t.Context()
	platformKeys := platformSyncKeychain{}
	account := "test." + mediaID()
	// macOS may hide inaccessible items as missing and only deny the add.
	if _, err := platformKeys.Get(ctx, account); !errors.Is(err, errSyncKeychainUnavailable) && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unexpected Keychain availability in unsigned test binary: %v", err)
	}
	keyData, err := syncv2.GenerateRecoveryKey()
	checkPluginE2E(t, err)
	defer clear(keyData)
	if err := platformKeys.Set(ctx, account, keyData); err == nil {
		defer platformKeys.Delete(context.Background(), account)
		got, err := platformKeys.Get(ctx, account)
		checkPluginE2E(t, err)
		defer clear(got)
		if !bytes.Equal(got, keyData) {
			t.Fatal("Keychain did not return the stored value")
		}
		t.Log("Keychain available to this test host")
		return
	} else if !errors.Is(err, errSyncKeychainUnavailable) {
		t.Fatalf("expected Keychain entitlement failure on add: %v", err)
	}
	if err := platformKeys.Delete(ctx, account); err != nil && !errors.Is(err, errSyncKeychainUnavailable) {
		t.Fatalf("expected Keychain entitlement failure on delete: %v", err)
	}
	// When the user syncs and then reconnects without iCloud Keychain.
	backend := syncv2.NewMemoryCloudKitBackend()
	a := newSyncV2App(t, backend)
	a.SyncV2.keychain = platformKeys
	checkPluginE2E(t, a.Secrets.Set("assrt.token", []byte("fallback-test")))
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	key, err := a.Secrets.Get(masterKeyRef)
	checkPluginE2E(t, err)
	defer clear(key)
	checkPluginE2E(t, a.SyncV2.ReloadConfig(ctx))
	// Then the device keeps using its original local key and encrypted data.
	again, err := a.Secrets.Get(masterKeyRef)
	checkPluginE2E(t, err)
	defer clear(again)
	if len(key) != 32 || !bytes.Equal(key, again) {
		t.Fatal("local fallback key was lost on reconnect")
	}
}

// user syncs all five domains to a new device without entering any keys.
func TestSyncV2ZeroConfigE2EE(t *testing.T) {
	ctx := t.Context()
	backend := syncv2.NewMemoryCloudKitBackend()
	// Given a new account with data in every domain and no manual key setup.
	a := newSyncV2App(t, backend)
	seedSyncLibrary(t, a, 1, 0)
	id, watch := seedPlayback(t, a)
	seedSettings(t, a)
	checkPluginE2E(t, a.Config.Set(config.KeyReviewFavoriteLUTs, []string{"Grade.cube"}))
	seedSecrets(t, a)
	if a.SyncV2.HasEncryptionKey() || a.SyncV2.enabled().Enabled(syncv2.DomainSecrets) {
		t.Fatal("credentials were available for sync before bootstrap")
	}
	// When the user syncs for the first time.
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	// Then all data batches and library checkpoints are encrypted.
	transport := syncv2.NewCloudKitTransport(backend)
	manifest, err := transport.FetchManifest(ctx)
	checkPluginE2E(t, err)
	salt, err := base64.StdEncoding.DecodeString(manifest.KDF.SaltB64)
	checkPluginE2E(t, err)
	if manifest.KDF.Algorithm != syncv2.KDFRecoveryKey || len(salt) != 16 || manifest.VaultID == "" {
		t.Fatal("missing encrypted vault metadata")
	}
	local, err := a.Secrets.Get(masterKeyRef)
	checkPluginE2E(t, err)
	defer clear(local)
	for _, account := range []string{"master-key", "master-key." + manifest.VaultID} {
		shared, err := a.SyncV2.keychain.Get(ctx, account)
		checkPluginE2E(t, err)
		if len(shared) != 32 || !bytes.Equal(shared, local) {
			t.Fatalf("missing shared key for %s", account)
		}
		clear(shared)
	}
	records, err := backend.ListRecords(ctx, syncv2.RecordBatch)
	checkPluginE2E(t, err)
	seen := syncv2.DomainSet{}
	for _, r := range records {
		var batch syncv2.DeltaBatch
		checkPluginE2E(t, json.Unmarshal(r.Data, &batch))
		if batch.Envelope.Enc != syncv2.EncAES256GCMHKDF || bytes.Contains(r.Data, []byte("private-sync-secret")) {
			t.Fatalf("unencrypted %s batch", batch.Domain)
		}
		seen[batch.Domain] = true
	}
	if len(seen) != 5 || !seen.Enabled(syncv2.DomainSecrets) {
		t.Fatalf("incomplete sync: %v", seen)
	}
	checkpoint, err := transport.PullCheckpoint(ctx, "library:nas")
	checkPluginE2E(t, err)
	if checkpoint.Enc != syncv2.EncAES256GCMHKDF {
		t.Fatal("unencrypted index")
	}
	// A second device on the same account should restore everything automatically.
	b := newSyncV2App(t, backend)
	if b.SyncV2.HasEncryptionKey() {
		t.Fatal("second device already has a local key")
	}
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	for _, device := range []*Application{a, b} {
		if !device.SyncV2.HasEncryptionKey() || device.Config.String(config.KeySyncV2VaultID) != manifest.VaultID ||
			device.Config.String(config.KeySyncV2VaultSalt) != manifest.KDF.SaltB64 ||
			device.Config.String(config.KeySyncV2KDFMode) != syncv2.KDFRecoveryKey {
			t.Fatal("device did not save the shared vault configuration")
		}
	}
	assertSyncLibrary(t, b, 1, 0)
	assertPlayback(t, b, id, watch)
	assertSettings(t, b)
	assertSecrets(t, b)
	if !slices.Equal(b.Config.ReviewFavoriteLUTs(), []string{"Grade.cube"}) {
		t.Fatal("review preferences missing")
	}
}

// user starts a new vault after restoring a previous Keychain.
func TestSyncV2ReuseKeyBeforeFirstSync(t *testing.T) {
	// Given a restored shared key and a different local credential.
	ctx := t.Context()
	a := newSyncV2App(t, syncv2.NewMemoryCloudKitBackend())
	key, err := syncv2.GenerateRecoveryKey()
	checkPluginE2E(t, err)
	defer clear(key)
	checkPluginE2E(t, a.SyncV2.keychain.Set(ctx, "master-key", key))
	checkPluginE2E(t, a.Secrets.Set(masterKeyRef, bytes.Repeat([]byte{1}, 32)))
	// When the user enables sync without setting a recovery key.
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	// Then the new vault and the local store reuse the restored key.
	local, err := a.Secrets.Get(masterKeyRef)
	checkPluginE2E(t, err)
	defer clear(local)
	scoped, err := a.SyncV2.keychain.Get(ctx, "master-key."+a.Config.String(config.KeySyncV2VaultID))
	checkPluginE2E(t, err)
	defer clear(scoped)
	if !bytes.Equal(key, local) || !bytes.Equal(key, scoped) {
		t.Fatal("first sync replaced a previously shared key")
	}
}

// user retries sync after Keychain delivers the right key late.
func TestSyncV2KeychainRecovery(t *testing.T) {
	// Given an encrypted vault and a new device with stale Keychain items.
	ctx := t.Context()
	backend := syncv2.NewMemoryCloudKitBackend()
	a := newSyncV2App(t, backend)
	checkPluginE2E(t, a.Secrets.Set("assrt.token", []byte("synced-token")))
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	key, err := a.Secrets.Get(masterKeyRef)
	checkPluginE2E(t, err)
	defer clear(key)
	stale, err := syncv2.GenerateRecoveryKey()
	checkPluginE2E(t, err)
	defer clear(stale)
	b := newSyncV2App(t, backend)
	chain := b.SyncV2.keychain
	scoped := "master-key." + a.Config.String(config.KeySyncV2VaultID)
	checkPluginE2E(t, chain.Set(ctx, scoped, stale))
	checkPluginE2E(t, chain.Set(ctx, "master-key", stale))
	// When neither item authenticates, the device must wait without writing.
	if err = b.SyncV2.SyncNow(ctx); !errors.Is(err, syncv2.ErrEncryptionRequired) ||
		!strings.Contains(b.SyncV2.Status().LastError, "iCloud Keychain") || b.SyncV2.HasEncryptionKey() {
		t.Fatalf("stale Keychain entries did not leave the vault locked: %v", err)
	}
	manifest, err := syncv2.NewCloudKitTransport(backend).FetchManifest(ctx)
	checkPluginE2E(t, err)
	if len(manifest.Devices) != 1 || manifest.VaultID != a.Config.String(config.KeySyncV2VaultID) {
		t.Fatal("a locked device changed the remote vault")
	}
	// Then the shared key alone unlocks the vault and repairs the scoped copy.
	checkPluginE2E(t, chain.Set(ctx, "master-key", key))
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	token, err := b.Secrets.Get("assrt.token")
	if err != nil || string(token) != "synced-token" {
		t.Fatal("credentials did not arrive after Keychain caught up")
	}
	assertKey := func(account string) {
		t.Helper()
		got, err := chain.Get(ctx, account)
		checkPluginE2E(t, err)
		defer clear(got)
		if !bytes.Equal(got, key) {
			t.Fatalf("failed to restore %s", account)
		}
	}
	assertKey(scoped)
	// The scoped copy also works on its own, and the local copy can restore both.
	checkPluginE2E(t, chain.Delete(ctx, "master-key"))
	c := newSyncV2App(t, backend)
	checkPluginE2E(t, c.SyncV2.SyncNow(ctx))
	assertKey("master-key")
	checkPluginE2E(t, chain.Delete(ctx, scoped))
	checkPluginE2E(t, chain.Set(ctx, "master-key", stale))
	checkPluginE2E(t, c.SyncV2.ReloadConfig(ctx))
	assertKey(scoped)
	assertKey("master-key")
}

func TestSyncV2BootstrapVerifiesCheckpointOnlyVault(t *testing.T) {
	ctx := t.Context()
	cloud := syncv2.NewMemoryCloudKitBackend()
	writer, reader := newSyncV2App(t, cloud), newSyncV2App(t, cloud)
	seedSyncLibrary(t, writer, 1, 0)
	checkPluginE2E(t, writer.SyncV2.SyncNow(ctx))
	// Model compaction leaving only the encrypted library baseline.
	batches, err := cloud.ListRecords(ctx, syncv2.RecordBatch)
	checkPluginE2E(t, err)
	for _, batch := range batches {
		checkPluginE2E(t, cloud.DeleteRecord(ctx, batch.RecordName))
	}
	reader.SyncV2.keychain = memorySyncKeychain{config.NewMemorySecretsStore()}
	stale, err := syncv2.GenerateRecoveryKey()
	checkPluginE2E(t, err)
	defer clear(stale)
	checkPluginE2E(t, reader.SyncV2.keychain.Set(ctx, masterKeyAccount, stale))
	if err := reader.SyncV2.SyncNow(ctx); !errors.Is(err, syncv2.ErrEncryptionRequired) || reader.SyncV2.HasEncryptionKey() {
		t.Fatalf("checkpoint-only vault accepted a stale key: %v", err)
	}
}

// user reconnects to a pre-existing plaintext vault after upgrading.
func TestSyncV2ExistingPlaintextVault(t *testing.T) {
	// Given a legacy vault with immutable metadata.
	ctx := t.Context()
	backend := syncv2.NewMemoryCloudKitBackend()
	transport := syncv2.NewCloudKitTransport(backend)
	checkPluginE2E(t, transport.InitializeVault(ctx, syncv2.VaultManifest{
		VaultID: "legacy", KDF: syncv2.KDFParams{Algorithm: syncv2.EncNone},
	}))
	a := newSyncV2App(t, backend)
	checkPluginE2E(t, a.Secrets.Set("assrt.token", []byte("private-sync-secret")))
	// When the encrypted client tries to connect.
	if err := a.SyncV2.SyncNow(ctx); !errors.Is(err, syncv2.ErrVaultMismatch) {
		t.Fatalf("unexpected plaintext vault result: %v", err)
	}
	// Then the original vault survives and no data is published in plaintext.
	manifest, err := transport.FetchManifest(ctx)
	checkPluginE2E(t, err)
	records, err := backend.ListRecords(ctx, syncv2.RecordBatch)
	checkPluginE2E(t, err)
	if manifest.VaultID != "legacy" || manifest.KDF.Algorithm != syncv2.EncNone || len(records) != 0 {
		t.Fatal("encrypted client modified a plaintext vault")
	}
}

func TestSyncV2Secrets(t *testing.T) {
	ctx := t.Context()
	backend := syncv2.NewMemoryCloudKitBackend()
	a, b := newSyncV2App(t, backend), newSyncV2App(t, backend)
	checkPluginE2E(t, a.Config.Set(config.KeySyncV2DomainSecrets, true))
	if _, err := a.SyncV2.ExportDomainCheckpoint(ctx, syncv2.DomainSecrets, ""); !errors.Is(err, syncv2.ErrEncryptionRequired) {
		t.Fatalf("unencrypted export: %v", err)
	}
	if err := a.SyncV2.ImportDomainCheckpoint(ctx, syncv2.CheckpointPayload{Domain: syncv2.DomainSecrets}); !errors.Is(err, syncv2.ErrEncryptionRequired) {
		t.Fatalf("unencrypted import: %v", err)
	}
	key, err := a.SyncV2.GenerateRecoveryKey()
	checkPluginE2E(t, err)
	enableSecrets(t, a, key)
	seedSyncLibrary(t, a, 1, 0)
	seedSecrets(t, a)
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	// This device has not received either Keychain item yet.
	b.SyncV2.keychain = memorySyncKeychain{config.NewMemorySecretsStore()}
	if err := b.SyncV2.SyncNow(ctx); !errors.Is(err, syncv2.ErrEncryptionRequired) ||
		!strings.Contains(err.Error(), "iCloud Keychain") || b.SyncV2.HasEncryptionKey() {
		t.Fatalf("locked vault accepted: %v", err)
	}
	enableSecrets(t, b, key)
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	assertSecrets(t, b)
	assertSecrets(t, a)
	if row, err := a.LibraryDB.GetSource(ctx, "nas"); err != nil || row.SecretRef != "vfs.source.nas.credential" {
		t.Fatal("own upload rewrote original keychain reference")
	}
	if row, err := b.LibraryDB.GetSource(ctx, "nas"); err != nil || row.SecretRef != "source:nas" {
		t.Fatal("import failed to associate the source credential")
	}
	records, err := backend.ListRecords(ctx, syncv2.RecordBatch)
	checkPluginE2E(t, err)
	for _, r := range records {
		if !bytes.Contains(r.Data, []byte(syncv2.EncAES256GCMHKDF)) {
			t.Fatal("unencrypted batch")
		}
	}
	bad, err := b.SyncV2.GenerateRecoveryKey()
	checkPluginE2E(t, err)
	if err = b.SyncV2.SetRecoveryKey(ctx, bad); !errors.Is(err, syncv2.ErrInvalidKey) {
		t.Fatalf("bad key accepted: %v", err)
	}
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, b.SyncV2.DisableEncryption(ctx))
	if b.SyncV2.HasEncryptionKey() || b.Config.Bool(config.KeySyncV2DomainSecrets) {
		t.Fatal("failed to disable secrets")
	}
}

func seedReview(t *testing.T, a *Application) {
	t.Helper()
	ctx := t.Context()
	checkPluginE2E(t, a.Config.Set(config.KeySyncV2DomainPluginsReview, true))
	db, err := a.EnsureReviewService().Store()
	checkPluginE2E(t, err)
	checkPluginE2E(t, db.UpsertClip(ctx, store.Clip{ID: "clip", SourceID: "nas", Path: "film-0000.mkv", Notes: "Color pass", Rating: 4, AssignedLUT: "/private/looks/Grade.cube"}))
	_, err = db.CreateSubclip(ctx, store.Subclip{ID: "sub", ClipID: "clip", InSec: 2, OutSec: 17})
	checkPluginE2E(t, err)
	_, err = db.CreateMarker(ctx, store.Marker{ID: "marker", ClipID: "clip", Body: "Correct here", TimeSec: 7, DrawingJSON: `[{"shape":"arrow","points":[{"x":0,"y":0},{"x":1,"y":1}],"stroke_width":0.02}]`})
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.Config.Set(config.KeyReviewFavoriteLUTs, []string{"/private/looks/Grade.cube"}))
	_, _, err = sourceplugin.Store().InstallOrUpgradeBundled(ctx, "io.beeplayer.source.emby", a.Plugins)
	checkPluginE2E(t, err)
	archive := packTestBeePlugin(t, "org.example.unsynced", "PrivatePlugin", "1.0.0", "/* no executable payload */")
	_, err = a.Plugins.InstallPackage(archive)
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.Plugins.SetInstallOrigin("org.example.unsynced", plugin.OriginLocal))
}

func assertReview(t *testing.T, a *Application) {
	t.Helper()
	ctx := t.Context()
	db, err := a.EnsureReviewService().Store()
	checkPluginE2E(t, err)
	clip, err := db.GetClip(ctx, "clip")
	checkPluginE2E(t, err)
	markers, err := db.ListMarkers(ctx, clip.ID)
	checkPluginE2E(t, err)
	subs, err := db.ListSubclips(ctx, clip.ID)
	checkPluginE2E(t, err)
	if clip.Rating != 4 || clip.AssignedLUT != "" || len(subs) != 1 || len(markers) != 1 || !strings.Contains(markers[0].DrawingJSON, "arrow") {
		t.Fatalf("incomplete clip %+v %v %v", clip, subs, markers)
	}
	if !slices.Equal(a.Config.ReviewFavoriteLUTs(), []string{"Grade.cube"}) {
		t.Fatal("favorite LUT names missing")
	}
	if p := a.Plugins.Plugin("io.beeplayer.source.emby"); p == nil || !p.Available() {
		t.Fatal("bundled plugin installation was not restored")
	}
	if a.Plugins.Plugin("org.example.unsynced") != nil {
		t.Fatal("local plugin restored")
	}
}

func TestSyncV2BackupAndReview(t *testing.T) {
	ctx := t.Context()
	a, b := newSyncV2App(t, syncv2.NewMemoryCloudKitBackend()), newSyncV2App(t, syncv2.NewMemoryCloudKitBackend())
	key, err := a.SyncV2.GenerateRecoveryKey()
	checkPluginE2E(t, err)
	enableSecrets(t, a, key)
	enableSecrets(t, b, key)
	checkPluginE2E(t, b.Config.Set(config.KeySyncV2DomainPluginsReview, true))
	seedSyncLibrary(t, a, 3, 4)
	id, watch := seedPlayback(t, a)
	seedSettings(t, a)
	seedReview(t, a)
	seedSecrets(t, a)
	plugins, err := a.SyncV2.ExportDomainCheckpoint(ctx, syncv2.DomainPluginsReview, "")
	checkPluginE2E(t, err)
	raw, _ := json.Marshal(plugins)
	if bytes.Contains(raw, []byte("/private")) || bytes.Contains(raw, []byte("unsynced")) {
		t.Fatal("private plugin or LUT path escaped")
	}
	path := filepath.Join(t.TempDir(), "all.beebackup")
	material := syncv2.BackupKeyMaterial{Passphrase: "correct horse"}
	checkPluginE2E(t, a.SyncV2.ExportBackupToPath(ctx, path, material))
	info, err := os.Stat(path)
	checkPluginE2E(t, err)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("backup mode: %o", info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	checkPluginE2E(t, err)
	if bytes.Contains(data, []byte("private-sync-secret")) || bytes.Contains(data, []byte("Orchid")) {
		t.Fatal("unencrypted backup")
	}
	data[len(data)/2] ^= 1
	bad := filepath.Join(t.TempDir(), "bad.beebackup")
	checkPluginE2E(t, os.WriteFile(bad, data, 0o600))
	if err = b.SyncV2.ImportBackupFromPath(ctx, bad, material); err == nil {
		t.Fatal("tamper accepted")
	}
	if _, err = b.LibraryDB.GetSource(ctx, "nas"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("tampered backup mutated library")
	}
	checkPluginE2E(t, b.SyncV2.ImportBackupFromPath(ctx, path, material))
	assertSyncLibrary(t, b, 3, 4)
	assertPlayback(t, b, id, watch)
	assertSettings(t, b)
	assertReview(t, b)
	assertSecrets(t, b)
	if n, err := b.LibraryDB.CountSyncOutbox(ctx); err != nil || n != 0 {
		t.Fatalf("backup echoed %d entries: %v", n, err)
	}
}

type countedCloudKit struct {
	*syncv2.MemoryCloudKitBackend
	checkpoints, requests atomic.Int32
}

func (c *countedCloudKit) Available(ctx context.Context) error {
	c.requests.Add(1)
	return c.MemoryCloudKitBackend.Available(ctx)
}

func (c *countedCloudKit) SaveRecord(ctx context.Context, r syncv2.CKRecord) error {
	if r.RecordType == syncv2.RecordCheckpoint {
		c.checkpoints.Add(1)
	}
	return c.MemoryCloudKitBackend.SaveRecord(ctx, r)
}

// Suppress CloudKit notifications to isolate foreground and Bonjour pulls.
type quietCloudKit struct {
	*syncv2.MemoryCloudKitBackend
	reads, pages, batches atomic.Int32
}

func (c *quietCloudKit) Subscribe(context.Context, func()) (func(), error) {
	return func() {}, nil
}

func (c *quietCloudKit) FetchRecord(ctx context.Context, name string) (syncv2.CKRecord, error) {
	c.reads.Add(1)
	return c.MemoryCloudKitBackend.FetchRecord(ctx, name)
}

func (c *quietCloudKit) ListRecords(ctx context.Context, kinds ...string) ([]syncv2.CKRecord, error) {
	c.reads.Add(1)
	return c.MemoryCloudKitBackend.ListRecords(ctx, kinds...)
}

func (c *quietCloudKit) FetchChanges(ctx context.Context, token string, limit int) (syncv2.CKChanges, error) {
	c.pages.Add(1)
	return c.MemoryCloudKitBackend.FetchChanges(ctx, token, limit)
}

func (c *quietCloudKit) SaveRecord(ctx context.Context, r syncv2.CKRecord) error {
	if r.RecordType == syncv2.RecordBatch {
		c.batches.Add(1)
	}
	return c.MemoryCloudKitBackend.SaveRecord(ctx, r)
}

// Listing either record type used to replay the entire CloudKit zone. Observe
// what is already visible to the user when that expensive work starts.
type launchCloudKit struct {
	quietCloudKit
	onList func()
}

func (c *launchCloudKit) ListRecords(ctx context.Context, kinds ...string) ([]syncv2.CKRecord, error) {
	if c.onList != nil {
		c.onList()
	}
	return c.quietCloudKit.ListRecords(ctx, kinds...)
}

func TestSyncV2RelaunchAppliesChangesBeforeListingDevices(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		cloud := &launchCloudKit{quietCloudKit: quietCloudKit{MemoryCloudKitBackend: syncv2.NewMemoryCloudKitBackend()}}
		phone, mac := newSyncV2App(t, cloud), newSyncV2App(t, cloud)
		checkPluginE2E(t, phone.SyncV2.SyncNow(ctx))
		synctest.Wait()
		phone.SyncV2.dropEngine() // Keep the phone's stored cursor and key.
		checkPluginE2E(t, mac.Config.Set(config.KeyAudioLanguage, "por"))
		checkPluginE2E(t, mac.SyncV2.SyncNow(ctx))
		synctest.Wait()

		var scans, early int
		cloud.onList = func() {
			scans++
			if phone.Config.String(config.KeyAudioLanguage) != "por" {
				early++
			}
		}
		cloud.pages.Store(0)
		phone.SyncV2.requestSync()
		synctest.Wait()
		if early != 0 || scans != 1 {
			t.Fatalf("scanned the zone %d times before applying the update, %d times overall", early, scans)
		}
		if n := cloud.pages.Load(); n != 2 {
			t.Fatalf("got %d change pages, want one key verification sample and one incremental pull", n)
		}
		if st := phone.SyncV2.Status(); st.LastError != "" || len(st.Devices) != 2 || st.Syncing {
			t.Fatalf("unexpected relaunch status: %+v", st)
		}
	})
}

func TestSyncV2PushDeadlines(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cloud := &quietCloudKit{MemoryCloudKitBackend: syncv2.NewMemoryCloudKitBackend()}
		a := newSyncV2App(t, cloud)
		m := a.SyncV2
		checkPluginE2E(t, m.SyncNow(t.Context()))
		synctest.Wait()
		cloud.batches.Store(0)
		cloud.pages.Store(0)
		check := func(after time.Duration, want int32) {
			t.Helper()
			time.Sleep(after)
			synctest.Wait()
			if got := cloud.batches.Swap(0); got != want {
				t.Fatalf("after %v got %d pushes, want %d", after, got, want)
			}
		}
		edit := func(lang string) { checkPluginE2E(t, a.Config.Set(config.KeyAudioLanguage, lang)) }
		edit("eng")
		check(200*time.Millisecond, 0)
		edit("deu")
		check(399*time.Millisecond, 0)
		check(time.Millisecond, 1)

		// Queue actual playback edits without triggering a quick-change timer.
		stage := func(pos float64) {
			ctx := t.Context()
			checkPluginE2E(t, a.LibraryDB.PutWatchProgress(ctx, library.WatchProgress{
				MediaKey: "playing", PositionSec: pos, DurationSec: 600, LastPlayedAt: time.Now()}))
			checkPluginE2E(t, m.capture(ctx, syncv2.DomainPlayback, nil))
		}
		stage(30)
		m.NotifyPlaybackEvent("heartbeat")
		m.NotifyPlaybackEvent("seek")
		check(time.Minute, 0)
		if cloud.pages.Load() != 0 {
			t.Fatal("mock transport polled without opting in")
		}
		m.NotifyPlaybackEvent(syncv2.PlaybackPause)
		check(799*time.Millisecond, 0)
		check(time.Millisecond, 1)
		for i, event := range []string{syncv2.PlaybackExit, syncv2.PlaybackEpisodeChange, syncv2.PlaybackBackground} {
			stage(float64(40 + i))
			m.NotifyPlaybackEvent(syncv2.PlaybackPause)
			m.NotifyPlaybackEvent(event)
			check(0, 1)
		}
	})
}

func TestSyncV2EventTriggers(t *testing.T) {
	ctx := t.Context()
	backend := &countedCloudKit{MemoryCloudKitBackend: syncv2.NewMemoryCloudKitBackend()}
	a := newSyncV2App(t, backend)
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	a.SyncV2.BeginLibraryScan()
	a.SyncV2.BeginLibraryScan()
	seedSyncLibrary(t, a, 2, 1)
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	a.SyncV2.EndLibraryScan("nas")
	if backend.checkpoints.Load() != 0 {
		t.Fatal("checkpoint during scan")
	}
	a.SyncV2.EndLibraryScan("nas")
	syncEventually(t, func() bool { return backend.checkpoints.Load() == 1 })
	syncEventually(t, func() bool { n, _ := a.LibraryDB.CountSyncOutbox(ctx); return n == 0 && !a.SyncV2.Status().Syncing })
	time.Sleep(200 * time.Millisecond)
	before := backend.requests.Load()
	origin := mediaOrigin{key: "playing", source: "nas"}
	for i := range 20 {
		checkPluginE2E(t, a.writeMediaProgress(ctx, origin, player.TrackedProgress{Position: float64(20 + i), Duration: 600, Started: i == 0}))
		a.SyncV2.NotifyPlaybackEvent("seek")
	}
	origin.paused = true
	for i := range 10 {
		checkPluginE2E(t, a.writeMediaProgress(ctx, origin, player.TrackedProgress{Position: float64(i + 80), Paused: true, Duration: 600}))
	}
	time.Sleep(syncv2.PlaybackDebounce + 100*time.Millisecond)
	if n, _ := a.LibraryDB.CountSyncOutbox(ctx); n != 0 || backend.requests.Load() != before {
		t.Fatalf("seek or heartbeat caused sync (%d pending, %d requests)", n, backend.requests.Load()-before)
	}
	origin.paused = false
	checkPluginE2E(t, a.writeMediaProgress(ctx, origin, player.TrackedProgress{Position: 120, Duration: 600, Paused: true}))
	if n, _ := a.LibraryDB.CountSyncOutbox(ctx); n != 1 {
		t.Fatalf("pause queued %d", n)
	}
	syncEventually(t, func() bool { n, _ := a.LibraryDB.CountSyncOutbox(ctx); return n == 0 })
	if backend.checkpoints.Load() != 1 {
		t.Fatal("multiple uploads for one scan")
	}
	checkPluginE2E(t, a.Config.Set(config.KeyAudioLanguage, "deu"))
	syncEventually(t, func() bool { n, _ := a.LibraryDB.CountSyncOutbox(ctx); return n == 0 })
	b := newSyncV2App(t, backend)
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	row, err := b.LibraryDB.GetWatchProgress(ctx, "playing")
	if err != nil || row.PositionSec != 120 || b.Config.String(config.KeyAudioLanguage) != "deu" {
		t.Fatalf("events not delivered %+v %v", row, err)
	}
}

func TestSyncV2ClockSkewAndRollback(t *testing.T) {
	ctx := t.Context()
	backend := syncv2.NewMemoryCloudKitBackend()
	a, b := newSyncV2App(t, backend), newSyncV2App(t, backend)
	base := time.Now()
	for _, device := range []struct {
		a    *Application
		skew time.Duration
		lang string
	}{{a, 2 * time.Hour, "deu"}, {b, -2 * time.Hour, "spa"}} {
		m := device.a.SyncV2
		clock, err := syncv2.NewClockWithTime(m.device.DeviceID, func() time.Time { return base.Add(device.skew) })
		checkPluginE2E(t, err)
		m.clock = clock
		checkPluginE2E(t, device.a.Config.Set(config.KeyAudioLanguage, device.lang))
	}
	for _, app := range []*Application{a, b, a, b} {
		checkPluginE2E(t, app.SyncV2.SyncNow(ctx))
	}
	if !b.SyncV2.Status().ClockDriftWarn || b.Config.String(config.KeyAudioLanguage) != "deu" || a.Config.String(config.KeyAudioLanguage) != "deu" {
		t.Fatal("clock skew did not converge or drift warning missing")
	}
	watch := func(offset int64, position float64, watched bool) syncv2.SyncOp {
		data, _ := json.Marshal(syncv2.WatchProgressPayload{Watched: watched, PositionSec: position, DurationSec: 3600})
		return syncv2.SyncOp{Domain: syncv2.DomainPlayback, Kind: library.SyncKindWatch, EntityKey: "movie", Payload: data, HLC: syncv2.HLC{PhysicalMS: uint64(base.UnixMilli() + offset), NodeID: "peer"}}
	}
	for _, app := range []*Application{a, b} {
		ops := []syncv2.SyncOp{watch(0, 2530, false), watch(60000, 3, false)}
		if app == b {
			slices.Reverse(ops)
		}
		for _, op := range ops {
			checkPluginE2E(t, app.SyncV2.ApplyOps(ctx, []syncv2.SyncOp{op}))
		}
		row, err := app.LibraryDB.GetWatchProgress(ctx, "movie")
		if err != nil || row.PositionSec != 2530 {
			t.Fatalf("60s guard failed %+v %v", row, err)
		}
		checkPluginE2E(t, app.SyncV2.ApplyOps(ctx, []syncv2.SyncOp{watch(60001, 3, false)}))
		row, err = app.LibraryDB.GetWatchProgress(ctx, "movie")
		if err != nil || row.PositionSec != 3 {
			t.Fatal("intentional restart blocked")
		}
		checkPluginE2E(t, app.SyncV2.ApplyOps(ctx, []syncv2.SyncOp{watch(90000, 5, true), watch(100000, 4, false)}))
		row, err = app.LibraryDB.GetWatchProgress(ctx, "movie")
		if err != nil || !row.Watched {
			t.Fatal("completed movie regressed")
		}
	}
}

func TestSyncV2PassphraseAndDevices(t *testing.T) {
	ctx := t.Context()
	backend := syncv2.NewMemoryCloudKitBackend()
	a, b := newSyncV2App(t, backend), newSyncV2App(t, backend)
	b.SyncV2.keychain = memorySyncKeychain{config.NewMemorySecretsStore()}
	checkPluginE2E(t, a.SyncV2.SetPassphrase(ctx, "a passphrase"))
	checkPluginE2E(t, a.Config.Set(config.KeyAudioLanguage, "por"))
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, b.SyncV2.SetPassphrase(ctx, "a passphrase"))
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	if b.Config.String(config.KeyAudioLanguage) != "por" || len(b.SyncV2.Status().Devices) != 2 || b.SyncV2.Status().CurrentDeviceID != b.SyncV2.device.DeviceID {
		t.Fatalf("passphrase join failed %+v", b.SyncV2.Status())
	}
	checkPluginE2E(t, b.SyncV2.RemoveDevice(ctx, a.SyncV2.device.DeviceID))
	if st := b.SyncV2.Status(); len(st.Devices) != 1 || st.CurrentDeviceID != b.SyncV2.device.DeviceID || st.Devices[0].DeviceID != b.SyncV2.device.DeviceID {
		t.Fatalf("device removal not reflected: %+v", st)
	}
}

func TestSyncV2RecoveryKeyBeforeFirstSync(t *testing.T) {
	ctx := t.Context()
	backend := syncv2.NewMemoryCloudKitBackend()
	a, b := newSyncV2App(t, backend), newSyncV2App(t, backend)
	b.SyncV2.keychain = memorySyncKeychain{config.NewMemorySecretsStore()}
	key, err := a.SyncV2.GenerateRecoveryKey()
	checkPluginE2E(t, err)
	enableSecrets(t, a, key)
	enableSecrets(t, b, key)
	checkPluginE2E(t, a.Secrets.Set("assrt.token", []byte("example")))
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	token, err := b.Secrets.Get("assrt.token")
	if err != nil || string(token) != "example" {
		t.Fatal("devices did not join the same vault")
	}
}

func TestSyncV2PluginAllowlist(t *testing.T) {
	ctx := t.Context()
	backend := syncv2.NewMemoryCloudKitBackend()
	a, b := newSyncV2App(t, backend), newSyncV2App(t, backend)
	const id = "org.example.portable"
	dir := t.TempDir()
	info := `{"beeplayerApiVersion":2,"identifier":"org.example.portable","name":"Portable","version":"1.0.0","author":{"name":"Test"},"entry":"main.js","globalEntry":"main.js","settingsSchema":{"sections":[{"title":"General","items":[{"key":"style","type":"input","title":"Style","syncable":true},{"key":"apiKey","type":"input","title":"API Key","syncable":true},{"key":"machine","type":"input","title":"Machine"}]}]}}`
	checkPluginE2E(t, os.WriteFile(filepath.Join(dir, "Info.json"), []byte(info), 0600))
	checkPluginE2E(t, os.WriteFile(filepath.Join(dir, "main.js"), []byte("// test"), 0600))
	archive := filepath.Join(t.TempDir(), "portable.beeplugin")
	checkPluginE2E(t, plugin.PackPlugin(dir, archive))
	for _, app := range []*Application{a, b} {
		checkPluginE2E(t, app.Config.Set(config.KeySyncV2DomainPluginsReview, true))
		_, err := app.Plugins.InstallPackage(archive)
		checkPluginE2E(t, err)
		checkPluginE2E(t, app.Plugins.SetInstallOrigin(id, plugin.OriginStore))
	}
	for k, v := range map[string]string{"style": "contrast", "apiKey": "do-not-leak", "machine": "also-private"} {
		checkPluginE2E(t, a.Plugins.SetPreference(id, k, v))
	}
	checkPluginE2E(t, a.Plugins.ActivateOnDemand(id))
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	prefs, err := b.Plugins.PreferencesSnapshot(id)
	checkPluginE2E(t, err)
	if !b.Plugins.Plugin(id).Available() || prefs["style"] != "contrast" || prefs["apiKey"] != nil || prefs["machine"] != nil {
		t.Fatalf("plugin boundary failed: %v", prefs)
	}
	if syncPluginSource(&plugin.ManagedPlugin{Development: true, Origin: plugin.OriginStore}) != "" || syncPluginSource(&plugin.ManagedPlugin{IsExternal: true}) != "" {
		t.Fatal("development plugin included")
	}
	instance := a.Plugins.GlobalInstance(id)
	if instance == nil {
		t.Fatal("portable plugin has no running instance")
	}
	_, err = instance.Eval(`beeplayer.preferences.set("style", "compact"); beeplayer.preferences.sync()`)
	checkPluginE2E(t, err)
	waitForStyle := func(want string) {
		syncEventually(t, func() bool {
			checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
			prefs, err := b.Plugins.PreferencesSnapshot(id)
			checkPluginE2E(t, err)
			return prefs["style"] == want
		})
	}
	waitForStyle("compact")
	_, err = a.mcpPluginSettingsSet(ipc.DevRequest{PluginID: id, Params: json.RawMessage(`{"values":{"style":"wide"}}`)})
	checkPluginE2E(t, err)
	waitForStyle("wide")
}

func TestSyncV2OfficialPluginPreferences(t *testing.T) {
	ctx := t.Context()
	backend := syncv2.NewMemoryCloudKitBackend()
	a, b := newSyncV2App(t, backend), newSyncV2App(t, backend)
	const charts = "org.beeplayer.charts"
	const skip = "io.beeplayer.skip-intro"
	const douban = "org.beeplayer.douban-watch-history"
	const selection = `[{"id":"trending","collection":"tv_hot","presentation":"shelf"}]`
	_, _, err := sourceplugin.Store().InstallOrUpgradeBundled(ctx, skip, a.Plugins)
	checkPluginE2E(t, err)
	// An existing Douban installation should upload its saved ID without
	// requiring the user to replace the package or re-enter the setting.
	legacyDir := t.TempDir()
	legacyInfo := `{"beeplayerApiVersion":2,"identifier":"org.beeplayer.douban-watch-history","name":"Douban","version":"1.1.0","author":{"name":"BeePlayer"},"entry":"main.js","settingsSchema":{"sections":[{"items":[{"key":"userId","type":"input","title":"User ID","default":""}]}]}}`
	checkPluginE2E(t, os.WriteFile(filepath.Join(legacyDir, "Info.json"), []byte(legacyInfo), 0600))
	checkPluginE2E(t, os.WriteFile(filepath.Join(legacyDir, "main.js"), []byte("// fixture"), 0600))
	archive := filepath.Join(t.TempDir(), "douban.beeplugin")
	checkPluginE2E(t, plugin.PackPlugin(legacyDir, archive))
	_, err = a.Plugins.InstallPackage(archive)
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.Plugins.SetInstallOrigin(douban, plugin.OriginStore))
	settings := []struct {
		id, key string
		value   any
	}{{charts, "homeCharts", selection}, {skip, "detectChapters", false}, {douban, "userId", "public-example"}}
	for _, setting := range settings {
		checkPluginE2E(t, a.Plugins.SetPreference(setting.id, setting.key, setting.value))
	}
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	for _, want := range settings {
		prefs, err := b.Plugins.PreferencesSnapshot(want.id)
		checkPluginE2E(t, err)
		if got := prefs[want.key]; got != want.value {
			t.Errorf("%s.%s on the second device = %v, want %v", want.id, want.key, got, want.value)
		}
	}
	checkPluginE2E(t, b.setPluginSetting(douban, "userId", ""))
	syncEventually(t, func() bool {
		checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
		prefs, err := a.Plugins.PreferencesSnapshot(douban)
		checkPluginE2E(t, err)
		return prefs["userId"] == ""
	})
}

func TestSyncV2CredentialBeforeSource(t *testing.T) {
	ctx := t.Context()
	a := newSyncV2App(t, syncv2.NewMemoryCloudKitBackend())
	key, err := a.SyncV2.GenerateRecoveryKey()
	checkPluginE2E(t, err)
	enableSecrets(t, a, key)
	credentialData, err := json.Marshal(credential{Value: []byte(`{"Password":"example"}`)})
	checkPluginE2E(t, err)
	op := syncv2.SyncOp{Kind: "credential", Domain: syncv2.DomainSecrets, EntityKey: "source:nas", Payload: credentialData, HLC: a.SyncV2.clock.Now()}
	checkPluginE2E(t, a.SyncV2.ApplyOps(ctx, []syncv2.SyncOp{op}))
	checkPluginE2E(t, a.SyncV2.capture(ctx, syncv2.DomainSecrets, nil))
	source, err := json.Marshal(library.SyncSourceValue{Kind: "smb", Name: "NAS", Endpoint: "nas.invalid"})
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.SyncV2.ApplyOps(ctx, []syncv2.SyncOp{{Kind: library.SyncKindSource, Domain: syncv2.DomainLibrary, EntityKey: "nas", Payload: source, HLC: a.SyncV2.clock.Now()}}))
	row, err := a.LibraryDB.GetSource(ctx, "nas")
	checkPluginE2E(t, err)
	if row.SecretRef != op.EntityKey {
		t.Fatal("detached source credential")
	}
	op.Deleted, op.Payload, op.HLC = true, nil, a.SyncV2.clock.Now()
	checkPluginE2E(t, a.SyncV2.ApplyOps(ctx, []syncv2.SyncOp{op}))
	row, err = a.LibraryDB.GetSource(ctx, "nas")
	checkPluginE2E(t, err)
	if _, err := a.Secrets.Get(op.EntityKey); err == nil || row.SecretRef != "" {
		t.Fatal("credential deletion not applied")
	}
	checkPluginE2E(t, a.SyncV2.capture(ctx, syncv2.DomainLibrary, nil))
	if n, err := a.LibraryDB.CountSyncOutbox(ctx); n != 0 || err != nil {
		t.Fatalf("credential echoed %d entries: %v", n, err)
	}
}

func TestSyncV2SourceAndFavoriteEvents(t *testing.T) {
	ctx := t.Context()
	server := httptest.NewServer(&v2Bucket{t: t, files: map[string][]byte{}})
	defer server.Close()
	backend := syncv2.NewMemoryCloudKitBackend()
	a, b := newSyncV2App(t, backend), newSyncV2App(t, backend)
	key, err := a.SyncV2.GenerateRecoveryKey()
	checkPluginE2E(t, err)
	enableSecrets(t, a, key)
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	enableSecrets(t, b, key)
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	source := addV2Bucket(t, a, server.URL)
	on, err := (welcomeLibrary{welcomeBridge{app: a}}).ToggleFavorite("film")
	if !on || err != nil {
		t.Fatalf("toggle %v %v", on, err)
	}
	// No manual sync after the initial connection. Observe actual CloudKit
	// notifications and the second application's database.
	syncEventually(t, func() bool {
		row, err := b.LibraryDB.GetSource(ctx, source.ID)
		favorites, _ := b.LibraryDB.ListFavorites(ctx)
		return err == nil && row.Name == source.Name && row.SecretRef == "source:"+source.ID && slices.Contains(favorites, "film")
	})
	cfg, err := sourceSettings(source)
	checkPluginE2E(t, err)
	cfg.Name = "Renamed"
	_, err = a.UpdateVFSSource(ctx, source.ID, cfg)
	checkPluginE2E(t, err)
	syncEventually(t, func() bool {
		row, err := b.LibraryDB.GetSource(ctx, source.ID)
		return err == nil && row.Name == cfg.Name
	})
	checkPluginE2E(t, a.DeleteVFSSource(ctx, source.ID))
	syncEventually(t, func() bool {
		_, err := b.LibraryDB.GetSource(ctx, source.ID)
		_, secretErr := b.Secrets.Get("source:" + source.ID)
		return errors.Is(err, fs.ErrNotExist) && secretErr != nil
	})
}

func TestSyncV2DesktopScanOnly(t *testing.T) {
	a := newSyncV2App(t, syncv2.NewMemoryCloudKitBackend())
	defer platform.SetBigScreenMode(platform.IsBigScreen())
	platform.SetBigScreenMode(true)
	checkPluginE2E(t, a.Config.Set(config.KeySyncV2DesktopScanOnly, true))
	if a.automaticScanAllowed() {
		t.Fatal("automatic scan enabled on TV")
	}
	checkPluginE2E(t, a.Config.Set(config.KeySyncV2DesktopScanOnly, false))
	if !a.automaticScanAllowed() {
		t.Fatal("explicit scan opt-in ignored")
	}
}

type syncTestWakeup struct {
	vault, sender         string
	notify                func()
	starts, nudges, stops int
	peer                  *syncTestWakeup
}

func (w *syncTestWakeup) Start(vault, sender string, notify func()) error {
	w.vault, w.sender, w.notify = vault, sender, notify
	w.starts++
	return nil
}

func (w *syncTestWakeup) Stop() {
	w.notify = nil
	w.stops++
}

func (w *syncTestWakeup) Nudge() error {
	w.nudges++
	if p := w.peer; p != nil && p.notify != nil && p.vault == w.vault && p.sender != w.sender {
		p.notify()
	}
	return nil
}

func TestSyncV2LANAndForeground(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cloud := &quietCloudKit{MemoryCloudKitBackend: syncv2.NewMemoryCloudKitBackend()}
		a, b := newSyncV2App(t, cloud), newSyncV2App(t, cloud)
		receiver := &syncTestWakeup{}
		sender := &syncTestWakeup{peer: receiver}
		a.SyncV2.wakeup, b.SyncV2.wakeup = sender, receiver
		b.SyncV2.pollInterval = syncv2.DefaultForegroundPollInterval
		ctx := t.Context()
		checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
		synctest.Wait()
		checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
		synctest.Wait()
		if sender.starts != 1 || receiver.starts != 1 || len(sender.vault) != 32 || len(receiver.sender) != 16 {
			t.Fatal("missing pseudonymous Bonjour registration at launch")
		}
		cloud.pages.Store(0)
		cloud.reads.Store(0)
		checkPulls := func(delay time.Duration, want int32) {
			t.Helper()
			time.Sleep(delay)
			synctest.Wait()
			if n, extra := cloud.pages.Swap(0), cloud.reads.Swap(0); n != want || extra != 0 {
				t.Fatalf("got %d change pages and %d other reads, want %d pages only", n, extra, want)
			}
		}
		nudges := sender.nudges
		checkPluginE2E(t, a.Config.Set(config.KeyAudioLanguage, "deu"))
		checkPulls(400*time.Millisecond, 1)
		if sender.nudges != nudges+1 || b.Config.String(config.KeyAudioLanguage) != "deu" {
			t.Fatal("LAN hint did not deliver the change")
		}
		checkPulls(15*time.Second-401*time.Millisecond, 0)
		checkPulls(time.Millisecond, 1)
		// A final unscheduled edit is captured and flushed on suspension.
		checkPluginE2E(t, b.LibraryDB.PutWatchProgress(ctx, library.WatchProgress{
			MediaKey: "playing", PositionSec: 75, DurationSec: 600, LastPlayedAt: time.Now()}))
		cloud.batches.Store(0)
		b.SyncV2.background()
		checkPulls(0, 0)
		if receiver.stops != 1 || receiver.notify != nil || cloud.batches.Load() != 1 {
			t.Fatal("suspension did not stop discovery and flush playback immediately")
		}
		checkPulls(time.Minute, 0)
		b.SyncV2.NotifyForeground()
		checkPulls(0, 1)
		if receiver.starts != 2 {
			t.Fatal("discovery did not resume")
		}
		checkPulls(15*time.Second, 1)
		if len(a.SyncV2.Status().Devices) != 1 || cloud.reads.Load() != 0 {
			t.Fatal("Status should return the cached device list")
		}
		checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
		if len(a.SyncV2.Status().Devices) != 2 || cloud.reads.Load() == 0 {
			t.Fatal("manual sync did not refresh the device list")
		}
	})
}

func TestSyncV2DisconnectedDeadlines(t *testing.T) {
	for _, tc := range []struct {
		event string
		delay time.Duration
	}{
		{"quick", 400 * time.Millisecond},
		{syncv2.PlaybackStart, 800 * time.Millisecond},
		{syncv2.PlaybackPause, 800 * time.Millisecond},
		{syncv2.PlaybackExit, 0},
		{syncv2.PlaybackEpisodeChange, 0},
		{syncv2.PlaybackBackground, 0},
	} {
		t.Run(tc.event, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cloud := &quietCloudKit{MemoryCloudKitBackend: syncv2.NewMemoryCloudKitBackend()}
				a := newSyncV2App(t, cloud)
				w := &syncTestWakeup{}
				m := a.SyncV2
				m.wakeup = w
				m.pollInterval = syncv2.DefaultForegroundPollInterval
				m.NotifyPlaybackEvent("heartbeat")
				time.Sleep(time.Minute)
				synctest.Wait()
				if cloud.pages.Load() != 0 {
					t.Fatal("heartbeat connected")
				}
				switch tc.event {
				case "quick":
					m.NotifyQuickChange()
				case syncv2.PlaybackBackground:
					m.NotifyQuickChange()
					m.background()
				default:
					m.NotifyPlaybackEvent(tc.event)
				}
				if tc.delay > 0 {
					time.Sleep(tc.delay - time.Millisecond)
					synctest.Wait()
					if cloud.pages.Load() != 0 {
						t.Fatal("connected before debounce expired")
					}
					time.Sleep(time.Millisecond)
				}
				synctest.Wait()
				if cloud.pages.Swap(0) == 0 {
					t.Fatalf("did not connect: %+v", m.Status())
				}
				if tc.event == syncv2.PlaybackBackground {
					time.Sleep(time.Minute)
					synctest.Wait()
					if w.starts != 0 || cloud.pages.Load() != 0 {
						t.Fatal("background reconnect restarted foreground work")
					}
				}
			})
		})
	}
}

func TestSyncV2NowPlayingCrossDeviceAndContinueWatching(t *testing.T) {
	ctx := t.Context()
	backend := &countedCloudKit{MemoryCloudKitBackend: syncv2.NewMemoryCloudKitBackend()}
	a, b := newSyncV2App(t, backend), newSyncV2App(t, backend)
	a.SyncV2.device.Name = "MacBook Pro"
	b.SyncV2.device.Name = "iPhone 16 Pro"

	// Seed a shared NAS source with a movie (film-0000-file) and series episode (episode-00000-file).
	seedSyncLibrary(t, a, 1, 1)
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))

	// Put a newer non-playing watch progress on film-0000-file so episode-00000-file would normally sort second.
	now := time.Now()
	checkPluginE2E(t, b.LibraryDB.PutWatchProgress(ctx, library.WatchProgress{
		MediaKey: "film-0000-file", PositionSec: 300, DurationSec: 5400, LastPlayedAt: now.Add(time.Minute), UpdatedAt: now,
	}))
	checkPluginE2E(t, b.LibraryDB.PutWatchProgress(ctx, library.WatchProgress{
		MediaKey: "episode-00000-file", PositionSec: 600, DurationSec: 2700, LastPlayedAt: now.Add(-time.Hour), UpdatedAt: now,
	}))

	// Device A starts playing episode-00000-file (portable key).
	checkPluginE2E(t, a.SyncV2.UpdateNowPlaying(ctx, &syncv2.NowPlayingPayload{
		MediaKey:    "episode-00000-file",
		MediaID:     "series-000",
		EpisodeID:   "episode-00000",
		PositionSec: 600,
		DurationSec: 2700,
		UpdatedAt:   now.UnixMilli(),
	}))
	// Identical steady-playback update must be a no-op (zero extra outbox writes).
	pendingAfterStart, err := a.LibraryDB.CountSyncOutbox(ctx)
	checkPluginE2E(t, err)
	if pendingAfterStart != 1 {
		t.Fatalf("pending outbox after start = %d, want 1", pendingAfterStart)
	}
	checkPluginE2E(t, a.SyncV2.UpdateNowPlaying(ctx, &syncv2.NowPlayingPayload{
		MediaKey:    "episode-00000-file",
		MediaID:     "series-000",
		EpisodeID:   "episode-00000",
		PositionSec: 650,
		DurationSec: 2700,
		UpdatedAt:   now.Add(50 * time.Second).UnixMilli(),
	}))
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))

	remote := b.SyncV2.ActiveRemotePlaybacks()
	if len(remote) != 1 || remote[0].MediaKey != "episode-00000-file" || remote[0].DeviceName != "MacBook Pro" {
		t.Fatalf("Device B ActiveRemotePlaybacks = %+v, want episode-00000-file on MacBook Pro", remote)
	}

	// Device B's ContinueWatching must mark episode-00000-file as playing on MacBook Pro and sort it first.
	wlB := welcomeLibrary{welcomeBridge{app: b}}
	cont := wlB.ContinueWatching()
	if len(cont) < 2 {
		t.Fatalf("Device B ContinueWatching len = %d, want >= 2: %+v", len(cont), cont)
	}
	if cont[0].ID != "episode-00000-file" || !cont[0].IsPlaying || cont[0].PlayingDeviceSummary() != "MacBook Pro" {
		t.Fatalf("Device B ContinueWatching[0] = %+v, want episode-00000-file playing on MacBook Pro", cont[0])
	}
	if cont[1].IsPlaying {
		t.Fatalf("Device B ContinueWatching[1] should not be playing: %+v", cont[1])
	}

	// Offline .beebackup export must exclude ephemeral now_playing state.
	backupPath := filepath.Join(t.TempDir(), "test.beebackup")
	material := syncv2.BackupKeyMaterial{Passphrase: "backup-pass"}
	checkPluginE2E(t, b.SyncV2.ExportBackupToPath(ctx, backupPath, material))
	c := newSyncV2App(t, syncv2.NewMemoryCloudKitBackend())
	checkPluginE2E(t, c.SyncV2.ImportBackupFromPath(ctx, backupPath, material))
	if got := c.SyncV2.ActiveRemotePlaybacks(); len(got) != 0 {
		t.Fatalf("imported backup must not restore ephemeral now_playing, got %+v", got)
	}

	// Non-portable local file paths must never be synced to cloud (clears active cloud session).
	checkPluginE2E(t, a.SyncV2.UpdateNowPlaying(ctx, &syncv2.NowPlayingPayload{
		MediaKey:  "/Users/demo/Movies/private.mkv",
		UpdatedAt: now.UnixMilli(),
	}))
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	if got := b.SyncV2.ActiveRemotePlaybacks(); len(got) != 0 {
		t.Fatalf("local path should clear/not publish remote now_playing, got %+v", got)
	}

	// Verify local active playback on Device A shows locally while playing AND paused,
	// and clears when playback stops/closes.
	core := a.Players.NewPlayerCore()
	core.Info.Update(func(s *player.Snapshot) {
		s.State = model.StatePlaying
		s.MediaKey = "film-0000-file"
		s.Position = 120
		s.Duration = 5400
	})
	wlA := welcomeLibrary{welcomeBridge{app: a}}
	localCont := wlA.ContinueWatching()
	if len(localCont) == 0 || localCont[0].ID != "film-0000-file" || !localCont[0].IsPlaying || localCont[0].PlayingDeviceSummary() != "MacBook Pro" {
		t.Fatalf("Device A local ContinueWatching[0] = %+v, want film-0000-file playing on MacBook Pro", localCont)
	}
	core.Info.SetState(model.StatePaused)
	localWhilePaused := wlA.ContinueWatching()
	if len(localWhilePaused) == 0 || localWhilePaused[0].ID != "film-0000-file" || !localWhilePaused[0].IsPlaying || localWhilePaused[0].PlayingDeviceSummary() != "MacBook Pro" {
		t.Fatalf("paused item should keep showing IsPlaying on MacBook Pro, got: %+v", localWhilePaused)
	}
	core.Info.SetState(model.StateStopping)
	core.Info.SetState(model.StateIdle)
	localAfterStop := wlA.ContinueWatching()
	for _, it := range localAfterStop {
		if it.IsPlaying {
			t.Fatalf("stopped item should not show IsPlaying: %+v", it)
		}
	}
}

func TestSyncV2AIMemories(t *testing.T) {
	backend := syncv2.NewMemoryCloudKitBackend()
	a, b := newSyncV2App(t, backend), newSyncV2App(t, backend)
	ctx := t.Context()

	// Device A creates two AI memories (Device B has never opened Agent yet).
	svcA, err := a.EnsureAgent()
	checkPluginE2E(t, err)
	m1, err := svcA.SaveMemory(ctx, harness.Memory{Category: "subtitle", Key: "language", Content: "Prefer Japanese audio with Chinese subtitles"})
	checkPluginE2E(t, err)
	_, err = svcA.SaveMemory(ctx, harness.Memory{Category: "viewing", Key: "genre", Content: "Likes sci-fi and anime"})
	checkPluginE2E(t, err)

	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))

	// Device B receives both memories and enabled state.
	svcB := b.Agent()
	if svcB == nil {
		t.Fatal("expected Device B agent to be initialized on incoming AI memory")
	}
	rowsB, err := svcB.ListMemories(ctx)
	checkPluginE2E(t, err)
	if len(rowsB) != 2 {
		t.Fatalf("Device B memories len = %d, want 2: %+v", len(rowsB), rowsB)
	}
	byKey := func(rows []harness.Memory) map[string]string {
		out := map[string]string{}
		for _, r := range rows {
			out[r.Category+"\t"+r.Key] = r.Content
		}
		return out
	}
	gotB := byKey(rowsB)
	if gotB["subtitle\tlanguage"] != "Prefer Japanese audio with Chinese subtitles" || gotB["viewing\tgenre"] != "Likes sci-fi and anime" {
		t.Fatalf("Device B memories mismatch: %+v", gotB)
	}

	// No echo loop: a follow-up sync produces zero new batches.
	beforeBatches, err := backend.ListRecords(ctx, syncv2.RecordBatch)
	checkPluginE2E(t, err)
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	afterBatches, err := backend.ListRecords(ctx, syncv2.RecordBatch)
	checkPluginE2E(t, err)
	if len(afterBatches) != len(beforeBatches) {
		t.Fatalf("unexpected echo batches: before=%d after=%d", len(beforeBatches), len(afterBatches))
	}

	// Device B edits content, deletes one memory, and toggles memory off.
	for _, r := range rowsB {
		switch r.Key {
		case "language":
			r.Content = "Prefer bilingual zh/ja subtitles"
			_, err = svcB.SaveMemory(ctx, r)
			checkPluginE2E(t, err)
		case "genre":
			checkPluginE2E(t, svcB.DeleteMemory(ctx, r.ID))
		}
	}
	checkPluginE2E(t, svcB.SetMemoryEnabled(ctx, false))
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))

	rowsA, err := svcA.ListMemories(ctx)
	checkPluginE2E(t, err)
	if len(rowsA) != 1 || rowsA[0].ID != m1.ID || rowsA[0].Content != "Prefer bilingual zh/ja subtitles" {
		t.Fatalf("Device A memories after update/delete = %+v", rowsA)
	}
	enabledA, err := svcA.MemoryEnabled(ctx)
	checkPluginE2E(t, err)
	if enabledA {
		t.Fatal("expected Device A memory enabled=false after sync")
	}

	// Renaming category/key on Device A deletes the old key and creates the new one on Device B.
	renamed := rowsA[0]
	renamed.Category, renamed.Key = "interaction", "subtitles"
	_, err = svcA.SaveMemory(ctx, renamed)
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))

	rowsB, err = svcB.ListMemories(ctx)
	checkPluginE2E(t, err)
	if len(rowsB) != 1 || rowsB[0].Category != "interaction" || rowsB[0].Key != "subtitles" || rowsB[0].Content != "Prefer bilingual zh/ja subtitles" {
		t.Fatalf("Device B memories after rename = %+v", rowsB)
	}

	// Concurrent creation of the same (category, key) on both devices converges without UNIQUE error.
	_, err = svcA.SaveMemory(ctx, harness.Memory{Category: "personal", Key: "city", Content: "Tokyo"})
	checkPluginE2E(t, err)
	_, err = svcB.SaveMemory(ctx, harness.Memory{Category: "personal", Key: "city", Content: "Osaka"})
	checkPluginE2E(t, err)
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))

	rowsA, err = svcA.ListMemories(ctx)
	checkPluginE2E(t, err)
	rowsB, err = svcB.ListMemories(ctx)
	checkPluginE2E(t, err)
	if byKey(rowsA)["personal\tcity"] != byKey(rowsB)["personal\tcity"] {
		t.Fatalf("concurrent memory conflict did not converge: A=%q B=%q", byKey(rowsA)["personal\tcity"], byKey(rowsB)["personal\tcity"])
	}

	// Invalid ai_memory ops are rejected.
	badOps := []syncv2.SyncOp{
		{Domain: syncv2.DomainSettings, Kind: "ai_memory", EntityKey: "no-tab", Payload: json.RawMessage(`{"category":"a","key":"b","content":"c"}`), HLC: b.SyncV2.clock.Now()},
		{Domain: syncv2.DomainSettings, Kind: "ai_memory", EntityKey: "other\tbad", Payload: json.RawMessage(`{"category":"other","key":"mismatch","content":"c"}`), HLC: b.SyncV2.clock.Now()},
		{Domain: syncv2.DomainSettings, Kind: "ai_memory", EntityKey: "other\timg", Payload: json.RawMessage(`{"category":"other","key":"img","content":"data:image/png;base64,AA=="}`), HLC: b.SyncV2.clock.Now()},
	}
	checkPluginE2E(t, b.SyncV2.ApplyOps(ctx, badOps))
	rowsB2, err := svcB.ListMemories(ctx)
	checkPluginE2E(t, err)
	if len(rowsB2) != len(rowsB) {
		t.Fatalf("invalid ai_memory ops were accepted: before=%d after=%d", len(rowsB), len(rowsB2))
	}

	// Encrypted .beebackup export/import preserves AI memories and enabled state.
	backupPath := filepath.Join(t.TempDir(), "ai-memory.beebackup")
	material := syncv2.BackupKeyMaterial{Passphrase: "backup-pass"}
	checkPluginE2E(t, a.SyncV2.ExportBackupToPath(ctx, backupPath, material))
	c := newSyncV2App(t, syncv2.NewMemoryCloudKitBackend())
	checkPluginE2E(t, c.SyncV2.ImportBackupFromPath(ctx, backupPath, material))
	svcC := c.Agent()
	if svcC == nil {
		t.Fatal("expected Device C agent to be initialized by backup import")
	}
	rowsC, err := svcC.ListMemories(ctx)
	checkPluginE2E(t, err)
	if len(rowsC) != len(rowsA) || byKey(rowsC)["interaction\tsubtitles"] != "Prefer bilingual zh/ja subtitles" {
		t.Fatalf("Device C backup memories mismatch: %+v", rowsC)
	}
	enabledC, err := svcC.MemoryEnabled(ctx)
	checkPluginE2E(t, err)
	if enabledC {
		t.Fatal("expected Device C memory enabled=false after backup import")
	}
}

func TestSyncV2AgentSettingsAndExpandedPreferences(t *testing.T) {
	backend := syncv2.NewMemoryCloudKitBackend()
	a, b := newSyncV2App(t, backend), newSyncV2App(t, backend)
	ctx := t.Context()

	// Expanded portable preferences on Device A (AI model prefs, playback/subtitle/TV prefs).
	checkPluginE2E(t, a.Config.Set(config.KeyAgentModelPreferences, `{"default":"openai/gpt-5"}`))
	checkPluginE2E(t, a.Config.Set(config.KeyAutoSwitchToMusicMode, true))
	checkPluginE2E(t, a.Config.Set(config.KeyRecordPlaybackHistory, false))
	checkPluginE2E(t, a.Config.Set(config.KeyProtectBitmapSubPos, false))
	checkPluginE2E(t, a.Config.Set(config.KeyReplayGain, "album"))
	checkPluginE2E(t, a.Config.Set(config.KeyTVBackDoublePressExit, true))
	checkPluginE2E(t, a.Config.Set(config.KeyTVSwapConfirmBack, true))
	checkPluginE2E(t, a.Config.Set(config.KeyTVNavigationSounds, false))

	svcA, err := a.EnsureAgent()
	checkPluginE2E(t, err)

	// 1. Personal skill, skill preference, skill extraction.
	skillDoc := "---\nname: movie-club\ndescription: Movie club notes\n---\nSummarize themes and cinematography."
	checkPluginE2E(t, svcA.SaveSkill("movie-club", skillDoc))
	checkPluginE2E(t, svcA.SetSkillPref(ctx, harness.SkillPref{
		SkillName: "movie-club", Enabled: false, ShowInSidebar: true, SortOrder: 3,
	}))
	checkPluginE2E(t, svcA.SetSkillExtraction(harness.SkillExtraction{
		Enabled: false, MinToolCalls: 8, AutoSave: true,
	}))

	// 2. Default permission mode (set via thread permission update; threads themselves must NOT sync).
	threadA, err := svcA.CreateThread(ctx, "", "Local private chat")
	checkPluginE2E(t, err)
	checkPluginE2E(t, svcA.SetThreadPermissionMode(ctx, threadA.ID, harness.PermissionModeBypass))

	// 3. Keyless BYOK provider (synced via DomainSettings) + local CLI provider (must NOT sync).
	checkPluginE2E(t, svcA.SaveProvider(ctx, harness.ProviderConfig{
		ID: "ollama-local", Kind: harness.ProviderBYOK, PresetID: "ollama",
		Name: "Ollama", BaseURL: "http://192.168.1.10:11434/v1", ModelID: "qwen2.5", Enabled: true,
	}, ""))
	checkPluginE2E(t, svcA.SaveProvider(ctx, harness.ProviderConfig{
		ID: "cli-codex", Kind: harness.ProviderACPCLI, CLICommand: "/usr/local/bin/codex", Enabled: true,
	}, ""))

	// 4. Remote MCP servers: headerless (DomainSettings), authenticated (DomainSecrets), and local stdio (must NOT sync).
	checkPluginE2E(t, svcA.SaveMCPServer(ctx, harness.MCPServerConfig{
		ID: "remote-public", Name: "Public MCP", Transport: "http", Enabled: true,
		Config: map[string]any{"type": "http", "url": "https://mcp.example.test/public"},
	}))
	checkPluginE2E(t, svcA.SaveMCPServer(ctx, harness.MCPServerConfig{
		ID: "remote-auth", Name: "Auth MCP", Transport: "sse", Enabled: true,
		Config: map[string]any{
			"type":    "sse",
			"url":     "https://mcp.example.test/private",
			"headers": map[string]any{"X-Workspace": "studio-east-custom"},
		},
	}))
	checkPluginE2E(t, svcA.SaveMCPServer(ctx, harness.MCPServerConfig{
		ID: "local-stdio", Name: "Local Tool", Transport: "stdio", Enabled: true,
		Config: map[string]any{"type": "stdio", "command": "/usr/local/bin/my-mcp"},
	}))

	// Sync A -> B.
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))

	// Verify expanded preferences on B.
	if b.Config.String(config.KeyAgentModelPreferences) != `{"default":"openai/gpt-5"}` ||
		!b.Config.Bool(config.KeyAutoSwitchToMusicMode) ||
		b.Config.Bool(config.KeyRecordPlaybackHistory) ||
		b.Config.Bool(config.KeyProtectBitmapSubPos) ||
		b.Config.String(config.KeyReplayGain) != "album" ||
		!b.Config.Bool(config.KeyTVBackDoublePressExit) ||
		!b.Config.Bool(config.KeyTVSwapConfirmBack) ||
		b.Config.Bool(config.KeyTVNavigationSounds) {
		t.Fatal("expanded portable preferences did not sync to Device B")
	}

	svcB := b.Agent()
	if svcB == nil {
		t.Fatal("expected Device B agent to be initialized")
	}

	// Verify chat threads did NOT sync.
	threadsB, err := svcB.Store.ListHistory(ctx)
	checkPluginE2E(t, err)
	if len(threadsB) != 0 {
		t.Fatalf("chat history must not sync, got %+v", threadsB)
	}

	// Verify skill, skill pref, skill extraction, default permission mode on B.
	gotSkill, err := svcB.ReadPersonalSkill("movie-club")
	checkPluginE2E(t, err)
	if gotSkill != skillDoc {
		t.Fatalf("Device B skill = %q, want %q", gotSkill, skillDoc)
	}
	prefsB, err := svcB.ListSkillPrefs(ctx)
	checkPluginE2E(t, err)
	var movieClubPref *harness.SkillPref
	for i := range prefsB {
		if prefsB[i].SkillName == "movie-club" {
			movieClubPref = &prefsB[i]
			break
		}
	}
	if movieClubPref == nil || movieClubPref.Enabled || !movieClubPref.ShowInSidebar || movieClubPref.SortOrder != 3 {
		t.Fatalf("Device B movie-club skill pref = %+v (all=%+v)", movieClubPref, prefsB)
	}
	if ext := svcB.SkillExtraction(); ext.Enabled || ext.MinToolCalls != 8 || !ext.AutoSave {
		t.Fatalf("Device B skill extraction = %+v", ext)
	}
	modeB, setB, err := svcB.DefaultPermissionModeState(ctx)
	checkPluginE2E(t, err)
	if !setB || modeB != harness.PermissionModeBypass {
		t.Fatalf("Device B default permission mode = (%q, %v), want (bypass, true)", modeB, setB)
	}

	// Verify keyless BYOK synced and CLI provider did NOT sync.
	providersB, err := svcB.ListProviders(ctx)
	checkPluginE2E(t, err)
	if len(providersB) != 1 || providersB[0].ID != "ollama-local" || providersB[0].ModelID != "qwen2.5" {
		t.Fatalf("Device B providers = %+v, want only ollama-local", providersB)
	}

	// Verify remote MCP servers synced and local stdio did NOT sync.
	serversB, err := svcB.ListMCPServers(ctx)
	checkPluginE2E(t, err)
	byServer := map[string]harness.MCPServerConfig{}
	for _, s := range serversB {
		byServer[s.ID] = s
	}
	if len(byServer) != 2 || byServer["remote-public"].ID == "" || byServer["remote-auth"].ID == "" {
		t.Fatalf("Device B MCP servers = %+v, want remote-public and remote-auth only", serversB)
	}
	if _, ok := byServer["local-stdio"]; ok {
		t.Fatal("local stdio MCP server must not sync")
	}
	authCfg, remote, hasHeaders := harness.RemoteMCPServer(byServer["remote-auth"])
	if !remote || !hasHeaders || authCfg.Headers["X-Workspace"] != "studio-east-custom" {
		t.Fatalf("Device B remote-auth MCP config mismatch: %+v", authCfg)
	}

	// Verify MCP custom headers are NEVER present in DomainSettings batches.
	records, err := backend.ListRecords(ctx, syncv2.RecordBatch)
	checkPluginE2E(t, err)
	keys := syncTestKeys(t, a)
	for _, record := range records {
		var batch syncv2.DeltaBatch
		checkPluginE2E(t, json.Unmarshal(record.Data, &batch))
		if batch.Domain != syncv2.DomainSettings {
			continue
		}
		raw, err := syncv2.OpenEnvelope(&keys, batch.Envelope)
		checkPluginE2E(t, err)
		for _, forbidden := range []string{"studio-east-custom", "local-stdio", "cli-codex", "Local private chat"} {
			if bytes.Contains(raw, []byte(forbidden)) {
				t.Fatalf("forbidden data %q leaked into DomainSettings batch", forbidden)
			}
		}
	}

	// No echo loop on follow-up sync.
	beforeBatches, err := backend.ListRecords(ctx, syncv2.RecordBatch)
	checkPluginE2E(t, err)
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))
	afterBatches, err := backend.ListRecords(ctx, syncv2.RecordBatch)
	checkPluginE2E(t, err)
	if len(afterBatches) != len(beforeBatches) {
		t.Fatalf("unexpected echo batches: before=%d after=%d", len(beforeBatches), len(afterBatches))
	}

	// Deletions on Device B propagate cleanly to Device A.
	checkPluginE2E(t, svcB.DeleteSkill("movie-club"))
	checkPluginE2E(t, svcB.DeleteProvider(ctx, "ollama-local"))
	checkPluginE2E(t, svcB.DeleteMCPServer(ctx, "remote-public"))
	checkPluginE2E(t, svcB.DeleteMCPServer(ctx, "remote-auth"))
	checkPluginE2E(t, b.SyncV2.SyncNow(ctx))
	checkPluginE2E(t, a.SyncV2.SyncNow(ctx))

	if _, err := svcA.ReadPersonalSkill("movie-club"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected movie-club skill deleted on A, err=%v", err)
	}
	providersA, err := svcA.ListProviders(ctx)
	checkPluginE2E(t, err)
	if len(providersA) != 1 || providersA[0].ID != "cli-codex" {
		t.Fatalf("expected only local cli-codex left on A, got %+v", providersA)
	}
	serversA, err := svcA.ListMCPServers(ctx)
	checkPluginE2E(t, err)
	if len(serversA) != 1 || serversA[0].ID != "local-stdio" {
		t.Fatalf("expected only local-stdio left on A, got %+v", serversA)
	}
}
