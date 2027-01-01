package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

// Surface: plugin runtime, native player menus and the playback timeline.
func TestPlayerSkipSegments(t *testing.T) {
	t.Run("user keeps server markers when a plugin supplements missing credits", func(t *testing.T) {
		// Given a player with a server-provided intro and no credits.
		dir := t.TempDir()
		const id = "org.example.markers"
		installV2(t, dir, id, false, map[string]any{
			"permissions":      []string{"playback-control", "playback-read"},
			"activationEvents": []string{"onPlayerOpen"},
			"globalEntry":      "global.js",
		}, `
          const s = beeplayer.player.snapshot()
          if (s.skipSegments) {
            beeplayer.player.control("setSkipSegments", {generation:s.generation,
                segments:[{kind:"intro", start:0, end:20}, {kind:"outro", start:180, end:200}]})
            beeplayer.player.control("setSkipSegments", {generation:s.generation-1,
                segments:[{kind:"outro", start:120, end:200}]})
          }
        `)
		checkPluginE2E(t, os.WriteFile(filepath.Join(dir, "plugins", id+plugin.PackageExtension, "global.js"), []byte("// player only"), 0600))
		a := v2App(t, dir, id)
		core := a.Players.NewPlayerCore()
		core.Info.Update(func(s *player.Snapshot) {
			s.State, s.PlaybackGeneration, s.CurrentURL = model.StatePlaying, 7, "/episode.mkv"
			s.Position, s.Duration = 185, 200
		})
		server := model.MediaSegment{Kind: model.SegmentIntro, Start: 4, End: 14}
		core.SetMediaSegments([]model.MediaSegment{server})
		// When the plugin adds both suggestions, then only the missing credits are used.
		defer a.session(core).Sidebar.Close()
		snap := core.Info.Snapshot()
		if len(snap.Segments) != 2 || snap.Segments[0] != server || snap.ActiveSegment == nil || snap.ActiveSegment.Start != 180 {
			t.Fatalf("timeline: %+v, active: %+v, diagnostics: %+v", snap.Segments, snap.ActiveSegment, a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: id}))
		}
		// When the server refreshes its metadata the offer cannot overlap a server marker.
		recap := model.MediaSegment{Kind: model.SegmentRecap, Start: 175, End: 195}
		core.SetMediaSegments([]model.MediaSegment{server, recap})
		if snap = core.Info.Snapshot(); len(snap.Segments) != 2 || snap.ActiveSegment == nil || *snap.ActiveSegment != recap {
			t.Fatalf("conflicting server marker: %+v", snap.Segments)
		}
		core.SetMediaSegments([]model.MediaSegment{server})
		// Then disabling the plugin removes its pending prompt and leaves the source untouched.
		checkPluginE2E(t, a.Plugins.Uninstall(id))
		if snap = core.Info.Snapshot(); len(snap.Segments) != 1 || snap.Segments[0] != server || snap.ActiveSegment != nil {
			t.Fatalf("after disable: %+v, active: %+v", snap.Segments, snap.ActiveSegment)
		}
	})
}

func TestSkipIntroStorePlugin(t *testing.T) {
	t.Run("user marks an intro locally and resets it from the next episode", func(t *testing.T) {
		// Given a paused episode without server markers or chapters.
		dir := t.TempDir()
		const id = "io.beeplayer.skip-intro"
		dest := filepath.Join(dir, "plugins", id+plugin.PackageExtension)
		checkPluginE2E(t, os.CopyFS(dest, os.DirFS("../sourceplugin/bundles/skip-intro")))
		a := v2App(t, dir, id)
		open := func(url string, pos float64) *player.Core {
			core := a.Players.NewPlayerCore()
			core.Info.Update(func(s *player.Snapshot) {
				s.State, s.PlaybackGeneration, s.CurrentURL = model.StatePaused, 1, url
				s.Position, s.Duration = pos, 1200
			})
			t.Cleanup(a.session(core).Sidebar.Close)
			return core
		}
		mark := func(core *player.Core, key string) {
			t.Helper()
			if i := a.Plugins.GlobalInstance(id); i != nil {
				title, err := i.Eval(`beeplayer.i18n.t("` + key + `")`)
				checkPluginE2E(t, err)
				for _, m := range a.PluginMenus.ItemsFor(id + ":" + core.Label()) {
					if m.Title == title && m.Action != nil && m.Enabled {
						m.Action()
						return
					}
				}
			}
			t.Fatalf("no active %s action, diagnostics: %+v", key, a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: id}))
		}
		// When the viewer marks the end of the opening sequence in the plugin menu.
		first := open("/TV/Show.S01E01.mkv", 75)
		mark(first, "introEnd")
		waitForPlugin(t, "saved intro", func() bool { return len(first.Info.Snapshot().Segments) == 1 })
		// Then a second episode has the native skip prompt, but a different season does not.
		next := open("/TV/Show.S01E02.mkv", 10)
		if s := next.Info.Snapshot(); s.ActiveSegment == nil || s.ActiveSegment.Start != 0 || s.ActiveSegment.End != 75 {
			t.Fatalf("second episode: %+v, diagnostics: %+v", s.Segments, a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: id}))
		}
		if s := open("/TV/Show.S02E01.mkv", 10).Info.Snapshot(); s.ActiveSegment != nil {
			t.Fatalf("new season inherited %+v", s.ActiveSegment)
		}
		// The same player should never retain the series offer in per-file mode.
		checkPluginE2E(t, a.Plugins.SetSetting(id, "reuseSeries", false))
		waitForPlugin(t, "per-file mode", func() bool { return next.Info.Snapshot().ActiveSegment == nil })
		checkPluginE2E(t, a.Plugins.SetSetting(id, "reuseSeries", true))
		waitForPlugin(t, "restored shared marker", func() bool { return next.Info.Snapshot().ActiveSegment != nil })
		mark(next, "clear")
		waitForPlugin(t, "updated timeline in both players", func() bool {
			return len(first.Info.Snapshot().Segments) == 0 && next.Info.Snapshot().ActiveSegment == nil
		})
	})
}
