package mpv

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ColorPipeline describes mpv's libplacebo color output options. An empty
// value leaves that option untouched; a zero peak leaves its setting intact.
type ColorPipeline struct {
	ToneMapping, TargetPrimaries, TargetTransfer string
	TargetPeak                                   float64
}

// ConfigureColorPipeline applies the requested options and returns a restore
// function. Call it from a client goroutine, never the AppKit main thread.
func (c *Controller) ConfigureColorPipeline(p ColorPipeline) (func() error, error) {
	if math.IsNaN(p.TargetPeak) || math.IsInf(p.TargetPeak, 0) || p.TargetPeak < 0 {
		return nil, errors.New("invalid target peak")
	}
	options := []struct{ name, value string }{
		{"tone-mapping", p.ToneMapping}, {"target-prim", p.TargetPrimaries},
		{"target-trc", p.TargetTransfer},
	}
	if p.TargetPeak > 0 {
		options = append(options, struct{ name, value string }{"target-peak", strconv.FormatFloat(p.TargetPeak, 'f', -1, 64)})
	}
	var names, values, previous []string
	for _, option := range options {
		if option.value == "" {
			continue
		}
		old, err := c.GetString("options/" + option.name)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", option.name, err)
		}
		names, values, previous = append(names, option.name), append(values, option.value), append(previous, old)
	}
	restore := func(n int) error {
		var result error
		for i := n - 1; i >= 0; i-- {
			if err := c.SetString("options/"+names[i], previous[i]); err != nil {
				result = errors.Join(result, fmt.Errorf("restore %s: %w", names[i], err))
			}
		}
		return result
	}
	for i := range names {
		if err := c.SetString("options/"+names[i], values[i]); err != nil {
			return nil, errors.Join(fmt.Errorf("set %s: %w", names[i], err), restore(i))
		}
	}
	return func() error { return restore(len(names)) }, nil
}

// SetGLSLShaders atomically replaces mpv's ordered shader stack. Passing a
// node array preserves paths containing colons, commas, and other separators.
// An empty slice clears the stack. Shader files are supplied by the user.
func (c *Controller) SetGLSLShaders(paths []string) error {
	values := make([]any, len(paths))
	for i, path := range paths {
		if path == "" || strings.ContainsRune(path, '\x00') {
			return fmt.Errorf("invalid shader path at index %d", i)
		}
		values[i] = path
	}
	return c.SetNode("options/glsl-shaders", values)
}

// ShaderStack returns the ordered list currently applied to mpv.
func (c *Controller) ShaderStack() ([]string, error) {
	node, err := c.GetNode("options/glsl-shaders")
	if err != nil {
		return nil, err
	}
	values, _ := node.([]any)
	paths := make([]string, 0, len(values))
	for _, value := range values {
		if path, ok := value.(string); ok {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

// SetImageLUT applies a LUT to the source image in gpu-next.
func (c *Controller) SetImageLUT(path string) error {
	if strings.ContainsRune(path, '\x00') {
		return errors.New("invalid image LUT path")
	}
	return c.SetString("options/image-lut", path)
}

func (c *Controller) ClearImageLUT() error { return c.SetImageLUT("") }

// SetVideoRange controls RGB output levels, leaving source tags intact.
func (c *Controller) SetVideoRange(rangeMode string) error {
	switch rangeMode {
	case "auto", "full", "limited":
		return c.SetString("options/video-output-levels", rangeMode)
	default:
		return fmt.Errorf("invalid video range %q", rangeMode)
	}
}

// SetPixelZoom takes a linear scale relative to the fitted picture. Pan is
// measured in fractions of the scaled image. Keep at least part in view.
func (c *Controller) SetPixelZoom(scale, panX, panY float64) error {
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) ||
		math.IsNaN(panX) || math.IsInf(panX, 0) || math.IsNaN(panY) || math.IsInf(panY, 0) {
		return errors.New("invalid pixel zoom or pan")
	}
	for _, option := range []struct {
		name  string
		value float64
	}{
		{"video-zoom", min(5, max(-5, math.Log2(scale)))},
		{"video-pan-x", min(0.5, max(-0.5, panX))},
		{"video-pan-y", min(0.5, max(-0.5, panY))},
	} {
		if err := c.SetDouble(option.name, option.value); err != nil {
			return fmt.Errorf("set %s: %w", option.name, err)
		}
	}
	return nil
}

func (c *Controller) ResetPixelZoom() error { return c.SetPixelZoom(1, 0, 0) }

// StepFrame uses one command per request so successive seeks don't coalesce.
// mpv's frame-back-step is the no-argument alias for frame-step -1 seek.
func (c *Controller) StepFrame(delta int) error {
	switch {
	case delta == 0:
		return nil
	case delta == 1:
		return c.FrameStep()
	case delta == -1:
		return c.FrameBackStep()
	case delta < -math.MaxInt32 || delta > math.MaxInt32:
		return errors.New("frame step out of range")
	case delta < 0:
		return c.Command("frame-step", strconv.Itoa(delta), "seek")
	default:
		return c.Command("frame-step", strconv.Itoa(delta))
	}
}

const soloLabel = "@bee-chsolo"

// SetChannelSolo monitors selected channels in source order. Bit zero is
// channel one. Mute wins over solo, and a lone mic feeds both speakers.
func (c *Controller) SetChannelSolo(totalChannels int, soloMask, muteMask uint32) error {
	if totalChannels < 1 || totalChannels > maxMeterChannels || (soloMask|muteMask)>>totalChannels != 0 {
		return errors.New("invalid channel count or mask")
	}
	if soloMask == 0 && muteMask == 0 {
		return c.ClearChannelSolo()
	}
	var sides [2][]string
	count := 0
	for i := range totalChannels {
		bit := uint32(1) << i
		if muteMask&bit != 0 || soloMask != 0 && soloMask&bit == 0 {
			continue
		}
		side := i % 2
		if soloMask != 0 {
			side = count % 2
		}
		sides[side] = append(sides[side], "c"+strconv.Itoa(i))
		count++
	}
	if count == 1 {
		mono := append(sides[0], sides[1]...)
		sides[0], sides[1] = mono, mono
	}
	// '<' normalizes the sum of gains on each side to avoid clipping.
	output := func(channels []string) string {
		switch len(channels) {
		case 0:
			return "=0*c0"
		case 1:
			return "=" + channels[0]
		default:
			return "<" + strings.Join(channels, "+")
		}
	}
	graph := "pan=stereo|c0" + output(sides[0]) + "|c1" + output(sides[1])
	// mpv replaces a matching label in place, preserving the rest of af.
	return c.Command("af", "add", soloLabel+":lavfi=["+graph+"]")
}

func (c *Controller) ClearChannelSolo() error {
	return c.Command("af", "remove", soloLabel)
}

// SetExternalCompareFile configures the external track list and complex
// graph for the next load of A. mpv discovers external-files at load time.
// The graph is a trusted lavfi expression supplied by the caller.
func (c *Controller) SetExternalCompareFile(path string, lavfiComplex string) error {
	if path == "" || strings.TrimSpace(lavfiComplex) == "" ||
		strings.ContainsRune(path, '\x00') || strings.ContainsRune(lavfiComplex, '\x00') {
		return errors.New("invalid compare file or graph")
	}
	return c.configureCompare(path, lavfiComplex)
}

// ClearExternalCompareFile restores the options from before the first B
// selection. Reload A to drop tracks already opened by the demuxer.
func (c *Controller) ClearExternalCompareFile() error {
	return c.configureCompare("", "")
}

func (c *Controller) configureCompare(path, graph string) error {
	// Serialize the option pair and its per-instance snapshot with other
	// controller operations. Replacing B must not lose the original settings.
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.active(); err != nil {
		return err
	}
	const snapshot = "user-data/bee-compare"
	filesName := "options/external-files"
	graphName := "options/lavfi-complex"
	oldFiles, err := c.backend.Get(filesName, FormatNode)
	if err != nil {
		return err
	}
	oldGraph, err := c.backend.Get(graphName, FormatString)
	if err != nil {
		return err
	}
	// mpv reports an unavailable property until this key has been set.
	node, _ := c.backend.Get(snapshot, FormatNode)
	saved, _ := node.(map[string]any)
	files := []any{path}
	if path == "" {
		if saved == nil {
			return nil
		}
		var ok bool
		if files, ok = saved["files"].([]any); !ok {
			return errors.New("invalid saved external file list")
		}
		if graph, ok = saved["graph"].(string); !ok {
			return errors.New("invalid saved compare graph")
		}
	}

	// A node array avoids interpreting commas or path separators as syntax.
	if err := c.backend.Set(filesName, FormatNode, files); err != nil {
		return err
	}
	if err := c.backend.Set(graphName, FormatString, graph); err != nil {
		return errors.Join(err, c.backend.Set(filesName, FormatNode, oldFiles))
	}
	if path == "" {
		err = c.backend.Set(snapshot, FormatNode, nil)
	} else if saved == nil {
		err = c.backend.Set(snapshot, FormatNode, map[string]any{"files": oldFiles, "graph": oldGraph})
	}
	if err != nil {
		return errors.Join(err, c.backend.Set(filesName, FormatNode, oldFiles), c.backend.Set(graphName, FormatString, oldGraph))
	}
	return nil
}
