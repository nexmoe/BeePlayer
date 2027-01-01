const { agent, http, i18n, preferences } = beeplayer;
const mobileSite = "https://m.douban.com";
const mobileUserAgent = "Mozilla/5.0 (iPhone; CPU iPhone OS 16_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 Safari/604.1";
const pageSize = 20;
const movieReferer = `${mobileSite}/movie/`;
const subjectID = /^[1-9]\d{0,15}$/;
const interestStatuses = new Map([
  ["movie", ["done", "mark", "doing"]],
  ["book", ["done", "mark"]],
  ["music", ["done"]],
]);
const collections = [
  "movie_top250", "movie_hot_gaia", "movie_showing", "tv_hot", "tv_domestic",
  "tv_american", "tv_japanese", "tv_korean", "tv_animation", "tv_variety_show",
];
const paging = {
  start: { type: "integer", minimum: 0, default: 0, description: "Offset of the first record, or nextStart from the previous page." },
  count: { type: "integer", minimum: 1, maximum: pageSize, default: pageSize, description: "Maximum records to request." },
};

function configuredUserId() {
  const value = (preferences.get("userId") || "").trim();
  if (!value) throw Error(i18n.t("userId.required"));
  if (/^[a-zA-Z0-9_-]+$/.test(value)) return value;
  const profile = /^https?:\/\/(?:www\.|m\.)?douban\.com\/people\/([a-zA-Z0-9_-]+)\/?(?:[?#][^\s]*)?$/i.exec(value);
  if (profile) return profile[1];
  throw Error(i18n.t("userId.invalid"));
}

function checkPage(start, count) {
  if (!Number.isSafeInteger(start) || start < 0 || !Number.isSafeInteger(count) || count < 1 || count > pageSize) {
    throw Error(i18n.t("pagination.invalid"));
  }
}

async function get(path, params, referer = movieReferer) {
  const { data, statusCode } = await http.get(`${mobileSite}/rexxar/api/v2${path}`, {
    params,
    headers: { Referer: referer, "User-Agent": mobileUserAgent, Accept: "application/json" },
    timeoutMs: 10000,
    allowHTTPError: true,
  });
  if (statusCode !== 200) throw Error(`${i18n.t("request.failed")} (HTTP ${statusCode})`);
  if (!data || typeof data !== "object" || Array.isArray(data) || data.code || data.banned) {
    throw Error(i18n.t("response.invalid"));
  }
  return data;
}

function page(data, field, start, toItem) {
  const rows = data?.[field];
  if (!Array.isArray(rows) || !Number.isSafeInteger(data.total) || data.total < 0) {
    throw Error(i18n.t("response.invalid"));
  }
  const items = rows.map(toItem).filter(Boolean);
  // Filtered rows still consume an offset in Douban's result set.
  const next = start + rows.length;
  return { start, count: items.length, total: data.total, nextStart: rows.length && next < data.total ? next : null, items };
}

function publicInterest(record) {
  if (!record?.subject?.id || record.is_private === true) return null;
  const { subject, rating, create_time, comment, tags } = record;
  return {
    id: subject.id,
    title: subject.title,
    year: subject.year ?? null,
    url: subject.url ?? null,
    rating: rating?.value ?? null,
    markedAt: create_time ?? null,
    comment: comment ?? "",
    tags: tags ?? [],
  };
}

async function listInterests({ type, status, start = 0, count = pageSize }) {
  if (!interestStatuses.get(type)?.includes(status)) throw Error(i18n.t("interest.invalid"));
  checkPage(start, count);
  const id = configuredUserId();
  const data = await get(`/user/${id}/interests`, { type, status, start, count }, `${mobileSite}/people/${id}/interests`);
  const { items, ...pagination } = page(data, "interests", start, publicInterest);
  return { ...pagination, interests: items };
}

function subjectSummary(subject, type) {
  if (!subjectID.test(subject?.id) || typeof subject.title !== "string" || !subject.title) return null;
  const subtitle = subject.card_subtitle || null;
  return {
    id: String(subject.id),
    title: subject.title,
    type,
    year: subject.year || /^\d{4}\b/.exec(subtitle || "")?.[0] || null,
    url: `https://movie.douban.com/subject/${subject.id}/`,
    rating: subject.rating?.value ?? null,
    subtitle,
  };
}

async function listCollection({ collection, start = 0, count = pageSize }) {
  if (!collections.includes(collection)) throw Error(i18n.t("collection.invalid"));
  checkPage(start, count);
  const data = await get(`/subject_collection/${collection}/items`, { start, count });
  const type = collection.startsWith("tv_") ? "tv" : "movie";
  const result = page(data, "subject_collection_items", start, (row) => {
    const item = subjectSummary(row, type);
    return item && { ...item, rank: row.rank ?? row.rank_value ?? null };
  });
  return { collection, title: data.subject_collection?.title || data.subject_collection?.name || null, ...result };
}

async function searchSubjects({ q, start = 0, count = pageSize }) {
  const query = typeof q === "string" ? q.trim() : "";
  if (!query || query.length > 200) throw Error(i18n.t("search.invalid"));
  checkPage(start, count);
  // Douban uses type=movie for the combined movie and television category.
  const data = await get("/search/subjects", { q: query, type: "movie", start, count }, `${mobileSite}/search/`);
  return page(data.subjects, "items", start, (row) => {
    if (row?.target_type !== "movie" && row?.target_type !== "tv") return null;
    return subjectSummary(row.target, row.target_type);
  });
}

async function movieDetails({ id }) {
  if (typeof id !== "string" || !subjectID.test(id)) throw Error(i18n.t("movieId.invalid"));
  const data = await get(`/movie/${id}`, {});
  const subject = subjectSummary(data, "movie");
  if (!subject || subject.id !== id) throw Error(i18n.t("response.invalid"));
  return {
    ...subject,
    originalTitle: data.original_title || null,
    alternateTitles: data.aka || [],
    synopsis: data.intro || null,
    genres: data.genres || [],
    releaseDates: data.pubdate || (data.release_date ? [data.release_date] : []),
    countries: data.countries || [],
    languages: data.languages || [],
    durations: data.durations || [],
    directors: personNames(data.directors),
    cast: personNames(data.actors),
    ratingCount: data.rating?.count ?? null,
  };
}

function personNames(people) {
  if (!Array.isArray(people)) return [];
  return people.map((person) => person?.name).filter((name) => typeof name === "string" && name);
}

function register(name, description, properties, execute, required = []) {
  agent.registerTool({
    name,
    description,
    parameters: { type: "object", properties, required, additionalProperties: false },
    readOnly: true,
    execute,
  });
}

register("list_watched_movies", "List the configured Douban user's public watched movies, ratings and comments. Use nextStart to fetch the next page.", paging,
  ({ start, count }) => listInterests({ type: "movie", status: "done", start, count }));

register("list_interests", "List the configured Douban user's public movie, book or music records. Use nextStart to fetch the next page.", {
  type: { type: "string", enum: [...interestStatuses.keys()] },
  status: { type: "string", enum: ["done", "mark", "doing"], description: "Use done for watched, read or listened. Use mark for want to watch or read. Use doing for currently watching." },
  ...paging,
}, listInterests, ["type", "status"]);

register("list_collection", "Browse a Douban chart such as Top 250, popular or now showing movies, regional TV, animation or variety shows. Use nextStart to fetch the next page.", {
  collection: { type: "string", enum: collections, description: "Use movie_top250 for Top 250, movie_hot_gaia for popular movies, movie_showing for now showing, tv_hot for popular TV, tv_domestic for mainland Chinese TV, tv_american for US TV, tv_japanese for Japanese TV, tv_korean for Korean TV, tv_animation for animation, or tv_variety_show for variety." },
  ...paging,
}, listCollection, ["collection"]);

register("search_subjects", "Search Douban movies and TV series by title or keyword. Use nextStart to fetch the next page.", {
  q: { type: "string", maxLength: 200, description: "Title or keyword, for example 星际穿越." },
  ...paging,
}, searchSubjects, ["q"]);

register("get_movie_details", "Get the synopsis, release details, rating, directors and cast of a Douban movie.", {
  id: { type: "string", pattern: subjectID.source, description: "Douban movie subject ID, for example 1889243." },
}, movieDetails, ["id"]);
