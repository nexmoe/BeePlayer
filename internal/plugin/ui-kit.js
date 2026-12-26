function h(type, props, ...children) {
  const node = { type, props: { ...(props || {}) } };
  if (node.props.key != null) {
    node.key = node.props.key;
    delete node.props.key;
  }
  if (children.length) node.children = children.flat(Infinity).filter(x => x != null && x !== false);
  return node;
}
const kit = {h};
for (const type of components) {
  kit[type] = (value, options, ...children) => {
    if (Array.isArray(value)) return h(type, {}, value);
    if (typeof value === "string" || typeof value === "number") {
      const key = type === "image" ? "src" : type === "icon" ? "name" :
        type === "button" || type === "iconButton" ? "label" : "text";
      return h(type, { ...options, [key]: value }, ...children);
    }
    return options === undefined ? h(type, value) : h(type, value, options, ...children);
  };
}
