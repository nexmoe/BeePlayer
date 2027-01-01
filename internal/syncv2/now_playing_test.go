package syncv2

import (
	"math"
	"testing"
	"time"
)

func TestNowPlayingPayloadValidationAndFreshness(t *testing.T) {
	now := time.UnixMilli(1_750_000_000_000)
	valid := NowPlayingPayload{
		DeviceID:    "mac-pro",
		DeviceName:  "MacBook Pro",
		Platform:    "darwin",
		MediaKey:    "file:abc123",
		MediaID:     "series-1",
		EpisodeID:   "ep-966",
		PositionSec: 600,
		DurationSec: 1800,
		UpdatedAt:   now.UnixMilli(),
	}
	if !valid.Valid("mac-pro") {
		t.Fatal("expected valid now_playing payload")
	}

	// Reject mismatched device ID, invalid device ID, local file paths, bad numbers, missing timestamp.
	badCases := []struct {
		name string
		key  string
		mut  func(*NowPlayingPayload)
	}{
		{"mismatched device", "other", func(p *NowPlayingPayload) {}},
		{"invalid device id", "BAD/ID", func(p *NowPlayingPayload) { p.DeviceID = "BAD/ID" }},
		{"unix local path", "mac-pro", func(p *NowPlayingPayload) { p.MediaKey = "/Users/a/movie.mkv" }},
		{"windows local path", "mac-pro", func(p *NowPlayingPayload) { p.MediaKey = `C:\movie.mkv` }},
		{"empty media key", "mac-pro", func(p *NowPlayingPayload) { p.MediaKey = "   " }},
		{"negative position", "mac-pro", func(p *NowPlayingPayload) { p.PositionSec = -1 }},
		{"nan duration", "mac-pro", func(p *NowPlayingPayload) { p.DurationSec = math.NaN() }},
		{"missing updated_at", "mac-pro", func(p *NowPlayingPayload) { p.UpdatedAt = 0 }},
	}
	for _, tc := range badCases {
		p := valid
		tc.mut(&p)
		if p.Valid(tc.key) {
			t.Fatalf("%s: expected Valid(%q) == false", tc.name, tc.key)
		}
	}

	// Remaining 20m + 15m buffer = 35m TTL.
	if !valid.IsFresh(now.Add(34 * time.Minute)) {
		t.Fatal("expected fresh before 35m TTL")
	}
	if valid.IsFresh(now.Add(36 * time.Minute)) {
		t.Fatal("expected stale after 35m TTL")
	}

	// Unknown duration defaults to 2h TTL.
	unknownDur := valid
	unknownDur.DurationSec = 0
	if !unknownDur.IsFresh(now.Add(119 * time.Minute)) || unknownDur.IsFresh(now.Add(121*time.Minute)) {
		t.Fatalf("unexpected default TTL expiry: %v", unknownDur.ExpiresAt().Sub(now))
	}

	// Very long duration clamps to 4h max TTL.
	longVideo := valid
	longVideo.PositionSec = 0
	longVideo.DurationSec = 10 * 3600
	if got := longVideo.ExpiresAt().Sub(now); got != 4*time.Hour {
		t.Fatalf("long video TTL = %v, want 4h", got)
	}

	// Already near end clamps to 15m min TTL.
	nearEnd := valid
	nearEnd.PositionSec = 1800
	nearEnd.DurationSec = 1800
	if got := nearEnd.ExpiresAt().Sub(now); got != 15*time.Minute {
		t.Fatalf("near-end TTL = %v, want 15m", got)
	}
}
