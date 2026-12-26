const modules = "core event http global console preferences file mpv input playlist menu subtitle utils ws overlay sidebar standaloneWindow".split(" ");
if (!modules.every(key => iina[key]) || typeof iina.http.xmlrpc !== "function") throw Error("incomplete IINA API");
iina.playlist.registerMenuItemBuilder(index => [{title: "Track " + index}]);
iina.event.on("iina.window-loaded", () => {
  iina.overlay.loadFile("overlay.html");
  iina.overlay.setOpacity(0.75);
  iina.overlay.setClickable(false);
  iina.standaloneWindow.open({title:"Notes"});
});
if (iina.global.getLabel()) iina.mpv.addHook("on_load", 0, () => {});
globalThis.golden = "legacy";
