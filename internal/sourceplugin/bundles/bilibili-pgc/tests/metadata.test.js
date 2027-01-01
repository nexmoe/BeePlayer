test("public results preserve season IDs and map details and episodes", async ctx => {
  const base = "https://api.bilibili.com";
  ctx.http.mock("GET", base + "/x/web-interface/search/type", {
    json: { code: 0, data: { result: [
      { season_id: 123, season_type: 4, title: "<em>国产动画</em>", pubtime: 1704067200, cover: "//i0.hdslb.com/poster.jpg" },
      { season_id: 124, season_type: 2, title: "电影" },
    ] } },
  });
  ctx.http.mock("GET", base + "/pgc/view/web/season", {
    json: { code: 0, result: {
      season_id: 123, title: "国产动画", season_title: "第二季",
      publish: { pub_time: "2024-01-01 00:00:00" }, rating: { score: 8.9 },
      areas: [{ name: "中国大陆" }], styles: ["动画"],
      episodes: [{ title: "1", long_title: "初遇", duration: 1500000, cover: "http://i1.hdslb.com/still.jpg" },
        { title: "PV", long_title: "预告" }],
    } },
  });
  await ctx.activate();
  ctx.eval(`(async () => {
    const scraper = require("./main.js");
    const matches = await scraper.search({ title: "国产动画", kind: "series" });
    const detail = await scraper.getDetail(matches[0]);
    const episodes = await scraper.getSeason({ externalId: detail.externalId, season: 2 });
    globalThis.result = [matches.map(m => [m.externalId, m.title, m.posterUrl]),
      [detail.year, detail.rating, detail.countries[0]], episodes.map(e => [e.episode, e.title, e.runtimeSec, e.stillUrl])];
  })().catch(error => { globalThis.result = String(error); }); void 0`);
  expect(ctx.eval("globalThis.result")).toEqual([
    [["123", "国产动画", "https://i0.hdslb.com/poster.jpg"]],
    [2024, 8.9, "中国大陆"],
    [[1, "初遇", 1500, "https://i1.hdslb.com/still.jpg"]],
  ]);
});
