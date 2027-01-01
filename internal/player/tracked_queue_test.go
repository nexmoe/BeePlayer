package player

import "testing"

func TestTrackedEntryList(t *testing.T) {
	items := []TrackedPlaylistItem{
		{PlaylistKey: "beeplayer-file:episode-1"},
		{PlaylistKey: "beeplayer-vfs:?catalog=play&path=show%2F2&source=src"},
	}
	want := "memory://#EXTM3U\n" + items[0].PlaylistKey + "\n" + items[1].PlaylistKey + "\n"
	if got := trackedEntryList(items); got != want {
		t.Fatalf("unexpected queue order or key encoding: %q", got)
	}
	for _, key := range []string{"", "/dir/file.mkv", "https://example.org/index.m3u8", "beeplayer-file:ep\nother", "beeplayer-vfs:?path=1\r#EXTINF:2", "beeplayer-file:two words"} {
		items[1].PlaylistKey = key
		if got := trackedEntryList(items); got != "" {
			t.Errorf("expected to use per-file insertion for %q", key)
		}
	}
}
