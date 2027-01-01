package model

import "testing"

func TestSmartMixedStreamFallback(t *testing.T) {
	// Given the five completed measurements from a 1.3.12 cold start.
	// The direct MP4 has no HLS segment lengths to report.
	direct := StreamNetworkSample{Height: 1080, TTFBMillis: 205, BytesPerSecond: 1584332}
	hls := []StreamNetworkSample{
		{Height: 1080, TTFBMillis: 345, BytesPerSecond: 505316, RequiredBytesPerSecond: 183115},
		{Height: 1080, TTFBMillis: 1304, BytesPerSecond: 337294, RequiredBytesPerSecond: 914952},
		{TTFBMillis: 1254, BytesPerSecond: 486520, RequiredBytesPerSecond: 198863},
		{TTFBMillis: 1175, BytesPerSecond: 411553, RequiredBytesPerSecond: 197163},
	}
	t.Run("user gets the faster direct file when every source misses its quality cutoff", func(t *testing.T) {
		// When starting playback before the source menu has warmed the connections.
		file := direct.Rank("")
		// Then missing segment data neither certifies fluency nor disqualifies the file.
		if file.Fluent() {
			t.Fatal("the cold sample did not meet the 1080p cutoff")
		}
		for _, sample := range hls {
			other := sample.Rank("")
			if CompareStreamRanks(file, other) >= 0 || CompareStreamRanks(other, file) <= 0 {
				t.Fatalf("slower HLS route outranked the direct file: %+v", other)
			}
		}
	})
	t.Run("user keeps a fluent lower resolution stream ahead of a faster fallback", func(t *testing.T) {
		// When a measured 720p route has ample headroom.
		hd := StreamNetworkSample{Height: 720, TTFBMillis: 330, BytesPerSecond: 1048576, RequiredBytesPerSecond: 230000}
		// Then fluency still takes priority over raw speed.
		if CompareStreamRanks(hd.Rank(""), direct.Rank("")) >= 0 {
			t.Fatal("fluent 720p lost to a weak 1080p sample")
		}
	})
	t.Run("user keeps a responsive HLS fallback when the direct file is slow to respond", func(t *testing.T) {
		// When first-byte latency exceeds the playback limit.
		slow := direct
		slow.TTFBMillis = 2400
		// Then lack of segment data cannot hide the measured latency.
		if CompareStreamRanks(slow.Rank(""), hls[0].Rank("")) <= 0 {
			t.Fatal("high-latency file outranked a responsive fallback")
		}
	})
}

func TestSmartStreamHeadroom(t *testing.T) {
	// Given a slow connection with measurements from two parts of each stream.
	heavy := StreamNetworkSample{Height: 1080, BytesPerSecond: 514296, TTFBMillis: 255, RequiredBytesPerSecond: 279120}
	light := StreamNetworkSample{BytesPerSecond: 444433, TTFBMillis: 918, RequiredBytesPerSecond: 174320}
	t.Run("user gets the lighter stream when neither meets the quality threshold", func(t *testing.T) {
		// When the faster route lacks room for another segment transfer.
		// Then the stream with a twofold margin wins without inventing a quality label.
		if CompareStreamRanks(light.Rank(""), heavy.Rank("")) >= 0 || light.Rank("").Height != 0 {
			t.Fatal("unsafe weak-network choice")
		}
	})
	t.Run("user gets fluent HD ahead of a lighter fallback", func(t *testing.T) {
		// When the HD route can sustain both its tier and its segment load.
		fast := heavy
		fast.BytesPerSecond = 3 << 20
		// Then quality takes precedence again.
		if !fast.Rank("").Fluent() || CompareStreamRanks(fast.Rank(""), light.Rank("")) >= 0 {
			t.Fatal("HD lost despite enough capacity")
		}
	})
	t.Run("user avoids a high bitrate stream even with a low quality label", func(t *testing.T) {
		// When the speed is just above the SD cutoff but below the observed demand.
		sd := heavy
		sd.Height = 534
		sd.RequiredBytesPerSecond = 700000
		// Then it cannot be deemed fluent.
		if sd.Rank("").Fluent() {
			t.Fatal("unplayable bitrate ranked fluent")
		}
	})
}

func TestSmartRankSameWinnerAcrossOrders(t *testing.T) {
	// Three live samples formed a cycle with pairwise 15% comparisons.
	// Only Red and Ai are within 15% of the fastest route, and Red
	// responds sooner. U has lower latency but falls outside that band.
	samples := map[string]StreamRank{
		"U":   {Speed: 329670, TTFBMillis: 631, RequiredBytesPerSecond: 275800},
		"Red": {Speed: 347903, TTFBMillis: 1003, RequiredBytesPerSecond: 178399},
		"Ai":  {Speed: 407652, TTFBMillis: 1363, RequiredBytesPerSecond: 475252},
	}
	for _, order := range [][]string{{"U", "Red", "Ai"}, {"U", "Ai", "Red"}, {"Red", "U", "Ai"}, {"Red", "Ai", "U"}, {"Ai", "U", "Red"}, {"Ai", "Red", "U"}} {
		SortStreamRanks(order, func(id string) StreamRank { return samples[id] })
		if order[0] != "Red" || order[1] != "Ai" {
			t.Fatalf("unstable ranking %v", order)
		}
	}
}

func TestSmartMediaSize(t *testing.T) {
	// Replay the 22:07 menu. Both routes have more than twice their
	// measured segment demand but fall below the generic 1080p threshold.
	const mib = 1 << 20
	small := StreamRank{Height: 1080, Speed: 697886, TTFBMillis: 353, RequiredBytesPerSecond: 193995,
		Size: StreamSize{Bytes: 296429945, Estimated: true, DurationSeconds: 3008.696}}
	large := StreamRank{Height: 1080, Speed: 609572, TTFBMillis: 567, RequiredBytesPerSecond: 259984,
		Size: StreamSize{Bytes: 447*mib + mib/2, Estimated: true, DurationSeconds: 3009.547}}
	check := func(t *testing.T, want, other StreamRank) {
		t.Helper()
		if CompareStreamRanks(want, other) >= 0 || CompareStreamRanks(other, want) <= 0 {
			t.Errorf("wrong comparison, wanted %+v over %+v", want, other)
		}
		for _, rows := range [][]StreamRank{{want, other}, {other, want}} {
			SortStreamRanks(rows, func(r StreamRank) StreamRank { return r })
			if rows[0] != want {
				t.Fatalf("wrong order: %+v", rows)
			}
		}
	}
	t.Run("larger rendition wins with enough headroom", func(t *testing.T) { check(t, large, small) })
	t.Run("peak segment still rules out the larger source", func(t *testing.T) {
		heavy := large
		heavy.RequiredBytesPerSecond = 320000
		check(t, small, heavy)
	})
	t.Run("a longer cut alone does not imply higher quality", func(t *testing.T) {
		long := large
		long.Size.DurationSeconds *= 1.6
		check(t, small, long)
	})
	t.Run("uncertain sizes preserve the network choice", func(t *testing.T) {
		for _, size := range []StreamSize{{}, {Bytes: 450 * mib}, {Bytes: 313 * mib, Estimated: true, DurationSeconds: 3104}, {Bytes: 447 * mib, UpperBytes: 900 * mib, Estimated: true, DurationSeconds: 3104}} {
			uncertain := large
			uncertain.Size = size
			check(t, small, uncertain)
		}
	})
	t.Run("similar smaller renditions retain network order around missing sizes", func(t *testing.T) {
		near, unknown := small, small
		near.Size.Bytes, near.TTFBMillis = 300*mib, 420
		unknown.Size, unknown.TTFBMillis = StreamSize{}, 390
		rows := []StreamRank{near, unknown, large, small}
		SortStreamRanks(rows, func(r StreamRank) StreamRank { return r })
		if rows[0] != large || rows[1] != unknown || rows[2] != small || rows[3] != near {
			t.Fatalf("unstable network order: %+v", rows)
		}
	})
	t.Run("exact sizes need less margin than segment estimates", func(t *testing.T) {
		a, b := small, large
		a.Size = StreamSize{Bytes: 300 * mib, DurationSeconds: 3000}
		b.Size = StreamSize{Bytes: 340 * mib, DurationSeconds: 3000}
		check(t, b, a)
		b.Size.Estimated = true
		check(t, a, b)
	})
	t.Run("direct files use comparable byte counts without duration", func(t *testing.T) {
		a, b := small, large
		a.Size = StreamSize{Bytes: 300 * mib}
		b.Size = StreamSize{Bytes: 450 * mib}
		a.Speed, b.Speed = 8*mib, 4*mib
		check(t, b, a)
	})
	t.Run("a large file cannot win on insufficient throughput", func(t *testing.T) {
		a, b := small, large
		a.RequiredBytesPerSecond, b.RequiredBytesPerSecond = 0, 0
		a.Size = StreamSize{Bytes: 300 * mib, DurationSeconds: 3104}
		b.Size = StreamSize{Bytes: 1500 * mib, DurationSeconds: 3104}
		check(t, a, b)
	})
}
