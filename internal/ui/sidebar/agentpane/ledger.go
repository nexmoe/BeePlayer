// Adapted from Alma desktop-native/internal/ledger/ledger.go (53ed35a2f).
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package agentpane

import "github.com/nexmoe/BeePlayer/internal/harness"

// SQLite supplies a monotonic revision per thread in place of a wall-clock
// request stamp. The workspace lock protects both the ledger and its rows.
const maxEntries = 1000

type threadLedger struct{ liveWrites, tombstones ordered }

func (l *threadLedger) record(p *harness.ThreadPatch) {
	for _, id := range p.RemovedMessageIDs {
		l.tombstones.set(id, p.Seq)
		l.liveWrites.del(id)
	}
	for _, m := range p.Messages {
		l.liveWrites.set(m.ID, p.Seq)
	}
}
func (l *threadLedger) isTombstoned(id string) bool { _, ok := l.tombstones.get(id); return ok }

func (l *threadLedger) reconcileSnapshot(prev *harness.Thread, snapshot harness.Thread) harness.Thread {
	prevByID := map[string]*harness.Message{}
	if prev != nil {
		for i := range prev.Messages {
			prevByID[prev.Messages[i].ID] = &prev.Messages[i]
		}
	}
	base := make([]harness.Message, 0, len(snapshot.Messages))
	for _, sm := range snapshot.Messages {
		if l.isTombstoned(sm.ID) {
			continue
		}
		live, ok := prevByID[sm.ID]
		delete(prevByID, sm.ID)
		lt, written := l.liveWrites.get(sm.ID)
		if ok && written && lt >= snapshot.Seq {
			sm = *live
		}
		base = append(base, sm)
	}
	if prev != nil {
		for _, lm := range prev.Messages {
			if prevByID[lm.ID] == nil || l.isTombstoned(lm.ID) {
				continue
			}
			if lt, ok := l.liveWrites.get(lm.ID); ok && lt >= snapshot.Seq {
				base = append(base, lm)
			}
		}
	}
	snapshot.Messages = base
	return snapshot
}

type ordered struct {
	m    map[string]int64
	keys []string
}

func (o *ordered) get(k string) (int64, bool) {
	v, ok := o.m[k]
	return v, ok
}

func (o *ordered) set(k string, v int64) {
	if o.m == nil {
		o.m = map[string]int64{}
	}
	if _, ok := o.m[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.m[k] = v
	if len(o.m) > maxEntries {
		for len(o.m) > maxEntries && len(o.keys) > 0 {
			old := o.keys[0]
			o.keys = o.keys[1:]
			delete(o.m, old)
		}
	}
}

func (o *ordered) del(k string) {
	if _, ok := o.m[k]; !ok {
		return
	}
	delete(o.m, k)
	for i, key := range o.keys {
		if key == k {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			break
		}
	}
}
