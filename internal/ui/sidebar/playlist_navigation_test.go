package sidebar

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar/internal/sidebartest"
)

func TestPlaylistFollowsEpisodeWhenReopened(t *testing.T) {
	cfg := openTestConfig(t)
	if err := cfg.Set(config.KeyPlaylistShowMetadata, false); err != nil {
		t.Fatal(err)
	}
	core := player.NewCore(1, player.CoreDeps{})
	ctrl := New(core, cfg, nil, beeui.AppActions{})
	t.Cleanup(ctrl.Close)
	ctrl.Show(beeui.SidebarPlaylist)
	tt := ui.NewTester(sidebartest.View(ctrl.RenderTrailing), 1050, 620)
	t.Cleanup(tt.Close)
	tt.Advance(400 * time.Millisecond)

	title := func(n int) string { return fmt.Sprintf("Episode %04d", n) }
	play := func(n int) {
		core.Info.Update(func(sn *player.Snapshot) {
			sn.State = model.StatePlaying
			sn.CurrentURL = "https://media.example.org/index.m3u8"
			sn.CurrentPlaylistIndex = n - 1
			sn.Playlist = make([]model.PlaylistItem, 1200)
			for i := range sn.Playlist {
				sn.Playlist[i] = model.PlaylistItem{
					Filename: fmt.Sprintf("beeplayer-vfs:?catalog=test&path=episode-%d", i+1),
					Title:    title(i + 1), IsCurrent: i == n-1, IsPlaying: i == n-1, IsNetwork: true,
				}
			}
		})
		tt.Frame()
	}
	visible := func(n int, want bool) {
		t.Helper()
		tt.Advance(350 * time.Millisecond)
		box, ok := tt.Find("Playlist Items")
		if !ok {
			t.Fatal("missing playlist")
		}
		row, found := tt.Find(title(n))
		if shown := found && row.Center().Y >= box.Y && row.Center().Y < box.Y+box.H; shown != want {
			t.Fatalf("episode %d on screen = %t, want %t: viewport=%+v row=%+v", n, shown, want, box, row)
		}
	}
	scrollAway := func(n int) {
		t.Helper()
		box, _ := tt.Find("Playlist Items")
		tt.Scroll(box.Center(), 0, 1800)
		visible(n, false)
	}

	// The list arrives after the sidebar has opened.
	play(931)
	visible(931, true)
	if tt.HasText("beeplayer-vfs:") || tt.HasText("index.m3u8") {
		t.Fatal("internal playlist address exposed when metadata disabled")
	}
	if _, ok := localPlaylistPath(core.Info.Snapshot().Playlist[0].Filename); ok {
		t.Fatal("internal key treated as local file")
	}

	// Metadata and position updates must leave a manually scrolled list alone.
	scrollAway(931)
	core.Info.Update(func(sn *player.Snapshot) {
		sn.Position = 240
		sn.Playlist[930].Progress = 240
		sn.Playlist[930].Duration = 720
	})
	visible(931, false)
	ctrl.HideAll()
	tt.Advance(400 * time.Millisecond)
	ctrl.Show(beeui.SidebarPlaylist)
	visible(931, true)

	scrollAway(931)
	ctrl.Show(beeui.SidebarTranscript)
	tt.Advance(400 * time.Millisecond)
	ctrl.Show(beeui.SidebarPlaylist)
	visible(931, true)
	play(512)
	visible(512, true)

	if err := tt.Click("Filter Playlist"); err != nil {
		t.Fatal(err)
	}
	tt.Type(title(1))
	visible(1, true)
	tt.Key(ui.Super, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	visible(512, true)
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("owned writes: %v", w)
	}
}
