//go:build darwin && !ios

package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
)

type syncSecurityAPI struct {
	copyMatching func(objc.ID, *objc.ID) int32
	add          func(objc.ID, uintptr) int32
	update       func(objc.ID, objc.ID) int32
	deleteItem   func(objc.ID) int32
	attr         map[string]objc.ID
}

// Resolve both the functions and the exported CFString constants lazily.
// Missing framework symbols must not prevent an unsigned build from starting.
var syncSecurity = sync.OnceValues(func() (*syncSecurityAPI, error) {
	lib, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, errSyncKeychainUnavailable
	}
	api := &syncSecurityAPI{attr: make(map[string]objc.ID)}
	for name, fn := range map[string]any{
		"SecItemCopyMatching": &api.copyMatching, "SecItemAdd": &api.add,
		"SecItemUpdate": &api.update, "SecItemDelete": &api.deleteItem,
	} {
		addr, err := purego.Dlsym(lib, name)
		if err != nil || addr == 0 {
			return nil, errSyncKeychainUnavailable
		}
		purego.RegisterFunc(fn, addr)
	}
	for _, name := range []string{
		"kSecClass", "kSecClassGenericPassword", "kSecAttrService", "kSecAttrAccount",
		"kSecUseDataProtectionKeychain", "kSecAttrSynchronizable", "kSecAttrAccessible",
		"kSecAttrAccessibleAfterFirstUnlock", "kSecReturnData", "kSecValueData", "kCFBooleanTrue",
	} {
		addr, err := purego.Dlsym(purego.RTLD_DEFAULT, name)
		if err != nil || addr == 0 {
			return nil, errSyncKeychainUnavailable
		}
		// dlsym returns the address of the constant holding the CF object.
		api.attr[name] = **(**objc.ID)(unsafe.Pointer(&addr))
	}
	return api, nil
})

func keychainMessage(obj objc.ID, selector string, args ...any) objc.ID {
	return obj.Send(objc.RegisterName(selector), args...)
}

func syncKeychainStatus(status int32) error {
	switch status {
	case 0:
		return nil
	case -34018: // errSecMissingEntitlement, including ad hoc signing and go test
		return errSyncKeychainUnavailable
	case -25300: // errSecItemNotFound
		return fs.ErrNotExist
	default:
		return fmt.Errorf("sync keychain: OSStatus %d", status)
	}
}

func withSyncKeychain(ctx context.Context, account string, run func(*syncSecurityAPI, objc.ID) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	api, err := syncSecurity()
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := keychainMessage(objc.ID(objc.GetClass("NSAutoreleasePool")), "new")
	defer keychainMessage(pool, "drain")
	str := func(s string) objc.ID {
		return keychainMessage(objc.ID(objc.GetClass("NSString")), "stringWithUTF8String:", s)
	}
	q := keychainMessage(objc.ID(objc.GetClass("NSMutableDictionary")), "dictionary")
	a := api.attr
	keychainMessage(q, "setObject:forKey:", a["kSecClassGenericPassword"], a["kSecClass"])
	keychainMessage(q, "setObject:forKey:", str("io.beeplayer.app.syncv2"), a["kSecAttrService"])
	keychainMessage(q, "setObject:forKey:", str(account), a["kSecAttrAccount"])
	keychainMessage(q, "setObject:forKey:", a["kCFBooleanTrue"], a["kSecUseDataProtectionKeychain"])
	keychainMessage(q, "setObject:forKey:", a["kCFBooleanTrue"], a["kSecAttrSynchronizable"])
	return run(api, q)
}

func (platformSyncKeychain) Get(ctx context.Context, account string) ([]byte, error) {
	var key []byte
	err := withSyncKeychain(ctx, account, func(api *syncSecurityAPI, q objc.ID) error {
		keychainMessage(q, "setObject:forKey:", api.attr["kCFBooleanTrue"], api.attr["kSecReturnData"])
		var data objc.ID
		if err := syncKeychainStatus(api.copyMatching(q, &data)); err != nil {
			return err
		}
		defer keychainMessage(data, "release")
		if keychainMessage(data, "length") != 32 {
			return syncv2.ErrInvalidKey
		}
		key = make([]byte, 32)
		keychainMessage(data, "getBytes:length:", &key[0], len(key))
		return nil
	})
	return key, err
}

func (platformSyncKeychain) Set(ctx context.Context, account string, key []byte) error {
	if len(key) != 32 {
		return syncv2.ErrInvalidKey
	}
	return withSyncKeychain(ctx, account, func(api *syncSecurityAPI, q objc.ID) error {
		data := keychainMessage(objc.ID(objc.GetClass("NSData")), "dataWithBytes:length:", &key[0], len(key))
		attrs := keychainMessage(objc.ID(objc.GetClass("NSMutableDictionary")), "dictionary")
		keychainMessage(attrs, "setObject:forKey:", data, api.attr["kSecValueData"])
		keychainMessage(attrs, "setObject:forKey:", api.attr["kSecAttrAccessibleAfterFirstUnlock"], api.attr["kSecAttrAccessible"])
		item := keychainMessage(objc.ID(objc.GetClass("NSMutableDictionary")), "dictionaryWithDictionary:", q)
		keychainMessage(item, "addEntriesFromDictionary:", attrs)
		status := api.add(item, 0)
		if status == -25299 { // errSecDuplicateItem
			// Never delete a working key before the replacement is saved.
			status = api.update(q, attrs)
		}
		return syncKeychainStatus(status)
	})
}

func (platformSyncKeychain) Delete(ctx context.Context, account string) error {
	return withSyncKeychain(ctx, account, func(api *syncSecurityAPI, q objc.ID) error {
		err := syncKeychainStatus(api.deleteItem(q))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	})
}
