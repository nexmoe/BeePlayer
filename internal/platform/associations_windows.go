package platform

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"github.com/nexmoe/BeePlayer/internal/config"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	windowsClasses      = `Software\Classes\`
	windowsCapabilities = `Software\BeePlayer\Capabilities`
	windowsFileAssoc    = windowsCapabilities + `\FileAssociations`
	windowsRegistered   = `Software\RegisteredApplications`
	windowsAutoPlay     = `Software\Microsoft\Windows\CurrentVersion\Explorer\AutoplayHandlers`
	windowsUserChoice   = `Software\Microsoft\Windows\CurrentVersion\Explorer\FileExts\`
	windowsDefaultApps  = "ms-settings:defaultapps"
)

func applyFileAssociations(req FileAssociationRequest) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	p := platformExtras{}
	return errors.Join(registerWindowsAssociations(currentUserAssociations{}, exe, req), p.RefreshFileIcons())
}

type windowsAssociationRegistry interface {
	writeStrings(path string, values map[string]string) error
	readString(path, name string) (string, error)
	valueNames(path string) ([]string, error)
	deleteValue(path, name string) error
	deleteTree(path string) error
}

func registerWindowsAssociations(reg windowsAssociationRegistry, exe string, req FileAssociationRequest) error {
	quotedExe := `"` + exe + `"`
	icon := quotedExe + ",0"
	previous, err := reg.valueNames(windowsFileAssoc)
	if err != nil {
		return err
	}
	if err := registerWindowsFileTypes(reg, exe, req); err != nil {
		return err
	}
	for _, name := range previous {
		ext, err := config.NormalizeExtension(name)
		if err != nil || !strings.HasPrefix(name, ".") || slices.Contains(req.Extensions, ext) {
			continue
		}
		progID := "BeePlayer." + ext
		if err := reg.deleteValue(windowsClasses+"."+ext+`\OpenWithProgids`, progID); err != nil {
			return err
		}
		// Leave the verb available if UserChoice still references it.
		if !windowsIsBeePlayerDefault(reg, ext) {
			if err := reg.deleteTree(windowsClasses + progID); err != nil {
				return err
			}
		}
		if err := reg.deleteValue(windowsFileAssoc, name); err != nil {
			return err
		}
	}
	return errors.Join(updateWindowsFolderVerbs(reg, req, quotedExe, icon), updateWindowsAutoPlay(reg, req.AutoPlay, quotedExe, icon))
}

// Home only adds video capabilities. Only an explicit Apply in Associations
// should remove other formats or alter folder verbs and AutoPlay.
func registerWindowsFileTypes(reg windowsAssociationRegistry, exe string, req FileAssociationRequest) error {
	quotedExe := `"` + exe + `"`
	icon := quotedExe + ",0"
	spec := make(map[string]string, len(req.Extensions))
	for _, entry := range config.AllKnownAssociationExtensions(req.CustomExtensions) {
		spec[entry.Extension] = entry.Description
	}
	for _, entry := range req.CustomExtensions {
		if entry.Description != "" {
			spec[entry.Extension] = entry.Description
		}
	}

	for _, ext := range req.Extensions {
		progID := "BeePlayer." + ext
		desc := spec[ext]
		if desc == "" {
			desc = strings.ToUpper(ext) + " file"
		}
		if err := writeWindowsVerb(reg, windowsClasses+progID, `\shell\open`, desc, icon, quotedExe+` "%1"`); err != nil {
			return err
		}
		if err := reg.writeStrings(windowsClasses+"."+ext+`\OpenWithProgids`, map[string]string{progID: ""}); err != nil {
			return err
		}
		if err := reg.writeStrings(windowsFileAssoc, map[string]string{"." + ext: progID}); err != nil {
			return err
		}
	}
	if err := reg.writeStrings(windowsCapabilities, map[string]string{
		"ApplicationName": "BeePlayer", "ApplicationDescription": "BeePlayer media player", "ApplicationIcon": icon,
	}); err != nil {
		return err
	}
	return reg.writeStrings(windowsRegistered, map[string]string{"BeePlayer": windowsCapabilities})
}

func writeWindowsVerb(reg windowsAssociationRegistry, path, verb, label, icon, command string) error {
	if err := reg.writeStrings(path, map[string]string{"": label}); err != nil {
		return err
	}
	if err := reg.writeStrings(path+`\DefaultIcon`, map[string]string{"": icon}); err != nil {
		return err
	}
	return reg.writeStrings(path+verb+`\command`, map[string]string{"": command})
}

func updateWindowsFolderVerbs(reg windowsAssociationRegistry, req FileAssociationRequest, exe, icon string) error {
	var errs []error
	for _, action := range []struct {
		key, label, args string
		enabled          bool
	}{
		{"BeePlayerPlay", "Play folder with BeePlayer", ` "%1\."`, req.ShowPlayMenu},
		{"BeePlayerPlaylist", "Open folder as a paused playlist in BeePlayer", ` --mpv-pause=yes "%1\."`, req.ShowPlaylistMenu},
	} {
		path := windowsClasses + `Directory\shell\` + action.key
		if !req.FolderContextMenu || !action.enabled {
			errs = append(errs, reg.deleteTree(path))
			continue
		}
		errs = append(errs, reg.writeStrings(path, map[string]string{"": action.label, "Icon": icon}))
		errs = append(errs, reg.writeStrings(path+`\command`, map[string]string{"": exe + action.args}))
	}
	return errors.Join(errs...)
}

func updateWindowsAutoPlay(reg windowsAssociationRegistry, opts config.AutoPlayOptions, exe, icon string) error {
	var errs []error
	for _, action := range []struct {
		id, event, label, args string
		enabled                bool
	}{
		{"Video", "PlayVideoFilesOnArrival", "Play video files", ` "%1\."`, opts.Video},
		{"Audio", "PlayMusicFilesOnArrival", "Play audio files", ` "%1\."`, opts.Audio},
		{"AudioCD", "PlayCDAudioOnArrival", "Play audio CD", ` --mpv-cdda-device=%1 cdda://`, opts.AudioCD},
		{"VCD", "PlayVideoCDMovieOnArrival", "Play Video CD", ` "%1\MPEGAV"`, opts.VCD},
		{"SVCD", "PlaySuperVideoCDMovieOnArrival", "Play Super Video CD", ` "%1\MPEG2"`, opts.SVCD},
		{"DVD", "PlayDVDMovieOnArrival", "Play DVD", ` --mpv-dvd-device="%1\." dvd://`, opts.DVD},
		{"BluRay", "PlayBlurayOnArrival", "Play Blu-ray", ` --mpv-bluray-device="%1\." bd://`, opts.BluRay},
	} {
		id := "BeePlayerAutoPlay" + action.id
		progID := "BeePlayer.AutoPlay." + action.id
		handler := windowsAutoPlay + `\Handlers\` + id
		event := windowsAutoPlay + `\EventHandlers\` + action.event
		if !action.enabled {
			errs = append(errs, reg.deleteValue(event, id), reg.deleteTree(handler), reg.deleteTree(windowsClasses+progID))
			continue
		}
		if err := writeWindowsVerb(reg, windowsClasses+progID, `\shell\open`, action.label, icon, exe+action.args); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := reg.writeStrings(handler, map[string]string{
			"Action": action.label, "Provider": "BeePlayer", "DefaultIcon": icon, "InvokeProgID": progID, "InvokeVerb": "open",
		}); err != nil {
			errs = append(errs, err)
			continue
		}
		errs = append(errs, reg.writeStrings(event, map[string]string{id: ""}))
	}
	return errors.Join(errs...)
}

var shChangeNotify = windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify")

func (platformExtras) RefreshFileIcons() error {
	if err := shChangeNotify.Find(); err != nil {
		return err
	}
	const shcneAssocChanged, shcnfIDList = 0x08000000, 0
	shChangeNotify.Call(shcneAssocChanged, shcnfIDList, 0, 0)
	return nil
}

func (platformExtras) OpenDefaultAppsSettings() error {
	return openWindowsDefaultAppsSettings(openWindowsSettingsURI)
}

func openWindowsDefaultAppsSettings(open func(string) error) error {
	err := open(windowsDefaultApps + "?registeredAppUser=BeePlayer")
	if err == nil {
		return nil
	}
	if fallback := open(windowsDefaultApps); fallback != nil {
		return errors.Join(err, fallback)
	}
	return nil
}

func openWindowsSettingsURI(uri string) error {
	file, err := windows.UTF16PtrFromString(uri)
	if err != nil {
		return err
	}
	const showNormal = 1
	return windows.ShellExecute(0, nil, file, nil, nil, showNormal)
}

var assocQueryString = windows.NewLazySystemDLL("shlwapi.dll").NewProc("AssocQueryStringW")

func (platformExtras) QueryDefaultExtensions(exts []string) map[string]bool {
	// Ask the shell for the effective executable. The installer uses
	// io.beeplayer.app.<ext>, the app uses BeePlayer.<ext>, and Open With
	// can use Applications\BeePlayer.exe. None requires parsing UserChoice.
	exe, err := os.Executable()
	if err != nil || assocQueryString.Find() != nil {
		return queryNormalizedExtensions(exts, func(string) bool { return false })
	}
	const assocstrExecutable = 2
	buf := make([]uint16, 32768)
	return queryNormalizedExtensions(exts, func(ext string) bool {
		extension, err := windows.UTF16PtrFromString("." + ext)
		if err != nil {
			return false
		}
		size := uint32(len(buf))
		hr, _, _ := assocQueryString.Call(0, assocstrExecutable, uintptr(unsafe.Pointer(extension)), 0,
			uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
		return hr == 0 && strings.EqualFold(windows.UTF16ToString(buf), exe)
	})
}

func windowsIsBeePlayerDefault(reg windowsAssociationRegistry, ext string) bool {
	progID, err := reg.readString(windowsUserChoice+"."+ext+`\UserChoice`, "ProgId")
	return err == nil && strings.EqualFold(progID, "BeePlayer."+ext)
}

type currentUserAssociations struct{}

func (currentUserAssociations) writeStrings(path string, values map[string]string) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("create registry key %s: %w", path, err)
	}
	defer key.Close()
	for name, value := range values {
		if err := key.SetStringValue(name, value); err != nil {
			return fmt.Errorf("set registry value %s in %s: %w", name, path, err)
		}
	}
	return nil
}

func (currentUserAssociations) readString(path, name string) (string, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer key.Close()
	value, _, err := key.GetStringValue(name)
	return value, err
}

func (currentUserAssociations) valueNames(path string) ([]string, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read registry key %s: %w", path, err)
	}
	defer key.Close()
	return key.ReadValueNames(-1)
}

func (currentUserAssociations) deleteValue(path, name string) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err == nil {
		defer key.Close()
		err = key.DeleteValue(name)
	}
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return fmt.Errorf("delete registry value %s in %s: %w", name, path, err)
	}
	return nil
}

var regDeleteTree = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegDeleteTreeW")

func (currentUserAssociations) deleteTree(path string) error {
	if err := regDeleteTree.Find(); err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	code, _, _ := regDeleteTree.Call(uintptr(registry.CURRENT_USER), uintptr(unsafe.Pointer(name)))
	if code != 0 && code != uintptr(windows.ERROR_FILE_NOT_FOUND) && code != uintptr(windows.ERROR_PATH_NOT_FOUND) {
		return fmt.Errorf("delete registry key %s: %w", path, syscall.Errno(code))
	}
	return nil
}
