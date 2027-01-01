import Foundation

// MARK: - Navigation & Layout Constants

public enum CinemaDestination: String, CaseIterable, Identifiable, Codable, Sendable {
    case home
    case library
    case sources
    case settings

    public var id: String { rawValue }

    public var title: String {
        switch self {
        case .home: return "Home"
        case .library: return "Library"
        case .sources: return "Sources"
        case .settings: return "Settings"
        }
    }

    public var systemImage: String {
        switch self {
        case .home: return "house.fill"
        case .library: return "film.stack.fill"
        case .sources: return "externaldrive.connected.to.line.below.fill"
        case .settings: return "gearshape.fill"
        }
    }
}

public enum HomeFilterTab: String, CaseIterable, Identifiable, Codable, Sendable {
    case all = "All"
    case movies = "Movies"
    case series = "Series"
    case favorites = "Favorites"
    case recent = "Recent"

    public var id: String { rawValue }
}

// MARK: - Media Source & Server Configuration

public enum MediaSourceKind: String, CaseIterable, Identifiable, Codable, Sendable {
    case jellyfin
    case emby
    case plex
    case webdav
    case s3
    case http
    case smb
    case ftp
    case sftp
    case nfs

    public var id: String { rawValue }

    public var displayName: String {
        switch self {
        case .jellyfin: return "Jellyfin"
        case .emby: return "Emby"
        case .plex: return "Plex"
        case .webdav: return "WebDAV"
        case .s3: return "S3 / R2"
        case .http: return "HTTP Stream"
        case .smb: return "SMB"
        case .ftp: return "FTP"
        case .sftp: return "SFTP"
        case .nfs: return "NFS"
        }
    }

    public var hasServerCatalog: Bool { self == .jellyfin || self == .emby || self == .plex }

    public var usesPortableIndex: Bool { [.webdav, .s3, .smb, .ftp, .sftp, .nfs].contains(self) }

    public var systemImage: String {
        switch self {
        case .jellyfin, .emby: return "play.tv.fill"
        case .plex: return "server.rack"
        case .webdav: return "folder.fill.badge.person.crop"
        case .s3: return "icloud.fill"
        case .http: return "globe"
        case .smb, .ftp, .sftp, .nfs: return "folder.fill"
        }
    }
}

public struct MediaSource: Identifiable, Codable, Hashable, Sendable {
    public var id: String
    public var kind: MediaSourceKind
    public var name: String
    public var endpoint: String
    public var username: String?
    public var userID: String?
    public var libraryID: String?
    public var bucket: String?
    public var region: String?
    public var prefix: String?
    public var networkShare: String?
    public var forcePathStyle: Bool
    public var scanEnabled: Bool
    public var updatedAtMicros: Int64
    public var syncRev: Int64

    public init(
        id: String,
        kind: MediaSourceKind,
        name: String,
        endpoint: String,
        username: String? = nil,
        userID: String? = nil,
        libraryID: String? = nil,
        bucket: String? = nil,
        region: String? = nil,
        prefix: String? = nil,
        networkShare: String? = nil,
        forcePathStyle: Bool = false,
        scanEnabled: Bool = true,
        updatedAtMicros: Int64 = Int64(Date().timeIntervalSince1970 * 1_000_000),
        syncRev: Int64 = 1
    ) {
        self.id = id
        self.kind = kind
        self.name = name
        self.endpoint = endpoint
        self.username = username
        self.userID = userID
        self.libraryID = libraryID
        self.bucket = bucket
        self.region = region
        self.prefix = prefix
        self.networkShare = networkShare
        self.forcePathStyle = forcePathStyle
        self.scanEnabled = scanEnabled
        self.updatedAtMicros = updatedAtMicros
        self.syncRev = syncRev
    }
}

public struct SourceSecret: Codable, Hashable, Sendable {
    public var accessToken: String?
    public var password: String?
    public var accessKeyID: String?
    public var secretAccessKey: String?
    public var sessionToken: String?

    public init(
        accessToken: String? = nil,
        password: String? = nil,
        accessKeyID: String? = nil,
        secretAccessKey: String? = nil,
        sessionToken: String? = nil
    ) {
        self.accessToken = accessToken
        self.password = password
        self.accessKeyID = accessKeyID
        self.secretAccessKey = secretAccessKey
        self.sessionToken = sessionToken
    }
}

// MARK: - Media Models

public enum MediaKind: String, Codable, Hashable, Sendable {
    case movie
    case series
    case episode
    case video
}

public enum DynamicRangeFormat: String, Codable, Hashable, Sendable {
    case sdr = "SDR"
    case hdr10 = "HDR10"
    case hlg = "HLG"
    case dolbyVision = "Dolby Vision"

    public var isHDR: Bool {
        self != .sdr
    }
}

public struct VideoStreamMetadata: Codable, Hashable, Sendable {
    public var width: Int
    public var height: Int
    public var frameRate: Double
    public var dynamicRange: DynamicRangeFormat
    public var videoCodec: String
    public var audioCodec: String
    public var audioChannels: String

    public init(
        width: Int = 3840,
        height: Int = 2160,
        frameRate: Double = 23.976,
        dynamicRange: DynamicRangeFormat = .sdr,
        videoCodec: String = "HEVC",
        audioCodec: String = "Atmos",
        audioChannels: String = "7.1"
    ) {
        self.width = width
        self.height = height
        self.frameRate = frameRate
        self.dynamicRange = dynamicRange
        self.videoCodec = videoCodec
        self.audioCodec = audioCodec
        self.audioChannels = audioChannels
    }

    public var resolutionBadge: String {
        if width >= 3800 || height >= 2100 { return "4K" }
        if width >= 1900 || height >= 1000 { return "1080p" }
        if width >= 1200 || height >= 700 { return "720p" }
        return "SD"
    }
}

public struct MediaVersion: Identifiable, Codable, Hashable, Sendable {
    public var id: String
    public var label: String
    public var streamURL: URL
    public var headers: [String: String]
    public var fileSizeBytes: Int64
    public var videoMetadata: VideoStreamMetadata

    public init(
        id: String,
        label: String,
        streamURL: URL,
        headers: [String: String] = [:],
        fileSizeBytes: Int64 = 0,
        videoMetadata: VideoStreamMetadata = VideoStreamMetadata()
    ) {
        self.id = id
        self.label = label
        self.streamURL = streamURL
        self.headers = headers
        self.fileSizeBytes = fileSizeBytes
        self.videoMetadata = videoMetadata
    }

    public var formattedSize: String {
        guard fileSizeBytes > 0 else { return "" }
        let gb = Double(fileSizeBytes) / 1_073_741_824.0
        if gb >= 1.0 {
            return String(format: "%.1f GB", gb)
        }
        let mb = Double(fileSizeBytes) / 1_048_576.0
        return String(format: "%.0f MB", mb)
    }
}

public struct MediaSegment: Identifiable, Codable, Hashable, Sendable {
    public enum Kind: String, Codable, Hashable, Sendable {
        case intro
        case outro
        case recap
        case preview
        case commercial
    }

    public var id: String
    public var kind: Kind
    public var startSec: Double
    public var endSec: Double
    public var label: String?

    public init(id: String = UUID().uuidString, kind: Kind, startSec: Double, endSec: Double, label: String? = nil) {
        self.id = id
        self.kind = kind
        self.startSec = startSec
        self.endSec = endSec
        self.label = label
    }

    public var displayLabel: String {
        if let label, !label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return label
        }
        switch kind {
        case .intro: return "Skip Intro"
        case .outro: return "Skip Outro"
        case .recap: return "Skip Recap"
        case .preview: return "Skip Preview"
        case .commercial: return "Skip Ad"
        }
    }

    public func contains(position: Double) -> Bool {
        position >= startSec && position < endSec
    }
}

public struct Chapter: Identifiable, Codable, Hashable, Sendable {
    public var id: String
    public var title: String
    public var startSec: Double

    public init(id: String = UUID().uuidString, title: String, startSec: Double) {
        self.id = id
        self.title = title
        self.startSec = startSec
    }
}

public struct SubtitleTrack: Identifiable, Codable, Hashable, Sendable {
    public var id: Int
    public var title: String
    public var language: String
    public var codec: String
    public var isExternal: Bool
    public var externalURL: URL?

    public init(id: Int, title: String, language: String = "und", codec: String = "ass", isExternal: Bool = false, externalURL: URL? = nil) {
        self.id = id
        self.title = title
        self.language = language
        self.codec = codec
        self.isExternal = isExternal
        self.externalURL = externalURL
    }
}

public struct AudioTrack: Identifiable, Codable, Hashable, Sendable {
    public var id: Int
    public var title: String
    public var language: String
    public var codec: String
    public var channels: String

    public init(id: Int, title: String, language: String = "und", codec: String = "eac3", channels: String = "5.1") {
        self.id = id
        self.title = title
        self.language = language
        self.codec = codec
        self.channels = channels
    }
}

public struct Episode: Identifiable, Codable, Hashable, Sendable {
    public var id: String
    public var mediaKey: String
    public var seasonNumber: Int
    public var episodeNumber: Int
    public var title: String
    public var overview: String
    public var stillURL: URL?
    public var durationSec: Double
    public var positionSec: Double
    public var watched: Bool
    public var versions: [MediaVersion]
    public var segments: [MediaSegment]
    public var chapters: [Chapter]

    public init(
        id: String,
        mediaKey: String,
        seasonNumber: Int,
        episodeNumber: Int,
        title: String,
        overview: String = "",
        stillURL: URL? = nil,
        durationSec: Double = 0,
        positionSec: Double = 0,
        watched: Bool = false,
        versions: [MediaVersion] = [],
        segments: [MediaSegment] = [],
        chapters: [Chapter] = []
    ) {
        self.id = id
        self.mediaKey = mediaKey
        self.seasonNumber = seasonNumber
        self.episodeNumber = episodeNumber
        self.title = title
        self.overview = overview
        self.stillURL = stillURL
        self.durationSec = durationSec
        self.positionSec = positionSec
        self.watched = watched
        self.versions = versions
        self.segments = segments
        self.chapters = chapters
    }

    public var episodeCode: String {
        String(format: "S%02dE%02d", seasonNumber, episodeNumber)
    }

    public var progressRatio: Double {
        guard durationSec > 0 else { return 0 }
        return min(1, max(0, positionSec / durationSec))
    }
}

public struct Season: Identifiable, Codable, Hashable, Sendable {
    public var id: String
    public var seasonNumber: Int
    public var title: String
    public var episodes: [Episode]

    public init(id: String, seasonNumber: Int, title: String, episodes: [Episode]) {
        self.id = id
        self.seasonNumber = seasonNumber
        self.title = title
        self.episodes = episodes
    }
}

public struct MediaItem: Identifiable, Codable, Hashable, Sendable {
    public var id: String
    public var mediaKey: String
    public var sourceID: String
    public var sourceName: String
    public var sourceKind: MediaSourceKind
    public var kind: MediaKind
    public var title: String
    public var subtitle: String
    public var overview: String
    public var year: Int?
    public var rating: Double?
    public var genres: [String]
    public var posterURL: URL?
    public var backdropURL: URL?
    public var durationSec: Double
    public var positionSec: Double
    public var watched: Bool
    public var isFavorite: Bool
    public var lastPlayedAt: Date?
    public var episodeCode: String?
    public var searchTokens: String
    public var versions: [MediaVersion]
    public var seasons: [Season]
    public var segments: [MediaSegment]
    public var chapters: [Chapter]
    public var audioTracks: [AudioTrack]
    public var subtitleTracks: [SubtitleTrack]
    public var playingDevices: [String] = []
    public var playingUpdatedAt: Date? = nil

    enum CodingKeys: String, CodingKey {
        case id, mediaKey, sourceID, sourceName, sourceKind, kind, title, subtitle, overview,
             year, rating, genres, posterURL, backdropURL, durationSec, positionSec, watched,
             isFavorite, lastPlayedAt, episodeCode, searchTokens, versions, seasons, segments,
             chapters, audioTracks, subtitleTracks
    }

    public init(
        id: String,
        mediaKey: String,
        sourceID: String,
        sourceName: String,
        sourceKind: MediaSourceKind,
        kind: MediaKind,
        title: String,
        subtitle: String = "",
        overview: String = "",
        year: Int? = nil,
        rating: Double? = nil,
        genres: [String] = [],
        posterURL: URL? = nil,
        backdropURL: URL? = nil,
        durationSec: Double = 0,
        positionSec: Double = 0,
        watched: Bool = false,
        isFavorite: Bool = false,
        lastPlayedAt: Date? = nil,
        episodeCode: String? = nil,
        searchTokens: String = "",
        versions: [MediaVersion] = [],
        seasons: [Season] = [],
        segments: [MediaSegment] = [],
        chapters: [Chapter] = [],
        audioTracks: [AudioTrack] = [],
        subtitleTracks: [SubtitleTrack] = []
    ) {
        self.id = id
        self.mediaKey = mediaKey
        self.sourceID = sourceID
        self.sourceName = sourceName
        self.sourceKind = sourceKind
        self.kind = kind
        self.title = title
        self.subtitle = subtitle
        self.overview = overview
        self.year = year
        self.rating = rating
        self.genres = genres
        self.posterURL = posterURL
        self.backdropURL = backdropURL
        self.durationSec = durationSec
        self.positionSec = positionSec
        self.watched = watched
        self.isFavorite = isFavorite
        self.lastPlayedAt = lastPlayedAt
        self.episodeCode = episodeCode
        self.searchTokens = searchTokens
        self.versions = versions
        self.seasons = seasons
        self.segments = segments
        self.chapters = chapters
        self.audioTracks = audioTracks
        self.subtitleTracks = subtitleTracks
    }

    public var progressRatio: Double {
        guard durationSec > 0 else { return 0 }
        return min(1, max(0, positionSec / durationSec))
    }

    public var isPlaying: Bool { !playingDevices.isEmpty }

    public var playingDeviceSummary: String? {
        guard let first = playingDevices.first else { return nil }
        if playingDevices.count == 1 { return first }
        return "\(first) +\(playingDevices.count - 1)"
    }

    public var isInContinueWatching: Bool {
        if isPlaying { return true }
        guard !watched else { return false }
        let ratio = progressRatio
        return ratio >= 0.02 && ratio < 0.96
    }

    public var primaryVersion: MediaVersion? {
        versions.first
    }

    public var videoMetadata: VideoStreamMetadata {
        primaryVersion?.videoMetadata ?? VideoStreamMetadata()
    }
}

// MARK: - Top Shelf & Deep Links

public struct TopShelfItemSnapshot: Identifiable, Codable, Hashable, Sendable {
    public var id: String
    public var mediaKey: String
    public var title: String
    public var subtitle: String
    public var imageURL: URL?
    public var progressRatio: Double
    public var durationSec: Double
    public var positionSec: Double

    public init(
        id: String,
        mediaKey: String,
        title: String,
        subtitle: String,
        imageURL: URL?,
        progressRatio: Double,
        durationSec: Double,
        positionSec: Double
    ) {
        self.id = id
        self.mediaKey = mediaKey
        self.title = title
        self.subtitle = subtitle
        self.imageURL = imageURL
        self.progressRatio = progressRatio
        self.durationSec = durationSec
        self.positionSec = positionSec
    }

    public var playDeepLink: URL {
        var components = URLComponents()
        components.scheme = "beeplayer"
        components.host = "play"
        components.path = "/\(id)"
        components.queryItems = [
            URLQueryItem(name: "mediaKey", value: mediaKey),
            URLQueryItem(name: "resume", value: "1"),
        ]
        return components.url ?? URL(string: "beeplayer://play/\(id)")!
    }

    public var displayDeepLink: URL {
        var components = URLComponents()
        components.scheme = "beeplayer"
        components.host = "detail"
        components.path = "/\(id)"
        return components.url ?? URL(string: "beeplayer://detail/\(id)")!
    }
}

public enum BeeDeepLink: Equatable, Sendable {
    case play(itemID: String, mediaKey: String?, resume: Bool)
    case detail(itemID: String)
    case openURL(URL)

    public static func parse(_ url: URL) -> BeeDeepLink? {
        guard url.scheme?.lowercased() == "beeplayer" else { return nil }
        let host = url.host?.lowercased() ?? ""
        let trimmedPath = url.path.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        let query = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []

        switch host {
        case "play":
            guard !trimmedPath.isEmpty else { return nil }
            let mediaKey = query.first(where: { $0.name == "mediaKey" })?.value
            let resume = query.first(where: { $0.name == "resume" })?.value != "0"
            return .play(itemID: trimmedPath, mediaKey: mediaKey, resume: resume)
        case "detail":
            guard !trimmedPath.isEmpty else { return nil }
            return .detail(itemID: trimmedPath)
        case "open":
            if let raw = query.first(where: { $0.name == "url" })?.value, let streamURL = URL(string: raw) {
                return .openURL(streamURL)
            }
            return nil
        default:
            return nil
        }
    }
}

// MARK: - Settings

public struct CinemaSettings: Codable, Hashable, Sendable {
    // Video / HDR
    public var matchDynamicRange: Bool = true
    public var matchFrameRate: Bool = true
    public var enableEDR: Bool = true
    public var enableDolbyVision: Bool = true
    public var hdmiHandshakeDelaySec: Double = 2.0
    public var hdrOSDDimFactor: Double = 0.68
    public var hardwareDecoding: Bool = true

    // Audio / Passthrough
    public var audioPassthroughHDMI: Bool = false
    public var preferredAudioLanguage: String = "zh,en"
    public var defaultAudioDelayMs: Int = 0

    // Subtitles
    public var preferredSubtitleLanguage: String = "zh,en"
    public var subtitleFontSize: Double = 46
    public var subtitleHDRPeakNits: Int = 180
    public var defaultSubtitleDelayMs: Int = 0

    // Sync
    public var autoCloudSync: Bool = true
    public var cloudKitBackupEnabled: Bool = true
    public var syncSourceID: String?
    public var syncSnapshotPath: String = "/beeplayer-sync/state.json"
    // Optional backing fields preserve decoding of local settings written before Sync v2.
    private var v2Domains: SyncV2DomainSet?
    private var v2DesktopScanOnly: Bool?

    public var syncV2Domains: SyncV2DomainSet {
        get { v2Domains ?? .all }
        set { v2Domains = newValue }
    }

    public var syncV2DesktopScanOnly: Bool {
        get { v2DesktopScanOnly ?? true }
        set { v2DesktopScanOnly = newValue }
    }

    // Playback
    public var doublePressBackToExit: Bool = true
    public var autoSkipIntro: Bool = false
    public var nextEpisodeCountdownSec: Int = 30
    public var oledDimmerIdleSec: Int = 90
    public var defaultPlaybackSpeed: Double = 1.0

    public init() {}
}

// MARK: - Formatting Helpers (matching BeePlayer Cinema OSC)

public enum CinemaTimeFormatter {
    public static func format(_ seconds: Double) -> String {
        guard seconds.isFinite, seconds >= 0 else { return "0:00" }
        let total = Int(seconds.rounded(.down))
        let h = total / 3600
        let m = (total % 3600) / 60
        let s = total % 60
        if h > 0 {
            return String(format: "%d:%02d:%02d", h, m, s)
        }
        return String(format: "%d:%02d", m, s)
    }

    public static func formatSpeed(_ speed: Double) -> String {
        let clamped = (speed.isFinite && speed > 0) ? speed : 1.0
        let rounded = (clamped * 100).rounded() / 100
        if abs(rounded * 10 - (rounded * 10).rounded()) < 0.001 {
            return String(format: "%.1fx", rounded)
        }
        return String(format: "%.2fx", rounded)
    }
}
