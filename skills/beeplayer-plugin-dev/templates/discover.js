const {column, heading, button} = require("beeplayer/ui");
beeplayer.ui.registerSurface("welcome.page:discover", surface => {
  const store = beeplayer.state.createStore("demo", {count: 0});
  const render = () => surface.render(column({gap: 12}, [
    heading("Discover " + store.get("count")),
    button("Refresh", {onClick: "refresh"})
  ]));
  surface.onAction(event => {
    if (event.action === "refresh") store.set("count", store.get("count") + 1);
  });
  render();
  return store.subscribe("count", render);
});
