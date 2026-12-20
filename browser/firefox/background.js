// Firefox loads common.js before this script through its manifest.
if (typeof importScripts === "function") importScripts("common.js");

const action = extension.action ?? extension.browserAction;

async function updatePopup() {
  const options = await getOptions();
  await action.setPopup({ popup: options.show_popup ? "popup.html" : "" });
}

async function installMenus() {
  await extension.contextMenus.removeAll();
  extension.contextMenus.create({
    id: "page", title: msg("menuOpenPage", "Open in BeePlayer"), contexts: ["page"],
  });
  extension.contextMenus.create({
    id: "link", title: msg("menuOpenLink", "Open Link in BeePlayer"), contexts: ["link"],
  });
  extension.contextMenus.create({
    id: "media", title: msg("menuOpenMedia", "Open Media in BeePlayer"), contexts: ["audio", "video"],
  });
  await updatePopup();
}

async function openFromTab(tab, source) {
  try {
    await openInPlayer(tab, source);
    await action.setBadgeText({ tabId: tab.id, text: "" });
    await action.setTitle({ tabId: tab.id, title: msg("extName", "Open in BeePlayer") });
  } catch (error) {
    if (tab?.id == null || tab.id < 0) return;
    await action.setBadgeText({ tabId: tab.id, text: "!" });
    await action.setTitle({ tabId: tab.id, title: error.message });
  }
}

extension.runtime.onInstalled.addListener(() => installMenus().catch(console.error));
extension.runtime.onStartup.addListener(() => installMenus().catch(console.error));
extension.storage.onChanged.addListener((changes) => {
  if (changes.show_popup) updatePopup().catch(console.error);
});
action.onClicked.addListener((tab) => openFromTab(tab, tab.url).catch(console.error));
extension.contextMenus.onClicked.addListener((info, tab) => {
  const sources = { page: info.pageUrl, link: info.linkUrl, media: info.srcUrl };
  if (Object.hasOwn(sources, info.menuItemId)) {
    openFromTab(tab, sources[info.menuItemId]).catch(console.error);
  }
});
