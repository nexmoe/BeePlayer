package theme

import (
	"bytes"
	"image/color"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/ui/appearance"
)

// Surface: the rasterized vectors consumed by the player's native controls.
func TestAppearanceIcons(t *testing.T) {
	t.Run("user can switch between outlined and filled icons without altering the default icon set", func(t *testing.T) {
		// Given two skins with contrasting built-in vector styles.
		outline, err := appearance.Parse(map[string]string{"iconStyle": "outline"})
		if err != nil {
			t.Fatal(err)
		}
		filled, err := appearance.Parse(map[string]string{"iconStyle": "filled"})
		if err != nil {
			t.Fatal(err)
		}
		// When a user previews the same transport control in both themes.
		pixels := func(name string, a appearance.Style) []byte {
			return StyledIcon(name, a).Image(48, 48, color.White).Pix
		}
		original := Icon("play").Image(48, 48, color.White)
		bold := pixels("play", filled)
		// Then the filled icon paints more of the triangle and no stock glyph changes.
		coverage := func(pix []byte) int {
			count := 0
			for i := 3; i < len(pix); i += 4 {
				if pix[i] > 128 {
					count++
				}
			}
			return count
		}
		if coverage(bold) <= coverage(original.Pix) || !bytes.Equal(pixels("play", outline), original.Pix) {
			t.Errorf("play icon coverage: filled=%d, outline=%d", coverage(bold), coverage(original.Pix))
		}
		if !bytes.Equal(pixels("star-filled", outline), pixels("star-filled", filled)) {
			t.Fatal("favorites should stay filled")
		}
		if !bytes.Equal(pixels("not-declared", filled), pixels("circle", filled)) {
			t.Fatal("unknown icons should keep the built-in fallback")
		}
	})
	t.Run("user can override a window material and restore its platform default", func(t *testing.T) {
		// Given an interactive native glass surface.
		tint := s.Hex("#112233")
		fallback := InteractiveGlassMaterial(true, tint)
		// When a plugin selects a supported material.
		for _, tc := range []struct {
			name string
			want ui.Material
		}{
			{"auto", fallback}, {"solid", nil}, {"glass", PopupGlassMaterial(tint)}, {"blur", SurfaceMaterial(false, false, tint)},
		} {
			a, err := appearance.Parse(map[string]string{"material": tc.name})
			if err != nil {
				t.Fatal(err)
			}
			// Then the view receives the requested built-in treatment.
			if got := StyledMaterial(a, fallback, tint); got != tc.want {
				t.Errorf("material %s = %v", tc.name, got)
			}
		}
	})
}
