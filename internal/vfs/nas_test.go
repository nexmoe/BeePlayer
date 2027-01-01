package vfs

import "testing"

func TestNASMediaURL(t *testing.T) {
	for _, tc := range []struct {
		kind        SourceKind
		input, want string
	}{
		{SourceUGREEN, "nas.local", "https://nas.local:9443"},
		{SourceZSpace, "nas.local", "http://nas.local:8021/emby"},
		{SourceZSpace, "nas.local:8100", "http://nas.local:8100/emby"},
		{SourceUGREEN, "fd00::5", "https://[fd00::5]:9443"},
		{SourceZSpace, "https://video.example.org/proxy/emby/", "https://video.example.org/proxy/emby"},
		{SourceUGREEN, "https://video.example.org/proxy/", "https://video.example.org/proxy"},
	} {
		got, err := NASMediaURL(tc.kind, tc.input)
		if err != nil || got != tc.want {
			t.Errorf("%s normalized %q to %q, want %q (%v)", tc.kind, tc.input, got, tc.want, err)
		}
		if again, err := NASMediaURL(tc.kind, got); err != nil || again != got {
			t.Errorf("reopening %s changed its endpoint to %q", got, again)
		}
	}
	for _, invalid := range []string{"", "https://user:pw@nas.local", "https://nas.local/?token=secret", "nas.local:0", "nas.local:65536", "ftp://nas", "https://nas.local/%2e%2e/private"} {
		if _, err := NASMediaURL(SourceUGREEN, invalid); err == nil {
			t.Errorf("accepted invalid address %q", invalid)
		}
	}
}
