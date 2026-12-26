package testharness

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGolden(t *testing.T) {
	// Given the six shipping plugin fixtures and plugin-side test scripts.
	cases := map[string]string{
		"sdui-fullwindow": `await ctx.activate("onWelcomeOpen");
 expect(ctx.welcome.slot("welcome.sidebar.nav").hasContribution("discover")).toBe(true);
 expect(ctx.main.slot("main.osc.right").hasContribution("play")).toBe(true);
 const tree=await ctx.renderSDUI("welcome.page:discover");
 expect(tree.findAll({type:"heading"})).toHaveLength(1);
 expect(tree.findAll(n=>n.type==="button")[0].props.label).toBe("Refresh");
 expect(tree.text()).toContain("Discover");
 const ev=await tree.click({action:"refresh"});
 expect(ctx.state.use("discover").get("count")).toBe(1);
 expect(ctx.logs.all().some(r=>r.traceId===ev.traceId&&r.msg==="refreshed")).toBeTruthy();`,
		"stage-danmaku":  `await ctx.activate("onPlayerOpen");expect(ctx.stage.comments()).toHaveLength(1000);expect(ctx.stage.segments()[0].start).toBe(5)`,
		"webview-bridge": `await ctx.activate("onRoute:/bridge");expect(ctx.state.get("bridge","visits")).toBe(1)`,
		"iina-legacy":    `await ctx.activate("onPlayerOpen");expect(ctx.eval("golden")).toBe("legacy");expect(ctx.eval("iina.standaloneWindow.isOpen()")).toBeTruthy()`,
		"dual-target":    `await ctx.activate();expect(ctx.eval("golden")).toBe("enhanced");expect(ctx.renderSDUI("main.osc.right").text()).toContain("Live")`,
		"hostile-chaos":  `await ctx.activate();expect(ctx.eval("golden")).toBe("hostile")`,
	}
	start := time.Now()
	for name, body := range cases {
		t.Run("user runs "+name, func(t *testing.T) {
			// When the suite runs in a clean copy of the bundle.
			dir := t.TempDir()
			if err := os.CopyFS(dir, os.DirFS(filepath.Join("../testdata/golden", "fixture-"+name))); err != nil {
				t.Fatal(err)
			}
			src := `test("user exercises ` + name + `",async ctx=>{` + body + `;expect(ctx.logs.errors()).toHaveLength(0)})`
			want := 1
			if name == "dual-target" {
				src += `;test("user activates legacy mode",async ctx=>{ctx.iinaOnlyMode();await ctx.activate();expect(ctx.eval("golden")).toBe("legacy");expect(ctx.eval("typeof beeplayer")).toBe("undefined")})`
				want++
			}
			if err := os.WriteFile(filepath.Join(dir, "case.js"), []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
			r, err := Run(dir, Options{Files: []string{"case.js"}})
			// Then the profile-specific assertions and error gate both pass.
			if err != nil || r.Passed != want || r.Failed != 0 {
				t.Fatalf("%+v %v", r, err)
			}
		})
	}
	elapsed := time.Since(start)
	t.Log(elapsed)
	if elapsed >= 500*time.Millisecond {
		t.Errorf("golden suite took %s", elapsed)
	}
}

func TestRunner(t *testing.T) {
	t.Run("user tests data, playback, actions and asynchronous failure isolation", func(t *testing.T) {
		// Given a bundle whose UI loads a mocked response and dispatches an asynchronous action.
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "tests"), 0700); err != nil {
			t.Fatal(err)
		}
		for name, data := range map[string]string{
			"Info.json": `{"name":"demo","identifier":"org.demo","version":"1","author":{"name":"tester"},"entry":"main.js","beeplayerApiVersion":2,"permissions":["ui-slots","library-read","beeplayer-source","playback-read","playback-control","network-request"],"allowedDomains":["demo.invalid"]}`,
			"main.js": `const {button} = require("beeplayer/ui");
 const store=beeplayer.state.createStore("demo", {visits:0});
 beeplayer.ui.registerSurface("welcome.page:demo",surface=>{
   surface.render(button("Fetch",{key:"fetch",onClick:"fetch"}));
   surface.onAction(async () => {
    const resp=await iina.http.get("https://demo.invalid");
    store.set("visits",resp.data.count);
    store.set("title",beeplayer.library.getDetail("movie").title);
    store.set("path",beeplayer.vfs.list()[0].path);
    beeplayer.player.seekTo(23);
    surface.patch([{op:"setProps",targetKey:"fetch",props:{label:"Fetched"}}]);
    surface.navigate("/movie");
   });
 });`,
			"tests/demo.test.js": `test("user fetches data",async ctx=>{
 ctx.http.mock("GET","https://demo.invalid",{status:200,json:{count:3}});
 ctx.library.seed([{id:"movie",title:"Film"}]);ctx.vfs.seed([{path:"a.mp4"}]);
 await ctx.activate();
 const page=ctx.renderSDUI("welcome.page:demo");
 await page.click("fetch");
 expect(page.text()).toContain("Fetched");
 expect(ctx.state.get("demo")).toEqual({title:"Film",path:"a.mp4",visits:3});
 expect(ctx.welcome.routes()).toEqual(["/movie"]);
 expect(ctx.player.snapshot()["time-pos"]).toBeGreaterThan(22);
 expect(ctx.logs.errors().length).toBeFalsy();
});
test("user catches a rejection",async ctx=>{await Promise.reject(Error("rejected"))});
test("user sees fresh state",async ctx=>{await ctx.activate();expect(ctx.state.get("demo.visits")).toBe(0)});
test("user sees logged faults",async ctx=>{await ctx.activate();ctx.eval('console.error("fault")')});`,
		} {
			if e := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); e != nil {
				t.Fatal(e)
			}
		}
		// When all cases run, then one rejection and one error log fail separately.
		r, e := Run(dir, Options{})
		if e != nil || r.Failed != 2 || r.Passed != 2 || len(r.LogErrors) != 1 || !r.Cases[0].Passed || r.Cases[1].Passed {
			t.Fatalf("%+v %v", r, e)
		}
		r, e = Run(dir, Options{Filter: "fresh"})
		if e != nil || r.Passed != 1 || r.Failed != 0 || len(r.Cases) != 1 {
			t.Fatal(r, e)
		}
	})
}

func TestPlayerLifecycle(t *testing.T) {
	t.Run("user activates global and player entries with isolated settings", func(t *testing.T) {
		// Given a global receiver and a player entry with a playlist and settings.
		dir := t.TempDir()
		for name, content := range map[string]string{
			"Info.json": `{"name":"pair","identifier":"org.pair","version":"1","author":{"name":"a"},"entry":"player.js","globalEntry":"global.js","beeplayerApiVersion":2,"activationEvents":["onWelcomeOpen"],"permissions":["show-osd","file-system"],"preferenceDefaults":{"speed":1}}`,
			"global.js": `const store=beeplayer.state.createStore("media",{from:""});
 iina.global.onMessage("started",(data,label)=>store.set("from",label));`,
			"player.js": `iina.playlist.add(["one.mp4","two.mp4"]);iina.playlist.move(1,0);iina.playlist.play(0);
 iina.core.seekTo(3);iina.core.seek(2);iina.core.pause();iina.core.setSpeed(iina.preferences.get("speed"));
 iina.core.osd("Loaded");iina.global.postMessage("started",{});`,
			"suite.js": `test("user opens a second instance",async ctx=>{
 await ctx.activate("onStartup");
 expect(ctx.state.get("media.from")).toBeFalsy();
 await ctx.activate("onWelcomeOpen");
 ctx.settings.set("speed",2);
 await ctx.activate("onPlayerOpen");
 expect(ctx.settings.get("speed")).toBe(2);
 expect(ctx.state.get("media.from")).toBe("player-1");
 expect(ctx.player.snapshot().path).toBe("two.mp4");
 expect(ctx.player.snapshot().speed).toBe(2);
 expect(ctx.player.snapshot()["time-pos"]).toBe(5);
 expect(ctx.eval("iina.mpv.getFlag('pause')")).toBe(true);
 expect(ctx.eval("iina.mpv.getNumber('speed')")).toBe(2);
 expect(ctx.eval("iina.mpv.getString('osd')")).toBe("Loaded");
 expect(ctx.eval("iina.playlist.count()")).toBe(2);
 });`,
		} {
			if e := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); e != nil {
				t.Fatal(e)
			}
		}
		// When the suite activates the player after Welcome, then both entries communicate.
		r, e := Run(dir, Options{Files: []string{"suite.js"}})
		if e != nil || r.Passed != 1 {
			t.Fatal(r, e)
		}
	})
}
