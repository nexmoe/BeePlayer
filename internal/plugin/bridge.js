// Keep function objects on the plugin's loop. The native adapter only
// receives serializable arguments and an explicit table of callbacks.
((bp) => {
  const legacyDetail = bp.library.registerDetailSection;
  const bind = bp._bind;
  delete bp._bind;
  for (const [namespace, methods] of Object.entries(bind)) {
    const target = namespace === "shaders" ? (bp.mpv = {shaders:{}}).shaders :
      (bp[namespace] ||= {});
    for (const [name, invoke] of Object.entries(methods)) {
      target[name] = (...args) => {
        if (namespace === "library" && name === "registerDetailSection" && args[0]?.loadFile)
          return legacyDetail(...args);
        const callbacks = Object.create(null);
        const data = args.map((arg, index) => {
          if (typeof arg === "function") {
            callbacks[index] = arg;
            return null;
          }
          if (!arg || typeof arg !== "object" || Array.isArray(arg)) return arg;
          const copy = {...arg};
          for (const [key, member] of Object.entries(copy)) {
            if (typeof member === "function") {
              callbacks[index + "." + key] = member.bind(arg);
              delete copy[key];
            }
          }
          return copy;
        });
        return invoke(data, Object.keys(callbacks), callbacks);
      };
    }
  }
  for (const method of ["registerSurface","mount"]) {
    const register = bp.ui[method];
    bp.ui[method] = (...args) => {
      const id = args[method === "mount" ? 1 : 0];
      const init = args.at(-1);
      if (typeof init !== "function") return register(...args);
      let onAction, cleanup;
      const surface = {
        id, render: tree => bp.ui.render(id, tree), patch: ops => bp.ui.patch(id, ops),
        onAction(fn) { onAction = fn; },
        navigate: route => bp.routes.navigate(route),
        close: () => bp.ui.removeSlot(id)
      };
      args[args.length - 1] = event => {
        if (event?.type === "dispose") return cleanup?.();
        if (event?.action) return onAction?.(event);
        const result = init(surface, event || {});
        if (typeof result === "function") cleanup = result;
        else if (result?.type) surface.render(result);
      };
      const release = register(...args);
      return () => {
        cleanup?.();
        cleanup = undefined;
        if (typeof release === "function") release();
      };
    };
  }
  const {publish, lookup} = bp.extensions;
  bp.extensions = {
    exportAPI(version, methods) {
      const table = Object.create(null);
      for (const key of Object.keys(methods)) table[key] = args => methods[key](...args);
      return publish(version, Object.keys(table), table);
    },
    requireAPI(id, range = "*") {
      const remote = lookup(id, range);
      const proxy = Object.create(null);
      for (const key of Object.keys(remote)) proxy[key] = (...args) => remote[key](args);
      return proxy;
    }
  };
})(beeplayer);
