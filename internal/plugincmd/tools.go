package plugincmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/profile"
)

const extraUsage = `
  new <name> --template=v2-basic|v2-welcome-page|v2-osc-stage|v2-skin|v2-scraper-source
  pack <dir> -o <file.beeplugin>
  release-info <file.beeplugin> --url=https://... [--channel=stable]
  types [dir] | check [dir] [--target=host.json] | host [--json] | test [dir] [files...] [--filter=name]
  dev [dir] [--build=command] | ps | reload <id> [--mode=soft|cold]
  logs <id> [--follow] [--level=warn] [--source=name] [--trace=id] [--since=5m] [--instance=global] [--limit=30]
  eval <id> <expr> [--instance=global] | slots [--window=id] [--plugin=id]
  ui <id> <surface> [--tree] [--state] | dispatch <id> <surface> --action=name [--payload={}]
  open <target> | screenshot --window=id --out=file.png
  docs export [--format=all|ts|schema|skill-ref] [--out=dir] [--check]
  skill install|status|update [--target=agents|claude|codex|all]
  mcp [--endpoint=path]
`

var commandFlags = map[string]string{
	"types":        "",
	"check":        "target",
	"host":         "",
	"release-info": "url channel",
	"test":         "filter",
	"dev":          "build",
	"ps":           "",
	"reload":       "mode",
	"logs":         "level source trace since follow instance limit",
	"eval":         "instance",
	"slots":        "window plugin",
	"ui":           "tree state",
	"dispatch":     "action payload",
	"open":         "plugin",
	"screenshot":   "window out plugin",
	"docs":         "format out check",
	"skill":        "target",
	"mcp":          "endpoint",
}

func isTool(s string) bool { _, ok := commandFlags[s]; return ok }

type cli struct {
	cwd, plugins string
	client       ipc.Client
	out          io.Writer
	json         bool
	mcp          bool
	mcpVersion   string
	scopedTool   *scopedMCPTool
}

type scopedMCPTool struct {
	name       string
	required   []string
	properties object
	call       func(context.Context, json.RawMessage) (any, error)
}

type flags map[string]string

func (f flags) has(k string) bool { return f[k] == "true" }

func (f flags) get(k, def string) string {
	if v, ok := f[k]; ok {
		return v
	}
	return def
}

func parseArgs(cmd string, args []string) ([]string, flags, error) {
	var pos []string
	f := flags{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "--") {
			pos = append(pos, arg)
			continue
		}
		k, v, set := strings.Cut(arg[2:], "=")
		if k != "json" && !slices.Contains(strings.Fields(commandFlags[cmd]), k) {
			return nil, nil, fmt.Errorf("unknown %s option --%s", cmd, k)
		}
		if slices.Contains([]string{"json", "tree", "state", "check", "follow"}, k) {
			if !set {
				v = "true"
			} else if v != "true" && v != "false" {
				return nil, nil, fmt.Errorf("invalid --%s", k)
			}
		} else if !set {
			i++
			if i == len(args) {
				return nil, nil, fmt.Errorf("missing --%s value", k)
			}
			v = args[i]
		}
		f[k] = v
	}
	return pos, f, nil
}

func runTool(args []string, cwd, plugins string, out, stderr io.Writer) int {
	cmd := args[0]
	if cmd == "mcp" {
		return runMCPStdio(context.Background(), args[1:], cwd, Version, os.Stdin, out, stderr)
	}
	pos, f, err := parseArgs(cmd, args[1:])
	if err != nil {
		if slices.Contains(args, "--json") {
			_ = json.NewEncoder(out).Encode(object{"ok": false,
				"error": err.Error()})
		} else {
			fmt.Fprintln(stderr, err)
		}
		return 64
	}
	if plugins == "" {
		base, e := profile.DataDir()
		if e == nil {
			plugins = filepath.Join(base, "plugins")
		}
	}
	c := &cli{cwd: cwd, plugins: plugins, out: out, json: f.has("json")}
	ctx := context.Background()
	if cmd == "dev" || f.has("follow") {
		var cancel context.CancelFunc
		ctx, cancel = signal.NotifyContext(ctx, os.Interrupt)
		defer cancel()
	}
	var value any
	code := 0
	switch cmd {
	case "release-info":
		value, err = c.releaseInfo(pos, f)
	case "docs", "types":
		value, err = c.docs(cmd, pos, f)
	case "check", "test":
		dir := cwd
		if len(pos) > 0 && (cmd == "check" || !strings.HasSuffix(pos[0], ".js")) {
			dir = localPath(cwd, pos[0])
			pos = pos[1:]
		}
		if cmd == "check" {
			if len(pos) > 0 {
				err = errors.New("check accepts one directory")
				break
			}
			result := c.checkTarget(dir, f["target"])
			value = result
			if !result.OK {
				code = 2
			}
		} else {
			value, code, err = runTests(dir, pos, f["filter"])
		}
	case "skill":
		value, err = skillsCommand(pos, f)
	case "dev":
		err = c.dev(ctx, pos, f)
	default:
		value, err = c.inspect(ctx, cmd, pos, f)
	}
	if errors.Is(err, context.Canceled) {
		return 0
	}
	if err != nil {
		code = 1
		var de *ipc.DevError
		if errors.Is(err, ipc.ErrUnavailable) || errors.Is(err, os.ErrNotExist) && isInspect(cmd) {
			code = 3
		}
		if errors.As(err, &de) && de.Response.Code == "ERR_DEV_UNAVAILABLE" {
			code = 3
		}
		if c.json {
			value = map[string]any{"ok": false,
				"error": err.Error()}
			if de != nil {
				value = de.Response
			}
		} else {
			fmt.Fprintln(stderr, cmd+":", err)
			return code
		}
	}
	if value != nil {
		if err = c.print(value); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	return code
}

func (c *cli) print(value any) error {
	if !c.json {
		if human, ok := value.(fmt.Stringer); ok {
			_, err := fmt.Fprintln(c.out, human.String())
			return err
		}
	}
	enc := json.NewEncoder(c.out)
	if !c.json {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(value)
}
