// Surface: Agent stream pacing, adapted from Alma third_party/mygo/ui/markdown/reveal_pace_test.go.
package markdown

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestStreamingRevealAfterReplacingLongWord(t *testing.T) {
	start := time.Unix(1000, 0)
	var rs revealState
	longWord := strings.Repeat("a", 120)
	if shown, _ := rs.stepAt(start, longWord, true, nil); shown != len(longWord) {
		t.Fatalf("first word revealed through %d, want %d", shown, len(longWord))
	}
	if shown, _ := rs.stepAt(start.Add(time.Millisecond), "短", true, nil); shown != len("短") {
		t.Fatalf("edited text revealed through %d, want %d", shown, len("短"))
	}
	next := "短文本"
	shown, pending := rs.stepAt(start.Add(17*time.Millisecond), next, true, nil)
	if shown <= len("短") || !utf8.ValidString(next[:shown]) || pending != (shown < len(next)) {
		t.Fatalf("after the edit, revealed through %d, pending=%t", shown, pending)
	}
}

// A slow stream (a burst a second) shows each burst's words over the
// second until the next, not all within a quarter of it and then nothing
// (Discord: tangcuyu).
func TestAlmaStreaming(t *testing.T) {
	t.Run("user sees Chinese characters fade in individually even without spaces", func(t *testing.T) {
		// Given a burst with no Latin word separators.
		const src = "这是一次连续中文逐字渐显测试"
		now := time.Unix(1000, 0)
		var rs revealState
		r := &Reveal{Unit: ByWord, CatchUp: 180 * time.Millisecond, Fade: 320 * time.Millisecond}
		// When several frames of the burst have been shown.
		var shown int
		for i := 0; i < 6; i++ {
			shown, _ = rs.stepAt(now, src, true, r)
			if !utf8.ValidString(src[:shown]) {
				t.Fatal("partial UTF-8 character")
			}
			now = now.Add(8 * time.Millisecond)
		}
		// Then earlier characters are more opaque than the latest ones.
		fade := rs.fadeAt(now, false, r)
		if shown <= len("这") || shown >= len(src) || fade == nil || fade(0) <= fade(shown-1) || fade(shown-1) <= 0 {
			t.Fatalf("expected separate fade levels within %q", src[:shown])
		}
		// A completed message never retains a faded tail.
		for i := 0; i < 80; i++ {
			shown, _ = rs.stepAt(now, src, false, r)
			now = now.Add(8 * time.Millisecond)
		}
		if shown != len(src) || rs.fadeAt(now, false, r) != nil {
			t.Fatal("finished message still revealing")
		}
	})
	t.Run("user receives words throughout the interval between slow bursts", func(t *testing.T) {
		// Given a model sending a burst every second.
		// When reading during the sixth burst.
		// Then words continue arriving across the second.

		var rs revealState
		r := &Reveal{}
		t0 := time.Unix(1000, 0)
		frame := 8 * time.Millisecond
		src := ""
		word := "word "
		// shownAt[i] is how much showed i frames after the fifth burst.
		var shownAt []int
		for burst := 0; burst < 6; burst++ {
			src += strings.Repeat(word, 12) // 60 bytes a second
			start := t0.Add(time.Duration(burst) * time.Second)
			for f := time.Duration(0); f < time.Second; f += frame {
				n, _ := rs.stepAt(start.Add(f), src, true, r)
				if burst == 5 {
					shownAt = append(shownAt, n)
				}
			}
		}
		base := len(src) - 60
		at := func(d time.Duration) int { return shownAt[int(d/frame)] - base }
		if got := at(300 * time.Millisecond); got >= 50 {
			t.Fatalf("300 ms into a burst %d of its 60 bytes show: it came out at once", got)
		}
		if got := at(600 * time.Millisecond); got <= 0 || got >= 60 {
			t.Fatalf("600 ms into a burst %d of its 60 bytes show, want some but not all", got)
		}
		if got := at(990 * time.Millisecond); got < 40 {
			t.Fatalf("by the next burst only %d of 60 bytes show", got)
		}
	})

	// A fast stream still catches up within CatchUp, and what a done stream
	// left shows soon after, as before.
	t.Run("user receives the final words promptly on fast streams", func(t *testing.T) {
		// Given a model sending a burst every 50ms.
		// When generation completes.
		// Then the visible reply catches up with the stream.

		var rs revealState
		r := &Reveal{}
		t0 := time.Unix(1000, 0)
		src := ""
		now := t0
		for i := 0; i < 40; i++ { // a burst every 50 ms
			src += "abc def "
			for f := 0; f < 6; f++ {
				now = now.Add(8 * time.Millisecond)
				rs.stepAt(now, src, true, r)
			}
		}
		n, _ := rs.stepAt(now, src, true, r)
		if len(src)-n > 120 {
			t.Fatalf("fast stream fell %d bytes behind", len(src)-n)
		}
		// Done: what is left shows within catchUp.
		src += strings.Repeat("tail ", 30)
		for f := 0; f < 80; f++ {
			now = now.Add(8 * time.Millisecond)
			n, _ = rs.stepAt(now, src, false, r)
		}
		if n != len(src) {
			t.Fatalf("done stream: %d of %d shown after 640 ms", n, len(src))
		}
	})

	// A long quiet (a tool running) is not taken as the pace: the burst after
	// it shows within CatchUp as a fast stream's does.
	t.Run("user sees words promptly after a tool finishes", func(t *testing.T) {
		// Given a pause of five seconds during a tool call.
		// When the model resumes.
		// Then the pause is excluded from the typing rate.

		var rs revealState
		r := &Reveal{}
		now := time.Unix(1000, 0)
		src := "hello "
		rs.stepAt(now, src, true, r)
		now = now.Add(5 * time.Second)
		src += strings.Repeat("more ", 10)
		var n int
		for f := 0; f < 40; f++ {
			n, _ = rs.stepAt(now, src, true, r)
			now = now.Add(8 * time.Millisecond)
		}
		if n != len(src) {
			t.Fatalf("after a pause %d of %d shown in 320 ms", n, len(src))
		}
	})

}
