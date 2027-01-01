// Adapters consume public metadata only. Never copy a feed's playback URLs,
// user comments, or signed purchase links to a catalog card.
const doubanBase = "https://m.douban.com/rexxar/api/v2/";
const doubanHeaders = { Referer: "https://m.douban.com/movie/", "User-Agent": "Mozilla/5.0" };
const bangumiHeaders = { "User-Agent": "nexmoe/BeePlayer-HomeCharts/1.0 (https://github.com/nexmoe/BeePlayer)" };

function text(value, length = 240) {
  if (typeof value !== "string") return "";
  return Array.from(value.replace(/[\x00-\x1f\x7f-\x9f]/g, " ").trim())
    .slice(0, length)
    .join("");
}
function names(values) {
  return Array.isArray(values)
    ? values
        .map((v) => text(v?.name || v, 64))
        .filter(Boolean)
        .slice(0, 30)
    : [];
}
function image(url) {
  if (typeof url !== "string" || !/^https?:\/\/(?:[\w-]+\.(?:doubanio|mzstatic)\.com|lain\.bgm\.tv)\//i.test(url))
    return "";
  return url.replace(/^http:/i, "https:");
}
function card(platform, id, type, title, date, opts) {
  title = text(title);
  if (!title || !/^[1-9]\d{0,15}$/.test(id) || !["movie", "tv"].includes(type)) return null;
  const year = Number(/^\d{4}/.exec(String(date))?.[0]) || 0;
  return {
    id: platform + ":" + type + ":" + id,
    title,
    year,
    mediaKind: type === "movie" ? "movie" : "series",
    externalIds: { [platform.startsWith("apple:") ? "itunes" : platform]: String(id) },
    ...opts,
  };
}
function distinct(rows) {
  const seen = new Set();
  return rows.filter((row) => {
    if (!row || seen.has(row.id)) return false;
    seen.add(row.id);
    return true;
  });
}
function score(value) {
  const n = Number(value);
  return n > 0 && n <= 10 ? n : 0;
}

function doubanCard(item, fallback) {
  if (!item) return null;
  const kind = item.type || fallback;
  const parts = text(item.card_subtitle)
    .replace(/^(电影|电视剧)\s*\/\s*/, "")
    .split(/\s*\/\s*/);
  const cover = item.cover;
  const poster =
    cover?.image?.large?.url || item.pic?.large || item.pic?.normal || item.cover_url || cover?.url || cover;
  const result = card("douban", item.id, kind, item.title, item.year || parts[0], {
    originalTitle: text(item.original_title),
    overview: text(item.intro, 6000),
    countries: names(item.countries || parts[1]?.split(/\s+/)),
    genres: names(item.genres || parts[2]?.split(/\s+/)),
    directors: names(item.directors),
    cast: names(item.actors),
    rating: score(item.rating?.value || item.rate),
    artworkUrl: image(poster),
    backdropUrl: image(item.photos?.[0]?.image?.large?.url || item.photos?.[0]),
  });
  if (!result || result.year < 1880 || result.year > new Date().getFullYear()) return null;
  const imdb = item.imdb || item.imdb_id;
  if (/^tt\d+$/i.test(imdb)) result.externalIds.imdb = imdb.toLowerCase();
  return result;
}
const douban = {
  request(spec, start) {
    return [doubanBase + "subject_collection/" + spec.collection + "/items", { start, count: 30 }, doubanHeaders];
  },
  list(data, spec, start) {
    const rows = data?.subject_collection_items;
    if (
      !Array.isArray(rows) ||
      data.code ||
      data.banned ||
      (data.subject_collection && data.subject_collection.id !== spec.collection)
    )
      throw Error("Invalid Douban collection");
    const items = distinct(
      rows.map((row) => (row?.type && spec.type && row.type !== spec.type ? null : doubanCard(row, spec.type))),
    );
    const end = start + rows.length;
    const more = data.total == null ? rows.length === 30 : end < data.total;
    if (!rows.length && more) throw Error("Incomplete Douban collection");
    return { items, nextStart: more ? end : 0 };
  },
  lookup(market, type, id) {
    return [doubanBase + type + "/" + id, {}, doubanHeaders];
  },
  detail(data, market, type) {
    return doubanCard(data, type);
  },
};

function appleCard(row, market, type) {
  if (!row) return null;
  const tv = type === "tv";
  const id = row.id?.attributes?.["im:id"] || (tv ? row.collectionId : row.trackId);
  const title = row["im:name"]?.label || (tv ? row.collectionName : row.trackName);
  const artist = row["im:artist"]?.label || row.artistName;
  const images = row["im:image"];
  const artwork = images?.[images.length - 1]?.label || row.artworkUrl100;
  return card(
    "apple:" + market,
    id,
    type,
    text(title).replace(/\s*\((?:字幕|吹替)(?:版|\/吹替)?\)$/, ""),
    row["im:releaseDate"]?.label || row.releaseDate,
    {
      overview: text(row.summary?.label || row.longDescription || row.description, 6000),
      originalTitle: tv ? text(artist) : "",
      directors: tv ? [] : names([artist]),
      genres: names([row.category?.attributes?.label || row.primaryGenreName]),
      // RSS uses a 170px thumbnail. Ask the same image service for a
      // proportional poster that can also be displayed on the detail page.
      artworkUrl: image(artwork).replace(/\/\d+x\d+bb\.(?:jpg|png)$/i, "/600x600bb.jpg"),
    },
  );
}
const apple = {
  request(spec) {
    const feed = spec.type === "tv" ? "toptvseasons" : "topmovies";
    const genre = spec.genre ? "/genre=" + spec.genre : "";
    return ["https://itunes.apple.com/" + spec.market + "/rss/" + feed + "/limit=50" + genre + "/json"];
  },
  list(data, spec) {
    if (!data?.feed || typeof data.feed !== "object") throw Error("Invalid Apple feed");
    const entry = data.feed.entry || [];
    const rows = Array.isArray(entry) ? entry : [entry];
    return { items: distinct(rows.map((row) => appleCard(row, spec.market, spec.type))) };
  },
  lookup(market, type, id) {
    return ["https://itunes.apple.com/lookup", { country: market, id }];
  },
  detail(data, market, type) {
    return appleCard(data?.results?.[0], market, type);
  },
};

function animeCard(row, language) {
  if (row?.type !== 2) return null;
  const title = /^zh/i.test(language) ? row.name_cn || row.name : row.name || row.name_cn;
  return card("bangumi", row.id, "tv", title, row.air_date || row.date, {
    originalTitle: text(row.name),
    overview: text(row.summary, 6000),
    rating: score(row.rating?.score),
    artworkUrl: image(row.images?.large || row.images?.common),
  });
}
const bangumi = {
  request() {
    return ["https://api.bgm.tv/calendar", {}, bangumiHeaders];
  },
  list(days, spec, start, language) {
    if (!Array.isArray(days)) throw Error("Invalid Bangumi calendar");
    const rows = days.flatMap((day) => (Array.isArray(day?.items) ? day.items : []));
    const watching = (row) => Number(row?.collection?.doing) || 0;
    rows.sort((a, b) => watching(b) - watching(a));
    return { items: distinct(rows.map((row) => animeCard(row, language))) };
  },
  lookup(market, type, id) {
    return ["https://api.bgm.tv/v0/subjects/" + id, {}, bangumiHeaders];
  },
  detail(data, market, type, language) {
    return animeCard(data, language);
  },
};
module.exports = { douban, apple, bangumi };
