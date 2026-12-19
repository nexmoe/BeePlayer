async function openInBeePlayer(tab, source) {
  if (!source) return;
  try {
    const response = await browser.runtime.sendNativeMessage("io.beeplayer.app", { url: source });
    if (!response?.ok) throw new Error("Could not open this address in BeePlayer.");
    if (tab?.id != null) await browser.action.setBadgeText({ tabId: tab.id, text: "" });
  } catch (error) {
    if (tab?.id != null) await browser.action.setBadgeText({ tabId: tab.id, text: "!" });
    console.error(error);
  }
}

browser.runtime.onInstalled.addListener(() => {
  browser.contextMenus.removeAll().then(() => {
    browser.contextMenus.create({ id: "page", title: "Open in BeePlayer", contexts: ["page"] });
    browser.contextMenus.create({ id: "link", title: "Open Link in BeePlayer", contexts: ["link"] });
    browser.contextMenus.create({ id: "media", title: "Open Media in BeePlayer", contexts: ["audio", "video"] });
  }).catch(console.error);
});

browser.action.onClicked.addListener((tab) => openInBeePlayer(tab, tab.url).catch(console.error));
browser.contextMenus.onClicked.addListener((info, tab) => {
  const sources = { page: info.pageUrl, link: info.linkUrl, media: info.srcUrl };
  if (Object.hasOwn(sources, info.menuItemId)) openInBeePlayer(tab, sources[info.menuItemId]).catch(console.error);
});
