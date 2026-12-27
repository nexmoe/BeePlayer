package welcome

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

// Surface: library grid with a cached channel image and an unavailable image.
func TestLiveChannelArtwork(t *testing.T) {
	t.Run("user sees the current logo or a channel title inside a live tile", func(t *testing.T) {
		// Given one channel with a refreshed logo and another with no artwork.
		cfg, hist, lib, sources, downloads := makeFullFixture(t)
		lib.mu.Lock()
		lib.cards = []MediaCard{
			{ID: "tv1", Title: "CCTV-2", Kind: MediaVideo, Live: true, PosterKey: "new", BackdropKey: "old"},
			{ID: "tv2", Title: "News [Not 24/7]", Kind: MediaVideo, Live: true},
		}
		lib.mu.Unlock()
		w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: sources, Downloads: downloads})
		w.thumbMu.Lock()
		w.posters["art:new"] = posterCacheEntry{bmp: makeGradientArtwork(200, 60, color.RGBA{R: 225, A: 255}, color.RGBA{B: 230, A: 255})}
		w.thumbMu.Unlock()
		// When viewing the library.
		w.SelectNav(NavAllMedia)
		tt := ui.NewTester(w.View(), 1060, 740)
		t.Cleanup(tt.Close)
		tt.Frame()
		// Then both tiles have content and neither uses the generic video icon.
		if _, ok := tt.Find("Channel logo CCTV-2"); !ok {
			t.Fatalf("missing logo: %v", tt.Texts())
		}
		if _, ok := tt.Find("Channel name News [Not 24/7]"); !ok || !tt.HasText(i18n.T("welcome.card.live")) {
			t.Fatalf("missing channel name or live label: %v", tt.Texts())
		}
	})
}
