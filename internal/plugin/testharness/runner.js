// The test loop is separate so a synchronous host call can wait for the
// plugin loop, including promise callbacks, without re-entering it.
const cases = [];
function test(name, fn) { cases.push({name, fn}); }
function equal(a,b) {
  if (Object.is(a,b)) return true;
  if (!a || !b || typeof a !== "object" || typeof b !== "object" ||
      Array.isArray(a) !== Array.isArray(b)) return false;
  const keys = Object.keys(a);
  return keys.length === Object.keys(b).length &&
    keys.every(k => Object.prototype.hasOwnProperty.call(b,k) && equal(a[k],b[k]));
}
function expect(actual) {
  function check(ok, op, expected) {
    if (!ok) throw Error("Expected " + JSON.stringify(actual) + " " + op + " " + JSON.stringify(expected));
  }
  return {
    toBe: v => check(Object.is(actual,v), "to be", v),
    toEqual: v => check(equal(actual,v), "to equal", v),
    toContain: v => check(actual?.includes(v), "to contain", v),
    toHaveLength: v => check(actual?.length === v, "to have length", v),
    toBeGreaterThan: v => check(actual > v, "to be greater than", v),
    toBeTruthy: () => check(!!actual, "to be", true),
    toBeFalsy: () => check(!actual, "to be", false)
  };
}
function slot(id) {
  const resolved = host("slot",id);
  const items = resolved.items || [];
  const contributions = [...(resolved.slotAugments || [])];
  if (resolved.replacedBy) contributions.push(resolved.replacedBy);
  for (const item of items) {
    if (item.mutation) contributions.push(item.mutation);
    contributions.push(...(item.augments || []));
  }
  return {...resolved, items, contributions, hasContribution: name => contributions.some(x => x.id === name)};
}
function surface(id) {
  let frame = host("render",id);
  function findAll(pred) {
    const found = [];
    function walk(node) {
      if (typeof pred === "function" ? pred(node) :
          Object.keys(pred).every(k => equal(node[k],pred[k]))) found.push(node);
      for (const child of node.children || []) walk(child);
    }
    walk(frame.root);
    return found;
  }
  return {
    findAll, text: () => frame.text,
    click(action) {
      frame = host("click",id,typeof action === "string" ? {action} : action);
      return frame.event;
    }
  };
}
function context() {
  return {
    http: {mock: (method,url,response) => host("http",method,url,response)},
    app: {setLocale: locale => host("setLocale",locale)},
    activate: (event = "onStartup") => host("activate",event),
    eval: expr => host("eval",expr),
    welcome: {slot, routes: () => host("routes")}, main: {slot}, settings: {slot, get: key => host("setting",key), set: (key,v) => host("settingSet",key,v)},
    theme: {select: id => host("themeSelect",id || ""), snapshot: () => host("themeSnapshot"), presets: () => host("themePresets"), layout: () => host("themeLayout"), setEnabled: on => host("themeEnabled",!!on)},
    renderSDUI: surface,
    logs: {all: () => host("logs",""), errors: () => host("logs","error")},
    state: {
      get: (ns,path="") => host("get",ns,path),
      set: (ns,path,value) => host("set",ns,path,value),
      use: ns => ({get: (path="") => host("get",ns,path),set: (path,v) => host("set",ns,path,v)})
    },
    stage: {segments:()=>host("segments"), comments:()=>host("comments"), snapshot:()=>host("stage")},
    player: {snapshot:()=>host("player"), set:(key,value)=>host("playerSet",key,value)},
    library: {seed: rows=>host("librarySeed",rows)},
    vfs: {seed: rows=>host("vfsSeed",rows)}
  };
}
async function runCases() {
  for (const {name,fn} of cases) {
    if (!host("begin",String(name))) continue;
    let error = "";
    try { await fn(context()); }
    catch (e) { error = String(e) + (e?.stack ? "\n" + e.stack : ""); }
    host("end",error);
  }
  host("done");
}
