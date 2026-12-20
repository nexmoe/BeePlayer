package player

import (
	"strings"

	"github.com/nexmoe/BeePlayer/internal/config"
)

func subtitleTextOptions(cfg *config.Store) map[string]string {
	options := map[string]string{
		"sub-font":     "sans-serif",
		"osd-font":     "sans-serif",
		"sub-codepage": "auto",
	}
	if cfg != nil {
		if font := strings.TrimSpace(cfg.String(config.KeySubTextFont)); font != "" {
			options["sub-font"] = font
		}
		if codepage := strings.TrimSpace(cfg.String(config.KeyDefaultEncoding)); codepage != "" {
			options["sub-codepage"] = codepage
		}
	}
	return options
}

func applySubtitleFontProviders(options map[string]string) {
	provider := defaultSubtitleFontProvider(options)
	for _, option := range []string{"sub-font-provider", "osd-font-provider"} {
		if _, explicit := options[option]; !explicit {
			options[option] = provider
		}
	}
}
