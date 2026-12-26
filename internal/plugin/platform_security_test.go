package plugin

import (
	"archive/zip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPackageSecurity(t *testing.T) {
	t.Run("user rejects oversized and linked files before packing or installing them", func(t *testing.T) {
		// Given an oversized sparse file and an otherwise valid extension.
		dir := t.TempDir()
		root := installV2(t, dir, "test.archive", "", "")
		archive := filepath.Join(dir, "test.beeplugin")
		if e := os.Truncate(filepath.Join(root, "main.js"), (256<<20)+1); e != nil {
			t.Fatal(e)
		}
		// When packing, then no partial archive survives.
		if e := PackPlugin(root, archive); e == nil {
			t.Fatal("oversize allowed")
		}
		if _, e := os.Stat(archive); !os.IsNotExist(e) {
			t.Fatal("archive leaked")
		}
		if e := os.Truncate(filepath.Join(root, "main.js"), 0); e != nil {
			t.Fatal(e)
		}
		if e := os.Symlink("main.js", filepath.Join(root, "link")); e == nil {
			if e = PackPlugin(root, archive); e == nil {
				t.Fatal("symlink packed")
			}
		}
		// An attacker may also directly forge archive metadata.
		for _, header := range []zip.FileHeader{{Name: "link"}, {Name: "main.js", UncompressedSize64: 257 << 20}, {Name: "C:/outside"}} {
			if header.Name == "link" {
				header.SetMode(os.ModeSymlink | 0777)
			}
			f, e := os.Create(archive)
			if e != nil {
				t.Fatal(e)
			}
			z := zip.NewWriter(f)
			if _, e = z.CreateRaw(&header); e != nil {
				t.Fatal(e)
			}
			if e = z.Close(); e != nil {
				t.Fatal(e)
			}
			f.Close()
			if _, e = InstallPlugin(archive, filepath.Join(dir, "installed")); e == nil || !strings.Contains(e.Error(), map[string]string{"link": "unsupported", "main.js": "too large", "C:/outside": "invalid package path"}[header.Name]) {
				t.Fatal(header.Name, e)
			}
		}
	})
	t.Run("user sees dual catalog badges without replacing a trusted download", func(t *testing.T) {
		// Given overlapping IINA and BeePlayer catalogs.
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/iina":
				fmt.Fprint(w, `[{"id":"test.legacy","name":"IINA","url":"a/b"},{"id":"test.both","name":"Both","url":"a/c"}]`)
			case "/native":
				fmt.Fprint(w, `[{"id":"test.both","name":"Both","url":"d/e","capabilities":["ui"]},{"id":"test.native","name":"New","url":"a/d","capabilities":["agent"]}]`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()
		client := StoreClient{URL: server.URL + "/iina", Client: server.Client()}
		// When both catalogs load, then the result is deduplicated with attribution.
		got, e := client.FetchCombined(t.Context(), server.URL+"/native")
		if e != nil || len(got) != 3 || got[0].Compatibility != "iina" || got[1].Compatibility != "dual" || got[1].URL != "a/c" || got[2].Source != "beeplayer" || got[2].Capabilities[0] != "agent" {
			t.Fatal(got, e)
		}
		if partial, e := client.FetchCombined(t.Context(), server.URL+"/missing"); e == nil || len(partial) != 2 {
			t.Fatal(partial, e)
		}
	})
}

func TestV2Contracts(t *testing.T) {
	t.Run("user can review high risk permission changes on upgrade", func(t *testing.T) {
		// Given old permissions and new high-risk requests.
		old := []string{"file-system", "ui-windows"}
		next := []string{"file-system", "secrets", "secrets", "theme-override", "ui-slots", "ui-modify"}
		// When comparing, then only newly requested L2 and L4 grants are flagged.
		diff := DiffPermissions(old, next)
		if !slices.Equal(diff.AddedL4, []string{"secrets"}) || !slices.Equal(diff.AddedL2, []string{"theme-override", "ui-modify"}) || !slices.Equal(diff.Removed, []string{"ui-windows"}) || len(diff.Added) != 4 {
			t.Fatal(diff)
		}
		specs := AllPermissions()
		seen := map[string]bool{}
		for _, p := range specs {
			if seen[p.Name] || p.Description == "" || p.Level > 4 {
				t.Fatal(p)
			}
			seen[p.Name] = true
		}
		for name, level := range map[string]PermissionLevel{"preferences": 0, "storage-db": 1, "ui-modify": 2, "library-write": 3, "network-request": 4} {
			if s, ok := LookupPermission(name); !ok || s.Level != level {
				t.Fatal(name, s)
			}
		}
	})
	t.Run("user cannot invoke a protected API by omitting its permission", func(t *testing.T) {
		// Given a plugin with no explicit grants.
		i, e := NewInstance(InstanceOptions{Root: t.TempDir(), Manifest: Manifest{Identifier: "test.grants", BeePlayerAPIVersion: 2}})
		if e != nil {
			t.Fatal(e)
		}
		defer i.Close()
		// When calling each namespace, then the specific required permission is reported.
		for method, perm := range map[string]string{
			"ui.mount": "ui-slots", "ui.modifySlot": "ui-modify", "windows.create": "ui-windows", "dialogs.alert": "show-alert", "commands.register": "commands", "routes.onDeepLink": "oauth-callback", "theme.patch": "theme-override", "app.focusWindow": "ui-windows",
			"player.getSnapshot": "playback-read", "player.seek": "playback-control", "transcript.getCues": "transcript-read", "transcript.setAnnotations": "transcript-write",
			"library.query": "library-read", "library.getDetail": "library-read", "library.listCollections": "library-read", "library.registerCollection": "library-write", "library.registerDetailSection": "beeplayer-library", "library.onWatched": "library-read", "library.onProgress": "library-read",
			"vfs.registerProvider": "beeplayer-source", "danmaku.push": "beeplayer-danmaku", "stage.clearHUD": "ui-slots", "downloads.enqueue": "downloads", "mpv.shaders.enable": "mpv-shaders", "agent.registerTool": "agent-extend", "extman.call": "extman-call", "db.query": "storage-db", "secrets.get": "secrets",
		} {
			if _, e = i.Eval("beeplayer." + method + "()"); e == nil {
				t.Fatalf("allowed %s", method)
			}
			got := i.QueryDiag(DiagFilter{Code: ERR_PERMISSION_MISSING, Limit: 1})
			if len(got) != 1 || !strings.Contains(got[0].Hint, perm) {
				t.Fatal(method, e, got)
			}
		}
		if _, e = i.Eval(`iina.utils.exec("go",["version"])`); e == nil {
			t.Fatal("exec allowed")
		}
	})
	t.Run("user can inspect every error code and the full manifest contract", func(t *testing.T) {
		// Given a v2 manifest with local assets, a dependency and an optional extension.
		raw := `{"identifier":"test.contract","version":"1","name":"Test","author":{"name":"A"},"entry":"main.js","beeplayerApiVersion":2,"minBeePlayerVersion":"0.4.0","i18n":{"defaultLocale":"en","dir":"locales"},"requiredExtensions":[{"id":"beeplayer.ext.ytdlp","optional":true}],"dependencies":{"test.service":"^1.0.0"},"contributes":{"themes":[{"id":"theme","label":"Cinema","base":"dark","file":"theme.json"}],"agentSkills":[{"name":"video","path":"skills/video/SKILL.md"}]}}`
		// When parsed, then all fields and standard help text are available.
		v, e := ParseManifest(strings.NewReader(raw))
		if e != nil || v.MinBeePlayerVersion != "0.4.0" || v.I18n.DefaultLocale != "en" || v.I18n.Dir != "locales" || !v.RequiredExtensions[0].Optional || v.Dependencies["test.service"] != "^1.0.0" || v.Contributes.Themes[0].File != "theme.json" || v.Contributes.AgentSkills[0].Name != "video" {
			t.Fatal(v, e)
		}
		for _, code := range strings.Fields("ERR_MANIFEST_INVALID ERR_PERMISSION_MISSING ERR_DOMAIN_NOT_ALLOWED ERR_SLOT_UNKNOWN ERR_SLOT_PROTECTED ERR_SLOT_CONFLICT ERR_SDUI_SCHEMA ERR_WEBVIEW_CSP ERR_RUNTIME_TIMEOUT ERR_IINA_INCOMPAT WARN_SLOW_INPUT_HANDLER LOG_RATE_LIMITED") {
			if Hint(code) == "" {
				t.Fatal(code)
			}
		}
		for _, event := range strings.Fields("onWelcomeOpen onPlayerOpen onRoute:/details/* onCommand:toggle onSlot:main.osc onDeepLink:oauth onScraperNeeded onSource:server") {
			v.ActivationEvents = []string{event}
			if !v.lazy() || v.matches("onUnknown") || !v.matches(strings.ReplaceAll(event, "*", "episode/1")) {
				t.Fatal(event)
			}
		}
	})
	t.Run("user remains in control when input handlers stall", func(t *testing.T) {
		// Given an unresponsive listener.
		i, e := NewInstance(InstanceOptions{Root: t.TempDir(), TaskTimeout: 2 * time.Second})
		if e != nil {
			t.Fatal(e)
		}
		defer i.Close()
		mustEval(t, i, `iina.input.onKeyDown("a",()=>{while(true){}})`)
		// When dispatched, then it is skipped with a diagnostic before the normal task deadline.
		start := time.Now()
		handled, e := i.DispatchInput("keyDown", "a")
		if e != nil || handled || time.Since(start) > time.Second || len(i.QueryDiag(DiagFilter{Code: WARN_SLOW_INPUT_HANDLER})) != 1 {
			t.Fatal(e, handled)
		}
	})
}
