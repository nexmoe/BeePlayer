package player

import (
	"os"
	"slices"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/logger"
)

type hdrScopesState struct {
	path    string
	options extman.HDRScopesOptions
}

func hdrScopesOptions(mode string, video map[string]any) extman.HDRScopesOptions {
	options := extman.HDRScopesOptions{Transfer: extman.HDRTransferSDR, Primaries: extman.HDRPrimariesBT709}
	switch mode {
	case "false-color", "falsecolor":
		options.Mode = extman.HDRScopeFalseColor
	case "gamut":
		options.Mode = extman.HDRScopeGamut
	}
	switch video["gamma"] {
	case "pq":
		options.Transfer = extman.HDRTransferPQ
	case "hlg":
		options.Transfer = extman.HDRTransferHLG
	}
	switch video["primaries"] {
	case "bt.2020", "bt.2100", "bt2020":
		options.Primaries = extman.HDRPrimariesBT2020
	case "display-p3", "dci-p3", "p3-d65":
		options.Primaries = extman.HDRPrimariesP3D65
	}
	return options
}

func (c *Core) syncHDRScopes() {
	p := c.mpvPrefs
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	state := &p.hdrScopes
	enabled := p.cfg.Bool(config.KeyHdrScopesEnabled)
	if !enabled && state.path == "" {
		return
	}
	var options extman.HDRScopesOptions
	if enabled {
		node, _ := c.MPV.GetNode("video-params")
		video, _ := node.(map[string]any)
		options = hdrScopesOptions(p.cfg.String(config.KeyHdrScopesMode), video)
		if state.path != "" && state.options == options {
			return
		}
	}
	if err := c.replaceHDRScopes(state, enabled, options); err != nil {
		logger.Default().Logf(logger.General, logger.LevelWarning, "apply HDR scopes: %v", err)
	}
}

func (c *Core) replaceHDRScopes(state *hdrScopesState, enabled bool, opts extman.HDRScopesOptions) error {
	stack, err := c.MPV.ShaderStack()
	if err != nil {
		return err
	}
	stack = slices.DeleteFunc(stack, func(path string) bool { return path == state.path })
	var filename string
	if enabled {
		data, err := extman.HDRScopesShader(opts)
		if err != nil {
			return err
		}
		file, err := os.CreateTemp("", "beeplayer-hdr-scopes-*.hook")
		if err != nil {
			return err
		}
		filename = file.Name()
		_, err = file.Write(data)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(filename)
			return err
		}
		stack = append(stack, filename)
	}
	if err := c.MPV.SetGLSLShaders(stack); err != nil {
		if filename != "" {
			_ = os.Remove(filename)
		}
		return err
	}
	if state.path != "" {
		_ = os.Remove(state.path)
	}
	*state = hdrScopesState{path: filename, options: opts}
	return nil
}
