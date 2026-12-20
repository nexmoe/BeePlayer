//go:build darwin

package player

import (
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func TestUserSeekingDoesNotShowStalePosition(t *testing.T) {
	t.Run("user sees the latest seek target despite older position events", func(t *testing.T) {
		// Given a running real libmpv client and a playback position of two seconds.
		const path = "../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib"
		if _, err := os.Stat(path); err != nil {
			t.Skip(err)
		}
		lib, err := mpv.LoadLibrary(path)
		if err != nil {
			t.Fatal(err)
		}
		c := NewCore(1, CoreDeps{MPV: mpv.NewNativeController(lib)})
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		defer c.Shutdown()
		c.propertyChanged("time-pos", float64(2))
		// When the user seeks and a queued old time-pos is delivered afterwards.
		if err := c.SeekAbsolute(8, true); err != nil {
			t.Fatal(err)
		}
		if got := c.Info.Snapshot().Position; got != 8 {
			t.Fatalf("target not visible immediately: %.3f", got)
		}
		c.propertyChanged("time-pos", float64(2.2))
		// Then the progress stays at the requested position until it settles.
		if got := c.Info.Snapshot().Position; got != 8 {
			t.Fatalf("stale position replaced seek target: %.3f", got)
		}
		if err := c.SeekAbsolute(10, true); err != nil {
			t.Fatal(err)
		}
		c.propertyChanged("time-pos", float64(8.1))
		if got := c.Info.Snapshot().Position; got != 10 {
			t.Fatalf("older seek replaced latest target: %.3f", got)
		}
		c.propertyChanged("time-pos", float64(10.1))
		c.propertyChanged("time-pos", float64(10.3))
		if got := c.Info.Snapshot().Position; got != 10.3 {
			t.Fatalf("normal playback did not resume: %.3f", got)
		}
		// A seek that does not land must eventually return to real playback state.
		if err := c.SeekAbsolute(4, true); err != nil {
			t.Fatal(err)
		}
		c.Info.updatePosition(3, time.Now().Add(time.Second))
		if got := c.Info.Snapshot().Position; got != 3 {
			t.Fatalf("expired seek remained pinned: %.3f", got)
		}
	})
}
