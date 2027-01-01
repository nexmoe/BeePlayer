package plugin

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moejs"
)

func TestRealPluginRequire(t *testing.T) {
	t.Run("user loads a helper once and cannot escape the plugin", func(t *testing.T) {
		// Given a plugin with a CommonJS helper and an outside file.
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "helper.js"), []byte(`globalThis.calls=(globalThis.calls||0)+1; module.exports={answer:42}`), 0600); err != nil {
			t.Fatal(err)
		}
		i, err := NewInstance(InstanceOptions{Root: root})
		if err != nil {
			t.Fatal(err)
		}
		defer i.Close()
		// When its script requires the helper twice and tries traversal.
		got, err := i.Eval(`const a=require('./helper.js'); const b=require('./helper.js'); let blocked=false; try { require('../outside.js') } catch(e) {blocked=true} ; JSON.stringify([a.answer,b.answer,calls,blocked])`)
		// Then the helper runs once and the escape fails.
		if err != nil {
			t.Fatal(err)
		}
		if got != `[42,42,1,true]` {
			t.Fatalf("unexpected result %#v", got)
		}
	})
}

func TestRealPluginAsyncHTTP(t *testing.T) {
	t.Run("user plugin awaits an authorized HTTP response after a timer", func(t *testing.T) {
		// Given a real local server and a plugin with permission for its host.
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"message":"hello"}`)) }))
		defer server.Close()
		i, err := NewInstance(InstanceOptions{Root: t.TempDir(), Manifest: Manifest{Permissions: []string{PermissionNetwork}, AllowedDomains: []string{"127.0.0.1"}}})
		if err != nil {
			t.Fatal(err)
		}
		defer i.Close()
		// When JavaScript awaits the response after setTimeout.
		script := fmt.Sprintf(`globalThis.result='pending'; setTimeout(async()=>{try { const r=await beeplayer.http.get(%q); result=r.data.message } catch(e) {result=String(e)}},0)`, server.URL)
		if _, err = i.Eval(script); err != nil {
			t.Fatal(err)
		}
		// Then the response is visible from the same runtime.
		deadline := time.After(5 * time.Second)
		for {
			v, err := i.Eval(`result`)
			if err != nil {
				t.Fatal(err)
			}
			if v == "hello" {
				break
			}
			select {
			case <-deadline:
				t.Fatalf("unexpected result %v", v)
			default:
				runtime.Gosched()
			}
		}
	})
}

func TestRealPluginMessages(t *testing.T) {
	t.Run("user plugin exchanges messages between global and player", func(t *testing.T) {
		// Given global and player runtimes joined to one plugin hub.
		hub := &MessageHub{}
		root := t.TempDir()
		global, err := NewInstance(InstanceOptions{Root: root, Hub: hub})
		if err != nil {
			t.Fatal(err)
		}
		defer global.Close()
		player, err := NewInstance(InstanceOptions{Root: root, Hub: hub, Label: "p1"})
		if err != nil {
			t.Fatal(err)
		}
		defer player.Close()
		if _, err = global.Eval(`globalThis.reply=''; beeplayer.global.onMessage('reply',(data,source)=>reply=source+':'+data);`); err != nil {
			t.Fatal(err)
		}
		if _, err = player.Eval(`beeplayer.global.onMessage('hello',data=>beeplayer.global.postMessage('reply',data+'!'))`); err != nil {
			t.Fatal(err)
		}
		// When the global runtime addresses the player.
		if _, err = global.Eval(`beeplayer.global.postMessage('p1','hello','hi')`); err != nil {
			t.Fatal(err)
		}
		// Then the player responds with its label and copied message data.
		deadline := time.After(5 * time.Second)
		for {
			v, e := global.Eval(`reply`)
			if e != nil {
				t.Fatal(e)
			}
			if v == "p1:hi!" {
				break
			}
			select {
			case <-deadline:
				t.Fatalf("reply %v", v)
			default:
				runtime.Gosched()
			}
		}
	})
}

func TestRealPluginPermissionsAndClose(t *testing.T) {
	t.Run("user plugin cannot request an unapproved host", func(t *testing.T) {
		// Given a plugin without network permission.
		i, err := NewInstance(InstanceOptions{Root: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		defer i.Close()
		// When it requests a URL, then the API rejects the operation.
		v, err := i.Eval(`try { beeplayer.http.get('https://example.com'); 'allowed' } catch(e) { 'denied' }`)
		if err != nil || v != "denied" {
			t.Fatalf("permission result %v %v", v, err)
		}
	})
	t.Run("user can close an instance executing an endless script", func(t *testing.T) {
		// Given a runtime running JavaScript without a natural end.
		i, err := NewInstance(InstanceOptions{Root: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		started := make(chan struct{})
		done := make(chan struct{})
		if !i.loop.RunOnLoop(func(rt *moejs.Runtime) {
			close(started)
			s, e := moejs.CompileScript("loop.js", "while(true) {}")
			if e == nil {
				_, _ = rt.RunScript(s)
			}
			close(done)
		}) {
			t.Fatal("loop did not start")
		}
		<-started
		// When the instance closes, then execution is interrupted and returns.
		if err = i.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("script did not stop")
		}
	})
}

func TestPreferencesPersistence(t *testing.T) {
	t.Run("user plugin saves preferences for the next instance", func(t *testing.T) {
		// Given a plugin with default preferences and a persistent preferences file.
		root := t.TempDir()
		prefs := filepath.Join(t.TempDir(), "prefs.json")
		opts := InstanceOptions{Root: root, PreferencesPath: prefs, Manifest: Manifest{PreferenceDefaults: map[string]any{"theme": "dark"}}}
		first, err := NewInstance(opts)
		if err != nil {
			t.Fatal(err)
		}
		// When the plugin changes a preference and synchronizes it.
		v, err := first.Eval(`beeplayer.preferences.set('volume', 72); beeplayer.preferences.sync(); beeplayer.preferences.get('theme')`)
		if err != nil || v != "dark" {
			t.Fatalf("default %v %v", v, err)
		}
		if err = first.Close(); err != nil {
			t.Fatal(err)
		}
		// Then a fresh instance can read the saved preference and default.
		second, err := NewInstance(opts)
		if err != nil {
			t.Fatal(err)
		}
		defer second.Close()
		v, err = second.Eval(`JSON.stringify([beeplayer.preferences.get('volume'), beeplayer.preferences.get('theme')])`)
		if err != nil || v != `[72,"dark"]` {
			t.Fatalf("preferences %v %v", v, err)
		}
	})
}

func TestFileAPI(t *testing.T) {
	t.Run("user plugin reads and writes data without leaving its sandbox", func(t *testing.T) {
		// Given a plugin with file access to separate data, temporary and plugin roots.
		data := t.TempDir()
		opts := InstanceOptions{Root: t.TempDir(), DataDir: data, TempDir: t.TempDir(), Manifest: Manifest{Permissions: []string{PermissionFileSystem}}}
		i, err := NewInstance(opts)
		if err != nil {
			t.Fatal(err)
		}
		defer i.Close()
		// When it writes a file, opens it for reading and attempts traversal.
		v, err := i.Eval(`beeplayer.file.write('@data/a','hello'); const f=beeplayer.file.handle('@data/a','read'); const bytes=f.readToEnd(); f.close(); let blocked=false; try { beeplayer.file.read('@data/../secret') } catch(e) { blocked=true }; JSON.stringify([beeplayer.file.read('@data/a'),Array.from(bytes),blocked])`)
		// Then it reads the file and cannot access a parent directory.
		if err != nil || v != `["hello",[104,101,108,108,111],true]` {
			t.Fatalf("file access %v %v", v, err)
		}
	})
}

func TestOverlayPermission(t *testing.T) {
	t.Run("user plugin cannot show an overlay without permission", func(t *testing.T) {
		// Given a plugin without video overlay permission.
		i, err := NewInstance(InstanceOptions{Root: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		defer i.Close()
		// When it invokes overlay, then the call is rejected.
		v, err := i.Eval(`try {beeplayer.overlay.show(); 'allowed'} catch(e) {String(e).includes('video-overlay') ? 'denied' : 'wrong error'}`)
		if err != nil || v != "denied" {
			t.Fatalf("overlay %v %v", v, err)
		}
	})
}

func TestESMContainment(t *testing.T) {
	t.Run("user plugin imports its own module but cannot import an outside file", func(t *testing.T) {
		// Given one ES module inside the plugin and one outside it.
		parent := t.TempDir()
		root := filepath.Join(parent, "plugin")
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "ok.js"), []byte(`export const value=42`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(parent, "outside.js"), []byte(`export const value=1`), 0600); err != nil {
			t.Fatal(err)
		}
		i, err := NewInstance(InstanceOptions{Root: root})
		if err != nil {
			t.Fatal(err)
		}
		defer i.Close()
		// When the script imports both modules, then only the contained one resolves.
		_, err = i.Eval(`globalThis.esm='pending'; (async()=>{const m=await import('./ok.js'); try {await import('../outside.js');esm='escaped'} catch(e) {esm=String(m.value)}})()`)
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.After(5 * time.Second)
		for {
			v, e := i.Eval(`esm`)
			if e != nil {
				t.Fatal(e)
			}
			if v == "42" {
				break
			}
			select {
			case <-deadline:
				t.Fatalf("import result %v", v)
			default:
				runtime.Gosched()
			}
		}
	})
}

func TestHTTPDownload(t *testing.T) {
	t.Run("user plugin downloads only into its permitted data directory", func(t *testing.T) {
		// Given an allowed server and a plugin with network and file permissions.
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("downloaded")) }))
		defer srv.Close()
		opts := InstanceOptions{Root: t.TempDir(), DataDir: t.TempDir(), TempDir: t.TempDir(), Manifest: Manifest{Permissions: []string{PermissionNetwork, PermissionFileSystem}, AllowedDomains: []string{"127.0.0.1"}}}
		i, err := NewInstance(opts)
		if err != nil {
			t.Fatal(err)
		}
		defer i.Close()
		// When the script downloads into @data.
		_, err = i.Eval(fmt.Sprintf(`globalThis.download='pending'; beeplayer.http.download(%q,'@data/out').then(()=>download=beeplayer.file.read('@data/out'), e=>download=String(e))`, srv.URL))
		if err != nil {
			t.Fatal(err)
		}
		// Then the exact response is available and traversal is rejected.
		deadline := time.After(5 * time.Second)
		for {
			v, e := i.Eval(`download`)
			if e != nil {
				t.Fatal(e)
			}
			if v == "downloaded" {
				break
			}
			select {
			case <-deadline:
				t.Fatalf("download %v", v)
			default:
				runtime.Gosched()
			}
		}
		v, err := i.Eval(fmt.Sprintf(`try{beeplayer.http.download(%q,'@data/../escape');'allowed'}catch(e){'denied'}`, srv.URL))
		if err != nil || v != "denied" {
			t.Fatalf("traversal %v %v", v, err)
		}
	})
}

func TestXMLRPC(t *testing.T) {
	t.Run("user plugin calls an allowed XML RPC endpoint", func(t *testing.T) {
		// Given a server implementing a simple XML RPC method.
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			if r.Method != "POST" || !strings.Contains(string(b), "<methodName>hello</methodName>") || !strings.Contains(string(b), "<string>world</string>") {
				http.Error(w, "bad request", 400)
				return
			}
			w.Header().Set("Content-Type", "text/xml")
			_, _ = w.Write([]byte(`<?xml version="1.0"?><methodResponse><params><param><value><string>hello world</string></value></param></params></methodResponse>`))
		}))
		defer srv.Close()
		i, err := NewInstance(InstanceOptions{Root: t.TempDir(), Manifest: Manifest{Permissions: []string{PermissionNetwork}, AllowedDomains: []string{"127.0.0.1"}}})
		if err != nil {
			t.Fatal(err)
		}
		defer i.Close()
		// When the plugin calls the method asynchronously.
		_, err = i.Eval(fmt.Sprintf(`globalThis.answer='pending'; beeplayer.http.xmlrpc(%q).call('hello',['world']).then(x=>answer=x,e=>answer=String(e))`, srv.URL))
		if err != nil {
			t.Fatal(err)
		}
		// Then it receives the decoded return value.
		deadline := time.After(5 * time.Second)
		for {
			v, e := i.Eval(`answer`)
			if e != nil {
				t.Fatal(e)
			}
			if v == "hello world" {
				break
			}
			select {
			case <-deadline:
				t.Fatalf("response %v", v)
			default:
				runtime.Gosched()
			}
		}
	})
}

func TestFileBinaryHandle(t *testing.T) {
	t.Run("user plugin seeks and writes bytes with a file handle", func(t *testing.T) {
		// Given a writable file in a plugin's data directory.
		data := t.TempDir()
		if err := os.WriteFile(filepath.Join(data, "binary"), []byte{1, 2, 3}, 0600); err != nil {
			t.Fatal(err)
		}
		i, err := NewInstance(InstanceOptions{Root: t.TempDir(), DataDir: data, TempDir: t.TempDir(), Manifest: Manifest{Permissions: []string{PermissionFileSystem}}})
		if err != nil {
			t.Fatal(err)
		}
		defer i.Close()
		// When the script overwrites bytes, seeks, and reads them.
		v, err := i.Eval(`let w=beeplayer.file.handle('@data/binary','write');w.seekTo(1);w.write(new Uint8Array([8,9]));w.close();let r=beeplayer.file.handle('@data/binary','read');let b=r.read(2);let o=r.offset();r.seekToEnd();let end=r.offset();r.seekTo(0);let all=r.readToEnd();r.close();JSON.stringify([b instanceof Uint8Array,Array.from(b),o,end,Array.from(all)])`)
		// Then reads are typed byte arrays and offsets reflect the exact file contents.
		if err != nil || v != `[true,[1,8],2,3,[1,8,9]]` {
			t.Fatalf("binary handle %v %v", v, err)
		}
	})
}

func TestCloseGoroutines(t *testing.T) {
	t.Run("user can repeatedly close idle plugin loops without accumulating goroutines", func(t *testing.T) {
		// Given a baseline after the Go runtime has settled.
		runtime.GC()
		baseline := runtime.NumGoroutine()
		// When multiple instances are created and closed.
		for n := 0; n < 12; n++ {
			i, e := NewInstance(InstanceOptions{Root: t.TempDir()})
			if e != nil {
				t.Fatal(e)
			}
			if e = i.Close(); e != nil {
				t.Fatal(e)
			}
		}
		// Then the process returns to the baseline goroutine count, allowing one
		// observer goroutine for unrelated runtime activity.
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			if runtime.NumGoroutine() <= baseline+1 {
				break
			}
			select {
			case <-deadline.C:
				t.Fatalf("goroutines grew from %d to %d", baseline, runtime.NumGoroutine())
			case <-tick.C:
			}
		}
	})
}
