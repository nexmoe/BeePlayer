const modules = "core event http global console preferences file mpv input playlist menu subtitle utils ws overlay sidebar standaloneWindow".split(" ");
if (!modules.every(key => beeplayer[key]) || typeof beeplayer.http.xmlrpc !== "function") throw Error("incomplete BeePlayer API");
beeplayer.playlist.registerMenuItemBuilder(index => [{title: "Track " + index}]);
beeplayer.event.on("beeplayer.window-loaded", () => {
  beeplayer.overlay.loadFile("overlay.html");
  beeplayer.overlay.setOpacity(0.75);
  beeplayer.overlay.setClickable(false);
  beeplayer.standaloneWindow.open({title:"Notes"});
});
if (beeplayer.global.getLabel()) beeplayer.mpv.addHook("on_load", 0, () => {});
globalThis.golden = "legacy";
