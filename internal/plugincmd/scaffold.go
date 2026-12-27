package plugincmd

import (
	"fmt"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/plugin"
	"github.com/nexmoe/BeePlayer/skills"
)

func templateFiles(m *plugin.Manifest, profile string) (map[string]string, error) {
	files := map[string]string{}
	m.BeePlayerAPIVersion = 2
	m.GlobalEntry = ""
	var src, tests string
	switch profile {
	case "", "iina":
		m.BeePlayerAPIVersion = 0
		m.GlobalEntry = "src/global.js"
		files[m.GlobalEntry] = "iina.console.log(\"Global plugin loaded\");\n"
		src = `iina.console.log("Player plugin loaded");`
		tests = `test("user opens a player", async ctx => {
  await ctx.activate("onPlayerOpen");
  expect(ctx.logs.all().map(row => row.msg)).toContain("Player plugin loaded");
});`
	case "v2-basic":
		src = `beeplayer.state.createStore("demo", {ready: true});`
		tests = `test("user starts the plugin", async ctx => {
  await ctx.activate();
  expect(ctx.state.get("demo", "ready")).toBe(true);
});`
	case "v2-welcome-page":
		m.Permissions = []string{plugin.PermissionUISlots}
		m.Contributes.WelcomeNav = []plugin.Contribution{{ID: "discover", Title: "Discover", Route: "/discover", Surface: plugin.SurfaceSpec{Mode: "sdui", ID: "welcome.page:discover"}}}
		// Keep the development skill's example executable as a CLI template.
		for _, file := range []struct {
			path    string
			content *string
		}{{"discover.js", &src}, {"discover.test.js", &tests}} {
			data, err := skills.Files.ReadFile("beeplayer-plugin-dev/templates/" + file.path)
			if err != nil {
				return nil, err
			}
			*file.content = strings.TrimSuffix(string(data), "\n")
		}
	case "v2-osc-stage":
		m.Permissions = []string{plugin.PermissionUISlots}
		m.ActivationEvents = []string{"onPlayerOpen"}
		src = `const {button} = require("beeplayer/ui");
beeplayer.ui.mount("main.osc.right", "intro", surface => {
  surface.render(button("Intro", {onClick: "mark"}));
  surface.onAction(() => beeplayer.stage.setTimelineSegments("intro", [
    {start: 5, end: 65, label: "Opening", color: "#50C878"}
  ]));
});`
		tests = `test("user marks the intro", async ctx => {
  await ctx.activate("onPlayerOpen");
  expect(ctx.main.slot("main.osc.right").hasContribution("intro")).toBe(true);
  await ctx.renderSDUI("intro").click("mark");
  expect(ctx.stage.segments()[0].end).toBe(65);
});`
	case "v2-scraper-source":
		m.Permissions = []string{plugin.PermissionBeePlayerScraper, plugin.PermissionBeePlayerSource, plugin.PermissionNetwork}
		m.AllowedDomains = []string{"media.example.org"}
		src = `beeplayer.scraper.registerProvider({
  id: "demo-movies", name: "Demo movies", kinds: ["movie"],
  search: async query => [],
  getDetail: async request => ({title: "Example"})
});
beeplayer.source.registerProvider({
  id: "demo-source", name: "Demo source",
  list: async path => [],
  stat: async path => ({path}),
  resolveStream: async path => ({url: "https://media.example.org/demo.mp4"})
});
console.info("Providers registered");`
		tests = `test("user starts both providers", async ctx => {
  await ctx.activate();
  expect(ctx.logs.all()[0].msg).toBe("Providers registered");
});`
	case "dual-target":
		m.Permissions = []string{plugin.PermissionUISlots}
		src = `if (typeof beeplayer !== "undefined" && beeplayer.apiVersion >= 2) {
  const {text} = require("beeplayer/ui");
  beeplayer.ui.mount("main.osc.right", "live", () => text("Live"));
} else {
  iina.playlist.registerMenuItemBuilder(() => [{title: "Live"}]);
  iina.console.info("Playlist enabled");
}`
		tests = `test("user opens the BeePlayer control", async ctx => {
  await ctx.activate("onPlayerOpen");
  expect(ctx.renderSDUI("live").text()).toContain("Live");
});
test("user opens the IINA playlist", async ctx => {
  ctx.iinaOnlyMode();
  await ctx.activate("onPlayerOpen");
  expect(ctx.logs.all()[0].msg).toBe("Playlist enabled");
});`
	default:
		return nil, fmt.Errorf("unknown template %q", profile)
	}
	files[m.Entry] = src + "\n"
	files["tests/plugin.test.js"] = tests + "\n"
	return files, nil
}
