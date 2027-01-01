// The collection-list wire format also accepts the old two-column entries.
// A blank label is a localized preset name. An empty list means hide everything.
function selection(text, presets, labels) {
  const rows = [],
    seen = new Set();
  for (const line of text.split(/\r?\n/)) {
    if (rows.length === 55) break;
    const [source, ...fields] = line.split("|");
    const input = source.trim();
    const link = /^https:\/\/m\.douban\.com\/subject_collection\/([\w-]+)\/?(?:[?#][^\s]*)?$/.exec(input);
    const collection = link ? link[1] : input;
    if (!/^[a-zA-Z0-9][\w-]{0,59}$/.test(collection) || seen.has(collection)) continue;
    const preset = presets.find((p) => p.collection === collection);
    const platform = preset ? preset.platform : "douban";
    const last = fields.length >= 2 && fields[fields.length - 1].trim();
    const presentation = last === "ranking" || last === "shelf" ? fields.pop().trim() : "ranking";
    const label = fields.join("|").trim() || (preset && labels[collection]) || collection;
    if (Array.from(label).length > 64 || /[\x00-\x1f\x7f-\x9f]/.test(label)) continue;
    const id = preset?.id || (platform === "douban" ? "db-" + collection : collection);
    rows.push({ ...preset, id, collection, platform, label, presentation });
    seen.add(collection);
  }
  return rows;
}

// Keep the upstream page and the local slice independent. Home asks for five
// entries, then increases its limit when the user opens the chart.
function position(id, cursor) {
  if (!cursor) return { start: 0, offset: 0 };
  const parts = /^([\w-]+):(\d{1,7}):(\d{1,4})$/.exec(cursor);
  if (!parts || parts[1] !== id) throw Error("Invalid chart cursor");
  return { start: Number(parts[2]), offset: Number(parts[3]) };
}

function page(batch, id, pos, limit) {
  const items = batch.items.slice(pos.offset, pos.offset + limit);
  const next = pos.offset + items.length;
  let nextCursor = "";
  if (next < batch.items.length) nextCursor = id + ":" + pos.start + ":" + next;
  else if (batch.nextStart) nextCursor = id + ":" + batch.nextStart + ":0";
  return { items, nextCursor };
}

module.exports = { selection, position, page };
