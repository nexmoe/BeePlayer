package mainwin

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	appuib "github.com/nexmoe/BeePlayer/internal/ui"
	imagedraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

func TestLiveTextPausedStage(t *testing.T) {
	t.Run("user pauses on text and opens the in-video selection controls", func(t *testing.T) {
		// Given a paused frame containing text near its top edge.
		const libraryPath = "../../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib"
		if _, err := os.Stat(libraryPath); os.IsNotExist(err) {
			t.Skip("requires IINA's installed libmpv")
		}
		lib, err := mpv.LoadLibrary(libraryPath)
		if err != nil {
			t.Fatal(err)
		}
		prefs, err := config.OpenStore("")
		if err != nil {
			t.Fatal(err)
		}
		if err := prefs.Set(config.KeyEnableLiveText, true); err != nil {
			t.Fatal(err)
		}
		core := player.NewCore(1, player.CoreDeps{
			Config: prefs, MPV: mpv.NewNativeController(lib),
			PreInitOptions: map[string]string{"pause": "yes", "hwdec": "no"},
		})
		defer core.Shutdown()
		w := New(core, prefs, nil, appuib.AppActions{})
		defer w.Close()
		tt := ui.NewTester(w.View, 960, 540)
		defer tt.Close()
		if core.OpenURLs([]string{liveTextFixture(t)}) != 1 {
			t.Fatal("could not open the OCR fixture")
		}

		// When real mpv and Vision finish analyzing the current frame.
		tick := time.NewTicker(25 * time.Millisecond)
		defer tick.Stop()
		deadline := time.NewTimer(8 * time.Second)
		defer deadline.Stop()
		for !tt.HasExactText("Live Text") {
			select {
			case <-tick.C:
				tt.Frame()
			case <-deadline.C:
				t.Fatalf("Live Text controls never appeared (frame=%+v, labels=%v)", pausedVideoFrame(core.Info.Snapshot()), tt.Texts())
			}
		}
		if err := tt.Click("Live Text"); err != nil {
			t.Fatal(err)
		}

		// Then Copy All is available and the selectable text is inside the
		// letterboxed video, near the top where the original text appears.
		if !tt.HasExactText("Copy All") {
			t.Fatal("Live Text toggle did not expose Copy All")
		}
		for _, label := range tt.Texts() {
			if strings.HasPrefix(label, "Copy text: ") && strings.Contains(label, "VIDEO") {
				box, ok := tt.Find(label)
				video := computeVideoStageRect(ui.Rect{W: 960, H: 540}, 850, 350)
				if !ok || box.X <= video.X || box.Y <= video.Y || box.Y+box.H >= video.Y+video.H/2 {
					t.Fatalf("text selection %+v lies outside the top half of video %+v", box, video)
				}
				if err := prefs.Set(config.KeyEnableLiveText, false); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if tt.HasExactText("Live Text") || tt.HasExactText("Copy All") {
					t.Fatal("the overlay stayed visible after Live Text was turned off")
				}
				return
			}
		}
		t.Fatalf("recognized video text missing from stage: %v", tt.Texts())
	})
}

func liveTextFixture(t *testing.T) string {
	t.Helper()
	small := image.NewRGBA(image.Rect(0, 0, 170, 70))
	draw.Draw(small, small.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	d := font.Drawer{Dst: small, Src: image.NewUniform(color.Black), Face: basicfont.Face7x13, Dot: fixed.P(12, 22)}
	d.DrawString("BEEPLAYER VIDEO")
	large := image.NewRGBA(image.Rect(0, 0, 850, 350))
	imagedraw.NearestNeighbor.Scale(large, large.Bounds(), small, small.Bounds(), draw.Src, nil)
	name := filepath.Join(t.TempDir(), "video-frame.png")
	file, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	err = png.Encode(file, large)
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("write video frame: %v, close: %v", err, closeErr)
	}
	return name
}
