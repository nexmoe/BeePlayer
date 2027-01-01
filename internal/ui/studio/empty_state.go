package studio

import "github.com/nexmoe/BeePlayer/internal/ui/emptystate"

// EmptyStatePalette follows the host surface's current theme.
func EmptyStatePalette(colors func() Colors) func() emptystate.Colors {
	return func() emptystate.Colors {
		c := colors()
		return emptystate.Colors{Title: c.TextPrimary, Description: c.TextSecondary, Light: !c.Dark}
	}
}
