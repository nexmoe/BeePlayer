package platform

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
	"golang.org/x/sys/windows/registry"
)

func TestWindowsAssociationsRegistrationAndCleanup(t *testing.T) {
	const exe = `C:\Program Files\BeePlayer\BeePlayer.exe`
	const fileOpen = `"C:\Program Files\BeePlayer\BeePlayer.exe" "%1"`
	const mp4 = windowsClasses + "BeePlayer.mp4"
	const playerFolder = windowsClasses + `Directory\shell\BeePlayerPlay`
	const playlistFolder = windowsClasses + `Directory\shell\BeePlayerPlaylist`
	const autoPlayHandler = windowsAutoPlay + `\Handlers\BeePlayerAutoPlayDVD`
	const autoPlayEvent = windowsAutoPlay + `\EventHandlers\PlayDVDMovieOnArrival`
	reg := fakeAssociationRegistry{
		autoPlayEvent: {"OtherApp": ""},
	}
	req := FileAssociationRequest{
		Extensions:        []string{"mp4", "released", "special"},
		CustomExtensions:  []config.CustomFileAssociation{{Extension: "special", Description: "Special media"}},
		FolderContextMenu: true, ShowPlayMenu: true, ShowPlaylistMenu: true,
		AutoPlay: config.AutoPlayOptions{Video: true, Audio: true, AudioCD: true, VCD: true, SVCD: true, DVD: true, BluRay: true},
	}
	if err := registerWindowsAssociations(reg, exe, req); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct{ path, name, want string }{
		{mp4 + `\shell\open\command`, "", fileOpen},
		{mp4 + `\DefaultIcon`, "", `"` + exe + `",0`},
		{windowsClasses + "BeePlayer.special", "", "Special media"},
		{windowsFileAssoc, ".mp4", "BeePlayer.mp4"},
		{windowsRegistered, "BeePlayer", windowsCapabilities},
		{playerFolder + `\command`, "", `"` + exe + `" "%1\."`},
		{playlistFolder + `\command`, "", `"` + exe + `" --mpv-pause=yes "%1\."`},
		{autoPlayHandler, "InvokeProgID", "BeePlayer.AutoPlay.DVD"},
		{autoPlayEvent, "BeePlayerAutoPlayDVD", ""},
	} {
		if got, err := reg.readString(check.path, check.name); err != nil || got != check.want {
			t.Errorf("%q in %s = %q, %v; want %q", check.name, check.path, got, err, check.want)
		}
	}
	for _, event := range []struct{ id, name string }{
		{"Video", "PlayVideoFilesOnArrival"}, {"Audio", "PlayMusicFilesOnArrival"},
		{"AudioCD", "PlayCDAudioOnArrival"}, {"VCD", "PlayVideoCDMovieOnArrival"}, {"SVCD", "PlaySuperVideoCDMovieOnArrival"},
		{"DVD", "PlayDVDMovieOnArrival"}, {"BluRay", "PlayBlurayOnArrival"},
	} {
		if _, err := reg.readString(windowsAutoPlay+`\EventHandlers\`+event.name, "BeePlayerAutoPlay"+event.id); err != nil {
			t.Errorf("missing AutoPlay event %s: %v", event.name, err)
		}
	}

	const choice = windowsUserChoice + `.mp4\UserChoice`
	reg[choice] = map[string]string{"ProgId": "beeplayer.MP4"}
	before := make(fakeAssociationRegistry)
	for path, values := range reg {
		before[path] = maps.Clone(values)
	}
	got := queryNormalizedExtensions([]string{".MP4", "../bad", "special"}, func(ext string) bool {
		return windowsIsBeePlayerDefault(reg, ext)
	})
	if !maps.Equal(got, map[string]bool{"mp4": true, "special": false}) || !reflect.DeepEqual(reg, before) {
		t.Fatalf("query = %v, registry changed = %v", got, !reflect.DeepEqual(reg, before))
	}

	req.Extensions = []string{"special"}
	req.ShowPlaylistMenu = false
	req.AutoPlay = config.AutoPlayOptions{}
	if err := registerWindowsAssociations(reg, exe, req); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg[playerFolder+`\command`]; !ok {
		t.Fatal("enabled folder verb removed")
	}
	if err := registerWindowsAssociations(reg, exe, FileAssociationRequest{Extensions: req.Extensions, ShowPlayMenu: true}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{playerFolder, playlistFolder, autoPlayHandler, windowsClasses + "BeePlayer.AutoPlay.DVD", windowsClasses + "BeePlayer.released"} {
		for key := range reg {
			if key == path || strings.HasPrefix(key, path+`\`) {
				t.Errorf("stale registry key %s", key)
			}
		}
	}
	if !maps.Equal(reg[autoPlayEvent], map[string]string{"OtherApp": ""}) {
		t.Fatalf("event values after cleanup = %v", reg[autoPlayEvent])
	}
	if reg[choice]["ProgId"] != "beeplayer.MP4" || reg[mp4+`\shell\open\command`][""] != fileOpen {
		t.Fatal("cleanup broke an active Windows default")
	}
	if _, err := reg.readString(windowsFileAssoc, ".mp4"); !errors.Is(err, registry.ErrNotExist) {
		t.Fatalf("deselected association still advertised: %v", err)
	}
}

func TestWindowsAssociationSettingsFallbackUsesLauncher(t *testing.T) {
	var calls []string
	err := openWindowsDefaultAppsSettings(func(uri string) error {
		calls = append(calls, uri)
		if len(calls) == 1 {
			return errors.New("app settings unavailable")
		}
		return nil
	})
	if err != nil || !slices.Equal(calls, []string{"ms-settings:defaultapps?registeredAppUser=BeePlayer", "ms-settings:defaultapps"}) {
		t.Fatalf("settings launches = %v, err = %v", calls, err)
	}
}

type fakeAssociationRegistry map[string]map[string]string

func (reg fakeAssociationRegistry) writeStrings(path string, values map[string]string) error {
	if reg[path] == nil {
		reg[path] = make(map[string]string)
	}
	maps.Copy(reg[path], values)
	return nil
}

func (reg fakeAssociationRegistry) readString(path, name string) (string, error) {
	value, ok := reg[path][name]
	if !ok {
		return "", registry.ErrNotExist
	}
	return value, nil
}

func (reg fakeAssociationRegistry) valueNames(path string) ([]string, error) {
	return slices.Sorted(maps.Keys(reg[path])), nil
}

func (reg fakeAssociationRegistry) deleteValue(path, name string) error {
	delete(reg[path], name)
	return nil
}

func (reg fakeAssociationRegistry) deleteTree(path string) error {
	for key := range reg {
		if key == path || strings.HasPrefix(key, path+`\`) {
			delete(reg, key)
		}
	}
	return nil
}

func TestWindowsHomeRegistration(t *testing.T) {
	t.Run("user keeps existing audio and folder actions when setting up video", func(t *testing.T) {
		// Given the user registered an audio format and a folder verb earlier.
		const exe = `C:\Program Files\BeePlayer\BeePlayer.exe`
		reg := fakeAssociationRegistry{}
		if err := registerWindowsAssociations(reg, exe, FileAssociationRequest{
			Extensions: []string{"flac"}, FolderContextMenu: true, ShowPlayMenu: true,
		}); err != nil {
			t.Fatal(err)
		}
		// When the user sets up video from Home.
		if err := registerWindowsFileTypes(reg, exe, FileAssociationRequest{Extensions: []string{"mp4"}}); err != nil {
			t.Fatal(err)
		}
		// Then both types are available to choose and existing actions work as before.
		if !maps.Equal(reg[windowsFileAssoc], map[string]string{".flac": "BeePlayer.flac", ".mp4": "BeePlayer.mp4"}) ||
			reg[windowsClasses+`Directory\shell\BeePlayerPlay\command`][""] != `"`+exe+`" "%1\."` {
			t.Fatalf("unexpected default app registration: %v", reg)
		}
	})
}
