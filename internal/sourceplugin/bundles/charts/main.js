const { selection, position, page } = require("./charts.js");
const platforms = require("./platforms.js");
const { preferences, i18n } = beeplayer;

async function read([url, params = {}, headers = {}]) {
  const response = await beeplayer.http.get(url, { params, headers, timeoutMs: 3100 });
  if (!response.data) throw Error(i18n.t("unavailable"));
  return response.data;
}

// Retain normalized pages, never the raw responses. A failure evicts only
// its own request, so retrying one chart cannot replace another chart's data.
function catalog(charts) {
  const pages = new Map(),
    cards = new Map();
  function store(map, key, value, max) {
    map.set(key, value);
    if (map.size > max) map.delete(map.keys().next().value);
  }
  async function queryCatalog(req) {
    const spec = charts.find((c) => req.category === "category:" + c.id);
    if (!spec || req.query) return { items: [] };
    const pos = position(spec.id, req.cursor);
    const language = req.language || i18n.getLocale();
    const key = [spec.id, pos.start, language].join("/");
    let cached = pages.get(key);
    if (!cached || cached.expires <= Date.now()) {
      const api = platforms[spec.platform];
      const batch = read(api.request(spec, pos.start)).then((data) => api.list(data, spec, pos.start, language));
      cached = { batch, expires: Date.now() + 300000 };
      store(pages, key, cached, 32);
      batch.catch(() => {
        if (pages.get(key) === cached) pages.delete(key);
      });
    }
    const result = page(await cached.batch, spec.id, pos, req.limit || 30);
    for (const card of result.items) store(cards, language + "/" + card.id, card, 400);
    return result;
  }
  async function getCatalogDetail(req) {
    const match = /^(douban|bangumi|apple:(us|jp|kr)):(movie|tv):([1-9]\d{0,15})$/.exec(req.id);
    if (!match) throw Error(i18n.t("unavailable"));
    const [, source, market, type, id] = match;
    const api = platforms[source.split(":")[0]];
    const language = req.language || i18n.getLocale();
    const key = language + "/" + req.id;
    let card = cards.get(key);
    // Calendar rows have no synopsis. Only fetch it when a title is opened.
    if (!card || source === "douban" || (source === "bangumi" && !card.overview)) {
      try {
        const fresh = api.detail(await read(api.lookup(market, type, id)), market, type, language);
        if (!fresh || fresh.id !== req.id) throw Error(i18n.t("unavailable"));
        card = {
          ...fresh,
          backdropUrl: fresh.backdropUrl || card?.backdropUrl || "",
          artworkUrl: fresh.artworkUrl || card?.artworkUrl || "",
        };
        store(cards, key, card, 400);
      } catch (error) {
        if (!card) throw error;
      }
    }
    // BeePlayer can still discover matching local files and online routes.
    return { card, episodes: [], unavailableReason: i18n.t("discovery") };
  }
  return { queryCatalog, getCatalogDetail };
}

let unregister, activeLocale, activeValue;
function register() {
  // The desktop can canonicalize en-US to en after startup. Both use
  // the same language catalog and must keep the same in-flight requests.
  const locale = i18n.getLocale().split("-")[0];
  const value = preferences.get("homeCharts");
  // Repeated notifications must not invalidate an in-flight Home request.
  if (locale === activeLocale && value === activeValue) return;
  const presets = preferences.get("chartPresets");
  const labels = {};
  for (const preset of presets) labels[preset.collection] = i18n.t(preset.label.slice(3));
  const charts = selection(value === "$t:defaults" ? i18n.t("defaults") : value, presets, labels);
  const sections = charts.map(({ id, label, presentation }, index) => ({
    kind: "insert",
    id,
    sharedKey: id,
    category: "category:" + id,
    label,
    presentation,
    placement: { position: "before", anchor: "builtin:welcome.home.recentlyAdded", priority: 10 * (index + 1) },
  }));
  const off = beeplayer.vfs.registerProvider({
    id: "org.beeplayer.charts",
    name: i18n.t("name"),
    multiInstance: false,
    scan: false,
    scrape: false,
    library: {
      categories: charts.map(({ id, label }) => ({ id, label })),
      catalog: { version: 1, homeOnly: true, categories: sections.map((s) => s.category) },
      layout: { preset: "empty", slots: { "welcome.home.sections": sections } },
    },
    list: () => [],
    stat: () => null,
    resolveStream() {
      throw Error(i18n.t("discovery"));
    },
    ...catalog(charts),
  });
  if (unregister) unregister();
  unregister = off;
  activeLocale = locale;
  activeValue = value;
}

register();
preferences.onChange("homeCharts", register);
beeplayer.app.onLocaleChanged(register);
