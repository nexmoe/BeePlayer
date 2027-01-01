package welcome

import (
	"context"

	"github.com/egoist/mygo/ui"
)

// Load the visible stretch of a horizontal shelf and one neighbor on each
// side. A long series may contain thousands of images on two separate shelves.
func (w *WelcomeWindow) shelfArtwork(ctx context.Context, shelf string, index int, stride func() float32, keys ...string) *ui.Signal[*ui.Bitmap] {
	image := ui.NewSignal[*ui.Bitmap](nil)
	scroll := w.scrollFor("shelf:" + shelf)
	ui.Watch(func() bool {
		width := stride()
		x := float32(index)*width - scroll.X()
		return x >= -2*width && x <= viewportWidth()+width
	}, func(visible, _ bool) {
		image.Set(nil)
		if !visible {
			return
		}
		load, cancel := context.WithCancel(ctx)
		ui.OnCleanup(cancel)
		// Show the best available fallback while the real still loads. A
		// slow poster response must never overwrite a finished episode still.
		best := len(keys)
		for rank, key := range keys {
			if key == "" {
				continue
			}
			if bmp, resolved := w.peekPoster("art:" + key); resolved {
				if bmp != nil {
					best = rank
					image.Set(bmp)
					break
				}
				continue
			}
			w.requestArtwork(load, key, func(bmp *ui.Bitmap) {
				w.poster.post(func() {
					if load.Err() == nil && bmp != nil && rank < best {
						best = rank
						image.Set(bmp)
					}
				})
			})
		}
	})
	return image
}
