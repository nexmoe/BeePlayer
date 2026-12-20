function msg(key, fallback) {
  const text = browser.i18n?.getMessage?.(key);
  return text || fallback || key;
}

async function openInBeePlayer(tab, source) {
  if (!source) return;
  try {
    const response = await browser.runtime.sendNativeMessage("io.beeplayer.app", { url: source });
    if (!response?.ok) throw new Error(msg("errOpenFailed", "Could not open this address in BeePlayer."));
    if (tab?.id != null) await browser.action.setBadgeText({ tabId: tab.id, text: "" });
  } catch (error) {
    if (tab?.id != null) await browser.action.setBadgeText({ tabId: tab.id, text: "!" });
    console.error(error);
  }
}

function installMenus() {
  browser.contextMenus.removeAll().then(() => {
    browser.contextMenus.create({ id: "page", title: msg("menuOpenPage", "Open in BeePlayer"), contexts: ["page"] });
    browser.contextMenus.create({ id: "link", title: msg("menuOpenLink", "Open Link in BeePlayer"), contexts: ["link"] });
    browser.contextMenus.create({ id: "media", title: msg("menuOpenMedia", "Open Media in BeePlayer"), contexts: ["audio", "video"] });
  }).catch(console.error);
}

browser.runtime.onInstalled.addListener(installMenus);
browser.runtime.onStartup?.addListener(installMenus);

browser.action.onClicked.addListener((tab) => openInBeePlayer(tab, tab.url).catch(console.error));
browser.contextMenus.onClicked.addListener((info, tab) => {
  const sources = { page: info.pageUrl, link: info.linkUrl, media: info.srcUrl };
  if (Object.hasOwn(sources, info.menuItemId)) openInBeePlayer(tab, sources[info.menuItemId]).catch(console.error);
});
