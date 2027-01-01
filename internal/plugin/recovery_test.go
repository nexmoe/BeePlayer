package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRecoverablePluginUpdates(t *testing.T) {
	const id = "example.movie"
	opts := InstanceOptions{BeePlayerVersion: "2.0", DataDir: t.TempDir()}
	install := func(t *testing.T, m *Manager, id, version, fields, script string) *ManagedPlugin {
		t.Helper()
		p, _, err := m.InstallOrUpgradePackage(lifecycleArchive(t, id, version, fields, script))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	t.Run("user automatically recovers a database and preferences after interrupted activation", func(t *testing.T) {
		// Given a real WAL-backed database and a saved preference.
		dir := t.TempDir()
		m := testManager(t, dir, opts)
		const fields = `,"permissions":["storage-db"]`
		install(t, m, id, "1.0", fields, `globalThis.note=beeplayer.preferences.get("note")`)
		db, err := m.GlobalInstance(id).openDB()
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(t.Context(), "CREATE TABLE marks (title TEXT)"); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(t.Context(), "INSERT INTO marks VALUES ('saved')"); err != nil {
			t.Fatal(err)
		}
		mustEval(t, m.GlobalInstance(id), `beeplayer.preferences.set("note","v1");beeplayer.preferences.sync()`)
		install(t, m, id, "2.0", fields+`,"activationEvents":["onPlayerOpen"]`, "")
		tx, err := m.readUpdate(id)
		if err != nil {
			t.Fatal(err)
		}
		if err = m.writeUpdate(tx, "activating"); err != nil {
			t.Fatal(err)
		}
		db, err = OpenPluginDB(t.Context(), filepath.Join(m.updateData(id, tx.NextAPI), "store.sqlite"), 0)
		if err != nil {
			t.Fatal(err)
		}
		_, execErr := db.Exec(t.Context(), "DROP TABLE marks")
		if err = errors.Join(execErr, db.Close()); err != nil {
			t.Fatal(err)
		}
		if err = writeJSON(m.preferencePath(id), map[string]string{"note": "v2"}); err != nil {
			t.Fatal(err)
		}
		if err = m.Close(); err != nil {
			t.Fatal(err)
		}
		after := testManager(t, dir, opts)
		// Then both kinds of persisted data return and the previous version runs again.
		db, err = after.GlobalInstance(id).openDB()
		if err != nil {
			t.Fatal(err)
		}
		rows, err := db.Query(t.Context(), "SELECT title FROM marks")
		if err != nil || len(rows) != 1 || rows[0]["title"] != "saved" || mustEval(t, after.GlobalInstance(id), "note") != "v1" {
			t.Fatalf("restore failed %v %v", rows, err)
		}
	})
	t.Run("user keeps a running client when a provider changes its exported service", func(t *testing.T) {
		// Given a running client bound to a provider API.
		m := testManager(t, t.TempDir(), opts)
		install(t, m, id, "1.0", "", `beeplayer.extensions.exportAPI("1.0",{async play(){return 7}});globalThis.draft=""`)
		install(t, m, "example.client", "1.0", `,"dependencies":{"example.movie":"^1"}`, `globalThis.svc=beeplayer.extensions.requireAPI("example.movie","^1")`)
		mustEval(t, m.GlobalInstance(id), `draft="not yet saved"`)
		// When a matching package version exports an incompatible API.
		_, _, err := m.InstallOrUpgradePackage(lifecycleArchive(t, id, "1.1", "", `beeplayer.extensions.exportAPI("2.0",{async play(){return 0}})`))
		// Then the original generation and its in-memory session survive.
		if err == nil || !m.Active("example.client") || m.Plugin(id).Manifest.Version != "1.0" || mustEval(t, m.GlobalInstance(id), "draft") != "not yet saved" {
			t.Fatal("provider binding broken")
		}
	})
	t.Run("user approval follows the selected bytes and current installation", func(t *testing.T) {
		// Given a candidate expanding network access.
		m := testManager(t, t.TempDir(), opts)
		install(t, m, id, "1.0", "", `globalThis.live=true`)
		archive := lifecycleArchive(t, id, "1.1", `,"permissions":["network-request"],"allowedDomains":["example.org"]`, `globalThis.valid=true`)
		sum, err := packageSHA256(archive)
		if err != nil {
			t.Fatal(err)
		}
		approval := ApplyOptions{Approved: true, ExpectedID: id, ExpectedVersion: "1.1", Digest: sum, InstalledDigest: m.InstalledDigest(id)}
		// When the file or target generation changes, the same approval is stale.
		other := lifecycleArchive(t, id, "1.1", "", `throw Error("wrong file")`)
		if _, _, err = m.ApplyPackage(other, approval); !errors.Is(err, ErrPackageMismatch) {
			t.Fatal(err)
		}
		if err = m.Reload(id); err != nil {
			t.Fatal(err)
		}
		if _, _, err = m.ApplyPackage(archive, approval); !errors.Is(err, ErrPlanChanged) {
			t.Fatal(err)
		}
		// Then the explicit new approval applies the selected package.
		approval.InstalledDigest = m.InstalledDigest(id)
		if _, _, err = m.ApplyPackage(archive, approval); err != nil {
			t.Fatal(err)
		}
		if mustEval(t, m.GlobalInstance(id), "valid") != true {
			t.Fatal("approval did not apply")
		}
	})
	t.Run("user recovers after interruption between filesystem renames", func(t *testing.T) {
		// Given a durable journal where the first rename has completed.
		dir := t.TempDir()
		m := testManager(t, dir, opts)
		old := install(t, m, id, "1.0", "", `globalThis.live=true`)
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		next := old.snapshot()
		next.Manifest.Version = "1.1"
		tx, err := m.beginUpdate(old, next, "broken")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Rename(old.Root, filepath.Join(tx.work, "replaced")); err != nil {
			t.Fatal(err)
		}
		// When restarting on the incomplete disk layout.
		after := testManager(t, dir, opts)
		// Then discovery sees the known working package.
		if !after.Active(id) || after.RestoredVersion(id) != "1.0" || mustEval(t, after.GlobalInstance(id), "live") != true {
			t.Fatal("failed to recover interrupted update")
		}
	})
	t.Run("user retains previous settings when a new installation fails on its first use", func(t *testing.T) {
		// Given preferences left by a prior uninstall and a newly installed lazy package.
		dir := t.TempDir()
		m := testManager(t, dir, opts)
		if err := writeJSON(m.preferencePath(id), map[string]string{"note": "untouched"}); err != nil {
			t.Fatal(err)
		}
		install(t, m, id, "1.0", `,"activationEvents":["onPlayerOpen"]`, `beeplayer.preferences.set("note","changed");beeplayer.preferences.sync();throw Error("invalid package")`)
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		// When the first activation fails after restart.
		after := testManager(t, dir, opts)
		if err := after.TriggerActivation("onPlayerOpen"); err == nil {
			t.Fatal("expected startup error")
		}
		// Then there is no broken registration and the user's original preferences survive.
		b, err := os.ReadFile(after.preferencePath(id))
		if err != nil || string(b) != `{"note":"untouched"}` || after.Plugin(id) != nil {
			t.Fatalf("cleanup failed %s %v", b, err)
		}
	})
	t.Run("user unblocks an installed plugin by installing its dependency", func(t *testing.T) {
		dir := t.TempDir()
		const client = "example.client"
		installV2(t, dir, client, `,"dependencies":{"example.movie":"*"}`, `globalThis.live=true`)
		m := testManager(t, dir, opts)
		if m.State(client) != StateFaulted || m.Plugin(client).Compatibility.Status != "blocked" {
			t.Fatal("missing dependency did not block activation")
		}
		install(t, m, id, "1.0", "", `globalThis.live=true`)
		if !m.Active(client) {
			t.Fatal("consumer did not resume")
		}
	})
	t.Run("startup recovery rejects a changed backup", func(t *testing.T) {
		dir := t.TempDir()
		m := testManager(t, dir, opts)
		install(t, m, id, "1.0", "", "")
		next := install(t, m, id, "2.0", `,"activationEvents":["onPlayerOpen"]`, "")
		tx, err := m.readUpdate(id)
		if err != nil {
			t.Fatal(err)
		}
		if err = m.writeUpdate(tx, "activating"); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(tx.work, "original", "bundle", "main.js"), []byte("throw Error()"), 0600); err != nil {
			t.Fatal(err)
		}
		if err = m.Close(); err != nil {
			t.Fatal(err)
		}
		after := testManager(t, dir, opts)
		issues := after.DiscoveryIssues()
		if len(issues) != 1 || issues[0].Code != "ERR_RECOVERY_FAILED" || after.Plugin(id) != nil {
			t.Fatalf("changed snapshot was accepted: %+v", issues)
		}
		if v, err := readBundleManifest(next.Root); err != nil || v.Version != "2.0" {
			t.Fatalf("installed files changed: %+v, %v", v, err)
		}
	})
	t.Run("user can revoke a development reload by changing the reviewed code", func(t *testing.T) {
		// Given a linked checkout requesting a wider network scope.
		dir, checkout := t.TempDir(), t.TempDir()
		root := installV2(t, checkout, id, `,"permissions":["network-request"],"allowedDomains":["api.example.org"]`, `globalThis.build="old"`)
		m := testManager(t, dir, opts)
		if _, err := m.LoadDevelopment(root); err != nil {
			t.Fatal(err)
		}
		installV2(t, checkout, id, `,"permissions":["network-request"],"allowedDomains":["*.example.org"]`, `globalThis.build="reviewed"`)
		m.SetOptions(func(o *InstanceOptions) {
			o.ReviewPermissions = func(_ string, diff PermissionDiff) bool {
				if len(diff.AddedDomains) != 1 {
					t.Fatal(diff)
				}
				if err := os.WriteFile(filepath.Join(root, "main.js"), []byte(`globalThis.build="changed"`), 0600); err != nil {
					t.Fatal(err)
				}
				return true
			}
		})
		// When the developer edits the entry while review is open.
		if err := m.Reload(id); err == nil {
			t.Fatal("stale approval accepted")
		}
		// Then the old code keeps running and no silent escalation occurs on restart.
		if mustEval(t, m.GlobalInstance(id), "build") != "old" {
			t.Fatal("unreviewed checkout published")
		}
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		if after := testManager(t, dir, opts); after.Active(id) {
			t.Fatal("startup bypassed review")
		}
	})
}
