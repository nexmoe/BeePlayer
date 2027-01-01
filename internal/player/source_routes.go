package player

import (
	"context"
	"io/fs"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/hls"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// SourceStatus is safe for UI and diagnostics. No URLs or credentials.
type SourceStatus struct {
	Label                              string
	Alternatives, Switches, TTFBMillis int64
}

// SourceChoice is a display name and an opaque resolver ID. The empty ID
// selects automatic routing and is never included in the menu entries.
type SourceChoice struct {
	ID, Label string
}

// SourceReport only carries measurements. Resolved URLs and headers stay
// with the provider. IDs are scoped to the current route menu.
type SourceReport = func(string, model.StreamSize, model.StreamNetworkSample)

// A route belongs to a single loaded file. A reload must return a fresh
// progress sink and sidecars. The old one is released by normal mpv unload.
type SourceRoutes struct {
	// ExpectedTimeline is nonzero only for a verified HLS ad filter route.
	ExpectedTimeline [32]byte
	status           SourceStatus
	reload           func(context.Context, float64, float64) (TrackedMedia, error)
	choices          []SourceChoice
	selected         string
	pinned           bool
	resolve          func(context.Context, string) (TrackedMedia, error)
	probe            func(context.Context, SourceReport, func(id, label string))
	onSelected       func()
	changing         atomic.Bool
	mu               sync.Mutex
	monitor          sourceMonitor
	recommended      SourceChoice // guarded by mu, scoped to this loaded file
}

// WithChoices configures the route plan before it is handed to the player.
// Choices may include sources not eligible for automatic failover.
func (r *SourceRoutes) WithChoices(choices []SourceChoice, selected string, resolve func(context.Context, string) (TrackedMedia, error)) *SourceRoutes {
	r.choices, r.selected, r.resolve = slices.Clone(choices), selected, resolve
	return r
}

func (r *SourceRoutes) WithProbe(probe func(context.Context, SourceReport, func(id, label string))) *SourceRoutes {
	r.probe = probe
	return r
}

func (r *SourceRoutes) WithPinnedSource(pinned bool) *SourceRoutes {
	r.pinned = pinned
	return r
}

func (r *SourceRoutes) HasChoices() bool {
	return r != nil && len(r.choices) > 0
}

// OnSelected commits the choice when mpv accepts the resolved replacement.
// Keep that choice even if the new stream cannot be decoded.
func (r *SourceRoutes) OnSelected(f func()) *SourceRoutes {
	r.onSelected = f
	return r
}

func (c *Core) currentRoutes(s *Snapshot) (*SourceRoutes, string) {
	if s.Live || (s.State != model.StatePlaying && s.State != model.StatePaused) {
		return nil, ""
	}
	c.history.mu.Lock()
	defer c.history.mu.Unlock()
	if m := c.history.tracked; m != nil && m.URL == s.CurrentURL {
		return m.Routes, m.PlaylistKey
	}
	return nil, ""
}

func (c *Core) sourcesChanged() {
	c.Info.Update(func(s *Snapshot) { s.SourceRevision++ })
}

// PlaybackSources separates the pinned choice from the site currently used
// by automatic routing. Observe Snapshot.SourceRevision for changes.
func (c *Core) PlaybackSources() (choices []SourceChoice, selected string, active string, switching bool) {
	r, _ := c.currentRoutes(c.Info.published())
	if r == nil || r.resolve == nil || len(r.choices) == 0 {
		return nil, "", "", false
	}
	return slices.Clone(r.choices), r.selected, r.status.Label, r.changing.Load()
}

// ProbePlaybackSources follows the current comparison off the UI thread.
// A playback change or sidebar teardown detaches this subscriber.
func (c *Core) ProbePlaybackSources(view context.Context, revision uint64, report SourceReport, recommend func(id, label string)) bool {
	s := c.Info.published()
	r, _ := c.currentRoutes(s)
	if report == nil || view.Err() != nil || s.SourceRevision != revision || r == nil || r.probe == nil || r.changing.Load() {
		return false
	}
	c.workers.mu.Lock()
	defer c.workers.mu.Unlock()
	parent := c.workers.ctx
	if c.workers.closed || parent == nil || parent.Err() != nil || c.Info.published().SourceRevision != revision {
		return false
	}
	c.workers.wg.Go(func() {
		ctx, cancel := context.WithCancel(parent)
		defer cancel()
		stop := context.AfterFunc(view, cancel)
		defer stop()
		if view.Err() == nil {
			current := func() bool {
				return ctx.Err() == nil && view.Err() == nil && c.Info.published().SourceRevision == revision
			}
			r.probe(ctx, func(id string, size model.StreamSize, network model.StreamNetworkSample) {
				if current() {
					report(id, size, network)
				}
			}, func(id, label string) {
				if current() {
					r.mu.Lock()
					r.recommended = SourceChoice{ID: id, Label: label}
					r.mu.Unlock()
					if recommend != nil {
						recommend(id, label)
					}
				}
			})
		}
	})
	return true
}

// SwitchPlaybackSource resolves another route in the current file's worker
// scope. Keep the original playing until there is a usable replacement.
func (c *Core) SwitchPlaybackSource(id string) error {
	return c.switchPlaybackSource(id, 0, SourceChoice{})
}

// SwitchRecommendedSource reapplies Smart at the current playhead. A stale
// popup cannot pin a site or switch a different episode.
func (c *Core) SwitchRecommendedSource(revision uint64, choice SourceChoice) error {
	if choice.ID == "" || choice.Label == "" {
		return fs.ErrInvalid
	}
	return c.switchPlaybackSource("", revision, choice)
}

func (c *Core) switchPlaybackSource(id string, revision uint64, expected SourceChoice) error {
	before := c.Info.published()
	r, _ := c.currentRoutes(before)
	if r == nil || r.resolve == nil || len(r.choices) == 0 ||
		(id != "" && !slices.ContainsFunc(r.choices, func(choice SourceChoice) bool { return choice.ID == id })) {
		return fs.ErrInvalid
	}
	if expected.ID != "" {
		r.mu.Lock()
		recommended := r.recommended
		r.mu.Unlock()
		if before.SourceRevision != revision || recommended != expected || r.pinned || r.selected != "" || r.status.Label == expected.Label {
			return fs.ErrInvalid
		}
	} else if id == r.selected && !(id == "" && r.pinned) {
		return nil
	}
	c.workers.mu.Lock()
	parent := c.workers.ctx
	if c.workers.closed || parent == nil || parent.Err() != nil || !r.changing.CompareAndSwap(false, true) {
		c.workers.mu.Unlock()
		return fs.ErrClosed
	}
	c.workers.wg.Go(func() {
		ctx, cancel := context.WithTimeout(parent, 15*time.Second)
		defer cancel()
		next, err := r.resolve(ctx, id)
		if err == nil && expected.ID != "" && (next.SourcePinned || next.Routes.Status().Label != expected.Label) {
			err = fs.ErrNotExist
		}
		if err == nil && c.replaceSource(ctx, r, before, &next, true) {
			return
		}
		next.Close()
		r.changing.Store(false)
		if current, _ := c.currentRoutes(c.Info.published()); parent.Err() == nil && current == r {
			c.sourcesChanged()
			c.osd(model.OSDCustom, i18n.T("sidebar.sourceSwitchFailed"))
		}
	})
	c.workers.mu.Unlock()
	c.sourcesChanged()
	return nil
}

func NewSourceRoutes(status SourceStatus, reload func(context.Context, float64, float64) (TrackedMedia, error)) *SourceRoutes {
	r := &SourceRoutes{status: status, reload: reload}
	if status.Switches > 0 {
		r.monitor.next = time.Now().Add(30 * time.Second)
	}
	return r
}

func (r *SourceRoutes) Status() SourceStatus {
	if r == nil {
		return SourceStatus{}
	}
	return r.status
}

type sourceMonitor struct {
	since, lastStall, next time.Time
	stalled                bool
}

func (m *sourceMonitor) trigger(s Snapshot, atRisk bool, now time.Time) bool {
	if !s.IsNetworkResource || s.Live || !s.CanSeek() || s.Seeking || s.State != model.StatePlaying || s.Position <= 0 || s.Duration-s.Position < 5 || now.Before(m.next) {
		m.since = time.Time{}
		m.stalled = false
		return false
	}
	repeated := false
	if s.PausedForCache && !m.stalled {
		repeated = !m.lastStall.IsZero() && now.Sub(m.lastStall) < time.Minute
		m.lastStall = now
	}
	m.stalled = s.PausedForCache
	if !s.PausedForCache && !(atRisk && s.CacheDuration <= 6*max(1, s.Speed)) {
		m.since = time.Time{}
		return false
	}
	if m.since.IsZero() {
		m.since = now
	}
	if !repeated && now.Sub(m.since) < 3*time.Second {
		return false
	}
	m.next = now.Add(30 * time.Second)
	m.since = time.Time{}
	return true
}

func (c *Core) updateSources(s Snapshot, atRisk bool) SourceStatus {
	r, _ := c.currentRoutes(&s)
	if r == nil || r.changing.Load() {
		return r.Status()
	}
	pinned := r.pinned || r.selected != ""
	if !pinned && (r.reload == nil || c.deps.Config == nil || !c.deps.Config.Bool(config.KeyAutoFailover)) {
		return r.Status()
	}
	if r.ExpectedTimeline != [32]byte{} {
		c.hls.mu.Lock()
		verified := c.hls.session != nil && c.hls.source == s.CurrentURL && c.hls.session.TimelineID == r.ExpectedTimeline
		c.hls.mu.Unlock()
		if !verified {
			return r.Status()
		}
	}
	r.mu.Lock()
	start := r.monitor.trigger(s, atRisk, time.Now())
	r.mu.Unlock()
	if start {
		if pinned {
			c.osd(model.OSDCustom, i18n.T("player.failure.network"))
			return r.Status()
		}
		c.workers.mu.Lock()
		if ctx := c.workers.ctx; !c.workers.closed && ctx != nil && ctx.Err() == nil {
			c.workers.wg.Go(func() { c.recoverSource(ctx, r, s) })
		}
		c.workers.mu.Unlock()
	}
	return r.Status()
}

// Only replace a still-stalled, unchanged file after revalidating the
// alternate. Keep the current playlist entry, shuffle order and position.
func (c *Core) recoverSource(parent context.Context, r *SourceRoutes, before Snapshot) {
	ctx, cancel := context.WithTimeout(parent, 7*time.Second)
	defer cancel()
	next, err := r.reload(ctx, before.Position, before.Duration)
	if err != nil {
		return
	}
	// A manual request takes priority over an automatic recovery already
	// resolving in the background. Only one replacement may reach mpv.
	if !r.changing.CompareAndSwap(false, true) {
		next.Close()
		return
	}
	c.sourcesChanged()
	if !c.replaceSource(ctx, r, &before, &next, false) {
		next.Close()
		r.changing.Store(false)
		c.sourcesChanged()
	}
}

// replaceSource transfers next to the existing playlist entry only on success.
// Resolve and open manifests without holding player locks so an episode change
// or a stop can still cancel the request.
func (c *Core) replaceSource(ctx context.Context, r *SourceRoutes, before *Snapshot, next *TrackedMedia, manual bool) bool {
	if ctx.Err() != nil || next.URL == "" || next.Live || c.MPV == nil {
		return false
	}
	verify := !manual && r.ExpectedTimeline != [32]byte{}
	if verify || (manual && next.HLS && c.hls.activeSession() != nil) {
		// Reuse this manifest in on_load. An automatic switch additionally
		// requires the exact verified ad-filter timeline.
		opts, ok := c.hlsOptions(next)
		if !ok || (verify && opts.AdFilter == nil) {
			return false
		}
		session, err := hls.Open(ctx, next.URL, opts)
		if err != nil {
			return false
		}
		release := next.Release
		next.preparedHLS = session
		next.Release = func() {
			session.Close()
			if release != nil {
				release()
			}
		}
		if verify && session.TimelineID != r.ExpectedTimeline {
			return false
		}
	}
	c.behavior.openMu.Lock()
	defer c.behavior.openMu.Unlock()
	s := c.Info.published()
	current, key := c.currentRoutes(s)
	// A stalled origin can remain in mpv's seeking state for the entire
	// resume. Let a user leave it at the displayed playhead. A new seek
	// during resolution, or any seek during automatic failover, still wins.
	if ctx.Err() != nil || s.PlaybackGeneration != before.PlaybackGeneration || s.CurrentURL != before.CurrentURL ||
		s.Seeking && (!manual || !before.Seeking || s.Position != before.Position) || current != r {
		return false
	}
	if !manual && (r.pinned || r.selected != "" || s.State != model.StatePlaying || !c.deps.Config.Bool(config.KeyAutoFailover) ||
		(!s.PausedForCache && s.CacheDuration > 6*max(1, s.Speed)) || next.URL == s.CurrentURL) {
		return false
	}
	// Sample again at commit time: playback may have advanced during the
	// lookup, or the user may have paused it to choose another source.
	next.Resume = s.Position
	if manual {
		paused := s.State == model.StatePaused
		next.routePaused = &paused
	}
	if c.hasTrackedPlaylist() {
		index, err := c.MPV.GetInt("playlist-pos")
		if err != nil || int(index) != s.CurrentPlaylistIndex || index < 0 || key == "" || c.currentTrackedPlaylistKey() != key {
			return false
		}
		id := mediaIdentity(key)
		c.trackedPlaylist.mu.Lock()
		item, exists := c.trackedPlaylist.items[id]
		if !exists || c.trackedPlaylist.closed || c.trackedPlaylist.preResolved[id] != nil {
			c.trackedPlaylist.mu.Unlock()
			return false
		}
		mergeTrackedItemMetadata(next, item)
		if c.trackedPlaylist.preResolved == nil {
			c.trackedPlaylist.preResolved = make(map[string]*TrackedMedia)
		}
		c.trackedPlaylist.preResolved[id] = next
		c.trackedPlaylist.mu.Unlock()
		if c.MPV.Command("playlist-play-index", strconv.FormatInt(index, 10)) != nil {
			c.trackedPlaylist.mu.Lock()
			defer c.trackedPlaylist.mu.Unlock()
			if c.trackedPlaylist.preResolved[id] == next {
				delete(c.trackedPlaylist.preResolved, id)
				return false
			}
		}
		return true
	}
	if n, err := c.MPV.GetInt("playlist-count"); err != nil || n != 1 {
		return false
	}
	cmd := []string{"loadfile", next.URL, "replace"}
	if opts := buildTrackedLoadfileOptions(next); opts != "" {
		cmd = append(cmd, "-1", opts)
	}
	if c.MPV.Command(cmd...) != nil {
		return false
	}
	c.setPendingMedia(next)
	return true
}
