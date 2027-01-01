import CryptoKit
import Foundation

public enum SyncV2Value: Codable, Equatable, Sendable {
    case null, bool(Bool), integer(Int64), unsigned(UInt64), number(Double), string(String)
    case array([Self]), object([String: Self])

    public init(from decoder: Decoder) throws {
        let value = try decoder.singleValueContainer()
        if value.decodeNil() { self = .null }
        else if let item = try? value.decode(Bool.self) { self = .bool(item) }
        else if let item = try? value.decode(Int64.self) { self = .integer(item) }
        else if let item = try? value.decode(UInt64.self) { self = .unsigned(item) }
        else if let item = try? value.decode(Double.self) { self = .number(item) }
        else if let item = try? value.decode(String.self) { self = .string(item) }
        else if let item = try? value.decode([Self].self) { self = .array(item) }
        else { self = .object(try value.decode([String: Self].self)) }
    }

    public func encode(to encoder: Encoder) throws {
        var value = encoder.singleValueContainer()
        switch self {
        case .null: try value.encodeNil()
        case .bool(let item): try value.encode(item)
        case .integer(let item): try value.encode(item)
        case .unsigned(let item): try value.encode(item)
        case .number(let item): try value.encode(item)
        case .string(let item): try value.encode(item)
        case .array(let item): try value.encode(item)
        case .object(let item): try value.encode(item)
        }
    }

    public init<T: Encodable>(encoding value: T) throws {
        self = try JSONDecoder().decode(Self.self, from: SyncV2JSON.encode(value))
    }

    public func decode<T: Decodable>(_ type: T.Type) throws -> T {
        try JSONDecoder().decode(type, from: SyncV2JSON.encode(self))
    }

    public var object: [String: Self]? { if case .object(let value) = self { return value }; return nil }
    public var array: [Self]? { if case .array(let value) = self { return value }; return nil }
    public var string: String? { if case .string(let value) = self { return value }; return nil }
    public var bool: Bool? { if case .bool(let value) = self { return value }; return nil }

    public var number: Double? {
        switch self {
        case .number(let value): return value
        case .integer(let value): return Double(value)
        case .unsigned(let value): return Double(value)
        default: return nil
        }
    }
}

public struct SyncV2Op: Codable, Equatable, Sendable {
    public let domain: SyncV2Domain
    public let kind: String
    public let entityKey: String
    public let hlc: SyncV2HLC
    private let deletedFlag: Bool?
    public let payload: SyncV2Value?
    public var deleted: Bool { deletedFlag == true }

    public init(domain: SyncV2Domain, kind: String, entityKey: String, hlc: SyncV2HLC,
                deleted: Bool = false, payload: SyncV2Value? = nil) {
        self.domain = domain
        self.kind = kind
        self.entityKey = entityKey
        self.hlc = hlc
        self.deletedFlag = deleted ? true : nil
        self.payload = payload
    }

    enum CodingKeys: String, CodingKey {
        case domain, kind, entityKey = "entity_key", hlc, deletedFlag = "deleted", payload
    }

    var valid: Bool { !kind.isEmpty && !entityKey.isEmpty && hlc.isValid }
    var identity: String { "\(domain.rawValue):\(kind.utf8.count):\(kind)\(entityKey)" }
}

public enum SyncV2Merge {
    public static let tombstoneRetentionMS: UInt64 = 90 * 24 * 60 * 60 * 1000

    public static func shouldRejectWatchRollback(_ old: SyncV2Op, _ next: SyncV2Op) -> Bool {
        let a = old.hlc.physicalMS
        let b = next.hlc.physicalMS
        guard !old.deleted, !next.deleted, max(a, b) - min(a, b) <= 60_000,
              let oldPayload = old.payload?.object, let newPayload = next.payload?.object else { return false }
        let position = newPayload["position_sec"]?.number ?? 0
        return newPayload["watched"]?.bool != true && position < 15 &&
            (oldPayload["watched"]?.bool == true || (oldPayload["position_sec"]?.number ?? 0) - position >= 15)
    }

    public static func shouldApply(_ incoming: SyncV2Op, over local: SyncV2Op?) -> Bool {
        guard let local else { return true }
        if incoming.domain == .library, ["media_item", "media_items"].contains(incoming.kind),
           !incoming.deleted, !local.deleted, let next = incoming.payload?.object, let old = local.payload?.object {
            let locked = next["scrape_locked"]?.bool == true
            let wasLocked = old["scrape_locked"]?.bool == true
            if locked != wasLocked {
                if locked { return !(old["scrape_locked_override"]?.bool == true && local.hlc > incoming.hlc) }
                return next["scrape_locked_override"]?.bool == true && incoming.hlc > local.hlc
            }
        }
        if incoming.domain == .playback, incoming.kind == "watch_progress", incoming.hlc != local.hlc {
            return incoming.hlc > local.hlc
                ? !shouldRejectWatchRollback(local, incoming)
                : shouldRejectWatchRollback(incoming, local)
        }
        if incoming.hlc != local.hlc { return incoming.hlc > local.hlc }
        if incoming.deleted != local.deleted { return incoming.deleted }
        let before = local.payload.flatMap { try? SyncV2JSON.encode($0) } ?? Data()
        let after = incoming.payload.flatMap { try? SyncV2JSON.encode($0) } ?? Data()
        return before.lexicographicallyPrecedes(after)
    }
}

public struct SyncV2Batch: Codable, Equatable, Sendable {
    public static let maxOps = 200
    public let id: String
    public let deviceID: String
    public let domain: SyncV2Domain
    public let hlc: SyncV2HLC
    public let opCount: Int
    public let envelope: SyncV2Envelope

    enum CodingKeys: String, CodingKey {
        case id = "batch_id", deviceID = "device_id", domain, hlc, opCount = "op_count", envelope
    }

    var recordName: String { "batch-\(hlc)-\(id)" }

    func validate() throws {
        guard (1...Self.maxOps).contains(opCount), SyncV2Envelope.validPart(deviceID), hlc.isValid,
              envelope.validHeader, envelope.domain == domain, envelope.id == id, envelope.kind == "delta_batch" else {
            throw SyncV2Error.invalidRecord
        }
        if domain == .secrets, envelope.enc != SyncV2Crypto.encrypted { throw SyncV2Error.encryptionRequired }
    }
}

public struct SyncV2Checkpoint: Codable, Equatable, Sendable {
    public var domain: SyncV2Domain
    public var sourceID: String?
    public var ops: [SyncV2Op]?
    public var data: SyncV2Value?

    public init(domain: SyncV2Domain, sourceID: String? = nil, ops: [SyncV2Op]? = nil, data: SyncV2Value? = nil) {
        self.domain = domain
        self.sourceID = sourceID
        self.ops = ops
        self.data = data
    }

    enum CodingKeys: String, CodingKey { case domain, sourceID = "source_id", ops, data }
}

public struct SyncV2CheckpointMeta: Codable, Equatable, Sendable {
    public var scope: String
    public var domain: SyncV2Domain
    public var generation: Int64
    public var byteSize: Int64
    public var updatedAt: UInt64

    public init(scope: String, domain: SyncV2Domain, generation: Int64, byteSize: Int64 = 0,
                updatedAt: UInt64 = SyncV2Clock.wallMS()) {
        self.scope = scope
        self.domain = domain
        self.generation = generation
        self.byteSize = byteSize
        self.updatedAt = updatedAt
    }
}

public struct SyncV2Device: Codable, Equatable, Sendable {
    public var deviceId: String
    public var name: String
    public var platform: String
    public var appVersion: String?
    public var lastSeenAt: UInt64

    public init(deviceID: String, name: String, platform: String = "tvos", appVersion: String? = nil,
                lastSeenAt: UInt64 = 0) {
        self.deviceId = deviceID
        self.name = name
        self.platform = platform
        self.appVersion = appVersion
        self.lastSeenAt = lastSeenAt
    }
}

public struct SyncV2Manifest: Codable, Equatable, Sendable {
    public var vaultId: String
    public var kdf: SyncV2KDF
    public var keyVersion: Int
    public var minValidHlc: String?
    public var latestCursor: String?
    public var minValidCursor: String?
    public var resyncRequired: Bool?
    public var checkpoints: [SyncV2CheckpointMeta]?
    public var devices: [SyncV2Device]?

    public init(vaultID: String, kdf: SyncV2KDF, keyVersion: Int = 1) {
        self.vaultId = vaultID
        self.kdf = kdf
        self.keyVersion = keyVersion
    }
}

public struct SyncV2DeltaPage: Sendable {
    public var batches: [SyncV2Batch] = []
    public var nextCursor: String = ""
    public var hasMore = false
    public var resyncRequired = false
    public var minValidCursor: String? = nil
    public var checkpoints: [SyncV2CheckpointMeta] = []

    public init() {}
}

public protocol SyncV2Transport: Sendable {
    var id: String { get }
    func available() async throws
    func fetchManifest() async throws -> SyncV2Manifest
    func initializeVault(_ manifest: SyncV2Manifest) async throws
    func pullDeltas(cursor: String, limit: Int) async throws -> SyncV2DeltaPage
    func pushDeltas(_ batch: SyncV2Batch) async throws
    func pullCheckpoint(scope: String) async throws -> SyncV2Envelope
    func pushCheckpoint(_ meta: SyncV2CheckpointMeta, _ envelope: SyncV2Envelope) async throws
    func wakeups() async throws -> AsyncStream<Void>
    func registerDevice(_ device: SyncV2Device) async throws
    func removeDevice(_ id: String) async throws
    func resetVault() async throws
}

public struct SyncV2Status: Sendable {
    public var syncing = false
    public var lastSyncedAt: Date?
    public var pendingCount = 0
    public var lastError: String?
    public var iCloudAvailable = false
    public var clockDriftWarning = false
    public var encryptionEnabled = true
    public var devices: [SyncV2Device] = []

    public init() {}
}

public actor SyncV2Engine {
    public enum Event: Sendable {
        case launch, foreground, remoteChange, start, pause, stop, episodeChange, background, localEdit

        var pulls: Bool { self == .launch || self == .foreground || self == .remoteChange }
        var pushes: Bool { !pulls || self == .launch }

        var debounce: Duration {
            switch self {
            case .launch, .stop, .episodeChange, .background: return .zero
            case .start, .pause: return .milliseconds(800)
            case .foreground, .remoteChange, .localEdit: return .milliseconds(400)
            }
        }
    }

    private struct BatchPayload: Codable {
        let deviceID: String
        let ops: [SyncV2Op]
        enum CodingKeys: String, CodingKey { case deviceID = "device_id", ops }
    }

    private struct PendingBatch: Codable {
        var batch: SyncV2Batch
        var sent: [SyncV2Op]
    }

    private struct VerifiedManifest {
        var manifest: SyncV2Manifest
        let keys: SyncV2Crypto.KeySet
    }

    private struct State: Codable {
        var records: [String: SyncV2Op] = [:]
        var outbox: [String: SyncV2Op] = [:]
        var cursors: [String: String] = [:]
        var checkpoints: [String: SyncV2Checkpoint] = [:]
        var inFlight: PendingBatch?
        var lastClock: SyncV2HLC?
        var lastSyncedAt: Date?
        var boundVaultID: String?
    }

    private let transport: any SyncV2Transport
    private let device: SyncV2Device
    private let fileURL: URL?
    private let storageKey: SymmetricKey?
    private let filter: @Sendable (SyncV2Op) -> SyncV2Op?
    private let masterKeyStore: SyncV2MasterKeyStore
    private let legacyMasterKey: Data?
    private let foregroundPollInterval: TimeInterval
    private let lanWakeup: BonjourLANWakeup?
    private let onPushWakeup: (@Sendable () -> Void)?
    private var state: State
    private var clock: SyncV2Clock
    private var domains: SyncV2DomainSet
    private var masterKey: Data?
    private var verifiedManifest: VerifiedManifest?
    private var manifestVerified: Bool { verifiedManifest != nil }
    private var lastManifestAt: Date?
    private static let manifestTTL: TimeInterval = 5 * 60
    private var operationInProgress = false
    private var operationWaiters: [CheckedContinuation<Void, Never>] = []
    private var scanCount = 0
    private var automaticScheduling = true
    private var scheduled: Task<Void, Never>?
    private var scheduledPull = false
    private var scheduledPush = false
    private var scheduledImmediate = false
    private var wakeupTask: Task<Void, Never>?
    private var foreground = false
    private var foregroundPollTask: Task<Void, Never>?
    private var lanPullPending = false
    private var observers: [UUID: AsyncStream<SyncV2Status>.Continuation] = [:]
    private var currentStatus = SyncV2Status()

    public init(
        transport: any SyncV2Transport, device: SyncV2Device, domains: SyncV2DomainSet = .all,
        masterKey: Data? = nil, fileURL: URL? = nil, localStorageKey: Data? = nil,
        masterKeyStore: SyncV2MasterKeyStore = .init(), legacyMasterKey: Data? = nil,
        foregroundPollInterval: TimeInterval = 0, lanWakeup: BonjourLANWakeup? = nil,
        onPushWakeup: (@Sendable () -> Void)? = nil,
        wallTime: @escaping @Sendable () -> UInt64 = { SyncV2Clock.wallMS() },
        filter: @escaping @Sendable (SyncV2Op) -> SyncV2Op? = { $0 }
    ) throws {
        if let masterKey, masterKey.count != 32 { throw SyncV2Error.invalidKey }
        if fileURL != nil, localStorageKey?.count != 32 { throw SyncV2Error.invalidKey }
        let storageKey = localStorageKey.map { SymmetricKey(data: $0) }
        var state = State()
        if let fileURL, let storageKey, FileManager.default.fileExists(atPath: fileURL.path) {
            let stored = try Data(contentsOf: fileURL)
            let box = try AES.GCM.SealedBox(combined: stored)
            state = try JSONDecoder().decode(State.self, from: AES.GCM.open(box, using: storageKey))
        }
        var clock = try SyncV2Clock(nodeID: device.deviceId, wallTime: wallTime)
        clock.restore(state.lastClock)
        self.clock = clock
        self.transport = transport
        self.device = device
        self.domains = domains
        self.masterKey = masterKey
        self.masterKeyStore = masterKeyStore
        self.legacyMasterKey = legacyMasterKey
        self.foregroundPollInterval = foregroundPollInterval
        self.lanWakeup = lanWakeup
        self.onPushWakeup = onPushWakeup
        self.fileURL = fileURL
        self.storageKey = storageKey
        self.filter = filter
        self.state = state
        currentStatus.lastSyncedAt = state.lastSyncedAt
        currentStatus.pendingCount = state.outbox.values.filter { domains[$0.domain] }.count
    }

    deinit {
        scheduled?.cancel()
        wakeupTask?.cancel()
        foregroundPollTask?.cancel()
        lanWakeup?.stop()
    }

    public var status: SyncV2Status { currentStatus }
    public var records: [SyncV2Op] { state.records.values.filter { $0.domain != .secrets || allowed(.secrets) } }
    public var libraryCheckpoints: [SyncV2Checkpoint] {
        Array(state.checkpoints.values.filter { $0.domain == .library })
    }

    public func catalogSnapshot() -> (records: [SyncV2Op], checkpoints: [SyncV2Checkpoint]) {
        (records, libraryCheckpoints)
    }

    public func statuses() -> AsyncStream<SyncV2Status> {
        let id = UUID()
        let (stream, continuation) = AsyncStream.makeStream(of: SyncV2Status.self, bufferingPolicy: .bufferingNewest(1))
        observers[id] = continuation
        continuation.yield(currentStatus)
        continuation.onTermination = { [weak self] _ in Task { await self?.removeObserver(id) } }
        return stream
    }

    private func removeObserver(_ id: UUID) { observers.removeValue(forKey: id) }

    private func updateStatus() {
        currentStatus.pendingCount = state.outbox.values.filter { allowed($0.domain) }.count
        currentStatus.clockDriftWarning = clock.driftWarning
        for continuation in observers.values { continuation.yield(currentStatus) }
    }

    private func allowed(_ domain: SyncV2Domain) -> Bool {
        domains[domain]
    }

    public func setDomains(_ value: SyncV2DomainSet) throws {
        domains = value
        updateStatus()
    }

    public func setRecoveryKey(_ key: Data) async throws {
        guard key.count == 32 else { throw SyncV2Error.invalidKey }
        await enterOperation()
        defer { leaveOperation() }
        masterKey = key
        invalidateManifest()
        updateStatus()
    }

    private func commit(_ next: State) throws {
        if let fileURL, let storageKey {
            let box = try AES.GCM.seal(SyncV2JSON.encode(next), using: storageKey)
            guard let data = box.combined else { throw SyncV2Error.storage("Could not protect local sync state.") }
            try FileManager.default.createDirectory(at: fileURL.deletingLastPathComponent(), withIntermediateDirectories: true)
            try data.write(to: fileURL, options: .atomic)
        }
        state = next
    }

    @discardableResult
    public func record(domain: SyncV2Domain, kind: String, entityKey: String, payload: SyncV2Value? = nil,
                       deleted: Bool = false, onlyIfMissing: Bool = false) throws -> Bool {
        let op = SyncV2Op(domain: domain, kind: kind, entityKey: entityKey, hlc: clock.now(),
                          deleted: deleted, payload: payload)
        guard op.valid else { throw SyncV2Error.invalidRecord }
        guard let op = filter(op) else { return false }
        let previous = state.records[op.identity]
        if let previous, onlyIfMissing || (previous.deleted == op.deleted && previous.payload == op.payload) { return false }
        if !SyncV2Merge.shouldApply(op, over: previous) { return false }
        var next = state
        next.records[op.identity] = op
        next.outbox[op.identity] = op
        next.lastClock = clock.last
        try commit(next)
        updateStatus()
        return true
    }

    public func beginLibraryScan() { scanCount += 1 }

    public func endLibraryScan() {
        scanCount = max(0, scanCount - 1)
        if scanCount == 0 && state.outbox.values.contains(where: { $0.domain == .library }) { schedule(.localEdit) }
    }

    public func schedule(_ event: Event, debounce: Duration? = nil) {
        guard automaticScheduling else { return }
        scheduledPull = scheduledPull || event.pulls
        scheduledPush = scheduledPush || event.pushes
        let delay = debounce ?? event.debounce
        guard !scheduledImmediate else { return }
        scheduledImmediate = delay == .zero
        scheduled?.cancel()
        scheduled = Task { [weak self] in
            if delay > .zero {
                do { try await Task.sleep(for: delay) } catch { return }
            }
            await self?.runScheduled()
        }
    }

    public func setAutomaticScheduling(_ enabled: Bool) {
        if enabled && !automaticScheduling && wakeupTask == nil { invalidateManifest() }
        automaticScheduling = enabled
        updateForegroundWork()
        guard !enabled else { return }
        scheduled?.cancel()
        scheduled = nil
        scheduledPull = false
        scheduledPush = false
        scheduledImmediate = false
        wakeupTask?.cancel()
        wakeupTask = nil
    }

    private func runScheduled() async {
        guard !Task.isCancelled else { return }
        let pull = scheduledPull
        let push = scheduledPush
        scheduled = nil
        scheduledPull = false
        scheduledPush = false
        scheduledImmediate = false
        try? await synchronize(pull: pull, push: push, createVault: push)
    }

    public func syncNow() async throws {
        try await synchronize(pull: true, push: true, createVault: true, refreshManifest: true)
    }

    public func pull(refreshManifest: Bool = false) async throws {
        try await synchronize(pull: true, push: false, createVault: false, refreshManifest: refreshManifest)
    }

    public func pullRemote() async throws { try await pull() }
    public func pushPending() async throws { try await synchronize(pull: false, push: true, createVault: true) }

    public func refreshManifest() async throws {
        try await synchronize(pull: false, push: false, createVault: false, refreshManifest: true)
    }

    public func notifyWakeup() async { try? await pull() }

    public func setForeground(_ active: Bool) {
        foreground = active
        updateForegroundWork()
    }

    private func updateForegroundWork() {
        updateLANWakeup()
        guard foreground, automaticScheduling else {
            foregroundPollTask?.cancel()
            foregroundPollTask = nil
            return
        }
        guard foregroundPollTask == nil, foregroundPollInterval.isFinite, foregroundPollInterval > 0 else { return }
        let interval = Duration.seconds(foregroundPollInterval)
        foregroundPollTask = Task { [weak self] in
            while !Task.isCancelled {
                do { try await Task.sleep(for: interval) } catch { return }
                await self?.pollForeground()
            }
        }
    }

    private func pollForeground() async {
        guard foreground, automaticScheduling, !Task.isCancelled, !operationInProgress, scanCount == 0 else { return }
        await notifyWakeup()
    }

    private func updateLANWakeup() {
        guard let lanWakeup else { return }
        guard foreground, automaticScheduling, let verifiedManifest else {
            lanWakeup.stop()
            return
        }
        let tags = LANWakeupTags(keys: verifiedManifest.keys, vaultID: verifiedManifest.manifest.vaultId,
                                 deviceID: device.deviceId)
        lanWakeup.start(tags: tags) { [weak self] in
            await self?.receiveLANWakeup()
        }
    }

    private func receiveLANWakeup() async {
        guard foreground, automaticScheduling, !lanPullPending else { return }
        lanPullPending = true
        defer { lanPullPending = false }
        try? await synchronize(pull: true, push: false, createVault: false, foregroundOnly: true)
    }

    private func enterOperation() async {
        if operationInProgress {
            await withCheckedContinuation { operationWaiters.append($0) }
        } else {
            operationInProgress = true
        }
    }

    private func leaveOperation() {
        if operationWaiters.isEmpty { operationInProgress = false }
        else { operationWaiters.removeFirst().resume() }
    }

    public func configureRecoveryKey(_ key: Data) async throws {
        guard key.count == 32 else { throw SyncV2Error.invalidKey }
        await enterOperation()
        defer { leaveOperation() }
        invalidateManifest()
        try await transport.available()
        var manifest: SyncV2Manifest
        do {
            manifest = try await transport.fetchManifest()
        } catch SyncV2Error.recordNotFound {
            manifest = try await createManifest(explicitKey: key)
        }
        guard manifest.kdf.algorithm == "recovery-key" else {
            throw SyncV2Error.unavailable("This iCloud vault does not use a Recovery Key. Use its original encryption configuration.")
        }
        try verifyVault(manifest)
        let candidate = try keys(for: manifest, using: key)
        try await authenticateKey(candidate, for: manifest)
        try bindVault(manifest)
        masterKey = key
        updateStatus()
    }

    @discardableResult
    private func authenticateKey(_ candidate: SyncV2Crypto.KeySet, for manifest: SyncV2Manifest) async throws -> Bool {
        if let checkpoint = manifest.checkpoints?.first {
            let envelope = try await transport.pullCheckpoint(scope: checkpoint.scope)
            guard envelope.vaultID == manifest.vaultId else { throw SyncV2Error.vaultMismatch }
            _ = try SyncV2Crypto.openEnvelope(keys: candidate, envelope)
            return true
        }
        var cursor = manifest.minValidCursor ?? ""
        while true {
            let page = try await transport.pullDeltas(cursor: cursor, limit: 100)
            guard !page.resyncRequired else { throw SyncV2Error.resyncRequired }
            if let batch = page.batches.first {
                guard batch.envelope.vaultID == manifest.vaultId else { throw SyncV2Error.vaultMismatch }
                _ = try SyncV2Crypto.openEnvelope(keys: candidate, batch.envelope)
                return true
            }
            if !page.hasMore { return false }
            guard !page.nextCursor.isEmpty, page.nextCursor != cursor else { throw SyncV2Error.invalidRecord }
            cursor = page.nextCursor
        }
    }

    private func verifyVault(_ manifest: SyncV2Manifest) throws {
        if let bound = state.boundVaultID, bound != manifest.vaultId { throw SyncV2Error.vaultMismatch }
    }

    private func bindVault(_ manifest: SyncV2Manifest) throws {
        try verifyVault(manifest)
        if state.boundVaultID == nil {
            var next = state
            next.boundVaultID = manifest.vaultId
            try commit(next)
        }
    }

    private func createManifest(explicitKey: Data?) async throws -> SyncV2Manifest {
        guard state.boundVaultID == nil else { throw SyncV2Error.vaultMismatch }
        let kdf = try SyncV2KDF(algorithm: "recovery-key", saltB64: SyncV2Crypto.randomBytes(16).base64EncodedString())
        let vault = try SyncV2Manifest(vaultID: "vlt_" + SyncV2Crypto.hex(SyncV2Crypto.randomBytes(16)), kdf: kdf)
        if explicitKey == nil {
            guard SyncV2MasterKeyStore.canShareNewKeys else { throw SyncV2Error.keySharingUnavailable }
            try masterKeyStore.save(SyncV2Crypto.generateRecoveryKey(), vaultID: vault.vaultId)
        }
        do {
            try await transport.initializeVault(vault)
        } catch SyncV2Error.recordConflict {
            if explicitKey == nil { masterKeyStore.delete(vaultID: vault.vaultId) }
        }
        return try await transport.fetchManifest()
    }

    private func resolveKeys(for manifest: SyncV2Manifest) async throws -> SyncV2Crypto.KeySet {
        try verifyVault(manifest)
        if ["", "none"].contains(manifest.kdf.algorithm) { throw SyncV2Error.unencryptedVault }
        if let masterKey { return try keys(for: manifest, using: masterKey) }
        if let scopedKey = try masterKeyStore.load(vaultID: manifest.vaultId) {
            return try keys(for: manifest, using: scopedKey)
        }
        let keychainKey = try masterKeyStore.loadUnscoped()
        guard let unscopedKey = keychainKey ?? legacyMasterKey else {
            throw SyncV2Error.encryptionRequired
        }
        let candidate = try keys(for: manifest, using: unscopedKey)
        let authenticated = try await authenticateKey(candidate, for: manifest)
        // A legacy key might belong to a different vault if the local sync state was purged.
        guard authenticated || keychainKey != nil || state.boundVaultID == manifest.vaultId else {
            throw SyncV2Error.encryptionRequired
        }
        try masterKeyStore.save(unscopedKey, vaultID: manifest.vaultId)
        return candidate
    }

    private func keys(for manifest: SyncV2Manifest, using master: Data) throws -> SyncV2Crypto.KeySet {
        guard ["recovery-key", "pbkdf2-sha256"].contains(manifest.kdf.algorithm) else { throw SyncV2Error.invalidKey }
        let salt = try SyncV2Crypto.decode64(manifest.kdf.saltB64, count: 16)
        return try SyncV2Crypto.deriveSubkeys(masterKey: master, vaultSalt: salt)
    }

    private func invalidateManifest() {
        verifiedManifest = nil
        lastManifestAt = nil
        updateLANWakeup()
    }

    private func invalidateManifest(on error: Error) {
        switch error as? SyncV2Error {
        case .vaultMismatch, .recordNotFound, .resyncRequired, .tokenExpired, .invalidEnvelope, .encryptionRequired, .unavailable:
            invalidateManifest()
        default: break
        }
    }

    private func loadVerifiedManifest(createIfMissing: Bool = false) async throws -> VerifiedManifest {
        let manifest: SyncV2Manifest
        do {
            manifest = try await transport.fetchManifest()
        } catch SyncV2Error.recordNotFound where createIfMissing {
            manifest = try await createManifest(explicitKey: masterKey)
        }
        let keys = try await resolveKeys(for: manifest)
        try bindVault(manifest)
        let verified = VerifiedManifest(manifest: manifest, keys: keys)
        verifiedManifest = verified
        lastManifestAt = Date()
        currentStatus.devices = manifest.devices ?? []
        updateLANWakeup()
        return verified
    }

    private func deltaScope(vault: String, selected: Set<SyncV2Domain>) -> String {
        "delta:" + vault + SyncV2Domain.allCases.filter { selected.contains($0) }.map { ":" + $0.rawValue }.joined()
    }

    private func canUseManifestForPull() -> Bool {
        guard let manifest = verifiedManifest?.manifest, let lastManifestAt,
              (0..<Self.manifestTTL).contains(Date().timeIntervalSince(lastManifestAt)),
              manifest.resyncRequired != true else { return false }
        let selected = Set(SyncV2Domain.allCases.filter(allowed))
        let cursor = state.cursors[deltaScope(vault: manifest.vaultId, selected: selected)] ?? ""
        return !cursor.isEmpty && !stale(cursor, minimum: manifest.minValidCursor ?? "")
    }

    private func synchronize(pull: Bool, push: Bool, createVault: Bool, refreshManifest: Bool = false,
                             foregroundOnly: Bool = false) async throws {
        await enterOperation()
        defer { leaveOperation() }
        guard !foregroundOnly || (foreground && automaticScheduling) else { return }
        currentStatus.syncing = true
        updateStatus()
        defer {
            currentStatus.syncing = false
            updateStatus()
        }
        do {
            try Task.checkCancellation()
            let needsManifest = refreshManifest || !manifestVerified || (pull && !canUseManifestForPull())
            var verified: VerifiedManifest
            if !needsManifest, let cached = verifiedManifest {
                // Recheck the local key so a deleted or replaced Keychain entry takes effect immediately.
                let keys = try await resolveKeys(for: cached.manifest)
                verified = VerifiedManifest(manifest: cached.manifest, keys: keys)
                if keys != cached.keys {
                    verifiedManifest = verified
                    updateLANWakeup()
                }
            } else {
                try await transport.available()
                currentStatus.iCloudAvailable = true
                if automaticScheduling, wakeupTask == nil, let wakeups = try? await transport.wakeups(),
                   automaticScheduling {
                    wakeupTask = Task { [weak self] in
                        for await _ in wakeups { await self?.schedule(.remoteChange) }
                    }
                }
                let pending = state.outbox.values.contains { allowed($0.domain) && ($0.domain != .library || scanCount == 0) }
                do {
                    verified = try await loadVerifiedManifest(createIfMissing: createVault && (pending || pull))
                } catch SyncV2Error.recordNotFound {
                    invalidateManifest()
                    guard state.boundVaultID == nil else { throw SyncV2Error.vaultMismatch }
                    currentStatus.devices = []
                    currentStatus.lastError = nil
                    return
                }
            }
            if pull { verified = try await pullChanges(verified) }
            if push { try await pushChanges(verified.manifest, keys: verified.keys) }
            if needsManifest { try await registerDeviceIfNeeded(verified.manifest) }
            currentStatus.iCloudAvailable = true
            if pull || push {
                var next = state
                next.lastSyncedAt = Date()
                try commit(next)
                currentStatus.lastSyncedAt = next.lastSyncedAt
            }
            currentStatus.lastError = nil
        } catch {
            if Task.isCancelled { throw error }
            invalidateManifest(on: error)
            if case SyncV2Error.unavailable = error { currentStatus.iCloudAvailable = false }
            currentStatus.lastError = error.localizedDescription
            throw error
        }
    }

    private func registerDeviceIfNeeded(_ manifest: SyncV2Manifest) async throws {
        let now = SyncV2Clock.wallMS()
        let seen = manifest.devices?.first(where: { $0.deviceId == device.deviceId })?.lastSeenAt ?? 0
        // Refresh at most hourly so a device write does not cause a notification loop.
        guard seen == 0 || (now >= seen && now - seen >= 3_600_000) else { return }
        var registration = device
        registration.lastSeenAt = now
        try await transport.registerDevice(registration)
        currentStatus.devices.removeAll { $0.deviceId == registration.deviceId }
        currentStatus.devices.append(registration)
        verifiedManifest?.manifest.devices = currentStatus.devices
    }

    private func pullChanges(_ initial: VerifiedManifest) async throws -> VerifiedManifest {
        var verified = initial
        let vault = initial.manifest.vaultId
        let selected = Set(SyncV2Domain.allCases.filter(allowed))
        let scope = deltaScope(vault: vault, selected: selected)
        var cursor = state.cursors[scope] ?? ""
        let minimum = initial.manifest.minValidCursor ?? ""
        var resync = initial.manifest.resyncRequired == true || stale(cursor, minimum: minimum)
        if cursor.isEmpty || resync {
            try await importBaselines(initial.manifest.checkpoints ?? [], vault: vault,
                                      keys: initial.keys, selected: selected, force: resync)
            if resync { cursor = minimum }
        }
        while true {
            try Task.checkCancellation()
            var page = SyncV2DeltaPage()
            do { page = try await transport.pullDeltas(cursor: cursor, limit: 100) }
            catch SyncV2Error.resyncRequired { page.resyncRequired = true }
            catch SyncV2Error.tokenExpired { page.resyncRequired = true }
            try Task.checkCancellation()
            if page.resyncRequired || stale(cursor, minimum: page.minValidCursor ?? "") {
                guard !resync else { throw SyncV2Error.resyncRequired }
                verified = try await loadVerifiedManifest()
                try await importBaselines(verified.manifest.checkpoints ?? [], vault: vault,
                                          keys: verified.keys, selected: selected, force: true)
                cursor = page.minValidCursor ?? verified.manifest.minValidCursor ?? ""
                resync = true
                continue
            }
            guard !page.hasMore || (!page.nextCursor.isEmpty && page.nextCursor != cursor) else {
                throw SyncV2Error.invalidRecord
            }
            try await importBaselines(page.checkpoints, vault: vault, keys: verified.keys, selected: selected)
            var next = state
            for batch in page.batches {
                try batch.validate()
                guard batch.envelope.vaultID == vault else { throw SyncV2Error.vaultMismatch }
                guard selected.contains(batch.domain) else { continue }
                let raw = try SyncV2Crypto.openEnvelope(keys: verified.keys, batch.envelope)
                let payload = try JSONDecoder().decode(BatchPayload.self, from: raw)
                guard payload.deviceID == batch.deviceID, payload.ops.count == batch.opCount else {
                    throw SyncV2Error.invalidRecord
                }
                try apply(payload.ops, domain: batch.domain, to: &next)
            }
            if !page.nextCursor.isEmpty { next.cursors[scope] = page.nextCursor }
            next.lastClock = clock.last
            if !page.hasMore {
                let wall = SyncV2Clock.wallMS()
                let cutoff = wall - min(wall, SyncV2Merge.tombstoneRetentionMS)
                next.records = next.records.filter { key, op in
                    !op.deleted || op.hlc.physicalMS >= cutoff || next.outbox[key] != nil
                }
            }
            try commit(next)
            cursor = page.nextCursor
            if !page.hasMore { return verified }
        }
    }

    private func stale(_ cursor: String, minimum: String) -> Bool {
        if minimum.isEmpty { return false }
        if cursor.isEmpty { return true }
        guard let a = UInt64(cursor), let b = UInt64(minimum) else { return false }
        return a < b
    }

    private func apply(_ ops: [SyncV2Op], domain: SyncV2Domain, to next: inout State) throws {
        for op in ops {
            guard op.domain == domain, op.valid else { throw SyncV2Error.invalidRecord }
            guard let op = filter(op) else { continue }
            clock.receive(op.hlc)
            if SyncV2Merge.shouldApply(op, over: next.records[op.identity]) { next.records[op.identity] = op }
        }
    }

    private func pushChanges(_ manifest: SyncV2Manifest, keys: SyncV2Crypto.KeySet) async throws {
        func eligible(_ domain: SyncV2Domain) -> Bool { allowed(domain) && (domain != .library || scanCount == 0) }
        while true {
            try Task.checkCancellation()
            if let pending = state.inFlight {
                let batch = pending.batch
                if batch.envelope.vaultID == manifest.vaultId, eligible(batch.domain),
                   batch.envelope.enc == SyncV2Crypto.encrypted {
                    try await transport.pushDeltas(batch)
                    nudgeLAN()
                    var next = state
                    for op in pending.sent where next.outbox[op.identity]?.hlc == op.hlc {
                        next.outbox.removeValue(forKey: op.identity)
                    }
                    next.inFlight = nil
                    try commit(next)
                    updateStatus()
                    continue
                }
                var next = state
                next.inFlight = nil
                try commit(next)
            }
            let sorted = state.outbox.values.filter { eligible($0.domain) }.sorted {
                ($0.hlc, $0.identity) < ($1.hlc, $1.identity)
            }
            guard let domain = sorted.first?.domain else { break }
            var ops = Array(sorted.lazy.filter { $0.domain == domain }.prefix(SyncV2Batch.maxOps))
            var raw = try SyncV2JSON.encode(BatchPayload(deviceID: device.deviceId, ops: ops))
            let limit = domain == .secrets ? 60_000 : 650_000
            while raw.count > limit && ops.count > 1 {
                ops = Array(ops.prefix(ops.count / 2))
                raw = try SyncV2JSON.encode(BatchPayload(deviceID: device.deviceId, ops: ops))
            }
            guard raw.count <= limit, let hlc = ops.map(\.hlc).max() else { throw SyncV2Error.invalidRecord }
            let id = "batch_" + SyncV2Crypto.hex(try SyncV2Crypto.randomBytes(16))
            let envelope = try SyncV2Crypto.sealEnvelope(keys: keys, vaultID: manifest.vaultId, domain: domain,
                                                         kind: "delta_batch", id: id, plaintext: raw)
            let batch = SyncV2Batch(id: id, deviceID: device.deviceId, domain: domain, hlc: hlc, opCount: ops.count, envelope: envelope)
            var next = state
            next.inFlight = PendingBatch(batch: batch, sent: ops)
            try commit(next)
        }
    }

    private func nudgeLAN() {
        lanWakeup?.nudge()
        onPushWakeup?()
    }

    private func importBaselines(_ metas: [SyncV2CheckpointMeta], vault: String, keys: SyncV2Crypto.KeySet,
                                 selected: Set<SyncV2Domain>, force: Bool = false) async throws {
        for meta in metas where selected.contains(meta.domain) {
            let scope = "checkpoint:\(vault):\(meta.scope)"
            if !force, let previous = state.cursors[scope].flatMap(Int64.init), previous >= meta.generation { continue }
            let envelope = try await transport.pullCheckpoint(scope: meta.scope)
            guard envelope.vaultID == vault else { throw SyncV2Error.vaultMismatch }
            guard envelope.kind == "checkpoint", envelope.domain == meta.domain,
                  envelope.id == meta.scope else { throw SyncV2Error.invalidRecord }
            let raw = try SyncV2Crypto.openEnvelope(keys: keys, envelope)
            let checkpoint = try JSONDecoder().decode(SyncV2Checkpoint.self, from: raw)
            var next = state
            try importCheckpoint(checkpoint, meta: meta, into: &next)
            next.cursors[scope] = String(meta.generation)
            next.lastClock = clock.last
            try commit(next)
        }
    }

    private func importCheckpoint(_ checkpoint: SyncV2Checkpoint, meta: SyncV2CheckpointMeta, into next: inout State) throws {
        guard meta.domain == checkpoint.domain else { throw SyncV2Error.invalidRecord }
        var imported = checkpoint
        if meta.scope.hasPrefix("library:") {
            guard meta.domain == .library, let sourceID = checkpoint.sourceID, !sourceID.isEmpty,
                  meta.scope == "library:" + sourceID else { throw SyncV2Error.invalidRecord }
            if var index = checkpoint.data?.object {
                guard index["source_id"]?.string == sourceID,
                      let kind = index["source_kind"]?.string,
                      ["smb", "webdav", "s3", "r2", "ftp", "sftp", "nfs", "http", "https", "plugin"].contains(kind)
                        || (kind.hasPrefix("plugin:") && kind.count > "plugin:".count) else {
                    throw SyncV2Error.invalidRecord
                }
                let previous = next.checkpoints[meta.scope]?.data?.object?["media_items"]?.array ?? []
                var locked: [String: SyncV2Value] = [:]
                for value in previous {
                    if let row = value.object, row["scrape_locked"]?.bool == true, let id = row["id"]?.string {
                        locked[id] = value
                    }
                }
                index["media_items"] = .array((index["media_items"]?.array ?? []).compactMap { value in
                    guard var item = value.object, let id = item["id"]?.string else { return nil }
                    if item["scrape_locked"]?.bool != true, let old = locked[id]?.object { item = old }
                    item["scrape_pending"] = .bool(false)
                    return .object(item)
                })
                imported.data = .object(index)
            }
            imported.ops = checkpoint.ops?.map { op in
                guard ["media_item", "media_items"].contains(op.kind), var payload = op.payload?.object else { return op }
                payload["scrape_pending"] = .bool(false)
                return SyncV2Op(domain: op.domain, kind: op.kind, entityKey: op.entityKey, hlc: op.hlc,
                                deleted: op.deleted, payload: .object(payload))
            }
        }
        let ops = imported.ops ?? []
        try apply(ops, domain: meta.domain, to: &next)
        if meta.scope.hasPrefix("library:") { next.checkpoints[meta.scope] = imported }
    }

    public func pushLibraryCheckpoint(_ checkpoint: SyncV2Checkpoint) async throws {
        await enterOperation()
        defer { leaveOperation() }
        guard scanCount == 0, domains[.library], checkpoint.domain == .library,
              let id = checkpoint.sourceID, SyncV2Envelope.validPart(id) else { throw SyncV2Error.invalidRecord }
        do {
            try await transport.available()
            // Checkpoint generations are shared, so allocate from a freshly read manifest.
            let verified = try await loadVerifiedManifest(createIfMissing: true)
            let scope = "library:" + id
            let generation = verified.manifest.checkpoints?.first(where: { $0.scope == scope })?.generation ?? 0
            guard generation < Int64.max else { throw SyncV2Error.invalidRecord }
            let meta = SyncV2CheckpointMeta(scope: scope, domain: .library, generation: generation + 1)
            var candidate = state
            try importCheckpoint(checkpoint, meta: meta, into: &candidate)
            let envelope = try SyncV2Crypto.sealEnvelope(keys: verified.keys, vaultID: verified.manifest.vaultId,
                                                         domain: .library, kind: "checkpoint", id: scope,
                                                         plaintext: SyncV2JSON.encode(checkpoint))
            try await transport.pushCheckpoint(meta, envelope)
            nudgeLAN()
            // Re-read local state after the network call so edits made during upload survive.
            var next = state
            try importCheckpoint(checkpoint, meta: meta, into: &next)
            next.cursors["checkpoint:\(verified.manifest.vaultId):\(scope)"] = String(meta.generation)
            next.lastClock = clock.last
            try commit(next)
        } catch {
            invalidateManifest(on: error)
            throw error
        }
    }

    public func pullLibraryCheckpoint(sourceID: String) async throws {
        await enterOperation()
        defer { leaveOperation() }
        guard domains[.library], SyncV2Envelope.validPart(sourceID) else { throw SyncV2Error.invalidRecord }
        do {
            try await transport.available()
            let verified = try await loadVerifiedManifest()
            let scope = "library:" + sourceID
            guard let meta = verified.manifest.checkpoints?.first(where: { $0.scope == scope }) else {
                throw SyncV2Error.recordNotFound
            }
            try await importBaselines([meta], vault: verified.manifest.vaultId, keys: verified.keys,
                                      selected: [.library], force: true)
        } catch {
            invalidateManifest(on: error)
            throw error
        }
    }

    public func exportBackup(key: SyncV2Backup.KeyMaterial) throws -> Data {
        var payloads: [SyncV2Domain: Data] = [:]
        for domain in SyncV2Domain.allCases where allowed(domain) {
            let ops = state.records.values
                .filter { $0.domain == domain && !($0.domain == .playback && $0.kind == "now_playing") }
                .sorted { $0.identity < $1.identity }
            let indexes = domain == .library ? libraryCheckpoints.sorted { ($0.sourceID ?? "") < ($1.sourceID ?? "") }
                .compactMap(\.data) : []
            let snapshot = SyncV2Checkpoint(domain: domain, ops: ops.isEmpty ? nil : ops,
                                            data: indexes.isEmpty ? nil : .array(indexes))
            payloads[domain] = try SyncV2JSON.encode(snapshot)
        }
        return try SyncV2Backup.export(domains: payloads, key: key, vaultID: state.boundVaultID)
    }

    public func importBackup(_ backup: Data, key: SyncV2Backup.KeyMaterial) throws {
        let archive = try SyncV2Backup.open(backup, key: key)
        var next = state
        for domain in SyncV2Domain.allCases where allowed(domain) {
            guard let raw = archive.domains[domain] else { continue }
            let snapshot = try JSONDecoder().decode(SyncV2Checkpoint.self, from: raw)
            guard snapshot.domain == domain, (snapshot.sourceID ?? "").isEmpty else { throw SyncV2Error.invalidBackup }
            let ops = (snapshot.ops ?? []).filter { !($0.domain == .playback && $0.kind == "now_playing") }
            try apply(ops, domain: domain, to: &next)
            if let data = snapshot.data {
                guard domain == .library, let indexes = data.array else { throw SyncV2Error.invalidBackup }
                for index in indexes {
                    guard let id = index.object?["source_id"]?.string, SyncV2Envelope.validPart(id) else {
                        throw SyncV2Error.invalidBackup
                    }
                    let meta = SyncV2CheckpointMeta(scope: "library:" + id, domain: .library, generation: 1)
                    try importCheckpoint(.init(domain: .library, sourceID: id, data: index), meta: meta, into: &next)
                }
            }
        }
        next.lastClock = clock.last
        try commit(next)
        updateStatus()
    }

}
