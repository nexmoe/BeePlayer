const api = beeplayer.preferences.get("apiBase")
const headers = { "User-Agent": "BeePlayer/0.2 Bangumi plugin" }
function candidate(subject) {
  return {
    externalId: String(subject.id),
    title: subject.name_cn || subject.name,
    originalTitle: subject.name,
    year: Number((subject.date || "").slice(0, 4))
  }
}
beeplayer.scraper.registerProvider({
  id: "bangumi",
  name: "Bangumi",
  kinds: ["series"],
  async search({ title }) {
    const { data } = await beeplayer.http.post(api + "/v0/search/subjects", {
      headers: { ...headers, "Content-Type": "application/json" },
      data: { keyword: title, filter: { type: [2] } }
    })
    return data.data.map(candidate)
  },
  async getDetail({ externalId }) {
    const { data } = await beeplayer.http.get(api + "/v0/subjects/" + encodeURIComponent(externalId), { headers })
    return { ...candidate(data), overview: data.summary, rating: data.rating?.score, posterUrl: data.images?.large }
  },
  async getSeason({ externalId, season }) {
    if (season !== 1) return []
    const { data } = await beeplayer.http.get(api + "/v0/episodes", {
      headers, params: { subject_id: externalId, type: 0, limit: 100 }
    })
    return data.data.map(ep => ({
      episode: ep.ep, title: ep.name_cn || ep.name, overview: ep.desc, airDate: ep.airdate
    }))
  }
})
