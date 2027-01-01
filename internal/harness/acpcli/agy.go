// Adapted from Alma server-go/internal/{herdrtranscript/parse_agy,acpsession/agysubagents}.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package acpcli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
)

// Scope transcript discovery to the configured local CLI home.
func agyDataDirs(home string) []string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	root := os.Getenv("ANTIGRAVITY_GEMINI_DIR")
	if root == "" {
		root = filepath.Join(home, ".gemini")
	}
	var dirs []string
	for _, p := range []string{os.Getenv("ANTIGRAVITY_APP_DATA_DIR"), os.Getenv("JETSKI_APP_DATA_DIR"), filepath.Join(root, "antigravity-cli")} {
		if filepath.IsAbs(p) {
			dirs = append(dirs, p)
		}
	}
	return dirs
}
func findAgyTranscript(id string, roots []string) string {
	if len(id) != 36 || !agyUUIDPrefix.MatchString(id+":1") {
		return ""
	}
	for _, root := range roots {
		file := filepath.Join(root, "brain", strings.ToLower(id), ".system_generated", "logs", "transcript.jsonl")
		if _, err := os.Stat(file); err == nil {
			return file
		}
	}
	return ""
}

// Decode only the tool timeline. Each GENERIC entry settles the oldest
// unanswered call. A rewound step index supersedes its earlier suffix.
func (a *agySubagents) read(t *agyTask) {
	st, err := os.Stat(t.file)
	if err != nil || st.Size() == t.size {
		return
	}
	b, err := os.ReadFile(t.file)
	if err != nil {
		return
	}
	t.size = int64(len(b))
	b = b[:bytes.LastIndexByte(b, '\n')+1]
	type entry struct {
		Index                        *int `json:"step_index"`
		Type, Status, Content, Error string
		Calls                        []struct {
			Name string
			Args map[string]any
		} `json:"tool_calls"`
	}
	var steps []entry
	for line := range bytes.SplitSeq(b, []byte{'\n'}) {
		var e entry
		if json.Unmarshal(line, &e) != nil || e.Index == nil {
			continue
		}
		for len(steps) > 0 && *steps[len(steps)-1].Index >= *e.Index {
			steps = steps[:len(steps)-1]
		}
		steps = append(steps, e)
	}
	var waiting []string
	names := map[string]string{}
	for _, e := range steps {
		switch e.Type {
		case "PLANNER_RESPONSE":
			for k, call := range e.Calls {
				id := fmt.Sprintf("%s/%d:%d", t.id, *e.Index, k)
				name, args := AgyTool(call.Name, jsValue(call.Args))
				if name == "SendMessage" {
					if strings.EqualFold(args.GetString("to"), a.session) {
						t.report = args.GetString("message")
					}
					waiting = append(waiting, "")
					continue
				}
				waiting = append(waiting, id)
				names[id] = name
				if _, seen := t.sent[id]; seen {
					continue
				}
				a.nest(id, t.id)
				a.send(jsjson.Obj("sessionUpdate", "tool_call", "toolCallId", id, "title", name, "status", "in_progress", "rawInput", args))
				t.sent[id] = false
			}
		case "GENERIC":
			if len(waiting) == 0 {
				continue
			}
			id := waiting[0]
			waiting = waiting[1:]
			if id == "" || t.sent[id] {
				continue
			}
			status, out := "completed", e.Content
			if e.Error != "" || e.Status == "ERROR" || e.Status == "FAILED" {
				status = "failed"
				if out == "" {
					out = e.Error
				}
			}
			if strings.HasPrefix(out, "Created At:") {
				if _, body, ok := strings.Cut(out, "\n"); ok {
					out = body
					if strings.HasPrefix(out, "Completed At:") {
						_, out, _ = strings.Cut(out, "\n")
					}
				}
			}
			a.send(jsjson.Obj("sessionUpdate", "tool_call_update", "toolCallId", id, "title", names[id], "status", status, "rawOutput", strings.TrimSpace(out)))
			t.sent[id] = true
		}
	}
	if t.report != "" && agyStopped(b) {
		a.close(t, "completed", t.report, nil)
	}
}

func parseJSONString(s string) (any, bool) {
	value, err := jsjson.Decode([]byte(s))
	return value, err == nil
}
