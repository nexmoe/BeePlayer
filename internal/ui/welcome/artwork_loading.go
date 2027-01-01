package welcome

import (
	"context"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// Keep the image and its pending state together. A nil result ends the
// indicator too, and a late result must not update a recycled card.
func (w *WelcomeWindow) loadBitmapSlot(ctx context.Context, initial *ui.Bitmap, pending bool, request func(inFlightBitmapWaiter)) *ui.Signal[artworkSlot] {
	pending = pending && ctx.Err() == nil
	slot := ui.NewSignal(artworkSlot{bmp: initial, loading: pending})
	if pending {
		load, cancel := context.WithCancel(ctx)
		ui.OnCleanup(cancel)
		update := func(bmp *ui.Bitmap, preview bool) {
			w.poster.post(func() {
				if load.Err() != nil {
					return
				}
				cur := slot.Peek()
				if !cur.loading {
					return
				}
				if bmp != nil {
					cur.bmp = bmp
				}
				cur.loading = preview
				slot.Set(cur)
			})
		}
		request(inFlightBitmapWaiter{ctx: load,
			done:    func(bmp *ui.Bitmap) { update(bmp, false) },
			preview: func(bmp *ui.Bitmap) { update(bmp, true) },
		})
	}
	return slot
}

func (w *WelcomeWindow) loadCardArtwork(ctx context.Context, key string) *ui.Signal[artworkSlot] {
	if key == "" {
		return ui.NewSignal(artworkSlot{})
	}
	bmp, resolved := w.peekArtworkForView("art:" + key)
	return w.loadBitmapSlot(ctx, bmp, !resolved && w.deps.ArtworkLoader != nil, func(waiter inFlightBitmapWaiter) {
		w.requestArtwork(waiter.ctx, key, waiter.done)
	})
}

func (w *WelcomeWindow) loadHeroArtwork(ctx context.Context, key string, allowPreview bool) *ui.Signal[artworkSlot] {
	if key == "" {
		return ui.NewSignal(artworkSlot{})
	}
	var bmp *ui.Bitmap
	var resolved bool
	if allowPreview || w.deps.HeroArtworkLoader == nil {
		bmp, resolved = w.peekHeroPoster(key)
	} else {
		bmp, resolved = w.peekArtworkForView("hero:" + key) // Card previews can lose transparency.
	}
	pending := !resolved && (w.deps.HeroArtworkLoader != nil || w.deps.ArtworkLoader != nil)
	return w.loadBitmapSlot(ctx, bmp, pending, func(waiter inFlightBitmapWaiter) {
		if !allowPreview || bmp != nil {
			waiter.preview = nil
		}
		w.queueHeroArtwork(key, waiter)
	})
}

func (w *WelcomeWindow) loadHistoryArtwork(ctx context.Context, entry model.HistoryEntry) *ui.Signal[artworkSlot] {
	if entry.URL == "" {
		return ui.NewSignal(artworkSlot{})
	}
	bmp, resolved := w.peekArtworkForView("hist:" + entry.URL)
	return w.loadBitmapSlot(ctx, bmp, !resolved && w.canLoadHistoryPoster(entry), func(waiter inFlightBitmapWaiter) {
		w.requestHistoryPoster(waiter.ctx, entry, waiter.done)
	})
}

func artworkSpinner(size float32) {
	ui.Spinner().PassThrough(true).Label(i18n.T("player.loading")).
		Style(s.NoShrink(true), s.Width(size), s.Height(size))
}

func renderBackdropLoading(slot func() artworkSlot, colors func() studio.Colors) {
	ui.Show(func() bool { art := slot(); return art.Loading() && !art.Ready() }, func() {
		detailShimmerBox(i18n.T("player.loading"), 0, true, false, colors,
			s.Position(s.Absolute), s.Insets(0), s.ZIndex(1), s.Opacity(0.55),
		).Role(ui.RoleProgress).PassThrough(true)
	})
}
