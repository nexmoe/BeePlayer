package plugincmd

import (
	"fmt"

	"github.com/nexmoe/BeePlayer/internal/plugin/docsgen"
)

func (c *cli) docs(cmd string, pos []string, f flags) (any, error) {
	dir := c.cwd
	formats := []string{"ts", "schema"}
	if cmd == "docs" {
		if len(pos) != 1 || pos[0] != "export" {
			return nil, fmt.Errorf("expected docs export")
		}
		dir = localPath(dir, f.get("out", "."))
		formats = []string{f.get("format", "all")}
	} else if len(pos) > 1 {
		return nil, fmt.Errorf("types accepts one directory")
	} else if len(pos) > 0 {
		dir = localPath(dir, pos[0])
	}
	for _, format := range formats {
		if err := docsgen.Export(dir, format, f.has("check")); err != nil {
			return nil, err
		}
	}
	return map[string]any{"ok": true, "out": dir, "checked": f.has("check")}, nil
}
