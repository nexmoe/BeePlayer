import { column, heading, button } from "beeplayer/ui";
beeplayer.ui.registerSurface("welcome.page:discover", (surface, ctx) => {
  const store = beeplayer.state.createStore("discover", {count:0});
  const render = () => surface.render(column({gap:8}, [
    heading("Discover", {level:2}), button("Refresh", {onClick:"refresh"})
  ]));
  surface.onAction(event => {
    if (event.action === "refresh") {
      store.set("count", store.get("count") + 1);
      console.info("refreshed");
    }
  });
  render();
  return store.subscribe("count", render);
});
globalThis.golden = "sdui";
