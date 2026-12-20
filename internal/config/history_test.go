package config

import (
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestHistoryLocationAliases(t *testing.T) {
	file := filepath.Join(t.TempDir(), "Episode 1.mkv")
	fileURLPath := filepath.ToSlash(file)
	if !strings.HasPrefix(fileURLPath, "/") {
		fileURLPath = "/" + fileURLPath
	}
	fileURL := (&url.URL{Scheme: "file", Path: fileURLPath}).String()
	for _, tc := range []struct {
		name, first, replay string
	}{
		{"user replays a local file through its file URL", file, fileURL},
		{"user replays a stream through the same HTTPS endpoint", "https://EXAMPLE.org:443/media", "https://example.org/media"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Given media watched at two addresses for the same location.
			path := filepath.Join(t.TempDir(), "history.json")
			store, err := OpenHistoryStore(path)
			if err != nil {
				t.Fatal(err)
			}
			first := model.HistoryEntry{URL: tc.first, Date: time.Now().Add(-time.Hour)}
			replay := model.HistoryEntry{URL: tc.replay, Date: time.Now(), Progress: time.Minute}
			// When the user plays the media again while the first player closes.
			for _, entry := range []model.HistoryEntry{first, replay} {
				if err := store.Add(entry); err != nil {
					t.Fatal(err)
				}
			}
			first.Progress = 30 * time.Second
			if err := store.UpdateProgress(first); err != nil {
				t.Fatal(err)
			}
			// Then the latest session remains the single saved entry.
			reloaded, err := OpenHistoryStore(path)
			if err != nil {
				t.Fatal(err)
			}
			list := reloaded.Entries()
			if len(list) != 1 || list[0].URL != replay.URL ||
				!list[0].Date.Equal(replay.Date) || list[0].Progress != replay.Progress {
				t.Fatalf("reloaded history = %+v, want the replay %+v", list, replay)
			}
		})
	}
}
