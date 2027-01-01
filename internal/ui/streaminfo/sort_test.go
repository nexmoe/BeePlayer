package streaminfo

import (
	"slices"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestParseResolutionHeight(t *testing.T) {
	cases := map[string]int{
		"2160p":                     2160,
		"2160p · 4.0 GiB":           2160,
		"720p–1080p · ≈1.0 GiB–2.0": 1080,
		"1920x1080":                 1080,
		"4K HDR":                    2160,
		"720p":                      720,
		"—":                         0,
		"":                          0,
	}
	for in, want := range cases {
		if got := ParseResolutionHeight(in); got != want {
			t.Errorf("ParseResolutionHeight(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestSortBySmartScore(t *testing.T) {
	const mb = 1024 * 1024
	items := []string{"", "4k-stutter", "720p-fast", "unavailable", "1080p-slow-fluent", "pending", "1080p-fast-fluent", "4k-fluent"}
	inputs := map[string]SourceRankInput{
		"4k-stutter":        {Resolution: "2160p", Sample: model.StreamNetworkSample{BytesPerSecond: 1 * mb, TTFBMillis: 30}},
		"720p-fast":         {Resolution: "720p · ≈1.2 GiB", Sample: model.StreamNetworkSample{BytesPerSecond: 25 * mb, TTFBMillis: 15}},
		"unavailable":       {Resolution: "1080p", Pending: false},
		"1080p-slow-fluent": {Resolution: "1080p", Sample: model.StreamNetworkSample{BytesPerSecond: 4 * mb, TTFBMillis: 40}},
		"pending":           {Resolution: "1080p", Pending: true},
		"1080p-fast-fluent": {Resolution: "1080p · ≈3.5 GiB", Sample: model.StreamNetworkSample{BytesPerSecond: 12 * mb, TTFBMillis: 35}},
		"4k-fluent":         {Resolution: "2160p · 8.0 GiB", Sample: model.StreamNetworkSample{BytesPerSecond: 9 * mb, TTFBMillis: 50}},
	}

	got := SortBySmartScore(
		items,
		func(id string) bool { return id == "" },
		func(id string) SourceRankInput { return inputs[id] },
	)

	// Expected: Smart -> Fluent 4K -> Fluent 1080p (12MB/s > 4MB/s) -> Fluent 720p -> Non-fluent 4K -> Pending -> Unavailable
	want := []string{"", "4k-fluent", "1080p-fast-fluent", "1080p-slow-fluent", "720p-fast", "4k-stutter", "pending", "unavailable"}
	if !slices.Equal(got, want) {
		t.Fatalf("SortBySmartScore = %v, want %v", got, want)
	}
}

// Surface: the source selector and automatic playback ranking. Replay the
// successful measurements from the 1.3.12 player menu at 20:34:18–20:34:35.
func TestSmartMenuDirectAndSegmentedSources(t *testing.T) {
	t.Run("user sees the same recommendation regardless of arrival order", func(t *testing.T) {
		// Given no fluent source, the direct file has the best throughput
		// and latency while one slower HLS origin has segment headroom.
		samples := map[string]model.StreamNetworkSample{
			"非凡资源": {Height: 1080, TTFBMillis: 1171, BytesPerSecond: 147431, RequiredBytesPerSecond: 202400},
			"魔都资源": {Height: 1080, TTFBMillis: 539, BytesPerSecond: 327318, HistoryPenalty: 1 - 252853.0/327318, RequiredBytesPerSecond: 436525},
			"红牛资源": {TTFBMillis: 271, BytesPerSecond: 308240, RequiredBytesPerSecond: 179596},
			"光速资源": {TTFBMillis: 387, BytesPerSecond: 410968, RequiredBytesPerSecond: 181673},
			"懂片帝":  {Height: 1080, TTFBMillis: 57, BytesPerSecond: 1679447},
		}
		labels := []string{"非凡资源", "魔都资源", "红牛资源", "光速资源", "懂片帝"}
		// When the same five sources arrive in any of the 120 possible orders.
		var check func(int)
		check = func(start int) {
			if start < len(labels) {
				for i := start; i < len(labels); i++ {
					labels[start], labels[i] = labels[i], labels[start]
					check(start + 1)
					labels[start], labels[i] = labels[i], labels[start]
				}
				return
			}
			sorted := SortBySmartScore(labels, nil, func(id string) SourceRankInput { return SourceRankInput{Sample: samples[id]} })
			best := labels[0]
			for _, label := range labels[1:] {
				if model.CompareStreamRanks(samples[label].Rank(""), samples[best].Rank("")) < 0 {
					best = label
				}
			}
			// Then both the first measured row and the player recommend the direct file.
			if sorted[0] != "懂片帝" || best != sorted[0] {
				t.Fatalf("order=%v menu=%v player=%v", labels, sorted, best)
			}
		}
		check(0)
	})
}
