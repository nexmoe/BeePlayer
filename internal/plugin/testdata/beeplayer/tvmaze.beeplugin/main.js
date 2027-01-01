const api = beeplayer.preferences.get("apiBase")
const plain = summary => (summary || "").replace(/<[^>]*>/g, "").trim()
function candidate(show) {
  return {
    externalId: String(show.id),
    title: show.name,
    year: Number((show.premiered || "").slice(0, 4))
  }
}
beeplayer.scraper.registerProvider({
  id: "tvmaze",
  name: "TVmaze",
  kinds: ["series"],
  async search({ title }) {
    const { data } = await beeplayer.http.get(api + "/search/shows", { params: { q: title } })
    return data.map(row => candidate(row.show))
  },
  async getDetail({ externalId }) {
    const { data } = await beeplayer.http.get(api + "/shows/" + encodeURIComponent(externalId))
    return { ...candidate(data), overview: plain(data.summary), posterUrl: data.image?.original,
      rating: data.rating?.average, externalIds: data.externals?.imdb ? { imdb: data.externals.imdb } : {} }
  },
  async getSeason({ externalId, season }) {
    const { data } = await beeplayer.http.get(api + "/shows/" + encodeURIComponent(externalId) + "/episodes")
    return data.filter(ep => ep.season === season).map(ep => ({
      episode: ep.number, title: ep.name, overview: plain(ep.summary),
      runtimeSec: (ep.runtime || 0) * 60, airDate: ep.airdate, stillUrl: ep.image?.medium
    }))
  }
})
