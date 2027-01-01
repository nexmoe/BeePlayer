// Keep paths and signed URLs out of the on-disk state keys.
function key(text) {
  let a = 0x811c9dc5, b = 0x9e3779b9;
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i);
    a = Math.imul(a ^ c, 16777619);
    b = Math.imul(b ^ c, 2246822519);
  }
  return (a >>> 0).toString(36) + "-" + (b >>> 0).toString(36);
}

function episode(title) {
  const match = /(?:^|[\s._\-\[\(·])(?:s(\d{1,3})[ ._-]*(?:e\d{1,4}|第\s*\d+話)|第\s*(\d+)\s*[季部]\s*第?\s*\d+\s*[集話话回期]|시즌\s*(\d+)\s+\d+화|(\d+)\s*기\s*\d+화|(?:ep(?:isode)?|e)[ ._-]*\d{1,4}|第\s*\d+\s*[集話话回期]|\d+화)(?!\d)/i.exec(title);
  if (match) return {title:title.slice(0, match.index), season:Number(match[1] || match[2] || match[3] || match[4] || 0)};
  if (/^\d{1,3}$/.test(title)) return {title:"", season:0};
  const number = /(?:\s+-\s+|\s*\[)\d{1,3}(?:v\d)?(?:\]|$|\s)/i.exec(title);
  return number && {title:title.slice(0,number.index), season:0};
}

function scope(s, reuse) {
  if (reuse && s.seriesId) {
    const id = episode(s.title || "");
    return {key:key("series:" + s.seriesId + ":" + (id?.season || 0)), series:true};
  }
  const url = s.url || "";
  if (reuse && (!url.includes("://") || url.startsWith("file://"))) {
    const path = url.replace(/\\/g,"/");
    const slash = path.lastIndexOf("/");
    const stem = path.slice(slash + 1).replace(/\.[a-z0-9]{2,5}$/i, "");
    const id = episode(stem);
    if (id && (id.title || slash > 0)) {
      return {key:key("folder:" + path.slice(0, slash + 1) + id.title + ":" + id.season), series:true};
    }
  }
  const file = s.seriesId && s.episodeId ? s.seriesId + "/" + s.episodeId : url;
  return {key:key("file:" + file), series:false};
}

function valid(duration, start, end) {
  return Number.isFinite(start) && Number.isFinite(end) && start >= 0 && end <= duration &&
    end - start >= 1 && end - start <= Math.min(600, duration/2);
}

// Match entire titles. A chapter named "The Opening Act" is not an intro.
function detect(chapter) {
  const name = (chapter.title || "").trim().toLowerCase();
  if (/^(opening (credits|theme|song)|op\s*\d{1,2}|片[頭头]曲?|オープニング(テーマ)?|오프닝)$/.test(name)) return "intro";
  if (/^(end credits|ending (credits|theme|song)|closing credits|ed\s*\d{1,2}|片尾曲|エンディング(テーマ)?|엔딩)$/.test(name)) return "outro";
}

function segments(duration, rule, chapters) {
  const result = [];
  function add(kind, start, end) {
    if (!valid(duration, start, end)) return;
    if (result.some(s => s.kind === kind || (s.start < end && s.end > start))) return;
    result.push({kind,start,end});
  }
  add("intro", rule.introStart ?? 0, rule.introEnd);
  add("outro", duration - rule.outroStart, duration - (rule.outroEnd ?? 0));
  const list = [...(chapters || [])].sort((a,b) => a.time - b.time);
  for (let i = 0; i < list.length; i++) {
    const kind = detect(list[i]);
    if (kind) add(kind, list[i].time, list[i+1]?.time ?? duration);
  }
  return result;
}

module.exports = {scope, valid, segments};
