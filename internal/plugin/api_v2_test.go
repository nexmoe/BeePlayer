package plugin

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A headless tool registry models a user resolving an approval card.
// It owns registrations but never evaluates JavaScript itself.
type toolRegistry struct {
	approved bool
	tools    map[string]HostCallback
}

func (h *toolRegistry) Agent(_ context.Context, r HostCall) (HostResult, error) {
	if r.Method != "agent.registerTool" {
		return HostResult{}, fs.ErrInvalid
	}
	name := r.Args[0].(map[string]any)["name"].(string)
	if h.tools[name] != nil {
		return HostResult{}, fs.ErrExist
	}
	h.tools[name] = r.Callbacks["0.execute"]
	return HostResult{Release: func() { delete(h.tools, name) }}, nil
}

func (h *toolRegistry) ApproveTool(ctx context.Context, id, name string, input any) error {
	if !h.approved || !strings.HasPrefix(name, "plugin__"+strings.ReplaceAll(id, ".", "_")+"__") {
		return fs.ErrPermission
	}
	return ctx.Err()
}

func TestPluginBoundaries(t *testing.T) {
	t.Run("user approval controls a write tool and closing the plugin unregisters it", func(t *testing.T) {
		// Given a tool without an explicit read-only declaration.
		h := &toolRegistry{tools: map[string]HostCallback{}}
		i, e := NewInstance(InstanceOptions{Root: t.TempDir(), Agent: h, Manifest: Manifest{Identifier: "test.tools", BeePlayerAPIVersion: 2, Permissions: []string{"agent-extend"}}})
		if e != nil {
			t.Fatal(e)
		}
		defer i.Close()
		mustEval(t, i, `globalThis.removeTool=beeplayer.agent.registerTool({
 name:"note",parameters:{type:"object"},description:"write note",
 async execute(input){globalThis.note=input.text;return {written:note}}
 });void 0`)
		fn := h.tools["plugin__test_tools__note"]
		if fn == nil {
			t.Fatal("tool was not registered under its plugin namespace")
		}
		data := map[string]any{"text": "Seen"}
		// When the first invocation is denied, then the script never writes the note.
		if _, e = fn(t.Context(), data); !errors.Is(e, fs.ErrPermission) || mustEval(t, i, "typeof note") != "undefined" {
			t.Fatal(e)
		}
		h.approved = true
		v, e := fn(t.Context(), data)
		if e != nil || v.(map[string]any)["written"] != "Seen" || data["traceId"] != nil {
			t.Fatal(e, v, data)
		}
		mustEval(t, i, "removeTool();removeTool()")
		if _, e = fn(t.Context(), data); !errors.Is(e, fs.ErrClosed) {
			t.Fatal("stale tool", e)
		}
		mustEval(t, i, `void beeplayer.agent.registerTool({name:"read",readOnly:true,execute(){return note}})`)
		h.approved = false
		if v, e = h.tools["plugin__test_tools__read"](t.Context(), nil); e != nil || v != "Seen" {
			t.Fatal(e, v)
		}
		if e = i.Close(); e != nil || len(h.tools) != 0 {
			t.Fatal(e, h.tools)
		}
	})
	t.Run("user can inspect app metadata and construct native UI trees without a browser", func(t *testing.T) {
		// Given a host version and the JS virtual module.
		i, e := NewInstance(InstanceOptions{Root: t.TempDir(), BeePlayerVersion: "0.4.1", Manifest: Manifest{BeePlayerAPIVersion: 2}})
		if e != nil {
			t.Fatal(e)
		}
		defer i.Close()
		// When constructing a keyed card, then both module shapes and metadata are stable.
		got := mustEval(t, i, `const kit=require("beeplayer/ui");
 const tree=kit.h("card",{key:"art"},kit.text("Track"),kit.button("Play",{onClick:"play"}));
 [tree.key, tree.children[0].props.text,tree.children[1].props.onClick,beeplayer.app.getPlatform(),beeplayer.app.getVersion(),beeplayer.core.getVersion().beeplayer].join("/")`)
		if got != "art/Track/play/"+runtime.GOOS+"/0.4.1/0.4.1" {
			t.Fatal(got)
		}
		if got = mustEval(t, i, `"row column grid card section heading text badge tag icon image markdown kv stat button iconButton toggle checkbox select segmented input textarea slider searchInput form posterCard wideCard episodeRow timePill progressBar list table banner empty divider spacer".split(" ").every(name=>kit[name]({}).type===name)`); got != true {
			t.Fatal(got)
		}
	})
	t.Run("user can restrict a shader to its bundle and extensions to declared IDs", func(t *testing.T) {
		// Given grants with a bounded asset scope.
		root := t.TempDir()
		if e := os.Mkdir(filepath.Join(root, "shaders"), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join(root, "shaders", "demo.glsl"), []byte("// fixture"), 0600); e != nil {
			t.Fatal(e)
		}
		i, e := NewInstance(InstanceOptions{Root: root, Manifest: Manifest{BeePlayerAPIVersion: 2, Permissions: []string{"mpv-shaders", "extman-call"}, RequiredExtensions: []RequiredExtension{{ID: "test.external"}}}})
		if e != nil {
			t.Fatal(e)
		}
		defer i.Close()
		// When using unknown extensions or escaped shader paths, then calls are rejected before host dispatch.
		for _, src := range []string{`beeplayer.mpv.shaders.register("@plugin/shaders/../demo.glsl")`, `beeplayer.extman.call("other.external")`} {
			if _, e = i.Eval(src); e == nil || !strings.Contains(e.Error(), ERR_PERMISSION_MISSING) {
				t.Fatal(e)
			}
		}
		for _, src := range []string{`beeplayer.mpv.shaders.register("@plugin/shaders/demo.glsl")`, `beeplayer.extman.call("test.external")`} {
			if _, e = i.Eval(src); e == nil || !strings.Contains(e.Error(), "host unavailable") {
				t.Fatal(e)
			}
		}
	})
	t.Run("user can block unauthorized HTTP redirects without recording URL tokens", func(t *testing.T) {
		// Given a permitted endpoint attempting to redirect outside the allowlist.
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://blocked.invalid/image?access_token=never-public", 302)
		}))
		defer s.Close()
		i, e := NewInstance(InstanceOptions{Root: t.TempDir(), Manifest: Manifest{Identifier: "test.network", BeePlayerAPIVersion: 2, Permissions: []string{"network-request"}, AllowedDomains: []string{"127.0.0.1"}}})
		if e != nil {
			t.Fatal(e)
		}
		defer i.Close()
		done := make(chan string, 1)
		off := i.SubscribeLogs(func(v LogEntry) { done <- v.Message })
		defer off()
		// When requesting the endpoint, then the promise rejects and audit records contain no credentials.
		mustEval(t, i, fmt.Sprintf(`void beeplayer.http.get(%q).catch(err=>console.warn(String(err)))`, s.URL))
		select {
		case v := <-done:
			if strings.Contains(v, "never-public") {
				t.Fatal(v)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("redirect did not fail")
		}
		diag := i.QueryDiag(DiagFilter{Code: ERR_DOMAIN_NOT_ALLOWED})
		if len(diag) != 1 || !strings.Contains(diag[0].Msg, "blocked.invalid") || strings.Contains(fmt.Sprint(diag), "never-public") {
			t.Fatal(diag)
		}
	})
}
