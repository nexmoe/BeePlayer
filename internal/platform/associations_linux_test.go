package platform

import (
	"encoding/xml"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
)

func TestLinuxAssociationsApplyAndQuery(t *testing.T) {
	root := t.TempDir()
	user, system := filepath.Join(root, "user"), filepath.Join(root, "system")
	apps := filepath.Join(user, "applications")
	installed := "[Desktop Entry]\nName=BeePlayer\nExec=beeplayer %F\nMimeType=audio/old;\nActions=New;\n\n[Desktop Action New]\nName=Open\nExec=beeplayer\n"
	writeAssociationFixture(t, filepath.Join(system, "applications", beePlayerDesktopID), installed)
	writeAssociationFixture(t, filepath.Join(system, "mime", "globs2"), "40:video/old:*.mp4\n50:video/mp4:*.mp4\n50:video/mp4:*.m4v\n")
	writeAssociationFixture(t, filepath.Join(user, "icons", "hicolor", "index.theme"), "[Icon Theme]\n")
	var calls [][]string
	var updateMIMEError error
	desktop := linuxAssociationDesktop{
		dataHome: user,
		dataDirs: []string{user, system},
		lookPath: func(cmd string) (string, error) { return cmd, nil },
		run: func(cmd string, args ...string) (string, error) {
			calls = append(calls, append([]string{cmd}, args...))
			if cmd == "update-mime-database" && updateMIMEError != nil {
				return "", updateMIMEError
			}
			if cmd == "xdg-mime" && args[0] == "query" && args[len(args)-1] != "application/x-beeplayer-absent" {
				return beePlayerDesktopID, nil
			}
			return "", nil
		},
	}
	req := FileAssociationRequest{
		Extensions:       []string{"m4v", "movie-x+1", "mp4"},
		CustomExtensions: []config.CustomFileAssociation{{Extension: "movie-x+1", Description: "Video & <audio>"}},
	}
	if err := desktop.apply("/tmp/BeePlayer", req); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(apps, beePlayerDesktopID)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(installed, "MimeType=audio/old;\n", "", 1)
	want = strings.Replace(want, "[Desktop Entry]\n", "[Desktop Entry]\nMimeType=application/x-beeplayer-movie-x+1;video/mp4;\n", 1)
	if string(data) != want {
		t.Fatalf("desktop entry = %q", data)
	}
	packagePath := filepath.Join(user, "mime", "packages", "beeplayer.xml")
	packageData, err := os.ReadFile(packagePath)
	if err != nil {
		t.Fatal(err)
	}
	var pkg linuxMIMEPackage
	if err := xml.Unmarshal(packageData, &pkg); err != nil {
		t.Fatal(err)
	}
	if len(pkg.Types) != 1 || pkg.Types[0].Glob.Pattern != "*.movie-x+1" || pkg.Types[0].Comment != "Video & <audio>" {
		t.Fatalf("custom MIME package = %s", packageData)
	}
	wantCalls := [][]string{
		{"update-mime-database", filepath.Join(user, "mime")},
		{"update-desktop-database", apps},
		{"xdg-mime", "default", beePlayerDesktopID, "application/x-beeplayer-movie-x+1", "video/mp4"},
		{"xdg-mime", "query", "default", "application/x-beeplayer-movie-x+1"},
		{"xdg-mime", "query", "default", "video/mp4"},
	}
	if !slices.EqualFunc(calls, wantCalls, slices.Equal[[]string]) {
		t.Fatalf("apply commands = %v", calls)
	}

	calls = nil
	got := desktop.query([]string{".MP4", "m4v", "mp4", "Movie-X+1", "absent", "../bad"})
	if !maps.Equal(got, map[string]bool{"mp4": true, "m4v": true, "movie-x+1": true, "absent": false}) {
		t.Fatalf("queried defaults = %v", got)
	}
	wantCalls = [][]string{
		{"xdg-mime", "query", "default", "video/mp4"},
		{"xdg-mime", "query", "default", "application/x-beeplayer-movie-x+1"},
		{"xdg-mime", "query", "default", "application/x-beeplayer-absent"},
	}
	if !slices.EqualFunc(calls, wantCalls, slices.Equal[[]string]) {
		t.Fatalf("query commands = %v", calls)
	}

	calls = nil
	if err := desktop.refreshIcons(); err != nil {
		t.Fatal(err)
	}
	wantCalls = [][]string{{"update-desktop-database", apps}, {"gtk-update-icon-cache", "-f", filepath.Join(user, "icons", "hicolor")}}
	if !slices.EqualFunc(calls, wantCalls, slices.Equal[[]string]) {
		t.Fatalf("refresh commands = %v", calls)
	}

	updateMIMEError = errors.New("cache update failed")
	if err := desktop.apply("/tmp/BeePlayer", FileAssociationRequest{}); !errors.Is(err, updateMIMEError) {
		t.Fatalf("apply with failed cache refresh = %v", err)
	}
	if restored, err := os.ReadFile(packagePath); err != nil || string(restored) != string(packageData) {
		t.Fatalf("MIME package after cache failure = %q, %v", restored, err)
	}
	updateMIMEError = nil
	if err := desktop.apply("/tmp/BeePlayer", FileAssociationRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(packagePath); !os.IsNotExist(err) {
		t.Fatalf("old MIME package still present: %v", err)
	}
	data, err = os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "MimeType=") {
		t.Fatalf("desktop after removal = %q, %v", data, err)
	}
}

func TestLinuxAssociationsWithoutDesktopUtilities(t *testing.T) {
	dir := t.TempDir()
	desktop := linuxAssociationDesktop{
		dataHome: dir, dataDirs: []string{dir},
		lookPath: func(string) (string, error) { return "", exec.ErrNotFound },
		run: func(string, ...string) (string, error) {
			t.Fatal("ran a missing tool")
			return "", nil
		},
	}
	writeAssociationFixture(t, filepath.Join(dir, "mime", "globs2"), "50:video/mp4:*.mp4\n")
	if err := desktop.apply("/opt/Bee Player/100% Bee", FileAssociationRequest{Extensions: []string{"mp4"}}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("apply without xdg-mime = %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "applications", beePlayerDesktopID))
	if err != nil || !strings.Contains(string(data), "Exec=\"/opt/Bee Player/100%% Bee\" %F\n") {
		t.Fatalf("generated desktop entry = %q, %v", data, err)
	}
	if got := desktop.query([]string{"mp4"}); !maps.Equal(got, map[string]bool{"mp4": false}) {
		t.Fatalf("query without xdg-mime = %v", got)
	}
	if err := desktop.refreshIcons(); err != nil {
		t.Fatal(err)
	}

	missing := openLinuxDefaultAppsSettings("KDE", desktop.lookPath, func(string, ...string) error {
		t.Fatal("launched a missing settings application")
		return nil
	})
	if !errors.Is(missing, ErrUnsupported) {
		t.Fatalf("missing settings = %v", missing)
	}
	err = openLinuxDefaultAppsSettings("KDE", func(cmd string) (string, error) {
		return cmd, nil
	}, func(cmd string, args ...string) error {
		if cmd != "kcmshell6" || !slices.Equal(args, []string{"componentchooser"}) {
			t.Fatalf("settings command = %s %v", cmd, args)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func writeAssociationFixture(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}
