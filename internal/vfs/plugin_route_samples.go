package vfs

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/logger"
)

// MenuSampleLifetime bounds reuse for identical resolved requests. A new
// signature, headers, language, edition or filter policy requires a new probe.
// The provider must still resolve and validate every candidate at playback.
const MenuSampleLifetime = time.Hour

// All providers and player windows share one cancellable probe slot. Playback
// and menu workers read the same per-provider evidence after taking the slot.
// The slot is released before any UI callback, even on cancellation.
var playbackProbeSlot = make(chan struct{}, 1)

func enterPlaybackProbe(ctx context.Context) bool {
	select {
	case playbackProbeSlot <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func leavePlaybackProbe() { <-playbackProbeSlot }

func routeSampleKey(stream PluginStream) ([32]byte, bool) {
	stream.Alternatives = nil
	data, err := json.Marshal(stream)
	return sha256.Sum256(data), err == nil
}

// A sample is scoped to a validated request. Different editions, languages,
// signatures, headers and filtering rules cannot share evidence.
func (s *PluginSource) recentRoute(stream PluginStream) (PlaybackRoute, bool) {
	key, ok := routeSampleKey(stream)
	if !ok || stream.Expired() || !s.AllowsStreamURL(stream.URL) {
		return PlaybackRoute{}, false
	}
	h := &s.routes
	h.mu.Lock()
	defer h.mu.Unlock()
	sample, found := h.samples[key]
	if !found || time.Since(sample.measurement.MeasuredAt) >= MenuSampleLifetime {
		delete(h.samples, key)
		return PlaybackRoute{}, false
	}
	sample.Stream = stream
	return sample, true
}

func (s *PluginSource) rememberRoute(route PlaybackRoute) PlaybackRoute {
	key, ok := routeSampleKey(route.Stream)
	if !ok {
		return route
	}
	// Keep timeline offsets for safe failover, never addresses or headers.
	route.measurement.MeasuredAt = time.Now()
	stored := route
	stored.Stream = PluginStream{}
	h := &s.routes
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.samples == nil {
		h.samples = make(map[[32]byte]PlaybackRoute)
	} else if _, exists := h.samples[key]; !exists && len(h.samples) >= 64 {
		var oldest [32]byte
		var at time.Time
		for k, entry := range h.samples {
			if at.IsZero() || entry.measurement.MeasuredAt.Before(at) {
				oldest, at = k, entry.measurement.MeasuredAt
			}
		}
		delete(h.samples, oldest)
	}
	h.samples[key] = stored
	return route
}

// Never include media addresses, plugin request headers or paths in diagnostics.
func routeLogLabel(stream PluginStream) string {
	label := stream.SourceLabel
	if len(label) > 96 || strings.ContainsAny(label, "/?&=:#@\\") {
		return "-"
	}
	return label
}

func logRouteSample(phase string, r PlaybackRoute, reused bool, elapsed time.Duration) {
	logger.Event(logger.General, logger.LevelDebug, "playback.route_sample",
		logger.Field{Key: "phase", Value: phase},
		logger.Field{Key: "source", Value: routeLogLabel(r.Stream)},
		logger.Field{Key: "height", Value: r.height},
		logger.Field{Key: "media_bytes", Value: r.size.Bytes},
		logger.Field{Key: "estimated", Value: r.size.Estimated},
		logger.Field{Key: "duration_s", Value: r.size.DurationSeconds},
		logger.Field{Key: "ttfb_ms", Value: r.TTFBMillis},
		logger.Field{Key: "sample_bytes", Value: r.sampleBytes},
		logger.Field{Key: "first_bytes", Value: r.firstBytes},
		logger.Field{Key: "first_body_ms", Value: r.firstBody.Milliseconds()},
		logger.Field{Key: "next_ttfb_ms", Value: r.nextTTFB},
		logger.Field{Key: "next_body_ms", Value: r.nextBody.Milliseconds()},
		logger.Field{Key: "bytes_per_s", Value: r.measurement.BytesPerSecond},
		logger.Field{Key: "effective_bytes_per_s", Value: int64(r.score)},
		logger.Field{Key: "required_bytes_per_s", Value: r.measurement.RequiredBytesPerSecond},
		logger.Field{Key: "fluent", Value: r.rank().Fluent()},
		logger.Field{Key: "constrained", Value: r.rank().Constrained()},
		logger.Field{Key: "reused", Value: reused},
		logger.Field{Key: "elapsed_ms", Value: elapsed.Milliseconds()})
}
