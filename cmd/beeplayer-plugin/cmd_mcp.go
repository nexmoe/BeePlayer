package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/ipc"
	"github.com/nexmoe/BeePlayer/internal/plugin/docsgen"
)

type object = map[string]any
type rpcRequest struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type tool struct {
	name, description, required, optional string
}

var tools = []tool{
	{"plugin_check", "Validate a plugin bundle and audit static API use.", "", "dir iinaCompat"},
	{"plugin_test", "Run headless JavaScript tests in a plugin directory.", "", "dir filter"},
	{"plugin_reload", "Reload a linked development plugin.", "pluginId", "mode"},
	{"plugin_logs", "Read filtered diagnostic records.", "pluginId", "level source traceId since"},
	{"plugin_slots", "Inspect active slots and conflicts.", "", "window pluginId"},
	{"plugin_ui_inspect", "Read a surface tree and state.", "pluginId surfaceId", "tree state"},
	{"plugin_dispatch", "Dispatch a surface action.", "pluginId surfaceId action", "payload"},
	{"plugin_eval", "Evaluate JavaScript in a linked plugin.", "pluginId expr", "instance"},
	{"plugin_navigate_and_capture", "Open a target and return a PNG of its window.", "target window", "pluginId"},
}
var resources = map[string]string{"slots": "slots-catalog.md", "sdui": "sdui-components.md", "api": "apis-v2.md", "errors": "error-codes.md"}

const docsURI = "beeplayer://docs/"

func (t tool) properties() object {
	props := object{}
	for k := range strings.FieldsSeq(t.required + " " + t.optional) {
		typ := "string"
		switch k {
		case "iinaCompat", "tree", "state":
			typ = "boolean"
		case "payload":
			typ = "object"
		}
		props[k] = object{"type": typ}
	}
	return props
}

func (t tool) validate(args object) error {
	props := t.properties()
	for k := range strings.FieldsSeq(t.required) {
		if args[k] == nil || args[k] == "" {
			return fmt.Errorf("missing %s", k)
		}
	}
	for k, v := range args {
		p, ok := props[k].(object)
		if !ok {
			return fmt.Errorf("unknown parameter %s", k)
		}
		switch p["type"] {
		case "string":
			_, ok = v.(string)
		case "boolean":
			_, ok = v.(bool)
		case "object":
			_, ok = v.(object)
		}
		if !ok {
			return fmt.Errorf("invalid %s, expected %s", k, p["type"])
		}
	}
	return nil
}

func (c *cli) serve(ctx context.Context, in io.Reader) error {
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 65536), 4<<20)
	enc := json.NewEncoder(c.out)
	for scan.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := scan.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var req rpcRequest
		var result any
		var code int
		var msg string
		if !json.Valid(line) {
			code, msg = -32700, "Parse error"
		} else if json.Unmarshal(line, &req) != nil || req.Version != "2.0" || req.Method == "" {
			code, msg = -32600, "Invalid Request"
		} else if req.ID == nil {
			continue
		} else {
			result, code, msg = c.rpc(ctx, req)
		}
		response := object{"jsonrpc": "2.0", "id": req.ID}
		if code != 0 {
			response["error"] = object{"code": code, "message": msg}
		} else {
			response["result"] = result
		}
		if err := enc.Encode(response); err != nil {
			return err
		}
	}
	return scan.Err()
}

func (c *cli) rpc(ctx context.Context, r rpcRequest) (any, int, string) {
	var params struct {
		Name      string `json:"name"`
		URI       string `json:"uri"`
		Arguments object `json:"arguments"`
		Protocol  string `json:"protocolVersion"`
	}
	if len(r.Params) > 0 && json.Unmarshal(r.Params, &params) != nil {
		return nil, -32602, "Invalid params"
	}
	switch r.Method {
	case "initialize":
		version := params.Protocol
		if !slices.Contains([]string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25"}, version) {
			version = "2025-06-18"
		}
		return object{"protocolVersion": version, "serverInfo": object{"name": "beeplayer-plugin", "version": "0.4.0"}, "capabilities": object{"tools": object{}, "resources": object{}}}, 0, ""
	case "ping":
		return object{}, 0, ""
	case "tools/list":
		var rows []object
		for _, t := range tools {
			schema := object{"type": "object", "properties": t.properties(), "additionalProperties": false}
			if t.required != "" {
				schema["required"] = strings.Fields(t.required)
			}
			rows = append(rows, object{"name": t.name, "description": t.description, "inputSchema": schema})
		}
		return object{"tools": rows}, 0, ""
	case "tools/call":
		for _, t := range tools {
			if params.Name != t.name {
				continue
			}
			if e := t.validate(params.Arguments); e != nil {
				return nil, -32602, e.Error()
			}
			data, failed, err := c.callTool(ctx, t.name, params.Arguments)
			if err != nil {
				var de *ipc.DevError
				if errors.As(err, &de) {
					data = de.Response
				} else {
					data = object{"error": err.Error()}
				}
				failed = true
			}
			if img, ok := data.([]byte); ok {
				return object{"content": []object{{"type": "image", "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(img)}}}, 0, ""
			}
			b, e := json.Marshal(data)
			if e != nil {
				return nil, -32603, e.Error()
			}
			var structured object
			if json.Unmarshal(b, &structured) != nil || structured == nil {
				structured = object{"result": data}
			}
			return object{"isError": failed, "content": []object{{"type": "text", "text": string(b)}}, "structuredContent": structured}, 0, ""
		}
		return nil, -32602, "Unknown tool"
	case "resources/list":
		var rows []object
		for _, n := range slices.Sorted(maps.Keys(resources)) {
			rows = append(rows, object{"uri": docsURI + n, "name": n, "mimeType": "text/markdown"})
		}
		return object{"resources": rows}, 0, ""
	case "resources/read":
		n, ok := strings.CutPrefix(params.URI, docsURI)
		if !ok || resources[n] == "" {
			return nil, -32002, "Unknown resource"
		}
		text := docsgen.GenerateSkillReferences()[resources[n]]
		return object{"contents": []object{{"uri": params.URI, "mimeType": "text/markdown", "text": text}}}, 0, ""
	}
	return nil, -32601, "Method not found"
}

func (c *cli) callTool(ctx context.Context, name string, args object) (any, bool, error) {
	f := flags{}
	for key, v := range args {
		f[key] = fmt.Sprint(v)
	}
	dir := localPath(c.cwd, f.get("dir", "."))
	cmd := strings.TrimPrefix(name, "plugin_")
	id := f["pluginId"]
	var pos []string
	switch cmd {
	case "check":
		r := check(dir, f.has("iinaCompat"))
		return r, !r.OK, nil
	case "test":
		r, code, e := runTests(dir, nil, f["filter"])
		return r, code != 0, e
	case "reload", "logs":
		pos = []string{id}
		f["trace"] = f["traceId"]
	case "slots":
		f["plugin"] = id
	case "ui_inspect":
		cmd = "ui"
		pos = []string{id, f["surfaceId"]}
		f["tree"] = f.get("tree", "true")
		f["state"] = f.get("state", "true")
	case "dispatch":
		pos = []string{id, f["surfaceId"]}
		if raw, ok := args["payload"]; ok {
			b, e := json.Marshal(raw)
			if e != nil {
				return nil, true, e
			}
			f["payload"] = string(b)
		}
	case "eval":
		pos = []string{id, f["expr"]}
	case "navigate_and_capture":
		f["plugin"] = id
		if _, e := c.inspect(ctx, "open", []string{f["target"]}, f); e != nil {
			return nil, true, e
		}
		temp, e := os.MkdirTemp("", "beeplayer-capture-*")
		if e != nil {
			return nil, true, e
		}
		defer os.RemoveAll(temp)
		out := filepath.Join(temp, "capture.png")
		f["out"] = out
		if _, e = c.inspect(ctx, "screenshot", nil, f); e != nil {
			return nil, true, e
		}
		st, e := os.Lstat(out)
		if e != nil {
			return nil, true, e
		}
		if !st.Mode().IsRegular() || st.Size() > 32<<20 {
			return nil, true, errors.New("invalid capture file")
		}
		b, e := os.ReadFile(out)
		if e != nil {
			return nil, true, e
		}
		if !bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) {
			return nil, true, errors.New("capture is not PNG")
		}
		return b, false, nil
	}
	value, e := c.inspect(ctx, cmd, pos, f)
	return value, e != nil, e
}
