package main

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/plugincmd"
)

func TestPluginWorkflow(t *testing.T) {
	t.Run("user scaffolds, packages, links and unlinks a plugin", func(t *testing.T) {
		// Given an empty workspace and an isolated BeePlayer plugins directory.
		cwd := t.TempDir()
		plugins := filepath.Join(cwd, "plugins")
		runCommand := func(args ...string) {
			t.Helper()
			var out, stderr bytes.Buffer
			if code := plugincmd.Run(args, cwd, plugins, &out, &stderr); code != 0 {
				t.Fatalf("%v: exit %d: %s", args, code, &stderr)
			}
		}

		// When the developer scaffolds a project, packs it, and links it for development.
		const name = "My Player Plugin"
		runCommand("new", name)
		runCommand("pack", name)
		archive := filepath.Join(cwd, name+"-0.1.0.iinaplgz")
		installed, err := plugin.InstallPlugin(archive, filepath.Join(cwd, "installed"))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"Info.json", "src/index.js", "src/global.js", "README.md"} {
			if _, err := os.Stat(filepath.Join(installed, name)); err != nil {
				t.Fatal(err)
			}
		}
		runCommand("link", name)
		// Then BeePlayer can discover and run the dev plugin through the normal manager.
		manager, err := plugin.NewManager(plugins, plugin.InstanceOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer manager.Close()
		found := manager.Plugins()
		if len(found) != 1 || found[0].Manifest.Name != name || !found[0].IsExternal {
			t.Fatalf("unexpected discovery: %+v", found)
		}
		if err := manager.Enable(found[0].Manifest.Identifier); err != nil {
			t.Fatal(err)
		}
		if _, err := manager.GlobalInstance(found[0].Manifest.Identifier).Eval("typeof iina.console.log"); err != nil {
			t.Fatal(err)
		}

		// When the developer unlinks the project.
		runCommand("unlink", name)
		// Then the symlink is gone and the source remains.
		if _, err := os.Lstat(filepath.Join(plugins, name+".iinaplugin-dev")); !os.IsNotExist(err) {
			t.Fatalf("expected link to be removed: %v", err)
		}
		if _, err := os.Stat(filepath.Join(cwd, name, "Info.json")); err != nil {
			t.Fatal(err)
		}
	})
}

func TestPackFromProject(t *testing.T) {
	t.Run("user packs the current project without including the output archive", func(t *testing.T) {
		// Given a scaffolded plugin.
		cwd := t.TempDir()
		dir := filepath.Join(cwd, "example")
		var out, stderr bytes.Buffer
		if plugincmd.Run([]string{"new", "example"}, cwd, "", &out, &stderr) != 0 {
			t.Fatal(stderr.String())
		}
		// When the developer packs the current directory with a custom name.
		args := []string{"pack", ".", "-o", "release.iinaplgz"}
		if plugincmd.Run(args, dir, "", &out, &stderr) != 0 {
			t.Fatal(stderr.String())
		}
		// Then the archive contains the plugin and does not include itself.
		archive := filepath.Join(dir, "release.iinaplgz")
		installed, err := plugin.InstallPlugin(archive, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(installed, "release.iinaplgz")); !os.IsNotExist(err) {
			t.Fatalf("archive includes itself: %v", err)
		}
		// Repeating the command preserves the previous archive.
		if code := plugincmd.Run(args, dir, "", &out, &stderr); code != 1 {
			t.Fatalf("existing archive: exit %d, %s", code, &stderr)
		}
		if _, err := plugin.InstallPlugin(archive, t.TempDir()); err != nil {
			t.Fatal(err)
		}
	})
}

func TestDownloadTemplate(t *testing.T) {
	t.Run("user creates a working plugin from a hosted IINA template", func(t *testing.T) {
		// Given an HTTP-served IINA template with conditional entry points.
		archive := zipTemplate(t, map[string]string{
			"example/.file-list":             "./Info.json\n./src/index.js\n{{#hasGlobal}}\n./src/global.js\n{{/hasGlobal}}\n",
			"example/Info.json.template":     `{"name":"{{name}}","identifier":"dev.beeplayer.hosted","version":"1.0","author":{"name":"Author"},"entry":"src/index.js"{{#hasGlobal}},"globalEntry":"src/global.js"{{/hasGlobal}}}`,
			"example/src/index.js.template":  `iina.console.log("player");`,
			"example/src/global.js.template": `iina.console.log("global");`,
		})
		cwd := t.TempDir()
		var out, stderr bytes.Buffer
		// When the developer downloads it and packages the generated plugin.
		if code := plugincmd.Run([]string{"new", "Hosted Plugin", "--url=" + archive}, cwd, "", &out, &stderr); code != 0 {
			t.Fatalf("new: exit %d: %s", code, &stderr)
		}
		if code := plugincmd.Run([]string{"pack", "Hosted Plugin"}, cwd, "", &out, &stderr); code != 0 {
			t.Fatalf("pack: exit %d: %s", code, &stderr)
		}
		// Then BeePlayer can install the resulting archive.
		got, err := plugin.InstallPlugin(filepath.Join(cwd, "Hosted Plugin-1.0.iinaplgz"), t.TempDir())
		if err != nil || filepath.Base(got) != "dev.beeplayer.hosted.iinaplugin" {
			t.Fatalf("installed at %q: %v", got, err)
		}
	})

	t.Run("user can retry after an invalid ZIP without a partial project", func(t *testing.T) {
		// Given a template whose archive contains an invalid path.
		archive := zipTemplate(t, map[string]string{"example/../../escaped": "outside the plugin"})
		cwd := t.TempDir()
		var out, stderr bytes.Buffer
		// When the developer tries to start a project with that template.
		code := plugincmd.Run([]string{"new", "example", "--url=" + archive}, cwd, "", &out, &stderr)
		// Then the command reports the error and leaves the workspace empty.
		if code != 1 || !strings.Contains(stderr.String(), "invalid template entry") {
			t.Fatalf("exit %d, stderr %q", code, &stderr)
		}
		if entries, err := os.ReadDir(cwd); err != nil || len(entries) != 0 {
			t.Fatalf("workspace contents: %v, %v", entries, err)
		}
	})
}

func zipTemplate(t *testing.T, files map[string]string) string {
	t.Helper()
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	for name, text := range files {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, text); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "template.zip", time.Time{}, bytes.NewReader(data.Bytes()))
	}))
	t.Cleanup(server.Close)
	return server.URL + "/template.zip"
}
