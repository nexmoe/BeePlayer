const api = "https://api.bilibili.com";
const headers = { Referer: "https://www.bilibili.com/", "User-Agent": "Mozilla/5.0" };

async function get(path, params) {
  const { data } = await beeplayer.http.get(api + path, { params, headers, timeoutMs: 4500 });
  if (!data || data.code !== 0) throw new Error(beeplayer.i18n.t("apiError"));
  return data.result || data.data;
}

function text(value) {
  return String(value ?? "").replace(/<[^>]*>/g, "").replace(/&(?:amp|lt|gt|quot|#39);/g, entity =>
    ({ "&amp;": "&", "&lt;": "<", "&gt;": ">", "&quot;": '"', "&#39;": "'" })[entity]).trim();
}

function cover(value) {
  const match = /^(?:https?:)?\/\/(i[0-9]\.hdslb\.com\/[^\s?#]+)(?:\?[^\s#]*)?$/i.exec(String(value || ""));
  return match ? "https://" + match[1] : "";
}

function timestamp(value) {
  const seconds = Number(value);
  return seconds > 0 && seconds < 4e9
    ? new Date((seconds + 8 * 3600) * 1000).toISOString().slice(0, 10)
    : "";
}

function id(value) {
  const raw = String(value || "");
  return /^[1-9]\d{0,14}$/.test(raw) ? raw : "";
}

function candidate(row, title, date, overview) {
  return {
    externalId: id(row.season_id),
    title: text(title),
    year: /^\d{4}-/.test(date) ? Number(date.slice(0, 4)) : 0,
    posterUrl: cover(row.cover),
    overview: text(overview),
  };
}

async function season(externalId) {
  const seasonId = id(externalId);
  if (!seasonId) throw new Error(beeplayer.i18n.t("invalidID"));
  const row = await get("/pgc/view/web/season", { season_id: seasonId });
  if (!row || id(row.season_id) !== seasonId) throw new Error(beeplayer.i18n.t("unavailable"));
  return row;
}

const scraper = {
  id: "bilibili-pgc",
  name: beeplayer.i18n.t("name"),
  kinds: ["series", "movie"],
  async search({ title, kind }) {
    const keyword = String(title || "").trim();
    if (!keyword) return [];
    const movie = kind === "movie";
    const types = movie ? ["media_ft"] : ["media_bangumi", "media_ft"];
    const responses = await Promise.allSettled(types.map(search_type =>
      get("/x/web-interface/search/type", { search_type, keyword })));
    if (responses.every(result => result.status === "rejected")) throw responses[0].reason;
    const seen = new Set(), matches = [];
    for (const result of responses) {
      if (result.status !== "fulfilled") continue;
      for (const row of result.value?.result || []) {
        if ((Number(row.season_type) === 2) !== movie) continue;
        const item = candidate(row, row.title, timestamp(row.pubtime), row.desc);
        if (!item.externalId || !item.title || seen.has(item.externalId)) continue;
        seen.add(item.externalId);
        matches.push(item);
        if (matches.length === 16) return matches;
      }
    }
    return matches;
  },
  async getDetail({ externalId }) {
    const row = await season(externalId);
    return {
      ...candidate(row, row.title || row.season_title, String(row.publish?.pub_time || ""), row.evaluate),
      rating: row.rating?.score || 0,
      countries: (row.areas || []).map(area => text(area.name)).filter(Boolean),
      genres: (row.styles || []).map(text).filter(Boolean),
      externalIds: { "bilibili-pgc": id(row.season_id) },
    };
  },
  async getSeason({ externalId, season: number }) {
    const row = await season(externalId);
    const suffix = /第([一二三四五六七八九十]|\d+)季/.exec(row.season_title || row.title || "");
    const seasonNumber = suffix ? Number(suffix[1]) || "一二三四五六七八九十".indexOf(suffix[1]) + 1 : 1;
    if (number !== 1 && number !== seasonNumber) return [];
    return (row.episodes || []).flatMap(ep => {
      if (!/^[1-9]\d{0,3}$/.test(String(ep.title))) return [];
      return [{
        episode: Number(ep.title), title: text(ep.long_title),
        airDate: timestamp(ep.pub_time), runtimeSec: Number(ep.duration || 0) / 1000,
        stillUrl: cover(ep.cover),
      }];
    });
  },
};
beeplayer.scraper.registerProvider(scraper);
module.exports = scraper;
