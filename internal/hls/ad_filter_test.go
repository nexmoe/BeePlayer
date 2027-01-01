package hls

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"testing"
)

const (
	adHeader = "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-TARGETDURATION:45\n#EXT-X-MEDIA-SEQUENCE:128\n"
	adFirst  = "#EXTINF:45,\na.ts\n"
	adLast   = "#EXTINF:45,\nb.ts\n#EXT-X-ENDLIST\n"
	adCut    = "#EXT-X-DISCONTINUITY\n"
	adInsert = "#EXTINF:4,\n../insert/ad.ts?signature=confidential\n"
)

func filterFixture(text string, policy *AdFilter) FilterResult {
	base, _ := url.Parse("https://media.example/program/movie.m3u8?private")
	return FilterPlaylist(text, base, policy)
}

func TestFilterPlaylistEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, block string
		policy      AdFilter
	}{
		{"cue", "#EXT-X-CUE-OUT:8\n" + adInsert + "#EXT-X-CUE-OUT-CONT:4/8\n" + adInsert + "#EXT-X-CUE-IN\n", AdFilter{}},
		{"marker", "# ppvod-ad-injected\n" + adCut + "#EXTINF:4,\ninjected.ts\n" + adCut, AdFilter{}},
		{"path", adInsert, AdFilter{AdPaths: []string{"/insert/"}}},
		{"fingerprint", adCut + "#EXTINF:3.96,\nx.ts\n#EXTINF:4.04,\ny.ts\n" + adCut, AdFilter{Fingerprints: [][]float64{{4, 4}}}},
		{"foreign", adCut + adInsert + adCut, AdFilter{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := filterFixture(adHeader+adFirst+tc.block+adLast, &tc.policy)
			count := strings.Count(tc.block, "#EXTINF:")
			if got.Text != adHeader+adFirst+adCut+adLast || got.RemovedSegments != count || got.RemovedSeconds != 4*float64(count) ||
				!slices.Equal(got.Evidence, []string{tc.name}) || got.TimelineID() == [32]byte{} {
				t.Fatalf("filtered %q, stats %+v", got.Text, got.FilterStats)
			}
			if strings.Contains(fmt.Sprint(got.FilterStats), "confidential") {
				t.Fatal("sensitive URL entered diagnostics")
			}
		})
	}
	t.Run("first segment is an insert", func(t *testing.T) {
		got := filterFixture(adHeader+adInsert+adFirst+adLast, &AdFilter{AdPaths: []string{"/insert/"}})
		if got.Text != adHeader+adFirst+adLast {
			t.Fatalf("header lost or unnecessary cut %q", got.Text)
		}
	})
}

func TestFilterPlaylistGuards(t *testing.T) {
	original := adHeader + adFirst + adInsert + adLast
	policy := &AdFilter{AdPaths: []string{"/insert/"}}
	unchanged := func(t *testing.T, text string, rules *AdFilter) {
		t.Helper()
		got := filterFixture(text, rules)
		if got.Text != text || got.RemovedSegments != 0 || got.RemovedSeconds != 0 || len(got.Evidence) != 0 {
			t.Fatalf("unexpected edits %+v", got.FilterStats)
		}
	}
	for _, tag := range []string{
		"#EXT-X-MEDIA:TYPE=AUDIO", "#EXT-X-STREAM-INF:BANDWIDTH=123", "#EXT-X-KEY:METHOD=AES-128,URI=\"key\"",
		"#EXT-X-KEY:METHOD=AES-128,URI=\"key\",IV=0x01", "#EXT-X-KEY:METHOD=SAMPLE-AES", "#EXT-X-SESSION-KEY:METHOD=SAMPLE-AES",
		"#EXT-X-PART:DURATION=0.5", "#EXT-X-PRELOAD-HINT:TYPE=PART", "#EXT-X-SKIP:SKIPPED-SEGMENTS=1",
		"#EXT-X-MAP:URI=\"init.mp4\"", "#EXT-X-START:TIME-OFFSET=2", "#EXT-X-PROGRAM-DATE-TIME:2000-01-01",
		"#EXT-X-DATERANGE:ID=\"test\"", "#EXT-X-DISCONTINUITY-SEQUENCE:1", "#EXT-X-BYTERANGE:200",
		"#EXT-X-CUE-OUT", "#EXT-X-CUE-IN", "#EXT-X-CUE-OUT-CONT", "#EXT-X-GAP", "#EXT-X-I-FRAMES-ONLY",
	} {
		t.Run(tag, func(t *testing.T) { unchanged(t, adHeader+tag+"\n"+adFirst+adInsert+adLast, policy) })
	}
	for _, tc := range []struct{ name, text string }{
		{"live", strings.TrimSuffix(original, "#EXT-X-ENDLIST\n")},
		{"invalid uri", strings.Replace(original, "a.ts", "%zz.ts", 1)},
		{"vtt", strings.Replace(original, "a.ts", "a.vTt?secret", 1)},
		{"ttml", strings.Replace(original, "a.ts", "a.ttml", 1)},
		{"missing duration", strings.Replace(original, "#EXTINF:4,\n", "", 1)},
		{"too short", adHeader + adInsert + adLast},
		{"too much", adHeader + adFirst + strings.Repeat(adInsert, 4) + adLast},
		{"too long", adHeader + strings.Repeat(adFirst, 20) + strings.Repeat(adInsert, 23) + adLast},
		{"no survivors", adHeader + strings.Repeat(adInsert, 3) + "#EXT-X-ENDLIST\n"},
		{"unknown tag after end", original + "#EXT-X-KEY:METHOD=SAMPLE-AES"},
	} {
		t.Run(tc.name, func(t *testing.T) { unchanged(t, tc.text, policy) })
	}
	for _, v := range []string{"NaN", "Inf", "-1", "0", "broken", "1e310"} {
		t.Run(v, func(t *testing.T) { unchanged(t, strings.Replace(original, "EXTINF:4,", "EXTINF:"+v+",", 1), policy) })
	}
	unchanged(t, original, nil)
	unchanged(t, original, &AdFilter{})
	disabled := 0.
	unchanged(t, adHeader+adFirst+adCut+adInsert+adCut+adLast, &AdFilter{ForeignBlockMaxSeconds: &disabled})
	for _, block := range []string{adCut + adInsert, adInsert + adCut, adCut + adInsert + adFirst + adCut, adCut + "#EXTINF:4.05,\nx.ts\n" + adCut} {
		unchanged(t, adHeader+adFirst+block+adLast, &AdFilter{Fingerprints: [][]float64{{4}}})
	}
	// An alternate directory with only 50% programme occupancy is ambiguous.
	unchanged(t, adHeader+adFirst+adCut+adInsert+adCut+strings.Replace(adLast, "b.ts", "../other/b.ts", 1), &AdFilter{})
}

func TestFilterInvalidPolicy(t *testing.T) {
	text := adHeader + adFirst + "#EXT-X-CUE-OUT\n" + adInsert + "#EXT-X-CUE-IN\n" + adLast
	for _, wire := range []string{`{"adPaths":["/"]}`, `{"adPaths":["//"]}`, `{"adPaths":["../"]}`, `{"adPaths":["/a/../"]}`,
		`{"fingerprints":[[]]}`, `{"fingerprints":[[-1]]}`, `{"fingerprints":["bad"]}`, `{"maxDropRatio":0.351}`,
		`{"foreignBlockMaxSeconds":91}`, `{"foreignBlockMaxSeconds":-1}`, `{"maxDropRatio":1e310}`, `{"typo":true}`, `42`} {
		var policy AdFilter
		if err := json.Unmarshal([]byte(wire), &policy); err != nil {
			t.Fatal(err)
		}
		result := filterFixture(text, &policy)
		if result.Text != text || result.Reason != "invalid-rules" {
			t.Errorf("failed to ignore %s: %+v", wire, result.FilterStats)
		}
	}
	n := math.NaN()
	for _, policy := range []*AdFilter{
		{MaxDropRatio: &n}, {ForeignBlockMaxSeconds: &n}, {Fingerprints: [][]float64{{n}}},
		{AdPaths: make([]string, 65)}, {Fingerprints: make([][]float64, 65)}, {Fingerprints: [][]float64{make([]float64, 65)}},
	} {
		if result := filterFixture(text, policy); result.Text != text || result.Reason != "invalid-rules" {
			t.Errorf("unexpected policy result %+v", result.FilterStats)
		}
	}
}

func BenchmarkFilterPlaylist1000(b *testing.B) {
	base, _ := url.Parse("https://media.example/program/movie.m3u8")
	rules := &AdFilter{AdPaths: []string{"/insert/"}, Fingerprints: [][]float64{{3.92, 4.08, 2}}}
	var list strings.Builder
	list.WriteString(adHeader)
	for i := range 1000 {
		if i == 50 {
			list.WriteString(adInsert)
			continue
		}
		fmt.Fprintf(&list, "#EXTINF:5.000,\npart-%04d.ts\n", i)
	}
	list.WriteString("#EXT-X-ENDLIST\n")
	b.ReportAllocs()
	for b.Loop() {
		if result := FilterPlaylist(list.String(), base, rules); result.RemovedSegments != 1 {
			b.Fatalf("benchmark did not edit the playlist")
		}
	}
}
