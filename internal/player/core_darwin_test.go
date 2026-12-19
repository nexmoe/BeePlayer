//go:build darwin

package player

import (
	"encoding/binary"
	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/keybind"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func TestUserCanControlAndShutDownRealPlayer(t *testing.T) {
	// Given the libmpv bundled with IINA.
	const path = "/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("IINA libmpv unavailable")
	} else if err != nil {
		t.Fatal(err)
	}
	lib, err := mpv.LoadLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	c := NewCore(1, CoreDeps{MPV: mpv.NewNativeController(lib)})
	if err = c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Shutdown()
	// When the user changes speed and shuts down playback.
	if err = c.SetSpeed(1.5); err != nil {
		t.Fatal(err)
	}
	v, err := c.MPV.GetDouble("speed")
	if err != nil || v != 1.5 {
		t.Fatalf("speed %v: %v", v, err)
	}
	done := make(chan struct{})
	go func() { c.Shutdown(); close(done) }()
	// Then shutdown completes and exposes its terminal state.
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown timed out")
	}
	if c.Info.Snapshot().State != model.StateShutDown {
		t.Fatal("terminal state not published")
	}
}

func TestUserCanRouteFilesAcrossPlayerWindows(t *testing.T) {
	// Given a real libmpv player factory and two file paths.
	const path = "/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("IINA libmpv unavailable")
	} else if err != nil {
		t.Fatal(err)
	}
	lib, err := mpv.LoadLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	prefs, err := config.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(ManagerDeps{Config: prefs, NewMPV: func() *mpv.Controller { return mpv.NewNativeController(lib) }})
	defer m.ShutdownAll(10 * time.Second)
	a, b := filepath.Join(t.TempDir(), "a.wav"), filepath.Join(t.TempDir(), "b.wav")
	pcm := make([]byte, 44+16000)
	copy(pcm, "RIFF")
	binary.LittleEndian.PutUint32(pcm[4:], uint32(len(pcm)-8))
	copy(pcm[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(pcm[16:], 16)
	binary.LittleEndian.PutUint16(pcm[20:], 1)
	binary.LittleEndian.PutUint16(pcm[22:], 1)
	binary.LittleEndian.PutUint32(pcm[24:], 8000)
	binary.LittleEndian.PutUint32(pcm[28:], 16000)
	binary.LittleEndian.PutUint16(pcm[32:], 2)
	binary.LittleEndian.PutUint16(pcm[34:], 16)
	copy(pcm[36:], "data")
	binary.LittleEndian.PutUint32(pcm[40:], 16000)
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, pcm, 0600); err != nil {
			t.Fatal(err)
		}
	}
	// When new windows are requested separately and duplicate playback is disabled.
	if got := m.OpenURLs([]string{a, b}, false); got != 2 {
		t.Fatalf("opened %d", got)
	}
	if len(m.All()) != 2 {
		t.Fatalf("windows=%d", len(m.All()))
	}
	if got := m.OpenURLs([]string{a}, false); got != 0 || len(m.All()) != 2 || m.Active() != m.First() {
		t.Fatalf("duplicate created a window: %d", got)
	}
	// Then grouping opens both files in a single new player.
	if err = prefs.Set(config.KeyGroupSimultaneousOpensInPlaylist, true); err != nil {
		t.Fatal(err)
	}
	if got := m.OpenURLs([]string{a, b}, false); got != 2 || len(m.All()) != 3 {
		t.Fatalf("grouped open: count=%d players=%d", got, len(m.All()))
	}
	// Inverting the preference sends the next open to the active player.
	if got := m.OpenURLs([]string{a}, true); got != 1 || len(m.All()) != 3 {
		t.Fatalf("current window open: %d", got)
	}
	if err = prefs.Set(config.KeyAllowDuplicatePlayers, true); err != nil {
		t.Fatal(err)
	}
	if got := m.OpenURLs([]string{a}, false); got != 1 || len(m.All()) != 4 {
		t.Fatalf("duplicate allowed: count=%d players=%d", got, len(m.All()))
	}
}

func TestUserCanControlPlayerWithKeysAndGestures(t *testing.T) {
	// Given a real player with a user-defined input profile.
	const path = "/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("IINA libmpv unavailable")
	} else if err != nil {
		t.Fatal(err)
	}
	lib, err := mpv.LoadLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	prefs, _ := config.OpenStore("")
	if err = prefs.Set(config.KeyCurrentInputConfigName, "Custom"); err != nil {
		t.Fatal(err)
	}
	if err = prefs.Set(config.KeyMaxVolume, 110); err != nil {
		t.Fatal(err)
	}
	keys := keybind.NewManager(t.TempDir())
	if err = keys.Save("Custom", keybind.ParseInputConf("#@iina x ab-loop\ny set speed 1.5\n")); err != nil {
		t.Fatal(err)
	}
	m := NewManager(ManagerDeps{Config: prefs, Keybinds: keys, NewMPV: func() *mpv.Controller { return mpv.NewNativeController(lib) }})
	c := m.NewPlayerCore()
	if err = c.Start(); err != nil {
		t.Fatal(err)
	}
	defer m.ShutdownAll(5 * time.Second)
	c.Info.Update(func(s *Snapshot) { s.Position = 0 })
	// When a user triggers the IINA binding three times and a raw mpv binding.
	if !c.HandleKeyEvent("x") || c.Info.Snapshot().LoopStatus != model.LoopASet || c.Info.Snapshot().ABLoopA != 0.000001 {
		t.Fatal("A point not set")
	}
	c.Info.Update(func(s *Snapshot) { s.Position = 4 })
	if !c.HandleKeyEvent("x") || c.Info.Snapshot().LoopStatus != model.LoopBSet {
		t.Fatal("B point not set")
	}
	if !c.HandleKeyEvent("x") || c.Info.Snapshot().LoopStatus != model.LoopCleared {
		t.Fatal("loop not cleared")
	}
	if !c.HandleKeyEvent("y") {
		t.Fatal("raw key not handled")
	}
	if v, e := c.MPV.GetDouble("speed"); e != nil || v != 1.5 {
		t.Fatalf("speed %v %v", v, e)
	}
	// Then volume gestures obey the configured maximum and window gestures reach the UI.
	if err = c.SetVolume(1000); err != nil {
		t.Fatal(err)
	}
	if v, e := c.MPV.GetDouble("volume"); e != nil || v != 110 {
		t.Fatalf("volume %v %v", v, e)
	}
	fullscreen := 0
	c.Input.Fullscreen = func() { fullscreen++ }
	c.HandleMouseAction(config.MouseClickActionFullscreen)
	c.HandlePinchAction(config.PinchActionFullscreen, 1.2)
	if fullscreen != 2 {
		t.Fatal("window actions missing")
	}
	c.HandleScrollAction(config.ScrollActionPlaybackSpeed, 0.5)
	if v, e := c.MPV.GetDouble("speed"); e != nil || v < 1 {
		t.Fatalf("scroll speed %v %v", v, e)
	}
	if err := c.SetVideoEQ(model.VideoEQ{Contrast: 20}); err != nil {
		t.Fatal(err)
	}
	if value, err := c.MPV.GetInt("contrast"); err != nil || value != 20 {
		t.Fatalf("video EQ %d %v", value, err)
	}
	var eq model.AudioEQ
	eq.Gains[0] = 3
	if err := c.SetAudioEQ(eq); err != nil {
		t.Fatalf("audio EQ: %v", err)
	}
	raw, err := c.MPV.GetNode("af")
	if err != nil {
		t.Fatal(err)
	}
	filters, err := mpv.DecodeFilters(raw)
	if err != nil || len(filters) != 1 || filters[0].Label != "beeplayer-eq" {
		t.Fatalf("audio filter %#v %v", filters, err)
	}
	if err = c.ResetAudioEQ(); err != nil {
		t.Fatal(err)
	}
	raw, err = c.MPV.GetNode("af")
	if err != nil {
		t.Fatal(err)
	}
	filters, err = mpv.DecodeFilters(raw)
	if err != nil || len(filters) != 0 {
		t.Fatalf("audio reset: %#v %v", filters, err)
	}
}

func TestUserCanControlPlaybackFromSystemMediaKeys(t *testing.T) {
	// Given a real player attached to controllable media-key and power integrations.
	const path = "/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("IINA libmpv unavailable")
	} else if err != nil {
		t.Fatal(err)
	}
	lib, err := mpv.LoadLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(ManagerDeps{NewMPV: func() *mpv.Controller { return mpv.NewNativeController(lib) }})
	c := m.NewPlayerCore()
	if err = c.Start(); err != nil {
		t.Fatal(err)
	}
	defer m.ShutdownAll(5 * time.Second)
	power, now := &testPower{}, &testNow{}
	syncer := NewSystemSync(m, power, now)
	defer syncer.Close()
	// When the operating system sends play and pause commands.
	now.command(mygo.MediaPlay, 0)
	playing, err := c.MPV.GetFlag("pause")
	if err != nil || playing {
		t.Fatalf("play command: pause=%v error=%v", playing, err)
	}
	now.command(mygo.MediaPause, 0)
	paused, err := c.MPV.GetFlag("pause")
	// Then the underlying player is paused.
	if err != nil || !paused {
		t.Fatalf("pause command: pause=%v error=%v", paused, err)
	}
}
