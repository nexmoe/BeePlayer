beeplayer.state.createStore("bridge", {visits:1}, {persist:true});
beeplayer.ui.registerSurface("welcome.page:bridge", (surface, ctx) => {
  surface.onAction(ev => beeplayer.state.use("bridge").set("visits", ev.visits));
});
globalThis.golden = "bridge";
