package plugincmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

var counts = map[string]int{"host": 0, "ps": 0, "logs": 1, "slots": 0, "ui": 2, "eval": 2, "dispatch": 2, "open": 1, "screenshot": 0, "reload": 1}

func isInspect(cmd string) bool { _, ok := counts[cmd]; return ok }

func (c *cli) request(cmd string, pos []string, f flags) (ipc.DevRequest, error) {
	r := ipc.DevRequest{Method: cmd, PluginID: f["plugin"]}
	if n, ok := counts[cmd]; !ok || len(pos) != n {
		return r, fmt.Errorf("%s expects %d arguments", cmd, n)
	}
	if len(pos) > 0 && cmd != "open" {
		r.PluginID = pos[0]
		if !localComponent(r.PluginID) {
			return r, errors.New("invalid plugin identifier")
		}
	}
	var p any
	switch cmd {
	case "host":
		r.Method = "dev_status"
	case "logs":
		limit, err := strconv.Atoi(f.get("limit", "0"))
		if err != nil || limit < 0 || limit > 100 {
			return r, errors.New("invalid log limit (maximum 100)")
		}
		p = ipc.DevLogsParams{Instance: f["instance"], Limit: limit, Level: f["level"], Source: f["source"], TraceID: f["trace"], Since: f["since"]}
		r.Follow = f.has("follow")
		if r.Follow && limit > 0 {
			return r, errors.New("use --limit for a snapshot or --follow for a live stream")
		}
		if _, err := since(f["since"]); err != nil {
			return r, err
		}
		if !slices.Contains(levels, f["level"]) {
			return r, errors.New("invalid log level")
		}
	case "slots":
		p = ipc.DevSlotsParams{Window: f["window"]}
	case "ui":
		r.Method = "ui_inspect"
		p = ipc.DevUIInspectParams{SurfaceID: pos[1], Tree: f.has("tree"), State: f.has("state")}
	case "eval":
		p = ipc.DevEvalParams{Expr: pos[1], Instance: f.get("instance", "global")}
	case "dispatch":
		if f["action"] == "" {
			return r, errors.New("dispatch requires --action")
		}
		p = ipc.DevDispatchParams{SurfaceID: pos[1], Action: f["action"], Payload: json.RawMessage(f.get("payload", "{}"))}
	case "open":
		p = ipc.DevOpenParams{Target: pos[0]}
		if id, ok := strings.CutPrefix(pos[0], "devtool:"); ok && r.PluginID == "" {
			r.PluginID = id
		}
	case "screenshot":
		if f["out"] == "" || f["window"] == "" {
			return r, errors.New("screenshot requires --window and --out")
		}
		p = ipc.DevScreenshotParams{Window: f["window"], Out: localPath(c.cwd, f["out"])}
	case "reload":
		if !slices.Contains([]string{"", "soft", "cold"}, f["mode"]) {
			return r, errors.New("reload mode must be soft or cold")
		}
		p = ipc.DevReloadParams{Mode: f["mode"], WatchedDir: f["watchedDir"]}
	}
	if p != nil {
		data, err := json.Marshal(p)
		if err != nil {
			return r, err
		}
		r.Params = data
	}
	return r, nil
}

func (c *cli) inspect(ctx context.Context, cmd string, pos []string, f flags) (any, error) {
	req, err := c.request(cmd, pos, f)
	if err != nil {
		return nil, err
	}
	if req.Follow {
		err = c.stream(ctx, req)
		if cmd == "logs" && offline(err) {
			return c.diskLogs(ctx, req.PluginID, f)
		}
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req.MCP = c.mcp
	resp, err := c.client.DevCall(ctx, req)
	if err != nil {
		if cmd == "logs" && !req.MCP && offline(err) {
			return c.diskLogs(ctx, req.PluginID, f)
		}
		return nil, err
	}
	if cmd == "host" {
		var payload struct {
			Profile *plugin.HostProfile `json:"hostProfile"`
		}
		if err := json.Unmarshal(resp.Data, &payload); err != nil {
			return nil, err
		}
		if payload.Profile == nil {
			return nil, errors.New("running BeePlayer does not support host profile export")
		}
		return payload.Profile, nil
	}
	if len(resp.Data) == 0 {
		return resp, nil
	}
	return resp.Data, nil
}

func offline(err error) bool {
	var de *ipc.DevError
	return errors.Is(err, ipc.ErrUnavailable) || errors.Is(err, os.ErrNotExist) || errors.As(err, &de) && de.Response.Code == "ERR_DEV_UNAVAILABLE"
}

func (c *cli) stream(ctx context.Context, req ipc.DevRequest) error {
	return c.client.DevStream(ctx, req, func(ev ipc.DevEvent) error {
		if ev.EOF {
			return nil
		}
		if len(ev.Data) > 0 {
			return c.print(ev.Data)
		}
		return c.print(ev)
	})
}

var levels = []string{"", "trace", "debug", "info", "warn", "error"}

func since(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}
	if d, e := time.ParseDuration(raw); e == nil && d >= 0 {
		return time.Now().Add(-d), nil
	}
	return time.Parse(time.RFC3339Nano, raw)
}

func (c *cli) diskLogs(ctx context.Context, id string, f flags) (any, error) {
	if c.plugins == "" || !localComponent(id) {
		return nil, ipc.ErrUnavailable
	}
	file := filepath.Join(filepath.Dir(c.plugins), "logs", "plugins", id+".jsonl")
	cutoff, e := since(f["since"])
	if e != nil {
		return nil, e
	}
	rows := []json.RawMessage{}
	var last os.FileInfo
	var offset int64
	for {
		st, err := os.Lstat(file)
		if errors.Is(err, os.ErrNotExist) {
			return nil, ipc.ErrUnavailable
		}
		if err != nil {
			return nil, err
		}
		if !st.Mode().IsRegular() {
			return nil, fmt.Errorf("expected regular log file")
		}
		if last == nil || !os.SameFile(st, last) || st.Size() < offset {
			offset = 0
		}
		last = st
		in, e := os.Open(file)
		if e != nil {
			return nil, e
		}
		_, e = in.Seek(offset, 0)
		if e != nil {
			in.Close()
			return nil, e
		}
		reader := bufio.NewReader(in)
		for {
			line, err := reader.ReadBytes('\n')
			if err != nil && err != io.EOF {
				in.Close()
				return nil, err
			}
			if len(line) == 0 || err != nil && f.has("follow") {
				break
			}
			offset += int64(len(line))
			var r plugin.DiagRecord
			if json.Unmarshal(line, &r) != nil || r.PluginID != "" && r.PluginID != id || r.TS.Before(cutoff) || f["instance"] != "" && r.Instance != f["instance"] || f["trace"] != "" && r.TraceID != f["trace"] || f["source"] != "" && r.Source != f["source"] || slices.Index(levels, r.Level) < slices.Index(levels, f["level"]) {
				continue
			}
			if f.has("follow") {
				if e = c.print(json.RawMessage(line)); e != nil {
					in.Close()
					return nil, e
				}
			} else {
				rows = append(rows, line)
			}
		}
		in.Close()
		if !f.has("follow") {
			if n, _ := strconv.Atoi(f["limit"]); n > 0 && n < len(rows) {
				rows = rows[len(rows)-n:]
			}
			return rows, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
