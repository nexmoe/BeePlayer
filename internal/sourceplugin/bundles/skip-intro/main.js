const {menu, player, preferences, core, i18n, app} = beeplayer;
const {scope, valid, segments} = require("./rules.js");
const ranges = beeplayer.state.use("ranges");
const commands = ["introStart", "introEnd", "outroStart", "outroEnd", "clear"];
const t = key => i18n.t(key);
let fingerprint, release, unsubscribe;

function clock(seconds) {
  const n = Math.round(seconds);
  return Math.floor(n / 60) + ":" + String(n % 60).padStart(2, "0");
}

function target(s) {
  return scope(s, preferences.get("reuseSeries") !== false);
}

function mark(action) {
  const s = player.snapshot();
  if (!s.skipSegments) return core.osd(t("unavailable"));
  const {key} = target(s);
  if (action === "clear") {
    ranges.set(key, null);
    return core.osd(t("cleared"));
  }
  const duration = s.duration;
  const pos = Math.round(s.position * 1000) / 1000;
  const rule = ranges.get(key) || {};
  const closing = action.startsWith("outro");
  rule[action] = closing ? duration - pos : pos;
  const start = closing ? duration - rule.outroStart : (rule.introStart ?? 0);
  const end = closing ? duration - (rule.outroEnd ?? 0) : rule.introEnd;
  // The end of the opening and start of the credits are sufficient alone.
  const complete = closing ? rule.outroStart != null : rule.introEnd != null;
  if (pos < 0 || pos > duration || !Number.isFinite(pos) ||
      (complete && !valid(duration, start, end)) ||
      (rule.introEnd != null && rule.outroStart != null && rule.introEnd > duration - rule.outroStart)) {
    return core.osd(t("invalid"));
  }
  ranges.set(key, rule);
  core.osd(complete ? t(closing ? "outro" : "intro") + "  " + clock(start) + " – " + clock(end)
                    : t(action) + "  " + clock(pos));
}

const status = menu.item("", null, {enabled:false});
menu.addItem(status);
const items = commands.map(action => {
  const item = menu.item(t(action), () => mark(action));
  menu.addItem(item);
  return item;
});

function refresh(s, force = false) {
  const signature = s.skipSegments
    ? JSON.stringify([s.generation, s.url, s.duration, s.seriesId, s.episodeId, s.title, s.chapters])
    : "inactive";
  if (!force && fingerprint === signature) return;
  fingerprint = signature;
  if (unsubscribe) unsubscribe();
  unsubscribe = null;
  const dest = s.skipSegments && target(s);
  const rule = dest && ranges.get(dest.key);
  const list = dest ? segments(s.duration, rule || {}, preferences.get("detectChapters") ? s.chapters : []) : [];
  const prior = release;
  release = list.length ? player.control("setSkipSegments", {generation:s.generation, segments:list}) : null;
  if (prior) prior();
  if (dest) {
    unsubscribe = ranges.subscribe(dest.key, update);
    const times = list.map(r => t(r.kind) + " " + clock(r.start) + " – " + clock(r.end));
    if (rule?.introStart != null && rule.introEnd == null) times.push(t("intro") + " " + clock(rule.introStart) + " – …");
    if (rule?.outroEnd != null && rule.outroStart == null) times.push(t("outro") + " … – " + clock(s.duration - rule.outroEnd));
    status.title = [t(dest.series ? "series" : "file"), ...times].join(" · ");
  } else {
    status.title = t(typeof s.skipSegments === "boolean" ? "unavailable" : "unsupported");
  }
  items.forEach((item, i) => {
    item.title = t(commands[i]);
    item.enabled = !!dest && (commands[i] !== "clear" || !!rule);
  });
  menu.forceUpdate();
}

function update() { refresh(player.snapshot(), true); }
preferences.onChange("reuseSeries", update);
preferences.onChange("detectChapters", update);
app.onLocaleChanged(update);
player.subscribe(s => refresh(s));
update();
