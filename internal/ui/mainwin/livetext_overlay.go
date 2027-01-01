package mainwin

import (
	"context"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

type liveTextFrame struct {
	url           string
	position      float64
	width, height int
	rotation, vid int
	crop          string
}

func (w *MainWindow) renderLiveText(c *ui.Context, stage ui.Reader[ui.Size]) {
	if w.core == nil || w.core.MPV == nil || !w.extras.SupportsLiveText() {
		return
	}
	enabled := ui.NewSignal(w.cfg.Bool(config.KeyEnableLiveText))
	seeking := ui.NewSignal(false)
	revision := ui.NewSignal(uint64(0))
	regions := ui.NewSignalFunc([]*platform.TextRegion(nil), nil)
	selected := ui.NewSignal(false)
	ui.OnCleanup(w.cfg.Subscribe(config.KeyEnableLiveText, func(config.Key, any) {
		c.Post(func() { enabled.Set(w.cfg.Bool(config.KeyEnableLiveText)) })
	}))
	ui.OnCleanup(w.core.Subscribe(func(event string, _ ...any) {
		switch event {
		case "mpv.seek":
			c.Post(func() { seeking.Set(true) })
		case "mpv.start-file", "mpv.playback-restart":
			c.Post(func() {
				revision.Set(revision.Peek() + 1)
				seeking.Set(false)
			})
		}
	}))

	frame := ui.NewMemo(func() liveTextFrame {
		if !enabled.Get() || seeking.Get() || w.cropActiveSig.Get() || w.pipStatusSig.Get() != platform.PIPNotInPIP {
			return liveTextFrame{}
		}
		snap := w.structSnapSig.Get()
		if snap.State != model.StatePaused {
			return liveTextFrame{}
		}
		snap.Position = w.posSig.Get()
		return pausedVideoFrame(snap)
	})
	type liveTextKey struct {
		frame      liveTextFrame
		generation uint64
	}
	worker := make(chan struct{}, 1)
	ui.Watch(func() liveTextKey {
		return liveTextKey{frame: frame.Get(), generation: revision.Get()}
	}, func(key, _ liveTextKey) {
		target := key.frame
		generation := key.generation
		regions.Set(nil)
		if target.width == 0 {
			selected.Set(false)
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		timer := time.AfterFunc(250*time.Millisecond, func() {
			select {
			case worker <- struct{}{}:
				defer func() { <-worker }()
			case <-ctx.Done():
				return
			}
			if ctx.Err() != nil || pausedVideoFrame(w.core.Info.Snapshot()) != target {
				return
			}
			image := w.captureLiveTextFrame(ctx)
			if image == nil {
				return
			}
			found, err := w.extras.RecognizeTextContext(ctx, image.Pix, image.Rect.Dx(), image.Rect.Dy())
			if err != nil || len(found) == 0 {
				return
			}
			c.Post(func() {
				if ctx.Err() != nil || revision.Peek() != generation || frame.Peek() != target ||
					pausedVideoFrame(w.core.Info.Snapshot()) != target {
					return
				}
				blocks := make([]*platform.TextRegion, len(found))
				for i := range found {
					blocks[i] = &found[i]
				}
				regions.Set(blocks)
			})
		})
		ui.OnCleanup(func() {
			cancel()
			timer.Stop()
		})
	})

	ui.Show(func() bool { return len(regions.Get()) != 0 }, func() {
		ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).
			Children(func() {
				ui.For(regions.Get, func(block *platform.TextRegion) *platform.TextRegion { return block }, func(block *platform.TextRegion) {
					hovered := ui.NewSignal(false)
					ui.Box().Label(i18n.Tf("osc.liveText.copy", map[string]any{"text": block.Text})).Role(ui.RoleButton).Focusable().
						OnPointer(func(ui.PointerEvent) {}). // Keep text clicks off the playback stage.
						OnHover(hovered.Set).
						OnClick(func() { w.copyLiveText(block.Text) }).
						Style(s.Dynamic(func() s.Attr {
							f, size := frame.Get(), stage.Get()
							video := computeVideoStageRect(ui.Rect{W: size.Width, H: size.Height}, f.width, f.height)
							bounds := liveTextBounds(video, *block)
							fill := s.RGBA(255, 255, 255, 0)
							if selected.Get() {
								fill = s.RGBA(255, 255, 255, .10)
							}
							if hovered.Get() {
								fill = theme.BrandBlue.Alpha(0.35)
							}
							return s.Of(s.Position(s.Absolute), s.Left(bounds.X), s.Top(bounds.Y),
								s.Width(bounds.W), s.Height(bounds.H), s.Radius(3), s.Cursor(s.CursorText),
								s.Background(fill))
						}))
				})
				ui.Row().PassThrough(true).
					Style(s.Position(s.Absolute), s.Right(14), s.Bottom(114), s.Gap(6)).
					Children(func() {
						ui.Show(selected.Get, func() {
							liveTextButton(i18n.T("osc.liveText.copyAll"), func() {
								blocks := regions.Peek()
								lines := make([]string, len(blocks))
								for i, block := range blocks {
									lines[i] = block.Text
								}
								w.copyLiveText(strings.Join(lines, "\n"))
							})
						})
						liveTextButton(i18n.T("osc.liveText.label"), func() { selected.Set(!selected.Peek()) })
					})
			})
	})
}

func liveTextButton(label string, click func()) {
	ui.Button(label).OnPointer(func(ui.PointerEvent) {}).OnClick(click).
		Style(s.Radius(12), s.Padding(5, 9), s.FontSize(12),
			s.Background(s.RGBA(18, 18, 20, .78)), s.TextColor(s.RGB(240, 240, 244)))
}

func pausedVideoFrame(snap player.Snapshot) liveTextFrame {
	w, h := snap.VideoDisplaySize()
	if snap.State != model.StatePaused || snap.CurrentURL == "" || snap.IsAudioOnly == model.MediaIsAudio || w < 1 || h < 1 {
		return liveTextFrame{}
	}
	return liveTextFrame{
		url: snap.CurrentURL, position: snap.Position, width: w, height: h,
		crop: snap.Crop, rotation: snap.DisplayRotation, vid: snap.VID,
	}
}

func liveTextBounds(video ui.Rect, block platform.TextRegion) ui.Rect {
	return ui.Rect{
		X: video.X + float32(block.X)*video.W, Y: video.Y + float32(block.Y)*video.H,
		W: float32(block.Width) * video.W, H: float32(block.Height) * video.H,
	}
}

func (w *MainWindow) captureLiveTextFrame(ctx context.Context) *image.RGBA {
	// Use the filtered video without player UI or subtitle overlays. The private
	// screenshot avoids changing the user's screenshot settings or clipboard.
	dir, err := os.MkdirTemp("", "beeplayer-livetext-")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(dir)
	name := filepath.Join(dir, "frame.png")
	if ctx.Err() != nil || w.core.MPV.Command("screenshot-to-file", name, "video") != nil || ctx.Err() != nil {
		return nil
	}
	file, err := os.Open(name)
	if err != nil {
		return nil
	}
	defer file.Close()
	frame, err := png.Decode(file)
	if err != nil || ctx.Err() != nil {
		return nil
	}
	if rgba, ok := frame.(*image.RGBA); ok {
		return rgba
	}
	rgba := image.NewRGBA(frame.Bounds())
	draw.Draw(rgba, rgba.Bounds(), frame, frame.Bounds().Min, draw.Src)
	return rgba
}

func (w *MainWindow) copyLiveText(text string) {
	if text != "" {
		mygo.Clipboard.WriteText(text)
		w.ShowOSD(model.OSDMessage{Type: model.OSDCopiedText})
	}
}
