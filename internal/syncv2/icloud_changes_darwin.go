//go:build darwin && !ios

package syncv2

import (
	"context"
	"slices"
	"sync"

	"github.com/ebitengine/purego/objc"
)

// Record callbacks and operation completions can run on different queues.
// Do not let a per-record failure advance the persisted zone token.
type nativePage struct {
	mu      sync.Mutex
	changes CKChanges
	err     error
}

func (p *nativePage) collect(record, failure objc.ID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return
	}
	if p.err = nativeError(failure); p.err != nil {
		return
	}
	r, err := readRecord(record, false)
	if err != nil {
		p.err = err
		return
	}
	p.changes.Records = append(p.changes.Records, r)
}

func (p *nativePage) result(opErr error) (CKChanges, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return CKChanges{}, p.err
	}
	if opErr != nil {
		return CKChanges{}, opErr
	}
	return p.changes, nil
}

func (p *nativePage) install(op objc.ID, selector, legacySelector string) objc.Block {
	var block objc.Block
	if objc.Send[bool](op, objc.RegisterName("respondsToSelector:"), objc.RegisterName(selector)) {
		block = objc.NewBlock(func(_ objc.Block, _ objc.ID, record, failure objc.ID) { p.collect(record, failure) })
	} else {
		selector = legacySelector
		block = objc.NewBlock(func(_ objc.Block, record objc.ID) { p.collect(record, 0) })
	}
	send(op, selector, block)
	return block
}

func one(obj objc.ID) objc.ID { return send(class("NSArray"), "arrayWithObject:", obj) }

// ListRecords scans BeePlayerSyncZone via record-zone changes instead of
// CKQuery so freshly provisioned CloudKit containers work without manual
// recordName query indexes in CloudKit Dashboard. Large CKAssets are omitted.
func (b *nativeCloudKit) ListRecords(ctx context.Context, kinds ...string) ([]CKRecord, error) {
	seen := make(map[string]CKRecord)
	token := ""
	for {
		changes, err := b.FetchChanges(ctx, token, 200)
		if err != nil {
			return nil, err
		}
		for _, r := range changes.Records {
			if slices.Contains(kinds, r.RecordType) {
				seen[r.RecordName] = r
			}
		}
		if !changes.More || changes.Token == "" || changes.Token == token {
			break
		}
		token = changes.Token
	}
	records := make([]CKRecord, 0, len(seen))
	for _, r := range seen {
		records = append(records, r)
	}
	return records, nil
}

func archiveToken(token objc.ID) (string, error) {
	if token == 0 {
		return "", ErrTokenExpired
	}
	data := send(class("NSKeyedArchiver"), "archivedDataWithRootObject:requiringSecureCoding:error:", token, true, uintptr(0))
	if data == 0 {
		return "", ErrTokenExpired
	}
	return encode64(goData(data)), nil
}

func restoreToken(token string) (objc.ID, error) {
	raw, err := decode64(token, -1)
	if err != nil || len(raw) == 0 {
		return 0, ErrTokenExpired
	}
	value := send(class("NSKeyedUnarchiver"), "unarchivedObjectOfClass:fromData:error:", class("CKServerChangeToken"), nsData(raw), uintptr(0))
	if value == 0 {
		return 0, ErrTokenExpired
	}
	return value, nil
}

func (b *nativeCloudKit) FetchChanges(ctx context.Context, token string, limit int) (CKChanges, error) {
	defer pool()()
	if err := b.ensureZone(ctx); err != nil {
		return CKChanges{}, err
	}
	config := alloc("CKFetchRecordZoneChangesConfiguration", "init")
	if token != "" {
		prev, err := restoreToken(token)
		if err != nil {
			return CKChanges{}, err
		}
		send(config, "setPreviousServerChangeToken:", prev)
	}
	if limit > 0 {
		send(config, "setResultsLimit:", limit)
	}
	send(config, "setDesiredKeys:", one(str("data")))
	zone := b.zoneID()
	configs := send(class("NSDictionary"), "dictionaryWithObject:forKey:", config, zone)
	op := alloc("CKFetchRecordZoneChangesOperation", "initWithRecordZoneIDs:configurationsByRecordZoneID:", one(zone), configs)
	send(op, "setFetchAllChanges:", false)
	page := new(nativePage)
	changed := page.install(op, "setRecordWasChangedBlock:", "setRecordChangedBlock:")
	defer changed.Release()
	zoneDone := objc.NewBlock(func(_ objc.Block, _, serverToken, _ objc.ID, more bool, failure objc.ID) {
		page.mu.Lock()
		defer page.mu.Unlock()
		if page.err != nil {
			return
		}
		if page.err = nativeError(failure); page.err != nil {
			return
		}
		page.changes.Token, page.err = archiveToken(serverToken)
		page.changes.More = more
	})
	defer zoneDone.Release()
	done := make(chan error, 1)
	finished := objc.NewBlock(func(_ objc.Block, failure objc.ID) { done <- nativeError(failure) })
	defer finished.Release()
	send(op, "setRecordZoneFetchCompletionBlock:", zoneDone)
	send(op, "setFetchRecordZoneChangesCompletionBlock:", finished)
	send(b.db, "addOperation:", op)
	select {
	case err := <-done:
		changes, err := page.result(err)
		if err == nil && changes.Token == "" {
			err = ErrTokenExpired
		}
		return changes, err
	case <-ctx.Done():
		send(op, "cancel")
		return CKChanges{}, ctx.Err()
	}
}

// Fetch the server change tag and generation without downloading the old
// CKAsset. Saving the returned CKRecord also preserves CloudKit's version
// check if another writer races the generation comparison.
func (b *nativeCloudKit) fetchCheckpointHeader(ctx context.Context, id objc.ID) (objc.ID, error) {
	op := alloc("CKFetchRecordsOperation", "initWithRecordIDs:", one(id))
	send(op, "setDesiredKeys:", one(str("data")))
	perRecord := make(chan nativeResult, 1)
	each := objc.NewBlock(func(_ objc.Block, record, _ objc.ID, failure objc.ID) {
		perRecord <- nativeResult{send(record, "retain"), nativeError(failure)}
	})
	defer each.Release()
	done := make(chan nativeResult, 1)
	finished := objc.NewBlock(func(_ objc.Block, _, failure objc.ID) {
		select {
		case r := <-perRecord:
			if r.err == nil {
				r.err = nativeError(failure)
			}
			done <- r
		default:
			err := nativeError(failure)
			if err == nil {
				err = ErrInvalidRecord
			}
			done <- nativeResult{err: err}
		}
	})
	defer finished.Release()
	send(op, "setPerRecordCompletionBlock:", each)
	send(op, "setFetchRecordsCompletionBlock:", finished)
	send(b.db, "addOperation:", op)
	obj, err := awaitResult(ctx, done)
	if ctx.Err() != nil {
		send(op, "cancel")
		return 0, ctx.Err()
	}
	return obj, err
}
