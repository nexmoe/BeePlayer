package agent

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

func TestNormalizeMarkdownWithSeekLinks(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"At 0:00, [12:34], 1:02:03 or [12:03:04].", "At [0:00](beeplayer://seek?t=0), [12:34](beeplayer://seek?t=754), [1:02:03](beeplayer://seek?t=3723) or [12:03:04](beeplayer://seek?t=43384)."},
		{"从1:02到2:03；**3:04**。", "从[1:02](beeplayer://seek?t=62)到[2:03](beeplayer://seek?t=123)；**[3:04](beeplayer://seek?t=184)**。"},
		{"99:99 123:45 1:02:60 abc1:34 0:005 1:02:03:04 4:15foo", "99:99 123:45 1:02:60 abc1:34 0:005 1:02:03:04 4:15foo"},
		{"__2:03__ and ~~4:56~~", "__[2:03](beeplayer://seek?t=123)__ and ~~[4:56](beeplayer://seek?t=296)~~"},
		{"[1:02](https://example.com/a_(1:02) \"see 3:04\") then 2:03", "[1:02](https://example.com/a_(1:02) \"see 3:04\") then [2:03](beeplayer://seek?t=123)"},
		{"![1:02](image.png) <https://example.com/2:03> https://example.com/3:04", "![1:02](image.png) <https://example.com/2:03> https://example.com/3:04"},
		{"[source]: https://example.com/1:02\n\n[2:03][source] and 3:04", "[source]: https://example.com/1:02\n\n[2:03][source] and [3:04](beeplayer://seek?t=184)"},
		{"[label]: /video\n\n| Clock | Link |\n| --- | --- |\n| 1:02 | [3:04][label] |\n\n[later]: /more", "[label]: /video\n\n| Clock | Link |\n| --- | --- |\n| [1:02](beeplayer://seek?t=62) | [3:04][label] |\n\n[later]: /more"},
		{"One `2:03` or `` [3:04] ` more\n4:05 `` then 5:06", "One `2:03` or `` [3:04] ` more\n4:05 `` then [5:06](beeplayer://seek?t=306)"},
		{"```text\n2:03\n\n[3:04]\n```\n4:05", "```text\n2:03\n\n[3:04]\n```\n[4:05](beeplayer://seek?t=245)"},
		{"> ~~~~md\r\n> 3:04\r\n> ~~~\r\n> 4:05\r\n> ~~~~\r\n\r\n5:06", "> ~~~~md\r\n> 3:04\r\n> ~~~\r\n> 4:05\r\n> ~~~~\r\n\r\n[5:06](beeplayer://seek?t=306)"},
		{"4:55\n\n- Example\n\n  ```txt\n  7:40", "[4:55](beeplayer://seek?t=295)\n\n- Example\n\n  ```txt\n  7:40"},
		{"    1:23\n\n[0:10](beeplayer://seek?t=10)\n", "    1:23\n\n[0:10](beeplayer://seek?t=10)\n"},
		{"[0:10]\n\n[0:10]: /later", "[0:10](beeplayer://seek?t=10)\n\n[0:10]: /later"},
		{"Call 2:34: details follow.", "Call [2:34](beeplayer://seek?t=154): details follow."},
		{"| [0:10] |\n| --- |\n\n[0:10]: /later", "| [0:10](beeplayer://seek?t=10) |\n| --- |\n\n[0:10]: /later"},
		{"\\[0:10] and [0:10]", "\\[0:10] and [0:10](beeplayer://seek?t=10)"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			got := NormalizeMarkdownWithSeekLinks(tc.raw)
			if got != tc.want {
				t.Fatalf("got %q\nwant %q", got, tc.want)
			}
			if second := NormalizeMarkdownWithSeekLinks(got); second != got {
				t.Fatalf("second pass changed output to %q", second)
			}
		})
	}
}

// Blocks are generated with a definite closing boundary and occur in arbitrary
// order. Every later streaming snapshot must preserve each closed prefix's bytes.
func TestNormalizeMarkdownStreamingPrefixStability(t *testing.T) {
	corpus := []string{
		"# Time 1:02\n\n",
		"中文 [0:42] and *2:03*.\n\n",
		"Try [3:04](https://ex.test/(3:15)) or [4:05][later].\n\n",
		"One `3:04` or ``multi\nline 5:06`` and 6:07.\n\n",
		"A literal [0:13] may gain a later shortcut definition.\n\n",
		"~~~text\n[7:08]\n\n9:10\n~~~\n\n",
		"> ```md\n> 6:23\n>\n> 6:24\n> ```\n\n",
		"- 8:09\n\n  - Nested 6:33\n\n",
		"| 2:03 | 3:04 |\n| --- | --- |\n| `1:02` | [6:31] |\n\n",
		"[later]: https://example.com/0:20\n[0:13]: /later\n\n",
		"Setext 10:11\n===========\n\n",
	}
	rng := rand.New(rand.NewSource(42))
	for run := 0; run < 24; run++ {
		var source strings.Builder
		type point struct {
			bytes      int
			normalized string
		}
		var closed []point
		for _, i := range rng.Perm(len(corpus)) {
			source.WriteString(corpus[i])
			closed = append(closed, point{source.Len(), NormalizeMarkdownWithSeekLinks(source.String())})
		}
		md := source.String()
		check := func(end int) {
			got := NormalizeMarkdownWithSeekLinks(md[:end])
			for _, p := range closed {
				if p.bytes <= end && !strings.HasPrefix(got, p.normalized) {
					t.Fatalf("run %d, normalized through byte %d changed closed prefix through byte %d\nwant prefix %q\ngot %q", run, end, p.bytes, p.normalized, got)
				}
			}
		}
		// Include all byte boundaries, including split UTF-8 runes.
		for end := range len(md) + 1 {
			check(end)
		}
		for end := 0; end < len(md); {
			end = min(len(md), end+1+rng.Intn(37))
			check(end)
		}
	}
}

func TestParseSeekURL(t *testing.T) {
	for _, tc := range []struct {
		raw string
		sec float64
	}{
		{"beeplayer://seek?t=0", 0},
		{"beeplayer://seek?t=754", 754},
		{"beeplayer://seek?t=0.25", 0.25},
	} {
		if got, ok := ParseSeekURL(tc.raw); !ok || got != tc.sec {
			t.Errorf("%s: got %v, %v", tc.raw, got, ok)
		}
	}
	for _, raw := range []string{
		"", "https://seek?t=1", "beeplayer:seek?t=1", "beeplayer://open?t=1",
		"beeplayer://seek/path?t=1", "beeplayer://other@seek?t=1", "beeplayer://seek:10?t=1",
		"beeplayer://seek?t=-1", "beeplayer://seek?t=NaN", "beeplayer://seek?t=Inf", "beeplayer://seek?t=1#",
		"beeplayer://seek?t=1&t=2", "beeplayer://seek?t=1&x=2", "beeplayer://seek?t=%xx", "beeplayer://seek?t=1e4",
	} {
		if sec, ok := ParseSeekURL(raw); ok {
			t.Errorf("accepted %q as %v", raw, sec)
		}
	}
}

func TestSplitResponseMedia(t *testing.T) {
	refs := []ArtifactRef{
		{ID: "first", RunID: "current", Kind: "image", StartSec: 62},
		{ID: "second", RunID: "current", Kind: "image", StartSec: 65},
		{ID: "abcdef12-3456-7890-abcd-ef1234567890", RunID: "earlier", Kind: "video"},
		{ID: "old-image", RunID: "earlier", Kind: "image", StartSec: 63},
	}
	text := "Lead\n\n![**first** 1:02](placeholder) and ![second 1:03](placeholder). [clip](artifact:abcdef12) then artifact://first."
	parts := SplitResponseMedia(text, refs, "current", true)
	if len(parts) != 9 {
		t.Fatalf("parts = %#v", parts)
	}
	for i, want := range []struct{ id, caption string }{
		{"first", "first 1:02"}, {"second", "second 1:03"}, {refs[2].ID, "clip"}, {"first", ""},
	} {
		got := parts[2*i+1]
		if got.Artifact == nil || got.Artifact.ID != want.id || got.Caption != want.caption {
			t.Errorf("citation %d = %+v, want %+v", i, got, want)
		}
	}
	text = "`artifact://first` and [site](https://example.com/1:04)"
	parts = SplitResponseMedia(text, refs, "current", true)
	if len(parts) != 3 || parts[0].Text != text || parts[1].Artifact.ID != "first" || parts[2].Artifact.ID != "second" {
		t.Fatalf("standalone parts = %#v", parts)
	}
	parts = SplitResponseMedia("[Unavailable](artifact://gone)\n\n![Screenshot unavailable](https://example.com/fail)", refs, "current", false)
	if len(parts) != 3 || parts[0].Text != "Unavailable" || parts[2].Text != "Screenshot unavailable" {
		t.Fatalf("missing media fallback = %#v", parts)
	}
	if got := SplitResponseMedia(fmt.Sprintf("![clip](%s)", refs[2].ID), refs, "current", false); len(got) != 1 || got[0].Artifact == nil || got[0].Artifact.ID != refs[2].ID {
		t.Fatalf("legacy media citation = %#v", got)
	}
}
