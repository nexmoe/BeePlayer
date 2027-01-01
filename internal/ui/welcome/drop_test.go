package welcome

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func TestWelcomeHomeDragAndDropLocalFilesAndData(t *testing.T) {
	cfg, hist, lib, srcs, dls := makeFullFixture(t)

	t.Run("empty_home_file_and_data_drop", func(t *testing.T) {
		var played []string
		w := New(WelcomeDeps{
			Config: cfg,
			Actions: WelcomeActions{
				PlayFiles: func(paths []string) { played = append(played, paths...) },
			},
		})
		tt := ui.NewTester(w.View(), 1080, 720)
		t.Cleanup(tt.Close)
		tt.Frame()

		for _, pt := range []ui.Point{
			{X: 540, Y: 360}, // center of empty home
			{X: 40, Y: 360},  // sidebar rail
			{X: 540, Y: 20},  // header / titlebar
			{X: 200, Y: 600}, // lower canvas
		} {
			if !tt.DragFiles(pt) {
				t.Errorf("DragFiles(%v) returned false", pt)
			}
			tt.Frame()
			if !w.dragOver.Peek() {
				t.Errorf("dragOver false at %v", pt)
			}
			if !tt.HasText(i18n.T("welcome.drop.title")) {
				t.Errorf("expected drop overlay title at %v", pt)
			}
			tt.DragFilesOut()
			tt.Frame()
			if w.dragOver.Peek() {
				t.Errorf("dragOver still true after DragFilesOut at %v", pt)
			}
		}

		if !tt.DropFiles(ui.Point{X: 540, Y: 360}, "/tmp/demo.mp4") {
			t.Fatal("DropFiles returned false on empty home")
		}
		tt.Frame()
		if !slices.Equal(played, []string{"/tmp/demo.mp4"}) {
			t.Fatalf("played = %v, want [/tmp/demo.mp4]", played)
		}
		if w.dragOver.Peek() {
			t.Fatal("expected dragOver cleared after DropFiles")
		}
	})

	t.Run("full_library_home_file_data_and_uri_drop", func(t *testing.T) {
		var played []string
		w := New(WelcomeDeps{
			Config:    cfg,
			History:   hist,
			Library:   lib,
			Sources:   srcs,
			Downloads: dls,
			Actions: WelcomeActions{
				PlayFiles: func(paths []string) { played = append(played, paths...) },
			},
		})
		tt := ui.NewTester(w.View(), 1080, 720)
		t.Cleanup(tt.Close)
		tt.Frame()

		// Native FileDrop
		if !tt.DragFiles(ui.Point{X: 540, Y: 360}) {
			t.Fatal("DragFiles returned false on full library home")
		}
		tt.Frame()
		if !w.dragOver.Peek() {
			t.Fatal("dragOver false on full library home")
		}
		if !tt.DropFiles(ui.Point{X: 540, Y: 360}, "/tmp/local.mkv") {
			t.Fatal("DropFiles returned false on full library home")
		}
		tt.Frame()
		if !slices.Equal(played, []string{"/tmp/local.mkv"}) {
			t.Fatalf("played = %v, want [/tmp/local.mkv]", played)
		}

		// transfer.FileData drop (multi-file local drag)
		played = nil
		p1 := filepath.Join(t.TempDir(), "episode 01.mkv")
		p2 := filepath.Join(t.TempDir(), "episode 01.srt")
		fd, err := transfer.FileData(p1, p2)
		if err != nil {
			t.Fatal(err)
		}
		if !tt.DragData(ui.Point{X: 540, Y: 360}, fd, transfer.Copy) {
			t.Fatal("DragData(FileData) returned false on full library home")
		}
		tt.Frame()
		if !w.dragOver.Peek() || !tt.HasText(i18n.T("welcome.drop.title")) {
			t.Fatal("expected drag overlay during DragData(FileData)")
		}
		tt.DragDataOut()
		tt.Frame()
		if w.dragOver.Peek() {
			t.Fatal("expected dragOver cleared after DragDataOut")
		}
		if op := tt.DropData(ui.Point{X: 540, Y: 360}, fd, transfer.Copy); op == transfer.None {
			t.Fatal("DropData(FileData) returned None")
		}
		tt.Frame()
		if !slices.Equal(played, []string{p1, p2}) {
			t.Fatalf("DataDrop(FileData) played = %v, want [%s %s]", played, p1, p2)
		}
		if w.dragOver.Peek() {
			t.Fatal("expected dragOver cleared after DropData(FileData)")
		}

		// transfer.URLData with file:// URI normalizes to local path
		played = nil
		ud, err := transfer.URLData("file:///tmp/my%20movie.mp4")
		if err != nil {
			t.Fatal(err)
		}
		if op := tt.DropData(ui.Point{X: 540, Y: 360}, ud, transfer.Copy); op == transfer.None {
			t.Fatal("DropData(file URLData) returned None")
		}
		tt.Frame()
		wantFile := filepath.FromSlash("/tmp/my movie.mp4")
		if !slices.Equal(played, []string{wantFile}) {
			t.Fatalf("DataDrop(file URLData) played = %v, want [%s]", played, wantFile)
		}

		// transfer.URLData with https:// stream URL passes through unchanged
		played = nil
		hd, err := transfer.URLData("https://example.com/live.m3u8")
		if err != nil {
			t.Fatal(err)
		}
		if op := tt.DropData(ui.Point{X: 540, Y: 360}, hd, transfer.Copy); op == transfer.None {
			t.Fatal("DropData(https URLData) returned None")
		}
		tt.Frame()
		if !slices.Equal(played, []string{"https://example.com/live.m3u8"}) {
			t.Fatalf("DataDrop(https URLData) played = %v, want [https://example.com/live.m3u8]", played)
		}

		// Unrelated text drag must NOT trigger Welcome's drop overlay
		if tt.DragData(ui.Point{X: 540, Y: 360}, transfer.TextData("plain text"), transfer.Copy) {
			t.Fatal("plain text drag should not be accepted by Welcome drop target")
		}
		tt.Frame()
		if w.dragOver.Peek() {
			t.Fatal("plain text drag should not activate dragOver")
		}

		assertReactiveClean(t, tt)
	})

	t.Run("embedded_fullscreen_player_suppresses_welcome_drop_overlay", func(t *testing.T) {
		var played []string
		w := New(WelcomeDeps{
			Config: cfg,
			Actions: WelcomeActions{
				PlayFiles: func(paths []string) { played = append(played, paths...) },
			},
		})
		w.OpenPlayer(&stubPlayerRouteHost{})
		tt := ui.NewTester(w.View(), 1080, 720)
		t.Cleanup(tt.Close)
		tt.Frame()

		tt.DragFiles(ui.Point{X: 540, Y: 360})
		tt.Frame()
		if w.dragOver.Peek() {
			t.Fatal("Welcome dragOver should remain false while embedded player is full-screen")
		}
		tt.DropFiles(ui.Point{X: 540, Y: 360}, "/tmp/ignored.mp4")
		tt.Frame()
		if len(played) != 0 {
			t.Fatalf("Welcome should not hijack drop while embedded player is full-screen, got %v", played)
		}
	})
}
