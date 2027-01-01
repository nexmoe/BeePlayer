//go:build darwin && !ios

package platform

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

func TestDarwinAssociationsRegisterBundleBeforeSettingDefaults(t *testing.T) {
	exts := []string{"mkv", "mp4"}
	bundle := "/Applications/Bee Player.app"
	var registered bool
	run := func(name string, args ...string) (string, error) {
		if name != lsregister || !slices.Equal(args, []string{"-f", bundle}) {
			t.Fatalf("bundle registration command = %s %q", name, args)
		}
		registered = true
		return "", nil
	}
	called := false
	setDefault := func(got []string) error {
		if !registered || !slices.Equal(got, exts) {
			t.Fatalf("setting defaults = %v, bundle registered = %v", got, registered)
		}
		called = true
		return nil
	}
	if err := applyDarwinAssociations(exts, bundle, run, setDefault); err != nil || !called {
		t.Fatalf("apply = %v, setter called = %v", err, called)
	}

	if err := refreshDarwinFileIcons("/tmp/beeplayer", func(string, ...string) (string, error) {
		t.Fatal("unbundled execution tried to register an app")
		return "", nil
	}); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("registration failed")
	if err := applyDarwinAssociations(exts, bundle, func(string, ...string) (string, error) {
		return "", failure
	}, func([]string) error {
		t.Fatal("setter ran after bundle registration failed")
		return nil
	}); !errors.Is(err, failure) {
		t.Fatalf("refresh failure = %v", err)
	}
}

func TestDarwinAssociationSettingsFallbackUsesRunner(t *testing.T) {
	var calls [][]string
	err := openDarwinDefaultAppsSettings(func(name string, args ...string) (string, error) {
		calls = append(calls, append([]string{name}, args...))
		if len(calls) == 1 {
			return "", errors.New("settings pane unavailable")
		}
		return "", nil
	})
	want := [][]string{
		{"/usr/bin/open", "x-apple.systempreferences:com.apple.Desktop-Settings.extension"},
		{"/usr/bin/open", "-b", "com.apple.systempreferences"},
	}
	if err != nil || !slices.EqualFunc(calls, want, slices.Equal[[]string]) {
		t.Fatalf("settings calls = %v, err = %v", calls, err)
	}
}

func TestDarwinAssociationQueryIgnoresInvalidInputs(t *testing.T) {
	if got := QueryDefaultExtensions(NewPlatformExtras(), []string{"../bad", "..mp4"}); len(got) != 0 {
		t.Fatalf("invalid query = %v", got)
	}
}

func TestDarwinLegacyDefaultQueryMatchesLaunchServicesAllRoles(t *testing.T) {
	endPool := cocoaPool()
	defer endPool()
	ls, err := openLaunchServices()
	if err != nil {
		t.Fatalf("openLaunchServices: %v", err)
	}
	defer purego.Dlclose(ls.lib)

	const kLSRolesAll = ^uint32(0)
	for _, ext := range []string{"mp4", "avi", "mov", "3gp"} {
		uti := ls.contentType(ext)
		if uti == 0 {
			t.Fatalf("no content type for .%s", ext)
		}
		handler := ls.copyDefault(uti, kLSRolesAll)
		uti.Send(objc.RegisterName("release"))
		if handler == 0 {
			continue
		}
		want := objc.Send[string](handler, objc.RegisterName("UTF8String"))
		handler.Send(objc.RegisterName("release"))
		if got := ls.legacyDefaultHandler(ls.contentTypeForExt(ext), allRoles); got != want {
			t.Errorf("legacy default for .%s = %q, want %q", ext, got, want)
		}
	}
	if ls.isDynamicType("public.mpeg-4") {
		t.Fatal("public.mpeg-4 should not be dynamic")
	}
	if !ls.isDynamicType("dyn.age80c5dbqq") {
		t.Fatal("dyn.age80c5dbqq should be dynamic")
	}
}

type fakeDarwinLaunchServices struct {
	utis     map[string]string
	dynamic  map[string]bool
	defaults map[string]string
	failures map[string]error
	setCalls []darwinSetCall
	getRoles []uint32
}

type darwinSetCall struct {
	uti      string
	role     uint32
	bundleID string
}

func (f *fakeDarwinLaunchServices) contentTypeForExt(ext string) string {
	return f.utis[ext]
}

func (f *fakeDarwinLaunchServices) isDynamicType(uti string) bool {
	return f.dynamic[uti]
}

func (f *fakeDarwinLaunchServices) defaultHandler(uti string, role uint32) string {
	f.getRoles = append(f.getRoles, role)
	return f.defaults[uti]
}

func (f *fakeDarwinLaunchServices) setDefaultHandler(uti string, role uint32, bundleID string) error {
	f.setCalls = append(f.setCalls, darwinSetCall{uti: uti, role: role, bundleID: bundleID})
	if err := f.failures[uti]; err != nil {
		return err
	}
	f.defaults[uti] = bundleID
	return nil
}

func TestDarwinApplyUsesAllRolesDeduplicatesAndHandlesDynamicUTIs(t *testing.T) {
	ls := &fakeDarwinLaunchServices{
		utis: map[string]string{
			"mp4":   "public.mpeg-4",
			"mpg4":  "public.mpeg-4",
			"3gp":   "public.3gpp",
			"3gpp":  "public.3gpp",
			"mkv":   "org.matroska.mkv",
			"alac":  "dyn.age80c5dbqq",
			"aa3":   "dyn.age80c2mx",
			"empty": "",
		},
		dynamic: map[string]bool{
			"dyn.age80c5dbqq": true,
			"dyn.age80c2mx":   true,
		},
		defaults: map[string]string{
			"public.mpeg-4":    "com.apple.QuickTimePlayerX",
			"public.3gpp":      "com.apple.QuickTimePlayerX",
			"org.matroska.mkv": "IO.BeePlayer.App",
			"dyn.age80c5dbqq":  "io.beeplayer.app",
			"dyn.age80c2mx":    "example.player",
		},
	}

	err := applyDarwinDefaultHandlers(
		[]string{"mp4", "mpg4", "3gp", "3gpp", "mkv", "alac", "aa3", "empty"},
		"io.beeplayer.app",
		ls,
	)

	wantCalls := []darwinSetCall{
		{uti: "public.mpeg-4", role: allRoles, bundleID: "io.beeplayer.app"},
		{uti: "public.3gpp", role: allRoles, bundleID: "io.beeplayer.app"},
	}
	if !slices.Equal(ls.setCalls, wantCalls) {
		t.Fatalf("setCalls = %+v, want %+v", ls.setCalls, wantCalls)
	}
	for _, role := range ls.getRoles {
		if role != allRoles {
			t.Fatalf("defaultHandler queried with role %#x, want kLSRolesAll (%#x)", role, allRoles)
		}
	}
	if err == nil {
		t.Fatal("expected errors for undeclared dynamic .aa3 and missing UTI .empty")
	}
	msg := err.Error()
	if !strings.Contains(msg, ".aa3") || !strings.Contains(msg, "no declared content type") {
		t.Fatalf("expected clear dynamic UTI error for .aa3, got %q", msg)
	}
	if !strings.Contains(msg, "no content type for .empty") {
		t.Fatalf("expected missing content type error for .empty, got %q", msg)
	}
	if strings.Contains(msg, ".alac") || strings.Contains(msg, ".mkv") {
		t.Fatalf("already-default extensions should not error, got %q", msg)
	}
	if !isDarwinDefaultExtension(ls, "mkv", "io.beeplayer.app") {
		t.Fatal("case-insensitive bundle ID match failed for .mkv")
	}
	if !isDarwinDefaultExtension(ls, "mp4", "io.beeplayer.app") {
		t.Fatal("mp4 should report the newly assigned default")
	}
}

func TestDarwinAssociationCancellation(t *testing.T) {
	t.Run("user cancels the first change and keeps all remaining defaults", func(t *testing.T) {
		// Given two formats currently open in another player.
		ls := &fakeDarwinLaunchServices{
			utis:     map[string]string{"mp4": "public.mpeg-4", "mov": "com.apple.quicktime-movie"},
			defaults: map[string]string{"public.mpeg-4": "quicktime", "com.apple.quicktime-movie": "quicktime"},
			failures: map[string]error{"public.mpeg-4": ErrAssociationCancelled},
		}
		// When the user cancels macOS confirmation for the first format.
		err := applyDarwinDefaultHandlers([]string{"mp4", "mov"}, "io.beeplayer.app", ls)
		// Then cancellation stops the batch before any other default changes.
		if !errors.Is(err, ErrAssociationCancelled) || ls.defaults["com.apple.quicktime-movie"] != "quicktime" || ls.defaults["public.mpeg-4"] != "quicktime" {
			t.Fatalf("defaults after cancelling: %v, err=%v", ls.defaults, err)
		}
	})
}

func TestDarwinAssociationWorkspace(t *testing.T) {
	t.Run("user sees the same MP4 application as macOS without changing it", func(t *testing.T) {
		// Given the system's current MP4 association. This contract is read-only.
		endPool := cocoaPool()
		defer endPool()
		ls, err := openLaunchServices()
		if err != nil {
			t.Fatal(err)
		}
		defer purego.Dlclose(ls.lib)
		workspace := defaultAppWorkspace()
		if workspace == 0 {
			t.Skip("NSWorkspace content type lookup requires macOS 12")
		}
		// When macOS resolves a double-click on a fresh MP4 with no per-file override.
		file := filepath.Join(t.TempDir(), "video.mp4")
		if err := os.WriteFile(file, nil, 0600); err != nil {
			t.Fatal(err)
		}
		fileURL := objc.ID(objc.GetClass("NSURL")).Send(objc.RegisterName("fileURLWithPath:"), nsStringFromGo(file))
		url := workspace.Send(objc.RegisterName("URLForApplicationToOpenURL:"), fileURL)
		var want string
		if url != 0 {
			bundle := objc.ID(objc.GetClass("NSBundle")).Send(objc.RegisterName("bundleWithURL:"), url)
			want = nsStringToGo(bundle.Send(objc.RegisterName("bundleIdentifier")))
		}
		// Then the picker agrees, even when the old all-roles record points elsewhere.
		if got := ls.defaultHandler(ls.contentTypeForExt("mp4"), allRoles); !strings.EqualFold(got, want) {
			t.Fatalf("MP4 default differs from NSWorkspace, got %q, want %q", got, want)
		}
	})
}
