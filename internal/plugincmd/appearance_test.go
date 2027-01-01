package plugincmd

import (
	"path/filepath"
	"strings"
	"testing"
)

// Surface: plugin authoring CLI and packaged theme contracts.
func TestAppearanceCheck(t *testing.T) {
	t.Run("user gets diagnostics for invalid theme files and ungranted placement changes", func(t *testing.T) {
		// Given a skin that declares colors only and a broken file.
		dir := t.TempDir()
		command(t, dir, 0, "new", "demo")
		write(t, filepath.Join(dir, "demo/Info.json"), `{"name":"Demo","author":{"name":"A"},"identifier":"org.demo","entry":"src/index.js","version":"1","beeplayerApiVersion":2,"permissions":["theme-override"],"contributes":{"themes":[{"id":"paper","layout":{"navigation":"right"},"file":"paper.json"}]}}`)
		write(t, filepath.Join(dir, "demo/paper.json"), `{"tokens":{"poster.radius":"-3"}}`)
		// When the author checks their bundle before publishing.
		out := string(command(t, dir, 2, "check", "demo", "--json"))
		// Then both corrections are actionable in one pass.
		for _, msg := range []string{"ui-modify", "poster.radius", "paper.json"} {
			if !strings.Contains(out, msg) {
				t.Errorf("missing %s in %s", msg, out)
			}
		}
	})
	t.Run("user gets an actionable check for invalid script literals", func(t *testing.T) {
		// Given valid declared permissions and invalid values.
		dir := t.TempDir()
		command(t, dir, 0, "new", "demo")
		write(t, filepath.Join(dir, "demo/Info.json"), `{"name":"Demo","author":{"name":"A"},"identifier":"org.demo","entry":"src/index.js","version":"1","beeplayerApiVersion":2,"permissions":["theme-override","ui-modify"]}`)
		write(t, filepath.Join(dir, "demo/src/index.js"), "beeplayer.ui.setLayout({navigation:'void'});\nbeeplayer.theme.patch({density:'tiny'});")
		// When inspecting the JS entry.
		out := string(command(t, dir, 2, "check", "demo", "--json"))
		// Then the layout and style errors point to the offending fields.
		for _, msg := range []string{"navigation", "density", "src/index.js"} {
			if !strings.Contains(out, msg) {
				t.Errorf("missing %s in %s", msg, out)
			}
		}
	})
}
