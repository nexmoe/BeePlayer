package miniplayer

import (
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
	beeui "github.com/nexmoe/BeePlayer/internal/ui"
)

func TestMiniPlayerPluginUISlots(t *testing.T) {
	cfg, _ := config.OpenStore("")
	core := player.NewCore(1, player.CoreDeps{Config: cfg})
	core.Info.Update(func(sn *player.Snapshot) {
		sn.State = model.StatePlaying
		sn.IsAudioOnly = model.MediaIsAudio
		sn.Title = "Night Drive.flac"
		sn.Artist = "Synthwave Collective"
		sn.Position = 42
		sn.Duration = 210
	})

	mp := New(core, cfg, beeui.AppActions{})
	t.Cleanup(mp.Close)
	mp.SetVideoVisible(true)
	mp.showArtworkPage()

	reg := pluginui.NewSlotRegistry()
	sdui := pluginui.NewSDUISurfaceStore()
	sdui.SetBatchInterval(0)

	var (
		mu      sync.Mutex
		actions []pluginui.ActionEvent
	)
	mp.SetPluginUI(reg, sdui, func(ev pluginui.ActionEvent) {
		mu.Lock()
		actions = append(actions, ev)
		mu.Unlock()
	})

	// 1. miniplayer.controls: Favorite deck button
	if err := reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "favorite-btn",
		PluginID: "io.beeplayer.lyrics",
		SlotID:   pluginui.SlotMiniPlayerControls,
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Mode:   pluginui.SurfaceModeAction,
			Title:  "Favorite Track",
			Icon:   "music",
			Action: "toggle-favorite",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation(miniplayer.controls): %v", err)
	}

	// 2. miniplayer.strip: Synced lyrics SDUI strip
	if err := sdui.Render("io.beeplayer.lyrics", "lyric-strip", &pluginui.SDUINode{
		Type: "row",
		Key:  "lyric-row",
		Children: []*pluginui.SDUINode{
			{Type: "text", Key: "line", Props: map[string]any{"text": "Cruising down the neon highway"}},
		},
	}); err != nil {
		t.Fatalf("sdui.Render(lyric-strip): %v", err)
	}
	if err := reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "lyrics-strip",
		PluginID: "io.beeplayer.lyrics",
		SlotID:   pluginui.SlotMiniPlayerStrip,
		Kind:     pluginui.MutationInsert,
		Surface: pluginui.SurfaceSpec{
			Mode:      pluginui.SurfaceModeSDUI,
			SurfaceID: "lyric-strip",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation(miniplayer.strip): %v", err)
	}

	// 3. miniplayer.artwork.overlay: Lossless Hi-Res badge on artwork stage
	if err := reg.RegisterMutation(pluginui.SlotMutation{
		ID:       "hires-badge",
		PluginID: "io.beeplayer.lyrics",
		SlotID:   pluginui.SlotMiniPlayerArtworkOverlay,
		Kind:     pluginui.MutationAugment,
		Surface: pluginui.SurfaceSpec{
			Mode:  pluginui.SurfaceModeAugment,
			Badge: "HI-RES 24bit",
		},
	}); err != nil {
		t.Fatalf("RegisterMutation(miniplayer.artwork.overlay): %v", err)
	}

	tt := ui.NewTester(mp.View, 390, 700)
	t.Cleanup(tt.Close)

	if !tt.HasText("Cruising down the neon highway") {
		t.Fatalf("expected miniplayer.strip SDUI lyrics text, texts=%v", tt.Texts())
	}
	if !tt.HasText("HI-RES 24bit") {
		t.Fatalf("expected miniplayer.artwork.overlay badge, texts=%v", tt.Texts())
	}

	if err := tt.Click("Favorite Track"); err != nil {
		t.Fatalf("click Favorite Track control: %v", err)
	}
	mu.Lock()
	got := append([]pluginui.ActionEvent(nil), actions...)
	mu.Unlock()
	if len(got) != 1 || got[0].Action != "toggle-favorite" {
		t.Fatalf("expected toggle-favorite ActionEvent, got %+v", got)
	}
	mp.toggleLyricsPage()
	tt.Resize(1024, 700)
	if !tt.HasText("Cruising down the neon highway") || !tt.HasText("HI-RES 24bit") {
		t.Fatalf("expected music mode to render both plugin slots: %v", tt.Texts())
	}
	if err := tt.Click("Favorite Track"); err != nil {
		t.Fatalf("click Favorite Track in music mode: %v", err)
	}
	mu.Lock()
	got = append(got[:0], actions...)
	mu.Unlock()
	if len(got) != 2 || got[1].Action != "toggle-favorite" {
		t.Fatalf("expected music mode to dispatch the plugin action, got %+v", got)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes: %v", ow)
	}
}
