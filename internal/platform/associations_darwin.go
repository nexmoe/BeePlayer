//go:build darwin && !ios

package platform

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	lsregister = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
	// kLSRolesAll matches Finder, open(1), and System Settings when resolving or
	// updating default file handlers. Using kLSRolesViewer leaves LSHandlerRoleAll
	// pointing at the previous application (such as QuickTime Player or IINA).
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

func (ls launchServices) isDefault(ext string, bundleID objc.ID) bool {
	return isDarwinDefaultExtension(ls, ext, nsStringToGo(bundleID))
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
		if status := ls.setDefaultHandler(uti, allRoles, bundleID); status != 0 {
			errs = append(errs, fmt.Errorf("set default handler for .%s: Launch Services status %d", ext, status))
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
	setDefaultHandler(uti string, role uint32, bundleID string) int32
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
	handler := ls.copyDefault(nsStringFromGo(uti), role)
	if handler == 0 {
		return ""
	}
	defer handler.Send(objc.RegisterName("release"))
	return nsStringToGo(handler)
}

func (ls launchServices) setDefaultHandler(uti string, role uint32, bundleID string) int32 {
	return ls.setDefault(nsStringFromGo(uti), role, nsStringFromGo(bundleID))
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
