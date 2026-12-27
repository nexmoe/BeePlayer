package plugincmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ipc"
)

type stamp struct{ size, modified int64 }

func snapshot(dir string) (map[string]stamp, error) {
	files := map[string]stamp{}
	err := filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if file != dir && slices.Contains([]string{".git", "node_modules", ".cache"}, d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		rel, e := filepath.Rel(dir, file)
		if e != nil {
			return e
		}
		files[rel] = stamp{info.Size(), info.ModTime().UnixNano()}
		return nil
	})
	return files, err
}

func build(ctx context.Context, dir, command string) error {
	name, arg := "sh", "-c"
	if runtime.GOOS == "windows" {
		name, arg = "cmd.exe", "/C"
	}
	cmd := exec.CommandContext(ctx, name, arg, command)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("build failed: %w\n%s", err, output)
	}
	return nil
}

func (c *cli) dev(ctx context.Context, pos []string, f flags) error {
	if len(pos) > 1 || c.plugins == "" {
		return fmt.Errorf("dev requires a plugin directory and a user config directory")
	}
	dir := c.cwd
	if len(pos) == 1 {
		dir = localPath(dir, pos[0])
	}
	m, err := readManifest(dir)
	if err != nil {
		return err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	// A running desktop can load this directory immediately. Do not leave
	// a second symlink beside an installed copy of the same plugin.
	payload, err := json.Marshal(ipc.DesktopParams{Dir: dir})
	if err != nil {
		return err
	}
	status, err := c.client.DevCall(ctx, ipc.DevRequest{Method: "dev_status", PluginID: m.Identifier, Params: payload})
	if err != nil {
		return err
	}
	var desktop struct {
		DevMode  bool  `json:"devMode"`
		Watching *bool `json:"watching"`
	}
	if len(status.Data) > 0 {
		if err := json.Unmarshal(status.Data, &desktop); err != nil {
			return err
		}
	}
	switch {
	case desktop.Watching != nil && *desktop.Watching:
		// Already loaded from this exact directory by Settings or a prior dev command.
	case desktop.DevMode && desktop.Watching != nil:
		if _, err := c.client.DevCall(ctx, ipc.DevRequest{Method: "plugin_load_dev", Params: payload}); err != nil {
			return err
		}
	case desktop.Watching != nil:
		return fmt.Errorf("load %s in Settings → Plugins → Load dev folder, or enable Developer Mode", dir)
	default:
		// Older hosts only discover pre-existing links on startup.
		dest := filepath.Join(c.plugins, filepath.Base(dir)+devSuffix)
		if !samePath(dest, dir) {
			if _, err = link(dir, c.plugins); err != nil {
				return err
			}
		}
	}
	baseline, err := snapshot(dir)
	if err != nil {
		return err
	}
	manifest := baseline["Info.json"]
	ctx, cancel := context.WithCancel(ctx)
	finished := make(chan error, 1)
	// Serialize frames and reload messages through this goroutine's writer.
	events := make(chan ipc.DevEvent, 64)
	go func() {
		streamErr := c.client.DevStream(ctx, ipc.DevRequest{Method: "logs", PluginID: m.Identifier, Follow: true}, func(ev ipc.DevEvent) error {
			select {
			case events <- ev:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		if offline(streamErr) {
			streamErr = ipc.ErrUnavailable
		}
		finished <- streamErr
	}()
	defer cancel()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case e := <-finished:
			return e
		case ev := <-events:
			if !ev.EOF && len(ev.Data) > 0 {
				if err = c.print(ev.Data); err != nil {
					return err
				}
			}
		case <-tick.C:
			next, e := snapshot(dir)
			if e != nil {
				return e
			}
			if maps.Equal(next, baseline) {
				continue
			}
			baseline = next
			if f["build"] != "" {
				e = build(ctx, dir, f["build"])
				baseline, err = snapshot(dir)
				if err != nil {
					return err
				}
				if e != nil {
					if err := c.print(map[string]any{"ok": false, "error": e.Error()}); err != nil {
						return err
					}
					continue
				}
			}
			mode := "soft"
			if baseline["Info.json"] != manifest {
				mode = "cold"
				report := check(dir, false)
				if !report.OK {
					if err := c.print(report); err != nil {
						return err
					}
					continue
				}
			}
			result, e := c.inspect(ctx, "reload", []string{m.Identifier}, flags{"mode": mode, "watchedDir": dir})
			if e != nil {
				if offline(e) {
					return e
				}
				if err := c.print(map[string]any{"ok": false, "error": e.Error()}); err != nil {
					return err
				}
				continue
			}
			manifest = baseline["Info.json"]
			if err = c.print(map[string]any{"mode": mode, "result": result}); err != nil {
				return err
			}
		}
	}
}
