package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/pluginui"
)

// Surface: player stage, real plugin runtime and renderer.
func TestDanmakuTrackReplacement(t *testing.T) {
	t.Run("user changes a comment track without deleting another provider or retaining stale comments", func(t *testing.T) {
		// Given two providers on the same video.
		const id = "org.example.danmaku"
		dir := t.TempDir()
		installV2(t, dir, id, false, map[string]any{"activationEvents": []string{"onPlayerOpen"}, "permissions": []string{"beeplayer-danmaku"}}, `
            beeplayer.danmaku.push([{time:4,text:"old"}])
            beeplayer.danmaku.push([{time:4,text:"new",opacity:0.5}],{replace:true})
            beeplayer.danmaku.push([{time:5,text:"live"}])
        `)
		a := v2App(t, dir, id)
		core := a.Players.NewPlayerCore()
		s := a.session(core)
		defer s.Sidebar.Close()
		dm := s.Stage.Danmaku()
		dm.Push("other", []pluginui.DanmakuComment{{TimeSec: 2, Text: "other"}})
		// When the user seeks into the replacement track, then new, live and other comments remain.
		frame := dm.Frame(6, 1280, 720)
		if len(frame) != 3 || frame[0].Comment.Text != "other" || frame[1].Comment.Text != "new" || frame[1].Alpha != 0.425 || frame[2].Comment.Text != "live" {
			t.Fatalf("replacement frame: %+v", frame)
		}
		// When the plugin is disabled, then other providers continue rendering.
		checkPluginE2E(t, a.Plugins.Uninstall(id))
		if frame = dm.Frame(6, 1280, 720); len(frame) != 1 || frame[0].Comment.Text != "other" {
			t.Fatalf("after disable: %+v", frame)
		}
	})
}

// Surface: bundled plugin in a real player session, from sidebar input to overlay frames.
func TestDanmakuPlugin(t *testing.T) {
	const id = "io.beeplayer.danmaku"
	session := func(t *testing.T) (*Application, *PlayerSession) {
		t.Helper()
		dir := t.TempDir()
		root := filepath.Join(dir, "plugins", id+plugin.PackageExtension)
		checkPluginE2E(t, os.MkdirAll(root, 0700))
		checkPluginE2E(t, os.CopyFS(root, os.DirFS("../sourceplugin/bundles/danmaku")))
		a := v2App(t, dir, id)
		a.PluginSDUI.SetBatchInterval(0)
		core := a.Players.NewPlayerCore()
		core.Info.Update(func(s *player.Snapshot) {
			s.CurrentURL = "/videos/ep2.mp4"
			s.Duration = 205
		})
		s := a.session(core)
		t.Cleanup(s.Sidebar.Close)
		if a.Plugins.State(id) != plugin.StateActive {
			t.Fatalf("activation: %+v", a.Plugins.QueryDiag(plugin.DiagFilter{PluginID: id}))
		}
		return a, s
	}
	t.Run("user pastes XML, seeks, adjusts timing and clears comments while paused", func(t *testing.T) {
		// Given a local movie and an exported Bilibili XML track.
		a, s := session(t)
		action := func(name string, value any) {
			t.Helper()
			_, err := a.pluginHosts.dispatch(t.Context(), pluginui.ActionEvent{
				PluginID: id, SurfaceID: "danmaku", Action: name, Payload: map[string]any{"value": value},
			}, s.Core.Label())
			checkPluginE2E(t, err)
		}
		action("source", `<i><d p="2.50,1,25,16711680">A &amp; B</d><d p="24.0,5,25,255">顶</d><d p="25,7,25,0">unsupported</d></i>`)
		action("find", nil)
		// When seeking forward and back, then the native overlay follows the media clock.
		dm := s.Stage.Danmaku()
		first := dm.Frame(3, 1280, 720)
		if len(first) != 1 || first[0].Comment.Text != "A & B" || first[0].Comment.Color != "#ff0000" {
			t.Fatalf("initial frame: %+v", first)
		}
		if second := dm.Frame(25, 1280, 720); len(second) != 1 || second[0].Comment.Mode != pluginui.DanmakuTop || second[0].Comment.Text != "顶" {
			t.Fatalf("after seek: %+v", second)
		}
		if len(dm.Frame(3, 1280, 720)) != 1 {
			t.Fatal("seek back lost comments")
		}
		// When updating delay, then the track moves instead of being duplicated.
		action("delay", 2.0)
		action("apply", nil)
		if len(dm.Frame(3, 1280, 720)) != 0 || len(dm.Frame(5, 1280, 720)) != 1 {
			t.Fatal("wrong delay")
		}
		dm.SetPaused(true, 5)
		before := s.Stage.VersionSignal().Peek()
		action("hide", nil)
		if len(dm.Frame(7, 1280, 720)) != 0 || s.Stage.VersionSignal().Peek() == before {
			t.Fatal("paused overlay did not clear")
		}
		action("show", nil)
		if len(dm.Frame(7, 1280, 720)) != 1 {
			t.Fatal("hidden track not restored")
		}
		action("blocked", "other,A & B")
		action("apply", nil)
		if len(dm.Frame(7, 1280, 720)) != 0 {
			t.Fatal("blocked text still visible")
		}
		action("blocked", "")
		action("opacity", 50)
		action("apply", nil)
		if frame := dm.Frame(7, 1280, 720); len(frame) != 1 || frame[0].Alpha != 0.425 {
			t.Fatalf("opacity: %+v", frame)
		}
		// When a replacement source fails, then the active track survives and can be retried.
		action("source", "<not-a-track/>")
		action("find", nil)
		if frame := dm.Frame(7, 1280, 720); len(frame) != 1 || frame[0].Comment.Text != "A & B" {
			t.Fatalf("lost track: %+v", frame)
		}
		action("source", `<i><d p="2,4,25,22334">retry</d></i>`)
		action("find", nil)
		if frame := dm.Frame(7, 1280, 720); len(frame) != 1 || frame[0].Comment.Text != "retry" {
			t.Fatalf("replacement: %+v", frame)
		}
		action("clear", nil)
		if len(dm.Frame(7, 1280, 720)) != 0 {
			t.Fatal("comments remain after clear")
		}
	})
	t.Run("user opens two videos with independent comment panels and overlays", func(t *testing.T) {
		// Given two player windows and a local track loaded in only one.
		a, first := session(t)
		second := a.session(a.Players.NewPlayerCore())
		t.Cleanup(second.Sidebar.Close)
		// Wait for the second surface's mount through its public action handler.
		_, err := a.pluginHosts.dispatch(t.Context(), pluginui.ActionEvent{PluginID: id, SurfaceID: "danmaku", Action: "clear"}, second.Core.Label())
		checkPluginE2E(t, err)
		for _, event := range []struct{ action, value string }{{"source", `<i><d p="1,1,25,255">window one</d></i>`}, {"find", ""}} {
			_, err := a.pluginHosts.dispatch(t.Context(), pluginui.ActionEvent{PluginID: id, SurfaceID: "danmaku", Action: event.action, Payload: map[string]any{"value": event.value}}, first.Core.Label())
			checkPluginE2E(t, err)
		}
		// When selecting the plugin's localized sidebar tab in each window,
		// then the active-track controls and comments belong to that window.
		panel := func(s *PlayerSession, loaded bool) {
			t.Helper()
			s.Sidebar.SetTrailingWidth(520)
			s.Sidebar.ShowPluginTab(id + ":danmaku")
			window := ui.NewTester(s.Sidebar.RenderTrailing, 900, 760)
			defer window.Close()
			label := func(key string) string { return a.pluginHosts.pluginText(id, "$t:"+key, i18n.Locale()) }
			if _, ok := window.Find(label("name")); !ok || !window.HasText(label("find")) || window.HasText(label("local")) != loaded {
				t.Fatalf("window %s: %v", s.Core.Label(), window.Texts())
			}
			if (len(s.Stage.Danmaku().Frame(2, 1280, 720)) == 1) != loaded {
				t.Fatal("wrong overlay")
			}
		}
		panel(first, true)
		panel(second, false)
		checkPluginE2E(t, a.Plugins.RemovePlayer(id, second.Core.Label()))
		panel(first, true)
	})

	if os.Getenv("BEEPLAYER_LIVE_BILIBILI") == "1" {
		t.Run("user picks a part of a public Bilibili video and sees its comments", func(t *testing.T) {
			// Given a public multipart video, with no account or authentication.
			a, s := session(t)
			providers := a.DanmakuProviders()
			if len(providers) != 1 || providers[0].ID != "bilibili-danmaku" {
				t.Fatal("provider unavailable")
			}
			// When resolving the link, then the indicated part is selected.
			match, err := providers[0].Match(t.Context(), map[string]any{"url": "https://www.bilibili.com/video/BV17x411w7KC/?p=2"})
			checkPluginE2E(t, err)
			var chosen struct {
				CID string `json:"cid"`
			}
			checkPluginE2E(t, json.Unmarshal(match, &chosen))
			if chosen.CID != "275431" {
				t.Fatalf("wrong part: %s", match)
			}
			rows, err := providers[0].Fetch(t.Context(), match)
			checkPluginE2E(t, err)
			var comments []struct {
				Time float64
				Text string
			}
			checkPluginE2E(t, json.Unmarshal(rows, &comments))
			if len(comments) == 0 || comments[0].Text == "" {
				t.Fatal("empty feed")
			}
			// When requesting the same feed in the sidebar, then its text reaches the native overlay.
			for _, event := range []struct{ action, value string }{{"source", "BV17x411w7KC?p=2"}, {"find", ""}, {"load", ""}} {
				_, err = a.pluginHosts.dispatch(t.Context(), pluginui.ActionEvent{PluginID: id, SurfaceID: "danmaku", Action: event.action, Payload: map[string]any{"value": event.value}}, s.Core.Label())
				checkPluginE2E(t, err)
			}
			frame := s.Stage.Danmaku().Frame(comments[0].Time+0.2, 1280, 720)
			if len(frame) == 0 {
				t.Fatal("no comments at first timestamp")
			}
			t.Logf("part %s, %d comments, %d visible at %.3f", chosen.CID, len(comments), len(frame), comments[0].Time+0.2)
		})
	}
}
