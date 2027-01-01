import Foundation

public struct CloudKitSyncV2Record: Equatable, Sendable {
    public enum Kind: String, Sendable {
        case vault = "SyncVaultMeta"
        case device = "SyncDevice"
        case batch = "SyncBatch"
        case checkpoint = "SyncCheckpoint"
    }

    public var kind: Kind
    public var name: String
    public var data: Data
    public var asset: Data?

    public init(kind: Kind, name: String, data: Data, asset: Data? = nil) {
        self.kind = kind
        self.name = name
        self.data = data
        self.asset = asset
    }

    fileprivate func checkpointMeta() throws -> SyncV2CheckpointMeta {
        let meta = try JSONDecoder().decode(SyncV2CheckpointMeta.self, from: data)
        guard kind == .checkpoint, name == "ckpt-" + meta.scope, SyncV2Envelope.validPart(meta.scope),
              meta.generation >= 1, meta.byteSize > 0 else { throw SyncV2Error.invalidRecord }
        return meta
    }

    fileprivate func verifyUpdate(from old: Self) throws -> Bool {
        guard old.kind == kind else { throw SyncV2Error.recordConflict }
        switch kind {
        case .vault: throw SyncV2Error.recordConflict
        case .batch:
            guard old.data == data else { throw SyncV2Error.recordConflict }
            return false
        case .checkpoint:
            let before = try old.checkpointMeta()
            let after = try checkpointMeta()
            guard after.generation > before.generation, after.domain == before.domain else {
                throw SyncV2Error.recordConflict
            }
        case .device: break
        }
        return true
    }
}

public struct CloudKitSyncV2Changes: Sendable {
    public var records: [CloudKitSyncV2Record]
    public var token: String
    public var more: Bool

    public init(records: [CloudKitSyncV2Record], token: String, more: Bool) {
        self.records = records
        self.token = token
        self.more = more
    }
}

public protocol CloudKitSyncV2Backend: Sendable {
    func available() async throws
    func fetchRecord(named name: String) async throws -> CloudKitSyncV2Record
    func listRecords(of kind: CloudKitSyncV2Record.Kind) async throws -> [CloudKitSyncV2Record]
    func saveRecord(_ record: CloudKitSyncV2Record) async throws
    func deleteRecord(named name: String) async throws
    func fetchChanges(token: String, limit: Int) async throws -> CloudKitSyncV2Changes
    func wakeups() async throws -> AsyncStream<Void>
    func resetZone() async throws
}

public actor InMemoryCloudKitSyncV2Backend: CloudKitSyncV2Backend {
    private var records: [String: CloudKitSyncV2Record] = [:]
    private var changes: [String] = []
    private var latest: [String: Int] = [:]
    private var epoch = 0
    private var listeners: [UUID: AsyncStream<Void>.Continuation] = [:]

    public init() {}

    public func available() throws { try Task.checkCancellation() }

    public func fetchRecord(named name: String) throws -> CloudKitSyncV2Record {
        try Task.checkCancellation()
        guard let record = records[name] else { throw SyncV2Error.recordNotFound }
        return record
    }

    private func inline(_ record: CloudKitSyncV2Record) -> CloudKitSyncV2Record {
        var record = record
        record.asset = nil
        return record
    }

    public func listRecords(of kind: CloudKitSyncV2Record.Kind) throws -> [CloudKitSyncV2Record] {
        try Task.checkCancellation()
        return records.values.filter { $0.kind == kind }.sorted { $0.name < $1.name }.map(inline)
    }

    public func saveRecord(_ record: CloudKitSyncV2Record) throws {
        try Task.checkCancellation()
        if let previous = records[record.name], try !record.verifyUpdate(from: previous) { return }
        records[record.name] = record
        changed(record.name)
    }

    public func deleteRecord(named name: String) throws {
        try Task.checkCancellation()
        guard records.removeValue(forKey: name) != nil else { throw SyncV2Error.recordNotFound }
        changed(name)
    }

    private func changed(_ name: String) {
        latest[name] = changes.count
        changes.append(name)
        notify()
    }

    private func notify() {
        for listener in listeners.values { listener.yield(()) }
    }

    public func fetchChanges(token: String, limit: Int) throws -> CloudKitSyncV2Changes {
        try Task.checkCancellation()
        var start = 0
        if !token.isEmpty {
            guard let offset = Int(token), offset >= epoch, offset - epoch <= changes.count else {
                throw SyncV2Error.tokenExpired
            }
            start = offset - epoch
        }
        let end = start + min(limit > 0 ? limit : 100, changes.count - start)
        let page = (start..<end).compactMap { index -> CloudKitSyncV2Record? in
            let name = changes[index]
            guard latest[name] == index, let record = records[name] else { return nil }
            return inline(record)
        }
        return CloudKitSyncV2Changes(records: page, token: String(epoch + end), more: end < changes.count)
    }

    public func wakeups() -> AsyncStream<Void> {
        let id = UUID()
        let (stream, continuation) = AsyncStream.makeStream(of: Void.self, bufferingPolicy: .bufferingNewest(1))
        listeners[id] = continuation
        continuation.onTermination = { [weak self] _ in Task { await self?.removeListener(id) } }
        return stream
    }

    private func removeListener(_ id: UUID) { listeners.removeValue(forKey: id) }

    public func resetZone() throws {
        try Task.checkCancellation()
        epoch += changes.count + 1
        changes.removeAll()
        records.removeAll()
        latest.removeAll()
        notify()
    }
}

public struct CloudKitSyncV2Transport: SyncV2Transport {
    public static let zoneName = "BeePlayerSyncZone"
    public static let subscriptionID = "BeePlayerSyncV2"
    public let id = "icloud"
    private let backend: any CloudKitSyncV2Backend

    public init(backend: any CloudKitSyncV2Backend) { self.backend = backend }

    public func available() async throws { try await backend.available() }

    public func initializeVault(_ manifest: SyncV2Manifest) async throws {
        guard SyncV2Envelope.validPart(manifest.vaultId) else { throw SyncV2Error.vaultMismatch }
        var manifest = manifest
        manifest.devices = nil
        manifest.checkpoints = nil
        try await backend.saveRecord(.init(kind: .vault, name: "vault-meta", data: SyncV2JSON.encode(manifest)))
    }

    public func fetchManifest() async throws -> SyncV2Manifest {
        let record = try await backend.fetchRecord(named: "vault-meta")
        var manifest = try JSONDecoder().decode(SyncV2Manifest.self, from: record.data)
        guard record.kind == .vault, SyncV2Envelope.validPart(manifest.vaultId) else { throw SyncV2Error.invalidRecord }
        async let devices = backend.listRecords(of: .device)
        async let checkpoints = backend.listRecords(of: .checkpoint)
        manifest.devices = try await devices.map { record in
            let device = try JSONDecoder().decode(SyncV2Device.self, from: record.data)
            guard record.name == "dev-" + device.deviceId else { throw SyncV2Error.invalidRecord }
            return device
        }.sorted { $0.deviceId < $1.deviceId }
        manifest.checkpoints = try await checkpoints.map { try $0.checkpointMeta() }.sorted { $0.scope < $1.scope }
        return manifest
    }

    public func pullDeltas(cursor: String, limit: Int) async throws -> SyncV2DeltaPage {
        let changes: CloudKitSyncV2Changes
        var page = SyncV2DeltaPage()
        do { changes = try await backend.fetchChanges(token: cursor, limit: limit) }
        catch SyncV2Error.tokenExpired {
            page.resyncRequired = true
            return page
        }
        page.nextCursor = changes.token
        page.hasMore = changes.more
        for record in changes.records {
            switch record.kind {
            case .batch:
                let batch = try JSONDecoder().decode(SyncV2Batch.self, from: record.data)
                try batch.validate()
                guard batch.recordName == record.name else { throw SyncV2Error.invalidRecord }
                page.batches.append(batch)
            case .checkpoint: try page.checkpoints.append(record.checkpointMeta())
            case .device, .vault: break
            }
        }
        return page
    }

    public func pushDeltas(_ batch: SyncV2Batch) async throws {
        try batch.validate()
        try await backend.saveRecord(.init(kind: .batch, name: batch.recordName, data: SyncV2JSON.encode(batch)))
    }

    public func pullCheckpoint(scope: String) async throws -> SyncV2Envelope {
        let record = try await backend.fetchRecord(named: "ckpt-" + scope)
        let meta = try record.checkpointMeta()
        guard meta.scope == scope, let asset = record.asset, meta.byteSize == Int64(asset.count) else {
            throw SyncV2Error.invalidRecord
        }
        let envelope = try JSONDecoder().decode(SyncV2Envelope.self, from: asset)
        try validateCheckpoint(meta, envelope)
        return envelope
    }

    public func pushCheckpoint(_ meta: SyncV2CheckpointMeta, _ envelope: SyncV2Envelope) async throws {
        try validateCheckpoint(meta, envelope)
        let asset = Data(envelope.canonicalJSON().utf8)
        var meta = meta
        meta.byteSize = Int64(asset.count)
        try await backend.saveRecord(.init(kind: .checkpoint, name: "ckpt-" + meta.scope,
                                           data: SyncV2JSON.encode(meta), asset: asset))
    }

    private func validateCheckpoint(_ meta: SyncV2CheckpointMeta, _ envelope: SyncV2Envelope) throws {
        guard envelope.validHeader, envelope.id == meta.scope, envelope.domain == meta.domain,
              envelope.kind == "checkpoint", meta.generation >= 1 else { throw SyncV2Error.invalidRecord }
        if meta.domain == .secrets, envelope.enc != SyncV2Crypto.encrypted { throw SyncV2Error.encryptionRequired }
        if meta.domain == .library, envelope.comp != "zlib" { throw SyncV2Error.invalidEnvelope }
    }

    public func wakeups() async throws -> AsyncStream<Void> { try await backend.wakeups() }

    public func registerDevice(_ device: SyncV2Device) async throws {
        guard SyncV2Envelope.validPart(device.deviceId) else { throw SyncV2Error.invalidRecord }
        var device = device
        if device.lastSeenAt == 0 { device.lastSeenAt = SyncV2Clock.wallMS() }
        try await backend.saveRecord(.init(kind: .device, name: "dev-" + device.deviceId, data: SyncV2JSON.encode(device)))
    }

    public func removeDevice(_ id: String) async throws {
        guard SyncV2Envelope.validPart(id) else { throw SyncV2Error.invalidRecord }
        try await backend.deleteRecord(named: "dev-" + id)
    }

    public func resetVault() async throws { try await backend.resetZone() }
}

#if canImport(CloudKit)
import CloudKit

#if os(macOS)
import Security
#endif

public actor AppleCloudKitSyncV2Backend: CloudKitSyncV2Backend {
    private let containerIdentifier: String?
    private var container: CKContainer?
    private var zoneReady = false
    private var listeners: [UUID: AsyncStream<Void>.Continuation] = [:]
    private let zoneID = CKRecordZone.ID(zoneName: CloudKitSyncV2Transport.zoneName, ownerName: CKCurrentUserDefaultName)

    public init(containerIdentifier: String?) { self.containerIdentifier = containerIdentifier }

    private func configuredContainer() throws -> CKContainer {
        if let container { return container }
        guard let identifier = containerIdentifier, identifier.hasPrefix("iCloud.") else {
            throw SyncV2Error.unavailable("This build needs a signed iCloud CloudKit container.")
        }
        #if os(macOS)
        guard let task = SecTaskCreateFromSelf(nil),
              let services = SecTaskCopyValueForEntitlement(task, "com.apple.developer.icloud-services" as CFString, nil) as? [String],
              services.contains("CloudKit"),
              let identifiers = SecTaskCopyValueForEntitlement(task, "com.apple.developer.icloud-container-identifiers" as CFString, nil) as? [String],
              identifiers.contains(identifier) else {
            throw SyncV2Error.unavailable("This build needs a signed iCloud CloudKit container.")
        }
        #endif
        let configured = CKContainer(identifier: identifier)
        container = configured
        return configured
    }

    public func available() async throws {
        let account: CKAccountStatus
        do { account = try await configuredContainer().accountStatus() }
        catch { throw SyncV2Error.unavailable(error.localizedDescription) }
        switch account {
        case .available: return
        case .noAccount: throw SyncV2Error.unavailable("Sign in to iCloud on your Apple TV to sync.")
        case .restricted: throw SyncV2Error.unavailable("iCloud access is restricted.")
        case .temporarilyUnavailable: throw SyncV2Error.unavailable("iCloud is temporarily unavailable.")
        default: throw SyncV2Error.unavailable("Could not determine iCloud account status.")
        }
    }

    private func database() async throws -> CKDatabase {
        let db = try configuredContainer().privateCloudDatabase
        if !zoneReady {
            do {
                _ = try await db.recordZone(for: zoneID)
            } catch let error as CKError where error.code == .zoneNotFound || error.code == .unknownItem {
                do { _ = try await db.save(CKRecordZone(zoneID: zoneID)) }
                catch let error as CKError where error.code == .serverRecordChanged { }
            }
            zoneReady = true
        }
        return db
    }

    private func mapped(_ error: Error) -> Error {
        guard let error = error as? CKError else { return error }
        switch error.code {
        case .unknownItem: return SyncV2Error.recordNotFound
        case .zoneNotFound, .userDeletedZone:
            zoneReady = false
            return SyncV2Error.recordNotFound
        case .serverRecordChanged: return SyncV2Error.recordConflict
        case .changeTokenExpired: return SyncV2Error.tokenExpired
        case .notAuthenticated, .missingEntitlement, .badContainer, .permissionFailure:
            zoneReady = false
            return SyncV2Error.unavailable(error.localizedDescription)
        default: return error
        }
    }

    private func unpack(_ record: CKRecord, includingAsset: Bool = false) throws -> CloudKitSyncV2Record {
        guard let kind = CloudKitSyncV2Record.Kind(rawValue: record.recordType),
              let data = record["data"] as? Data else { throw SyncV2Error.invalidRecord }
        var asset: Data?
        if includingAsset, kind == .checkpoint {
            guard let file = (record["asset"] as? CKAsset)?.fileURL else { throw SyncV2Error.invalidRecord }
            asset = try Data(contentsOf: file)
        }
        return .init(kind: kind, name: record.recordID.recordName, data: data, asset: asset)
    }

    public func fetchRecord(named name: String) async throws -> CloudKitSyncV2Record {
        do {
            let record = try await database().record(for: CKRecord.ID(recordName: name, zoneID: zoneID))
            return try unpack(record, includingAsset: true)
        } catch { throw mapped(error) }
    }

    public func listRecords(of kind: CloudKitSyncV2Record.Kind) async throws -> [CloudKitSyncV2Record] {
        do {
            let db = try await database()
            // Enumerate via recordZoneChanges instead of CKQuery so fresh
            // CloudKit containers work without manual recordName query indexes.
            var seen: [String: CloudKitSyncV2Record] = [:]
            var token: CKServerChangeToken? = nil
            while true {
                let page = try await db.recordZoneChanges(inZoneWith: zoneID, since: token, desiredKeys: ["data"], resultsLimit: 200)
                for (_, result) in page.modificationResultsByID {
                    let record = try result.get().record
                    if record.recordType == kind.rawValue {
                        seen[record.recordID.recordName] = try unpack(record)
                    }
                }
                if !page.moreComing {
                    return seen.values.sorted { $0.name < $1.name }
                }
                token = page.changeToken
            }
        } catch { throw mapped(error) }
    }

    public func saveRecord(_ record: CloudKitSyncV2Record) async throws {
        do {
            let db = try await database()
            let id = CKRecord.ID(recordName: record.name, zoneID: zoneID)
            let existing = try await db.records(for: [id], desiredKeys: ["data"])[id]
            let native: CKRecord
            switch existing {
            case .success(let old):
                guard try record.verifyUpdate(from: unpack(old)) else { return }
                native = old
            case .failure(let error):
                guard mapped(error) as? SyncV2Error == .recordNotFound else { throw error }
                native = CKRecord(recordType: record.kind.rawValue, recordID: id)
            case nil: throw SyncV2Error.invalidRecord
            }
            native["data"] = record.data as CKRecordValue
            let temp = record.asset.map { _ in FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString) }
            defer { if let temp { try? FileManager.default.removeItem(at: temp) } }
            if let temp, let asset = record.asset {
                try asset.write(to: temp, options: .atomic)
                native["asset"] = CKAsset(fileURL: temp)
            }
            let result = try await db.modifyRecords(saving: [native], deleting: [], savePolicy: .ifServerRecordUnchanged)
            guard let saved = result.saveResults[id] else { throw SyncV2Error.invalidRecord }
            _ = try saved.get()
        } catch {
            let failure = mapped(error)
            if failure as? SyncV2Error == .recordConflict, record.kind == .batch,
               let stored = try? await fetchRecord(named: record.name), stored.kind == .batch, stored.data == record.data {
                return
            }
            throw failure
        }
    }

    public func deleteRecord(named name: String) async throws {
        do { _ = try await database().deleteRecord(withID: CKRecord.ID(recordName: name, zoneID: zoneID)) }
        catch { throw mapped(error) }
    }

    public func fetchChanges(token: String, limit: Int) async throws -> CloudKitSyncV2Changes {
        let previous: CKServerChangeToken?
        if token.isEmpty { previous = nil }
        else {
            guard let data = Data(base64Encoded: token),
                  let decoded = try? NSKeyedUnarchiver.unarchivedObject(ofClass: CKServerChangeToken.self, from: data)
            else { throw SyncV2Error.tokenExpired }
            previous = decoded
        }
        do {
            let result = try await database().recordZoneChanges(inZoneWith: zoneID, since: previous,
                                                                desiredKeys: ["data"], resultsLimit: limit > 0 ? limit : 100)
            let records = try result.modificationResultsByID.sorted { $0.key.recordName < $1.key.recordName }
                .compactMap { entry -> CloudKitSyncV2Record? in
                    let record = try entry.value.get().record
                    guard CloudKitSyncV2Record.Kind(rawValue: record.recordType) != nil else { return nil }
                    return try unpack(record)
                }
            let token = try NSKeyedArchiver.archivedData(withRootObject: result.changeToken, requiringSecureCoding: true)
            return .init(records: records, token: token.base64EncodedString(), more: result.moreComing)
        } catch { throw mapped(error) }
    }

    public func wakeups() async throws -> AsyncStream<Void> {
        do {
            let db = try await database()
            let id = CloudKitSyncV2Transport.subscriptionID
            do { _ = try await db.subscription(for: id) }
            catch let error as CKError where error.code == .unknownItem {
                let subscription = CKDatabaseSubscription(subscriptionID: id)
                let notification = CKSubscription.NotificationInfo()
                notification.shouldSendContentAvailable = true
                subscription.notificationInfo = notification
                do { _ = try await db.save(subscription) }
                catch let error as CKError where error.code == .serverRecordChanged { }
            }
        } catch { throw mapped(error) }
        let id = UUID()
        let (stream, continuation) = AsyncStream.makeStream(of: Void.self, bufferingPolicy: .bufferingNewest(1))
        listeners[id] = continuation
        continuation.onTermination = { [weak self] _ in Task { await self?.removeListener(id) } }
        return stream
    }

    private func removeListener(_ id: UUID) { listeners.removeValue(forKey: id) }

    @discardableResult
    public func receiveRemoteNotification(_ userInfo: [AnyHashable: Any]) -> Bool {
        guard CKNotification(fromRemoteNotificationDictionary: userInfo)?.subscriptionID == CloudKitSyncV2Transport.subscriptionID
        else { return false }
        for listener in listeners.values { listener.yield(()) }
        return true
    }

    public func resetZone() async throws {
        let db = try configuredContainer().privateCloudDatabase
        do { _ = try await db.deleteRecordZone(withID: zoneID) }
        catch {
            guard mapped(error) as? SyncV2Error == .recordNotFound else { throw mapped(error) }
        }
        zoneReady = false
    }
}
#endif
