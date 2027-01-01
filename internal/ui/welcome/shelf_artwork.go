package welcome

import (
	"context"
	"slices"

	"github.com/egoist/mygo/ui"
)

type artworkSlot struct {
	bmp     *ui.Bitmap
	loading bool
}

func (s artworkSlot) Ready() bool   { return s.bmp != nil }
func (s artworkSlot) Loading() bool { return s.loading }

// Load the visible stretch of a horizontal shelf and one neighbor on each
// side. A long series may contain thousands of images on two separate shelves.
func (w *WelcomeWindow) shelfArtwork(ctx context.Context, shelf string, index int, stride func() float32, keys ...string) *ui.Signal[artworkSlot] {
	slot := ui.NewSignal(artworkSlot{})
	scroll := w.scrollFor("shelf:" + shelf)
	ui.Watch(func() bool {
		width := stride()
		x := float32(index)*width - scroll.X()
		return x >= -2*width && x <= viewportWidth()+width
	}, func(visible, _ bool) {
		if !visible {
			slot.Set(artworkSlot{})
			return
		}
		w.loadRankedArtwork(ctx, slot, keys)
	})
	return slot
}

// A cached fallback can be shown immediately, but only a better pending
// candidate keeps the loading indicator alive. A slow fallback must never
// replace a finished episode still.
func (w *WelcomeWindow) loadRankedArtwork(ctx context.Context, slot *ui.Signal[artworkSlot], keys []string) *ui.Signal[artworkSlot] {
	type candidate struct {
		rank int
		key  string
	}
	var pending []candidate
	var initial *ui.Bitmap
	best := len(keys)
	for rank, key := range keys {
		if key == "" || slices.Contains(keys[:rank], key) {
			continue
		}
		if bmp, resolved := w.peekPoster("art:" + key); resolved {
			if bmp != nil {
				best, initial = rank, bmp
				break
			}
		} else if w.deps.ArtworkLoader != nil {
			pending = append(pending, candidate{rank, key})
		}
	}
	state := artworkSlot{bmp: initial, loading: len(pending) > 0}
	if slot == nil {
		slot = ui.NewSignal(state)
	} else {
		slot.Set(state)
	}
	if len(pending) == 0 {
		return slot
	}
	load, cancel := context.WithCancel(ctx)
	ui.OnCleanup(cancel)
	for i, p := range pending {
		w.requestArtwork(load, p.key, func(bmp *ui.Bitmap) {
			w.poster.post(func() {
				if load.Err() != nil {
					return
				}
				pending[i].key = ""
				cur := slot.Peek()
				if bmp != nil && p.rank < best {
					best, cur.bmp = p.rank, bmp
				}
				cur.loading = slices.ContainsFunc(pending, func(other candidate) bool {
					return other.key != "" && other.rank < best
				})
				slot.Set(cur)
			})
		})
	}
	return slot
}
