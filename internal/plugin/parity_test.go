package plugin

import (
	"encoding/xml"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInputPriority(t *testing.T) {
	t.Run("user intercepts input in descending priority order", func(t *testing.T) {
		// Given multiple listeners, including a wheel listener with a fractional priority.
		i, err := NewInstance(InstanceOptions{Root: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = i.Close() })
		_, err = i.Eval(`
			globalThis.trace = [];
			beeplayer.input.onWheel("*mouse", () => trace.push("low"), 100);
			beeplayer.input.onWheel("*mouse", delta => { trace.push(delta); return true; }, {priority: 200.5});
			beeplayer.input.onWheel(() => { trace.push("high"); return false; }, 201);
		`)
		if err != nil {
			t.Fatal(err)
		}
		// When the player dispatches a wheel event, then only the highest listeners run.
		handled, err := i.DispatchInput("wheel", "*mouse", 3)
		if err != nil || !handled {
			t.Fatalf("wheel handled = %v, error = %v", handled, err)
		}
		if got, err := i.Eval(`trace.join(",")`); err != nil || got != "high,3" {
			t.Fatalf("wheel trace = %v, error = %v", got, err)
		}
	})
}

func TestWebSocketInterface(t *testing.T) {
	for _, tc := range []struct {
		name, host               string
		permission, wantLoopback bool
	}{
		{"default interface", "", false, true},
		{"wildcard with permission", `, host:"0.0.0.0"`, true, false},
		{"wildcard without permission", `, host:"0.0.0.0"`, false, false},
		{"explicit IPv4 loopback", `, host:"127.0.0.1"`, true, true},
	} {
		t.Run("user starts a WebSocket server on the "+tc.name, func(t *testing.T) {
			// Given a plugin with the indicated permissions.
			opts := InstanceOptions{Root: t.TempDir()}
			if tc.permission {
				opts.Manifest.Permissions = []string{PermissionNetwork}
			}
			i, err := NewInstance(opts)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = i.Close() })
			// When it starts the server, then the requested binding is applied or denied.
			_, err = i.Eval(`beeplayer.ws.createServer({port:0` + tc.host + `}); beeplayer.ws.startServer();`)
			if !tc.permission && tc.host != "" {
				if err == nil {
					t.Fatal("ungranted explicit interface was accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			addr, err := i.WebSocketAddr()
			if err != nil {
				t.Fatal(err)
			}
			host, _, err := net.SplitHostPort(addr)
			if err != nil || net.ParseIP(host).IsLoopback() != tc.wantLoopback {
				t.Fatalf("binding = %q, error = %v", addr, err)
			}
		})
	}
}

func TestUpstreamPackageArchives(t *testing.T) {
	for _, tc := range []struct{ name, id string }{
		{"iina-plugin-ytdl-0.9.10.beeplugin", "io.iina.ytdl"},
		{"iina-plugin-opensub-0.9.6.beeplugin", "io.iina.opensub"},
	} {
		path := filepath.Join("/Applications/IINA.app/Contents/Resources/plugins", tc.name)
		t.Run("user installs "+tc.id, func(t *testing.T) {
			// Given an official release, when installed, then BeePlayer recognizes its manifest.
			assertUpstreamInstall(t, path, tc.id)
		})
	}
}

func assertUpstreamInstall(t *testing.T, path, id string) {
	t.Helper()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("official IINA release bundle unavailable")
	} else if err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(t.TempDir(), InstanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	p, err := m.InstallPackage(path)
	if err != nil || p.Manifest.Identifier != id {
		t.Fatalf("install %s: %v", id, err)
	}
}

func TestPluginSandboxFileWorkflow(t *testing.T) {
	t.Run("user manages a downloaded file within the plugin sandbox", func(t *testing.T) {
		// Given plugin assets and a writable private directory.
		root, data, tmp := t.TempDir(), t.TempDir(), t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "asset.txt"), []byte("bundled"), 0600); err != nil {
			t.Fatal(err)
		}
		i, err := NewInstance(InstanceOptions{Root: root, DataDir: data, TempDir: tmp,
			Manifest: Manifest{Permissions: []string{PermissionFileSystem}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = i.Close() })
		// When the plugin writes and edits a file, then binary reads and metadata
		// reflect the edit and packaged assets remain read only.
		cases := []struct {
			script string
			want   any
		}{
			{`beeplayer.file.read("@plugin/asset.txt")`, "bundled"},
			{`beeplayer.file.exists("@data/subtitle")`, false},
			{`beeplayer.file.write("@data/subtitle", "ABCDE"); beeplayer.file.list("@data/")[0].filename`, "subtitle"},
			{`beeplayer.utils.resolvePath("@data/subtitle").endsWith("/subtitle") || beeplayer.utils.resolvePath("@data/subtitle").endsWith("\\subtitle")`, true},
			{`(() => {const f=beeplayer.file.handle("@data/subtitle","write"); f.seekTo(1); f.write([88,89]); let n=f.offset(); f.close(); return n;})()`, int64(3)},
			{`(() => {const f=beeplayer.file.handle("@data/subtitle","read"); f.seekTo(1); let a=Array.from(f.read(2)); a.push(...f.readToEnd()); f.seekToEnd(); a.push(f.offset()); f.close(); return a.join(",");})()`, "88,89,68,69,5"},
			{`beeplayer.file.delete("@data/subtitle"); beeplayer.file.exists("@data/subtitle")`, false},
			{`(() => {try {beeplayer.file.write("@plugin/asset.txt","changed");} catch(e) {return e.message;}})()`, "write is limited to data and temporary files"},
			{`(() => {try {beeplayer.file.delete("@plugin/asset.txt");} catch(e) {return e.message;}})()`, "delete is limited to data and temporary files"},
		}
		for _, tc := range cases {
			got, err := i.Eval(tc.script)
			if err != nil || got != tc.want {
				t.Fatalf("%s = %v, %v; want %v", tc.script, got, err, tc.want)
			}
		}
	})
}

func TestXMLRPCTypedWorkflow(t *testing.T) {
	t.Run("user calls an XML-RPC service with typed arguments and sees faults", func(t *testing.T) {
		// Given a local HTTP endpoint that accepts the XML-RPC request format and
		// returns a result with scalar, nested and untyped values.
		const result = `<struct>
			<member><name>score</name><value><double>1.25</double></value></member>
			<member><name>count</name><value><i4>7</i4></value></member>
			<member><name>ok</name><value><boolean>1</boolean></value></member>
			<member><name>list</name><value><array><data><value>first</value><value><nil/></value><value><base64>YWJj</base64></value></data></array></value></member>
			<member><name>title</name><value><string>Example</string></value></member>
		</struct>`
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				XMLName xml.Name `xml:"methodCall"`
				Method  string   `xml:"methodName"`
				Params  []struct {
					Value struct {
						XML string `xml:",innerxml"`
					} `xml:"value"`
				} `xml:"params>param"`
			}
			if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "text/xml" || xml.NewDecoder(r.Body).Decode(&req) != nil {
				http.Error(w, "invalid XML-RPC request", http.StatusBadRequest)
				return
			}
			switch req.Method {
			case "Update":
				if len(req.Params) != 1 || !strings.Contains(req.Params[0].Value.XML, "<double>1.25</double>") ||
					!strings.Contains(req.Params[0].Value.XML, "<i8>7</i8>") ||
					!strings.Contains(req.Params[0].Value.XML, "<boolean>1</boolean>") ||
					!strings.Contains(req.Params[0].Value.XML, "<boolean>0</boolean>") ||
					!strings.Contains(req.Params[0].Value.XML, "<nil>") ||
					!strings.Contains(req.Params[0].Value.XML, "<string>Example</string>") {
					http.Error(w, "missing typed values", http.StatusBadRequest)
					return
				}
				fmt.Fprintf(w, `<methodResponse><params><param><value>%s</value></param></params></methodResponse>`, result)
			case "Denied":
				fmt.Fprint(w, `<methodResponse><fault><value><string>permission denied</string></value></fault></methodResponse>`)
			default:
				fmt.Fprint(w, `<unexpected/>`)
			}
		}))
		defer server.Close()
		i, err := NewInstance(InstanceOptions{Root: t.TempDir(), Manifest: Manifest{Permissions: []string{PermissionNetwork}, AllowedDomains: []string{"127.0.0.1"}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = i.Close() })
		// When JavaScript calls valid and invalid methods, then it sees the decoded
		// data and distinguishes protocol errors from application faults.
		_, err = i.Eval(fmt.Sprintf(`
			(async () => {
				const rpc = beeplayer.http.xmlrpc(%q);
				const result = await rpc.call("Update", [{data:[1.25, 7, true, false, null, "Example"]}]);
				const parts = [result.score,result.count,result.ok,result.list[0],result.list[1] === null,result.list[2],result.title];
				for (const method of ["Denied","Unknown"]) {
					try { await rpc.call(method, []); } catch(e) { parts.push(e.message); }
				}
				globalThis.response = parts.join("|");
			})().catch(e => {globalThis.response = e.message;});
		`, server.URL))
		if err != nil {
			t.Fatal(err)
		}
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			v, err := i.Eval(`globalThis.response`)
			if v != nil || err != nil {
				const want = "1.25|7|true|first|true|YWJj|Example|XML-RPC fault: permission denied|invalid XML-RPC response"
				if err != nil || v != want {
					t.Fatalf("XML-RPC response = %v, %v; want %s", v, err, want)
				}
				return
			}
			select {
			case <-timer.C:
				t.Fatal("XML-RPC response timed out")
			case <-tick.C:
			}
		}
	})
}
