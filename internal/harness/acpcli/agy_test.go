package acpcli

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
)

type agyRig struct {
	t       *testing.T
	root    string
	agy     *agySubagents
	parents map[string]string
	got     []string
}

func newAgyRig(t *testing.T) *agyRig {
	g := &agyRig{t: t, root: t.TempDir(), parents: map[string]string{}}
	g.agy = newAgySubagents(g.agent, func(id, parent string) { g.parents[id] = parent })
	g.agy.roots = func() []string { return []string{g.root} }
	t.Cleanup(func() { g.agy.EndTurn(false) })
	return g
}
func jobj(t *testing.T, s string) *jsjson.Object {
	t.Helper()
	o, err := jsjson.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return o.(*jsjson.Object)
}
func (g *agyRig) agent(n *jsjson.Object) {
	raw := plainJSON(n).(map[string]any)
	if g.agy.fold(raw) {
		return
	}
	u := WithReadableToolError(raw)["update"].(map[string]any)
	line := fmt.Sprintf("%s %s %s %s", u["sessionUpdate"], u["toolCallId"], u["title"], u["status"])
	if u["rawInput"] != nil {
		in, _ := json.Marshal(u["rawInput"])
		line += " " + string(in)
	}
	if u["rawOutput"] != nil {
		line += fmt.Sprintf(" > %v", u["rawOutput"])
	}
	if p := g.parents[str(u["toolCallId"])]; p != "" {
		line += " in " + p
	}
	g.got = append(g.got, line)
}

func TestAgyTranscriptToolMapping(t *testing.T) {
	name, args := AgyTool("view_file", jsjson.Obj("Path", `"/tmp/item"`, "StartLine", "7", "EndLine", "12"))
	if name != "Read" || args.GetString("file_path") != "/tmp/item" || getU(args, "limit") != float64(6) {
		t.Fatal(name, jsjson.MarshalString(args))
	}
	name, args = AgyTool("call_mcp_tool", jsjson.Obj("ServerName", "search", "ToolName", "lookup", "Arguments", `{"q":"movie"}`))
	if name != "mcp__search__lookup" || args.GetString("q") != "movie" {
		t.Fatal(name, jsjson.MarshalString(args))
	}
}
