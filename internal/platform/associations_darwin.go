//go:build darwin && !ios

package platform

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	lsregister = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
	// Legacy Launch Services needs all roles when changing the handler.
	// On newer macOS the effective Finder choice comes from NSWorkspace.
	allRoles = ^uint32(0)
)

func applyFileAssociations(req FileAssociationRequest) error {
	return applyDarwinAssociations(req.Extensions, mainAppBundlePath(), commandOutput, setDefaultPlayer)
}

func applyDarwinAssociations(exts []string, bundlePath string, run associationCommandRunner, setDefault func([]string) error) error {
	if err := refreshDarwinFileIcons(bundlePath, run); err != nil {
		return err
	}
	if len(exts) == 0 {
		return nil
	}
	return setDefault(exts)
}

func (platformExtras) RefreshFileIcons() error {
	return refreshDarwinFileIcons(mainAppBundlePath(), commandOutput)
}

func mainAppBundlePath() string {
	endPool := cocoaPool()
	defer endPool()
	bundle := objc.ID(objc.GetClass("NSBundle")).Send(objc.RegisterName("mainBundle"))
	return objc.Send[string](bundle.Send(objc.RegisterName("bundlePath")), objc.RegisterName("UTF8String"))
}

func refreshDarwinFileIcons(bundlePath string, run associationCommandRunner) error {
	if !strings.EqualFold(filepath.Ext(bundlePath), ".app") {
		return nil
	}
	_, err := run(lsregister, "-f", bundlePath)
	return err
}

func (platformExtras) OpenDefaultAppsSettings() error {
	return openDarwinDefaultAppsSettings(commandOutput)
}

func openDarwinDefaultAppsSettings(run associationCommandRunner) error {
	_, err := run("/usr/bin/open", "x-apple.systempreferences:com.apple.Desktop-Settings.extension")
	if err == nil {
		return nil
	}
	_, fallback := run("/usr/bin/open", "-b", "com.apple.systempreferences")
	if fallback == nil {
		return nil
	}
	return errors.Join(err, fallback)
}

func (platformExtras) QueryDefaultExtensions(exts []string) map[string]bool {
	result := queryNormalizedExtensions(exts, func(string) bool { return false })
	if len(result) == 0 {
		return result
	}
	endPool := cocoaPool()
	defer endPool()
	bundleID := nsStringToGo(mainBundleIdentifier())
	if bundleID == "" {
		return result
	}
	ls, err := openLaunchServices()
	if err != nil {
		return result
	}
	defer purego.Dlclose(ls.lib)
	for ext := range result {
		result[ext] = isDarwinDefaultExtension(ls, ext, bundleID)
	}
	return result
}

func isDarwinDefaultExtension(ls darwinLaunchServices, ext, bundleID string) bool {
	if bundleID == "" {
		return false
	}
	uti := ls.contentTypeForExt(ext)
	if uti == "" {
		return false
	}
	return strings.EqualFold(ls.defaultHandler(uti, allRoles), bundleID)
}

func setDefaultPlayer(exts []string) error {
	endPool := cocoaPool()
	defer endPool()
	bundleID := nsStringToGo(mainBundleIdentifier())
	if bundleID == "" {
		return fmt.Errorf("BeePlayer needs a registered application bundle: %w", ErrUnsupported)
	}
	ls, err := openLaunchServices()
	if err != nil {
		return err
	}
	defer purego.Dlclose(ls.lib)
	return applyDarwinDefaultHandlers(exts, bundleID, ls)
}

func applyDarwinDefaultHandlers(exts []string, bundleID string, ls darwinLaunchServices) error {
	if bundleID == "" {
		return fmt.Errorf("BeePlayer needs a registered application bundle: %w", ErrUnsupported)
	}
	seen := make(map[string]struct{}, len(exts))
	var errs []error
	for _, ext := range exts {
		uti := ls.contentTypeForExt(ext)
		if uti == "" {
			errs = append(errs, fmt.Errorf("no content type for .%s", ext))
			continue
		}
		if _, dup := seen[uti]; dup {
			continue
		}
		seen[uti] = struct{}{}
		if strings.EqualFold(ls.defaultHandler(uti, allRoles), bundleID) {
			continue
		}
		if ls.isDynamicType(uti) {
			errs = append(errs, fmt.Errorf("cannot set default handler for .%s: macOS has no declared content type (%s)", ext, uti))
			continue
		}
		if err := ls.setDefaultHandler(uti, allRoles, bundleID); err != nil {
			// Don't queue more system dialogs after a refusal or failure.
			return fmt.Errorf("set default handler for .%s: %w", ext, err)
		}
		if !strings.EqualFold(ls.defaultHandler(uti, allRoles), bundleID) {
			return ErrAssociationCancelled
		}
	}
	return errors.Join(errs...)
}

func mainBundleIdentifier() objc.ID {
	bundle := objc.ID(objc.GetClass("NSBundle")).Send(objc.RegisterName("mainBundle"))
	return bundle.Send(objc.RegisterName("bundleIdentifier"))
}

type darwinLaunchServices interface {
	contentTypeForExt(ext string) string
	isDynamicType(uti string) bool
	defaultHandler(uti string, role uint32) string
	setDefaultHandler(uti string, role uint32, bundleID string) error
}

type launchServices struct {
	lib           uintptr
	preferredType func(objc.ID, objc.ID, objc.ID) objc.ID
	isDynamic     func(objc.ID) bool
	setDefault    func(objc.ID, uint32, objc.ID) int32
	copyDefault   func(objc.ID, uint32) objc.ID
}

func openLaunchServices() (launchServices, error) {
	lib, err := purego.Dlopen("/System/Library/Frameworks/CoreServices.framework/CoreServices", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return launchServices{}, err
	}
	ls := launchServices{lib: lib}
	for _, binding := range []struct {
		symbol string
		fn     any
	}{
		{"UTTypeCreatePreferredIdentifierForTag", &ls.preferredType},
		{"UTTypeIsDynamic", &ls.isDynamic},
		{"LSSetDefaultRoleHandlerForContentType", &ls.setDefault},
		{"LSCopyDefaultRoleHandlerForContentType", &ls.copyDefault},
	} {
		addr, err := purego.Dlsym(lib, binding.symbol)
		if err != nil {
			purego.Dlclose(lib)
			return launchServices{}, fmt.Errorf("Launch Services: %w: %v", ErrUnsupported, err)
		}
		purego.RegisterFunc(binding.fn, addr)
	}
	return ls, nil
}

func (ls launchServices) contentType(ext string) objc.ID {
	return ls.preferredType(nsStringFromGo("public.filename-extension"), nsStringFromGo(ext), 0)
}

func (ls launchServices) contentTypeForExt(ext string) string {
	uti := ls.contentType(ext)
	if uti == 0 {
		return ""
	}
	defer uti.Send(objc.RegisterName("release"))
	return nsStringToGo(uti)
}

func (ls launchServices) isDynamicType(uti string) bool {
	if uti == "" {
		return false
	}
	return ls.isDynamic(nsStringFromGo(uti))
}

func (ls launchServices) defaultHandler(uti string, role uint32) string {
	if uti == "" {
		return ""
	}
	// Finder can use a different app than the legacy all-roles record.
	// Resolve the app the user would actually get by double-clicking.
	if workspace := defaultAppWorkspace(); workspace != 0 {
		if contentType := darwinContentType(uti); contentType != 0 {
			url := workspace.Send(objc.RegisterName("URLForApplicationToOpenContentType:"), contentType)
			if url == 0 {
				return ""
			}
			bundle := objc.ID(objc.GetClass("NSBundle")).Send(objc.RegisterName("bundleWithURL:"), url)
			return nsStringToGo(bundle.Send(objc.RegisterName("bundleIdentifier")))
		}
	}
	return ls.legacyDefaultHandler(uti, role)
}

func (ls launchServices) legacyDefaultHandler(uti string, role uint32) string {
	handler := ls.copyDefault(nsStringFromGo(uti), role)
	if handler == 0 {
		return ""
	}
	defer handler.Send(objc.RegisterName("release"))
	return nsStringToGo(handler)
}

var defaultAppWorkspace = sync.OnceValue(func() objc.ID {
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_LOCAL); err != nil {
		return 0
	}
	workspace := objc.ID(objc.GetClass("NSWorkspace")).Send(objc.RegisterName("sharedWorkspace"))
	responds := objc.RegisterName("respondsToSelector:")
	if !objc.Send[bool](workspace, responds, objc.RegisterName("URLForApplicationToOpenContentType:")) ||
		!objc.Send[bool](workspace, responds, objc.RegisterName("setDefaultApplicationAtURL:toOpenContentType:completionHandler:")) {
		return 0
	}
	return workspace
})

func darwinContentType(uti string) objc.ID {
	return objc.ID(objc.GetClass("UTType")).Send(objc.RegisterName("typeWithIdentifier:"), nsStringFromGo(uti))
}

func (ls launchServices) setDefaultHandler(uti string, role uint32, bundleID string) error {
	// NSWorkspace completes after consent. The legacy call can return before
	// the user answers, so only use it on systems without the macOS 12 API.
	workspace := defaultAppWorkspace()
	if workspace == 0 {
		switch status := ls.setDefault(nsStringFromGo(uti), role, nsStringFromGo(bundleID)); status {
		case 0:
			return nil
		case -128: // userCanceledErr
			return ErrAssociationCancelled
		default:
			return fmt.Errorf("Launch Services status %d", status)
		}
	}
	bundle := objc.ID(objc.GetClass("NSBundle")).Send(objc.RegisterName("mainBundle"))
	appURL := bundle.Send(objc.RegisterName("bundleURL"))
	contentType := darwinContentType(uti)
	if appURL == 0 || contentType == 0 {
		return ErrUnsupported
	}
	// Both Home and Settings run association changes on a worker, leaving
	// the main run loop available to present and complete the system sheet.
	done := make(chan error, 1)
	completion := objc.NewBlock(func(_ objc.Block, failure objc.ID) {
		if failure == 0 {
			done <- nil
			return
		}
		switch objc.Send[int64](failure, objc.RegisterName("code")) {
		case -128, 3072: // userCanceledErr, NSUserCancelledError
			done <- ErrAssociationCancelled
		default:
			done <- errors.New(nsStringToGo(failure.Send(objc.RegisterName("localizedDescription"))))
		}
	})
	defer completion.Release()
	workspace.Send(objc.RegisterName("setDefaultApplicationAtURL:toOpenContentType:completionHandler:"), appURL, contentType, completion)
	return <-done
}

func nsStringFromGo(s string) objc.ID {
	return objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), s)
}

func nsStringToGo(id objc.ID) string {
	if id == 0 {
		return ""
	}
	return objc.Send[string](id, objc.RegisterName("UTF8String"))
}
