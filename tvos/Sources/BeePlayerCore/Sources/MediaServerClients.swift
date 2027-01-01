import CryptoKit
import Foundation

// MARK: - Shared Media Client Errors

public enum MediaClientError: Error, LocalizedError, Equatable {
    case invalidEndpoint(String)
    case unauthorized
    case httpStatus(Int, String)
    case invalidResponse(String)

    public var errorDescription: String? {
        switch self {
        case .invalidEndpoint(let raw): return "Invalid server URL: \(raw)"
        case .unauthorized: return "Authentication failed or expired"
        case .httpStatus(let code, let detail): return "Server returned HTTP \(code): \(detail)"
        case .invalidResponse(let detail): return "Malformed server response: \(detail)"
        }
    }
}

public struct RemoteLibraryView: Identifiable, Hashable, Codable, Sendable {
    public var id: String
    public var name: String
    public var collectionType: String

    public init(id: String, name: String, collectionType: String = "") {
        self.id = id
        self.name = name
        self.collectionType = collectionType
    }
}

// MARK: - Jellyfin & Emby Client (Matches internal/vfs/jellyfin.go)

public struct JellyfinAuthResult: Codable, Hashable, Sendable {
    public var userID: String
    public var accessToken: String
    public var userName: String
    public var serverID: String
}

public final class JellyfinEmbyClient: Sendable {
    public let source: MediaSource
    public let accessToken: String
    public let deviceID: String
    private let baseURL: URL
    private let session: URLSession

    private static let ticksPerSecond: Double = 10_000_000
    private static let defaultFields = "Path,MediaSources,DateModified,Overview,Chapters,Genres"

    public init(source: MediaSource, accessToken: String, deviceID: String, session: URLSession = .shared) throws {
        guard let url = Self.normalizedBaseURL(source.endpoint) else {
            throw MediaClientError.invalidEndpoint(source.endpoint)
        }
        self.source = source
        self.accessToken = accessToken
        self.deviceID = deviceID.isEmpty ? "beeplayer-\(source.id)" : deviceID
        self.baseURL = url
        self.session = session
    }

    public static func authorizationHeader(deviceID: String) -> String {
        "MediaBrowser Client=\"BeePlayer\", Device=\"Apple TV\", DeviceId=\"\(deviceID)\", Version=\"0.2\""
    }

    public static func authenticateByName(
        serverURL: String,
        username: String,
        password: String,
        deviceID: String,
        session: URLSession = .shared
    ) async throws -> JellyfinAuthResult {
        guard let base = normalizedBaseURL(serverURL) else {
            throw MediaClientError.invalidEndpoint(serverURL)
        }
        var request = URLRequest(url: base.appendingPathComponent("Users/AuthenticateByName"))
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue(authorizationHeader(deviceID: deviceID), forHTTPHeaderField: "X-Emby-Authorization")
        request.httpBody = try JSONSerialization.data(withJSONObject: ["Username": username, "Pw": password])

        let (data, response) = try await session.data(for: request)
        try validateHTTP(response, data: data)

        struct AuthResponse: Decodable {
            struct UserObj: Decodable {
                let Id: String
                let Name: String?
                let ServerId: String?
            }
            let AccessToken: String
            let ServerId: String?
            let User: UserObj
        }
        let decoded = try JSONDecoder().decode(AuthResponse.self, from: data)
        return JellyfinAuthResult(
            userID: decoded.User.Id,
            accessToken: decoded.AccessToken,
            userName: decoded.User.Name ?? username,
            serverID: decoded.ServerId ?? decoded.User.ServerId ?? ""
        )
    }

    public func listLibraries() async throws -> [RemoteLibraryView] {
        guard let userID = source.userID, !userID.isEmpty else {
            throw MediaClientError.invalidResponse("Missing user ID")
        }
        let data = try await get(path: "Users/\(userID)/Views", query: [])
        let decoded = try JSONDecoder().decode(JellyItemsEnvelope.self, from: data)
        return decoded.Items.map { RemoteLibraryView(id: $0.Id, name: $0.Name, collectionType: $0.CollectionType ?? "") }
    }

    public func listResumeItems(limit: Int = 20) async throws -> [MediaItem] {
        guard let userID = source.userID, !userID.isEmpty else {
            throw MediaClientError.invalidResponse("Missing user ID")
        }
        let data = try await get(
            path: "Users/\(userID)/Items/Resume",
            query: [
                URLQueryItem(name: "Limit", value: "\(limit)"),
                URLQueryItem(name: "Recursive", value: "true"),
                URLQueryItem(name: "Fields", value: Self.defaultFields),
                URLQueryItem(name: "MediaTypes", value: "Video"),
            ]
        )
        let decoded = try JSONDecoder().decode(JellyItemsEnvelope.self, from: data)
        return decoded.Items.map { mapItem($0) }
    }

    public func listItems(parentID: String? = nil, limit: Int = 100) async throws -> [MediaItem] {
        guard let userID = source.userID, !userID.isEmpty else {
            throw MediaClientError.invalidResponse("Missing user ID")
        }
        var query = [
            URLQueryItem(name: "Recursive", value: "true"),
            URLQueryItem(name: "Limit", value: "\(limit)"),
            URLQueryItem(name: "Fields", value: Self.defaultFields),
            URLQueryItem(name: "IncludeItemTypes", value: "Movie,Series,Video"),
            URLQueryItem(name: "SortBy", value: "DateCreated,SortName"),
            URLQueryItem(name: "SortOrder", value: "Descending"),
        ]
        if let parentID, !parentID.isEmpty {
            query.append(URLQueryItem(name: "ParentId", value: parentID))
        }
        let data = try await get(path: "Users/\(userID)/Items", query: query)
        let decoded = try JSONDecoder().decode(JellyItemsEnvelope.self, from: data)
        return decoded.Items.map { mapItem($0) }
    }

    public func directStreamURL(itemID: String, mediaSourceID: String? = nil) -> URL {
        var components = URLComponents(url: baseURL.appendingPathComponent("Videos/\(itemID)/stream"), resolvingAgainstBaseURL: false)!
        var items = [
            URLQueryItem(name: "Static", value: "true"),
            URLQueryItem(name: "api_key", value: accessToken),
        ]
        if let mediaSourceID, !mediaSourceID.isEmpty {
            items.append(URLQueryItem(name: "MediaSourceId", value: mediaSourceID))
        }
        components.queryItems = items
        return components.url ?? baseURL
    }

    public func imageURL(itemID: String, type: String = "Primary", tag: String? = nil, maxWidth: Int = 1280) -> URL? {
        var components = URLComponents(url: baseURL.appendingPathComponent("Items/\(itemID)/Images/\(type)"), resolvingAgainstBaseURL: false)
        var query = [URLQueryItem(name: "maxWidth", value: "\(maxWidth)")]
        if let tag, !tag.isEmpty {
            query.append(URLQueryItem(name: "tag", value: tag))
        }
        components?.queryItems = query
        return components?.url
    }

    private func get(path: String, query: [URLQueryItem]) async throws -> Data {
        var components = URLComponents(url: baseURL.appendingPathComponent(path), resolvingAgainstBaseURL: false)!
        if !query.isEmpty {
            components.queryItems = query
        }
        guard let url = components.url else {
            throw MediaClientError.invalidEndpoint(path)
        }
        var request = URLRequest(url: url)
        request.httpMethod = "GET"
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue(Self.authorizationHeader(deviceID: deviceID), forHTTPHeaderField: "X-Emby-Authorization")
        request.setValue(accessToken, forHTTPHeaderField: "X-Emby-Token")
        let (data, response) = try await session.data(for: request)
        try Self.validateHTTP(response, data: data)
        return data
    }

    private func mapItem(_ raw: JellyItem) -> MediaItem {
        let kind: MediaKind = switch raw.Type?.lowercased() {
        case "movie": .movie
        case "series": .series
        case "episode": .episode
        default: .video
        }
        let durationSec = Double(raw.RunTimeTicks ?? 0) / Self.ticksPerSecond
        let positionSec = Double(raw.UserData?.PlaybackPositionTicks ?? 0) / Self.ticksPerSecond
        let posterURL = raw.ImageTags?["Primary"].flatMap { imageURL(itemID: raw.Id, type: "Primary", tag: $0, maxWidth: 640) }
        let backdropID = raw.ParentBackdropItemId ?? raw.Id
        let backdropTag = raw.BackdropImageTags?.first
        let backdropURL = backdropTag.flatMap { imageURL(itemID: backdropID, type: "Backdrop", tag: $0, maxWidth: 1920) } ?? posterURL

        let versions: [MediaVersion] = (raw.MediaSources ?? []).map { src in
            MediaVersion(
                id: src.Id,
                label: src.Name ?? src.Container?.uppercased() ?? "Direct Play",
                streamURL: directStreamURL(itemID: raw.Id, mediaSourceID: src.Id),
                headers: ["X-Emby-Token": accessToken],
                fileSizeBytes: src.Size ?? 0
            )
        }

        let fallbackVersions = versions.isEmpty ? [
            MediaVersion(
                id: raw.Id,
                label: "Direct Stream",
                streamURL: directStreamURL(itemID: raw.Id),
                headers: ["X-Emby-Token": accessToken]
            ),
        ] : versions

        let chapters = (raw.Chapters ?? []).enumerated().map { idx, ch in
            Chapter(
                id: "\(raw.Id)-ch-\(idx)",
                title: ch.Name ?? "Chapter \(idx + 1)",
                startSec: Double(ch.StartPositionTicks ?? 0) / Self.ticksPerSecond
            )
        }

        let epCode: String? = if let s = raw.ParentIndexNumber, let e = raw.IndexNumber {
            String(format: "S%02dE%02d", s, e)
        } else {
            nil
        }

        return MediaItem(
            id: "\(source.id):\(raw.Id)",
            mediaKey: "\(source.kind.rawValue)://\(source.id)/\(raw.Id)",
            sourceID: source.id,
            sourceName: source.name,
            sourceKind: source.kind,
            kind: kind,
            title: raw.SeriesName ?? raw.Name,
            subtitle: raw.SeriesName != nil ? raw.Name : (raw.Genres?.prefix(2).joined(separator: " · ") ?? ""),
            overview: raw.Overview ?? "",
            year: raw.ProductionYear,
            rating: raw.CommunityRating,
            genres: raw.Genres ?? [],
            posterURL: posterURL,
            backdropURL: backdropURL,
            durationSec: durationSec,
            positionSec: positionSec,
            watched: raw.UserData?.Played ?? false,
            isFavorite: raw.UserData?.IsFavorite ?? false,
            episodeCode: epCode,
            searchTokens: [raw.Name, raw.SeriesName ?? "", raw.Overview ?? ""].joined(separator: " "),
            versions: fallbackVersions,
            chapters: chapters
        )
    }

    private static func normalizedBaseURL(_ raw: String) -> URL? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let url = URL(string: trimmed), let scheme = url.scheme?.lowercased(), scheme == "http" || scheme == "https" else {
            return nil
        }
        return url
    }

    private static func validateHTTP(_ response: URLResponse, data: Data) throws {
        guard let http = response as? HTTPURLResponse else {
            throw MediaClientError.invalidResponse("Non-HTTP response")
        }
        if http.statusCode == 401 || http.statusCode == 403 {
            throw MediaClientError.unauthorized
        }
        guard (200..<300).contains(http.statusCode) else {
            let body = String(data: data.prefix(200), encoding: .utf8) ?? ""
            throw MediaClientError.httpStatus(http.statusCode, body)
        }
    }

    private struct JellyItemsEnvelope: Decodable {
        let Items: [JellyItem]
    }

    private struct JellyUserData: Decodable {
        let PlaybackPositionTicks: Int64?
        let Played: Bool?
        let IsFavorite: Bool?
    }

    private struct JellyChapter: Decodable {
        let StartPositionTicks: Int64?
        let Name: String?
    }

    private struct JellySource: Decodable {
        let Id: String
        let Name: String?
        let Container: String?
        let Size: Int64?
    }

    private struct JellyItem: Decodable {
        let Id: String
        let Name: String
        let `Type`: String?
        let CollectionType: String?
        let RunTimeTicks: Int64?
        let IndexNumber: Int?
        let ParentIndexNumber: Int?
        let ProductionYear: Int?
        let SeriesName: String?
        let Overview: String?
        let ParentBackdropItemId: String?
        let CommunityRating: Double?
        let Genres: [String]?
        let ImageTags: [String: String]?
        let BackdropImageTags: [String]?
        let Chapters: [JellyChapter]?
        let MediaSources: [JellySource]?
        let UserData: JellyUserData?
    }
}

// MARK: - Plex Client (Matches internal/vfs/plex.go)

public struct PlexConnection: Codable, Hashable, Sendable {
    public var protocolName: String
    public var address: String
    public var uri: String
    public var port: Int
    public var local: Bool
    public var relay: Bool

    enum CodingKeys: String, CodingKey {
        case protocolName = "protocol"
        case address
        case uri
        case port
        case local
        case relay
    }

    public init(protocolName: String, address: String, uri: String, port: Int, local: Bool, relay: Bool) {
        self.protocolName = protocolName
        self.address = address
        self.uri = uri
        self.port = port
        self.local = local
        self.relay = relay
    }
}

public struct PlexServerResource: Codable, Hashable, Sendable {
    public var name: String
    public var clientIdentifier: String
    public var accessToken: String
    public var owned: Bool
    public var connections: [PlexConnection]

    public init(name: String, clientIdentifier: String, accessToken: String, owned: Bool, connections: [PlexConnection]) {
        self.name = name
        self.clientIdentifier = clientIdentifier
        self.accessToken = accessToken
        self.owned = owned
        self.connections = connections
    }
}

public struct PlexPINResponse: Codable, Hashable, Sendable {
    public var id: Int64
    public var code: String
    public var authToken: String?
}

public final class PlexClient: Sendable {
    public let source: MediaSource
    public let token: String
    public let clientID: String
    private let baseURL: URL
    private let session: URLSession

    public init(source: MediaSource, token: String, clientID: String, session: URLSession = .shared) throws {
        guard let url = URL(string: source.endpoint.trimmingCharacters(in: .whitespacesAndNewlines)),
              let scheme = url.scheme?.lowercased(), scheme == "http" || scheme == "https"
        else {
            throw MediaClientError.invalidEndpoint(source.endpoint)
        }
        self.source = source
        self.token = token
        self.clientID = clientID.isEmpty ? "beeplayer-\(source.id)" : clientID
        self.baseURL = url
        self.session = session
    }

    /// Exact ranking logic matching `BestPlexConnectionURL` in `internal/vfs/plex.go`:
    /// prefers local direct > remote direct > relay, HTTPS beats HTTP within each tier.
    public static func bestConnectionURL(for server: PlexServerResource) -> String? {
        var best: String?
        var bestRank = 6
        for conn in server.connections {
            guard let url = URL(string: conn.uri),
                  let scheme = url.scheme?.lowercased(),
                  scheme == "http" || scheme == "https"
            else { continue }
            var score = 0
            if conn.relay {
                score = 4
            } else if !conn.local {
                score = 2
            }
            if scheme == "http" {
                score += 1
            }
            if score < bestRank {
                best = url.absoluteString
                bestRank = score
            }
        }
        return best
    }

    public static func createPIN(clientID: String, session: URLSession = .shared) async throws -> PlexPINResponse {
        var request = URLRequest(url: URL(string: "https://plex.tv/api/v2/pins?strong=true")!)
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue(clientID, forHTTPHeaderField: "X-Plex-Client-Identifier")
        request.setValue("BeePlayer", forHTTPHeaderField: "X-Plex-Product")
        request.setValue("0.2", forHTTPHeaderField: "X-Plex-Version")

        let (data, response) = try await session.data(for: request)
        guard let http = response as? HTTPURLResponse, (200..<300).contains(http.statusCode) else {
            throw MediaClientError.invalidResponse("Failed to request Plex PIN")
        }
        return try JSONDecoder().decode(PlexPINResponse.self, from: data)
    }

    public static func pollPIN(id: Int64, clientID: String, session: URLSession = .shared) async throws -> PlexPINResponse {
        var request = URLRequest(url: URL(string: "https://plex.tv/api/v2/pins/\(id)")!)
        request.httpMethod = "GET"
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue(clientID, forHTTPHeaderField: "X-Plex-Client-Identifier")
        request.setValue("BeePlayer", forHTTPHeaderField: "X-Plex-Product")
        request.setValue("0.2", forHTTPHeaderField: "X-Plex-Version")

        let (data, response) = try await session.data(for: request)
        guard let http = response as? HTTPURLResponse, (200..<300).contains(http.statusCode) else {
            throw MediaClientError.invalidResponse("Failed to poll Plex PIN")
        }
        return try JSONDecoder().decode(PlexPINResponse.self, from: data)
    }

    public func listSections() async throws -> [RemoteLibraryView] {
        let data = try await get(path: "library/sections")
        struct SectionEnvelope: Decodable {
            struct Container: Decodable {
                struct Directory: Decodable {
                    let key: String
                    let title: String
                    let type: String?
                }
                let Directory: [Directory]?
            }
            let MediaContainer: Container
        }
        let decoded = try JSONDecoder().decode(SectionEnvelope.self, from: data)
        return (decoded.MediaContainer.Directory ?? []).map {
            RemoteLibraryView(id: $0.key, name: $0.title, collectionType: $0.type ?? "")
        }
    }

    public func listOnDeck() async throws -> [MediaItem] {
        let data = try await get(path: "library/onDeck")
        return try decodeMetadataItems(data)
    }

    public func listSectionItems(sectionKey: String) async throws -> [MediaItem] {
        let data = try await get(path: "library/sections/\(sectionKey)/all")
        return try decodeMetadataItems(data)
    }

    public func mediaURL(partKey: String) -> URL {
        let trimmed = partKey.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        var components = URLComponents(url: baseURL.appendingPathComponent(trimmed), resolvingAgainstBaseURL: false)!
        components.queryItems = [URLQueryItem(name: "X-Plex-Token", value: token)]
        return components.url ?? baseURL
    }

    private func get(path: String) async throws -> Data {
        var request = URLRequest(url: baseURL.appendingPathComponent(path))
        request.httpMethod = "GET"
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue(clientID, forHTTPHeaderField: "X-Plex-Client-Identifier")
        request.setValue("BeePlayer", forHTTPHeaderField: "X-Plex-Product")
        request.setValue("0.2", forHTTPHeaderField: "X-Plex-Version")
        if !token.isEmpty {
            request.setValue(token, forHTTPHeaderField: "X-Plex-Token")
        }
        let (data, response) = try await session.data(for: request)
        guard let http = response as? HTTPURLResponse else {
            throw MediaClientError.invalidResponse("Non-HTTP Plex response")
        }
        if http.statusCode == 401 || http.statusCode == 403 {
            throw MediaClientError.unauthorized
        }
        guard (200..<300).contains(http.statusCode) else {
            throw MediaClientError.httpStatus(http.statusCode, "")
        }
        return data
    }

    private func decodeMetadataItems(_ data: Data) throws -> [MediaItem] {
        struct PlexEnvelope: Decodable {
            struct Container: Decodable {
                struct Part: Decodable {
                    let key: String
                    let size: Int64?
                }
                struct Media: Decodable {
                    let videoResolution: String?
                    let videoCodec: String?
                    let audioCodec: String?
                    let Part: [Part]?
                }
                struct Metadata: Decodable {
                    let ratingKey: String
                    let type: String?
                    let title: String
                    let grandparentTitle: String?
                    let summary: String?
                    let year: Int?
                    let rating: Double?
                    let duration: Double?
                    let viewOffset: Double?
                    let thumb: String?
                    let art: String?
                    let parentIndex: Int?
                    let index: Int?
                    let Media: [Media]?
                }
                let Metadata: [Metadata]?
            }
            let MediaContainer: Container
        }

        let decoded = try JSONDecoder().decode(PlexEnvelope.self, from: data)
        return (decoded.MediaContainer.Metadata ?? []).map { m in
            let kind: MediaKind = switch m.type?.lowercased() {
            case "movie": .movie
            case "show": .series
            case "episode": .episode
            default: .video
            }
            let versions: [MediaVersion] = (m.Media ?? []).enumerated().compactMap { idx, media in
                guard let part = media.Part?.first else { return nil }
                return MediaVersion(
                    id: "\(m.ratingKey)-v\(idx)",
                    label: (media.videoResolution ?? "Direct").uppercased(),
                    streamURL: mediaURL(partKey: part.key),
                    headers: ["X-Plex-Token": token],
                    fileSizeBytes: part.size ?? 0,
                    videoMetadata: VideoStreamMetadata(
                        videoCodec: (media.videoCodec ?? "HEVC").uppercased(),
                        audioCodec: (media.audioCodec ?? "AAC").uppercased()
                    )
                )
            }
            let epCode: String? = if let s = m.parentIndex, let e = m.index {
                String(format: "S%02dE%02d", s, e)
            } else {
                nil
            }
            return MediaItem(
                id: "\(source.id):\(m.ratingKey)",
                mediaKey: "plex://\(source.id)/\(m.ratingKey)",
                sourceID: source.id,
                sourceName: source.name,
                sourceKind: .plex,
                kind: kind,
                title: m.grandparentTitle ?? m.title,
                subtitle: m.grandparentTitle != nil ? m.title : "",
                overview: m.summary ?? "",
                year: m.year,
                rating: m.rating,
                posterURL: m.thumb.map { mediaURL(partKey: $0) },
                backdropURL: (m.art ?? m.thumb).map { mediaURL(partKey: $0) },
                durationSec: (m.duration ?? 0) / 1000.0,
                positionSec: (m.viewOffset ?? 0) / 1000.0,
                episodeCode: epCode,
                searchTokens: [m.title, m.grandparentTitle ?? "", m.summary ?? ""].joined(separator: " "),
                versions: versions
            )
        }
    }
}

// MARK: - WebDAV Client + SyncStorageBackend (Matches internal/vfs/webdav.go)

public struct WebDAVEntry: Identifiable, Hashable, Sendable {
    public var id: String { path }
    public var path: String
    public var displayName: String
    public var isDirectory: Bool
    public var contentLength: Int64
}

public final class WebDAVClient: SyncStorageBackend, Sendable {
    public let baseURL: URL
    public let username: String?
    public let password: String?
    public let bearerToken: String?
    private let session: URLSession

    private static let propfindBody = """
    <?xml version="1.0"?><propfind xmlns="DAV:"><prop><displayname/><resourcetype/><getcontentlength/><getlastmodified/><getetag/></prop></propfind>
    """

    public init(
        endpoint: String,
        username: String? = nil,
        password: String? = nil,
        bearerToken: String? = nil,
        session: URLSession = .shared
    ) throws {
        guard let url = URL(string: endpoint.trimmingCharacters(in: .whitespacesAndNewlines)),
              let scheme = url.scheme?.lowercased(), scheme == "http" || scheme == "https"
        else {
            throw MediaClientError.invalidEndpoint(endpoint)
        }
        self.baseURL = url
        self.username = username
        self.password = password
        self.bearerToken = bearerToken
        self.session = session
    }

    public func listDirectory(_ folderPath: String = "/") async throws -> [WebDAVEntry] {
        let targetURL = resolveURL(path: folderPath)
        var request = URLRequest(url: targetURL)
        request.httpMethod = "PROPFIND"
        request.setValue("1", forHTTPHeaderField: "Depth")
        request.setValue("application/xml; charset=utf-8", forHTTPHeaderField: "Content-Type")
        request.httpBody = Data(Self.propfindBody.utf8)
        applyAuth(to: &request)

        let (data, response) = try await session.data(for: request)
        guard let http = response as? HTTPURLResponse else {
            throw MediaClientError.invalidResponse("Non-HTTP WebDAV response")
        }
        if http.statusCode == 401 || http.statusCode == 403 {
            throw MediaClientError.unauthorized
        }
        guard (200..<300).contains(http.statusCode) else {
            throw MediaClientError.httpStatus(http.statusCode, "PROPFIND failed")
        }
        return Self.parsePropfindXML(data, requestedFolderPath: targetURL.path)
    }

    public func listFiles(in folder: String) async throws -> [RemoteSyncEntry] {
        let entries = try await listDirectory(folder)
        return entries.map { RemoteSyncEntry(path: $0.path, isDirectory: $0.isDirectory) }
    }

    public func readFile(at path: String) async throws -> Data {
        var request = URLRequest(url: resolveURL(path: path))
        request.httpMethod = "GET"
        applyAuth(to: &request)
        let (data, response) = try await session.data(for: request)
        guard let http = response as? HTTPURLResponse, (200..<300).contains(http.statusCode) else {
            let code = (response as? HTTPURLResponse)?.statusCode ?? -1
            throw MediaClientError.httpStatus(code, "WebDAV GET failed")
        }
        return data
    }

    public func writeFile(at path: String, data: Data) async throws {
        var request = URLRequest(url: resolveURL(path: path))
        request.httpMethod = "PUT"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = data
        applyAuth(to: &request)
        let (_, response) = try await session.data(for: request)
        guard let http = response as? HTTPURLResponse, (200..<300).contains(http.statusCode) else {
            let code = (response as? HTTPURLResponse)?.statusCode ?? -1
            throw MediaClientError.httpStatus(code, "WebDAV PUT failed")
        }
    }

    public func streamURL(for path: String) -> URL {
        resolveURL(path: path)
    }

    public func authHeaders() -> [String: String] {
        if let bearerToken, !bearerToken.isEmpty {
            return ["Authorization": "Bearer \(bearerToken)"]
        }
        if let username, !username.isEmpty {
            let raw = "\(username):\(password ?? "")"
            let encoded = Data(raw.utf8).base64EncodedString()
            return ["Authorization": "Basic \(encoded)"]
        }
        return [:]
    }

    private func applyAuth(to request: inout URLRequest) {
        for (k, v) in authHeaders() {
            request.setValue(v, forHTTPHeaderField: k)
        }
    }

    private func resolveURL(path: String) -> URL {
        let cleaned = path.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        guard !cleaned.isEmpty else { return baseURL }
        return baseURL.appendingPathComponent(cleaned)
    }

    public static func parsePropfindXML(_ data: Data, requestedFolderPath: String = "/") -> [WebDAVEntry] {
        let delegate = PropfindXMLParserDelegate()
        let parser = XMLParser(data: data)
        parser.delegate = delegate
        parser.parse()

        let normalizedRequested = "/" + requestedFolderPath.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        return delegate.entries.filter { entry in
            let normalizedEntry = "/" + entry.path.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
            return normalizedEntry != normalizedRequested
        }
    }

    private final class PropfindXMLParserDelegate: NSObject, XMLParserDelegate {
        var entries: [WebDAVEntry] = []
        private var currentHref = ""
        private var currentName = ""
        private var currentLength: Int64 = 0
        private var currentIsCollection = false
        private var currentElement = ""
        private var inResponse = false

        func parser(_ parser: XMLParser, didStartElement elementName: String, namespaceURI: String?, qualifiedName qName: String?, attributes attributeDict: [String: String] = [:]) {
            let local = elementName.split(separator: ":").last.map(String.init)?.lowercased() ?? elementName.lowercased()
            currentElement = local
            if local == "response" {
                inResponse = true
                currentHref = ""
                currentName = ""
                currentLength = 0
                currentIsCollection = false
            } else if local == "collection" && inResponse {
                currentIsCollection = true
            }
        }

        func parser(_ parser: XMLParser, foundCharacters string: String) {
            guard inResponse else { return }
            switch currentElement {
            case "href": currentHref += string
            case "displayname": currentName += string
            case "getcontentlength":
                if let val = Int64(string.trimmingCharacters(in: .whitespacesAndNewlines)) {
                    currentLength = val
                }
            default: break
            }
        }

        func parser(_ parser: XMLParser, didEndElement elementName: String, namespaceURI: String?, qualifiedName qName: String?) {
            let local = elementName.split(separator: ":").last.map(String.init)?.lowercased() ?? elementName.lowercased()
            if local == "response" && inResponse {
                inResponse = false
                let rawHref = currentHref.trimmingCharacters(in: .whitespacesAndNewlines)
                let pathOnly = URL(string: rawHref)?.path ?? rawHref
                let decoded = pathOnly.removingPercentEncoding ?? pathOnly
                let trimmed = "/" + decoded.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
                let fallbackName = (trimmed as NSString).lastPathComponent
                let name = currentName.trimmingCharacters(in: .whitespacesAndNewlines)
                entries.append(
                    WebDAVEntry(
                        path: trimmed,
                        displayName: name.isEmpty ? fallbackName : name,
                        isDirectory: currentIsCollection,
                        contentLength: currentLength
                    )
                )
            }
            currentElement = ""
        }
    }
}

// MARK: - S3 / R2 Client with AWS SigV4 + SyncStorageBackend (Matches internal/vfs/s3_sigv4.go)

public enum AWSSigV4Signer {
    public static let emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

    public static func awsEscape(_ input: String, keepSlash: Bool) -> String {
        let digits = Array("0123456789ABCDEF".utf8)
        var out = Data()
        for byte in input.utf8 {
            let isUnreserved =
                (byte >= 0x61 && byte <= 0x7A) ||
                (byte >= 0x41 && byte <= 0x5A) ||
                (byte >= 0x30 && byte <= 0x39) ||
                byte == 0x2D || byte == 0x5F || byte == 0x2E || byte == 0x7E ||
                (keepSlash && byte == 0x2F)
            if isUnreserved {
                out.append(byte)
            } else {
                out.append(0x25) // '%'
                out.append(digits[Int(byte >> 4)])
                out.append(digits[Int(byte & 0x0F)])
            }
        }
        return String(data: out, encoding: .utf8) ?? input
    }

    public static func sign(
        request: inout URLRequest,
        region: String,
        accessKey: String,
        secretKey: String,
        sessionToken: String? = nil,
        payloadHash: String? = nil,
        now: Date = Date()
    ) {
        let dayFormatter = DateFormatter()
        dayFormatter.locale = Locale(identifier: "en_US_POSIX")
        dayFormatter.timeZone = TimeZone(secondsFromGMT: 0)
        dayFormatter.dateFormat = "yyyyMMdd"

        let tsFormatter = DateFormatter()
        tsFormatter.locale = Locale(identifier: "en_US_POSIX")
        tsFormatter.timeZone = TimeZone(secondsFromGMT: 0)
        tsFormatter.dateFormat = "yyyyMMdd'T'HHmmss'Z'"

        let day = dayFormatter.string(from: now)
        let timestamp = tsFormatter.string(from: now)
        let contentHash: String = if let payloadHash {
            payloadHash
        } else if let body = request.httpBody, !body.isEmpty {
            SHA256.hash(data: body).map { String(format: "%02x", $0) }.joined()
        } else {
            emptySHA256
        }

        request.setValue(timestamp, forHTTPHeaderField: "X-Amz-Date")
        request.setValue(contentHash, forHTTPHeaderField: "X-Amz-Content-Sha256")
        if let sessionToken, !sessionToken.isEmpty {
            request.setValue(sessionToken, forHTTPHeaderField: "X-Amz-Security-Token")
        }

        guard let url = request.url else { return }
        let host: String = if let port = url.port {
            "\(url.host ?? ""):\(port)"
        } else {
            url.host ?? ""
        }

        var canonicalHeaderMap: [String: String] = ["host": host]
        for (rawKey, rawVal) in request.allHTTPHeaderFields ?? [:] {
            let key = rawKey.lowercased()
            if key.hasPrefix("x-amz-") || key == "range" || key == "if-match" {
                let compact = rawVal.split(whereSeparator: \.isWhitespace).joined(separator: " ")
                canonicalHeaderMap[key] = compact
            }
        }

        let sortedHeaderKeys = canonicalHeaderMap.keys.sorted()
        let canonicalHeaders = sortedHeaderKeys.map { "\($0):\(canonicalHeaderMap[$0]!)\n" }.joined()
        let signedHeaders = sortedHeaderKeys.joined(separator: ";")

        let uri = url.path.isEmpty ? "/" : awsEscape(url.path, keepSlash: true)
        let canonicalQuery = canonicalQueryString(for: url)
        let method = request.httpMethod ?? "GET"

        let canonicalRequest = [
            method,
            uri,
            canonicalQuery,
            canonicalHeaders,
            signedHeaders,
            contentHash,
        ].joined(separator: "\n")

        let canonicalDigest = SHA256.hash(data: Data(canonicalRequest.utf8)).map { String(format: "%02x", $0) }.joined()
        let scope = "\(day)/\(region)/s3/aws4_request"
        let stringToSign = "AWS4-HMAC-SHA256\n\(timestamp)\n\(scope)\n\(canonicalDigest)"

        let kDate = hmacSHA256(key: Data("AWS4\(secretKey)".utf8), message: day)
        let kRegion = hmacSHA256(key: kDate, message: region)
        let kService = hmacSHA256(key: kRegion, message: "s3")
        let kSigning = hmacSHA256(key: kService, message: "aws4_request")
        let signature = hmacSHA256(key: kSigning, message: stringToSign).map { String(format: "%02x", $0) }.joined()

        request.setValue(
            "AWS4-HMAC-SHA256 Credential=\(accessKey)/\(scope), SignedHeaders=\(signedHeaders), Signature=\(signature)",
            forHTTPHeaderField: "Authorization"
        )
    }

    private static func canonicalQueryString(for url: URL) -> String {
        guard let components = URLComponents(url: url, resolvingAgainstBaseURL: false),
              let items = components.queryItems, !items.isEmpty
        else { return "" }
        let pairs = items.map { item -> (String, String) in
            (awsEscape(item.name, keepSlash: false), awsEscape(item.value ?? "", keepSlash: false))
        }.sorted { a, b in
            if a.0 != b.0 { return a.0 < b.0 }
            return a.1 < b.1
        }
        return pairs.map { "\($0.0)=\($0.1)" }.joined(separator: "&")
    }

    private static func hmacSHA256(key: Data, message: String) -> Data {
        let symKey = SymmetricKey(data: key)
        let mac = HMAC<SHA256>.authenticationCode(for: Data(message.utf8), using: symKey)
        return Data(mac)
    }
}

public final class S3Client: SyncStorageBackend, Sendable {
    public let endpointURL: URL
    public let bucket: String
    public let region: String
    public let accessKey: String
    public let secretKey: String
    public let sessionToken: String?
    public let forcePathStyle: Bool
    private let session: URLSession

    public init(
        endpoint: String,
        bucket: String,
        region: String = "auto",
        accessKey: String,
        secretKey: String,
        sessionToken: String? = nil,
        forcePathStyle: Bool = true,
        session: URLSession = .shared
    ) throws {
        guard let url = URL(string: endpoint.trimmingCharacters(in: .whitespacesAndNewlines)),
              let scheme = url.scheme?.lowercased(), scheme == "http" || scheme == "https"
        else {
            throw MediaClientError.invalidEndpoint(endpoint)
        }
        self.endpointURL = url
        self.bucket = bucket
        self.region = region.isEmpty ? "us-east-1" : region
        self.accessKey = accessKey
        self.secretKey = secretKey
        self.sessionToken = sessionToken
        self.forcePathStyle = forcePathStyle
        self.session = session
    }

    public func objectURL(key: String) -> URL {
        let cleanKey = key.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        if forcePathStyle {
            var url = endpointURL.appendingPathComponent(bucket)
            if !cleanKey.isEmpty {
                url = url.appendingPathComponent(cleanKey)
            }
            return url
        }
        var components = URLComponents(url: endpointURL, resolvingAgainstBaseURL: false)!
        components.host = "\(bucket).\(components.host ?? "")"
        let base = components.url ?? endpointURL
        return cleanKey.isEmpty ? base : base.appendingPathComponent(cleanKey)
    }

    public func listFiles(in folder: String) async throws -> [RemoteSyncEntry] {
        let trimmed = folder.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        let prefix = trimmed.isEmpty ? "" : "\(trimmed)/"
        var components = URLComponents(url: objectURL(key: ""), resolvingAgainstBaseURL: false)!
        var query = [
            URLQueryItem(name: "list-type", value: "2"),
            URLQueryItem(name: "delimiter", value: "/"),
        ]
        if !prefix.isEmpty {
            query.append(URLQueryItem(name: "prefix", value: prefix))
        }
        components.queryItems = query

        var request = URLRequest(url: components.url ?? objectURL(key: ""))
        request.httpMethod = "GET"
        AWSSigV4Signer.sign(request: &request, region: region, accessKey: accessKey, secretKey: secretKey, sessionToken: sessionToken)

        let (data, response) = try await session.data(for: request)
        guard let http = response as? HTTPURLResponse, (200..<300).contains(http.statusCode) else {
            let code = (response as? HTTPURLResponse)?.statusCode ?? -1
            throw MediaClientError.httpStatus(code, "S3 ListObjectsV2 failed")
        }
        return Self.parseListObjectsXML(data)
    }

    public func readFile(at path: String) async throws -> Data {
        var request = URLRequest(url: objectURL(key: path))
        request.httpMethod = "GET"
        AWSSigV4Signer.sign(request: &request, region: region, accessKey: accessKey, secretKey: secretKey, sessionToken: sessionToken)
        let (data, response) = try await session.data(for: request)
        guard let http = response as? HTTPURLResponse, (200..<300).contains(http.statusCode) else {
            let code = (response as? HTTPURLResponse)?.statusCode ?? -1
            throw MediaClientError.httpStatus(code, "S3 GET failed")
        }
        return data
    }

    public func writeFile(at path: String, data: Data) async throws {
        var request = URLRequest(url: objectURL(key: path))
        request.httpMethod = "PUT"
        request.httpBody = data
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        AWSSigV4Signer.sign(request: &request, region: region, accessKey: accessKey, secretKey: secretKey, sessionToken: sessionToken)
        let (_, response) = try await session.data(for: request)
        guard let http = response as? HTTPURLResponse, (200..<300).contains(http.statusCode) else {
            let code = (response as? HTTPURLResponse)?.statusCode ?? -1
            throw MediaClientError.httpStatus(code, "S3 PUT failed")
        }
    }

    public static func parseListObjectsXML(_ data: Data) -> [RemoteSyncEntry] {
        let delegate = S3ListXMLDelegate()
        let parser = XMLParser(data: data)
        parser.delegate = delegate
        parser.parse()
        return delegate.entries
    }

    private final class S3ListXMLDelegate: NSObject, XMLParserDelegate {
        var entries: [RemoteSyncEntry] = []
        private var currentElement = ""
        private var buffer = ""
        private var inContents = false
        private var inCommonPrefixes = false

        func parser(_ parser: XMLParser, didStartElement elementName: String, namespaceURI: String?, qualifiedName qName: String?, attributes attributeDict: [String: String] = [:]) {
            currentElement = elementName
            buffer = ""
            if elementName == "Contents" { inContents = true }
            if elementName == "CommonPrefixes" { inCommonPrefixes = true }
        }

        func parser(_ parser: XMLParser, foundCharacters string: String) {
            buffer += string
        }

        func parser(_ parser: XMLParser, didEndElement elementName: String, namespaceURI: String?, qualifiedName qName: String?) {
            let text = buffer.trimmingCharacters(in: .whitespacesAndNewlines)
            if inContents && elementName == "Key", !text.isEmpty {
                entries.append(RemoteSyncEntry(path: "/\(text)", isDirectory: text.hasSuffix("/")))
            } else if inCommonPrefixes && elementName == "Prefix", !text.isEmpty {
                entries.append(RemoteSyncEntry(path: "/\(text)", isDirectory: true))
            }
            if elementName == "Contents" { inContents = false }
            if elementName == "CommonPrefixes" { inCommonPrefixes = false }
            currentElement = ""
            buffer = ""
        }
    }
}

// MARK: - Direct HTTP Stream Client

public enum HTTPStreamClient {
    public static func makeMediaItem(from urlString: String, title: String? = nil, sourceID: String = "http-direct") throws -> MediaItem {
        let trimmed = urlString.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let url = URL(string: trimmed),
              let scheme = url.scheme?.lowercased(),
              scheme == "http" || scheme == "https"
        else {
            throw MediaClientError.invalidEndpoint(urlString)
        }
        let resolvedTitle = (title?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 }
            ?? url.deletingPathExtension().lastPathComponent
        let cleanTitle = resolvedTitle.isEmpty ? (url.host ?? "Network Stream") : resolvedTitle
        let version = MediaVersion(
            id: "direct-\(abs(url.absoluteString.hashValue))",
            label: url.pathExtension.isEmpty ? "Stream" : url.pathExtension.uppercased(),
            streamURL: url
        )
        return MediaItem(
            id: "http:\(abs(url.absoluteString.hashValue))",
            mediaKey: url.absoluteString,
            sourceID: sourceID,
            sourceName: "Direct HTTP",
            sourceKind: .http,
            kind: .video,
            title: cleanTitle,
            subtitle: url.host ?? "Network Stream",
            versions: [version]
        )
    }
}
