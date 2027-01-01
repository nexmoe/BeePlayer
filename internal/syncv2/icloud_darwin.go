//go:build darwin && !ios

package syncv2

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// All Cocoa objects returned by these helpers are borrowed or autoreleased
// unless explicitly retained. Each entry point owns a thread-local pool.
func send(id objc.ID, sel string, args ...any) objc.ID {
	return id.Send(objc.RegisterName(sel), args...)
}

func class(name string) objc.ID { return objc.ID(objc.GetClass(name)) }
func str(value string) objc.ID  { return send(class("NSString"), "stringWithUTF8String:", value) }
func goString(value objc.ID) string {
	if value == 0 {
		return ""
	}
	return objc.Send[string](value, objc.RegisterName("UTF8String"))
}

func pool() func() {
	runtime.LockOSThread()
	p := send(class("NSAutoreleasePool"), "new")
	return func() { send(p, "drain"); runtime.UnlockOSThread() }
}

func alloc(name, init string, args ...any) objc.ID {
	obj := send(send(class(name), "alloc"), init, args...)
	return send(obj, "autorelease")
}

func nsData(b []byte) objc.ID {
	if len(b) == 0 {
		return send(class("NSData"), "data")
	}
	return send(class("NSData"), "dataWithBytes:length:", &b[0], len(b))
}

func goData(v objc.ID) []byte {
	if v == 0 || !objc.Send[bool](v, objc.RegisterName("isKindOfClass:"), class("NSData")) {
		return nil
	}
	n := int(send(v, "length"))
	if n == 0 {
		return nil
	}
	b := make([]byte, n)
	send(v, "getBytes:length:", &b[0], n)
	return b
}

type nativeCloudKit struct {
	container, db, zone objc.ID
	mu                  sync.Mutex
	ready               bool
	listeners           map[uint64]func()
	next                uint64
}

var platformBackend = sync.OnceValue(probeCloudKit)

func NewPlatformCloudKitBackend() CloudKitBackend { return platformBackend() }

func openFramework(name string) (uintptr, error) {
	return purego.Dlopen("/System/Library/Frameworks/"+name+".framework/"+name, purego.RTLD_NOW|purego.RTLD_GLOBAL)
}

func probeCloudKit() CloudKitBackend {
	if _, err := openFramework("Foundation"); err != nil {
		return unavailableBackend{err.Error()}
	}
	defer pool()()
	// CKContainer can raise an Objective-C exception in an unsigned process.
	// Neither defaultContainer nor containerWithIdentifier: is safe to probe
	// until the process has a bundle AND the CloudKit entitlements.
	bundle := send(class("NSBundle"), "mainBundle")
	if !strings.HasSuffix(goString(send(bundle, "bundlePath")), ".app") || goString(send(bundle, "bundleIdentifier")) == "" {
		return unavailableBackend{"a signed app bundle with iCloud entitlements is required"}
	}
	ident, err := entitledContainer()
	if err != nil {
		return unavailableBackend{err.Error()}
	}
	if _, err := openFramework("CloudKit"); err != nil {
		return unavailableBackend{err.Error()}
	}
	if class("CKContainer") == 0 || class("CKFetchRecordZoneChangesConfiguration") == 0 {
		return unavailableBackend{"CloudKit framework is unavailable"}
	}
	container := send(class("CKContainer"), "containerWithIdentifier:", str(ident))
	db := send(container, "privateCloudDatabase")
	zone := alloc("CKRecordZone", "initWithZoneName:", str(CloudKitZone))
	if container == 0 || db == 0 || zone == 0 {
		return unavailableBackend{"CloudKit private database is unavailable"}
	}
	// Shared for the process lifetime, including the application APNs callback.
	return &nativeCloudKit{container: send(container, "retain"), db: send(db, "retain"), zone: send(zone, "retain"), listeners: map[uint64]func(){}}
}

func entitledContainer() (string, error) {
	h, err := openFramework("Security")
	if err != nil {
		return "", err
	}
	create, err := purego.Dlsym(h, "SecTaskCreateFromSelf")
	if err != nil {
		return "", err
	}
	copyValue, err := purego.Dlsym(h, "SecTaskCopyValueForEntitlement")
	if err != nil {
		return "", err
	}
	release, err := purego.Dlsym(purego.RTLD_DEFAULT, "CFRelease")
	if err != nil {
		return "", err
	}
	var taskCreate func(uintptr) objc.ID
	var valueFor func(objc.ID, objc.ID, uintptr) objc.ID
	var free func(objc.ID)
	purego.RegisterFunc(&taskCreate, create)
	purego.RegisterFunc(&valueFor, copyValue)
	purego.RegisterFunc(&free, release)
	task := taskCreate(0)
	if task == 0 {
		return "", errors.New("cannot verify app signing entitlements")
	}
	defer free(task)
	services := valueFor(task, str("com.apple.developer.icloud-services"), 0)
	if services != 0 {
		defer free(services)
	}
	ids := valueFor(task, str("com.apple.developer.icloud-container-identifiers"), 0)
	if ids != 0 {
		defer free(ids)
	}
	if services == 0 || ids == 0 || !objc.Send[bool](services, objc.RegisterName("isKindOfClass:"), class("NSArray")) ||
		!objc.Send[bool](ids, objc.RegisterName("isKindOfClass:"), class("NSArray")) ||
		!objc.Send[bool](services, objc.RegisterName("containsObject:"), str("CloudKit")) || send(ids, "count") == 0 {
		return "", errors.New("app must be signed with iCloud CloudKit and container entitlements")
	}
	first := send(ids, "firstObject")
	if !objc.Send[bool](first, objc.RegisterName("isKindOfClass:"), class("NSString")) {
		return "", errors.New("invalid iCloud container entitlement")
	}
	id := goString(first)
	if !strings.HasPrefix(id, "iCloud.") || strings.Contains(id, "*") {
		return "", errors.New("missing explicit iCloud container identifier")
	}
	return id, nil
}

func nativeError(err objc.ID) error {
	if err == 0 {
		return nil
	}
	code := int(send(err, "code"))
	if goString(send(err, "domain")) == "CKErrorDomain" {
		switch code {
		case 11, 26, 28:
			return ErrRecordNotFound
		case 14:
			return ErrRecordConflict
		case 21:
			return ErrTokenExpired
		case 9:
			return fmt.Errorf("%w: no iCloud account", ErrICloudUnavailable)
		}
	}
	return fmt.Errorf("CloudKit (%d): %s", code, goString(send(err, "localizedDescription")))
}

func (b *nativeCloudKit) Available(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	defer pool()()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	completion := objc.NewBlock(func(_ objc.Block, status int64, failure objc.ID) {
		if err := nativeError(failure); err != nil {
			done <- fmt.Errorf("%w: %v", ErrICloudUnavailable, err)
			return
		}
		if status == 1 {
			done <- nil
			return
		}
		reason := map[int64]string{2: "iCloud access restricted", 3: "no signed-in iCloud account", 4: "iCloud account temporarily unavailable"}[status]
		if reason == "" {
			reason = "could not determine iCloud account status"
		}
		done <- fmt.Errorf("%w: %s", ErrICloudUnavailable, reason)
	})
	defer completion.Release()
	send(b.container, "accountStatusWithCompletionHandler:", completion)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("%w: %w", ErrICloudUnavailable, ctx.Err())
	}
}

// A completion may outlive its caller. Transfer a retained result to the
// requesting thread and release it even if the caller has canceled.
type nativeResult struct {
	obj objc.ID
	err error
}

func awaitResult(ctx context.Context, done <-chan nativeResult) (objc.ID, error) {
	select {
	case r := <-done:
		return send(r.obj, "autorelease"), r.err
	case <-ctx.Done():
		go func() { r := <-done; send(r.obj, "release") }()
		return 0, ctx.Err()
	}
}

func (b *nativeCloudKit) call(ctx context.Context, sel string, arg objc.ID, cleanup func()) (objc.ID, error) {
	if err := ctx.Err(); err != nil {
		if cleanup != nil {
			cleanup()
		}
		return 0, err
	}
	done := make(chan nativeResult, 1)
	block := objc.NewBlock(func(_ objc.Block, value, failure objc.ID) {
		if cleanup != nil {
			cleanup()
		}
		done <- nativeResult{send(value, "retain"), nativeError(failure)}
	})
	defer block.Release()
	send(b.db, sel, arg, block)
	return awaitResult(ctx, done)
}

func (b *nativeCloudKit) zoneID() objc.ID { return send(b.zone, "zoneID") }
func (b *nativeCloudKit) recordID(name string) objc.ID {
	return alloc("CKRecordID", "initWithRecordName:zoneID:", str(name), b.zoneID())
}

func (b *nativeCloudKit) ensureZone(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ready {
		return ctx.Err()
	}
	_, err := b.call(ctx, "fetchRecordZoneWithID:completionHandler:", b.zoneID(), nil)
	if errors.Is(err, ErrRecordNotFound) {
		_, err = b.call(ctx, "saveRecordZone:completionHandler:", b.zone, nil)
		if errors.Is(err, ErrRecordConflict) {
			err = nil
		}
	}
	b.ready = err == nil
	return err
}

func readRecord(v objc.ID, includeAsset bool) (CKRecord, error) {
	r := CKRecord{RecordType: goString(send(v, "recordType")), RecordName: goString(send(send(v, "recordID"), "recordName")), Data: goData(send(v, "objectForKey:", str("data")))}
	if includeAsset && r.RecordType == RecordCheckpoint {
		asset := send(v, "objectForKey:", str("asset"))
		if asset == 0 || !objc.Send[bool](asset, objc.RegisterName("isKindOfClass:"), class("CKAsset")) {
			return r, ErrInvalidRecord
		}
		path := goString(send(send(asset, "fileURL"), "path"))
		data, err := os.ReadFile(path)
		if err != nil {
			return r, err
		}
		r.Asset = data
	}
	return r, nil
}

func (b *nativeCloudKit) FetchRecord(ctx context.Context, name string) (CKRecord, error) {
	defer pool()()
	if err := b.ensureZone(ctx); err != nil {
		return CKRecord{}, err
	}
	obj, err := b.call(ctx, "fetchRecordWithID:completionHandler:", b.recordID(name), nil)
	if err != nil {
		return CKRecord{}, err
	}
	return readRecord(obj, true)
}

func (b *nativeCloudKit) SaveRecord(ctx context.Context, r CKRecord) error {
	defer pool()()
	if err := b.ensureZone(ctx); err != nil {
		return err
	}
	id := b.recordID(r.RecordName)
	var obj objc.ID
	if r.RecordType == RecordDevice || r.RecordType == RecordCheckpoint {
		var err error
		if r.RecordType == RecordCheckpoint {
			obj, err = b.fetchCheckpointHeader(ctx, id)
		} else {
			obj, err = b.call(ctx, "fetchRecordWithID:completionHandler:", id, nil)
		}
		if err != nil && !errors.Is(err, ErrRecordNotFound) {
			return err
		}
		if obj != 0 && goString(send(obj, "recordType")) != r.RecordType {
			return ErrRecordConflict
		}
		if obj != 0 && r.RecordType == RecordCheckpoint {
			old, err := readRecord(obj, false)
			if err != nil {
				return err
			}
			if err := checkCheckpointUpdate(old, r); err != nil {
				return err
			}
		}
	}
	if obj == 0 {
		obj = alloc("CKRecord", "initWithRecordType:recordID:", str(r.RecordType), id)
	}
	send(obj, "setObject:forKey:", nsData(r.Data), str("data"))
	var cleanup func()
	if r.Asset != nil {
		file, err := os.CreateTemp("", "bee-sync-*.asset")
		if err != nil {
			return err
		}
		cleanup = func() { _ = os.Remove(file.Name()) }
		_, err = file.Write(r.Asset)
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			cleanup()
			return errors.Join(err, closeErr)
		}
		url := send(class("NSURL"), "fileURLWithPath:", str(file.Name()))
		asset := alloc("CKAsset", "initWithFileURL:", url)
		send(obj, "setObject:forKey:", asset, str("asset"))
	}
	_, err := b.call(ctx, "saveRecord:completionHandler:", obj, cleanup)
	if errors.Is(err, ErrRecordConflict) && r.RecordType == RecordBatch {
		prev, fetchErr := b.FetchRecord(ctx, r.RecordName)
		if fetchErr == nil && prev.RecordType == RecordBatch && bytes.Equal(prev.Data, r.Data) {
			return nil
		}
	}
	return err
}

func (b *nativeCloudKit) DeleteRecord(ctx context.Context, name string) error {
	defer pool()()
	if err := b.ensureZone(ctx); err != nil {
		return err
	}
	_, err := b.call(ctx, "deleteRecordWithID:completionHandler:", b.recordID(name), nil)
	return err
}

func (b *nativeCloudKit) ResetZone(ctx context.Context) error {
	defer pool()()
	b.mu.Lock()
	defer b.mu.Unlock()
	_, err := b.call(ctx, "deleteRecordZoneWithID:completionHandler:", b.zoneID(), nil)
	b.ready = false
	if errors.Is(err, ErrRecordNotFound) {
		return nil
	}
	return err
}

func (b *nativeCloudKit) Subscribe(ctx context.Context, fn func()) (func(), error) {
	defer pool()()
	if err := b.ensureZone(ctx); err != nil {
		return nil, err
	}
	id := str(CloudKitSubscription)
	_, err := b.call(ctx, "fetchSubscriptionWithID:completionHandler:", id, nil)
	if errors.Is(err, ErrRecordNotFound) {
		sub := alloc("CKDatabaseSubscription", "initWithSubscriptionID:", id)
		info := alloc("CKNotificationInfo", "init")
		send(info, "setShouldSendContentAvailable:", true)
		send(sub, "setNotificationInfo:", info)
		_, err = b.call(ctx, "saveSubscription:completionHandler:", sub, nil)
	}
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.next++
	n := b.next
	b.listeners[n] = fn
	b.mu.Unlock()
	remove := func() { b.mu.Lock(); delete(b.listeners, n); b.mu.Unlock() }
	stop := context.AfterFunc(ctx, remove)
	return func() { stop(); remove() }, nil
}

// NotifyCloudKitWakeup forwards application:didReceiveRemoteNotification:
// for this database subscription. The host owns APNs registration.
func NotifyCloudKitWakeup(subscriptionID string) {
	if subscriptionID != CloudKitSubscription {
		return
	}
	b, ok := platformBackend().(*nativeCloudKit)
	if !ok {
		return
	}
	b.mu.Lock()
	var fns []func()
	for _, fn := range b.listeners {
		fns = append(fns, fn)
	}
	b.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}
