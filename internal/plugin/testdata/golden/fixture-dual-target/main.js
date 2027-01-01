if (typeof beeplayer !== "undefined" && beeplayer.apiVersion >= 2) {
  const { row, text } = require("beeplayer/ui");
  beeplayer.ui.render("main.osc.right", row({}, [text("Live")]));
  globalThis.golden = "enhanced";
} else {
  beeplayer.playlist.registerMenuItemBuilder(() => [{ title: "Live" }]);
  globalThis.golden = "legacy";
}
