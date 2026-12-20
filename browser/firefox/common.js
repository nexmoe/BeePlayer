const extension = globalThis.browser ?? globalThis.chrome;

function msg(key, fallback) {
  const text = extension.i18n?.getMessage?.(key);
  return text || fallback || key;
}

function applyI18n(root = document) {
  const uiLang = extension.i18n?.getUILanguage?.();
  if (uiLang && root.documentElement) {
    root.documentElement.lang = uiLang;
  }
  for (const el of root.querySelectorAll("[data-i18n]")) {
    el.textContent = msg(el.dataset.i18n, el.textContent);
  }
}

const playbackOptions = ["new_window", "enqueue", "pip", "full_screen"];
const defaults = {
  scheme: "beeplayer",
  show_popup: false,
  new_window: false,
  enqueue: false,
  pip: false,
  full_screen: false,
};

function getOptions() {
  return (extension.storage.sync ?? extension.storage.local).get(defaults);
}

function playerURL(source, options) {
  const url = new URL(source);
  if (!["http:", "https:", "file:", "ftp:", "rtsp:", "rtmp:"].includes(url.protocol)) {
    throw new Error(msg("errUnsupportedURL", "This address cannot be opened in BeePlayer."));
  }

  const scheme = options.scheme === "iina" ? "iina" : "beeplayer";
  const parameters = new URLSearchParams({ url: source });
  for (const key of playbackOptions) {
    if (options[key] === true) parameters.set(key, "1");
  }
  return `${scheme}://open?${parameters}`;
}

function clickPlayerLink(destination) {
  const link = document.createElement("a");
  link.href = destination;
  link.click();
}

async function openInPlayer(tab, source) {
  if (tab?.id == null || tab.id < 0) throw new Error(msg("errNoActiveTab", "No active tab."));
  const destination = playerURL(source, await getOptions());
  if (extension.scripting) {
    await extension.scripting.executeScript({
      target: { tabId: tab.id },
      func: clickPlayerLink,
      args: [destination],
    });
  } else {
    await extension.tabs.executeScript(tab.id, {
      code: `(${clickPlayerLink})(${JSON.stringify(destination)})`,
    });
  }
}
