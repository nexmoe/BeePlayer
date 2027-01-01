package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/internal/sourceplugin"
)

func TestDoubanWatchHistoryMCP(t *testing.T) {
	const id = "org.beeplayer.douban-watch-history"
	const toolName = "list_watched_movies"
	a := newV2App(t, t.TempDir())
	if a.Plugins.Plugin(id) != nil || a.Plugins.GlobalInstance(id) != nil {
		t.Fatal("Douban should require installation from the store")
	}
	store := sourceplugin.Store()
	entries, err := store.Fetch(t.Context())
	checkPluginE2E(t, err)
	idx := slices.IndexFunc(entries, func(entry plugin.StoreEntry) bool { return entry.ID == id })
	if idx < 0 || !entries[idx].IsOfficial() {
		t.Fatal("missing Douban in the official plugin store")
	}
	entry := entries[idx]
	art := entry.IconImage()
	if art == nil || art.Bounds().Dx() != 200 || art.Bounds().Dy() != 200 {
		t.Fatal("missing the Douban site icon in the store package")
	}
	if entry.Manifest == nil || entry.Version != "1.1.1" || entry.Manifest.Version != entry.Version {
		t.Fatal("the store catalog and package should advertise the same Douban version")
	}
	if entry.Name != "$t:settings.plugin.store.doubanWatchHistory.name" || i18n.In("zh-Hans", "settings.plugin.store.doubanWatchHistory.name") != "豆瓣观影记录" {
		t.Fatal("missing localized Douban store name")
	}
	p, err := store.InstallBundled(t.Context(), id, a.Plugins)
	checkPluginE2E(t, err)
	if p == nil || p.Builtin || !p.Available() || p.EffectiveOrigin() != plugin.OriginStore || p.IconImage() == nil {
		t.Fatal("expected an enabled Douban store plugin with an icon")
	}
	schema := p.Manifest.SettingsSchema
	if schema == nil || len(schema.Sections) != 1 || len(schema.Sections[0].Items) != 2 {
		t.Fatal("expected a Douban user ID setting and a separate help item")
	}
	field, note := schema.Sections[0].Items[0], schema.Sections[0].Items[1]
	if field.Key != "userId" || !field.Syncable || field.Description != "" || note.Type != "note" || note.Key != "" {
		t.Fatal("expected a syncable user ID and instructions in a display-only settings row")
	}
	if help := p.Text("zh-Hans", note.Description); !strings.Contains(help, "个人主页") || !strings.Contains(help, "/people/") {
		t.Fatalf("missing Chinese user ID instructions: %q", help)
	}
	if note.LinkURL != "https://m.douban.com/mine/" || p.Text("zh-Hans", note.LinkLabel) != "打开豆瓣「我的」" {
		t.Fatal("expected a localized link to My Douban")
	}
	inst := a.Plugins.GlobalInstance(id)
	if inst == nil {
		t.Fatal("the Douban plugin should start without an open player")
	}
	_, err = inst.Eval(`beeplayer.http.get = async (url, { params, headers }) => {
  const site = "https://m.douban.com";
  const base = site + "/rexxar/api/v2";
  const ok = data => ({ statusCode: 200, data });
  if (!url.startsWith(base + "/") || headers.Accept !== "application/json" ||
      !headers["User-Agent"].includes("Safari/604.1")) {
    throw Error("unexpected Douban request");
  }
  const path = url.slice(base.length);
  if (path === "/user/member_123/interests" && headers.Referer === site + "/people/member_123/interests") {
    if (params.type === "movie" && params.status === "done") {
      if (params.start === 0 && params.count === 20) {
        return ok({ total: 3, interests: [
          { subject: { id: "100", title: "A Movie", year: "2025" }, rating: { value: 5 } },
          { subject: { id: "200", title: "Private Movie" }, is_private: true }
        ] });
      }
      if (params.start === 2 && params.count === 1) {
        return ok({ total: 3, interests: [{ subject: { id: "300", title: "Another Movie" } }] });
      }
      return { statusCode: 403 };
    }
    const titles = {
      "movie/mark": "Want to watch", "movie/doing": "Watching now", "book/done": "A finished book",
      "book/mark": "Want to read", "music/done": "A heard album",
    };
    const title = titles[params.type + "/" + params.status];
    if (title && params.start === 0 && params.count === 1) {
      return ok({ total: 1, interests: [{ subject: { id: "400", title } }] });
    }
  }
  const collection = /^\/subject_collection\/([a-z0-9_]+)\/items$/.exec(path)?.[1];
  if (collection && params.start === 0 && params.count === 1 && headers.Referer === site + "/movie/") {
    return ok({ total: 2, subject_collection: { title: "Chart " + collection }, subject_collection_items: [
      { id: "500", title: "A chart title", card_subtitle: "1994 / Drama", rank: 1, rating: { value: 9.7 } }
    ] });
  }
  if (path === "/search/subjects" && headers.Referer === site + "/search/" && params.q === "星际穿越" && params.type === "movie" && params.start === 2 && params.count === 2) {
    return ok({ banned: "", subjects: { total: 8, items: [
      { target_type: "tv", target: { id: "600", title: "A science fiction series", year: "2026" } },
      { target_type: "book", target: { id: "700", title: "Unrelated book" } }
    ] } });
  }
  if (path === "/movie/1889243" && headers.Referer === site + "/movie/") {
    return ok({ id: "1889243", title: "Interstellar", intro: "A space journey", directors: [{ name: "Christopher Nolan" }],
      actors: [{ name: "Anne Hathaway" }], rating: { value: 9.4, count: 1000 } });
  }
  throw Error("unexpected Douban request");
}`)
	checkPluginE2E(t, err)

	startDesktopMCP(t, a)
	url, authorization := a.mcpHTTPConnection()
	client := &http.Client{Timeout: 10 * time.Second}
	type args = map[string]any
	call := func(name string, arguments args) (json.RawMessage, bool) {
		t.Helper()
		body, err := json.Marshal(args{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": args{"name": name, "arguments": arguments}})
		checkPluginE2E(t, err)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, bytes.NewReader(body))
		checkPluginE2E(t, err)
		req.Header.Set("Authorization", authorization)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		checkPluginE2E(t, err)
		defer resp.Body.Close()
		var envelope struct {
			Error  json.RawMessage `json:"error"`
			Result struct {
				Data    json.RawMessage `json:"structuredContent"`
				IsError bool            `json:"isError"`
			} `json:"result"`
		}
		checkPluginE2E(t, json.NewDecoder(resp.Body).Decode(&envelope))
		if resp.StatusCode != http.StatusOK || len(envelope.Error) > 0 || len(envelope.Result.Data) == 0 {
			t.Fatalf("%s returned HTTP %d: %s", name, resp.StatusCode, envelope.Error)
		}
		return envelope.Result.Data, envelope.Result.IsError
	}
	invoke := func(name string, arguments args) (json.RawMessage, bool) {
		return call("plugin_tool_call", args{"pluginId": id, "toolName": name, "arguments": arguments})
	}
	data, failed := call("plugin_tools_list", args{"pluginId": id})
	if failed || bytes.Count(data, []byte(`"readOnly":true`)) != 5 {
		t.Fatalf("expected five read-only Douban tools: %s", data)
	}
	for _, name := range []string{toolName, "list_interests", "list_collection", "search_subjects", "get_movie_details"} {
		if !bytes.Contains(data, []byte(name)) {
			t.Fatalf("missing tool %s: %s", name, data)
		}
	}
	if data, failed := invoke(toolName, args{}); !failed || bytes.Contains(data, []byte("unexpected Douban request")) {
		t.Fatalf("unconfigured tool should fail before requesting Douban: %s", data)
	}
	for _, collection := range []string{"movie_top250", "movie_hot_gaia", "movie_showing", "tv_hot", "tv_domestic", "tv_american", "tv_japanese", "tv_korean", "tv_animation", "tv_variety_show"} {
		data, failed := invoke("list_collection", args{"collection": collection, "count": 1})
		if failed || !bytes.Contains(data, []byte("Chart "+collection)) || !bytes.Contains(data, []byte(`"year":"1994"`)) || !bytes.Contains(data, []byte(`"nextStart":1`)) {
			t.Fatalf("unexpected chart for %s: %s", collection, data)
		}
	}
	if data, failed := invoke("search_subjects", args{"q": " 星际穿越 ", "start": 2, "count": 2}); failed || !bytes.Contains(data, []byte("A science fiction series")) || !bytes.Contains(data, []byte(`"nextStart":4`)) || bytes.Contains(data, []byte("Unrelated book")) {
		t.Fatalf("unexpected search results: %s", data)
	}
	if data, failed := invoke("get_movie_details", args{"id": "1889243"}); failed || !bytes.Contains(data, []byte("A space journey")) || !bytes.Contains(data, []byte("Christopher Nolan")) {
		t.Fatalf("unexpected movie details: %s", data)
	}
	for _, invalid := range []struct {
		name string
		args args
	}{
		{"list_interests", args{"type": "music", "status": "mark"}},
		{"list_collection", args{"collection": "../search"}},
		{"search_subjects", args{"q": " "}},
		{"get_movie_details", args{"id": "../search"}},
	} {
		if data, failed := invoke(invalid.name, invalid.args); !failed || bytes.Contains(data, []byte("unexpected Douban request")) {
			t.Fatalf("%s should reject invalid input before making a request: %s", invalid.name, data)
		}
	}
	checkPluginE2E(t, a.Plugins.SetSetting(id, "userId", "https://www.douban.com/people/member_123/?from=profile"))
	if data, failed := invoke(toolName, args{}); failed || !bytes.Contains(data, []byte(`"nextStart":2`)) || !bytes.Contains(data, []byte("A Movie")) || bytes.Contains(data, []byte("Private Movie")) {
		t.Fatalf("unexpected first page: %s", data)
	}
	checkPluginE2E(t, a.Plugins.SetSetting(id, "userId", "member_123"))
	if data, failed := invoke(toolName, args{"start": 2, "count": 1}); failed || !bytes.Contains(data, []byte(`"nextStart":null`)) || !bytes.Contains(data, []byte("Another Movie")) {
		t.Fatalf("unexpected final page: %s", data)
	}
	if data, failed := invoke(toolName, args{"start": 3}); !failed || !bytes.Contains(data, []byte("HTTP 403")) {
		t.Fatalf("expected a Douban HTTP error: %s", data)
	}
	for _, interest := range []struct{ kind, status, title string }{
		{"movie", "done", "Another Movie"}, {"movie", "mark", "Want to watch"}, {"movie", "doing", "Watching now"},
		{"book", "done", "A finished book"}, {"book", "mark", "Want to read"}, {"music", "done", "A heard album"},
	} {
		start := 0
		if interest.kind == "movie" && interest.status == "done" {
			start = 2
		}
		data, failed := invoke("list_interests", args{"type": interest.kind, "status": interest.status, "start": start, "count": 1})
		if failed || !bytes.Contains(data, []byte(interest.title)) {
			t.Fatalf("unexpected records for %s/%s: %s", interest.kind, interest.status, data)
		}
	}
	checkPluginE2E(t, a.Plugins.Uninstall(id))
	if data, failed := call("plugin_tools_list", args{"pluginId": id}); failed || !bytes.Equal(data, []byte(`{"tools":[]}`)) {
		t.Fatalf("uninstalling the plugin should remove the tool: %s", data)
	}
}
