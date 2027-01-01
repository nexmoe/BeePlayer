import Foundation

extension CinemaSyncProjection {
    /// Joins the desktop's items, episodes, and files into the existing Cinema catalog.
    public static func indexedItems(
        _ checkpoint: SyncV2Checkpoint, source: MediaSource,
        makeVersion: (String, String, Int64) -> MediaVersion?
    ) -> [MediaItem] {
        guard let index = checkpoint.data?.object, index["source_id"]?.string == source.id else { return [] }
        let files = (index["media_files"]?.array ?? []).compactMap(\.object)
        let byItem = Dictionary(grouping: files.filter { ($0["episode_id"]?.string ?? "").isEmpty }) {
            $0["item_id"]?.string ?? ""
        }
        let byEpisode = Dictionary(grouping: files) { $0["episode_id"]?.string ?? "" }
        let episodes = Dictionary(grouping: (index["episodes"]?.array ?? []).compactMap(\.object)) {
            $0["series_id"]?.string ?? ""
        }

        func versions(_ rows: [[String: SyncV2Value]]) -> [MediaVersion] {
            rows.compactMap { row in
                guard let id = row["id"]?.string, let path = row["path"]?.string, !path.isEmpty,
                      !path.contains("\u{0}"), !path.contains("://"),
                      !path.split(separator: "/").contains("..") else { return nil }
                let size = row["size"]?.number.flatMap(Int64.init(exactly:)) ?? 0
                return makeVersion(id, path, size)
            }
        }

        func artwork(_ value: SyncV2Value?) -> URL? {
            guard let string = value?.string, publicEndpoint(string),
                  let url = URL(string: string), ["http", "https"].contains(url.scheme?.lowercased() ?? "") else { return nil }
            return url
        }

        return (index["media_items"]?.array ?? []).compactMap { value -> MediaItem? in
            guard let row = value.object, let id = row["id"]?.string, let title = row["title"]?.string else { return nil }
            let itemFiles = byItem[id] ?? []
            let itemVersions = versions(itemFiles)
            let itemEpisodes = (episodes[id] ?? []).compactMap { row -> Episode? in
                guard let episodeID = row["id"]?.string, let season = row["season_num"]?.number.flatMap(Int.init(exactly:)),
                      let episode = row["episode_num"]?.number.flatMap(Int.init(exactly:)) else { return nil }
                let files = byEpisode[episodeID] ?? []
                let playable = versions(files)
                return Episode(id: episodeID, mediaKey: playable.first?.id ?? episodeID, seasonNumber: season, episodeNumber: episode,
                               title: row["title"]?.string ?? "Episode \(episode)", overview: row["overview"]?.string ?? "",
                               stillURL: artwork(row["still_key"]), durationSec: row["runtime_sec"]?.number ?? 0,
                               versions: playable)
            }
            let seasons = Dictionary(grouping: itemEpisodes, by: \.seasonNumber).sorted { $0.key < $1.key }.map { season, episodes in
                Season(id: "\(id):\(season)", seasonNumber: season, title: "Season \(season)",
                       episodes: episodes.sorted { $0.episodeNumber < $1.episodeNumber })
            }
            return MediaItem(id: id, mediaKey: itemVersions.first?.id ?? id, sourceID: source.id, sourceName: source.name,
                             sourceKind: source.kind, kind: MediaKind(rawValue: row["kind"]?.string ?? "") ?? .video,
                             title: title, subtitle: source.name, overview: row["overview"]?.string ?? "",
                             year: row["year"]?.number.flatMap(Int.init(exactly:)), rating: row["rating"]?.number,
                             posterURL: artwork(row["poster_fallback_url"]) ?? artwork(row["poster_key"]),
                             backdropURL: artwork(row["backdrop_key"]), durationSec: itemFiles.first?["duration_sec"]?.number ?? 0,
                             searchTokens: row["original_title"]?.string ?? "", versions: itemVersions, seasons: seasons)
        }
    }
}
