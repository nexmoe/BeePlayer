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
