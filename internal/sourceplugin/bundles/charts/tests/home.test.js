// Surface: Home / native catalog slots, including updates from plugin settings.
function home(ctx) {
  return ctx.eval(`(() => {
    const sources = beeplayer.vfs.list();
    const p = sources[sources.length - 1];
    return [p.multiInstance === true, p.scan, p.library.layout.preset,
      p.library.layout.slots["welcome.home.sections"].map(s => [s.category,s.label,s.presentation]),
      p.library.catalog.categories];
  })()`);
}

test("user sees regional charts on Home without adding a playback source", async (ctx) => {
  // Given an English installation with only this plugin enabled.
  await ctx.activate();
  // When the user opens Home.
  const layout = home(ctx);
  // Then US movie and TV charts appear, without library tabs or a scan.
  expect(layout).toEqual([
    false,
    false,
    "empty",
    [
      ["category:apple-us-movies", "Apple · Top Movies (US)", "ranking"],
      ["category:apple-us-tv", "Apple · Top TV Seasons (US)", "ranking"],
      ["category:apple-us-action", "Apple · Action & Adventure (US)", "ranking"],
    ],
    ["category:apple-us-movies", "category:apple-us-tv", "category:apple-us-action"],
  ]);
});

test("user mixes regional and custom charts, then removes all of them", async (ctx) => {
  // Given a mix of new presets and earlier two-field Douban links.
  await ctx.activate();
  const text = [
    "apple-kr-movies | Korea | shelf",
    "https://m.douban.com/subject_collection/friends/?src=h | Top | Picks",
    "bangumi-airing",
    "tv_hot",
    "friends | Duplicate",
    "https://other.example/subject_collection/fake",
  ].join("\n");
  // When the user saves a new order and later hides every chart.
  ctx.eval("beeplayer.preferences.set('homeCharts', " + JSON.stringify(text) + ")");
  const selected = home(ctx);
  ctx.eval("beeplayer.preferences.set('homeCharts', '')");
  // Then the order, names and display styles are respected, including the empty selection.
  expect(selected[3]).toEqual([
    ["category:apple-kr-movies", "Korea", "shelf"],
    ["category:db-friends", "Top | Picks", "ranking"],
    ["category:bangumi-airing", "Bangumi · Airing Anime", "ranking"],
    ["category:trending", "Douban · Trending TV", "ranking"],
  ]);
  expect(home(ctx)[3]).toEqual([]);
});

test("user switches the Home language, keeps edits, and resets to Korean recommendations", async (ctx) => {
  // Given an installation with the Chinese defaults.
  ctx.app.setLocale("zh-Hans");
  await ctx.activate();
  const zh = home(ctx)[3];
  // When the user switches languages, edits a display name and later resets the list.
  ctx.app.setLocale("ja-JP");
  const ja = home(ctx)[3];
  ctx.settings.set("homeCharts", "tv_hot | My TV | shelf\napple-jp-movies |  | ranking");
  ctx.app.setLocale("ko-KR");
  const edited = home(ctx)[3];
  ctx.settings.set("homeCharts", "$t:defaults");
  // Then localized defaults change, and edits survive until the explicit reset.
  expect(zh.length).toBe(11);
  expect(zh[0]).toEqual(["category:trending", "最近热播", "ranking"]);
  expect(ja[0]).toEqual(["category:bangumi-airing", "Bangumi · 放送中アニメ", "ranking"]);
  expect(edited).toEqual([
    ["category:trending", "My TV", "shelf"],
    ["category:apple-jp-movies", "Apple · 일본 인기 영화", "ranking"],
  ]);
  expect(home(ctx)[3][0]).toEqual(["category:apple-kr-movies", "Apple · 한국 인기 영화", "ranking"]);
});
