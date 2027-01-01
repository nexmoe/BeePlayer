import CryptoKit
import Foundation

/// Maps the tvOS models to the portable desktop projections.
public enum CinemaSyncProjection {
    public static let preferenceKeys = ["audioLanguage", "subLang", "subTextSize", "rememberedSpeed", "skipIntroMode"]
    private static let publicStrings = ["bucket", "region", "prefix", "share", "root", "libraryId", "library_id",
                                        "host", "port", "endpoint", "url", "publicBaseURL", "public_base_url"]
    private static let publicBools = ["forcePathStyle", "force_path_style", "guest", "useTLS"]

    public static func mediaKey(sourceID: String, path: String) -> String {
        "file:" + SyncV2Crypto.hex(SHA256.hash(data: Data("\(sourceID)\u{0}\(path)".utf8)))
    }

    public static func portableMediaKey(_ key: String) -> String {
        guard key.contains("://") else { return key }
        return "legacy-url:" + SyncV2Crypto.hex(SHA256.hash(data: Data(key.utf8)))
    }

    public static func publicEndpoint(_ value: String) -> Bool {
        guard value.rangeOfCharacter(from: CharacterSet(charactersIn: "@?#\r\n\0")) == nil else { return false }
        if value.contains("://") {
            guard let components = URLComponents(string: value), let host = components.host, !host.isEmpty else { return false }
            return components.user == nil && components.password == nil && components.query == nil && components.fragment == nil &&
                components.scheme?.lowercased() != "file"
        }
        return true
    }

    private static func validSourceID(_ value: String) -> Bool {
        value.range(of: #"^[\p{L}\p{N}_.:-]{1,160}$"#, options: .regularExpression) != nil
    }

    public struct NowPlaying: Codable, Equatable, Sendable {
        public static let minTTLSec: TimeInterval = 15 * 60
        public static let maxTTLSec: TimeInterval = 4 * 60 * 60
        public static let defaultTTLSec: TimeInterval = 2 * 60 * 60
        public static let bufferSec: TimeInterval = 15 * 60

        public var deviceID: String
        public var deviceName: String
        public var platform: String?
        public var mediaKey: String
        public var mediaID: String?
        public var episodeID: String?
        public var title: String?
        public var positionSec: Double?
        public var durationSec: Double?
        public var updatedAt: Int64

        enum CodingKeys: String, CodingKey {
            case deviceID = "device_id", deviceName = "device_name", platform, mediaKey = "media_key",
                 mediaID = "media_id", episodeID = "episode_id", title,
                 positionSec = "position_sec", durationSec = "duration_sec", updatedAt = "updated_at"
        }

        public init(deviceID: String, deviceName: String, platform: String? = "tvos", mediaKey: String,
                    mediaID: String? = nil, episodeID: String? = nil, title: String? = nil,
                    positionSec: Double? = nil, durationSec: Double? = nil, updatedAt: Int64) {
            self.deviceID = deviceID
            self.deviceName = deviceName
            self.platform = platform
            self.mediaKey = mediaKey
            self.mediaID = mediaID
            self.episodeID = episodeID
            self.title = title
            self.positionSec = positionSec
            self.durationSec = durationSec
            self.updatedAt = updatedAt
        }

        public var expiresAt: Date {
            guard updatedAt > 0 else { return .distantPast }
            var ttl = Self.defaultTTLSec
            if let durationSec, durationSec.isFinite, durationSec > 0 {
                let pos = max(0, positionSec ?? 0)
                let rem = max(0, durationSec - pos)
                ttl = min(Self.maxTTLSec, max(Self.minTTLSec, rem + Self.bufferSec))
            }
            return Date(timeIntervalSince1970: Double(updatedAt) / 1_000.0).addingTimeInterval(ttl)
        }

        public func isFresh(now: Date = Date()) -> Bool {
            updatedAt > 0 && now < expiresAt
        }
    }

    private static func validDeviceID(_ value: String) -> Bool {
        let bytes = value.utf8
        func alphanumeric(_ byte: UInt8) -> Bool { (97...122).contains(byte) || (48...57).contains(byte) }
        guard (1...32).contains(bytes.count), let first = bytes.first, alphanumeric(first) else { return false }
        return bytes.allSatisfy { alphanumeric($0) || $0 == 45 || $0 == 95 }
    }

    public static func nowPlaying(from op: SyncV2Op) -> NowPlaying? {
        guard op.domain == .playback, op.kind == "now_playing", !op.deleted,
              let payload = op.payload,
              let value = try? payload.decode(NowPlaying.self),
              validDeviceID(op.entityKey), value.deviceID == op.entityKey,
              !value.mediaKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              value.mediaKey.utf8.count <= 16_384,
              !value.mediaKey.contains("/"), !value.mediaKey.contains("\\"), !value.mediaKey.utf8.contains(0),
              value.deviceName.utf8.count <= 160,
              value.updatedAt > 0,
              (value.positionSec ?? 0).isFinite, (value.positionSec ?? 0) >= 0,
              (value.durationSec ?? 0).isFinite, (value.durationSec ?? 0) >= 0
        else { return nil }
        return value
    }

    public static func filter(_ op: SyncV2Op) -> SyncV2Op? {
        let key = op.entityKey
        guard !key.utf8.contains(0), !op.deleted || op.payload == nil else { return nil }
        switch op.domain {
        case .playback:
            if op.kind == "now_playing" {
                guard validDeviceID(key) else { return nil }
                if !op.deleted, nowPlaying(from: op) == nil { return nil }
                return op
            }
            guard key.utf8.count <= 16_384, !key.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                  !key.contains("/"), !key.contains("\\"),
                  ["watch_progress", "favorites", "catalog_items", "catalog_plays"].contains(op.kind) else { return nil }
            if op.kind == "watch_progress", !op.deleted, op.payload?.object?["position_sec"]?.number == nil { return nil }
        case .library:
            guard op.kind == "sources", validSourceID(key) else { return nil }
            if !op.deleted {
                guard let raw = op.payload?.object, let kind = raw["kind"]?.string,
                      sourceKind(kind) != nil, let name = raw["name"]?.string else { return nil }
                let endpoint = raw["endpoint"]?.string ?? ""
                guard publicEndpoint(endpoint), !endpoint.hasPrefix("/"), !endpoint.hasPrefix("\\") else { return nil }
                let config = raw["config"]?.object ?? [:]
                var publicConfig: [String: SyncV2Value] = [:]
                for key in publicStrings {
                    if let value = config[key]?.string, publicEndpoint(value) { publicConfig[key] = .string(value) }
                }
                for key in publicBools {
                    if let value = config[key]?.bool { publicConfig[key] = .bool(value) }
                }
                var payload: [String: SyncV2Value] = [
                    "kind": .string(kind), "name": .string(name), "scan_enabled": raw["scan_enabled"] ?? .bool(false)
                ]
                if !endpoint.isEmpty { payload["endpoint"] = .string(endpoint) }
                if !publicConfig.isEmpty { payload["config"] = .object(publicConfig) }
                return SyncV2Op(domain: op.domain, kind: op.kind, entityKey: key, hlc: op.hlc, payload: .object(payload))
            }
        case .settings:
            guard op.kind == "preference", preferenceKeys.contains(key) else { return nil }
        case .pluginsReview:
            switch op.kind {
            case "plugin":
                if !op.deleted {
                    guard let raw = op.payload?.object,
                          let origin = raw["source"]?.string, ["bundled", "store", "github", "url"].contains(origin)
                    else { return nil }
                }
            case "review_clips", "review_subclips", "review_markers": break
            case "lut_favorites" where key == "reviewFavoriteLUTs": break
            default: return nil
            }
        case .secrets:
            guard op.kind == "credential", key.hasPrefix("source:"),
                  validSourceID(String(key.dropFirst("source:".count))) else { return nil }
            if !op.deleted {
                guard let encoded = op.payload?.object?["value"]?.string,
                      let bytes = Data(base64Encoded: encoded), !bytes.isEmpty else { return nil }
            }
        }
        return op
    }

    private static func sourceKind(_ kind: String) -> MediaSourceKind? {
        switch kind {
        case "r2": return .s3
        case "https": return .http
        default: return MediaSourceKind(rawValue: kind)
        }
    }

    public static func sourcePayload(_ source: MediaSource) -> SyncV2Value {
        var config: [String: SyncV2Value] = ["forcePathStyle": .bool(source.forcePathStyle)]
        for (key, value) in [("libraryId", source.libraryID), ("bucket", source.bucket), ("region", source.region),
                             ("prefix", source.prefix), ("share", source.networkShare)] {
            if let value { config[key] = .string(value) }
        }
        return .object([
            "kind": .string(source.kind.rawValue), "name": .string(source.name), "endpoint": .string(source.endpoint),
            "scan_enabled": .bool(source.scanEnabled), "config": .object(config)
        ])
    }

    public static func source(from op: SyncV2Op, preserving local: MediaSource?) -> MediaSource? {
        guard !op.deleted, let raw = op.payload?.object, let kindName = raw["kind"]?.string,
              let kind = sourceKind(kindName), let name = raw["name"]?.string else { return nil }
        let config = raw["config"]?.object ?? [:]
        var endpoint = raw["endpoint"]?.string ?? config["endpoint"]?.string ?? config["url"]?.string ?? config["host"]?.string ?? ""
        if !endpoint.isEmpty, !endpoint.contains("://"), [.smb, .ftp, .sftp, .nfs].contains(kind) {
            endpoint = kind.rawValue + "://" + endpoint + (config["port"]?.string.map { ":" + $0 } ?? "")
        }
        var source = local ?? MediaSource(id: op.entityKey, kind: kind, name: name, endpoint: endpoint)
        source.kind = kind
        source.name = name
        source.endpoint = endpoint
        source.libraryID = config["libraryId"]?.string ?? config["library_id"]?.string
        source.bucket = config["bucket"]?.string
        source.region = config["region"]?.string
        source.prefix = config["prefix"]?.string ?? config["root"]?.string
        source.networkShare = config["share"]?.string
        source.forcePathStyle = config["forcePathStyle"]?.bool ?? config["force_path_style"]?.bool ?? false
        source.scanEnabled = raw["scan_enabled"]?.bool ?? true
        return source
    }

    private struct Credential: Codable {
        var username: String?
        var password: String?
        var token: String?
        var apiKey: String?
        var accessKeyID: String?
        var secretAccessKey: String?
        var sessionToken: String?

        enum CodingKeys: String, CodingKey {
            case username = "Username", password = "Password", token = "Token", apiKey = "APIKey",
                 accessKeyID = "AccessKeyID", secretAccessKey = "SecretAccessKey", sessionToken = "SessionToken"
        }
    }

    public static func credentialPayload(username: String?, secret: SourceSecret) throws -> SyncV2Value? {
        let credential = Credential(username: username, password: secret.password, token: secret.accessToken,
                                    accessKeyID: secret.accessKeyID, secretAccessKey: secret.secretAccessKey,
                                    sessionToken: secret.sessionToken)
        if username == nil && secret == SourceSecret() { return nil }
        return .object(["value": .string(try SyncV2JSON.encode(credential).base64EncodedString())])
    }

    public static func credential(from op: SyncV2Op) -> (username: String?, secret: SourceSecret)? {
        guard let encoded = op.payload?.object?["value"]?.string, let bytes = Data(base64Encoded: encoded),
              let value = try? JSONDecoder().decode(Credential.self, from: bytes) else { return nil }
        return (value.username?.isEmpty == false ? value.username : nil,
                SourceSecret(accessToken: value.token?.isEmpty == false ? value.token : value.apiKey,
                             password: value.password, accessKeyID: value.accessKeyID,
                             secretAccessKey: value.secretAccessKey, sessionToken: value.sessionToken))
    }

    public static func preferences(_ settings: CinemaSettings) -> [String: SyncV2Value] {
        [
            "audioLanguage": .string(settings.preferredAudioLanguage),
            "subLang": .string(settings.preferredSubtitleLanguage),
            "subTextSize": .number(settings.subtitleFontSize),
            "rememberedSpeed": .number(settings.defaultPlaybackSpeed),
            "skipIntroMode": .string(settings.autoSkipIntro ? "auto" : "button")
        ]
    }

    public static func applyPreference(_ op: SyncV2Op, to settings: inout CinemaSettings) {
        let value = op.deleted ? preferences(CinemaSettings())[op.entityKey] : op.payload
        switch (op.entityKey, value) {
        case ("audioLanguage", .string(let language)): settings.preferredAudioLanguage = language
        case ("subLang", .string(let language)): settings.preferredSubtitleLanguage = language
        case ("subTextSize", _) where value?.number != nil: settings.subtitleFontSize = min(100, max(10, value?.number ?? 46))
        case ("rememberedSpeed", _) where value?.number != nil: settings.defaultPlaybackSpeed = min(4, max(0.25, value?.number ?? 1))
        case ("skipIntroMode", .string(let mode)): settings.autoSkipIntro = mode == "auto"
        default: break
        }
    }
}
