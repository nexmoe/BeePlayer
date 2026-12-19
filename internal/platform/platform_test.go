package platform

import (
	"context"
	"errors"
	"image"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/model"
)

func TestWindowPlacement(t *testing.T) {
	t.Run("user restores a window on a high DPI secondary display", func(t *testing.T) {
		// Given a secondary display with a reserved strip along its left and top edges.
		d := mygo.Display{ID: 2, Bounds: mygo.Rectangle{X: -1440, Width: 1440, Height: 900},
			WorkArea: mygo.Rectangle{X: -1400, Y: 24, Width: 1400, Height: 876}, ScaleFactor: 2}
		g, _ := model.ParseGeometry("50%+50-20")
		// When the user requests a 50 percent width and edge offsets.
		p := &WindowPositioner{}
		got := p.Resolve(g, d, mygo.Rectangle{Width: 800, Height: 450})
		// Then placement uses work-area DIPs and keeps the video aspect.
		want := mygo.Rectangle{X: -1350, Y: 486, Width: 700, Height: 394}
		if got != want {
			t.Fatalf("placement %+v, want %+v", got, want)
		}
		p.Remember(d, mygo.Rectangle{X: 3000, Y: 3000, Width: 4000, Height: 2000})
		if got, ok := p.Restore(d); !ok || got != d.WorkArea {
			t.Fatalf("clamped placement %+v, %v", got, ok)
		}
		g, _ = model.ParseGeometry("x50%")
		got = p.Resolve(g, d, mygo.Rectangle{Width: 800, Height: 400})
		if got != (mygo.Rectangle{X: -1138, Y: 243, Width: 876, Height: 438}) {
			t.Fatalf("centered height-only geometry %+v", got)
		}
		g, _ = model.ParseGeometry("25%:75%")
		got = p.Resolve(g, d, mygo.Rectangle{Width: 300, Height: 200})
		if got != (mygo.Rectangle{X: -1200, Y: 581, Width: 300, Height: 200}) {
			t.Fatalf("percentage positioning %+v", got)
		}
	})
	t.Run("user keeps the window size when Wayland controls position", func(t *testing.T) {
		// Given a Wayland session and a remembered size.
		if runtime.GOOS != "linux" {
			if IsWayland() {
				t.Fatal("Wayland reported outside Linux")
			}
		} else {
			t.Setenv("XDG_SESSION_TYPE", "wayland")
			if !IsWayland() {
				t.Fatal("Wayland session was missed")
			}
		}
		p := &WindowPositioner{Wayland: true}
		d := mygo.Display{Bounds: mygo.Rectangle{Width: 1920, Height: 1080}}
		p.Remember(d, mygo.Rectangle{X: 100, Y: 200, Width: 640, Height: 360})
		// When the user requests a restore.
		got, ok := p.Restore(d)
		// Then only the remembered dimensions are returned.
		if !ok || got != (mygo.Rectangle{Width: 640, Height: 360}) {
			t.Fatalf("Wayland restore %+v, %v", got, ok)
		}
	})
}

func TestPIPGeometry(t *testing.T) {
	t.Run("user resizes the floating player and snaps it inside the nearest corner", func(t *testing.T) {
		// Given a narrow work area offset from the origin.
		area := mygo.Rectangle{X: -1000, Y: 30, Width: 1000, Height: 600}
		// When a 16:9 preview is requested larger than the available room.
		w, h := ResizePIP(1700, 950, 16.0/9, area)
		got := SnapPIP(mygo.Rectangle{X: -190, Y: 420, Width: 320, Height: 180}, area, 12)
		// Then it fits without stretching and keeps the requested corner gap.
		if w != 1000 || h != 563 || math.Abs(float64(w)/float64(h)-16.0/9) > 0.005 {
			t.Fatalf("aspect fit %dx%d", w, h)
		}
		if got != (mygo.Rectangle{X: -332, Y: 438, Width: 320, Height: 180}) {
			t.Fatalf("snap %+v", got)
		}
		pip := NewPIPController(PIPOptions{})
		if pip.Status() != PIPNotInPIP || pip.Window() != nil {
			t.Fatal("creating a controller should leave the player outside PiP")
		}
		if !mygo.App.IsReady() {
			if err := pip.Enter(); !errors.Is(err, ErrPIPNotReady) {
				t.Fatalf("unready PiP returned %v", err)
			}
		}
		pip.Exit()
		if pip.Status() != PIPNotInPIP {
			t.Fatalf("exiting idle PiP returned %v", pip.Status())
		}
	})
}

func TestHardwareProbe(t *testing.T) {
	t.Run("user gets an mpv allowlist derived from decode capability", func(t *testing.T) {
		// Given the machine's real platform probe.
		p := NewHardwareProbe()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		// When the user opens playback with automatic hardware decoding.
		caps, err := p.Probe(ctx)
		// Then every requested codec is classified and only verified ones enter the allowlist.
		if err != nil && !errors.Is(err, ErrUnsupported) {
			t.Fatal(err)
		}
		if len(caps) != 5 {
			t.Fatalf("capabilities %+v", caps)
		}
		expected := map[string]bool{"av1": true, "vp9": true, "hevc": true, "h264": true, "prores": true}
		allowed := map[string]bool{}
		for _, codec := range strings.Split(HWDecCodecs(caps), ",") {
			if codec != "" {
				allowed[codec] = true
			}
		}
		for _, cap := range caps {
			if !expected[cap.Codec] || allowed[cap.Codec] != cap.Supported || (cap.Supported && cap.Backend == "") {
				t.Fatalf("capability %+v mismatches whitelist %v", cap, allowed)
			}
			delete(expected, cap.Codec)
		}
		if len(expected) != 0 {
			t.Fatalf("missing codecs %v", expected)
		}
		cancel()
		if _, err := p.Probe(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled hardware query: %v", err)
		}
	})
}

func TestPlatformExtras(t *testing.T) {
	t.Run("user sees host details and unavailable desktop features degrade safely", func(t *testing.T) {
		// Given the current host and a missing item in an isolated directory.
		p := NewPlatformExtras()
		missing := filepath.Join(t.TempDir(), "missing.mp4")
		// When the user queries capabilities and tries a file-manager action.
		caps := p.Capabilities()
		info := p.SystemInfo()
		// Then startup gets useful host details and missing files produce a recoverable error.
		if info.OS != runtime.GOOS || info.OSVersion == "" || info.CPU == "" || info.RAMBytes == 0 || info.LogicalCPUs != runtime.NumCPU() {
			t.Fatalf("system info %+v", info)
		}
		if caps.LiveText != p.SupportsLiveText() || caps.ForceTouch != p.SupportsForceTouch() ||
			caps.TouchBar != p.SupportsTouchBar() || caps.LegacyFullScreen != p.SupportsLegacyFullScreen() {
			t.Fatalf("capabilities %+v", caps)
		}
		if err := p.OpenInFileManager(missing); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("reveal missing: %v", err)
		}
		if err := p.MoveToTrash(missing); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("trash missing: %v", err)
		}
		if err := p.OpenInFileManager(""); !errors.Is(err, os.ErrInvalid) {
			t.Fatalf("reveal empty path: %v", err)
		}
		if err := p.SetAsDefaultPlayer(nil); err == nil {
			t.Fatal("accepted missing extensions")
		}
		_ = p.IsDarkSystemTheme() // Query the real desktop preference without changing it.
		if err := p.SetAsDefaultPlayer([]string{"../mp4"}); err == nil {
			t.Fatal("invalid extension accepted")
		}
		if p.SupportsLiveText() {
			img := image.NewRGBA(image.Rect(0, 0, 64, 64))
			regions, err := p.RecognizeText(img.Pix, 64, 64)
			if err != nil || len(regions) != 0 {
				t.Fatalf("recognized blank image as %+v: %v", regions, err)
			}
			if _, err := p.RecognizeText(nil, 10, 10); err == nil {
				t.Fatal("invalid OCR buffer accepted")
			}
		} else if _, err := p.RecognizeText(nil, 0, 0); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("unavailable OCR: %v", err)
		}
	})
}
