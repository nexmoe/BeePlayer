package syncv2

import (
	"encoding/json"
	"testing"
)

func TestMerge(t *testing.T) {
	t.Run("user keeps watched status or a meaningful lead after an accidental restart", func(t *testing.T) {
		// Given a device opening the first fifteen seconds on a second screen
		restart := SyncOp{Domain: DomainPlayback, Kind: "watch_progress", HLC: HLC{60001, 0, "b"}, Payload: json.RawMessage(`{"position_sec":3,"watched":false}`)}
		for _, raw := range []string{`{"watched":true}`, `{"position_sec":2530}`, `{"position_sec":18}`} {
			old := SyncOp{Domain: DomainPlayback, Kind: "watch_progress", HLC: HLC{1, 0, "a"}, Payload: json.RawMessage(raw)}
			// When both clients merge in opposite orders, exactly a minute apart
			if !ShouldRejectWatchRollback(old, restart) || ShouldApplyOp(old, restart) || !ShouldApplyOp(restart, old) {
				t.Error("rollback", raw)
			}
			// Then genuine restarts after the window, later positions, watches and deletions remain possible
			late := restart
			late.HLC.PhysicalMS++
			if !ShouldApplyOp(old, late) || ShouldApplyOp(late, old) {
				t.Error("late restart", raw)
			}
			later := restart
			later.Payload = json.RawMessage(`{"position_sec":15}`)
			if !ShouldApplyOp(old, later) {
				t.Error("position 15", raw)
			}
			later.Payload = json.RawMessage(`{"watched":true}`)
			if !ShouldApplyOp(old, later) {
				t.Error("watched", raw)
			}
			later.Deleted = true
			later.Payload = nil
			if !ShouldApplyOp(old, later) {
				t.Error("delete", raw)
			}
		}
	})
	t.Run("user keeps a manual scrape until explicitly unlocking with a newer timestamp", func(t *testing.T) {
		// Given locked metadata and a later automatic scrape
		locked := SyncOp{Domain: DomainLibrary, Kind: "media_items", HLC: HLC{10, 0, "a"}, Payload: json.RawMessage(`{"scrape_locked":true}`)}
		auto := locked
		auto.HLC.Logical++
		auto.Payload = json.RawMessage(`{"scrape_locked":false}`)
		// When the automatic record arrives before or after the manual one
		if ShouldApplyOp(locked, auto) || !ShouldApplyOp(auto, locked) {
			t.Fatal("lost lock")
		}
		// Then only an explicit, newer override removes the lock
		auto.Payload = json.RawMessage(`{"scrape_locked":false,"scrape_locked_override":true}`)
		if !ShouldApplyOp(locked, auto) || ShouldApplyOp(auto, locked) {
			t.Fatal("explicit unlock ignored")
		}
		auto.HLC = locked.HLC
		if ShouldApplyOp(locked, auto) || !ShouldApplyOp(auto, locked) {
			t.Fatal("stale unlock")
		}
		auto.Deleted = true
		if !ShouldApplyOp(locked, auto) {
			t.Fatal("tombstone lost")
		}
	})
}
