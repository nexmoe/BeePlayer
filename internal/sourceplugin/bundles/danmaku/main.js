const source = require("./source.js");
const t = key => beeplayer.i18n.t(key);
const node = (type, key, props) => ({type, key, props});
const button = (name, variant = "secondary") =>
  node("button", name, {label: t(name), variant, onClick: name});
const text = (key, value, tone = "secondary") => node("text", key, {text: value, tone});
const clamp = (value, min, max) => Math.min(max, Math.max(min, Number(value) || 0));

beeplayer.ui.registerSurface("danmaku", surface => {
  let query = "", selection, video, track;
  let busy = false, visible = true, error = "", revision = 0, media = 0;
  let delay = 0, opacity = 100, blocked = "";

  function render() {
    const children = [
      text("site", t("source")),
      node("input", "query" + media, {label: t("source"), value: query, placeholder: t("hint"),
        onChange: "source", onSubmit: "submit", disabled: busy}),
      busy ? button("cancel") : button("find", "primary"),
    ];
    if (busy) children.push(text("status", t("loading")));
    if (error) children.push(text("error", error, "danger"));
    if (!busy && selection) {
      if (selection.videos) {
        children.push(node("select", "videos" + revision, {options: selection.videos, value: video, onChange: "video"}), button("parts"));
      } else {
        children.push(text("title", selection.title, "primary"));
        if (selection.parts.length) {
          children.push(node("select", "parts" + revision, {options: selection.parts, value: selection.cid, onChange: "part"}));
        }
        children.push(button("load", "primary"));
      }
    }
    if (track) {
      children.push(
        text("active", track.label, "primary"),
        node("kv", "count", {label: t("count"), value: String(track.rows.length)}),
        {type:"row", props:{gap:8,wrap:true}, children:[button(visible ? "hide" : "show"), button("clear")]},
        text("delayLabel", t("delay")),
        node("numberInput", "delay" + media, {value:delay, min:-600, max:600, step:0.5, onChange:"delay"}),
        text("opacityLabel", t("opacity")),
        node("numberInput", "opacity", {value:opacity, min:10, max:100, step:5, onChange:"opacity"}),
        node("input", "blocked", {value:blocked, placeholder:t("blocked"), onChange:"blocked"}),
        button("apply"),
      );
    }
    surface.render({type:"column", props:{gap:10}, children});
  }

  function display() {
    const words = blocked.toLowerCase().split(/[,，]/).map(s => s.trim()).filter(Boolean).slice(0, 50);
    const rows = [];
    if (track && visible) {
      for (const row of track.rows) {
        if (row.time + delay < 0 || words.some(word => row.text.toLowerCase().includes(word))) continue;
        rows.push({...row, time:row.time + delay, opacity:opacity / 100});
      }
    }
    beeplayer.danmaku.push(rows, {replace:true});
  }

  function reset(prefill) {
    // Late responses must never draw over a different movie.
    revision++;
    media++;
    busy = false;
    error = query = "";
    selection = undefined;
    delay = 0;
    if (track) {
      track = undefined;
      display();
    }
    if (prefill) {
      const snap = beeplayer.player.snapshot();
      query = source.publicID(snap.url) || source.publicID(snap.title);
    }
    render();
  }

  async function request(action) {
    const pending = ++revision;
    const currentURL = beeplayer.player.snapshot().url;
    busy = true;
    error = "";
    render();
    try {
      const local = action === "find" && query.startsWith("<");
      if (!local && action !== "load") {
        const result = await source.match({title:action === "parts" ? video : query});
        if (pending !== revision) return;
        selection = result;
        video = result.videos?.[0].value;
        return;
      }
      const rows = local ? source.parseXML(query) : await source.fetch(selection);
      if (pending !== revision || beeplayer.player.snapshot().url !== currentURL) return;
      if (!rows.length) throw new Error(t("noComments"));
      const part = selection?.parts?.find(row => row.value === selection.cid);
      track = {rows, label:local ? t("local") : [selection.title, part?.label].filter(Boolean).join(" · ")};
      if (local) {
        query = "";
        media++;
      }
      selection = undefined;
      visible = true;
      display();
    } catch (e) {
      if (pending === revision) error = e.message || t("failed");
    } finally {
      if (pending === revision) {
        busy = false;
        render();
      }
    }
  }

  surface.onAction(event => {
    const value = (event.payload || event).value;
    switch (event.action) {
      case "source":
      case "submit":
        query = String(value || "").trim();
        if (selection || error) {
          selection = undefined;
          error = "";
          render();
        }
        if (event.action === "submit") return request("find");
        return;
      case "video": video = String(value); return;
      case "part": selection.cid = String(value); return;
      case "delay": delay = clamp(value, -600, 600); return;
      case "opacity": opacity = clamp(value, 10, 100); return;
      case "blocked": blocked = String(value || "").slice(0, 500); return;
      case "find": case "parts": case "load": return request(event.action);
      case "cancel": revision++; busy = false; render(); return;
      case "hide": visible = false; break;
      case "show": visible = true; break;
      case "clear": reset(false); return;
      case "apply": break;
      default: return;
    }
    display();
    render();
  });
  beeplayer.event.on("mpv.end-file", () => reset(false));
  beeplayer.event.on("mpv.start-file", () => reset(false));
  beeplayer.event.on("mpv.file-loaded", () => reset(true));
  beeplayer.app.onLocaleChanged(render);
  reset(true);
});
