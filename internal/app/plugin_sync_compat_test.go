package app

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/review/store"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin/cast"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
)

func TestSyncV2PluginCompatibility(t *testing.T) {
	t.Run("unavailable bundled Cast does not interrupt iCloud sync", func(t *testing.T) {
		ctx := t.Context()
		cloud := &quietCloudKit{MemoryCloudKitBackend: syncv2.NewMemoryCloudKitBackend()}
		sender, receiver := newSyncV2App(t, cloud), newSyncV2App(t, cloud)
		// Model a host without the Cast companion using the real package and installer.
		receiver.Plugins.SetOptions(func(opts *plugin.InstanceOptions) { opts.UI = nil })
		if slices.Contains(receiver.Plugins.HostProfile().Capabilities, "store.cast@1") {
			t.Fatal("receiver unexpectedly supports Cast")
		}
		_, err := sourceplugin.Store().InstallBundled(ctx, cast.ID, sender.Plugins)
		checkPluginE2E(t, err)
		clip := store.Clip{ID: "clip", SourceID: "nas", Path: "video.mkv", Notes: "Synced alongside Cast"}
		reviews, err := sender.EnsureReviewService().Store()
		checkPluginE2E(t, err)
		checkPluginE2E(t, reviews.UpsertClip(ctx, clip))
		checkPluginE2E(t, sender.SyncV2.SyncNow(ctx))

		checkPluginE2E(t, receiver.Config.Set(config.KeyAudioLanguage, "por"))
		checkPluginE2E(t, receiver.SyncV2.SyncNow(ctx))
		if p := receiver.Plugins.Plugin(cast.ID); p != nil {
			t.Fatal("installed Cast on a host without its required capabilities")
		}
		reviews, err = receiver.EnsureReviewService().Store()
		checkPluginE2E(t, err)
		got, err := reviews.GetClip(ctx, clip.ID)
		checkPluginE2E(t, err)
		if got.Notes != clip.Notes {
			t.Fatalf("review clip did not sync: %+v", got)
		}
		if st := receiver.SyncV2.Status(); st.LastError != "" || st.Syncing || st.PendingCount != 0 || len(st.Devices) != 2 {
			t.Fatalf("unexpected sync status: %+v", st)
		}
		checkPluginE2E(t, sender.SyncV2.SyncNow(ctx))
		if sender.Config.String(config.KeyAudioLanguage) != "por" {
			t.Fatal("receiver's pending setting did not sync")
		}
		if p := sender.Plugins.Plugin(cast.ID); p == nil || !p.Available() {
			t.Fatal("receiver changed the sender's Cast installation")
		}
	})

	for _, tt := range []struct{ name, requirements, entry string }{
		{"ungranted optional permission", `"optionalPermissions":["downloads"],"hostCapabilities":{"optional":["downloads.enqueue@1"]}`, `beeplayer.downloads.list()`},
		{"unlisted network domain", `"permissions":["network-request"],"allowedDomains":["allowed.invalid"]`, `beeplayer.http.get("https://blocked.invalid")`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const id = "org.example.permission-denied"
			dir := t.TempDir()
			info := `{"identifier":"` + id + `","name":"Permission test","version":"1.0.0","author":{"name":"Test"},"beeplayerApiVersion":2,"entry":"main.js","minBeePlayerVersion":"` + plugin.CapabilityHostVersion + `",` + tt.requirements + `}`
			var buf bytes.Buffer
			z := zip.NewWriter(&buf)
			for name, body := range map[string]string{"Info.json": info, "main.js": tt.entry} {
				w, err := z.Create(name)
				checkPluginE2E(t, err)
				_, err = w.Write([]byte(body))
				checkPluginE2E(t, err)
			}
			checkPluginE2E(t, z.Close())
			archive := filepath.Join(t.TempDir(), "denied.beeplugin")
			checkPluginE2E(t, os.WriteFile(archive, buf.Bytes(), 0600))
			plugins, err := plugin.NewManager(dir, plugin.InstanceOptions{})
			checkPluginE2E(t, err)
			t.Cleanup(func() { checkPluginE2E(t, plugins.Close()) })
			catalog := plugin.StoreClient{
				BundledEntries:  []plugin.StoreEntry{{ID: id, Name: "Permission test", Version: "1.0.0", Bundle: "denied.beeplugin"}},
				BundledPackages: fstest.MapFS{"denied.beeplugin": {Data: buf.Bytes()}},
			}
			_, _, err = catalog.InstallOrUpgradeBundled(t.Context(), id, plugins)
			if err != nil && !isLocalPluginRestoreRefusal(err) {
				t.Fatalf("unexpected error: %v", err)
			}
			if plugins.Plugin(id) != nil || len(plugins.GrantedPermissions(id)) != 0 {
				t.Fatal("sync installed the refused plugin or granted it permission")
			}
		})
	}

	t.Run("an installed incompatible plugin still receives portable preferences", func(t *testing.T) {
		dir := t.TempDir()
		const id = "org.example.unavailable"
		installV2(t, dir, id, false, map[string]any{
			"minBeePlayerVersion": plugin.CapabilityHostVersion,
			"hostCapabilities":    map[string]any{"required": []string{"future.video@2"}},
			"settingsSchema":      json.RawMessage(`{"sections":[{"title":"General","items":[{"key":"style","type":"input","title":"Style","syncable":true}]}]}`),
		}, "throw new Error('must not execute')")
		a := v2App(t, dir)
		checkPluginE2E(t, a.ensureMediaPlatform())
		checkPluginE2E(t, a.Plugins.SetInstallOrigin(id, plugin.OriginStore))
		data, err := json.Marshal(syncPlugin{ID: id, Source: "store", Version: "2.0.0", Preferences: map[string]any{"style": "contrast"}})
		checkPluginE2E(t, err)
		checkPluginE2E(t, a.SyncV2.applyPlugin(t.Context(), syncv2.SyncOp{EntityKey: id, Domain: syncv2.DomainPluginsReview, Payload: data}))
		p := a.Plugins.Plugin(id)
		if p.Available() || p.Compatibility.Status != "blocked" || a.Plugins.GlobalInstance(id) != nil {
			t.Fatal(p)
		}
		prefs, err := a.Plugins.PreferencesSnapshot(id)
		checkPluginE2E(t, err)
		if prefs["style"] != "contrast" {
			t.Fatalf("portable preference did not sync: %v", prefs)
		}
	})
}

func TestLocalPluginRestoreRefusal(t *testing.T) {
	approval := fmt.Errorf("plugin install: %w", plugin.ErrApprovalRequired)
	refusal := errors.Join(approval, plugin.PermissionError("plugin permission denied"))
	if !isLocalPluginRestoreRefusal(refusal) {
		t.Fatal("plugin approval and permission refusals stopped sync")
	}
	rollback := &fs.PathError{Op: "rename", Path: ".updates", Err: fs.ErrPermission}
	if isLocalPluginRestoreRefusal(errors.Join(refusal, rollback)) {
		t.Fatal("sync ignored a failed rollback")
	}
}
