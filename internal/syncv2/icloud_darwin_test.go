//go:build darwin && !ios

package syncv2

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestApplePlatform(t *testing.T) {
	t.Run("user running an unsigned developer binary gets an actionable iCloud status", func(t *testing.T) {
		// Given a standalone Go test binary without an entitled app bundle
		tr := NewICloudTransport()
		// When probing availability
		err := tr.Available(t.Context())
		// Then the probe cannot instantiate an unentitled CKContainer
		if !errors.Is(err, ErrICloudUnavailable) || !strings.Contains(err.Error(), "signed") {
			t.Fatal(err)
		}
		if _, err := tr.FetchManifest(t.Context()); !errors.Is(err, ErrICloudUnavailable) {
			t.Fatal(err)
		}
	})
	t.Run("user can encode a native record and skip a large asset in a change page", func(t *testing.T) {
		// Given the local SDK runtime, without opening a CloudKit account or database
		if _, err := openFramework("Foundation"); err != nil {
			t.Fatal(err)
		}
		defer pool()()
		if _, err := openFramework("CloudKit"); err != nil {
			t.Fatal(err)
		}
		// When the native bridge handles byte and string fields
		raw := []byte{0, 1, 2, 255}
		r := alloc("CKRecord", "initWithRecordType:", str(RecordCheckpoint))
		send(r, "setObject:forKey:", nsData(raw), str("data"))
		got, err := readRecord(r, false)
		// Then the inline data survives and a missing required asset is rejected
		if err != nil || !bytes.Equal(got.Data, raw) || got.RecordType != RecordCheckpoint || got.Asset != nil {
			t.Fatal(got, err)
		}
		if _, err := readRecord(r, true); !errors.Is(err, ErrInvalidRecord) {
			t.Fatal(err)
		}
		if _, err := restoreToken("not a token"); !errors.Is(err, ErrTokenExpired) {
			t.Fatal(err)
		}
	})
}

func TestNativeRecordChanges(t *testing.T) {
	t.Run("user keeps their cursor when a per-record CloudKit error occurs", func(t *testing.T) {
		// Given real local SDK zone, record, and operation objects without network access
		if _, err := openFramework("Foundation"); err != nil {
			t.Fatal(err)
		}
		defer pool()()
		if _, err := openFramework("CloudKit"); err != nil {
			t.Fatal(err)
		}
		if id, err := entitledContainer(); err == nil || id != "" {
			t.Fatal("unexpected signed container", id)
		}
		b := &nativeCloudKit{zone: alloc("CKRecordZone", "initWithZoneName:", str(CloudKitZone))}
		id := b.recordID("batch-1")
		record := alloc("CKRecord", "initWithRecordType:recordID:", str(RecordBatch), id)
		send(record, "setObject:forKey:", nsData([]byte("delta")), str("data"))
		op := alloc("CKFetchRecordZoneChangesOperation", "initWithRecordZoneIDs:configurationsByRecordZoneID:", one(b.zoneID()), uintptr(0))
		page := new(nativePage)
		changed := page.install(op, "setRecordWasChangedBlock:", "setRecordChangedBlock:")
		defer changed.Release()
		// When a page receives a valid record followed by a native token expiry
		page.collect(record, 0)
		ok, err := page.result(nil)
		if err != nil || len(ok.Records) != 1 || ok.Records[0].RecordName != "batch-1" || string(ok.Records[0].Data) != "delta" {
			t.Fatal(err, ok)
		}
		expired := send(class("NSError"), "errorWithDomain:code:userInfo:", str("CKErrorDomain"), 21, uintptr(0))
		page.collect(0, expired)
		// Then the partial page is discarded and cannot advance the cursor
		if p, err := page.result(nil); !errors.Is(err, ErrTokenExpired) || len(p.Records) != 0 {
			t.Fatal(err, p)
		}
		for code, want := range map[int]error{9: ErrICloudUnavailable, 11: ErrRecordNotFound, 14: ErrRecordConflict, 26: ErrRecordNotFound, 28: ErrRecordNotFound} {
			v := send(class("NSError"), "errorWithDomain:code:userInfo:", str("CKErrorDomain"), code, uintptr(0))
			if err := nativeError(v); !errors.Is(err, want) {
				t.Fatal(code, err)
			}
		}
	})
}
