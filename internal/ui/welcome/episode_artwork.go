package welcome

import (
	"context"
	"slices"

	"github.com/egoist/mygo/ui"
)

const (
	episodeStillLimit = 24
	episodeStillBytes = 12 << 20
)

type episodeStillID struct {
	id, source, path string
	season, number   int
	special          bool
}

func episodeStillIdentity(ep Episode) episodeStillID {
	if ep.ID != "" {
		return episodeStillID{id: ep.ID}
	}
	if ep.RemotePath != "" {
		return episodeStillID{source: ep.SourceID, path: ep.RemotePath}
	}
	return episodeStillID{season: ep.SeasonNum, number: ep.EpisodeNum, special: ep.Special}
}

type retainedEpisodeStill struct {
	id    episodeStillID
	image artworkSlot
	bytes int64
}

// Scoped to one open detail page. Preserve the episode's last real still
// across row remounts, separately from the shared artwork cache. Hold a
// bounded set of bitmap references without copying pixels.
type episodeStillHistory struct {
	recent []retainedEpisodeStill
	bytes  int64
}

func (h *episodeStillHistory) get(id episodeStillID) artworkSlot {
	for i, entry := range h.recent {
		if id == entry.id {
			copy(h.recent[i:], h.recent[i+1:])
			h.recent[len(h.recent)-1] = entry
			return entry.image
		}
	}
	return artworkSlot{}
}

func (h *episodeStillHistory) put(id episodeStillID, art artworkSlot) {
	width, height := art.bmp.Size()
	size := int64(width) * int64(height) * 4
	if size > episodeStillBytes {
		return
	}
	for i, entry := range h.recent {
		if entry.id == id {
			h.bytes -= entry.bytes
			h.recent = slices.Delete(h.recent, i, i+1)
			break
		}
	}
	for len(h.recent) >= episodeStillLimit || h.bytes+size > episodeStillBytes {
		h.bytes -= h.recent[0].bytes
		h.recent = slices.Delete(h.recent, 0, 1)
	}
	art.loading = false
	h.recent = append(h.recent, retainedEpisodeStill{id, art, size})
	h.bytes += size
}

func (w *WelcomeWindow) episodeArtwork(ctx context.Context, history *episodeStillHistory, ep Episode, visible func() bool, fallbacks ...string) *ui.Signal[artworkSlot] {
	keys := append([]string{ep.StillKey}, fallbacks...)
	id := episodeStillIdentity(ep)
	retain := id.id != "" || id.path != "" || id.number > 0
	load := func(slot *ui.Signal[artworkSlot]) *ui.Signal[artworkSlot] {
		var previous artworkSlot
		if retain {
			previous = history.get(id)
		}
		slot = w.loadArtworkKeepingStill(ctx, slot, keys, previous)
		if retain && ep.StillKey != "" {
			ui.Watch(slot.Get, func(next, _ artworkSlot) {
				if next.Ready() && next.key == ep.StillKey {
					history.put(id, next)
				}
			})
		}
		return slot
	}

	if visible == nil {
		return load(nil)
	}
	slot := ui.NewSignal(artworkSlot{})
	ui.Watch(visible, func(on, _ bool) {
		if on {
			load(slot)
		} else {
			slot.Set(artworkSlot{})
		}
	})
	return slot
}
