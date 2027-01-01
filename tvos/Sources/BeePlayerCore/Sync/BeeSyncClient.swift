import CryptoKit
import Foundation
import Security

#if canImport(CloudKit)
import CloudKit
#endif

// MARK: - BeePlayer internal/sync Wire Protocol (SnapshotVersion = 1)

public enum BeeSyncConstants {
    public static let snapshotVersion = 1
    public static let maxSnapshotSize = 32 << 20 // 32 MiB
    public static let kindWatch = "watch_progress"
    public static let kindFavorite = "favorite"
    public static let kindSource = "source"
    public static let appGroupSuiteName = "group.com.beeplayer.tv"
}

public enum BeeSyncError: Error, LocalizedError, Equatable {
    case invalidDeviceID(String)
    case invalidSnapshotJSON
    case invalidChecksum
    case unsupportedVersion(Int)
    case snapshotTooLarge
    case slotMismatch
    case invalidRecord
    case storageNotConfigured
    case networkFailure(String)

    public var errorDescription: String? {
        switch self {
        case .invalidDeviceID(let id): return "Invalid sync device identifier: \(id)"
        case .invalidSnapshotJSON: return "Invalid sync snapshot JSON"
        case .invalidChecksum: return "Sync snapshot SHA-256 checksum mismatch"
        case .unsupportedVersion(let v): return "Unsupported sync snapshot version \(v)"
        case .snapshotTooLarge: return "Sync snapshot exceeds 32 MiB size limit"
        case .slotMismatch: return "Sync snapshot device or generation slot mismatch"
        case .invalidRecord: return "Invalid sync record payload"
        case .storageNotConfigured: return "No writable sync storage destination configured"
        case .networkFailure(let message): return "Sync network error: \(message)"
        }
    }
}

public struct SyncWatchValue: Codable, Hashable, Sendable {
    public var positionSec: Double
    public var durationSec: Double
    public var watched: Bool
    public var lastPlayedAt: Int64

    enum CodingKeys: String, CodingKey {
        case positionSec = "position_sec"
        case durationSec = "duration_sec"
        case watched
        case lastPlayedAt = "last_played_at"
    }

    public init(positionSec: Double, durationSec: Double, watched: Bool, lastPlayedAt: Int64) {
        self.positionSec = positionSec
        self.durationSec = durationSec
        self.watched = watched
        self.lastPlayedAt = lastPlayedAt
    }
}

public struct SyncSourceValue: Codable, Hashable, Sendable {
    public var kind: String
    public var name: String
    public var endpoint: String?
    public var config: [String: JSONCodableValue]?
    public var scanEnabled: Bool

    enum CodingKeys: String, CodingKey {
        case kind
        case name
        case endpoint
        case config
        case scanEnabled = "scan_enabled"
    }

    public init(
        kind: String,
        name: String,
        endpoint: String? = nil,
        config: [String: JSONCodableValue]? = nil,
        scanEnabled: Bool = true
    ) {
        self.kind = kind
        self.name = name
        self.endpoint = endpoint
        self.config = config
        self.scanEnabled = scanEnabled
    }
}

/// Strictly-typed public JSON value subset matching Go's `publicSourceConfig` whitelist.
public enum JSONCodableValue: Codable, Hashable, Sendable {
    case string(String)
    case bool(Bool)

    public init(from decoder: Decoder) throws {
        let container = try decoder.singleValueContainer()
        if let boolVal = try? container.decode(Bool.self) {
            self = .bool(boolVal)
            return
        }
        if let strVal = try? container.decode(String.self) {
            self = .string(strVal)
            return
        }
        throw DecodingError.typeMismatch(
            JSONCodableValue.self,
            DecodingError.Context(codingPath: decoder.codingPath, debugDescription: "Expected String or Bool")
        )
    }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.singleValueContainer()
        switch self {
        case .string(let v): try container.encode(v)
        case .bool(let v): try container.encode(v)
        }
    }

    public var stringValue: String? {
        if case .string(let s) = self { return s }
        return nil
    }

    public var boolValue: Bool? {
        if case .bool(let b) = self { return b }
        return nil
    }
}

public struct SyncRecord: Codable, Hashable, Sendable {
    public var kind: String
    public var key: String
    public var updatedAt: Int64 // Unix microseconds
    public var syncRev: Int64
    public var deleted: Bool?
    public var watch: SyncWatchValue?
    public var source: SyncSourceValue?

    enum CodingKeys: String, CodingKey {
        case kind
        case key
        case updatedAt = "updated_at"
        case syncRev = "sync_rev"
        case deleted
        case watch
        case source
    }

    public init(
        kind: String,
        key: String,
        updatedAt: Int64,
        syncRev: Int64,
        deleted: Bool = false,
        watch: SyncWatchValue? = nil,
        source: SyncSourceValue? = nil
    ) {
        self.kind = kind
        self.key = key
        self.updatedAt = updatedAt
        self.syncRev = syncRev
        self.deleted = deleted ? true : nil
        self.watch = watch
        self.source = source
    }

    public var isDeleted: Bool { deleted == true }

    /// Validates and strips private config keys identically to Go's `internal/library/sync_state.go`.
    public func canonicalized() throws -> SyncRecord {
        guard !key.isEmpty, key.utf8.count <= 16_384, syncRev >= 0, updatedAt >= 0, !key.contains("\0") else {
            throw BeeSyncError.invalidRecord
        }
        if isDeleted && (watch != nil || source != nil) {
            throw BeeSyncError.invalidRecord
        }
        var copy = self
        if copy.deleted == false {
            copy.deleted = nil
        }

        switch kind {
        case BeeSyncConstants.kindSource:
            guard SyncValidation.isValidPublicSourceID(key), watch == nil else {
                throw BeeSyncError.invalidRecord
            }
            if !isDeleted {
                guard var src = source else { throw BeeSyncError.invalidRecord }
                if let ep = src.endpoint, !SyncValidation.isValidPublicEndpoint(ep) {
                    throw BeeSyncError.invalidRecord
                }
                src.config = SyncValidation.sanitizePublicSourceConfig(src.config)
                copy.source = src
            }
        case BeeSyncConstants.kindWatch:
            guard source == nil else { throw BeeSyncError.invalidRecord }
            if !isDeleted {
                guard let w = watch,
                      w.positionSec.isFinite, w.durationSec.isFinite,
                      w.positionSec >= 0, w.durationSec >= 0
                else {
                    throw BeeSyncError.invalidRecord
                }
            }
        case BeeSyncConstants.kindFavorite:
            guard watch == nil, source == nil else { throw BeeSyncError.invalidRecord }
        default:
            throw BeeSyncError.invalidRecord
        }
        return copy
    }
}

public struct SyncSnapshot: Codable, Hashable, Sendable {
    public var version: Int
    public var device: String
    public var generation: UInt64
    public var records: [SyncRecord]

    public init(version: Int = BeeSyncConstants.snapshotVersion, device: String, generation: UInt64, records: [SyncRecord]) {
        self.version = version
        self.device = device
        self.generation = generation
        self.records = SyncCodec.orderedRecords(records)
    }
}

public enum SyncValidation {
    private static let deviceRegex = try! NSRegularExpression(pattern: #"^[a-z0-9][a-z0-9_-]{0,63}$"#)
    private static let snapshotNameRegex = try! NSRegularExpression(
        pattern: #"^beeplayer-sync-([a-z0-9][a-z0-9_-]{0,63})\.([01])\.json$"#
    )
    private static let sourceIDRegex = try! NSRegularExpression(pattern: #"^[\p{L}\p{N}_.:-]{1,160}$"#)

    private static let publicStringConfigFields: Set<String> = [
        "bucket", "region", "prefix", "share", "root",
        "publicBaseURL", "public_base_url",
        "libraryId", "library_id",
        "providerId", "provider_id",
        "port",
    ]

    private static let publicBoolConfigFields: Set<String> = [
        "forcePathStyle", "force_path_style", "guest", "useTLS",
    ]

    public static func isValidDeviceID(_ device: String) -> Bool {
        let range = NSRange(device.startIndex..<device.endIndex, in: device)
        return deviceRegex.firstMatch(in: device, range: range) != nil
    }

    public static func parseSnapshotFilename(_ baseName: String) -> (device: String, slot: UInt64)? {
        let range = NSRange(baseName.startIndex..<baseName.endIndex, in: baseName)
        guard let match = snapshotNameRegex.firstMatch(in: baseName, range: range),
              let devRange = Range(match.range(at: 1), in: baseName),
              let slotRange = Range(match.range(at: 2), in: baseName),
              let slot = UInt64(baseName[slotRange])
        else {
            return nil
        }
        return (String(baseName[devRange]), slot)
    }

    public static func snapshotFilename(device: String, generation: UInt64) -> String {
        "beeplayer-sync-\(device).\(generation % 2).json"
    }

    public static func isValidPublicSourceID(_ id: String) -> Bool {
        let range = NSRange(id.startIndex..<id.endIndex, in: id)
        return sourceIDRegex.firstMatch(in: id, range: range) != nil
    }

    public static func isValidPublicEndpoint(_ endpoint: String) -> Bool {
        let forbidden = CharacterSet(charactersIn: "@?#\r\n\0")
        if endpoint.rangeOfCharacter(from: forbidden) != nil {
            return false
        }
        if endpoint.contains("://") {
            guard let url = URL(string: endpoint),
                  url.user == nil,
                  url.password == nil,
                  url.query == nil,
                  url.fragment == nil,
                  let host = url.host,
                  !host.isEmpty
            else {
                return false
            }
        }
        return true
    }

    public static func sanitizePublicSourceConfig(_ raw: [String: JSONCodableValue]?) -> [String: JSONCodableValue]? {
        guard let raw else { return nil }
        var out: [String: JSONCodableValue] = [:]
        for (field, value) in raw {
            if publicStringConfigFields.contains(field), let text = value.stringValue, isValidPublicEndpoint(text) {
                out[field] = .string(text)
            } else if publicBoolConfigFields.contains(field), let enabled = value.boolValue {
                out[field] = .bool(enabled)
            }
        }
        return out.isEmpty ? nil : out
    }
}

// MARK: - Envelope Codec (Matches internal/sync/snapshot.go)

public enum SyncCodec {
    public static func orderedRecords(_ records: [SyncRecord]) -> [SyncRecord] {
        records.sorted { a, b in
            if a.kind != b.kind { return a.kind < b.kind }
            return a.key < b.key
        }
    }

    public static func compareRecords(_ a: SyncRecord, _ b: SyncRecord) -> Int {
        if a.updatedAt != b.updatedAt {
            return a.updatedAt < b.updatedAt ? -1 : 1
        }
        if a.syncRev != b.syncRev {
            return a.syncRev < b.syncRev ? -1 : 1
        }
        if a.isDeleted != b.isDeleted {
            return a.isDeleted ? 1 : -1
        }
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        let left = (try? encoder.encode(a)) ?? Data()
        let right = (try? encoder.encode(b)) ?? Data()
        if left == right { return 0 }
        return left.lexicographicallyPrecedes(right) ? -1 : 1
    }

    public static func encodeSnapshot(_ snapshot: SyncSnapshot) throws -> Data {
        guard SyncValidation.isValidDeviceID(snapshot.device), snapshot.generation > 0 else {
            throw BeeSyncError.invalidDeviceID(snapshot.device)
        }
        let canonical = SyncSnapshot(
            version: snapshot.version,
            device: snapshot.device,
            generation: snapshot.generation,
            records: try snapshot.records.map { try $0.canonicalized() }
        )
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        let payloadData = try encoder.encode(canonical)
        let digest = SHA256.hash(data: payloadData)
        let checksumHex = digest.map { String(format: "%02x", $0) }.joined()

        guard let payloadString = String(data: payloadData, encoding: .utf8) else {
            throw BeeSyncError.invalidSnapshotJSON
        }
        let envelopeJSON = "{\"sha256\":\"\(checksumHex)\",\"snapshot\":\(payloadString)}"
        let data = Data(envelopeJSON.utf8)
        guard data.count <= BeeSyncConstants.maxSnapshotSize else {
            throw BeeSyncError.snapshotTooLarge
        }
        return data
    }

    public static func decodeSnapshot(_ data: Data) throws -> SyncSnapshot {
        guard data.count <= BeeSyncConstants.maxSnapshotSize else {
            throw BeeSyncError.snapshotTooLarge
        }
        let (checksum, payloadBytes) = try extractEnvelopeFields(data)
        let computed = SHA256.hash(data: payloadBytes).map { String(format: "%02x", $0) }.joined()
        guard computed == checksum else {
            throw BeeSyncError.invalidChecksum
        }

        struct VersionProbe: Decodable {
            let version: Int
        }
        guard let probe = try? JSONDecoder().decode(VersionProbe.self, from: payloadBytes) else {
            throw BeeSyncError.invalidSnapshotJSON
        }
        guard probe.version == BeeSyncConstants.snapshotVersion else {
            throw BeeSyncError.unsupportedVersion(probe.version)
        }

        guard let snapshot = try? JSONDecoder().decode(SyncSnapshot.self, from: payloadBytes),
              SyncValidation.isValidDeviceID(snapshot.device),
              snapshot.generation > 0
        else {
            throw BeeSyncError.invalidSnapshotJSON
        }
        _ = try snapshot.records.map { try $0.canonicalized() }
        return snapshot
    }

    /// Extracts the exact raw byte slice of `"snapshot"` without re-serializing JSON
    /// so SHA-256 verification matches Go's `json.RawMessage` byte-for-byte.
    private static func extractEnvelopeFields(_ data: Data) throws -> (checksum: String, payload: Data) {
        let bytes = Array(data)
        var idx = 0

        func skipWS() {
            while idx < bytes.count {
                let b = bytes[idx]
                if b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D {
                    idx += 1
                } else {
                    break
                }
            }
        }

        func readStringLiteral() throws -> String {
            skipWS()
            guard idx < bytes.count, bytes[idx] == 0x22 else { throw BeeSyncError.invalidSnapshotJSON }
            let start = idx
            idx += 1
            var escaped = false
            while idx < bytes.count {
                let b = bytes[idx]
                idx += 1
                if escaped {
                    escaped = false
                    continue
                }
                if b == 0x5C {
                    escaped = true
                } else if b == 0x22 {
                    let literal = Data(bytes[start..<idx])
                    guard let decoded = try? JSONDecoder().decode(String.self, from: literal) else {
                        throw BeeSyncError.invalidSnapshotJSON
                    }
                    return decoded
                }
            }
            throw BeeSyncError.invalidSnapshotJSON
        }

        func readRawJSONValue() throws -> Data {
            skipWS()
            guard idx < bytes.count else { throw BeeSyncError.invalidSnapshotJSON }
            let start = idx
            let first = bytes[idx]
            if first == 0x7B || first == 0x5B { // '{' or '['
                var depth = 0
                var inString = false
                var escaped = false
                while idx < bytes.count {
                    let b = bytes[idx]
                    idx += 1
                    if inString {
                        if escaped {
                            escaped = false
                        } else if b == 0x5C {
                            escaped = true
                        } else if b == 0x22 {
                            inString = false
                        }
                        continue
                    }
                    if b == 0x22 {
                        inString = true
                    } else if b == 0x7B || b == 0x5B {
                        depth += 1
                    } else if b == 0x7D || b == 0x5D {
                        depth -= 1
                        if depth == 0 {
                            return Data(bytes[start..<idx])
                        }
                    }
                }
                throw BeeSyncError.invalidSnapshotJSON
            }
            throw BeeSyncError.invalidSnapshotJSON
        }

        skipWS()
        guard idx < bytes.count, bytes[idx] == 0x7B else { throw BeeSyncError.invalidSnapshotJSON }
        idx += 1

        var checksum: String?
        var payload: Data?

        while true {
            skipWS()
            guard idx < bytes.count else { throw BeeSyncError.invalidSnapshotJSON }
            if bytes[idx] == 0x7D {
                idx += 1
                break
            }
            let key = try readStringLiteral()
            skipWS()
            guard idx < bytes.count, bytes[idx] == 0x3A else { throw BeeSyncError.invalidSnapshotJSON }
            idx += 1
            switch key {
            case "sha256":
                checksum = try readStringLiteral()
            case "snapshot":
                payload = try readRawJSONValue()
            default:
                throw BeeSyncError.invalidSnapshotJSON
            }
            skipWS()
            guard idx < bytes.count else { throw BeeSyncError.invalidSnapshotJSON }
            if bytes[idx] == 0x2C {
                idx += 1
            } else if bytes[idx] == 0x7D {
                idx += 1
                break
            } else {
                throw BeeSyncError.invalidSnapshotJSON
            }
        }
        skipWS()
        guard idx == bytes.count, let checksum, let payload else {
            throw BeeSyncError.invalidSnapshotJSON
        }
        return (checksum, payload)
    }
}

// MARK: - Sync Storage Abstraction

public struct RemoteSyncEntry: Hashable, Sendable {
    public var path: String
    public var isDirectory: Bool

    public init(path: String, isDirectory: Bool) {
        self.path = path
        self.isDirectory = isDirectory
    }
}

public protocol SyncStorageBackend: Sendable {
    func listFiles(in folder: String) async throws -> [RemoteSyncEntry]
    func readFile(at path: String) async throws -> Data
    func writeFile(at path: String, data: Data) async throws
}

public actor InMemorySyncStorage: SyncStorageBackend {
    private var files: [String: Data] = [:]

    public init(initial: [String: Data] = [:]) {
        self.files = initial
    }

    public func listFiles(in folder: String) async throws -> [RemoteSyncEntry] {
        let prefix = normalizeFolder(folder)
        return files.keys.compactMap { path -> RemoteSyncEntry? in
            let normalized = normalizePath(path)
            let dir = (normalized as NSString).deletingLastPathComponent
            let cleanDir = dir == "" ? "/" : dir
            guard cleanDir == prefix else { return nil }
            return RemoteSyncEntry(path: normalized, isDirectory: false)
        }
    }

    public func readFile(at path: String) async throws -> Data {
        let key = normalizePath(path)
        guard let data = files[key] else {
            throw BeeSyncError.networkFailure("File not found: \(key)")
        }
        return data
    }

    public func writeFile(at path: String, data: Data) async throws {
        files[normalizePath(path)] = data
    }

    public func allFiles() -> [String: Data] {
        files
    }

    private func normalizeFolder(_ folder: String) -> String {
        let trimmed = folder.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        return trimmed.isEmpty ? "/" : "/\(trimmed)"
    }

    private func normalizePath(_ path: String) -> String {
        let trimmed = path.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        return "/\(trimmed)"
    }
}

// MARK: - Local Sync State & BeeSyncClient

public struct LocalSyncState: Codable, Hashable, Sendable {
    public var records: [String: SyncRecord] // keyed by "\(kind)|\(key)"

    public init(records: [SyncRecord] = []) {
        var map: [String: SyncRecord] = [:]
        for record in records {
            map[Self.compositeKey(kind: record.kind, key: record.key)] = record
        }
        self.records = map
    }

    public static func compositeKey(kind: String, key: String) -> String {
        "\(kind)|\(key)"
    }

    public var orderedRecords: [SyncRecord] {
        SyncCodec.orderedRecords(Array(records.values))
    }

    public mutating func upsert(_ record: SyncRecord) {
        guard let canonical = try? record.canonicalized() else { return }
        let ck = Self.compositeKey(kind: canonical.kind, key: canonical.key)
        if let existing = records[ck], SyncCodec.compareRecords(existing, canonical) >= 0 {
            return
        }
        records[ck] = canonical
    }

    public mutating func merge(_ incoming: [SyncRecord]) {
        for record in incoming {
            upsert(record)
        }
    }
}

public struct SyncRunResult: Equatable, Sendable {
    public var mergedRecordCount: Int
    public var publishedGeneration: UInt64?
    public var deviceCount: Int
    public var syncedAt: Date
}

public actor BeeSyncClient {
    public let deviceID: String
    private var localState: LocalSyncState

    public static func makeCloudSyncV2Engine(
        backend: any CloudKitSyncV2Backend, device: SyncV2Device, fileURL: URL, localStorageKey: Data,
        legacyMasterKey: Data?, filter: @escaping @Sendable (SyncV2Op) -> SyncV2Op?
    ) throws -> SyncV2Engine {
        try SyncV2Engine(transport: CloudKitSyncV2Transport(backend: backend), device: device,
                         fileURL: fileURL, localStorageKey: localStorageKey, legacyMasterKey: legacyMasterKey,
                         foregroundPollInterval: 15, lanWakeup: BonjourLANWakeup(), filter: filter)
    }

    public init(deviceID: String, initialState: LocalSyncState = LocalSyncState()) throws {
        guard SyncValidation.isValidDeviceID(deviceID) else {
            throw BeeSyncError.invalidDeviceID(deviceID)
        }
        self.deviceID = deviceID
        self.localState = initialState
    }

    public func currentState() -> LocalSyncState {
        localState
    }

    public func replaceState(_ state: LocalSyncState) {
        self.localState = state
    }

    public func recordWatchProgress(
        mediaKey: String,
        positionSec: Double,
        durationSec: Double,
        watched: Bool,
        now: Date = Date()
    ) {
        let micros = Int64(now.timeIntervalSince1970 * 1_000_000)
        let ck = LocalSyncState.compositeKey(kind: BeeSyncConstants.kindWatch, key: mediaKey)
        let nextRev = (localState.records[ck]?.syncRev ?? 0) + 1
        let record = SyncRecord(
            kind: BeeSyncConstants.kindWatch,
            key: mediaKey,
            updatedAt: micros,
            syncRev: nextRev,
            watch: SyncWatchValue(
                positionSec: max(0, positionSec),
                durationSec: max(0, durationSec),
                watched: watched,
                lastPlayedAt: micros
            )
        )
        localState.upsert(record)
    }

    public func recordFavorite(mediaKey: String, isFavorite: Bool, now: Date = Date()) {
        let micros = Int64(now.timeIntervalSince1970 * 1_000_000)
        let ck = LocalSyncState.compositeKey(kind: BeeSyncConstants.kindFavorite, key: mediaKey)
        let nextRev = (localState.records[ck]?.syncRev ?? 0) + 1
        let record = SyncRecord(
            kind: BeeSyncConstants.kindFavorite,
            key: mediaKey,
            updatedAt: micros,
            syncRev: nextRev,
            deleted: !isFavorite
        )
        localState.upsert(record)
    }

    public func recordSource(_ source: MediaSource, deleted: Bool = false, now: Date = Date()) {
        let micros = Int64(now.timeIntervalSince1970 * 1_000_000)
        let ck = LocalSyncState.compositeKey(kind: BeeSyncConstants.kindSource, key: source.id)
        let nextRev = (localState.records[ck]?.syncRev ?? 0) + 1
        var config: [String: JSONCodableValue] = [:]
        if let bucket = source.bucket { config["bucket"] = .string(bucket) }
        if let region = source.region { config["region"] = .string(region) }
        if let prefix = source.prefix { config["prefix"] = .string(prefix) }
        if let libraryID = source.libraryID { config["library_id"] = .string(libraryID) }
        if source.forcePathStyle { config["force_path_style"] = .bool(true) }

        let value = deleted ? nil : SyncSourceValue(
            kind: source.kind.rawValue,
            name: source.name,
            endpoint: source.endpoint,
            config: SyncValidation.sanitizePublicSourceConfig(config),
            scanEnabled: source.scanEnabled
        )
        let record = SyncRecord(
            kind: BeeSyncConstants.kindSource,
            key: source.id,
            updatedAt: micros,
            syncRev: nextRev,
            deleted: deleted,
            source: value
        )
        localState.upsert(record)
    }

    /// Executes BeePlayer's alternating-slot sync cycle matching `internal/sync/sync.go`.
    public func sync(storage: SyncStorageBackend, folder: String) async throws -> SyncRunResult {
        let normalizedFolder = normalizeFolder(folder)
        let entries = try await storage.listFiles(in: normalizedFolder)

        var latestByDevice: [String: SyncSnapshot] = [:]
        var malformedByDevice: [String: Error] = [:]

        for entry in entries where !entry.isDirectory {
            let base = (entry.path as NSString).lastPathComponent
            guard let parsed = SyncValidation.parseSnapshotFilename(base) else { continue }
            let expectedPath = joinFolder(normalizedFolder, base)
            guard normalizePath(entry.path) == expectedPath else { continue }

            do {
                let data = try await storage.readFile(at: expectedPath)
                let snap = try SyncCodec.decodeSnapshot(data)
                guard snap.device == parsed.device, snap.generation % 2 == parsed.slot else {
                    malformedByDevice[parsed.device] = BeeSyncError.slotMismatch
                    continue
                }
                if let existing = latestByDevice[snap.device] {
                    if snap.generation > existing.generation {
                        latestByDevice[snap.device] = snap
                    }
                } else {
                    latestByDevice[snap.device] = snap
                }
            } catch let error as BeeSyncError {
                if case .unsupportedVersion = error {
                    throw error
                }
                malformedByDevice[parsed.device] = error
            }
        }

        for (device, err) in malformedByDevice where latestByDevice[device] == nil {
            throw err
        }

        var incoming: [SyncRecord] = []
        for device in latestByDevice.keys.sorted() {
            if let snap = latestByDevice[device] {
                incoming.append(contentsOf: snap.records)
            }
        }
        if !incoming.isEmpty {
            localState.merge(incoming)
        }

        let currentOrdered = localState.orderedRecords
        let previousLocal = latestByDevice[deviceID]

        if let previousLocal, previousLocal.generation > 0 {
            let encoder = JSONEncoder()
            encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
            let prevBytes = try encoder.encode(SyncCodec.orderedRecords(previousLocal.records))
            let currBytes = try encoder.encode(currentOrdered)
            if prevBytes == currBytes {
                return SyncRunResult(
                    mergedRecordCount: incoming.count,
                    publishedGeneration: nil,
                    deviceCount: latestByDevice.count,
                    syncedAt: Date()
                )
            }
        }

        let nextGeneration = (previousLocal?.generation ?? 0) + 1
        let newSnapshot = SyncSnapshot(
            version: BeeSyncConstants.snapshotVersion,
            device: deviceID,
            generation: nextGeneration,
            records: currentOrdered
        )
        let encoded = try SyncCodec.encodeSnapshot(newSnapshot)
        let fileName = SyncValidation.snapshotFilename(device: deviceID, generation: nextGeneration)
        try await storage.writeFile(at: joinFolder(normalizedFolder, fileName), data: encoded)

        return SyncRunResult(
            mergedRecordCount: incoming.count,
            publishedGeneration: nextGeneration,
            deviceCount: latestByDevice.count,
            syncedAt: Date()
        )
    }

    private func normalizeFolder(_ folder: String) -> String {
        let trimmed = folder.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        return trimmed.isEmpty ? "/" : "/\(trimmed)"
    }

    private func normalizePath(_ path: String) -> String {
        let trimmed = path.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        return "/\(trimmed)"
    }

    private func joinFolder(_ folder: String, _ file: String) -> String {
        folder == "/" ? "/\(file)" : "\(folder)/\(file)"
    }
}

// MARK: - Keychain Persistent Store (Survives tvOS Caches Purges)

public final class KeychainCredentialStore: Sendable {
    public let service: String
    public let accessGroup: String?

    public init(service: String = "com.beeplayer.tv.credentials", accessGroup: String? = nil) {
        self.service = service
        self.accessGroup = accessGroup
    }

    public func saveData(_ data: Data, account: String, synchronizable: Bool = false) throws {
        let status = withKeychainQuery(account: account, synchronizable: synchronizable) { query in
            var item = query
            item[kSecValueData as String] = data
            item[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlock
            let added = SecItemAdd(item as CFDictionary, nil)
            guard added == errSecDuplicateItem else { return added }
            return SecItemUpdate(query as CFDictionary, [kSecValueData as String: data] as CFDictionary)
        }
        guard status == errSecSuccess else {
            throw NSError(domain: NSOSStatusErrorDomain, code: Int(status))
        }
    }

    public func loadData(account: String, synchronizable: Bool = false) -> Data? {
        try? readData(account: account, synchronizable: synchronizable)
    }

    func readData(account: String, synchronizable: Bool) throws -> Data? {
        var result: AnyObject?
        let status = withKeychainQuery(account: account, synchronizable: synchronizable) { query in
            var query = query
            query[kSecReturnData as String] = true
            query[kSecMatchLimit as String] = kSecMatchLimitOne
            return SecItemCopyMatching(query as CFDictionary, &result)
        }
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess else {
            throw NSError(domain: NSOSStatusErrorDomain, code: Int(status))
        }
        return result as? Data
    }

    public func delete(account: String, synchronizable: Bool = false) {
        _ = withKeychainQuery(account: account, synchronizable: synchronizable) { query in
            SecItemDelete(query as CFDictionary)
        }
    }

    public func saveCodable<T: Encodable>(_ value: T, account: String) throws {
        let data = try JSONEncoder().encode(value)
        try saveData(data, account: account)
    }

    public func loadCodable<T: Decodable>(_ type: T.Type, account: String) -> T? {
        guard let data = loadData(account: account) else { return nil }
        return try? JSONDecoder().decode(type, from: data)
    }

    public func stableDeviceID() -> String {
        let key = "beeplayer.sync.device_id"
        if let data = loadData(account: key),
           let id = String(data: data, encoding: .utf8),
           SyncValidation.isValidDeviceID(id)
        {
            return id
        }
        let generated = "appletv-\(UUID().uuidString.prefix(8).lowercased())"
        try? saveData(Data(generated.utf8), account: key)
        return generated
    }

    private func withKeychainQuery(
        account: String, synchronizable: Bool, operation: ([String: Any]) -> OSStatus
    ) -> OSStatus {
        var query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
        ]
        if let accessGroup {
            query[kSecAttrAccessGroup as String] = accessGroup
        }
        if synchronizable {
            query[kSecAttrSynchronizable as String] = kCFBooleanTrue
            let status = operation(query)
            #if os(macOS)
            // macOS can report an unentitled read as item-not-found.
            let missingEntitlement = status == errSecMissingEntitlement ||
                (status == errSecItemNotFound && !Self.hasDataProtectionEntitlement)
            #else
            let missingEntitlement = status == errSecMissingEntitlement
            #endif
            guard missingEntitlement else { return status }
            query.removeValue(forKey: kSecAttrSynchronizable as String)
        }
        return operation(query)
    }

    #if os(macOS)
    private static let hasDataProtectionEntitlement: Bool = {
        guard let task = SecTaskCreateFromSelf(nil) else { return false }
        return ["com.apple.application-identifier", "keychain-access-groups"].contains { name in
            SecTaskCopyValueForEntitlement(task, name as CFString, nil) != nil
        }
    }()
    #endif
}

// MARK: - CloudKit + Persistent Recovery Envelope (Zero Data Loss on Caches Purge)

public struct TVPersistentBackup: Codable, Hashable, Sendable {
    public var sources: [MediaSource]
    public var syncState: LocalSyncState
    public var settings: CinemaSettings
    public var updatedAt: Date

    public init(sources: [MediaSource], syncState: LocalSyncState, settings: CinemaSettings, updatedAt: Date = Date()) {
        self.sources = sources
        self.syncState = syncState
        self.settings = settings
        self.updatedAt = updatedAt
    }
}

public actor CloudKitRecoveryStore {
    private let keychain: KeychainCredentialStore
    private let keychainBackupAccount = "beeplayer.tv.persistent_backup.v1"
    private let cloudKitRecordType = "BeePlayerTVState"
    private let cloudKitRecordName = "primary-cinema-state"
    private let containerIdentifier: String?

    public init(
        keychain: KeychainCredentialStore = KeychainCredentialStore(),
        containerIdentifier: String? = nil
    ) {
        self.keychain = keychain
        self.containerIdentifier = containerIdentifier
    }

    /// Saves resiliently to Keychain (always survives `Library/Caches` purge) and
    /// mirrors to iCloud Private CloudKit Database when available.
    public func persist(_ backup: TVPersistentBackup, pushToCloudKit: Bool = true) async {
        try? keychain.saveCodable(backup, account: keychainBackupAccount)

        #if canImport(CloudKit)
        guard pushToCloudKit else { return }
        guard let data = try? JSONEncoder().encode(backup) else { return }
        let container: CKContainer = containerIdentifier.map { CKContainer(identifier: $0) } ?? CKContainer.default()
        let db = container.privateCloudDatabase
        let recordID = CKRecord.ID(recordName: cloudKitRecordName)
        let record = (try? await db.record(for: recordID)) ?? CKRecord(recordType: cloudKitRecordType, recordID: recordID)
        record["payload"] = data as CKRecordValue
        record["updatedAt"] = backup.updatedAt as CKRecordValue
        _ = try? await db.save(record)
        #endif
    }

    /// Recovers state automatically if tvOS purged `Library/Caches` by consulting
    /// Keychain first and merging any newer snapshot from CloudKit Private DB.
    public func restore(allowCloudKit: Bool = true) async -> TVPersistentBackup? {
        let localBackup = keychain.loadCodable(TVPersistentBackup.self, account: keychainBackupAccount)

        #if canImport(CloudKit)
        if allowCloudKit {
            let container: CKContainer = containerIdentifier.map { CKContainer(identifier: $0) } ?? CKContainer.default()
            let db = container.privateCloudDatabase
            let recordID = CKRecord.ID(recordName: cloudKitRecordName)
            if let record = try? await db.record(for: recordID),
               let payload = record["payload"] as? Data,
               let remoteBackup = try? JSONDecoder().decode(TVPersistentBackup.self, from: payload)
            {
                if let localBackup, localBackup.updatedAt >= remoteBackup.updatedAt {
                    return localBackup
                }
                try? keychain.saveCodable(remoteBackup, account: keychainBackupAccount)
                return remoteBackup
            }
        }
        #endif

        return localBackup
    }
}

// MARK: - Top Shelf App Group Shared Store

public enum TopShelfSharedStore {
    private static let continueKey = "beeplayer.topshelf.continue_watching.v1"
    private static let featuredKey = "beeplayer.topshelf.featured.v1"

    public static func save(continueWatching: [TopShelfItemSnapshot], featured: [TopShelfItemSnapshot]) {
        guard let defaults = UserDefaults(suiteName: BeeSyncConstants.appGroupSuiteName) ?? Optional(UserDefaults.standard) else {
            return
        }
        if let data = try? JSONEncoder().encode(continueWatching) {
            defaults.set(data, forKey: continueKey)
        }
        if let data = try? JSONEncoder().encode(featured) {
            defaults.set(data, forKey: featuredKey)
        }
    }

    public static func loadContinueWatching() -> [TopShelfItemSnapshot] {
        guard let defaults = UserDefaults(suiteName: BeeSyncConstants.appGroupSuiteName) ?? Optional(UserDefaults.standard),
              let data = defaults.data(forKey: continueKey),
              let decoded = try? JSONDecoder().decode([TopShelfItemSnapshot].self, from: data)
        else {
            return []
        }
        return decoded
    }

    public static func loadFeatured() -> [TopShelfItemSnapshot] {
        guard let defaults = UserDefaults(suiteName: BeeSyncConstants.appGroupSuiteName) ?? Optional(UserDefaults.standard),
              let data = defaults.data(forKey: featuredKey),
              let decoded = try? JSONDecoder().decode([TopShelfItemSnapshot].self, from: data)
        else {
            return []
        }
        return decoded
    }
}
