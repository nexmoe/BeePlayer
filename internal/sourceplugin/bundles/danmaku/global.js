const source = require("./source.js");

beeplayer.danmaku.registerProvider({
  id: "bilibili-danmaku",
  name: beeplayer.i18n.t("name"),
  match: source.match,
  fetch: source.fetch,
});
