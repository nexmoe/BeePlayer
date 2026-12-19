package mpv

import (
	"reflect"
	"runtime"
	"testing"
)

func TestUserCanRoundTripNativePropertyValues(t *testing.T) {
	// Given a nested mpv property containing all supported value types.
	want := map[string]any{"nothing": nil, "enabled": true, "index": int64(-12), "speed": 1.25, "name": "视频", "bytes": []byte{0, 1, 255}, "items": []any{int64(5), "audio", false, map[string]any{"key": "value"}}}
	// When it is encoded and decoded through the libmpv ABI.
	n, err := EncodeNode(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeNode(n.Node)
	runtime.KeepAlive(n)
	if err != nil {
		t.Fatal(err)
	}
	// Then its values and nesting are preserved.
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}
func TestUserCanReadTrackAndPlaylistInformation(t *testing.T) {
	// Given track and playlist data returned by mpv.
	tracks, err := DecodeTracks([]any{map[string]any{"id": int64(3), "type": "audio", "lang": "en", "selected": true}})
	if err != nil {
		t.Fatal(err)
	}
	playlist, err := DecodePlaylist([]any{map[string]any{"filename": "movie.mkv", "current": true, "duration": 42.5}})
	if err != nil {
		t.Fatal(err)
	}
	// When the data is interpreted, then the selected track and item remain visible.
	if len(tracks) != 1 || tracks[0].ID != 3 || tracks[0].Lang != "en" || !tracks[0].Selected {
		t.Fatalf("tracks: %+v", tracks)
	}
	if len(playlist) != 1 || playlist[0].Filename != "movie.mkv" || !playlist[0].IsCurrent || playlist[0].Duration != 42.5 {
		t.Fatalf("playlist: %+v", playlist)
	}
}

func TestUserCanReadChaptersDevicesAndFilters(t *testing.T) {
	// Given the lists returned by mpv for chapters, devices and filters.
	chapters, err := DecodeChapters([]any{map[string]any{"title": "Opening", "time": 12.5}})
	if err != nil {
		t.Fatal(err)
	}
	devices, err := DecodeAudioDevices([]any{map[string]any{"name": "auto", "description": "Default"}})
	if err != nil {
		t.Fatal(err)
	}
	filters, err := DecodeFilters([]any{map[string]any{"name": "scale", "label": "resize", "enabled": true, "params": map[string]any{"w": "1280"}}})
	if err != nil {
		t.Fatal(err)
	}
	// When the user reads them, their names, timing and filter parameters match.
	if len(chapters) != 1 || chapters[0].Index != 0 || chapters[0].Time != 12.5 || chapters[0].Title != "Opening" {
		t.Fatalf("chapters: %+v", chapters)
	}
	if len(devices) != 1 || devices[0].Name != "auto" || devices[0].Desc != "Default" {
		t.Fatalf("devices: %+v", devices)
	}
	if len(filters) != 1 || filters[0].Name != "scale" || filters[0].Params["w"] != "1280" || !filters[0].Enabled {
		t.Fatalf("filters: %+v", filters)
	}
}
