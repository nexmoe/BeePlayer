package player

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// Screenshot captures the current frame and emits an OSD preview when decoding is available.
func (c *Core) Screenshot(includeSub bool) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	format := "png"
	dir := ""
	keep := false
	if c.deps.Config != nil {
		var f config.ScreenshotFormat
		if c.deps.Config.JSON(config.KeyScreenshotFormat, &f) == nil {
			format = f.String()
		}
		keep = c.deps.Config.Bool(config.KeyScreenshotSaveToFile)
		if keep {
			dir = c.deps.Config.String(config.KeyScreenshotFolder)
			if dir == "~" || strings.HasPrefix(dir, "~/") {
				home, err := os.UserHomeDir()
				if err != nil {
					return err
				}
				if dir == "~" {
					dir = home
				} else {
					dir = filepath.Join(home, strings.TrimPrefix(dir, "~/"))
				}
			}
			if err := os.MkdirAll(dir, 0700); err != nil {
				return err
			}
		}
	}
	tmp, err := os.CreateTemp(dir, "beeplayer-*."+format)
	if err != nil {
		return err
	}
	path := tmp.Name()
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Remove(path); err != nil {
		return err
	}
	if !keep {
		defer os.Remove(path)
	}
	mode := "video"
	if includeSub {
		mode = "subtitles"
	}
	if err = c.MPV.Command("screenshot-to-file", path, mode); err != nil {
		return err
	}
	decoder := ffmpeg.NewController()
	if c.manager != nil && c.manager.Deps.FFmpeg != nil {
		decoder = c.manager.Deps.FFmpeg
	}
	pixels, w, h, decodeErr := decoder.DecodeImage(context.Background(), path)
	msg := model.OSDMessage{Type: model.OSDScreenshot, ScreenshotPath: path}
	if decodeErr == nil {
		msg.ScreenshotRGBA = pixels
		msg.ScreenshotW = w
		msg.ScreenshotH = h
	}
	c.Info.EmitOSD(msg)
	return nil
}
