package player

import (
	"os"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/extman"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/mpv"
)

// All three slots share the preference lock so concurrent changes cannot
// overwrite each other's read/modify/write of mpv's ordered shader stack.
type hdrScopesState struct {
	path, grade, comparison         string
	options                         extman.HDRScopesOptions
	watching                        bool
	outputPrimaries, outputTransfer string
}

func scopeMode(name string) (extman.HDRScopeMode, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "stats", "luminance":
		return extman.HDRScopeLuminance, true
	case "false-color", "falsecolor":
		return extman.HDRScopeFalseColor, true
	case "gamut":
		return extman.HDRScopeGamut, true
	case "waveform":
		return extman.HDRScopeWaveform, true
	case "parade":
		return extman.HDRScopeParade, true
	case "vectorscope":
		return extman.HDRScopeVectorscope, true
	case "histogram":
		return extman.HDRScopeHistogram, true
	}
	return extman.HDRScopeLuminance, false
}

func hdrScopesOptions(mode string, video map[string]any) extman.HDRScopesOptions {
	options := extman.HDRScopesOptions{Transfer: extman.HDRTransferSDR, Primaries: extman.HDRPrimariesBT709}
	options.Mode, _ = scopeMode(mode)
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

// RefreshHDRScopes updates the optional shader after its plugin changes state.
func (c *Core) RefreshHDRScopes() {
	c.syncHDRScopes()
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
	if c.manager != nil && c.manager.Deps.Plugins != nil {
		enabled = enabled && c.manager.Deps.Plugins.BuiltinEnabled(extman.HDRScopes)
	}
	if !enabled && state.path == "" {
		return
	}
	var options extman.HDRScopesOptions
	if enabled {
		// Cinema never registers Studio-specific observers unless scopes are used.
		if !state.watching {
			for _, key := range []config.Key{config.KeyReviewScopesComposite, config.KeyReviewScopesScale, config.KeyReviewScopesTap, config.KeyReviewScopesLayout} {
				p.off = append(p.off, p.cfg.Subscribe(key, func(config.Key, any) { c.syncHDRScopes() }))
			}
			state.watching = true
		}
		settings := p.cfg.ReviewScopes()
		node, _ := c.MPV.GetNode("video-params")
		video, _ := node.(map[string]any)
		if settings.Tap == "post-lut" && state.outputTransfer != "" {
			video = map[string]any{"gamma": state.outputTransfer, "primaries": state.outputPrimaries}
		}
		options = hdrScopesOptions(p.cfg.String(config.KeyHdrScopesMode), video)
		if settings.Tap == "post-lut" {
			options.Tap = extman.ScopeTapPostLUT
		}
		if settings.Scale == "ire" {
			options.FalseColorScale = extman.FalseColorIRE
		}
		if settings.Layout == "canvas" {
			options.Layout = extman.ScopeLayoutFullCanvas
		}
		for _, name := range settings.Composite {
			if mode, ok := scopeMode(name); ok && !slices.Contains(options.Scopes, mode) {
				options.Scopes = append(options.Scopes, mode)
			}
		}
		if state.path != "" && state.options.Equal(options) {
			return
		}
	}
	if err := c.replaceHDRScopes(state, enabled, options); err != nil {
		logger.Default().Logf(logger.General, logger.LevelWarning, "apply HDR scopes: %v", err)
	}
}

func (c *Core) replaceHDRScopes(state *hdrScopesState, enabled bool, opts extman.HDRScopesOptions) error {
	var data []byte
	if enabled {
		var err error
		data, err = extman.HDRScopesShader(opts)
		if err != nil {
			return err
		}
	}
	old := state.options
	state.options = opts
	if err := state.replaceHook(c.MPV, &state.path, "hdr-scopes", data); err != nil {
		state.options = old
		return err
	}
	return nil
}

// replaceHook owns only exact paths it created. Keep the old file live
// until mpv accepts the new stack, including on a failed replacement.
func (s *hdrScopesState) replaceHook(m *mpv.Controller, slot *string, kind string, data []byte) error {
	old := *slot
	if old == "" && len(data) == 0 {
		return nil
	}
	stack, err := m.ShaderStack()
	if err != nil {
		return err
	}
	stack = slices.DeleteFunc(stack, func(path string) bool {
		return path == s.path || path == s.grade || path == s.comparison
	})
	var filename string
	if len(data) > 0 {
		file, err := os.CreateTemp("", "beeplayer-"+kind+"-*.hook")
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
	}
	*slot = filename
	// Unpack A/B first. Pre-LUT scopes measure MAIN before grading,
	// post-LUT scopes measure OUTPUT after the display transform.
	order := [3]string{s.comparison, s.path, s.grade}
	if s.options.Tap == extman.ScopeTapPostLUT {
		order[1], order[2] = order[2], order[1]
	}
	for _, p := range order {
		if p != "" {
			stack = append(stack, p)
		}
	}
	if err = m.SetGLSLShaders(stack); err != nil {
		*slot = old
		if filename != "" {
			_ = os.Remove(filename)
		}
		return err
	}
	if old != "" {
		_ = os.Remove(old)
	}
	return nil
}
