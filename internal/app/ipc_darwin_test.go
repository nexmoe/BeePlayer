//go:build darwin

package app

import (
	"context"
	"encoding/binary"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ipc"
)

func TestUserOpensMediaThroughIPC(t *testing.T) {
	// Given an isolated application and an actual local IPC server using libmpv,
	// when the user sends a request for two media files in separate windows,
	// then two player sessions are created and receive the selected option.
	if _, err := os.Stat("/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"); err != nil {
		t.Skip("IINA libmpv unavailable")
	}
	app, err := NewApplication(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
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
	media := []string{filepath.Join(t.TempDir(), "a.wav"), filepath.Join(t.TempDir(), "b.wav")}
	for _, path := range media {
		if err := os.WriteFile(path, pcm, 0600); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := os.MkdirTemp("/tmp", "bee-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	endpoint := filepath.Join(dir, "ipc.sock")
	app.IPC, err = ipc.Listen(endpoint, func(ctx context.Context, req ipc.OpenRequest, in io.Reader) (ipc.Session, error) {
		return app.openRequest(req)
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	response, err := (ipc.Client{Endpoint: endpoint}).Open(ctx, ipc.OpenRequest{Files: media, SeparateWindows: true, MPVOptions: map[string]string{"config": "no", "volume": "20"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !response.OK {
		t.Fatal("request failed")
	}
	if got := len(app.Players.All()); got != 2 {
		t.Fatalf("players=%d", got)
	}
	for _, c := range app.Players.All() {
		v, err := c.MPV.GetDouble("volume")
		if err != nil || v != 20 {
			t.Fatalf("volume=%v err=%v", v, err)
		}
	}
}

func TestUserOpensDeepLinkInRealPlayer(t *testing.T) {
	// Given a deep link with a speed option and a fresh application, when opened,
	// then the real player receives the media URL and the option.
	if _, err := os.Stat("/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"); err != nil {
		t.Skip("IINA libmpv unavailable")
	}
	app, err := NewApplication(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	media := filepath.Join(t.TempDir(), "video.mp4")
	if err := os.WriteFile(media, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := app.HandleURL("iina://open?url=" + url.QueryEscape(media) + "&mpv_speed=1.5"); err != nil {
		t.Fatal(err)
	}
	core := app.Players.Active()
	if core == nil {
		t.Fatal("no active player")
	}
	speed, err := core.MPV.GetDouble("speed")
	if err != nil || speed != 1.5 {
		t.Fatalf("speed=%v err=%v", speed, err)
	}
	if core.Info.Snapshot().CurrentURL != media {
		t.Fatalf("media=%q", core.Info.Snapshot().CurrentURL)
	}
}

func TestUserTogglesVideoFlip(t *testing.T) {
	// Given an active libmpv player, when the user invokes IINA's flip command,
	// then the player's video filters include the vertical flip.
	if _, err := os.Stat("/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"); err != nil {
		t.Skip("IINA libmpv unavailable")
	}
	app, err := NewApplication(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	c := app.Players.NewPlayerCore()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	if !app.handleCommand(c, "toggle-flip") {
		t.Fatal("command was not handled")
	}
	vf, err := c.MPV.GetString("vf")
	if err != nil || !strings.Contains(vf, "vflip") {
		t.Fatalf("vf=%q err=%v", vf, err)
	}
}

func TestUserPreferencesAndRequestOptionsApplyBeforeInitialization(t *testing.T) {
	// Given user preferences with initialization-only options, when a user opens
	// a player with an overriding request option, then both settings take effect.
	if _, err := os.Stat("/Applications/IINA.app/Contents/Frameworks/libmpv.2.dylib"); err != nil {
		t.Skip("IINA libmpv unavailable")
	}
	app, err := NewApplication(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	if err := app.Config.Set(config.KeyUserOptions, [][]string{{"config", "no"}, {"volume", "15"}}); err != nil {
		t.Fatal(err)
	}
	c := app.Players.NewPlayerCoreWithOptions(map[string]string{"volume": "31"})
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	volume, err := c.MPV.GetDouble("volume")
	if err != nil || volume != 31 {
		t.Fatalf("volume=%v err=%v", volume, err)
	}
}
