package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPluginInstallOriginPersistenceAndEffectiveOrigin(t *testing.T) {
	dir := t.TempDir()
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "Info.json"), []byte(`{
		"beeplayerApiVersion": 1,
		"name": "Local Sample",
		"identifier": "org.test.localsample",
		"version": "1.0.0",
		"author": {"name": "Tester"},
		"entry": "index.js"
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "index.js"), []byte("// ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "local.beeplugin")
	if err := PackPlugin(src, archive); err != nil {
		t.Fatal(err)
	}

	mgr, err := NewManager(dir, InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	installed, _, err := mgr.InstallOrUpgradePackage(archive)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetInstallOrigin(installed.Manifest.Identifier, OriginLocal); err != nil {
		t.Fatal(err)
	}
	if got := mgr.Plugin(installed.Manifest.Identifier).EffectiveOrigin(); got != OriginLocal {
		t.Fatalf("EffectiveOrigin() = %q, want %q", got, OriginLocal)
	}
	if err := mgr.Close(); err != nil {
		t.Fatal(err)
	}

	// Re-open manager from disk and verify origin survives restarts.
	reopened, err := NewManager(dir, InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if got := reopened.Plugin("org.test.localsample").EffectiveOrigin(); got != OriginLocal {
		t.Fatalf("persisted EffectiveOrigin() = %q, want %q", got, OriginLocal)
	}

	// Development folder load overrides effective origin to OriginDev.
	devPlug, err := reopened.LoadDevelopment(src)
	if err != nil {
		t.Fatal(err)
	}
	if got := devPlug.EffectiveOrigin(); got != OriginDev {
		t.Fatalf("dev EffectiveOrigin() = %q, want %q", got, OriginDev)
	}
}
