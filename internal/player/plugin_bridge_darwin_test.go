//go:build darwin

package player

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

func TestUserPluginControlsRealPlayerAndRegistersSubtitleProvider(t *testing.T) {
	// Given a real libmpv and a discovered JavaScript plugin.
	const libpath = "../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib"
	if _, err := os.Stat(libpath); os.IsNotExist(err) {
		t.Skip("BeePlayer libmpv unavailable")
	} else if err != nil {
		t.Fatal(err)
	}
	lib, err := mpv.LoadLibrary(libpath)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "demo.beeplugin")
	if err = os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	wav := filepath.Join(dir, "sound.wav")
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
	if err = os.WriteFile(wav, pcm, 0600); err != nil {
		t.Fatal(err)
	}
	manifest := `{"beeplayerApiVersion":1,"name":"Demo","identifier":"org.example.demo","version":"1","author":{"name":"A"},"entry":"main.js","permissions":["show-osd","file-system"]}`
	pathJSON, _ := json.Marshal(wav)
	script := `beeplayer.core.osd('ready'); beeplayer.mpv.set('speed',1.25); beeplayer.mpv.addHook('on_load',50,()=>{ beeplayer.core.osd('hook'); }); beeplayer.subtitle.registerProvider('demo',{search(){return [beeplayer.subtitle.item({id:7},{name:'English'})]},download(){return []}}); beeplayer.playlist.add(` + string(pathJSON) + `);`
	if err = os.WriteFile(filepath.Join(root, "Info.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "main.js"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	registry := subtitle.NewRegistry()
	host := &SubtitlePluginHost{Registry: registry, PluginID: "org.example.demo", TempDir: filepath.Join(dir, ".tmp", "org.example.demo"), DataDir: filepath.Join(dir, ".data", "org.example.demo")}
	pm, err := plugin.NewManager(dir, plugin.InstanceOptions{Subtitle: host})
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()
	if err = pm.PrepareInstalled("org.example.demo"); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(ManagerDeps{Plugins: pm, NewMPV: func() *mpv.Controller { return mpv.NewNativeController(lib) }})
	core := mgr.NewPlayerCore()
	if err = core.Start(); err != nil {
		t.Fatal(err)
	}
	defer core.Shutdown()
	messages := make(chan model.OSDMessage, 10)
	off := core.Info.OnOSD(func(m model.OSDMessage) {
		select {
		case messages <- m:
		default:
		}
	})
	defer off()
	// When the plugin attaches, it writes mpv properties, installs a hook, queues media and registers a provider.
	if err = core.AttachPlugin("org.example.demo"); err != nil {
		t.Fatal(err)
	}
	raw, err := core.MPV.GetNode("playlist")
	if err != nil {
		t.Fatal(err)
	}
	items, err := mpv.DecodePlaylist(raw)
	if err != nil || len(items) != 1 || items[0].Filename != wav {
		t.Fatalf("plugin playlist: %#v %v", items, err)
	}
	if err = core.MPV.LoadFile(wav); err != nil {
		t.Fatal(err)
	}
	v, err := core.MPV.GetDouble("speed")
	if err != nil || v != 1.25 {
		t.Fatalf("speed = %v, %v", v, err)
	}
	provider, ok := registry.Get("plugin:org.example.demo:demo")
	if !ok {
		t.Fatal("subtitle provider missing")
	}
	candidates, err := provider.Search(context.Background(), subtitle.SearchRequest{MediaPath: wav})
	if err != nil || len(candidates) != 1 || candidates[0].Name != "English" {
		t.Fatalf("subtitle search: %#v %v", candidates, err)
	}
	// Then the loading hook runs and playback continues, and unloading removes the provider.
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	sawReady := false
	for {
		select {
		case msg := <-messages:
			if msg.Text == "ready" {
				sawReady = true
			}
			if msg.Text == "hook" && sawReady {
				goto hooked
			}
		case <-timer.C:
			playlist, _ := core.MPV.GetNode("playlist")
			t.Fatalf("real mpv hook did not run; playlist=%#v state=%+v", playlist, core.Info.Snapshot())
		}
	}
hooked:
	core.Shutdown()
	if _, ok := registry.Get("plugin:org.example.demo:demo"); ok {
		t.Fatal("provider remains registered")
	}
}
