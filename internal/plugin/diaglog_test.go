package plugin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
)

type credentialHost struct {
	UIUtilityHost
	store *config.SecretsStore
}

func (c credentialHost) KeychainWrite(k, v string) error { return c.store.Set(k, []byte(v)) }
func (c credentialHost) KeychainRead(k string) (string, error) {
	v, e := c.store.Get(k)
	return string(v), e
}

func TestDiagnostics(t *testing.T) {
	t.Run("user sees sanitized WebView, JS and keychain diagnostics everywhere", func(t *testing.T) {
		// Given a plugin with credentials and subscribers to both console APIs.
		dir := t.TempDir()
		id := "test.redact"
		store := config.NewMemorySecretsStore()
		d := NewDiagLog(dir)
		i, e := NewInstance(InstanceOptions{Root: t.TempDir(), Diag: d, Secrets: store, Utility: credentialHost{store: store}, Manifest: Manifest{Identifier: id, Version: "1", BeePlayerAPIVersion: 2, Permissions: []string{"secrets"}}})
		if e != nil {
			t.Fatal(e)
		}
		defer i.Close()
		var observed []DiagRecord
		off := i.SubscribeDiag(func(r DiagRecord) {
			observed = append(observed, r)
			if r.Fields != nil {
				r.Fields["other"] = "modified"
			}
		})
		var legacy []LogEntry
		stop := i.SubscribeLogs(func(r LogEntry) { legacy = append(legacy, r) })
		// When the plugin discloses values via several surfaces.
		mustEval(t, i, `beeplayer.secrets.set("movie","leak-movie");beeplayer.utils.keychainWrite("provider","account","leak-legacy");
 console.warn(beeplayer.secrets.get("movie"), beeplayer.utils.keychainRead("provider","account"), "Authorization: Bearer leak-auth")`)
		if value, e := store.Get("plugin:" + id + ":movie"); e != nil || string(value) != "leak-movie" {
			t.Fatal("credential scope", e)
		}
		trace := NewTraceID()
		d.IngestWebViewLog(id, "webview:home", DiagRecord{PluginID: "other.id", TraceID: trace, Source: "webview.error", Level: "error", Code: ERR_WEBVIEW_CSP,
			Msg:  "https://cdn/?TOKEN=leak-token&api_key=leak-key&apikey=leak-key2&secret=leak-secret&password=leak-pass&access_token=leak-access",
			File: "leak-movie", Stack: "Cookie: leak-cookie; sid=leak-other\nset-cookie: leak-set\nX-API-Key: leak-header",
			Fields: map[string]any{"headers": []any{map[string]string{"Authorization": "leak-auth", "Set-Cookie": "leak-set", "X-API-Key": "leak-header", "cookie": "leak-cookie"}}, "other": "leak-legacy", "nested": map[string]any{"token": "leak-token"}}})
		off()
		stop()
		mustEval(t, i, `console.info("done")`)
		// Then every reader gets isolated redacted snapshots and the right trace.
		if len(legacy) != 1 || len(observed) != 2 || observed[1].PluginID != id || observed[1].Hint == "" {
			t.Fatal(legacy, observed)
		}
		got := d.QueryDiag(DiagFilter{PluginID: id, TraceID: trace, MinLevel: "warn", Source: "webview.error", Instance: "webview:home"})
		if len(got) != 1 || got[0].Fields["other"] != redacted {
			t.Fatal(got)
		}
		content, e := os.ReadFile(filepath.Join(dir, id+".jsonl"))
		if e != nil {
			t.Fatal(e)
		}
		if lines := bytes.Split(bytes.TrimSpace(content), []byte("\n")); len(lines) != 3 {
			t.Fatal(string(content))
		} else {
			for n, line := range lines {
				var r DiagRecord
				if e = json.Unmarshal(line, &r); e != nil || r.Seq != uint64(n+1) || r.TS.IsZero() {
					t.Fatal(string(line), e)
				}
			}
		}
		for _, s := range []string{string(content), fmt.Sprint(i.Logs(), legacy, observed, d.QueryDiag(DiagFilter{}))} {
			if strings.Contains(s, "leak-") || !strings.Contains(s, redacted) {
				t.Error(s)
			}
		}
	})
	t.Run("user sees one flood summary and bounded independent histories", func(t *testing.T) {
		// Given repeated identical events across two instances of the same plugin.
		d := NewDiagLog("")
		// When 2000 identical records arrive.
		for n := range 2000 {
			d.IngestWebViewLog("test.flood", fmt.Sprint(n%2), DiagRecord{Msg: "duplicate"})
		}
		// Then exactly 600 originals and a single summary survive.
		got := d.QueryDiag(DiagFilter{})
		if len(got) != 601 || got[600].Code != LOG_RATE_LIMITED || got[600].Fields["suppressed"] != float64(1400) {
			t.Fatal(len(got), got[len(got)-1])
		}
		for n := range 2100 {
			d.Record(DiagRecord{PluginID: "test.busy", Msg: fmt.Sprint(n)})
		}
		got = d.QueryDiag(DiagFilter{PluginID: "test.busy"})
		if len(got) != 2000 || got[0].Msg != "100" || got[1999].Msg != "2099" {
			t.Fatal("ring ordering")
		}
		if len(d.QueryDiag(DiagFilter{PluginID: "test.flood", Code: LOG_RATE_LIMITED})) != 1 {
			t.Fatal("lost unrelated stream")
		}
	})
	t.Run("user retains the three newest diagnostic files", func(t *testing.T) {
		// Given a nearly full diagnostic file before each rotation.
		dir := t.TempDir()
		d := NewDiagLog(dir)
		name := filepath.Join(dir, "test.disk.jsonl")
		// When four records roll the log forward.
		for n := range 4 {
			if n != 0 {
				if e := os.Truncate(name, (5<<20)-1); e != nil {
					t.Fatal(e)
				}
			}
			d.Record(DiagRecord{PluginID: "test.disk", Msg: fmt.Sprint(n)})
		}
		// Then only three generations remain, newest first.
		files, e := os.ReadDir(dir)
		if d.Err() != nil || e != nil || len(files) != 3 {
			t.Fatal(d.Err(), e, files)
		}
		for n, suffix := range []string{"", ".1", ".2"} {
			file, e := os.Open(name + suffix)
			if e != nil {
				t.Fatal(e)
			}
			var r DiagRecord
			e = json.NewDecoder(file).Decode(&r)
			file.Close()
			if e != nil || r.Msg != fmt.Sprint(3-n) {
				t.Fatal(e, r)
			}
		}
	})
}
