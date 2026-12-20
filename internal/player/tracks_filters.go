package player

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

func (c *Core) SetTrack(t model.TrackType, id int) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	name := ""
	switch t {
	case model.TrackVideo:
		name = "vid"
	case model.TrackAudio:
		name = "aid"
	case model.TrackSub:
		name = "sid"
	case model.TrackSecondSub:
		name = "secondary-sid"
	default:
		return fmt.Errorf("unknown track type %q", t)
	}
	value := strconv.Itoa(id)
	if id <= 0 {
		value = "no"
	}
	if err := c.MPV.SetString(name, value); err != nil {
		return err
	}
	c.osd(model.OSDTrack, value)
	return nil
}
func (c *Core) LoadExternalSubtitle(path string) error {
	if err := c.requireMPV(); err != nil {
		return err
	}
	return c.MPV.SubAdd(path)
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
	v := "auto"
	if c.Info.Snapshot().HWDec != "no" {
		v = "no"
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
func (c *Core) SetAudioDevice(v string) error    { return c.setString("audio-device", v, model.OSDCustom) }
func (c *Core) SetSubDelay(v float64) error      { return c.setDouble("sub-delay", v, model.OSDSubDelay) }
func (c *Core) SetSubScale(v float64) error      { return c.setDouble("sub-scale", v, model.OSDSubScale) }
func (c *Core) SetSubPos(v float64) error        { return c.setDouble("sub-pos", v, model.OSDSubPos) }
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
func (c *Core) SetSubEncoding(v string) error { return c.setString("sub-codepage", v, model.OSDCustom) }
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
