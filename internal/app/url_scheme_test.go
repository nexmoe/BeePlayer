package app

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/compat"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestDeepLinkRequests(t *testing.T) {
	// Given a media link supplied by a user through an application or URL handler,
	// When BeePlayer parses it, Then the media and requested presentation are retained.
	cases := []struct {
		name, raw, media                    string
		newWindow, enqueue, fullscreen, pip bool
		option                              string
	}{
		{"user opens BeePlayer link", "beeplayer://open?url=https%3A%2F%2Fexample.org%2Fa.mp4&new_window=1&enqueue=1&full_screen=1&pip=1&mpv_volume=20", "https://example.org/a.mp4", true, true, true, true, "20"},
		{"user opens BeePlayer weblink", "beeplayer://weblink?url=file%3A%2F%2F%2Ftmp%2Fa.mp4", "file:///tmp/a.mp4", false, false, false, false, ""},
		{"user opens BeePlayer HTTPS link without options", "beeplayer://open?url=https%3A%2F%2Fexample.org", "https://example.org", false, false, false, false, ""},
		{"user opens BeePlayer RTSP weblink", "beeplayer://weblink?url=rtsp%3A%2F%2Fexample.org%2Fa", "rtsp://example.org/a", false, false, false, false, ""},
		{"user opens HTTPS directly", "https://example.org/a?x=1", "https://example.org/a?x=1", false, false, false, false, ""},
		{"user opens HTTP directly", "http://example.org/a", "http://example.org/a", false, false, false, false, ""},
		{"user opens RTSP directly", "rtsp://example.org/a", "rtsp://example.org/a", false, false, false, false, ""},
		{"user opens a file URL directly", "file:///tmp/a.mp4", "file:///tmp/a.mp4", false, false, false, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseDeepLink(tc.raw)
			if err != nil {
				t.Fatal(err)
			}
			if got.URL != tc.media || got.NewWindow != tc.newWindow || got.Enqueue != tc.enqueue || got.FullScreen != tc.fullscreen || got.PIP != tc.pip || got.MPVOptions["volume"] != tc.option {
				t.Fatalf("unexpected request: %+v", got)
			}
		})
	}
}

func TestMediaNavigationLinks(t *testing.T) {
	for _, link := range []model.MediaLink{
		{Query: "人生切割术 & Severance"}, {ItemID: "series:example"}, {ItemID: "series:example", EpisodeID: "episode:s2e3"},
		{ItemID: "catalog:1", SourceID: "source:2", Query: "人生切割术"},
	} {
		if got, err := ParseDeepLink(link.URL()); err != nil || got.MediaLink != link || got.URL != "" {
			t.Errorf("ParseDeepLink(%q) = %+v, %v", link.URL(), got, err)
		}
	}
	for _, raw := range []string{
		"beeplayer://search?q=+",
		"beeplayer://search?q=x&q=y",
		"beeplayer://search?q=x&url=https://example.org",
		"beeplayer://search?q=%00",
		"beeplayer://search?q=%FF",
		"beeplayer://search?q=x#fragment",
		"beeplayer://user@search?q=x",
		"beeplayer://detail/series?itemId=x",
		"beeplayer://detail?itemId=",
	} {
		if _, err := ParseDeepLink(raw); err == nil {
			t.Errorf("accepted invalid navigation link %q", raw)
		}
	}
}

func TestDeepLinkInvalid(t *testing.T) {
	// Given invalid or unsupported links, When they are parsed, Then they are rejected.
	for _, raw := range []string{"", "://bad", "beeplayer://open", "beeplayer://unknown?url=x", "beeplayer://open?url=", "https://", "ftp://example.org/a", "beeplayer://open?url=%zz", "beeplayer://open?url=x&url=y"} {
		t.Run("user receives an error for "+raw, func(t *testing.T) {
			if _, err := ParseDeepLink(raw); err == nil {
				t.Fatalf("accepted %q", raw)
			}
		})
	}
}

func TestDeepLinkRejectsLegacyScheme(t *testing.T) {
	for _, raw := range []string{
		compat.LegacyNamespace + "://open?url=https%3A%2F%2Fexample.org",
		compat.LegacyNamespace + "://weblink?url=rtsp%3A%2F%2Fexample.org%2Fa",
	} {
		t.Run(raw, func(t *testing.T) {
			if _, err := ParseDeepLink(raw); err == nil || err.Error() != `unsupported URL scheme "`+compat.LegacyNamespace+`"` {
				t.Fatalf("ParseDeepLink(%q) error = %v, want unsupported URL scheme", raw, err)
			}
		})
	}
}
