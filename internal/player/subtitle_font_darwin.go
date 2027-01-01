//go:build darwin && !ios

package player

import (
	"os"
	"path/filepath"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/logger"
)

// IINA's libass enables both CoreText and Fontconfig. CoreText selects fallback
// faces that cannot render some installed CJK glyphs on macOS. Fontconfig must
// have an explicit config because IINA's compiled-in default is a CI build path.
const macOSSubtitleFonts = `<?xml version="1.0"?>
<!DOCTYPE fontconfig SYSTEM "urn:fontconfig:fonts.dtd">
<fontconfig>
  <dir>/System/Library/Fonts</dir>
  <dir>/System/Library/Fonts/Supplemental</dir>
  <dir>/Library/Fonts</dir>
  <dir prefix="home">Library/Fonts</dir>
  <cachedir prefix="xdg">fontconfig</cachedir>
  <selectfont>
    <rejectfont><glob>*/LastResort.otf</glob></rejectfont>
  </selectfont>
  <match target="pattern">
    <test qual="all" name="family" compare="not_eq"><string>sans-serif</string></test>
    <test qual="all" name="family" compare="not_eq"><string>serif</string></test>
    <test qual="all" name="family" compare="not_eq"><string>monospace</string></test>
    <edit name="family" mode="append_last"><string>sans-serif</string></edit>
  </match>
  <alias>
    <family>sans-serif</family>
    <prefer>
      <family>Helvetica</family>
      <family>PingFang SC</family>
      <family>Hiragino Sans GB</family>
      <family>Heiti SC</family>
      <family>PingFang TC</family>
      <family>Heiti TC</family>
      <family>Hiragino Sans</family>
      <family>Apple SD Gothic Neo</family>
      <family>Geeza Pro</family>
      <family>Arial Hebrew</family>
      <family>Thonburi</family>
      <family>Kohinoor Devanagari</family>
      <family>Arial Unicode MS</family>
    </prefer>
  </alias>
  <alias>
    <family>serif</family>
    <prefer>
      <family>Times New Roman</family>
      <family>Songti SC</family>
      <family>Songti TC</family>
      <family>Hiragino Mincho ProN</family>
      <family>AppleMyungjo</family>
      <family>Hiragino Sans GB</family>
      <family>Geeza Pro</family>
      <family>Arial Hebrew</family>
      <family>Thonburi</family>
      <family>Kohinoor Devanagari</family>
      <family>Arial Unicode MS</family>
    </prefer>
  </alias>
  <alias>
    <family>monospace</family>
    <prefer>
      <family>Courier New</family>
      <family>Menlo</family>
      <family>Monaco</family>
      <family>PingFang SC</family>
      <family>Hiragino Sans GB</family>
      <family>Heiti SC</family>
      <family>PingFang TC</family>
      <family>Heiti TC</family>
      <family>Hiragino Sans</family>
      <family>Apple SD Gothic Neo</family>
      <family>Geeza Pro</family>
      <family>Arial Hebrew</family>
      <family>Thonburi</family>
      <family>Kohinoor Devanagari</family>
      <family>Arial Unicode MS</family>
    </prefer>
  </alias>
</fontconfig>
`

func defaultSubtitleFontProvider(options map[string]string) string {
	sub, subOverride := options["sub-font-provider"]
	osd, osdOverride := options["osd-font-provider"]
	if subOverride && osdOverride && sub != "fontconfig" && osd != "fontconfig" {
		return "auto"
	}
	if err := configureMacOSSubtitleFonts(); err != nil {
		logger.Default().Logf(logger.General, logger.LevelWarning, "Could not configure subtitle fonts: %v", err)
		return "auto"
	}
	return "fontconfig"
}

// Both dev and the packaged app carry this config in the executable. Publish
// it before libass starts and honor a Fontconfig file supplied by the user.
var configureMacOSSubtitleFonts = sync.OnceValue(func() error {
	if os.Getenv("FONTCONFIG_FILE") != "" {
		return nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(cache, "BeePlayer", "fontconfig")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, "fonts-*.conf")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.WriteString(macOSSubtitleFonts)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	path := filepath.Join(dir, "fonts.conf")
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	return os.Setenv("FONTCONFIG_FILE", path)
})
