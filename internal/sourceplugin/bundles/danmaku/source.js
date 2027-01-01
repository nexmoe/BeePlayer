const api = "https://api.bilibili.com";
const headers = {Referer: "https://www.bilibili.com/", "User-Agent": "Mozilla/5.0"};
const numeric = value => /^[1-9]\d{0,14}$/.test(String(value)) ? String(value) : "";
const fail = key => { throw new Error(beeplayer.i18n.t(key)); };

async function get(path, params) {
  try {
    return await beeplayer.http.get(api + path, {params, headers, timeoutMs: 4500});
  } catch {
    fail("failed");
  }
}

async function json(path, params) {
  const {data} = await get(path, params);
  if (!data || data.code !== 0) fail("failed");
  return data.result || data.data || {};
}

function decode(text) {
  return text.replace(/&(#x[0-9a-f]{1,6}|#\d{1,7}|lt|gt|amp|quot|apos);/gi, (_, key) => {
    if (key[0] !== "#") return ({lt:"<", gt:">", amp:"&", quot:'"', apos:"'"})[key.toLowerCase()];
    const code = key[1].toLowerCase() === "x" ? parseInt(key.slice(2), 16) : Number(key.slice(1));
    return code <= 0x10ffff && !(code >= 0xd800 && code <= 0xdfff) ? String.fromCodePoint(code) : "";
  }).replace(/[\u0000-\u001f]+/g, " ").trim();
}

// Parse only Bilibili's plain-text <d> records. Do not interpret DTDs,
// scripted comments, advanced motion descriptions, HTML or external resources.
function parseXML(xml) {
  if (typeof xml !== "string" || xml.length > 4 * 1024 * 1024 || !/<i(?:\s[^>]*)?>/.test(xml)) fail("invalidXML");
  const record = /<d\s+p=["']([^"'<>]+)["'][^<>]*>([^<]*)<\/d>/g;
  const rows = [];
  let m;
  while (rows.length < 10000 && (m = record.exec(xml))) {
    const [stamp, type, , rgb] = m[1].split(",");
    if (!/^\d{1,7}(?:\.\d+)?$/.test(stamp) || !/^[1-6]$/.test(type)) continue;
    const text = decode(m[2].slice(0, 500));
    if (!text) continue;
    const color = /^\d{1,8}$/.test(rgb) && Number(rgb) <= 0xffffff
      ? "#" + Number(rgb).toString(16).padStart(6, "0") : "#ffffff";
    rows.push({time: Number(stamp), text, color, mode: type === "5" ? "top" : type === "4" ? "bottom" : "scroll"});
  }
  return rows.sort((a,b) => a.time - b.time);
}

// Only use a public identifier as the initial field. Do not send paths,
// query strings, signed URLs or private media titles automatically.
function publicID(text) {
  const value = String(text || "");
  const id = /(?:^|[^a-z0-9])(BV[a-z0-9]{10}|(?:av|ep|ss)[1-9]\d{0,14})(?![a-z0-9])/i.exec(value);
  if (!id) return "";
  const page = /[?&]p=([1-9]\d{0,4})(?:&|#|$)/.exec(value);
  return id[1] + (page ? "?p=" + page[1] : "");
}

async function match(query) {
  const input = String(query.url || query.bvid || (query.cid && "cid:" + query.cid) || query.title || "").trim();
  if (!input) fail("empty");
  const cid = /^cid[:： ](\d+)$/i.exec(input);
  if (cid && numeric(cid[1])) return {cid: cid[1], title: "CID " + cid[1], parts: []};
  const id = publicID(input);
  if (!id) {
    if (/[:/\\]|^[a-z]{2}\d{4,}$|^BV[0-9a-z]+$/i.test(input) || input.length > 100) fail("invalid");
    const data = await json("/x/web-interface/search/type", {search_type: "video", keyword: input});
    const videos = (data.result || []).slice(0, 20).filter(v => /^BV[a-zA-Z0-9]{10}$/.test(v.bvid))
      .map(v => ({value: v.bvid, label: decode(String(v.title || v.bvid).replace(/<[^>]+>/g, ""))}));
    if (!videos.length) fail("noResults");
    return {videos};
  }
  const [video, page] = id.split("?p=");
  const kind = video.slice(0,2).toLowerCase(), code = video.slice(2);
  const pgc = kind === "ss" || kind === "ep";
  const data = pgc
    ? await json("/pgc/view/web/season", kind === "ss" ? {season_id: code} : {ep_id: code})
    : await json("/x/web-interface/view", kind === "bv" ? {bvid: "BV" + code} : {aid: code});
  const parts = (pgc ? data.episodes || [] : data.pages || []).filter(row => numeric(row.cid)).map(row => ({
    value: String(row.cid),
    label: pgc ? [row.title, row.long_title].filter(Boolean).join(" · ") : ["P" + row.page, row.part].filter(Boolean).join(" · "),
    selected: pgc ? kind === "ep" && String(row.ep_id || row.id) === code : Number(row.page) === Number(page || 1),
  }));
  if (!parts.length) fail("noResults");
  const chosen = parts.find(part => part.selected);
  if (!chosen && (kind === "ep" || page)) fail("noResults");
  return {title: data.title || video, cid: (chosen || parts[0]).value, parts};
}

async function fetch({cid}) {
  if (!numeric(cid)) fail("invalid");
  const {text} = await get("/x/v1/dm/list.so", {oid: String(cid)});
  return parseXML(text);
}

module.exports = {match, fetch, parseXML, publicID};
