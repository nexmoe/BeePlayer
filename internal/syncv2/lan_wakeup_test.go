package syncv2

import (
	"bytes"
	"errors"
	"strconv"
	"testing"
	"testing/synctest"
	"time"
)

func TestLANWakeupTags(t *testing.T) {
	keys := &KeySet{MetaKey: make([]byte, 32)}
	for i := range keys.MetaKey {
		keys.MetaKey[i] = byte(i)
	}
	v, d, ok := LANWakeupTags(keys, "my-vault", "living-room")
	if !ok || v != "9c017c619f584b2019dacfd88c3c2a09" || d != "ca6ff5fa11e3e97e" || BonjourWakeupServiceType != "_beeplayer-sync._udp" {
		t.Fatal(v, d, ok)
	}
	if txt := wakeupTXT(v, d, "42"); !bytes.Equal(txt, []byte("\x22v="+v+"\x12d="+d+"\x04s=42")) {
		t.Fatalf("unexpected TXT wire format %x", txt)
	}
	for _, tc := range []struct {
		keys *KeySet
		v, d string
	}{
		{nil, "v", "d"}, {&KeySet{MetaKey: make([]byte, 31)}, "v", "d"},
		{keys, "", "device"}, {keys, "vault", ""}, {keys, "v|ault", "device"}, {keys, "vault", "de\x00vice"},
	} {
		if v, d, ok := LANWakeupTags(tc.keys, tc.v, tc.d); ok || v != "" || d != "" {
			t.Fatal(v, d, ok)
		}
	}
	other, same, _ := LANWakeupTags(keys, "other-vault", "living-room")
	if other == v || same != d {
		t.Fatal("vault isolation")
	}
	keys.MetaKey[0]++
	other, _, _ = LANWakeupTags(keys, "my-vault", "living-room")
	if other == v {
		t.Fatal("key isolation")
	}
}

func TestLANWakeupFilter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := NewLANWakeupFilter("vault", "self")
		if f.Accept("other", "peer", "1") || f.Accept("vault", "self", "1") ||
			f.Accept("vault", "", "1") || f.Accept("vault", "peer", "") ||
			f.AcceptTXT(append(wakeupTXT("vault", "peer", "1"), 5, 'x')) {
			t.Fatal("unrelated or malformed nudge")
		}
		if !f.AcceptTXT(wakeupTXT("vault", "peer", "1")) {
			t.Fatal("missed first nudge")
		}
		time.Sleep(499 * time.Millisecond)
		if f.Accept("vault", "peer", "2") || f.Accept("vault", "second", "3") {
			t.Fatal("unthrottled burst")
		}
		time.Sleep(time.Millisecond)
		if f.Accept("vault", "peer", "1") || f.Accept("vault", "peer", "2") {
			t.Fatal("duplicate")
		}
		if !f.Accept("vault", "second", "1") {
			t.Fatal("sequence numbers must be scoped to sender")
		}
		for i := range 1024 {
			f.Accept("vault", "peer", strconv.Itoa(i))
		}
		if len(f.seen) > len(f.recent) {
			t.Fatal("unbounded cache")
		}
		time.Sleep(time.Second)
		if f.Accept("vault", "peer", "1023") || !f.Accept("vault", "peer", "1") {
			t.Fatal("wrong eviction order")
		}
	})
}

type testWakeup struct {
	v, d                  string
	notify                func()
	starts, nudges, stops int
	startErr              error
}

func (w *testWakeup) Start(v, d string, notify func()) error {
	w.starts++
	w.v, w.d, w.notify = v, d, notify
	return w.startErr
}
func (w *testWakeup) Nudge() error {
	w.nudges++
	return errors.New("best-effort nudge failed")
}
func (w *testWakeup) Stop() { w.stops++ }

func TestEngineLANWakeup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		b := &countingCloud{MemoryCloudKitBackend: NewMemoryCloudKitBackend()}
		e, store := testDevice(t, b, "phone")
		w := new(testWakeup)
		e.opts.Wakeup = w
		e.SetForeground(true)
		if w.starts != 0 {
			t.Fatal("started before registration")
		}
		mustSync(t, e.Start(ctx))
		synctest.Wait()
		v, d, _ := LANWakeupTags(e.opts.Keys, "test", "phone")
		if w.v != v || w.d != d || w.notify == nil || w.starts != 1 {
			t.Fatal("wrong registration", w)
		}
		b.check(t, cloudCalls{meta: 3, devices: 1, checkpoints: 1, changes: 2})
		w.notify()
		synctest.Wait()
		b.check(t, cloudCalls{changes: 1})
		mustSync(t, e.PushPending(ctx))
		if w.nudges != 0 {
			t.Fatal("nudged for empty push")
		}
		store.add(DomainPlayback, 201)
		mustSync(t, e.PushPending(ctx))
		synctest.Wait()
		if w.nudges != 1 {
			t.Fatal("expected one nudge for two batches", w.nudges)
		}
		mustSync(t, e.PushLibraryCheckpoint(ctx, "nas"))
		synctest.Wait()
		if w.nudges != 2 {
			t.Fatal("missing checkpoint nudge")
		}
		mustSync(t, e.SyncNow(ctx))
		if w.nudges != 2 {
			t.Fatal("empty sync nudged peers")
		}
		e.SetForeground(false)
		e.SetForeground(false)
		store.add(DomainPlayback, 1)
		mustSync(t, e.PushPending(ctx))
		synctest.Wait()
		if w.stops != 1 || w.nudges != 2 {
			t.Fatal("LAN active while backgrounded")
		}
		e.SetForeground(true)
		e.SetForeground(true)
		e.Close()
		e.Close()
		e.SetForeground(true)
		if w.starts != 2 || w.stops != 2 {
			t.Fatal("unbalanced lifecycle", w)
		}
	})
}

func TestOptionalLANWakeup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, store := testDevice(t, NewMemoryCloudKitBackend(), "phone")
		w := &testWakeup{startErr: errors.New("permission denied")}
		e.opts.Wakeup = w
		mustSync(t, e.Start(t.Context()))
		synctest.Wait()
		if w.starts != 0 {
			t.Fatal("LAN started in background")
		}
		e.SetForeground(true)
		store.add(DomainPlayback, 1)
		mustSync(t, e.PushPending(t.Context()))
		synctest.Wait()
		if w.starts != 1 || w.nudges != 0 || e.Status().PendingCount != 0 {
			t.Fatal("LAN failure blocked push")
		}
	})
}
