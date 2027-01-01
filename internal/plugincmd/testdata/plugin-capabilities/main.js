// Call availableActions again after a change in Settings. A stored boolean
// would become stale after consent is revoked.
const download = "downloads.enqueue@1"

function availableActions() {
  const actions = ["play"]
  const status = beeplayer.capabilities?.status(download)
  if (status === "available") actions.push("download")
  if (status === "needsConsent") actions.push("enableDownload")
  return actions
}

// Only an action dispatched by the native host can request a grant.
async function enableDownload() {
  return await beeplayer.capabilities.request(download)
}

module.exports = { availableActions, enableDownload }
