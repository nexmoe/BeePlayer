const api = beeplayer.preferences.get("apiBase")
beeplayer.source.registerProvider({
  id: "video-api",
  name: "Video API",
  async list(path) {
    const response = await beeplayer.http.get(api + "/catalog", { params: { folder: path } })
    return response.data.entries
  },
  async stat(path) {
    const response = await beeplayer.http.get(api + "/catalog", { params: { folder: "" } })
    return response.data.entries.find(item => item.path === path) || null
  },
  resolveStream(path) {
    if (path === "blocked.mp4") return { url: "http://localhost/secret" }
    return { url: api + "/stream/" + encodeURIComponent(path), headers: { "X-Media-Session": "session-for-test" } }
  },
  getSubtitles(path) {
    if (path !== "episode.mp4") return []
    return [{ path: "episode.en.vtt", name: "English", language: "en", default: true }]
  }
})
