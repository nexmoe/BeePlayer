package syncv2

import (
	"encoding/json"
	"time"
)

const TombstoneRetention = 90 * 24 * time.Hour

type WatchProgressPayload struct {
	PositionSec  float64 `json:"position_sec"`
	DurationSec  float64 `json:"duration_sec,omitempty"`
	Watched      bool    `json:"watched"`
	LastPlayedAt int64   `json:"last_played_at,omitempty"`
}

type LibraryItemPayload struct {
	ScrapeLocked         bool `json:"scrape_locked"`
	ScrapeLockedOverride bool `json:"scrape_locked_override,omitempty"`
}

// ShouldRejectWatchRollback treats a lead of 15 seconds as significant.
// A tombstone or an intentional restart outside the minute is still allowed.
func ShouldRejectWatchRollback(oldOp, newOp SyncOp) bool {
	if oldOp.Deleted || newOp.Deleted {
		return false
	}
	a, b := oldOp.HLC.PhysicalMS, newOp.HLC.PhysicalMS
	if max(a, b)-min(a, b) > 60_000 {
		return false
	}
	var old, next WatchProgressPayload
	if json.Unmarshal(oldOp.Payload, &old) != nil || json.Unmarshal(newOp.Payload, &next) != nil {
		return false
	}
	return !next.Watched && next.PositionSec < 15 && (old.Watched || old.PositionSec-next.PositionSec >= 15)
}

// CompareLibraryItem gives manual edits priority even if auto-scraping ran
// later. Only an explicit, strictly newer unlock can lift the lock.
func CompareLibraryItem(a, b SyncOp) int {
	if a.Deleted || b.Deleted {
		return CompareRecord(a, b)
	}
	var x, y LibraryItemPayload
	if json.Unmarshal(a.Payload, &x) != nil || json.Unmarshal(b.Payload, &y) != nil || x.ScrapeLocked == y.ScrapeLocked {
		return CompareRecord(a, b)
	}
	if x.ScrapeLocked {
		if y.ScrapeLockedOverride && CompareHLC(b.HLC, a.HLC) > 0 {
			return -1
		}
		return 1
	}
	if x.ScrapeLockedOverride && CompareHLC(a.HLC, b.HLC) > 0 {
		return 1
	}
	return -1
}

// ShouldApplyOp compares versions of one entity. Evaluate the progress rule
// in timestamp order, independent of which version was received first.
func ShouldApplyOp(local, incoming SyncOp) bool {
	if local.HLC.NodeID == "" {
		return true
	}
	if local.Domain == DomainLibrary && (local.Kind == "media_item" || local.Kind == "media_items") {
		return CompareLibraryItem(incoming, local) > 0
	}
	newer := CompareRecord(incoming, local) > 0
	if local.Domain == DomainPlayback && local.Kind == "watch_progress" && CompareHLC(local.HLC, incoming.HLC) != 0 {
		if newer {
			return !ShouldRejectWatchRollback(local, incoming)
		}
		return ShouldRejectWatchRollback(incoming, local)
	}
	return newer
}
