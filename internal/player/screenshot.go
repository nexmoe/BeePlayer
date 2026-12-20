package player

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
)

// Screenshot captures the frame for the enabled file, clipboard, and preview destinations.
func (c *Core) Screenshot(includeSub bool) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	format, dir, template := "png", "", "%F-%n"
	keep, copyImage, preview := false, false, true
	if cfg := c.deps.Config; cfg != nil {
		var f config.ScreenshotFormat
		if cfg.JSON(config.KeyScreenshotFormat, &f) == nil {
			format = f.String()
		}
		keep = cfg.Bool(config.KeyScreenshotSaveToFile)
		copyImage = cfg.Bool(config.KeyScreenshotCopyToClipboard)
		preview = cfg.Bool(config.KeyScreenshotShowPreview)
		template = cfg.String(config.KeyScreenshotTemplate)
		dir = cfg.String(config.KeyScreenshotFolder)
	}
	if !keep && !copyImage && !preview {
		return nil
	}
	var path string
	if keep {
		if dir == "~" || strings.HasPrefix(dir, "~/") {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			dir = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(dir, "~"), "/"))
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		var err error
		snap := c.Info.Snapshot()
		position, posErr := c.MPV.GetDouble("time-pos")
		if posErr != nil {
			position = snap.Position
		}
		path, err = c.reserveScreenshot(dir, format, template, mediaFilename(snap.CurrentURL), position, time.Now())
		if err != nil {
			return err
		}
	} else {
		tmp, err := os.MkdirTemp("", "beeplayer-screenshot-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		path = filepath.Join(tmp, "screenshot.png")
	}
	mode := "video"
	if includeSub {
		mode = "subtitles"
	}
	if err := c.MPV.Command("screenshot-to-file", path, mode); err != nil {
		if keep {
			_ = os.Remove(path)
		}
		return err
	}
	if !copyImage && !preview {
		return nil
	}

	decoder := ffmpeg.NewController()
	if c.manager != nil && c.manager.Deps.FFmpeg != nil {
		decoder = c.manager.Deps.FFmpeg
	}
	pixels, w, h, decodeErr := decoder.DecodeImage(context.Background(), path)
	if preview {
		msg := model.OSDMessage{Type: model.OSDScreenshot}
		if keep {
			msg.ScreenshotPath = path
		}
		if decodeErr == nil {
			msg.ScreenshotRGBA, msg.ScreenshotW, msg.ScreenshotH = pixels, w, h
		}
		c.Info.EmitOSD(msg)
	}
	if !copyImage {
		return nil
	}
	if decodeErr != nil {
		return decodeErr
	}
	if c.manager == nil || c.manager.Deps.CopyScreenshot == nil {
		return errors.New("screenshot clipboard unavailable")
	}
	var data bytes.Buffer
	img := &image.RGBA{Pix: pixels, Stride: 4 * w, Rect: image.Rect(0, 0, w, h)}
	if err := png.Encode(&data, img); err != nil {
		return err
	}
	return c.manager.Deps.CopyScreenshot(data.Bytes())
}

func (c *Core) reserveScreenshot(dir, format, template, filename string, position float64, now time.Time) (string, error) {
	c.behavior.screenshotMu.Lock()
	defer c.behavior.screenshotMu.Unlock()
	for collision := 0; ; collision++ {
		c.behavior.screenshotNext++
		n := c.behavior.screenshotNext
		name := screenshotName(template, filename, position, n, now)
		if collision > 0 && name == screenshotName(template, filename, position, n-1, now) {
			name += fmt.Sprintf("-%04d", n)
		}
		path := filepath.Join(dir, name+"."+format)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(path)
			return "", err
		}
		return path, nil
	}
}

func screenshotName(template, filename string, position float64, sequence int, now time.Time) string {
	stem := strings.TrimSuffix(filename, filepath.Ext(filename))
	if stem == "" {
		stem = "screenshot"
	}
	if filename == "" {
		filename = stem
	}
	if math.IsNaN(position) || math.IsInf(position, 0) || position > float64(math.MaxInt32) {
		position = 0
	}
	seconds := int(max(0, position))
	if template == "" {
		template = "%F-%n"
	}
	name := strings.NewReplacer(
		"%%", "%", "%f", filename, "%F", stem, "%n", fmt.Sprintf("%04d", sequence),
		"%P", fmt.Sprintf("%02d-%02d-%02d", seconds/3600, seconds/60%60, seconds%60),
		"%t", now.Format("2006-01-02_15-04-05"),
	).Replace(template)
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	for len(name) > 220 {
		name = name[:strings.LastIndexFunc(name, func(rune) bool { return true })]
	}
	name = strings.Trim(name, ". ")
	if name == "" {
		return "screenshot"
	}
	if !filepath.IsLocal(name + ".png") {
		return "_" + name
	}
	return name
}
