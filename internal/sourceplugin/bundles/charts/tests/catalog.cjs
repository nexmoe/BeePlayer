// Surface: Catalog v1. Fixed protocol samples cover changing feeds, malformed
// rows and pagination boundaries that cannot be reproduced reliably live.
const { test } = require("node:test");
const assert = require("node:assert/strict");
const {
  preferenceDefaults: { chartPresets },
} = require("../Info.json");
const { selection, page, position } = require("../charts.js");
const { douban, apple, bangumi } = require("../platforms.js");

for (const [locale, ids] of Object.entries({
  en: ["apple-us-movies", "apple-us-tv", "apple-us-action"],
  ja: ["bangumi-airing", "apple-jp-anime", "apple-jp-movies"],
  ko: ["apple-kr-movies", "apple-kr-drama", "apple-kr-action"],
  zh: [
    "trending",
    "nowplaying",
    "db-movie_real_time_hotest",
    "animehot",
    "db-tv_variety_show",
    "db-tv_domestic",
    "db-tv_korean",
    "db-tv_american",
    "db-movie_weekly_best",
    "db-tv_chinese_best_weekly",
    "db-tv_global_best_weekly",
  ],
}))
  test("user gets a regional lineup in " + locale, () => {
    // Given the language's published chart choices.
    const messages = require("../locales/" + locale + ".json");
    // When opening Home before any customization.
    const charts = selection(messages.defaults, chartPresets, messages);
    // Then the expected platforms and order appear, with localized labels for every available preset.
    assert.deepEqual(
      charts.map((c) => c.id),
      ids,
    );
    assert.deepEqual(Object.keys(messages).sort(), Object.keys(require("../locales/en.json")).sort());
    for (const [key, value] of Object.entries(messages)) assert.match(value, /\S/, key);
    for (const p of chartPresets) assert.ok(Object.hasOwn(messages, p.label.slice(3)), p.label);
  });

test("user can keep old chart links, styles and names without accepting duplicate or unsafe imports", () => {
  // Given a list with legacy links, bad labels, duplicates and a mix of platforms.
  const lines = [
    "tv_hot | My | TV | shelf",
    "https://m.douban.com/subject_collection/movie_showing/?ref=1 | Theater",
    "tv_hot",
    "apple-kr-drama | My dramas",
    "bad | \x01",
    "long | " + "a".repeat(65),
    "https://evil.example/tv_hot",
    "",
  ];
  // When the user imports it in Japanese.
  const list = selection(lines.join("\n"), chartPresets, require("../locales/ja.json"));
  // Then only valid distinct rows appear, in order, up to the advertised limit.
  assert.deepEqual(
    list.map((c) => [c.id, c.label, c.presentation]),
    [
      ["trending", "My | TV", "shelf"],
      ["nowplaying", "Theater", "ranking"],
      ["apple-kr-drama", "My dramas", "ranking"],
    ],
  );
  assert.equal(selection(Array.from({ length: 60 }, (_, i) => "list" + i).join("\n"), chartPresets, {}).length, 55);
  assert.deepEqual(selection("", chartPresets, {}), []);
});

test("user expands a five-title preview without skipping or reordering Douban entries", () => {
  // Given a paginated upstream collection with duplicates, an invalid date and a movie among TV shows.
  const spec = chartPresets[0];
  const rows = Array.from({ length: 27 }, (_, i) => ({
    id: String(100 - i),
    type: "tv",
    title: "Show " + i,
    year: "2023",
  }));
  const raw = {
    subject_collection: { id: "tv_hot" },
    subject_collection_items: [rows[0], { ...rows[0], year: "2999" }, { ...rows[0], type: "movie" }, ...rows],
    total: 32,
  };
  // When expanding and continuing with a larger page size.
  const batch = douban.list(raw, spec, 0);
  const read = (limit, cursor) => page(batch, spec.id, position(spec.id, cursor), limit);
  const a = read(5),
    b = read(20, a.nextCursor),
    c = read(20, b.nextCursor);
  // Then order is preserved, the next fetch starts at the upstream offset, and foreign cursors or collections fail.
  assert.deepEqual([a.items.length, b.items.length, c.items.length], [5, 20, 2]);
  assert.deepEqual(
    [...a.items, ...b.items, ...c.items].map((r) => r.externalIds.douban),
    rows.map((r) => r.id),
  );
  assert.equal(position(spec.id, c.nextCursor).start, 30);
  assert.throws(() => position("nowplaying", a.nextCursor));
  assert.throws(() => douban.list(raw, { collection: "other" }, 0));
  assert.throws(() => douban.list({ code: 1287 }, spec, 0));
  assert.deepEqual(douban.list({ subject_collection_items: [] }, spec, 0).items, []);
});

test("user sees the correct store's movie and TV season and can reopen them from stable IDs", () => {
  // Given Apple RSS and lookup records for a Japanese film and a US TV season.
  const film = {
    "im:name": { label: "君の名は。 (字幕/吹替)" },
    "im:releaseDate": { label: "2016-08-26" },
    id: { attributes: { "im:id": "101" } },
    "im:artist": { label: "新海誠" },
    "im:image": [{ label: "https://is1-ssl.mzstatic.com/image/thumb/poster/115x170bb.png" }],
  };
  const season = { ...film, "im:name": { label: "Example, Season 2" }, "im:artist": { label: "Example" } };
  // When opening both charts and later returning to their details.
  const list = (market, type, entry) => apple.list({ feed: { entry } }, { market, type }).items[0];
  const a = list("jp", "movie", [film]),
    b = list("us", "tv", season);
  // Then localized titles, kind, identity and artwork survive a cold lookup.
  assert.deepEqual(
    [a.title, a.year, a.directors, a.mediaKind, a.artworkUrl],
    ["君の名は。", 2016, ["新海誠"], "movie", "https://is1-ssl.mzstatic.com/image/thumb/poster/600x600bb.jpg"],
  );
  assert.deepEqual([b.title, b.originalTitle, b.mediaKind], ["Example, Season 2", "Example", "series"]);
  assert.notEqual(a.id, b.id);
  assert.equal(a.externalIds.itunes, "101");
  assert.equal(
    apple.detail({ results: [{ trackId: 101, trackName: "君の名は。", releaseDate: "2016" }] }, "jp", "movie").id,
    a.id,
  );
  assert.equal(
    apple.detail({ results: [{ collectionId: 101, collectionName: "Example, Season 2" }] }, "us", "tv").id,
    b.id,
  );
  assert.deepEqual(apple.list({ feed: {} }, { market: "kr", type: "movie" }).items, []);
  assert.throws(() => apple.list({ error: true }, {}));
});

test("user sees airing anime ordered by watchers with names in the preferred language", () => {
  // Given Bangumi entries from different days with identical popularity and missing translations.
  const a = {
    id: 24,
    name: "原題",
    name_cn: "中文名",
    type: 2,
    air_date: "2022-01-02",
    collection: { doing: 100 },
    images: { large: "http://lain.bgm.tv/a.jpg" },
  };
  const b = { ...a, id: 25, name: "別の作品", name_cn: "", collection: { doing: 101 } };
  // When the user browses the same chart in Chinese and Japanese.
  const calendar = [{ items: [a, { ...b, type: 1 }] }, { items: [b, a] }];
  const zh = bangumi.list(calendar, {}, 0, "zh-CN"),
    ja = bangumi.list(calendar, {}, 0, "ja-JP");
  // Then only anime appear, once per work, with stable cross-language IDs.
  assert.deepEqual(
    zh.items.map((c) => c.title),
    ["別の作品", "中文名"],
  );
  assert.deepEqual(
    ja.items.map((c) => c.title),
    ["別の作品", "原題"],
  );
  assert.equal(zh.items[1].id, ja.items[1].id);
  assert.equal(zh.items[1].artworkUrl, "https://lain.bgm.tv/a.jpg");
  assert.throws(() => bangumi.list({ error: true }));
});
