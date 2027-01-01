package player

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nexmoe/BeePlayer/internal/config"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

func (c *Core) SetTrack(t model.TrackType, id int) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	var name, other, visibility string
	switch t {
	case model.TrackVideo:
		name = "vid"
	case model.TrackAudio:
		name = "aid"
	case model.TrackSub:
		name, other, visibility = "sid", "secondary-sid", "sub-visibility"
	case model.TrackSecondSub:
		name, other, visibility = "secondary-sid", "sid", "secondary-sub-visibility"
	default:
		return fmt.Errorf("unknown track type %q", t)
	}
	value := strconv.Itoa(id)
	if id <= 0 {
		value = "no"
	}
	var err error
	if other != "" {
		err = c.setSubtitleTrack(name, other, visibility, id, value)
	} else {
		// Hide a P5 angle before libmpv can deliver its first shared frame.
		// The selected-track event will release it after the output is verified.
		guard := false
		if t == model.TrackVideo && id > 0 && c.Engine != nil {
			snap := c.Info.published()
			for _, track := range snap.videoTrack.tracks {
				if track.id == id && id != snap.VID && track.dv.Profile == 5 {
					guard = true
					break
				}
			}
		}
		if guard {
			c.Engine.SetVideoSuppressed(true)
		}
		err = c.MPV.SetString(name, value)
		if guard && err != nil {
			c.Engine.SetVideoSuppressed(c.Info.published().VideoSignal.DVProfile == 5)
		}
	}
	if err != nil {
		return err
	}
	c.osd(model.OSDTrack, value)
	return nil
}

func (c *Core) setSubtitleTrack(name, other, visibility string, id int, value string) error {
	c.subtitleMu.Lock()
	defer c.subtitleMu.Unlock()
	kind := model.TrackSub
	if name == "secondary-sid" {
		kind = model.TrackSecondSub
	}
	if id <= 0 {
		if err := c.MPV.SetString(name, value); err != nil {
			return err
		}
		c.rememberSubtitleTrackLocked(kind, 0)
		return nil
	}
	// mpv refuses to assign the same subtitle to both slots.
	if selected, err := c.MPV.GetInt(other); err == nil && selected == int64(id) {
		if err := c.MPV.SetString(other, "no"); err != nil {
			return err
		}
		otherKind := model.TrackSecondSub
		if kind == model.TrackSecondSub {
			otherKind = model.TrackSub
		}
		c.rememberSubtitleTrackLocked(otherKind, 0)
	}
	if err := c.MPV.SetString(name, value); err != nil {
		return err
	}
	if err := c.MPV.SetFlag(visibility, true); err != nil {
		return err
	}
	c.rememberSubtitleTrackLocked(kind, id)
	return nil
}

func (c *Core) LoadExternalSubtitle(path string) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	c.subtitleMu.Lock()
	defer c.subtitleMu.Unlock()
	if err := c.loadExternalSubtitle(path, "select", "", ""); err != nil {
		return err
	}
	if err := c.MPV.SetFlag("sub-visibility", true); err != nil {
		return err
	}
	if sid, err := c.MPV.GetInt("sid"); err == nil && sid > 0 {
		c.rememberSubtitleTrackLocked(model.TrackSub, int(sid))
	}
	return nil
}

func (c *Core) loadExternalSubtitle(path, flags, title, lang string) error {
	local := localPath(path)
	switch strings.ToLower(filepath.Ext(local)) {
	case ".srt", ".ass", ".ssa", ".vtt":
		// These text formats can be decoded without altering the source file.
	default:
		return c.MPV.SubAddWithFlags(path, flags, title, lang)
	}

	const maxTextSubtitleSize = 8 << 20
	info, err := os.Stat(local)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxTextSubtitleSize {
		return c.MPV.SubAddWithFlags(path, flags, title, lang)
	}
	file, err := os.Open(local)
	if err != nil {
		return c.MPV.SubAddWithFlags(path, flags, title, lang)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxTextSubtitleSize+1))
	_ = file.Close()
	if err != nil || len(data) > maxTextSubtitleSize || (utf8.Valid(data) && bytes.IndexByte(data, 0) < 0) {
		return c.MPV.SubAddWithFlags(path, flags, title, lang)
	}
	codepage, _ := c.MPV.GetString("sub-codepage")
	var languages []string
	if c.deps.Config != nil {
		languages = strings.FieldsFunc(c.deps.Config.String(config.KeySubLang), func(ch rune) bool {
			return ch == ',' || ch == ' '
		})
	}
	decoded, err := subtitle.Decode(data, codepage, languages...)
	if err != nil {
		// Leave support for other formats and code pages to mpv.
		return c.MPV.SubAddWithFlags(path, flags, title, lang)
	}
	return c.loadConvertedSubtitle(local, decoded, flags, title, lang)
}

func (c *Core) loadConvertedSubtitle(source string, data []byte, flags, title, lang string) error {
	root := config.ConfiguredStorageFolder(c.deps.Config, config.StorageTemp)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(root, "beeplayer-subtitle-")
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(dir)
		}
	}()
	path := filepath.Join(dir, filepath.Base(source))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}

	c.lifecycleMu.Lock()
	if c.shutting {
		c.lifecycleMu.Unlock()
		return fmt.Errorf("player is shutting down")
	}
	if c.convertedSubtitles == nil {
		c.convertedSubtitles = make(map[string]string)
	}
	c.convertedSubtitles[dir] = mediaIdentity(source)
	c.lifecycleMu.Unlock()

	if err := c.MPV.SubAddWithFlags(path, flags, title, lang); err != nil {
		c.lifecycleMu.Lock()
		delete(c.convertedSubtitles, dir)
		c.lifecycleMu.Unlock()
		return err
	}
	keep = true
	return nil
}

func (c *Core) LoadExternalAudio(path string) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	return c.MPV.AudioAdd(path)
}
func (c *Core) setString(name, value string, t model.OSDType) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	if err := c.MPV.SetString(name, value); err != nil {
		return err
	}
	c.osd(t, value)
	return nil
}
func (c *Core) setDouble(name string, value float64, t model.OSDType) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	if err := c.MPV.SetDouble(name, value); err != nil {
		return err
	}
	c.osd(t, number(value))
	return nil
}
func (c *Core) SetAspect(v string) error {
	return c.setString("video-aspect-override", v, model.OSDAspect)
}
func (c *Core) SetCrop(v string) error { return c.setString("video-crop", v, model.OSDCrop) }
func (c *Core) SetRotation(v int) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	if err := c.MPV.SetInt("video-rotate", int64(v)); err != nil {
		return err
	}
	c.manualRotation.Store(true)
	c.osd(model.OSDRotate, strconv.Itoa(v))
	return nil
}
func (c *Core) ToggleDeinterlace() error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	v := !c.Info.Snapshot().Deinterlace
	if err := c.MPV.SetFlag("deinterlace", v); err != nil {
		return err
	}
	c.osd(model.OSDDeinterlace, strconv.FormatBool(v))
	return nil
}
func (c *Core) ToggleHardwareDecoding() error {
	return c.SetHardwareDecoding(c.Info.Snapshot().HWDec == "no")
}
func (c *Core) SetHardwareDecoding(enabled bool) error {
	v := "no"
	if enabled {
		v = "auto"
	}
	return c.setString("hwdec", v, model.OSDHwdec)
}
func (c *Core) SetVideoEQ(eq model.VideoEQ) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	for _, x := range []struct {
		name  string
		value int
	}{{"contrast", eq.Contrast}, {"brightness", eq.Brightness}, {"saturation", eq.Saturation}, {"gamma", eq.Gamma}, {"hue", eq.Hue}} {
		if err := c.MPV.SetInt(x.name, int64(x.value)); err != nil {
			return err
		}
	}
	previous := c.Info.Snapshot().VideoEQ
	for _, v := range []struct {
		old, value int
		kind       model.OSDType
	}{{previous.Contrast, eq.Contrast, model.OSDContrast}, {previous.Brightness, eq.Brightness, model.OSDBrightness}, {previous.Saturation, eq.Saturation, model.OSDSaturation}, {previous.Gamma, eq.Gamma, model.OSDGamma}, {previous.Hue, eq.Hue, model.OSDHue}} {
		if v.old != v.value {
			c.osd(v.kind, strconv.Itoa(v.value))
		}
	}
	return nil
}
func (c *Core) ResetVideoEQ() error { return c.SetVideoEQ(model.VideoEQ{}) }
func (c *Core) SetAudioDelay(v float64) error {
	return c.setDouble("audio-delay", v, model.OSDAudioDelay)
}
func (c *Core) SetAudioDevice(v string) error { return c.setString("audio-device", v, model.OSDCustom) }
func (c *Core) SetSubDelay(v float64) error   { return c.setDouble("sub-delay", v, model.OSDSubDelay) }
func (c *Core) SetSecondSubDelay(v float64) error {
	return c.setDouble("secondary-sub-delay", v, model.OSDSubDelay)
}
func (c *Core) SetSecondSubScale(v float64) error {
	return c.setDouble("secondary-sub-scale", math.Max(.25, math.Min(4, v)), model.OSDSubScale)
}
func (c *Core) SetSecondSubPos(v float64) error {
	return c.setDouble("secondary-sub-pos", math.Max(0, math.Min(150, v)), model.OSDSubPos)
}
func (c *Core) SetSubScale(v float64) error {
	clamped := math.Max(0.25, math.Min(4, v))
	if err := c.setDouble("sub-scale", clamped, model.OSDSubScale); err != nil {
		return err
	}
	if c.deps.Config != nil {
		_ = c.deps.Config.Set(config.KeySubScale, clamped)
	}
	return nil
}
func (c *Core) SetSubPos(v float64) error {
	clamped := math.Max(0, math.Min(150, v))
	if err := c.setDouble("sub-pos", clamped, model.OSDSubPos); err != nil {
		return err
	}
	if c.deps.Config != nil {
		_ = c.deps.Config.Set(config.KeySubPos, clamped)
	}
	return nil
}
func (c *Core) SetSubVisible(v bool) error       { return c.setVisible("sub-visibility", v) }
func (c *Core) SetSecondSubVisible(v bool) error { return c.setVisible("secondary-sub-visibility", v) }
func (c *Core) setVisible(name string, v bool) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	if err := c.MPV.SetFlag(name, v); err != nil {
		return err
	}
	c.osd(model.OSDSubVisible, strconv.FormatBool(v))
	return nil
}
func (c *Core) SetSubEncoding(v string) error {
	if err := c.setString("sub-codepage", v, model.OSDCustom); err != nil {
		return err
	}
	if c.deps.Config != nil {
		_ = c.deps.Config.Set(config.KeyDefaultEncoding, v)
	}
	return nil
}
func (c *Core) filters(video bool) []model.Filter {
	s := c.Info.Snapshot()
	if video {
		return s.VideoFilters
	}
	return s.AudioFilters
}
func (c *Core) writeFilters(video bool, filters []model.Filter) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	parts := make([]string, len(filters))
	for i, f := range filters {
		parts[i] = f.StringFormat()
	}
	if video {
		return c.MPV.SetVideoFilter(strings.Join(parts, ","))
	}
	return c.MPV.SetAudioFilter(strings.Join(parts, ","))
}
func (c *Core) AddFilter(video bool, f model.Filter) error {
	return c.writeFilters(video, append(c.filters(video), f))
}
func (c *Core) RemoveFilter(video bool, i int) error {
	fs := c.filters(video)
	if i < 0 || i >= len(fs) {
		return fmt.Errorf("filter index out of range")
	}
	return c.writeFilters(video, append(fs[:i], fs[i+1:]...))
}
func (c *Core) ToggleFilter(video bool, i int) error {
	fs := c.filters(video)
	if i < 0 || i >= len(fs) {
		return fmt.Errorf("filter index out of range")
	}
	fs[i].Enabled = !fs[i].Enabled
	return c.writeFilters(video, fs)
}
func (c *Core) MoveFilter(video bool, from, to int) error {
	fs := c.filters(video)
	if from < 0 || from >= len(fs) || to < 0 || to >= len(fs) {
		return fmt.Errorf("filter index out of range")
	}
	f := fs[from]
	fs = append(fs[:from], fs[from+1:]...)
	fs = append(fs, model.Filter{})
	copy(fs[to+1:], fs[to:])
	fs[to] = f
	return c.writeFilters(video, fs)
}

func (c *Core) ToggleFlipHorizontal() error { return c.toggleFlip("hflip") }
func (c *Core) ToggleFlipVertical() error   { return c.toggleFlip("vflip") }

func (c *Core) SetFlipHorizontal(enabled bool) error { return c.setFlip("hflip", enabled) }
func (c *Core) SetFlipVertical(enabled bool) error   { return c.setFlip("vflip", enabled) }

func (c *Core) toggleFlip(name string) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	return c.MPV.Command("vf", "toggle", "@beeplayer-"+name+":"+name)
}

func (c *Core) setFlip(name string, enabled bool) error {
	label := "beeplayer-" + name
	filter, err := c.labeledFilter("vf", label)
	if err != nil {
		return err
	}
	if enabled {
		if filter.Name == name && filter.Enabled {
			return nil
		}
		return c.MPV.Command("vf", "add", "@"+label+":"+name)
	}
	if filter.Label == label {
		return c.MPV.Command("vf", "remove", "@"+label)
	}
	return nil
}

func (c *Core) labeledFilter(property, label string) (model.Filter, error) {
	if err := c.requireMPV(); err != nil {
		return model.Filter{}, err
	}
	raw, err := c.MPV.GetNode(property)
	if err != nil {
		return model.Filter{}, err
	}
	filters, err := mpv.DecodeFilters(raw)
	if err != nil {
		return model.Filter{}, err
	}
	for _, filter := range filters {
		if filter.Label == label {
			return filter, nil
		}
	}
	return model.Filter{}, nil
}

func (c *Core) SetAudioEQ(eq model.AudioEQ) error {
	const label = "beeplayer-eq"
	filter, err := c.labeledFilter("af", label)
	if err != nil {
		return err
	}

	if eq.Gains == [10]float64{} {
		if filter.Label == label {
			err = c.MPV.Command("af", "remove", "@"+label)
		}
	} else {
		var bands [10]string
		for i, gain := range eq.Gains {
			if math.IsNaN(gain) || gain < -12 || gain > 12 {
				return fmt.Errorf("audio EQ gain out of range")
			}
			bands[i] = fmt.Sprintf("equalizer=f=%s:t=o:w=1:g=%s", number(model.AudioEQFreqs[i]), number(gain))
		}
		graph := strings.Join(bands[:], ",")
		// mpv replaces a filter with the same label in place.
		if filter.Name != "lavfi" || !filter.Enabled || filter.Params["graph"] != graph {
			err = c.MPV.Command("af", "add", "@"+label+":lavfi=["+graph+"]")
		}
	}
	if err != nil {
		return err
	}
	if c.Info.Snapshot().AudioEQ != eq {
		c.Info.Update(func(s *Snapshot) { s.AudioEQ = eq })
	}
	return nil
}

func (c *Core) ResetAudioEQ() error { return c.SetAudioEQ(model.AudioEQ{Preset: "Flat"}) }
