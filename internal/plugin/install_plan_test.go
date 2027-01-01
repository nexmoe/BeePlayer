package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

const cinemaID = "org.example.cinema"

func cinema(version string) Manifest {
	return Manifest{Identifier: cinemaID, Name: "Cinema", Entry: "main.js", GlobalEntry: "main.js", ActivationEvents: []string{"onStartup"}, BeePlayerAPIVersion: 2, Author: Author{Name: "Test"}, Version: version, Features: map[string]Feature{"browse": {Title: "Browse", Requires: []string{}}}}
}

func planFixture(t *testing.T, v Manifest, script string) string {
	t.Helper()
	d := t.TempDir()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(d, "Info.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(d, v.Entry), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), v.Identifier+PackageExtension)
	if err = PackPlugin(d, path); err != nil {
		t.Fatal(err)
	}
	return path
}

func reviewedLocal(t *testing.T, m *Manager, file string) *InstallPlan {
	t.Helper()
	p, err := PrepareLocal(file, m)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

type releaseServer struct {
	store    StoreClient
	mu       sync.Mutex
	list     []StoreEntry
	archives map[string][]byte
}

func newReleaseServer(t *testing.T) *releaseServer {
	t.Helper()
	r := &releaseServer{archives: map[string][]byte{}}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		switch req.URL.Path {
		case "/index":
			_ = json.NewEncoder(w).Encode(r.list)
		case "/retry":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			if data, ok := r.archives[req.URL.Path]; ok {
				_, _ = w.Write(data)
			} else {
				http.NotFound(w, req)
			}
		}
	}))
	t.Cleanup(srv.Close)
	r.store = StoreClient{URL: srv.URL + "/index", Client: srv.Client()}
	return r
}

func (r *releaseServer) publish(t *testing.T, v Manifest, js string) {
	t.Helper()
	archive := planFixture(t, v, js)
	preview, err := InspectPackage(archive)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	path := fmt.Sprintf("/%s-%s.beeplugin", v.Identifier, v.Version)
	r.archives[path] = data
	release := StoreRelease{Version: v.Version, URL: r.store.URL[:len(r.store.URL)-6] + path, SHA256: preview.SHA256, Manifest: &preview.Manifest}
	for i, e := range r.list {
		if e.ID == v.Identifier {
			r.list[i].Releases = append(r.list[i].Releases, release)
			return
		}
	}
	r.list = append(r.list, StoreEntry{ID: v.Identifier, Name: v.Name, Official: true, Releases: []StoreRelease{release}})
}

func (r *releaseServer) first(t *testing.T, m *Manager) *InstallPlan {
	t.Helper()
	entries, err := r.store.Fetch(t.Context())
	if err != nil || len(entries) == 0 {
		t.Fatal(entries, err)
	}
	plan, err := r.store.Prepare(t.Context(), entries[0], m)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plan.Close)
	return plan
}

func TestInstallPlan(t *testing.T) {
	t.Run("user confirms the reviewed version only and keeps a session when the selected file changes", func(t *testing.T) {
		// Given a working plugin with narrow network access.
		m := testManager(t, t.TempDir(), InstanceOptions{})
		old := cinema("1.0.0")
		old.Permissions = []string{PermissionNetwork}
		old.AllowedDomains = []string{"*.media.example"}
		p := reviewedLocal(t, m, planFixture(t, old, "globalThis.saved=1"))
		if _, _, err := p.Apply(t.Context(), false); !errors.Is(err, ErrApprovalRequired) {
			t.Fatal(err)
		}
		if _, _, err := p.Apply(t.Context(), true); err != nil {
			t.Fatal(err)
		}
		before := m.GlobalInstance(cinemaID)
		// When a wider domain is approved after the file on disk changed.
		next := cinema("1.1.0")
		next.Permissions = old.Permissions
		next.AllowedDomains = []string{"*.sub.media.example", "video.media.example", "MEDIA.EXAMPLE.", "*.example"}
		path := planFixture(t, next, "globalThis.saved=2")
		plan := reviewedLocal(t, m, path)
		if !slices.Equal(plan.AddedDomains, []string{"MEDIA.EXAMPLE.", "*.example"}) {
			t.Fatal(plan.AddedDomains)
		}
		if err := os.WriteFile(path, []byte("different archive"), 0600); err != nil {
			t.Fatal(err)
		}
		_, _, err := plan.Apply(t.Context(), true)
		// Then no instance or version changes.
		if !errors.Is(err, ErrPackageMismatch) || before == nil || before != m.GlobalInstance(cinemaID) || m.Plugin(cinemaID).Manifest.Version != old.Version {
			t.Fatal(err)
		}
	})
	t.Run("user cancels a pending update then uninstalls the plugin while the next update waits", func(t *testing.T) {
		// Given an enabled plugin and an active playback session.
		m := testManager(t, t.TempDir(), InstanceOptions{})
		p := reviewedLocal(t, m, planFixture(t, cinema("1"), "42"))
		if _, _, err := p.Apply(t.Context(), true); err != nil {
			t.Fatal(err)
		}
		busy := true
		m.SetBusyCheck(func() bool { return busy })
		queue := func() {
			plan := reviewedLocal(t, m, planFixture(t, cinema("2"), "42"))
			_, _, err := plan.Apply(t.Context(), true)
			plan.Close()
			if !errors.Is(err, ErrUpdateQueued) || m.PendingUpdate(cinemaID) != "2" {
				t.Fatal(err)
			}
		}
		// When cancellation is followed by uninstalling before the replacement runs.
		queue()
		if err := m.CancelUpdate(cinemaID); err != nil || m.PendingUpdate(cinemaID) != "" {
			t.Fatal(err)
		}
		queue()
		if err := m.Uninstall(cinemaID); err != nil {
			t.Fatal(err)
		}
		busy = false
		// Then the queued update cannot reinstall the removed plugin.
		if m.ApplyPending(t.Context()) || m.Plugin(cinemaID) != nil {
			t.Fatal(m.Plugin(cinemaID))
		}
	})
	t.Run("trusted store plugins automatically update to safe fixes without opt-in and ignore legacy version locks", func(t *testing.T) {
		// Given a verified store installation and a stable fix below three unsuitable candidates.
		r := newReleaseServer(t)
		dir := t.TempDir()
		m := testManager(t, dir, InstanceOptions{})
		r.publish(t, cinema("1.0.0"), "globalThis.ok=true")
		first := r.first(t, m)
		if _, _, err := first.Apply(t.Context(), true); err != nil {
			t.Fatal(err)
		}
		if !m.HasAutomaticUpdates() {
			t.Fatal("expected trusted store installation to enable automatic updates")
		}
		r.publish(t, cinema("1.1.0"), "globalThis.ok=true")
		loss := cinema("1.2.0")
		loss.Features = map[string]Feature{"share": {Title: "Share", Requires: []string{}}}
		r.publish(t, loss, "42")
		future := cinema("1.3.0")
		future.MinBeePlayerVersion = "999.0"
		r.publish(t, future, "42")
		r.publish(t, cinema("2.0.0-rc.1"), "42")
		if rec := r.first(t, m); rec.Manifest.Version != "1.1.0" {
			t.Fatal(rec.Manifest.Version)
		}
		// Older releases may have written auto=false or a version lock in this update record.
		path := filepath.Join(dir, ".updates.json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var records map[string]map[string]any
		if err := json.Unmarshal(data, &records); err != nil {
			t.Fatal(err)
		}
		records[cinemaID]["auto"] = false
		records[cinemaID]["pinnedVersion"] = "1.0.0"
		if err := writeJSON(path, records); err != nil {
			t.Fatal(err)
		}

		// When the user reopens the app and an update waits for playback to finish.
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		m = testManager(t, dir, InstanceOptions{})
		playing := true
		m.SetBusyCheck(func() bool { return playing })
		if changed, err := r.store.CheckUpdates(t.Context(), m); !changed || err != nil || m.PendingUpdate(cinemaID) != "1.1.0" {
			t.Fatal(changed, err, m.PendingUpdate(cinemaID))
		}
		playing = false
		if !m.ApplyPending(t.Context()) || m.Plugin(cinemaID).Manifest.Version != "1.1.0" {
			t.Fatal(m.Plugin(cinemaID).Manifest.Version)
		}
		// An older archive cannot replace the upgraded installation.
		archive := planFixture(t, cinema("1.0.0"), "42")
		old := reviewedLocal(t, m, archive)
		if _, _, err := old.Apply(t.Context(), true); !errors.Is(err, ErrDowngrade) {
			t.Fatalf("older install plan returned %v", err)
		}
		if _, _, err := m.InstallOrUpgradePackage(archive); !errors.Is(err, ErrDowngrade) {
			t.Fatalf("direct install of an older archive returned %v", err)
		}
		_, report := r.store.Recommend(StoreEntry{ID: cinemaID, Version: "1.0.0"}, m)
		if !errors.Is(report.activationError(), ErrDowngrade) {
			t.Fatalf("older catalog entry was selectable: %+v", report)
		}
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		m = testManager(t, dir, InstanceOptions{})
		if m.Plugin(cinemaID).Manifest.Version != "1.1.0" {
			t.Fatal(m.Plugin(cinemaID))
		}
	})
	t.Run("trusted store plugins with network or storage permissions auto-update unless permissions expand", func(t *testing.T) {
		r := newReleaseServer(t)
		m := testManager(t, t.TempDir(), InstanceOptions{})
		base := func(version string, domains ...string) Manifest {
			v := cinema(version)
			v.Features = nil
			v.Permissions = []string{PermissionNetwork, PermissionStorageDB}
			v.AllowedDomains = domains
			return v
		}
		r.publish(t, base("1.0.0", "api.example.com"), "globalThis.v=1")
		first := r.first(t, m)
		if _, _, err := first.Apply(t.Context(), true); err != nil {
			t.Fatal(err)
		}
		r.publish(t, base("1.1.0", "api.example.com"), "globalThis.v=2")
		if changed, err := r.store.CheckUpdates(t.Context(), m); !changed || err != nil || m.Plugin(cinemaID).Manifest.Version != "1.1.0" {
			t.Fatal(changed, err, m.Plugin(cinemaID))
		}
		// A release that expands network domains must wait for explicit approval.
		r.publish(t, base("1.2.0", "*.example.com"), "globalThis.v=3")
		if changed, err := r.store.CheckUpdates(t.Context(), m); changed || err != nil || m.Plugin(cinemaID).Manifest.Version != "1.1.0" {
			t.Fatal(changed, err, m.Plugin(cinemaID))
		}
		// A smaller fix without expanded permissions still auto-updates while skipping 1.2.0.
		r.publish(t, base("1.1.1", "api.example.com"), "globalThis.v=4")
		if changed, err := r.store.CheckUpdates(t.Context(), m); !changed || err != nil || m.Plugin(cinemaID).Manifest.Version != "1.1.1" {
			t.Fatal(changed, err, m.Plugin(cinemaID))
		}
	})
	t.Run("user never installs a withdrawn release and can retry a temporary outage", func(t *testing.T) {
		// Given an inspected release.
		m := testManager(t, t.TempDir(), InstanceOptions{})
		r := newReleaseServer(t)
		r.publish(t, cinema("1.0.0"), "42")
		p := r.first(t, m)
		// When the provider withdraws it before confirmation.
		r.mu.Lock()
		r.list[0].Releases[0].Withdrawn = true
		r.mu.Unlock()
		_, _, err := p.Apply(t.Context(), true)
		// Then approval expires and retry is only appropriate for a transient HTTP failure.
		if !errors.Is(err, ErrPackageMismatch) || Retryable(err) || m.Plugin(cinemaID) != nil {
			t.Fatal(err)
		}
		_, err = r.store.Prepare(t.Context(), StoreEntry{URL: r.store.URL[:len(r.store.URL)-6] + "/retry"}, m)
		if !Retryable(err) {
			t.Fatal(err)
		}
	})
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("user reviews dependency installation as a group with activation failure %v", fail), func(t *testing.T) {
			// Given a missing dependency in the trusted catalog.
			r := newReleaseServer(t)
			m := testManager(t, t.TempDir(), InstanceOptions{})
			parent, child := cinema("1.0.0"), cinema("1.0.0")
			child.Identifier = "org.example.service"
			parent.Dependencies = map[string]string{child.Identifier: "^1.0.0"}
			script := "42"
			if fail {
				script = `throw new Error("activation failed")`
			}
			r.publish(t, parent, script)
			r.publish(t, child, "42")
			plan := r.first(t, m)
			// When the group is explicitly approved.
			if !plan.NeedsApproval || len(plan.Dependencies) != 1 || !usable(plan.Compatibility) {
				t.Fatal(plan.Compatibility, plan.Dependencies)
			}
			_, _, err := plan.Apply(t.Context(), true)
			// Then the group is either operational or absent.
			if (err != nil) != fail || (m.Plugin(cinemaID) == nil) != fail || (m.Plugin(child.Identifier) == nil) != fail {
				t.Fatal(err, m.Plugin(cinemaID), m.Plugin(child.Identifier))
			}
		})
	}
}

func TestWithdrawnPackage(t *testing.T) {
	t.Run("user finishes playback and keeps the local enablement intent when a trusted release is withdrawn", func(t *testing.T) {
		// Given an installed release from a verified HTTPS index.
		dir := t.TempDir()
		m := testManager(t, dir, InstanceOptions{})
		r := newReleaseServer(t)
		r.publish(t, cinema("1.0.0"), "42")
		p := r.first(t, m)
		if _, _, err := p.Apply(t.Context(), true); err != nil {
			t.Fatal(err)
		}
		playing := true
		m.SetBusyCheck(func() bool { return playing })
		// When a confirmed withdrawal asks the client to stop using these exact bytes.
		r.mu.Lock()
		rel := &r.list[0].Releases[0]
		rel.Withdrawn, rel.DisableInstalled = true, true
		r.mu.Unlock()
		if _, err := r.store.FetchFor(t.Context(), m); err != nil {
			t.Fatal(err)
		}
		if m.ApplyPending(t.Context()) || !m.Plugin(cinemaID).Available() {
			t.Fatal("playback interrupted")
		}
		playing = false
		// Then the package stays paused offline after restart until a different release is chosen.
		if !m.ApplyPending(t.Context()) {
			t.Fatal("no withdrawal applied")
		}
		check := func() {
			t.Helper()
			v := m.Plugin(cinemaID)
			if v.Available() || v.Compatibility.Status != "blocked" || v.Compatibility.Issues[0].Code != "ERR_RELEASE_WITHDRAWN" {
				t.Fatalf("unexpected state %+v", v)
			}
		}
		check()
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		m = testManager(t, dir, InstanceOptions{})
		check()
		r.publish(t, cinema("1.0.1"), "43")
		fix := r.first(t, m)
		if _, _, err := fix.Apply(t.Context(), true); err != nil {
			t.Fatal(err)
		}
		if !m.Plugin(cinemaID).Available() || m.Plugin(cinemaID).Manifest.Version != "1.0.1" {
			t.Fatal("replacement for the withdrawn release did not start")
		}
	})
}
